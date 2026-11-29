package service

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/curve25519"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/web/websocket"
)

// HappApplyResult reports what one apply changed in the panel.
type HappApplyResult struct {
	Outbounds int      `json:"outbounds"`
	Balancers int      `json:"balancers"`
	Rules     int      `json:"rules"`
	Inbounds  int      `json:"inbounds"`
	Deleted   int      `json:"deleted"`
	Changed   bool     `json:"changed"`
	Warnings  []string `json:"warnings,omitempty"`
}

// HappPlanSummary is the read-only preview of an apply.
type HappPlanSummary struct {
	Outbounds    int      `json:"outbounds"`
	Balancers    int      `json:"balancers"`
	Rules        int      `json:"rules"`
	Inbounds     int      `json:"inbounds"`
	OutboundTags []string `json:"outboundTags"`
	BalancerTags []string `json:"balancerTags"`
	InboundTags  []string `json:"inboundTags"`
	Warnings     []string `json:"warnings,omitempty"`
}

// happApplyState is the ownership record: the exact entities the last apply left
// in the panel, so the next apply can remove what the provider dropped without
// touching anything the admin created.
type happApplyState struct {
	Outbounds []string `json:"outbounds"`
	Balancers []string `json:"balancers"`
	Rules     []string `json:"rules"`
	Inbounds  []string `json:"inbounds"`
}

func (s happApplyState) empty() bool {
	return len(s.Outbounds) == 0 && len(s.Balancers) == 0 && len(s.Rules) == 0 && len(s.Inbounds) == 0
}

func decodeHappApplyState(raw string) happApplyState {
	var state happApplyState
	if strings.TrimSpace(raw) == "" {
		return state
	}
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return happApplyState{}
	}
	return state
}

// buildSourcePlan parses the selected profiles of one source into panel entities.
func (s *HappProfileSubscriptionService) buildSourcePlan(row *model.HappProfileSubscription) (*happPlan, error) {
	rawProfiles, err := decodeStoredHappProfiles(row.LastFetchedProfiles)
	if err != nil {
		return nil, err
	}
	infos, err := inspectHappProfiles(rawProfiles)
	if err != nil {
		return nil, err
	}
	selected := decodeSelectedHappIDs(row.SelectedProfileIDs)
	if len(selected) == 0 {
		return nil, errors.New("no Happ profiles are selected for this source")
	}
	index := make(map[string]int, len(infos))
	for i, info := range infos {
		index[info.ID] = i
	}
	profiles := make([]*happProfileConfig, 0, len(selected))
	for _, id := range selected {
		position, ok := index[id]
		if !ok {
			continue
		}
		profile, err := parseHappProfile(rawProfiles[position])
		if err != nil {
			return nil, fmt.Errorf("profile %q: %w", infos[position].Remarks, err)
		}
		profiles = append(profiles, profile)
	}
	if len(profiles) == 0 {
		return nil, errors.New("none of the selected Happ profiles is still in the feed")
	}
	settingService := &SettingService{}
	certFile, _ := settingService.GetCertFile()
	keyFile, _ := settingService.GetKeyFile()
	certFile, keyFile, tlsServerName := happPanelTLSMaterial(certFile, keyFile)
	return buildHappPlan(profiles, happPlanOptions{
		TLSCertFile:   certFile,
		TLSKeyFile:    keyFile,
		TLSServerName: tlsServerName,
		// A geosite/geoip token the installed databases cannot resolve aborts
		// the whole core on startup, so the plan must never emit one.
		ValidateTokens: (&GeodataService{}).Validate,
	})
}

// happPanelTLSMaterial keeps the panel certificate only when it covers the host
// its links advertise; a provider SNI would never match that certificate, and a
// client that dials the panel would then reject the TLS handshake.
func happPanelTLSMaterial(certFile, keyFile string) (string, string, string) {
	if certFile == "" || keyFile == "" {
		return "", "", ""
	}
	settingService := &SettingService{}
	serverName, _ := settingService.GetSubDomain()
	if strings.TrimSpace(serverName) == "" {
		serverName, _ = settingService.GetWebDomain()
	}
	serverName = strings.TrimSpace(serverName)
	if serverName == "" {
		return "", "", ""
	}
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return "", "", ""
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || leaf.VerifyHostname(serverName) != nil {
		return "", "", ""
	}
	return certFile, keyFile, serverName
}

