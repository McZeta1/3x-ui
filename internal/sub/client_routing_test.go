package sub

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestDecodeClientRoutingHappAndIncy(t *testing.T) {
	cfg := map[string]any{
		"RouteOrder":  "block-proxy-direct",
		"DirectSites": []any{"geosite:category-ru", "geosite:whitelist"},
		"ProxySites":  []any{"geosite:youtube"},
		"BlockSites":  []any{"geosite:category-ads"},
	}
	raw, _ := json.Marshal(cfg)
	encoded := base64.StdEncoding.EncodeToString(raw)
	for _, prefix := range []string{"happ://routing/onadd/", "incy://routing/onadd/"} {
		got := decodeClientRouting(prefix + encoded)
		if got["RouteOrder"] != "block-proxy-direct" {
			t.Fatalf("%s decoded = %#v", prefix, got)
		}
	}
}

func TestApplyClientRoutingPrependsRulesAndKeepsBalancers(t *testing.T) {
	profile := json.RawMessage(`{
		"outbounds":[
			{"tag":"proxy","protocol":"vless","settings":{}},
			{"tag":"DIRECT","protocol":"freedom","settings":{}},
			{"tag":"BLOCK","protocol":"blackhole","settings":{}}
		],
		"routing":{
			"balancers":[{"tag":"Main_Balancer","selector":["proxy"]}],
			"rules":[{"type":"field","network":"tcp,udp","balancerTag":"Main_Balancer"}]
		},
		"dns":{"servers":["8.8.8.8"],"hosts":{}}
	}`)
	cfg := map[string]any{
		"RouteOrder":  "block-proxy-direct",
		"DirectSites": []any{"geosite:category-ru", "geosite:whitelist"},
		"ProxySites":  []any{"geosite:youtube"},
		"BlockSites":  []any{"geosite:category-ads"},
		"DnsHosts":    map[string]any{"example.test": "192.0.2.10"},
	}
	clean := applyClientRoutingToProfile(profile, cfg)
	var got map[string]any
	if err := json.Unmarshal(clean, &got); err != nil {
		t.Fatal(err)
	}
	routing := got["routing"].(map[string]any)
	rules := routing["rules"].([]any)
	if len(rules) != 4 {
		t.Fatalf("rules = %d, want block+proxy+direct+provider", len(rules))
	}
	if rules[0].(map[string]any)["outboundTag"] != "BLOCK" {
		t.Fatalf("first rule = %v, want block", rules[0])
	}
	proxyRule := rules[1].(map[string]any)
	if proxyRule["balancerTag"] != "Main_Balancer" {
		t.Fatalf("proxy rule = %v, want the provider balancer", proxyRule)
	}
	if rules[2].(map[string]any)["outboundTag"] != "DIRECT" {
		t.Fatalf("third rule = %v, want direct", rules[2])
	}
	if rules[3].(map[string]any)["balancerTag"] != "Main_Balancer" {
		t.Fatalf("provider fallback rule changed: %v", rules[3])
	}
	dnsHosts := got["dns"].(map[string]any)["hosts"].(map[string]any)
	if dnsHosts["example.test"] != "192.0.2.10" {
		t.Fatalf("dns hosts = %v", dnsHosts)
	}
}

func TestUnifiedHappKeepsRoutingHeaderWithWhitelist(t *testing.T) {
	_, subID := seedHappJsonController(t)
	var source model.HappProfileSubscription
	if err := database.GetDB().Where("enabled = ?", true).First(&source).Error; err != nil {
		t.Fatal(err)
	}
	entity := &model.HappWhitelistProfile{
		SourceId: source.Id, ProfileId: "routing-wl", Remark: "Routing whitelist",
		RawJSON: `{"remarks":"Routing whitelist","outbounds":[{"tag":"proxy","protocol":"freedom","settings":{}}],"routing":{"rules":[]}}`, Enabled: true,
	}
	if err := database.GetDB().Create(entity).Error; err != nil {
		t.Fatal(err)
	}
	var client model.ClientRecord
	if err := database.GetDB().Where("sub_id = ?", subID).First(&client).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.ClientWhitelistProfile{ClientId: client.Id, WhitelistProfileId: entity.Id}).Error; err != nil {
		t.Fatal(err)
	}
	routing := map[string]any{
		"Name": "test", "RouteOrder": "block-proxy-direct",
		"DirectSites": []string{"geosite:whitelist"}, "BlockSites": []string{"geosite:category-ads"},
	}
	payload, _ := json.Marshal(routing)
	deeplink := "happ://routing/onadd/" + base64.StdEncoding.EncodeToString(payload)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	controller := NewSUBController(router.Group("/"),
		WithSUBJsonEnabled(true),
		WithSUBEnableRouting(true),
		WithSUBRoutingRules(deeplink),
	)
	t.Cleanup(controller.Close)
	req := httptest.NewRequest(http.MethodGet, "/sub/"+subID, nil)
	req.Host = "panel.example.com"
	req.Header.Set("User-Agent", "Happ/4.0")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Routing"); got != deeplink {
		t.Fatalf("Routing = %q, want %q", got, deeplink)
	}
}
