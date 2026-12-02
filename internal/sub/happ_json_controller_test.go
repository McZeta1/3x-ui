package sub

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

func happTestProfileID(remarks string) string {
	sum := sha256.Sum256([]byte(remarks))
	return hex.EncodeToString(sum[:])[:16]
}

func seedHappJsonController(t *testing.T) (*gin.Engine, string) {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	const (
		subID = "happ-valid-sub"
		email = "happ@example.com"
	)
	inbound := &model.Inbound{
		UserId: 1, Tag: "happ-in", Enable: true, Port: 443, Protocol: model.VLESS,
		Settings:       `{"clients":[]}`,
		StreamSettings: `{"network":"tcp","security":"none"}`,
	}
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	client := &model.ClientRecord{Email: email, SubID: subID, UUID: "11111111-1111-4111-8111-111111111111", Enable: true}
	if err := database.GetDB().Create(client).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.ClientInbound{ClientId: client.Id, InboundId: inbound.Id}).Error; err != nil {
		t.Fatal(err)
	}
	profile := json.RawMessage(`{"remarks":"Happ profile","outbounds":[{"tag":"proxy","protocol":"freedom","settings":{}}]}`)
	profiles, _ := json.Marshal([]json.RawMessage{profile})
	selected, _ := json.Marshal([]string{happTestProfileID("Happ profile")})
	source := &model.HappProfileSubscription{
		Remark: "feed", Enabled: true, LastFetchedProfiles: string(profiles), SelectedProfileIDs: string(selected),
	}
	if err := database.GetDB().Create(source).Error; err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	controller := NewSUBController(router.Group("/"), WithSUBJsonEnabled(true))
	t.Cleanup(controller.Close)
	return router, subID
}

func requestHappJson(t *testing.T, router *gin.Engine, subID string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/happ-json/"+subID, nil)
	req.Host = "panel.example.com"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestHappJsonRejectsUnknownSubscription(t *testing.T) {
	router, _ := seedHappJsonController(t)
	if rec := requestHappJson(t, router, "made-up-sub"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown subid status = %d, want 404; body=%s", rec.Code, rec.Body.String())
	}
}

func TestHappJsonRejectsExpiredAndDepletedSubscriptions(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, subID string)
	}{
		{
			name: "expired",
			setup: func(t *testing.T, subID string) {
				if err := database.GetDB().Model(&model.ClientRecord{}).Where("sub_id = ?", subID).
					Update("expiry_time", time.Now().Add(-time.Hour).UnixMilli()).Error; err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "depleted",
			setup: func(t *testing.T, subID string) {
				if err := database.GetDB().Create(&xray.ClientTraffic{
					Email: "happ@example.com", Enable: true, Total: 100, Up: 60, Down: 40,
				}).Error; err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router, subID := seedHappJsonController(t)
			tc.setup(t, subID)
			if rec := requestHappJson(t, router, subID); rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404; body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestHappJsonServesOnlyToAValidClient(t *testing.T) {
	router, subID := seedHappJsonController(t)
	rec := requestHappJson(t, router, subID)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid subid status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Subscription-Userinfo"); got == "" {
		t.Fatal("Subscription-Userinfo header is missing")
	}
	var profiles []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &profiles); err != nil {
		t.Fatalf("body is not a profile array: %v (%s)", err, rec.Body.String())
	}
	if len(profiles) != 1 || profiles[0]["remarks"] != "Happ profile" {
		t.Fatalf("profiles = %v, want the selected profile", profiles)
	}
}

func TestHappJsonMergesClientWhitelistProfiles(t *testing.T) {
	router, subID := seedHappJsonController(t)
	var client model.ClientRecord
	if err := database.GetDB().Where("sub_id = ?", subID).First(&client).Error; err != nil {
		t.Fatal(err)
	}
	var source model.HappProfileSubscription
	if err := database.GetDB().Where("enabled = ?", true).First(&source).Error; err != nil {
		t.Fatal(err)
	}
	entity := &model.HappWhitelistProfile{
		SourceId: source.Id, ProfileId: "wl-1", Remark: "Whitelist node",
		RawJSON: `{"remarks":"Whitelist node","outbounds":[{"tag":"proxy","protocol":"freedom","settings":{}}]}`, Enabled: true,
	}
	if err := database.GetDB().Create(entity).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.ClientWhitelistProfile{
		ClientId: client.Id, WhitelistProfileId: entity.Id,
	}).Error; err != nil {
		t.Fatal(err)
	}
	rec := requestHappJson(t, router, subID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var profiles []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &profiles); err != nil {
		t.Fatalf("body: %v", err)
	}
	remarks := make(map[string]bool, len(profiles))
	for _, profile := range profiles {
		remarks[profile["remarks"].(string)] = true
	}
	if !remarks["Happ profile"] || !remarks["Whitelist node"] {
		t.Fatalf("profiles = %v, want the source profile and the client whitelist profile", remarks)
	}
}

func TestUnifiedHappSubscriptionIncludesPanelAndWhitelist(t *testing.T) {
	router, subID := seedHappJsonController(t)
	var client model.ClientRecord
	if err := database.GetDB().Where("sub_id = ?", subID).First(&client).Error; err != nil {
		t.Fatal(err)
	}
	var source model.HappProfileSubscription
	if err := database.GetDB().Where("enabled = ?", true).First(&source).Error; err != nil {
		t.Fatal(err)
	}
	entity := &model.HappWhitelistProfile{
		SourceId: source.Id, ProfileId: "wl-unified", Remark: "Whitelist unified",
		RawJSON: `{"remarks":"Whitelist unified","outbounds":[{"tag":"proxy","protocol":"freedom","settings":{}}]}`, Enabled: true,
	}
	if err := database.GetDB().Create(entity).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.ClientWhitelistProfile{
		ClientId: client.Id, WhitelistProfileId: entity.Id,
	}).Error; err != nil {
		t.Fatal(err)
	}
	for _, ua := range []string{"Happ/4.0", "INCY/1.0.0/ios"} {
		req := httptest.NewRequest(http.MethodGet, "/sub/"+subID, nil)
		req.Host = "panel.example.com"
		req.Header.Set("User-Agent", ua)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body=%s", ua, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
			t.Fatalf("%s Content-Type = %q, want JSON", ua, got)
		}
		var profiles []map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &profiles); err != nil {
			t.Fatalf("%s body is not JSON profiles: %v (%s)", ua, err, rec.Body.String())
		}
		if len(profiles) != 2 {
			t.Fatalf("%s profiles = %d, want the panel inbound plus the whitelist profile", ua, len(profiles))
		}
		remarks := map[string]bool{}
		for _, profile := range profiles {
			remarks[fmt.Sprint(profile["remarks"])] = true
		}
		if !remarks["Whitelist unified"] {
			t.Fatalf("%s whitelist profile missing from the unified subscription: %v", ua, remarks)
		}
	}
}