// Plan returns what applying this source would create, without changing anything.
func (s *HappProfileSubscriptionService) Plan(id int) (*HappPlanSummary, error) {
	var row model.HappProfileSubscription
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	plan, err := s.buildSourcePlan(&row)
	if err != nil {
		return nil, err
	}
	return happPlanSummary(plan), nil
}

func happPlanSummary(plan *happPlan) *HappPlanSummary {
	summary := &HappPlanSummary{
		Outbounds: len(plan.Outbounds),
		Balancers: len(plan.Balancers),
		Rules:     len(plan.Rules),
		Inbounds:  len(plan.Inbounds),
		Warnings:  plan.Warnings,
	}
	for _, entity := range plan.Outbounds {
		summary.OutboundTags = append(summary.OutboundTags, entity.Tag)
	}
	for _, entity := range plan.Balancers {
		summary.BalancerTags = append(summary.BalancerTags, entity.Tag)
	}
	for _, entity := range plan.Inbounds {
		summary.InboundTags = append(summary.InboundTags, entity.Tag)
	}
	return summary
}

// Apply writes the source's selected profiles into the panel right now.
func (s *HappProfileSubscriptionService) Apply(id int) (*HappApplyResult, error) {
	happProfileRefreshMu.Lock()
	defer happProfileRefreshMu.Unlock()

	var row model.HappProfileSubscription
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, err
	}
	if !row.Enabled {
		return nil, errors.New("Happ source is disabled")
	}
	result, err := s.applyLocked(&row)
	if err != nil {
		s.recordApplyError(row.Id, err)
		return nil, err
	}
	return result, nil
}

// applyLocked reconciles the panel with the source's plan. The caller holds
// happProfileRefreshMu so a scheduled refresh cannot interleave with a manual apply.
func (s *HappProfileSubscriptionService) applyLocked(row *model.HappProfileSubscription) (*HappApplyResult, error) {
	plan, err := s.buildSourcePlan(row)
	if err != nil {
		return nil, err
	}
	state := decodeHappApplyState(row.ApplyState)

	templateService := &XraySettingService{}
	rawTemplate, err := templateService.GetXrayConfigTemplate()
	if err != nil {
		return nil, err
	}
	var current map[string]any
	if err := json.Unmarshal([]byte(rawTemplate), &current); err != nil {
		return nil, fmt.Errorf("xray template is not a JSON object: %w", err)
	}
	if current == nil {
		return nil, errors.New("xray template is empty")
	}
	if rawRouting, ok := current["routing"]; ok {
		if _, isObject := rawRouting.(map[string]any); !isObject {
			return nil, errors.New("xray template routing section is not a JSON object")
		}
	}
	updated := deepCopyJSONValue(current)
	result := &HappApplyResult{}
	happApplyPlanToTemplate(updated, plan, state, result)
	// Compare as decoded JSON, not as Go values: the plan writes []string where
	// the template holds []any, which DeepEqual would report as a change forever.
	templateChanged := !jsonEqual(happMarshalValue(current), happMarshalValue(updated))
	if templateChanged {
		encoded, err := json.MarshalIndent(updated, "", "  ")
		if err != nil {
			return nil, err
		}
		if err := templateService.SaveXraySetting(string(encoded)); err != nil {
			return nil, err
		}
	}

	inbounds, err := s.applyPlanInbounds(plan, state)
	if err != nil {
		return nil, err
	}
	result.Inbounds = inbounds.Applied
	result.Deleted += inbounds.Deleted
	result.Changed = templateChanged || inbounds.Changed
	result.Warnings = plan.Warnings

	nextState := happApplyState{
		Outbounds: make([]string, 0, len(plan.Outbounds)),
		Balancers: make([]string, 0, len(plan.Balancers)),
		Rules:     make([]string, 0, len(plan.Rules)),
		Inbounds:  make([]string, 0, len(plan.Inbounds)),
	}
	for _, entity := range plan.Outbounds {
		nextState.Outbounds = append(nextState.Outbounds, entity.Tag)
	}
	for _, entity := range plan.Balancers {
		nextState.Balancers = append(nextState.Balancers, entity.Tag)
	}
	for _, entity := range plan.Rules {
		nextState.Rules = append(nextState.Rules, entity.Hash)
	}
	for _, entity := range plan.Inbounds {
		nextState.Inbounds = append(nextState.Inbounds, entity.Tag)
	}
	if err := s.saveApplyState(row.Id, nextState); err != nil {
		return nil, err
	}
	if result.Changed {
		logger.Infof("Happ profile source %d applied: %d outbounds, %d balancers, %d rules, %d inbounds (%d removed)",
			row.Id, result.Outbounds, result.Balancers, result.Rules, result.Inbounds, result.Deleted)
		(&XrayService{}).SetToNeedRestart()
		websocket.BroadcastInvalidate(websocket.MessageTypeOutbounds)
		websocket.BroadcastInvalidate(websocket.MessageTypeInbounds)
	}
	return result, nil
}

