package service

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/util/netsafe"
	"gorm.io/gorm"
)

const (
	maxHappProfileSubscriptionBytes  = int64(8 << 20)
	maxHappProfiles                  = 256
	defaultHappProfileUpdateInterval = 3600
)

var (
	happProfileRefreshMu  sync.Mutex
	happProfileWorkerOnce sync.Once
)

// HappProfileSourceInput is used by the panel API to add or preview a source.
type HappProfileSourceInput struct {
	Remark              string   `json:"remark"`
	URL                 string   `json:"url"`
	UserAgent           string   `json:"userAgent"`
	XHwid               string   `json:"xHwid"`
	AllowPrivate        bool     `json:"allowPrivate"`
	AllowInsecure       bool     `json:"allowInsecure"`
	Enabled             *bool    `json:"enabled"`
	UpdateInterval      int      `json:"updateInterval"`
	SelectedProfileIDs  []string `json:"selectedProfileIds"`
	WhitelistProfileIDs []string `json:"whitelistProfileIds"`
}

// HappProfileInfo contains safe metadata for the admin UI. It deliberately
// does not expose the full upstream configuration in the panel API response.
type HappProfileInfo struct {
	ID            string `json:"id"`
	Remarks       string `json:"remarks"`
	OutboundCount int    `json:"outboundCount"`
}

// HappProfileSubscriptionView is the admin-facing representation of a source.
type HappProfileSubscriptionView struct {
	Id                  int               `json:"id"`
	Remark              string            `json:"remark"`
	Url                 string            `json:"url"`
	UserAgent           string            `json:"userAgent"`
	XHwid               string            `json:"xHwid"`
	Enabled             bool              `json:"enabled"`
	AllowPrivate        bool              `json:"allowPrivate"`
	AllowInsecure       bool              `json:"allowInsecure"`
	UpdateInterval      int               `json:"updateInterval"`
	SelectedProfileIDs  []string          `json:"selectedProfileIds"`
	WhitelistProfileIDs []string          `json:"whitelistProfileIds"`
	Profiles            []HappProfileInfo `json:"profiles"`
	LastUpdated         int64             `json:"lastUpdated"`
	LastError           string            `json:"lastError"`
	LastApplied         int64             `json:"lastApplied"`
	LastApplyError      string            `json:"lastApplyError"`
	AppliedOutbounds    int               `json:"appliedOutbounds"`
	AppliedBalancers    int               `json:"appliedBalancers"`
	AppliedRules        int               `json:"appliedRules"`
	AppliedInbounds     int               `json:"appliedInbounds"`
}

type HappProfileSubscriptionService struct{}

func NewHappProfileSubscriptionService() *HappProfileSubscriptionService {
	s := &HappProfileSubscriptionService{}
	// Start one refresh worker per process. The worker refreshes enabled feeds
	// in the background, so a Happ request never needs to wait for an upstream
	// download.
	happProfileWorkerOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(time.Minute)
			defer ticker.Stop()
			for range ticker.C {
				if err := s.RefreshDueAll(); err != nil {
					logger.Warningf("Happ profile subscriptions: scheduled refresh failed: %v", err)
				}
			}
		}()
	})
	return s
}

func (s *HappProfileSubscriptionService) Preview(input HappProfileSourceInput) ([]HappProfileInfo, error) {
	_, infos, _, err := fetchHappProfiles(input.URL, input.UserAgent, input.XHwid, input.AllowPrivate, input.AllowInsecure)
	return infos, err
}