func TestHappProfilesFromLinksUsesNativeVlessVnext(t *testing.T) {
	profiles := happProfilesFromLinks([]string{
		"vless://11111111-2222-4333-8444-555555555555@panel.example.com:443?type=tcp&security=tls&sni=panel.example.com#Panel",
	})
	if len(profiles) != 1 {
		t.Fatalf("profiles = %d, want 1", len(profiles))
	}
	var profile map[string]any
	if err := json.Unmarshal(profiles[0], &profile); err != nil {
		t.Fatal(err)
	}
	outbounds, _ := profile["outbounds"].([]any)
	if len(outbounds) == 0 {
		t.Fatal("profile has no outbounds")
	}
	proxy, _ := outbounds[0].(map[string]any)
	settings, _ := proxy["settings"].(map[string]any)
	if _, normalized := settings["address"]; normalized {
		t.Fatalf("VLESS outbound is still normalized: %v", settings)
	}
	vnext, _ := settings["vnext"].([]any)
	if len(vnext) != 1 {
		t.Fatalf("VLESS outbound has no native vnext: %v", settings)
	}
	inbounds, _ := profile["inbounds"].([]any)
	httpFound := false
	socksPort := float64(0)
	for _, raw := range inbounds {
		inbound, _ := raw.(map[string]any)
		if inbound["protocol"] == "http" && inbound["port"] == float64(10809) {
			httpFound = true
		}
		if inbound["protocol"] == "socks" {
			socksPort, _ = inbound["port"].(float64)
		}
	}
	if !httpFound {
		t.Fatalf("profile has no HTTP inbound on 10810: %v", inbounds)
	}
	if socksPort != float64(10808) {
		t.Fatalf("socks port = %v, want the same 10808 local port as working provider profiles", socksPort)
	}
	user := vnext[0].(map[string]any)["users"].([]any)[0].(map[string]any)
	if user["id"] != "11111111-2222-4333-8444-555555555555" {
		t.Fatalf("vnext user = %v", user)
	}
}

func TestSanitizeHappWhitelistDropsOptionalGeositeCategories(t *testing.T) {
	raw := json.RawMessage(`{
		"dns":{"servers":[{"address":"https://77.88.8.8/dns-query","domains":["domain:gor.cc","geosite:whitelist"]}]},
		"routing":{"rules":[
			{"domain":["geosite:torrent","geosite:win-spy","geosite:category-ads"],"outboundTag":"BLOCK"},
			{"domain":["geosite:torrent"],"outboundTag":"BLOCK"},
			{"network":"tcp","outboundTag":"proxy"},
			{"domain":["geosite:whitelist"],"outboundTag":"DIRECT"},
			{"ip":["geoip:private","geoip:whitelist"],"outboundTag":"DIRECT"}
		]},
		"outbounds":[{"tag":"proxy","protocol":"freedom"}]
	}`)
	clean := sanitizeHappWhitelist(raw)
	var profile map[string]any
	if err := json.Unmarshal(clean, &profile); err != nil {
		t.Fatalf("sanitized profile is invalid JSON: %v", err)
	}
	rules := profile["routing"].(map[string]any)["rules"].([]any)
	if len(rules) != 3 {
		t.Fatalf("rules = %d, want only the empty category-only rules removed", len(rules))
	}
	domains := rules[0].(map[string]any)["domain"].([]any)
	if len(domains) != 1 || domains[0] != "geosite:category-ads" {
		t.Fatalf("domains = %v, want only geosite:category-ads", domains)
	}
	if _, ok := rules[1].(map[string]any)["network"]; !ok {
		t.Fatalf("unrelated routing rule was dropped: %v", rules[1])
	}
	ips := rules[2].(map[string]any)["ip"].([]any)
	if len(ips) != 1 || ips[0] != "geoip:private" {
		t.Fatalf("ips = %v, want only geoip:private", ips)
	}
	dnsServers := profile["dns"].(map[string]any)["servers"].([]any)
	dnsDomains := dnsServers[0].(map[string]any)["domains"].([]any)
	if len(dnsDomains) != 1 || dnsDomains[0] != "domain:gor.cc" {
		t.Fatalf("dns domains = %v, want only domain:gor.cc", dnsDomains)
	}
}