// unapplyLocked removes everything the source owns from the panel template and
// inbound table, leaving entities the admin created untouched.
func (s *HappProfileSubscriptionService) unapplyLocked(row *model.HappProfileSubscription) (int, error) {
	state := decodeHappApplyState(row.ApplyState)
	if state.empty() {
		return 0, nil
	}
	deleted := 0
	templateService := &XraySettingService{}
	rawTemplate, err := templateService.GetXrayConfigTemplate()
	if err != nil {
		return 0, err
	}
	var current map[string]any
	if err := json.Unmarshal([]byte(rawTemplate), &current); err != nil {
		return 0, err
	}
	updated := deepCopyJSONValue(current)
	if happRemovePlanFromTemplate(updated, state, &deleted) {
		encoded, err := json.MarshalIndent(updated, "", "  ")
		if err != nil {
			return 0, err
		}
		if err := templateService.SaveXraySetting(string(encoded)); err != nil {
			return 0, err
		}
	}
	inboundDeleted, err := removeHappInbounds(state)
	if err != nil {
		return 0, err
	}
	deleted += inboundDeleted
	if err := s.saveApplyState(row.Id, happApplyState{}); err != nil {
		return 0, err
	}
	if deleted > 0 {
		(&XrayService{}).SetToNeedRestart()
		websocket.BroadcastInvalidate(websocket.MessageTypeOutbounds)
		websocket.BroadcastInvalidate(websocket.MessageTypeInbounds)
	}
	return deleted, nil
}

// happApplyPlanToTemplate upserts the plan into the panel's Xray template.
func happApplyPlanToTemplate(cfg map[string]any, plan *happPlan, state happApplyState, result *HappApplyResult) {
	outbounds := happObjectSlice(cfg["outbounds"])
	synced, _, removed := happSyncEntities(outbounds, happNamedOutbounds(plan.Outbounds), state.Outbounds)
	cfg["outbounds"] = synced
	result.Outbounds = len(plan.Outbounds)
	result.Deleted += removed

	routing := happRoutingMap(cfg)
	balancers := happObjectSlice(routing["balancers"])
	synced, _, removed = happSyncEntities(balancers, happNamedBalancers(plan.Balancers), state.Balancers)
	routing["balancers"] = synced
	result.Balancers = len(plan.Balancers)
	result.Deleted += removed

	rules := happObjectSlice(routing["rules"])
	nextRules, removed := happSyncRules(rules, plan.Rules, state.Rules)
	routing["rules"] = nextRules
	result.Rules = len(plan.Rules)
	result.Deleted += removed

	// A profile is a client config: its DNS servers and domain-matching strategy
	// describe the provider's network, not this server. Writing them globally
	// makes every connection on the panel fail when those DoH endpoints are
	// unreachable from here, or when IPIfNonMatch stalls on every lookup, so the
	// panel keeps its own values. Earlier builds did write them; undo that.
	happUndoProviderGlobals(cfg, plan, routing)
	// Balancers elsewhere on this panel sample their members through the same
	// monitor, so merge this source's subjects instead of replacing the block.
	happMergeObservatorySection(cfg, "burstObservatory", plan.BurstObservatory)
	happMergeObservatorySection(cfg, "observatory", plan.Observatory)
}