func (s *HappProfileSubscriptionService) Create(input HappProfileSourceInput) (*HappProfileSubscriptionView, error) {
	cleanURL, err := normalizeHappSourceURL(input.URL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.Remark) == "" {
		return nil, errors.New("remark is required")
	}
	interval := input.UpdateInterval
	if interval <= 0 {
		interval = defaultHappProfileUpdateInterval
	}
	if interval < 60 {
		return nil, errors.New("updateInterval must be at least 60 seconds")
	}
	if interval > 7*24*60*60 {
		return nil, errors.New("updateInterval must not exceed 7 days")
	}

	rawProfiles, infos, _, err := fetchHappProfiles(cleanURL, input.UserAgent, input.XHwid, input.AllowPrivate, input.AllowInsecure)
	if err != nil {
		return nil, err
	}
	selected, err := validateHappProfileSelection(input.SelectedProfileIDs, infos)
	if err != nil {
		return nil, err
	}
	whitelist, err := validateHappProfileSelection(input.WhitelistProfileIDs, infos)
	if err != nil {
		return nil, err
	}
	if err := happSelectionsDisjoint(selected, whitelist); err != nil {
		return nil, err
	}
	rawJSON, err := json.Marshal(rawProfiles)
	if err != nil {
		return nil, err
	}
	selectedJSON, err := json.Marshal(selected)
	if err != nil {
		return nil, err
	}
	whitelistJSON, err := json.Marshal(whitelist)
	if err != nil {
		return nil, err
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	row := &model.HappProfileSubscription{
		Remark:              strings.TrimSpace(input.Remark),
		Url:                 cleanURL,
		UserAgent:           strings.TrimSpace(input.UserAgent),
		XHwid:               strings.TrimSpace(input.XHwid),
		Enabled:             enabled,
		AllowPrivate:        input.AllowPrivate,
		AllowInsecure:       input.AllowInsecure,
		UpdateInterval:      interval,
		SelectedProfileIDs:  string(selectedJSON),
		WhitelistProfileIDs: string(whitelistJSON),
		LastFetchedProfiles: string(rawJSON),
		LastUpdated:         time.Now().Unix(),
		LastAttempt:         time.Now().Unix(),
		LastError:           "",
	}
	if err := database.GetDB().Create(row).Error; err != nil {
		return nil, err
	}
	// GORM omits a false zero value for fields with a database default.
	if !enabled {
		if err := database.GetDB().Model(row).Update("enabled", false).Error; err != nil {
			return nil, err
		}
	}
	if err := s.syncWhitelistProfiles(row); err != nil {
		return nil, err
	}
	if enabled {
		happProfileRefreshMu.Lock()
		_, applyErr := s.applyLocked(row)
		if applyErr != nil {
			s.recordApplyError(row.Id, applyErr)
		}
		happProfileRefreshMu.Unlock()
	}
	if err := database.GetDB().First(row, row.Id).Error; err != nil {
		return nil, err
	}
	return buildHappProfileSubscriptionView(row)
}

func (s *HappProfileSubscriptionService) List() ([]HappProfileSubscriptionView, error) {
	var rows []model.HappProfileSubscription
	if err := database.GetDB().Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]HappProfileSubscriptionView, 0, len(rows))
	for i := range rows {
		view, err := buildHappProfileSubscriptionView(&rows[i])
		if err != nil {
			return nil, fmt.Errorf("source %d: %w", rows[i].Id, err)
		}
		out = append(out, *view)
	}
	return out, nil
}

func (s *HappProfileSubscriptionService) SetSelection(id int, ids, whitelistIDs []string) error {
	happProfileRefreshMu.Lock()
	defer happProfileRefreshMu.Unlock()

	var row model.HappProfileSubscription
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return err
	}
	profiles, err := decodeStoredHappProfiles(row.LastFetchedProfiles)
	if err != nil {
		return err
	}
	infos, err := inspectHappProfiles(profiles)
	if err != nil {
		return err
	}
	selected, err := validateHappProfileSelection(ids, infos)
	if err != nil {
		return err
	}
	whitelist, err := validateHappProfileSelection(whitelistIDs, infos)
	if err != nil {
		return err
	}
	if err := happSelectionsDisjoint(selected, whitelist); err != nil {
		return err
	}
	encoded, err := json.Marshal(selected)
	if err != nil {
		return err
	}
	whitelistJSON, err := json.Marshal(whitelist)
	if err != nil {
		return err
	}
	if err := database.GetDB().Model(&model.HappProfileSubscription{}).
		Where("id = ?", id).Updates(map[string]any{
		"selected_profile_ids":  string(encoded),
		"whitelist_profile_ids": string(whitelistJSON),
	}).Error; err != nil {
		return err
	}
	// A selection change is what decides which entities the panel should hold,
	// so apply it right away; a failure stays visible on the source row.
	row.SelectedProfileIDs = string(encoded)
	row.WhitelistProfileIDs = string(whitelistJSON)
	if err := s.syncWhitelistProfiles(&row); err != nil {
		return err
	}
	if row.Enabled {
		if _, applyErr := s.applyLocked(&row); applyErr != nil {
			s.recordApplyError(row.Id, applyErr)
		}
	}
	return nil
}

func (s *HappProfileSubscriptionService) SetEnabled(id int, enabled bool) error {
	happProfileRefreshMu.Lock()
	defer happProfileRefreshMu.Unlock()

	var row model.HappProfileSubscription
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return err
	}
	if !enabled {
		if _, err := s.unapplyLocked(&row); err != nil {
			return err
		}
	}
	result := database.GetDB().Model(&model.HappProfileSubscription{}).
		Where("id = ?", id).Update("enabled", enabled)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	row.Enabled = enabled
	if err := s.syncWhitelistProfiles(&row); err != nil {
		return err
	}
	if enabled {
		if _, applyErr := s.applyLocked(&row); applyErr != nil {
			s.recordApplyError(row.Id, applyErr)
		}
	}
	return nil
}

