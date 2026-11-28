package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func databaseGetRow(id int, row *model.HappProfileSubscription) error {
	return database.GetDB().First(row, id).Error
}

func databaseGetFirstInbound(tag string, inbound *model.Inbound) error {
	return database.GetDB().Where("tag = ?", tag).First(inbound).Error
}

// The user-facing contract: a provider refresh must rewrite the entities the
// panel already holds under the same names, not add a second copy of them.
func TestHappRefreshUpdatesPanelEntitiesByName(t *testing.T) {
	seedHappApplyTest(t)

	var (
		mu   sync.Mutex
		body = happTestProfileJSON("Alpha", "UseIP", false)
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte("[" + string(body) + "]")); err != nil {
			t.Errorf("write feed: %v", err)
		}
	}))
	defer server.Close()

	svc := &HappProfileSubscriptionService{}
	created, err := svc.Create(HappProfileSourceInput{
		Remark:             "feed",
		URL:                server.URL,
		AllowPrivate:       true,
		UpdateInterval:     3600,
		SelectedProfileIDs: happProfileIDs(t, body),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.AppliedOutbounds != 3 || created.AppliedInbounds != 1 {
		t.Fatalf("created view = %+v, want 3 outbounds and 1 inbound applied", created)
	}

	var stored model.Inbound
	if err := databaseGetFirstInbound("Alpha · socks", &stored); err != nil {
		t.Fatalf("load created inbound: %v", err)
	}
	originalPort := stored.Port

	mu.Lock()
	body = happTestProfileJSON("Alpha", "AsIs", true)
	mu.Unlock()

	if _, err := svc.Refresh(created.Id); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	cfg := happTemplateMap(t)
	proxy := happTemplateEntity(t, cfg, "outbounds", "Alpha · proxy")
	settings, _ := proxy["settings"].(map[string]any)
	if settings["domainStrategy"] != "AsIs" {
		t.Fatalf("Alpha · proxy was not updated by the refresh: %v", proxy)
	}
	if extra := happTemplateEntity(t, cfg, "outbounds", "Alpha · extra"); extra == nil {
		t.Fatalf("the refreshed node was not created: %v", happTemplateTags(t, cfg, "outbounds"))
	}
	tags := happTemplateTags(t, cfg, "outbounds")
	duplicates := 0
	for _, tag := range tags {
		if tag == "Alpha · proxy" {
			duplicates++
		}
	}
	if duplicates != 1 {
		t.Fatalf("Alpha · proxy appears %d times after the refresh, want exactly one: %v", duplicates, tags)
	}

	var refreshed model.Inbound
	if err := databaseGetFirstInbound("Alpha · socks", &refreshed); err != nil {
		t.Fatalf("reload inbound: %v", err)
	}
	if refreshed.Port != originalPort {
		t.Fatalf("refresh changed the admin-visible inbound port %d -> %d", originalPort, refreshed.Port)
	}

	var row model.HappProfileSubscription
	if err := databaseGetRow(created.Id, &row); err != nil {
		t.Fatalf("reload source: %v", err)
	}
	if row.LastApplied == 0 || row.LastApplyError != "" {
		t.Fatalf("source apply state = applied %d / error %q", row.LastApplied, row.LastApplyError)
	}
}

// Deselecting a profile must remove only that profile's entities.
func TestHappSelectionChangeRemovesDeselectedProfile(t *testing.T) {
	seedHappApplyTest(t)
	alpha := happTestProfileJSON("Alpha", "UseIP", false)
	beta := happTestProfileJSON("Beta", "UseIP", false)
	sourceID := seedHappSource(t, []json.RawMessage{alpha, beta}, happProfileIDs(t, alpha, beta))
	svc := &HappProfileSubscriptionService{}
	if _, err := svc.Apply(sourceID); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if err := svc.SetSelection(sourceID, happProfileIDs(t, alpha)); err != nil {
		t.Fatalf("SetSelection: %v", err)
	}

	cfg := happTemplateMap(t)
	tags := happTemplateTags(t, cfg, "outbounds")
	if !containsString(tags, "Alpha · proxy") {
		t.Fatalf("the kept profile lost its outbound: %v", tags)
	}
	if containsString(tags, "Beta · proxy") || containsString(tags, "Beta · DIRECT") {
		t.Fatalf("the deselected profile's outbounds survived: %v", tags)
	}
	inboundTags := happInboundTags(t)
	if containsString(inboundTags, "Beta · socks") {
		t.Fatalf("the deselected profile's inbound survived: %v", inboundTags)
	}
	if !containsString(inboundTags, "Alpha · socks") {
		t.Fatalf("the kept profile's inbound disappeared: %v", inboundTags)
	}
}