// happUndoProviderGlobals removes dns/domainStrategy/domainMatcher values an
// earlier build copied from a profile. They are only touched when the current
// value is byte-for-byte what that build wrote, so an admin's own choice stays.
func happUndoProviderGlobals(cfg map[string]any, plan *happPlan, routing map[string]any) {
	if happDropIfMatches(cfg, "dns", plan.DNS) || happDropIfMatches(cfg, "dns", plan.SourceDNS) {
		plan.warn("removed the provider DNS block an earlier apply wrote; the panel resolves DNS itself again")
	}
	if plan.DomainStrategy != "" && plan.DomainStrategy != "AsIs" && routing["domainStrategy"] == plan.DomainStrategy {
		routing["domainStrategy"] = "AsIs"
		plan.warn("restored the panel's domainStrategy after an earlier apply copied %q from a profile", plan.DomainStrategy)
	}
	if plan.DomainMatcher != "" && routing["domainMatcher"] == plan.DomainMatcher {
		delete(routing, "domainMatcher")
		plan.warn("removed the provider domainMatcher an earlier apply wrote")
	}
}

// happDropIfMatches deletes cfg[key] only when it is exactly the provider value.
func happDropIfMatches(cfg map[string]any, key string, desired json.RawMessage) bool {
	if len(desired) == 0 || cfg[key] == nil {
		return false
	}
	if !jsonEqual(happMarshalValue(cfg[key]), desired) {
		return false
	}
	delete(cfg, key)
	return true
}

// happMergeObservatorySection adds this source's subjects to the panel's own
// monitor, keeping its pingConfig and every subject already configured there.
func happMergeObservatorySection(cfg map[string]any, key string, desired json.RawMessage) {
	if len(desired) == 0 {
		return
	}
	desiredObject := happObservatoryObject(desired)
	if desiredObject == nil {
		return
	}
	existing, _ := cfg[key].(map[string]any)
	if existing == nil {
		cfg[key] = desiredObject
		return
	}
	subjects := make([]string, 0)
	if values, ok := existing["subjectSelector"].([]any); ok {
		for _, value := range values {
			if text := happString(value); text != "" {
				subjects = append(subjects, text)
			}
		}
	}
	for _, value := range happObservatorySubjects(desired) {
		subjects = append(subjects, value)
	}
	existing["subjectSelector"] = happSubjectList(subjects)
	if _, ok := existing["pingConfig"]; !ok {
		if pingConfig, ok := desiredObject["pingConfig"]; ok {
			existing["pingConfig"] = pingConfig
		}
	}
}

// happRemovePlanFromTemplate deletes exactly the entities the source owns.
func happRemovePlanFromTemplate(cfg map[string]any, state happApplyState, deleted *int) bool {
	changed := false
	if len(state.Outbounds) > 0 {
		next, removed := happDropEntities(happObjectSlice(cfg["outbounds"]), happStringSet(state.Outbounds))
		cfg["outbounds"] = next
		*deleted += removed
		changed = changed || removed > 0
	}
	routing := happRoutingMap(cfg)
	if len(state.Balancers) > 0 {
		next, removed := happDropEntities(happObjectSlice(routing["balancers"]), happStringSet(state.Balancers))
		routing["balancers"] = next
		*deleted += removed
		changed = changed || removed > 0
	}
	if len(state.Rules) > 0 {
		next, removed := happDropRules(happObjectSlice(routing["rules"]), happStringSet(state.Rules))
		routing["rules"] = next
		*deleted += removed
		changed = changed || removed > 0
	}
	return changed
}