func (s *HappProfileSubscriptionService) Delete(id int) error {
	happProfileRefreshMu.Lock()
	defer happProfileRefreshMu.Unlock()

	var row model.HappProfileSubscription
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return err
	}
	if _, err := s.unapplyLocked(&row); err != nil {
		return err
	}
	result := database.GetDB().Delete(&model.HappProfileSubscription{}, id)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return s.deleteWhitelistProfilesForSource(id)
}

func (s *HappProfileSubscriptionService) Refresh(id int) ([]HappProfileInfo, error) {
	happProfileRefreshMu.Lock()
	defer happProfileRefreshMu.Unlock()

	var row model.HappProfileSubscription
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	rawProfiles, infos, cleanURL, err := fetchHappProfiles(row.Url, row.UserAgent, row.XHwid, row.AllowPrivate, row.AllowInsecure)
	if err != nil {
		_ = database.GetDB().Model(&model.HappProfileSubscription{}).
			Where("id = ?", row.Id).Updates(map[string]any{
			"last_error":   truncateHappError(err.Error()),
			"last_attempt": time.Now().Unix(),
		}).Error
		return nil, err
	}
	// Keep only selections that still exist in the refreshed feed. A provider
	// may remove or rename a profile; that must not prevent the rest of the feed
	// from refreshing successfully.
	selected := retainAvailableHappProfileSelection(decodeSelectedHappIDs(row.SelectedProfileIDs), infos)
	whitelist := retainAvailableHappProfileSelection(decodeSelectedHappIDs(row.WhitelistProfileIDs), infos)
	profilesJSON, err := json.Marshal(rawProfiles)
	if err != nil {
		return nil, err
	}
	selectedJSON, err := json.Marshal(selected)
	if err != nil {
		return nil, err
	}
	whitelistJSON, err := json.Marshal(whitelist)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	result := database.GetDB().Model(&model.HappProfileSubscription{}).
		Where("id = ? AND url = ?", row.Id, row.Url).
		Updates(map[string]any{
			"url":                   cleanURL,
			"last_fetched_profiles": string(profilesJSON),
			"selected_profile_ids":  string(selectedJSON),
			"whitelist_profile_ids": string(whitelistJSON),
			"last_updated":          now,
			"last_attempt":          now,
			"last_error":            "",
		})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, errors.New("Happ profile source was deleted or changed during refresh")
	}
	// Every refresh re-applies by entity name inside the source's namespace, so
	// rotated UUIDs, ports and keys reach the panel without a second click.
	row.LastFetchedProfiles = string(profilesJSON)
	row.SelectedProfileIDs = string(selectedJSON)
	row.WhitelistProfileIDs = string(whitelistJSON)
	if err := s.syncWhitelistProfiles(&row); err != nil {
		return nil, err
	}
	if row.Enabled {
		if _, applyErr := s.applyLocked(&row); applyErr != nil {
			s.recordApplyError(row.Id, applyErr)
		}
	}
	return infos, nil
}

func (s *HappProfileSubscriptionService) RefreshDueAll() error {
	if database.GetDB() == nil {
		return errors.New("database is not initialized")
	}
	var rows []model.HappProfileSubscription
	if err := database.GetDB().Where("enabled = ?", true).Find(&rows).Error; err != nil {
		return err
	}
	now := time.Now().Unix()
	var firstErr error
	for _, row := range rows {
		interval := row.UpdateInterval
		if interval <= 0 {
			interval = defaultHappProfileUpdateInterval
		}
		lastAttempt := row.LastAttempt
		if lastAttempt == 0 {
			lastAttempt = row.LastUpdated
		}
		if lastAttempt == 0 || lastAttempt+int64(interval) <= now {
			if _, err := s.Refresh(row.Id); err != nil && firstErr == nil {
				firstErr = fmt.Errorf("source %d (%s): %w", row.Id, row.Remark, err)
			}
		}
	}
	return firstErr
}

