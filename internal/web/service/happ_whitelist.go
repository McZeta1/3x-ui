package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// HappWhitelistProfileView is the catalog row the client-form tab shows.
type HappWhitelistProfileView struct {
	Id           int    `json:"id"`
	SourceId     int    `json:"sourceId"`
	SourceRemark string `json:"sourceRemark"`
	Remark       string `json:"remark"`
	Enabled      bool   `json:"enabled"`
}

func happSelectionsDisjoint(selected, whitelist []string) error {
	seen := make(map[string]bool, len(selected))
	for _, id := range selected {
		seen[id] = true
	}
	for _, id := range whitelist {
		if seen[id] {
			return fmt.Errorf("profile %q cannot be both applied to the panel and whitelisted", id)
		}
	}
	return nil
}

// syncWhitelistProfiles materializes the selected whitelist profiles as stable
// entities and removes the ones this source no longer whitelists.
func (s *HappProfileSubscriptionService) syncWhitelistProfiles(row *model.HappProfileSubscription) error {
	profiles, err := decodeStoredHappProfiles(row.LastFetchedProfiles)
	if err != nil {
		return err
	}
	infos, err := inspectHappProfiles(profiles)
	if err != nil {
		return err
	}
	byID := make(map[string]json.RawMessage, len(infos))
	remarks := make(map[string]string, len(infos))
	for i, info := range infos {
		byID[info.ID] = profiles[i]
		remarks[info.ID] = info.Remarks
	}
	desired := decodeSelectedHappIDs(row.WhitelistProfileIDs)
	desiredSet := make(map[string]bool, len(desired))
	for _, id := range desired {
		desiredSet[id] = true
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		var existing []model.HappWhitelistProfile
		if err := tx.Where("source_id = ?", row.Id).Find(&existing).Error; err != nil {
			return err
		}
		byProfile := make(map[string]model.HappWhitelistProfile, len(existing))
		for _, profile := range existing {
			byProfile[profile.ProfileId] = profile
		}
		removedIDs := make([]int, 0)
		for _, profile := range existing {
			if desiredSet[profile.ProfileId] {
				continue
			}
			removedIDs = append(removedIDs, profile.Id)
		}
		if len(removedIDs) > 0 {
			if err := tx.Where("whitelist_profile_id IN ?", removedIDs).
				Delete(&model.ClientWhitelistProfile{}).Error; err != nil {
				return err
			}
			if err := tx.Where("id IN ?", removedIDs).
				Delete(&model.HappWhitelistProfile{}).Error; err != nil {
				return err
			}
		}
		for _, id := range desired {
			raw, ok := byID[id]
			if !ok {
				continue
			}
			if profile, exists := byProfile[id]; exists {
				if err := tx.Model(&model.HappWhitelistProfile{}).Where("id = ?", profile.Id).
					Updates(map[string]any{
						"remark":   remarks[id],
						"raw_json": string(raw),
						"enabled":  row.Enabled,
					}).Error; err != nil {
					return err
				}
				continue
			}
			entity := &model.HappWhitelistProfile{
				SourceId:  row.Id,
				ProfileId: id,
				Remark:    remarks[id],
				RawJSON:   string(raw),
				Enabled:   row.Enabled,
			}
			if err := tx.Create(entity).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *HappProfileSubscriptionService) deleteWhitelistProfilesForSource(sourceID int) error {
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		var ids []int
		if err := tx.Model(&model.HappWhitelistProfile{}).
			Where("source_id = ?", sourceID).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		if err := tx.Where("whitelist_profile_id IN ?", ids).
			Delete(&model.ClientWhitelistProfile{}).Error; err != nil {
			return err
		}
		return tx.Where("id IN ?", ids).Delete(&model.HappWhitelistProfile{}).Error
	})
}