// happSyncEntities replaces same-tag entities in place, appends new ones and
// removes the ones this source owned before but no longer plans.
func happSyncEntities(existing []any, planned []happNamedRaw, owned []string) ([]any, bool, int) {
	changed := false
	positions := make(map[string]int, len(existing))
	for i, item := range existing {
		if tag := happEntityTag(item); tag != "" {
			if _, seen := positions[tag]; !seen {
				positions[tag] = i
			}
		}
	}
	plannedTags := make(map[string]bool, len(planned))
	for _, entity := range planned {
		plannedTags[entity.Tag] = true
		if position, ok := positions[entity.Tag]; ok {
			if jsonEqual(happMarshalValue(existing[position]), entity.Raw) {
				continue
			}
			var parsed map[string]any
			if err := json.Unmarshal(entity.Raw, &parsed); err != nil {
				continue
			}
			existing[position] = parsed
			changed = true
			continue
		}
		var parsed map[string]any
		if err := json.Unmarshal(entity.Raw, &parsed); err != nil {
			continue
		}
		existing = append(existing, parsed)
		positions[entity.Tag] = len(existing) - 1
		changed = true
	}

	ownedSet := happStringSet(owned)
	if len(ownedSet) == 0 {
		return existing, changed, 0
	}
	kept := make([]any, 0, len(existing))
	removed := 0
	for _, item := range existing {
		tag := happEntityTag(item)
		if tag != "" && ownedSet[tag] && !plannedTags[tag] {
			removed++
			continue
		}
		kept = append(kept, item)
	}
	if removed == 0 {
		return existing, changed, 0
	}
	return kept, true, removed
}

// happSyncRules drops this source's previous rules and appends the planned ones,
// so a re-apply never grows the routing table it already owns.
func happSyncRules(existing []any, planned []happPlannedRule, owned []string) ([]any, int) {
	ownedSet := happStringSet(owned)
	plannedHashes := make(map[string]bool, len(planned))
	for _, rule := range planned {
		plannedHashes[rule.Hash] = true
	}
	kept := make([]any, 0, len(existing)+len(planned))
	removed := 0
	for _, item := range existing {
		if rule, ok := item.(map[string]any); ok && len(ownedSet) > 0 {
			if hash, err := happRuleHash(rule); err == nil && ownedSet[hash] {
				if !plannedHashes[hash] {
					removed++
				}
				continue
			}
		}
		kept = append(kept, item)
	}
	for _, rule := range planned {
		kept = append(kept, rule.Rule)
	}
	if jsonEqual(happMarshalValue(kept), happMarshalValue(existing)) {
		return existing, removed
	}
	return kept, removed
}

func happDropEntities(existing []any, owned map[string]bool) ([]any, int) {
	kept := make([]any, 0, len(existing))
	removed := 0
	for _, item := range existing {
		tag := happEntityTag(item)
		if tag != "" && owned[tag] {
			removed++
			continue
		}
		kept = append(kept, item)
	}
	return kept, removed
}

func happDropRules(existing []any, owned map[string]bool) ([]any, int) {
	kept := make([]any, 0, len(existing))
	removed := 0
	for _, item := range existing {
		if rule, ok := item.(map[string]any); ok {
			if hash, err := happRuleHash(rule); err == nil && owned[hash] {
				removed++
				continue
			}
		}
		kept = append(kept, item)
	}
	return kept, removed
}

func happNamedOutbounds(planned []happPlannedOutbound) []happNamedRaw {
	out := make([]happNamedRaw, 0, len(planned))
	for _, entity := range planned {
		out = append(out, happNamedRaw{Tag: entity.Tag, Raw: entity.Raw})
	}
	return out
}

func happNamedBalancers(planned []happPlannedBalancer) []happNamedRaw {
	out := make([]happNamedRaw, 0, len(planned))
	for _, entity := range planned {
		out = append(out, happNamedRaw{Tag: entity.Tag, Raw: entity.Raw})
	}
	return out
}

