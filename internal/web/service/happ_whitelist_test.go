package service

import (
	"encoding/json"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func seedHappWhitelistTest(t *testing.T) (int, int, []string) {
	t.Helper()
	seedHappApplyTest(t)
	alpha := happTestProfileJSON("Alpha", "UseIP", false)
	beta := happTestProfileJSON("Beta", "UseIP", false)
	ids := happProfileIDs(t, alpha, beta)
	sourceID := seedHappSource(t, []json.RawMessage{alpha, beta}, ids)
	selected, _ := json.Marshal([]string{ids[0]})
	whitelist, _ := json.Marshal([]string{ids[1]})
	if err := database.GetDB().Model(&model.HappProfileSubscription{}).Where("id = ?", sourceID).
		Updates(map[string]any{
			"selected_profile_ids":  string(selected),
			"whitelist_profile_ids": string(whitelist),
		}).Error; err != nil {
		t.Fatalf("seed selection: %v", err)
	}
	var row model.HappProfileSubscription
	if err := database.GetDB().First(&row, sourceID).Error; err != nil {
		t.Fatalf("reload source: %v", err)
	}
	if err := (&HappProfileSubscriptionService{}).syncWhitelistProfiles(&row); err != nil {
		t.Fatalf("syncWhitelistProfiles: %v", err)
	}
	client := &model.ClientRecord{Email: "whitelist@example.com", SubID: "whitelist-sub", Enable: true}
	if err := database.GetDB().Create(client).Error; err != nil {
		t.Fatalf("seed client: %v", err)
	}
	return sourceID, client.Id, ids
}

func TestHappWhitelistProfilesAreSeparateFromPanelApply(t *testing.T) {
	sourceID, clientID, ids := seedHappWhitelistTest(t)
	svc := &HappProfileSubscriptionService{}

	available, err := svc.ListWhitelistProfiles()
	if err != nil {
		t.Fatalf("ListWhitelistProfiles: %v", err)
	}
	if len(available) != 1 || available[0].Remark != "Beta" || available[0].SourceId != sourceID {
		t.Fatalf("available = %+v, want only the Beta whitelist entity", available)
	}

	normal, err := svc.GetSelectedProfiles()
	if err != nil {
		t.Fatalf("GetSelectedProfiles: %v", err)
	}
	if len(normal) != 1 || !json.Valid(normal[0]) {
		t.Fatalf("normal profiles = %d, want only Alpha", len(normal))
	}
	var normalProfile map[string]any
	_ = json.Unmarshal(normal[0], &normalProfile)
	if normalProfile["remarks"] != "Alpha" {
		t.Fatalf("normal profile = %v, want Alpha", normalProfile["remarks"])
	}

	if err := svc.SetClientWhitelistProfiles(clientID, []int{available[0].Id}); err != nil {
		t.Fatalf("SetClientWhitelistProfiles: %v", err)
	}
	selected, err := svc.GetClientWhitelistProfileIDs(clientID)
	if err != nil || len(selected) != 1 || selected[0] != available[0].Id {
		t.Fatalf("client selection = %v, %v", selected, err)
	}
	whitelist, err := svc.GetWhitelistProfilesForSubID("whitelist-sub")
	if err != nil {
		t.Fatalf("GetWhitelistProfilesForSubID: %v", err)
	}
	if len(whitelist) != 1 {
		t.Fatalf("whitelist profiles = %d, want 1", len(whitelist))
	}
	var whitelistProfile map[string]any
	_ = json.Unmarshal(whitelist[0], &whitelistProfile)
	if whitelistProfile["remarks"] != "Beta" {
		t.Fatalf("whitelist profile = %v, want Beta", whitelistProfile["remarks"])
	}

	if err := svc.SetSelection(sourceID, []string{ids[0]}, []string{ids[0]}); err == nil {
		t.Fatal("overlapping panel and whitelist selection was accepted")
	}

	if err := svc.SetEnabled(sourceID, false); err != nil {
		t.Fatalf("disable source: %v", err)
	}
	if available, err := svc.ListWhitelistProfiles(); err != nil || len(available) != 0 {
		t.Fatalf("disabled source still lists whitelist profiles: %+v, %v", available, err)
	}
	if whitelist, err := svc.GetWhitelistProfilesForSubID("whitelist-sub"); err != nil || len(whitelist) != 0 {
		t.Fatalf("disabled source still serves whitelist profiles: %d, %v", len(whitelist), err)
	}

	if err := svc.SetEnabled(sourceID, true); err != nil {
		t.Fatalf("enable source: %v", err)
	}
	if available, err := svc.ListWhitelistProfiles(); err != nil || len(available) != 1 {
		t.Fatalf("enabled source list = %+v, %v", available, err)
	}
}

func TestHappWhitelistDeleteRemovesClientAssignments(t *testing.T) {
	sourceID, clientID, _ := seedHappWhitelistTest(t)
	svc := &HappProfileSubscriptionService{}
	available, err := svc.ListWhitelistProfiles()
	if err != nil || len(available) != 1 {
		t.Fatalf("ListWhitelistProfiles: %+v, %v", available, err)
	}
	if err := svc.SetClientWhitelistProfiles(clientID, []int{available[0].Id}); err != nil {
		t.Fatalf("assign: %v", err)
	}
	if err := svc.Delete(sourceID); err != nil {
		t.Fatalf("Delete source: %v", err)
	}
	var entities, assignments int64
	database.GetDB().Model(&model.HappWhitelistProfile{}).Count(&entities)
	database.GetDB().Model(&model.ClientWhitelistProfile{}).Count(&assignments)
	if entities != 0 || assignments != 0 {
		t.Fatalf("after source delete entities=%d assignments=%d, want 0/0", entities, assignments)
	}
	if whitelist, err := svc.GetWhitelistProfilesForSubID("whitelist-sub"); err != nil || len(whitelist) != 0 {
		t.Fatalf("deleted source still serves whitelist: %d, %v", len(whitelist), err)
	}
}