// GetSelectedProfiles returns the complete original Xray config objects for
// all enabled sources. It filters top-level profiles only; internal outbounds,
// routing rules, balancers, DNS and observatory sections remain untouched.
func (s *HappProfileSubscriptionService) GetSelectedProfiles() ([]json.RawMessage, error) {
	var rows []model.HappProfileSubscription
	if err := database.GetDB().Where("enabled = ?", true).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]json.RawMessage, 0)
	for _, row := range rows {
		profiles, err := decodeStoredHappProfiles(row.LastFetchedProfiles)
		if err != nil {
			return nil, fmt.Errorf("source %d: %w", row.Id, err)
		}
		infos, err := inspectHappProfiles(profiles)
		if err != nil {
			return nil, fmt.Errorf("source %d: %w", row.Id, err)
		}
		selected := make(map[string]bool)
		for _, id := range decodeSelectedHappIDs(row.SelectedProfileIDs) {
			selected[id] = true
		}
		for i, info := range infos {
			if selected[info.ID] {
				result = append(result, profiles[i])
			}
		}
	}
	return result, nil
}

func buildHappProfileSubscriptionView(row *model.HappProfileSubscription) (*HappProfileSubscriptionView, error) {
	profiles, err := decodeStoredHappProfiles(row.LastFetchedProfiles)
	if err != nil {
		return nil, err
	}
	infos, err := inspectHappProfiles(profiles)
	if err != nil {
		return nil, err
	}
	state := decodeHappApplyState(row.ApplyState)
	return &HappProfileSubscriptionView{
		Id:                  row.Id,
		Remark:              row.Remark,
		Url:                 row.Url,
		UserAgent:           row.UserAgent,
		XHwid:               row.XHwid,
		Enabled:             row.Enabled,
		AllowPrivate:        row.AllowPrivate,
		AllowInsecure:       row.AllowInsecure,
		UpdateInterval:      row.UpdateInterval,
		SelectedProfileIDs:  decodeSelectedHappIDs(row.SelectedProfileIDs),
		WhitelistProfileIDs: decodeSelectedHappIDs(row.WhitelistProfileIDs),
		Profiles:            infos,
		LastUpdated:         row.LastUpdated,
		LastError:           row.LastError,
		LastApplied:         row.LastApplied,
		LastApplyError:      row.LastApplyError,
		AppliedOutbounds:    len(state.Outbounds),
		AppliedBalancers:    len(state.Balancers),
		AppliedRules:        len(state.Rules),
		AppliedInbounds:     len(state.Inbounds),
	}, nil
}

func decodeStoredHappProfiles(raw string) ([]json.RawMessage, error) {
	if strings.TrimSpace(raw) == "" {
		return []json.RawMessage{}, nil
	}
	var profiles []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &profiles); err != nil {
		return nil, fmt.Errorf("stored profiles are not valid JSON: %w", err)
	}
	return profiles, nil
}

func decodeSelectedHappIDs(raw string) []string {
	var ids []string
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return []string{}
	}
	return ids
}

func validateHappProfileSelection(ids []string, infos []HappProfileInfo) ([]string, error) {
	available := make(map[string]bool, len(infos))
	for _, info := range infos {
		available[info.ID] = true
	}
	seen := make(map[string]bool, len(ids))
	selected := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || !available[id] {
			return nil, fmt.Errorf("unknown Happ profile id %q", id)
		}
		if !seen[id] {
			seen[id] = true
			selected = append(selected, id)
		}
	}
	return selected, nil
}

func retainAvailableHappProfileSelection(ids []string, infos []HappProfileInfo) []string {
	available := make(map[string]bool, len(infos))
	for _, info := range infos {
		available[info.ID] = true
	}
	seen := make(map[string]bool, len(ids))
	selected := make([]string, 0, len(ids))
	for _, id := range ids {
		if available[id] && !seen[id] {
			seen[id] = true
			selected = append(selected, id)
		}
	}
	return selected
}

func normalizeHappSourceURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("invalid source URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", errors.New("source URL must be an absolute HTTP(S) URL without embedded credentials")
	}
	return u.String(), nil
}