type happNamedRaw struct {
	Tag string
	Raw json.RawMessage
}

func happEntityTag(item any) string {
	object, ok := item.(map[string]any)
	if !ok {
		return ""
	}
	tag, _ := object["tag"].(string)
	return tag
}

func happObjectSlice(value any) []any {
	items, ok := value.([]any)
	if !ok {
		return []any{}
	}
	return items
}

func happRoutingMap(cfg map[string]any) map[string]any {
	if routing, ok := cfg["routing"].(map[string]any); ok && routing != nil {
		return routing
	}
	routing := map[string]any{}
	cfg["routing"] = routing
	return routing
}

func happMarshalValue(value any) json.RawMessage {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return encoded
}

func happStringSet(values []string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, value := range values {
		if value != "" {
			set[value] = true
		}
	}
	return set
}

func deepCopyJSONValue(value map[string]any) map[string]any {
	encoded, err := json.Marshal(value)
	if err != nil {
		return value
	}
	var copyValue map[string]any
	if err := json.Unmarshal(encoded, &copyValue); err != nil {
		return value
	}
	return copyValue
}

// happOwnerUserId is the panel account that owns imported inbounds: the
// Inbounds page lists only rows carrying the signed-in account's id.
func happOwnerUserId() int {
	var user model.User
	if err := database.GetDB().Model(model.User{}).Order("id asc").First(&user).Error; err == nil && user.Id > 0 {
		return user.Id
	}
	return 1
}

// happInboundSyncResult reports what the inbound half of an apply changed.
type happInboundSyncResult struct {
	Applied int
	Deleted int
	Changed bool
}

// applyPlanInbounds creates, updates and removes the panel inbound that stands
// for each profile. A tag owned by another inbound is never taken over.
func (s *HappProfileSubscriptionService) applyPlanInbounds(plan *happPlan, state happApplyState) (happInboundSyncResult, error) {
	var result happInboundSyncResult
	inboundService := &InboundService{}
	existing, err := inboundService.GetAllInbounds()
	if err != nil {
		return result, err
	}
	owned := happStringSet(state.Inbounds)
	planned := make(map[string]bool, len(plan.Inbounds))
	for _, entity := range plan.Inbounds {
		planned[entity.Tag] = true
	}

	// Drop what the plan no longer holds before creating anything: a stale
	// inbound may be the one sitting on the port its replacement wants.
	byTag := make(map[string]*model.Inbound, len(existing))
	for _, inbound := range existing {
		if owned[inbound.Tag] && !planned[inbound.Tag] {
			if _, err := inboundService.DelInbound(inbound.Id); err != nil {
				return result, fmt.Errorf("delete inbound %q: %w", inbound.Tag, err)
			}
			result.Deleted++
			result.Changed = true
			continue
		}
		byTag[inbound.Tag] = inbound
	}

	usedPorts := map[int]bool{reservedAPIPort(): true}
	for _, inbound := range byTag {
		usedPorts[inbound.Port] = true
	}
	owner := happOwnerUserId()

	for _, entity := range plan.Inbounds {
		if inbound, ok := byTag[entity.Tag]; ok {
			if !owned[entity.Tag] {
				// A failed apply can leave a created inbound without an ownership
				// record; adopting it on tag+remark beats stranding it forever.
				if inbound.Remark != entity.Remark || inbound.Protocol != entity.Protocol {
					plan.warn("inbound %q already exists and is not managed by this source, skipped", entity.Tag)
					continue
				}
				plan.warn("inbound %q was adopted after an interrupted apply", entity.Tag)
			}
			if inbound.UserId != owner {
				// Inbounds are listed per panel account; an ownerless row is
				// invisible on the Inbounds page, so claim it for this panel.
				if inbound.UserId != 0 {
					plan.warn("inbound %q belongs to another panel user, skipped", entity.Tag)
					continue
				}
				if err := database.GetDB().Model(&model.Inbound{}).
					Where("id = ?", inbound.Id).Update("user_id", owner).Error; err != nil {
					return result, fmt.Errorf("claim inbound %q: %w", entity.Tag, err)
				}
				inbound.UserId = owner
				result.Changed = true
			}
			// Keep the keys this inbound already serves: regenerating them would
			// invalidate every client link on each refresh.
			entity.StreamSettings = happPreserveRealitySecrets(entity.StreamSettings, inbound.StreamSettings)
			next := happUpdatedInbound(inbound, entity)
			if next == nil {
				result.Applied++
				continue
			}
			if _, _, err := inboundService.UpdateInbound(next); err != nil {
				return result, fmt.Errorf("update inbound %q: %w", entity.Tag, err)
			}
			result.Applied++
			result.Changed = true
			continue
		}
		port := entity.Port
		if port <= 0 || usedPorts[port] {
			port = happNextFreePort(usedPorts, entity.Port)
		}
		if port == 0 {
			return result, fmt.Errorf("no free port for inbound %q", entity.Tag)
		}
		stream, err := happInboundStreamWithSecrets(entity.StreamSettings)
		if err != nil {
			return result, fmt.Errorf("inbound %q: %w", entity.Tag, err)
		}
		created := &model.Inbound{
			UserId:         owner,
			Remark:         entity.Remark,
			Enable:         true,
			Listen:         entity.Listen,
			Port:           port,
			Protocol:       entity.Protocol,
			Settings:       entity.Settings,
			Sniffing:       entity.Sniffing,
			StreamSettings: stream,
			Tag:            entity.Tag,
			TrafficReset:   "never",
		}
		saved, _, err := inboundService.AddInbound(created)
		if err != nil {
			return result, fmt.Errorf("create inbound %q: %w", entity.Tag, err)
		}
		if saved.Tag != entity.Tag {
			_, _ = inboundService.DelInbound(saved.Id)
			return result, fmt.Errorf("panel refused tag %q (reserved)", entity.Tag)
		}
		usedPorts[port] = true
		result.Applied++
		result.Changed = true
	}
	return result, nil
}