// ListWhitelistProfiles returns the enabled catalog for the client-form tab.
func (s *HappProfileSubscriptionService) ListWhitelistProfiles() ([]HappWhitelistProfileView, error) {
	var rows []struct {
		Id           int
		SourceId     int
		SourceRemark string
		Remark       string
		Enabled      bool
	}
	err := database.GetDB().Table("happ_whitelist_profiles AS wp").
		Select("wp.id, wp.source_id, s.remark AS source_remark, wp.remark, wp.enabled").
		Joins("JOIN happ_profile_subscriptions AS s ON s.id = wp.source_id").
		Where("wp.enabled = ? AND s.enabled = ?", true, true).
		Order("wp.source_id ASC, wp.id ASC").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]HappWhitelistProfileView, 0, len(rows))
	for _, row := range rows {
		out = append(out, HappWhitelistProfileView{
			Id: row.Id, SourceId: row.SourceId, SourceRemark: row.SourceRemark,
			Remark: row.Remark, Enabled: row.Enabled,
		})
	}
	return out, nil
}

func (s *HappProfileSubscriptionService) GetClientWhitelistProfileIDs(clientID int) ([]int, error) {
	var ids []int
	err := database.GetDB().Model(&model.ClientWhitelistProfile{}).
		Where("client_id = ?", clientID).Order("id ASC").Pluck("whitelist_profile_id", &ids).Error
	return ids, err
}

// SetClientWhitelistProfiles replaces one client's catalog selection.
func (s *HappProfileSubscriptionService) SetClientWhitelistProfiles(clientID int, ids []int) error {
	if clientID <= 0 {
		return errors.New("client id is required")
	}
	unique := make([]int, 0, len(ids))
	seen := make(map[int]bool, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		if len(unique) > 0 {
			var available int64
			if err := tx.Model(&model.HappWhitelistProfile{}).
				Joins("JOIN happ_profile_subscriptions AS s ON s.id = happ_whitelist_profiles.source_id").
				Where("happ_whitelist_profiles.id IN ? AND happ_whitelist_profiles.enabled = ? AND s.enabled = ?", unique, true, true).
				Count(&available).Error; err != nil {
				return err
			}
			if int(available) != len(unique) {
				return errors.New("one or more whitelist profiles are unavailable")
			}
		}
		if err := tx.Where("client_id = ?", clientID).
			Delete(&model.ClientWhitelistProfile{}).Error; err != nil {
			return err
		}
		for _, id := range unique {
			if err := tx.Create(&model.ClientWhitelistProfile{
				ClientId: clientID, WhitelistProfileId: id,
			}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *HappProfileSubscriptionService) DeleteClientWhitelistProfiles(clientID int) error {
	return database.GetDB().Where("client_id = ?", clientID).
		Delete(&model.ClientWhitelistProfile{}).Error
}

// GetWhitelistProfilesForSubID returns the raw provider profiles selected for
// the clients that own this subscription id.
func (s *HappProfileSubscriptionService) GetWhitelistProfilesForSubID(subID string) ([]json.RawMessage, error) {
	var clientIDs []int
	if err := database.GetDB().Model(&model.ClientRecord{}).
		Where("sub_id = ?", strings.TrimSpace(subID)).Pluck("id", &clientIDs).Error; err != nil {
		return nil, err
	}
	if len(clientIDs) == 0 {
		return nil, nil
	}
	var rows []struct {
		Id      int
		RawJSON string
	}
	err := database.GetDB().Table("client_whitelist_profiles AS cwp").
		Select("wp.id, wp.raw_json").
		Joins("JOIN happ_whitelist_profiles AS wp ON wp.id = cwp.whitelist_profile_id").
		Joins("JOIN happ_profile_subscriptions AS s ON s.id = wp.source_id").
		Where("cwp.client_id IN ? AND wp.enabled = ? AND s.enabled = ?", clientIDs, true, true).
		Order("wp.id ASC").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	seen := make(map[int]bool, len(rows))
	out := make([]json.RawMessage, 0, len(rows))
	for _, row := range rows {
		if seen[row.Id] || strings.TrimSpace(row.RawJSON) == "" {
			continue
		}
		seen[row.Id] = true
		out = append(out, json.RawMessage(row.RawJSON))
	}
	return out, nil
}