func fetchHappProfiles(rawURL, userAgent, xHwid string, allowPrivate, allowInsecure bool) ([]json.RawMessage, []HappProfileInfo, string, error) {
	cleanURL, err := normalizeHappSourceURL(rawURL)
	if err != nil {
		return nil, nil, "", err
	}
	ctx := netsafe.ContextWithAllowPrivate(context.Background(), allowPrivate)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cleanURL, nil)
	if err != nil {
		return nil, nil, "", err
	}
	userAgent = strings.TrimSpace(userAgent)
	if userAgent == "" {
		userAgent = "3x-ui-happ-profiles/1.0"
	}
	if len(userAgent) > 512 || strings.ContainsAny(userAgent, "\r\n") {
		return nil, nil, "", errors.New("User-Agent must be at most 512 bytes and contain no line breaks")
	}
	req.Header.Set("User-Agent", userAgent)
	xHwid = strings.TrimSpace(xHwid)
	if len(xHwid) > 512 || strings.ContainsAny(xHwid, "\r\n") {
		return nil, nil, "", errors.New("X-HWID must be at most 512 bytes and contain no line breaks")
	}
	if xHwid != "" {
		req.Header.Set("x-hwid", xHwid)
	}
	req.Header.Set("Accept", "application/json")
	transport := &http.Transport{
		// Do not inherit HTTP_PROXY from the process environment: the guarded
		// dialer must see the actual destination to prevent SSRF/DNS rebinding.
		Proxy:       nil,
		DialContext: netsafe.SSRFGuardedDialContext,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			// #nosec G402 -- this is only enabled by an explicit admin opt-in.
			InsecureSkipVerify: allowInsecure,
		},
	}
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects while fetching Happ profiles")
		}
		if (next.URL.Scheme != "http" && next.URL.Scheme != "https") || next.URL.User != nil {
			return errors.New("redirect to an unsupported URL")
		}
		if len(via) > 0 && via[len(via)-1].URL.Scheme == "https" && next.URL.Scheme != "https" {
			return errors.New("refusing HTTPS to HTTP redirect")
		}
		// Each redirected connection is also checked by SSRFGuardedDialContext.
		return nil
	}
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, "", fmt.Errorf("upstream returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxHappProfileSubscriptionBytes+1))
	if err != nil {
		return nil, nil, "", err
	}
	if int64(len(body)) > maxHappProfileSubscriptionBytes {
		return nil, nil, "", fmt.Errorf("Happ JSON exceeds %d bytes", maxHappProfileSubscriptionBytes)
	}
	var profiles []json.RawMessage
	if err := json.Unmarshal(body, &profiles); err != nil {
		return nil, nil, "", fmt.Errorf("upstream response must be a JSON array of Xray configs: %w", err)
	}
	if len(profiles) == 0 || len(profiles) > maxHappProfiles {
		return nil, nil, "", fmt.Errorf("profile count must be between 1 and %d", maxHappProfiles)
	}
	infos, err := inspectHappProfiles(profiles)
	if err != nil {
		return nil, nil, "", err
	}
	return profiles, infos, cleanURL, nil
}

func inspectHappProfiles(profiles []json.RawMessage) ([]HappProfileInfo, error) {
	if len(profiles) == 0 || len(profiles) > maxHappProfiles {
		return nil, fmt.Errorf("profile count must be between 1 and %d", maxHappProfiles)
	}
	infos := make([]HappProfileInfo, 0, len(profiles))
	seenIDs := make(map[string]int)
	for i, raw := range profiles {
		var profile map[string]json.RawMessage
		if err := json.Unmarshal(raw, &profile); err != nil || profile == nil {
			return nil, fmt.Errorf("profile %d is not a JSON object", i+1)
		}
		var remarks string
		if err := json.Unmarshal(profile["remarks"], &remarks); err != nil || strings.TrimSpace(remarks) == "" {
			return nil, fmt.Errorf("profile %d has no non-empty remarks field", i+1)
		}
		var outbounds []json.RawMessage
		if err := json.Unmarshal(profile["outbounds"], &outbounds); err != nil || len(outbounds) == 0 {
			return nil, fmt.Errorf("profile %q has no valid outbounds array", remarks)
		}
		for j, outbound := range outbounds {
			var ob map[string]json.RawMessage
			if err := json.Unmarshal(outbound, &ob); err != nil || ob == nil {
				return nil, fmt.Errorf("profile %q has an invalid outbound at index %d", remarks, j)
			}
			var tag string
			_ = json.Unmarshal(ob["tag"], &tag)
			if strings.TrimSpace(tag) == "" {
				return nil, fmt.Errorf("profile %q has an outbound without a tag", remarks)
			}
		}
		id := happProfileID(remarks)
		seenIDs[id]++
		if seenIDs[id] > 1 {
			id = fmt.Sprintf("%s-%d", id, seenIDs[id])
		}
		infos = append(infos, HappProfileInfo{ID: id, Remarks: remarks, OutboundCount: len(outbounds)})
	}
	return infos, nil
}

func happProfileID(remarks string) string {
	// Use remarks rather than the first server endpoint: providers can rotate
	// or reorder internal nodes without changing the identity of the profile.
	sum := sha256.Sum256([]byte(strings.TrimSpace(remarks)))
	return hex.EncodeToString(sum[:])[:16]
}

func truncateHappError(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 512 {
		return value[:512]
	}
	return value
}