// happUpdatedInbound returns a copy carrying the profile's current settings, or
// nil when the stored inbound already matches. The admin's port is preserved.
func happUpdatedInbound(stored *model.Inbound, entity happPlannedInbound) *model.Inbound {
	sniffing := stored.Sniffing
	if entity.Sniffing != "" {
		sniffing = entity.Sniffing
	}
	if stored.Protocol == entity.Protocol &&
		stored.Listen == entity.Listen &&
		stored.Remark == entity.Remark &&
		happTextEqual(stored.Settings, entity.Settings) &&
		happTextEqual(stored.Sniffing, sniffing) &&
		happTextEqual(stored.StreamSettings, entity.StreamSettings) {
		return nil
	}
	next := *stored
	next.Remark = entity.Remark
	next.Protocol = entity.Protocol
	next.Listen = entity.Listen
	next.Settings = entity.Settings
	next.Sniffing = sniffing
	next.StreamSettings = entity.StreamSettings
	return &next
}

// happInboundStreamWithSecrets fills the server-side secrets a REALITY stream
// needs; the caller only does this for a new inbound, then reuses the result.
func happInboundStreamWithSecrets(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	var stream map[string]any
	if err := json.Unmarshal([]byte(raw), &stream); err != nil {
		return "", err
	}
	reality, _ := stream["realitySettings"].(map[string]any)
	if reality == nil {
		return raw, nil
	}
	privateKey, publicKey, err := happRealityKeyPair()
	if err != nil {
		return "", err
	}
	shortID, err := happRealityShortID()
	if err != nil {
		return "", err
	}
	reality["privateKey"] = privateKey
	reality["shortIds"] = []any{shortID}
	settings, _ := reality["settings"].(map[string]any)
	if settings == nil {
		settings = map[string]any{}
		reality["settings"] = settings
	}
	settings["publicKey"] = publicKey
	encoded, err := json.Marshal(stream)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// happPreserveRealitySecrets keeps the keys an existing REALITY inbound already
// serves, so a refresh does not invalidate every client link.
func happPreserveRealitySecrets(desired, stored string) string {
	if strings.TrimSpace(desired) == "" || strings.TrimSpace(stored) == "" {
		return desired
	}
	var want, have map[string]any
	if json.Unmarshal([]byte(desired), &want) != nil || json.Unmarshal([]byte(stored), &have) != nil {
		return desired
	}
	wantReality, _ := want["realitySettings"].(map[string]any)
	haveReality, _ := have["realitySettings"].(map[string]any)
	if wantReality == nil || haveReality == nil {
		return desired
	}
	privateKey := happString(haveReality["privateKey"])
	if privateKey == "" {
		return desired
	}
	wantReality["privateKey"] = privateKey
	if shortIDs, ok := haveReality["shortIds"]; ok {
		wantReality["shortIds"] = shortIDs
	}
	if haveSettings, ok := haveReality["settings"].(map[string]any); ok {
		if publicKey := happString(haveSettings["publicKey"]); publicKey != "" {
			settings, _ := wantReality["settings"].(map[string]any)
			if settings == nil {
				settings = map[string]any{}
				wantReality["settings"] = settings
			}
			settings["publicKey"] = publicKey
		}
	}
	encoded, err := json.Marshal(want)
	if err != nil {
		return desired
	}
	return string(encoded)
}

// happRealityKeyPair mints a REALITY server key pair in the base64url form the
// panel and Xray expect (32 raw bytes, no padding).
func happRealityKeyPair() (string, string, error) {
	private := make([]byte, curve25519.ScalarSize)
	if _, err := rand.Read(private); err != nil {
		return "", "", err
	}
	private[0] &= 248
	private[31] &= 127
	private[31] |= 64
	public, err := curve25519.X25519(private, curve25519.Basepoint)
	if err != nil {
		return "", "", err
	}
	return base64.RawURLEncoding.EncodeToString(private), base64.RawURLEncoding.EncodeToString(public), nil
}

func happRealityShortID() (string, error) {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func happTextEqual(left, right string) bool {
	if strings.TrimSpace(left) == strings.TrimSpace(right) {
		return true
	}
	return jsonEqual(json.RawMessage(left), json.RawMessage(right))
}

func happNextFreePort(used map[int]bool, preferred int) int {
	start := preferred
	if start <= 0 || start <= 1024 {
		start = 10808
	}
	for port := start; port <= 65535; port++ {
		if used[port] {
			continue
		}
		return port
	}
	return 0
}

func removeHappInbounds(state happApplyState) (int, error) {
	if len(state.Inbounds) == 0 {
		return 0, nil
	}
	inboundService := &InboundService{}
	existing, err := inboundService.GetAllInbounds()
	if err != nil {
		return 0, err
	}
	owned := happStringSet(state.Inbounds)
	deleted := 0
	for _, inbound := range existing {
		if !owned[inbound.Tag] {
			continue
		}
		if _, err := inboundService.DelInbound(inbound.Id); err != nil {
			return deleted, fmt.Errorf("delete inbound %q: %w", inbound.Tag, err)
		}
		deleted++
	}
	return deleted, nil
}

func (s *HappProfileSubscriptionService) saveApplyState(id int, state happApplyState) error {
	encoded, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return database.GetDB().Model(&model.HappProfileSubscription{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"apply_state":      string(encoded),
			"last_applied":     time.Now().Unix(),
			"last_apply_error": "",
		}).Error
}

// recordApplyError keeps the last failure visible in the panel without losing
// the ownership record of the previous successful apply.
func (s *HappProfileSubscriptionService) recordApplyError(id int, applyErr error) {
	err := database.GetDB().Model(&model.HappProfileSubscription{}).
		Where("id = ?", id).
		Update("last_apply_error", truncateHappError(applyErr.Error())).Error
	if err != nil {
		logger.Warningf("Happ profile source %d: could not record apply error: %v", id, err)
	}
}
