package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

const happTestTemplate = `{
  "api": {"tag": "api", "services": ["HandlerService", "StatsService"]},
  "inbounds": [{"listen": "127.0.0.1", "port": 62789, "protocol": "tunnel", "settings": {"rewriteAddress": "127.0.0.1"}, "tag": "api"}],
  "outbounds": [
    {"protocol": "freedom", "settings": {}, "tag": "direct"},
    {"protocol": "blackhole", "settings": {}, "tag": "blocked"},
    {"protocol": "freedom", "settings": {}, "tag": "manual"}
  ],
  "policy": {"levels": {"0": {"statsUserDownlink": true, "statsUserUplink": true}}},
  "routing": {
    "domainStrategy": "AsIs",
    "rules": [{"type": "field", "inboundTag": ["api"], "outboundTag": "api"}]
  },
  "stats": {}
}`

func seedHappApplyTest(t *testing.T) int {
	t.Helper()
	setupBulkDB(t)
	if err := (&SettingService{}).saveSetting("xrayTemplateConfig", happTestTemplate); err != nil {
		t.Fatalf("seed xray template: %v", err)
	}
	manual := &model.Inbound{
		UserId: happOwnerUserId(), Remark: "manual", Enable: true, Listen: "127.0.0.1", Port: 18443,
		Protocol: model.Mixed, Settings: `{"auth":"noauth","udp":true}`, Tag: "manual-in",
	}
	if _, _, err := (&InboundService{}).AddInbound(manual); err != nil {
		t.Fatalf("seed manual inbound: %v", err)
	}
	return 0
}

func happTestProfileJSON(remarks, strategy string, extraOutbound bool) json.RawMessage {
	outbounds := []string{
		`{"tag":"proxy","protocol":"freedom","settings":{"domainStrategy":"` + strategy + `"}}`,
		`{"tag":"DIRECT","protocol":"freedom","settings":{}}`,
	}
	if extraOutbound {
		outbounds = append(outbounds, `{"tag":"extra","protocol":"blackhole"}`)
	}
	outbounds = append(outbounds, `{"tag":"BLOCK","protocol":"blackhole"}`)
	profile := `{
		"remarks":"` + remarks + `",
		"inbounds":[{"tag":"socks","port":10808,"listen":"127.0.0.1","protocol":"socks","settings":{"auth":"noauth","udp":true},"sniffing":{"enabled":true,"routeOnly":true,"destOverride":["http","tls"]}}],
		"outbounds":[` + strings.Join(outbounds, ",") + `],
		"routing":{
			"domainStrategy":"IPIfNonMatch",
			"domainMatcher":"hybrid",
			"balancers":[{"tag":"AUTO","selector":["proxy"],"fallbackTag":"DIRECT","strategy":{"type":"leastLoad","settings":{"maxRTT":"2s","expected":1}}}],
			"rules":[{"network":"tcp,udp","balancerTag":"AUTO"}]
		},
		"dns":{"servers":["https://8.8.8.8/dns-query"],"queryStrategy":"UseIPv4"},
		"burstObservatory":{"pingConfig":{"timeout":"5s","interval":"5m"},"subjectSelector":["proxy"]}
	}`
	return json.RawMessage(profile)
}

func seedHappSource(t *testing.T, profiles []json.RawMessage, selected []string) int {
	t.Helper()
	raw, err := json.Marshal(profiles)
	if err != nil {
		t.Fatalf("marshal profiles: %v", err)
	}
	selection, err := json.Marshal(selected)
	if err != nil {
		t.Fatalf("marshal selection: %v", err)
	}
	row := &model.HappProfileSubscription{
		Remark:              "feed",
		Url:                 "https://provider.example/happ.json",
		Enabled:             true,
		UpdateInterval:      3600,
		LastFetchedProfiles: string(raw),
		SelectedProfileIDs:  string(selection),
	}
	if err := database.GetDB().Create(row).Error; err != nil {
		t.Fatalf("create source: %v", err)
	}
	return row.Id
}

func happTemplateMap(t *testing.T) map[string]any {
	t.Helper()
	raw, err := (&SettingService{}).GetXrayConfigTemplate()
	if err != nil {
		t.Fatalf("read template: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("template is not JSON: %v", err)
	}
	return cfg
}

func happTemplateTags(t *testing.T, cfg map[string]any, section string) []string {
	t.Helper()
	var items []any
	switch section {
	case "outbounds":
		items, _ = cfg["outbounds"].([]any)
	case "balancers":
		routing, _ := cfg["routing"].(map[string]any)
		items, _ = routing["balancers"].([]any)
	}
	tags := make([]string, 0, len(items))
	for _, item := range items {
		if object, ok := item.(map[string]any); ok {
			if tag, _ := object["tag"].(string); tag != "" {
				tags = append(tags, tag)
			}
		}
	}
	return tags
}

func happTemplateEntity(t *testing.T, cfg map[string]any, section, tag string) map[string]any {
	t.Helper()
	var items []any
	switch section {
	case "outbounds":
		items, _ = cfg["outbounds"].([]any)
	case "balancers":
		routing, _ := cfg["routing"].(map[string]any)
		items, _ = routing["balancers"].([]any)
	}
	for _, item := range items {
		object, ok := item.(map[string]any)
		if ok && object["tag"] == tag {
			return object
		}
	}
	return nil
}

func happTemplateRules(t *testing.T, cfg map[string]any) []map[string]any {
	t.Helper()
	routing, _ := cfg["routing"].(map[string]any)
	items, _ := routing["rules"].([]any)
	rules := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if object, ok := item.(map[string]any); ok {
			rules = append(rules, object)
		}
	}
	return rules
}

func happInboundTags(t *testing.T) []string {
	t.Helper()
	inbounds, err := (&InboundService{}).GetAllInbounds()
	if err != nil {
		t.Fatalf("list inbounds: %v", err)
	}
	tags := make([]string, 0, len(inbounds))
	for _, inbound := range inbounds {
		tags = append(tags, inbound.Tag)
	}
	return tags
}

// Applying a feed must materialise its outbounds, balancers, rules, DNS,
// observatory and inbounds in the panel, and a second apply of unchanged data
// must not churn any of it.
func TestHappApplyMaterialisesTheFeed(t *testing.T) {
	seedHappApplyTest(t)
	alpha := happTestProfileJSON("Alpha", "UseIP", false)
	beta := happTestProfileJSON("Beta", "UseIP", false)
	ids := happProfileIDs(t, alpha, beta)
	sourceID := seedHappSource(t, []json.RawMessage{alpha, beta}, ids)
	svc := &HappProfileSubscriptionService{}

	first, err := svc.Apply(sourceID)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !first.Changed || first.Outbounds != 6 || first.Balancers != 2 || first.Inbounds != 2 {
		t.Fatalf("first apply = %+v, want 6 outbounds, 2 balancers, 2 inbounds and a change", first)
	}

	cfg := happTemplateMap(t)
	outboundTags := happTemplateTags(t, cfg, "outbounds")
	for _, want := range []string{"Alpha · proxy", "Beta · proxy", "manual", "direct"} {
		if !containsString(outboundTags, want) {
			t.Fatalf("outbounds %v do not contain %q", outboundTags, want)
		}
	}
	if got := happTemplateEntity(t, cfg, "outbounds", "Alpha · BLOCK"); got == nil || got["protocol"] != "blackhole" {
		t.Fatalf("Alpha · BLOCK outbound = %v", got)
	}
	balancer := happTemplateEntity(t, cfg, "balancers", "Alpha · AUTO")
	if balancer == nil {
		t.Fatalf("balancers %v do not contain the namespaced AUTO", happTemplateTags(t, cfg, "balancers"))
	}
	selector, _ := balancer["selector"].([]any)
	if len(selector) != 1 || selector[0] != "Alpha · proxy" {
		t.Fatalf("Alpha · AUTO selector = %v, want [Alpha · proxy]", selector)
	}
	if balancer["fallbackTag"] != "Alpha · DIRECT" {
		t.Fatalf("Alpha · AUTO fallbackTag = %v, want Alpha · DIRECT", balancer["fallbackTag"])
	}

	rules := happTemplateRules(t, cfg)
	if len(rules) != 3 {
		t.Fatalf("rules = %d, want the api rule plus one per profile: %v", len(rules), rules)
	}
	if rules[0]["outboundTag"] != "api" {
		t.Fatalf("first rule = %v, want the panel api rule to stay first", rules[0])
	}
	scoped := readInboundTags(rules[1]["inboundTag"])
	if len(scoped) != 1 || scoped[0] != "Alpha" {
		t.Fatalf("imported rule scope = %v, want [Alpha · socks]", scoped)
	}

	// A client profile's DNS and domain-matching strategy are provider-side
	// choices: applying them here makes every connection on the panel fail.
	if _, ok := cfg["dns"]; ok {
		t.Fatalf("dns = %v, want the panel's own (absent) DNS kept", cfg["dns"])
	}
	burst, _ := cfg["burstObservatory"].(map[string]any)
	subjects, _ := burst["subjectSelector"].([]any)
	if len(subjects) != 2 || subjects[0] != "Alpha · proxy" || subjects[1] != "Beta · proxy" {
		t.Fatalf("burstObservatory subjects = %v", subjects)
	}

	inbounds, err := (&InboundService{}).GetAllInbounds()
	if err != nil {
		t.Fatalf("list inbounds: %v", err)
	}
	ports := map[int]string{}
	for _, inbound := range inbounds {
		switch inbound.Tag {
		case "Alpha", "Beta":
			if inbound.Protocol != model.VLESS {
				t.Fatalf("%s protocol = %q, want a client-capable vless inbound", inbound.Tag, inbound.Protocol)
			}
			if strings.Contains(inbound.Settings, `"clients":[]`) == false {
				t.Fatalf("%s settings = %s, want an empty client list", inbound.Tag, inbound.Settings)
			}
			if other, taken := ports[inbound.Port]; taken {
				t.Fatalf("%s and %s share port %d", inbound.Tag, other, inbound.Port)
			}
			ports[inbound.Port] = inbound.Tag
		}
	}
	if len(ports) != 2 {
		t.Fatalf("inbound tags = %v, want one inbound per profile", happInboundTags(t))
	}

	// The panel must be able to build its running config from what was written:
	// a stream the core refuses would take every inbound down with it.
	if _, err := (&XrayService{}).GetXrayConfig(); err != nil {
		t.Fatalf("GetXrayConfig after apply: %v", err)
	}

	second, err := svc.Apply(sourceID)
	if err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	if second.Changed {
		t.Fatalf("second apply reported changes %+v for an unchanged feed", second)
	}
	if got := len(happTemplateTags(t, happTemplateMap(t), "outbounds")); got != 9 {
		t.Fatalf("outbounds after second apply = %d, want 9", got)
	}
}

// A refresh must update the entities the source already owns by name, add new
// ones, and remove only what the provider itself dropped.
func TestHappApplyUpdatesByNameAndDeletesDroppedEntities(t *testing.T) {
	seedHappApplyTest(t)
	alpha := happTestProfileJSON("Alpha", "UseIP", false)
	beta := happTestProfileJSON("Beta", "UseIP", false)
	ids := happProfileIDs(t, alpha, beta)
	sourceID := seedHappSource(t, []json.RawMessage{alpha, beta}, ids)
	svc := &HappProfileSubscriptionService{}
	if _, err := svc.Apply(sourceID); err != nil {
		t.Fatalf("first Apply: %v", err)
	}

	changedAlpha := happTestProfileJSON("Alpha", "AsIs", true)
	changedBeta := happTestProfileJSON("Beta", "UseIP", false)
	if err := database.GetDB().Model(&model.HappProfileSubscription{}).Where("id = ?", sourceID).
		Update("last_fetched_profiles", string(mustMarshalRaw(t, []json.RawMessage{changedAlpha, changedBeta}))).Error; err != nil {
		t.Fatalf("store refreshed feed: %v", err)
	}

	result, err := svc.Apply(sourceID)
	if err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	if !result.Changed {
		t.Fatal("a feed whose profile changed must report a change")
	}

	cfg := happTemplateMap(t)
	proxy := happTemplateEntity(t, cfg, "outbounds", "Alpha · proxy")
	settings, _ := proxy["settings"].(map[string]any)
	if settings["domainStrategy"] != "AsIs" {
		t.Fatalf("Alpha · proxy was not updated in place: %v", proxy)
	}
	if extra := happTemplateEntity(t, cfg, "outbounds", "Alpha · extra"); extra == nil {
		t.Fatalf("new outbound %q was not created: %v", "Alpha · extra", happTemplateTags(t, cfg, "outbounds"))
	}
	if len(happTemplateTags(t, cfg, "outbounds")) != 10 {
		t.Fatalf("outbounds = %d, want 10 after the new node: %v", len(happTemplateTags(t, cfg, "outbounds")), happTemplateTags(t, cfg, "outbounds"))
	}
}

// Removing a source must take back exactly what it created.
func TestHappDeleteRemovesOnlyOwnedEntities(t *testing.T) {
	seedHappApplyTest(t)
	alpha := happTestProfileJSON("Alpha", "UseIP", false)
	ids := happProfileIDs(t, alpha)
	sourceID := seedHappSource(t, []json.RawMessage{alpha}, ids)
	svc := &HappProfileSubscriptionService{}
	if _, err := svc.Apply(sourceID); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if err := svc.Delete(sourceID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	cfg := happTemplateMap(t)
	tags := happTemplateTags(t, cfg, "outbounds")
	if containsString(tags, "Alpha · proxy") || containsString(tags, "Alpha · DIRECT") {
		t.Fatalf("owned outbounds survived the delete: %v", tags)
	}
	for _, keep := range []string{"manual", "direct", "blocked"} {
		if !containsString(tags, keep) {
			t.Fatalf("outbound %q was removed although this source never owned it: %v", keep, tags)
		}
	}
	if balancers := happTemplateTags(t, cfg, "balancers"); len(balancers) != 0 {
		t.Fatalf("balancers survived the delete: %v", balancers)
	}
	inboundTags := happInboundTags(t)
	if containsString(inboundTags, "Alpha") {
		t.Fatalf("owned inbound survived the delete: %v", inboundTags)
	}
	if !containsString(inboundTags, "manual-in") {
		t.Fatalf("manual inbound was removed: %v", inboundTags)
	}
	var rows int64
	database.GetDB().Model(&model.HappProfileSubscription{}).Where("id = ?", sourceID).Count(&rows)
	if rows != 0 {
		t.Fatalf("source row count = %d, want 0", rows)
	}
}

// A disabled source is inert: nothing is applied and an explicit apply is refused.
func TestHappDisabledSourceIsNotApplied(t *testing.T) {
	seedHappApplyTest(t)
	alpha := happTestProfileJSON("Alpha", "UseIP", false)
	ids := happProfileIDs(t, alpha)
	sourceID := seedHappSource(t, []json.RawMessage{alpha}, ids)
	database.GetDB().Model(&model.HappProfileSubscription{}).Where("id = ?", sourceID).Update("enabled", false)

	if _, err := (&HappProfileSubscriptionService{}).Apply(sourceID); err == nil {
		t.Fatal("Apply on a disabled source returned no error")
	}
	cfg := happTemplateMap(t)
	if containsString(happTemplateTags(t, cfg, "outbounds"), "Alpha · proxy") {
		t.Fatalf("a disabled source still reached the template: %v", happTemplateTags(t, cfg, "outbounds"))
	}
}

func TestHappPlanReportsWithoutWriting(t *testing.T) {
	seedHappApplyTest(t)
	alpha := happTestProfileJSON("Alpha", "UseIP", false)
	beta := happTestProfileJSON("Beta", "UseIP", true)
	ids := happProfileIDs(t, alpha, beta)
	sourceID := seedHappSource(t, []json.RawMessage{alpha, beta}, ids)

	summary, err := (&HappProfileSubscriptionService{}).Plan(sourceID)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if summary.Outbounds != 7 || summary.Balancers != 2 || summary.Inbounds != 2 || summary.Rules != 2 {
		t.Fatalf("plan summary = %+v", summary)
	}
	if got := happInboundTags(t); len(got) != 1 || got[0] != "manual-in" {
		t.Fatalf("Plan created inbounds: %v", got)
	}
	cfg := happTemplateMap(t)
	if containsString(happTemplateTags(t, cfg, "outbounds"), "Alpha · proxy") {
		t.Fatalf("Plan wrote to the template: %v", happTemplateTags(t, cfg, "outbounds"))
	}
}

// An earlier build copied the profile's DNS block and domain matching into the
// panel, which made every connection on the server fail; applying again undoes
// exactly those values while leaving the panel's own monitor settings alone.
func TestHappApplyRemovesProviderGlobals(t *testing.T) {
	seedHappApplyTest(t)
	alpha := happTestProfileJSON("Alpha", "UseIP", false)
	sourceID := seedHappSource(t, []json.RawMessage{alpha}, happProfileIDs(t, alpha))

	cfg := happTemplateMap(t)
	cfg["dns"] = map[string]any{
		"servers":       []any{"https://8.8.8.8/dns-query"},
		"queryStrategy": "UseIPv4",
	}
	routing, _ := cfg["routing"].(map[string]any)
	routing["domainStrategy"] = "IPIfNonMatch"
	routing["domainMatcher"] = "hybrid"
	cfg["burstObservatory"] = map[string]any{
		"pingConfig":      map[string]any{"timeout": "9s", "interval": "9m"},
		"subjectSelector": []any{"panel-subject"},
	}
	encoded, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("encode template: %v", err)
	}
	if err := (&SettingService{}).saveSetting("xrayTemplateConfig", string(encoded)); err != nil {
		t.Fatalf("seed provider globals: %v", err)
	}

	if _, err := (&HappProfileSubscriptionService{}).Apply(sourceID); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	after := happTemplateMap(t)
	if dns, ok := after["dns"]; ok {
		t.Fatalf("provider DNS survived the apply: %v", dns)
	}
	afterRouting, _ := after["routing"].(map[string]any)
	if afterRouting["domainStrategy"] != "AsIs" {
		t.Fatalf("domainStrategy = %v, want the panel default AsIs", afterRouting["domainStrategy"])
	}
	if _, ok := afterRouting["domainMatcher"]; ok {
		t.Fatalf("provider domainMatcher survived: %v", afterRouting["domainMatcher"])
	}
	burst, _ := after["burstObservatory"].(map[string]any)
	if burst == nil {
		t.Fatal("the source's monitor settings were not merged in")
	}
	subjects, _ := burst["subjectSelector"].([]any)
	if !happAnyStringEquals(subjects, "panel-subject") || !happAnyStringEquals(subjects, "Alpha · proxy") {
		t.Fatalf("burstObservatory subjects = %v, want the panel's own subject plus this source's", subjects)
	}
	pingConfig, _ := burst["pingConfig"].(map[string]any)
	if pingConfig["timeout"] != "9s" || pingConfig["interval"] != "9m" {
		t.Fatalf("panel pingConfig was replaced: %v", pingConfig)
	}

	if err := (&HappProfileSubscriptionService{}).Delete(sourceID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	afterDelete := happTemplateMap(t)
	burst, _ = afterDelete["burstObservatory"].(map[string]any)
	if burst == nil {
		t.Fatal("the panel's own observatory block was removed with the source")
	}
	subjects, _ = burst["subjectSelector"].([]any)
	if !happAnyStringEquals(subjects, "panel-subject") || happAnyStringEquals(subjects, "Alpha · proxy") {
		t.Fatalf("burstObservatory subjects after delete = %v, want only the panel's own", subjects)
	}
}

func happAnyStringEquals(values []any, want string) bool {
	for _, value := range values {
		if text, ok := value.(string); ok && text == want {
			return true
		}
	}
	return false
}

// The Inbounds page lists rows for the signed-in panel account only, so an
// imported inbound created without that owner is invisible there even though
// routing already references its tag.
func TestHappApplyOwnsInboundsForThePanelAccount(t *testing.T) {
	seedHappApplyTest(t)
	alpha := happTestProfileJSON("Alpha", "UseIP", false)
	sourceID := seedHappSource(t, []json.RawMessage{alpha}, happProfileIDs(t, alpha))
	if _, err := (&HappProfileSubscriptionService{}).Apply(sourceID); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	owner := happOwnerUserId()
	for name, list := range map[string]func(int) ([]*model.Inbound, error){
		"GetInbounds":     (&InboundService{}).GetInbounds,
		"GetInboundsSlim": (&InboundService{}).GetInboundsSlim,
	} {
		visible, err := list(owner)
		if err != nil {
			t.Fatalf("%s(%d): %v", name, owner, err)
		}
		tags := make([]string, 0, len(visible))
		for _, inbound := range visible {
			tags = append(tags, inbound.Tag)
		}
		if !containsString(tags, "Alpha") {
			t.Fatalf("%s(%d) = %v, want the imported profile inbound", name, owner, tags)
		}
	}
}

// Rows an earlier apply created without an owner must be claimed in place so
// the admin keeps the port they already saw.
func TestHappApplyClaimsOwnerlessInbounds(t *testing.T) {
	seedHappApplyTest(t)
	alpha := happTestProfileJSON("Alpha", "UseIP", false)
	sourceID := seedHappSource(t, []json.RawMessage{alpha}, happProfileIDs(t, alpha))

	orphan := &model.Inbound{
		UserId: 0, Remark: "Alpha", Enable: true,
		Listen: "", Port: 10999, Protocol: model.VLESS,
		Settings:       `{"clients":[],"decryption":"none","encryption":"none","fallbacks":[]}`,
		Sniffing:       `{"enabled":true,"routeOnly":true,"destOverride":["http","tls"]}`,
		StreamSettings: `{"network":"tcp","security":"none"}`,
		Tag:            "Alpha",
	}
	created, _, err := (&InboundService{}).AddInbound(orphan)
	if err != nil {
		t.Fatalf("seed orphan inbound: %v", err)
	}

	if _, err := (&HappProfileSubscriptionService{}).Apply(sourceID); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	var claimed model.Inbound
	if err := databaseGetFirstInbound(created.Tag, &claimed); err != nil {
		t.Fatalf("reload inbound: %v", err)
	}
	if claimed.Id != created.Id {
		t.Fatalf("inbound was recreated (%d -> %d) instead of claimed", created.Id, claimed.Id)
	}
	if claimed.UserId != happOwnerUserId() {
		t.Fatalf("inbound owner = %d, want %d", claimed.UserId, happOwnerUserId())
	}
	if claimed.Port != 10999 {
		t.Fatalf("claim changed the visible port to %d", claimed.Port)
	}
}

// The profile's node shapes the panel inbound: the same transport and SNI the
// Happ client would see, but the panel mints its own REALITY keys and keeps
// them across refreshes so links stay valid.
func TestHappApplyMirrorsNodeStreamIntoTheInbound(t *testing.T) {
	seedHappApplyTest(t)
	profile := happRealityProfileJSON("Reality")
	sourceID := seedHappSource(t, []json.RawMessage{profile}, happProfileIDs(t, profile))
	svc := &HappProfileSubscriptionService{}
	if _, err := svc.Apply(sourceID); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	var inbound model.Inbound
	if err := databaseGetFirstInbound("Reality", &inbound); err != nil {
		t.Fatalf("load inbound: %v", err)
	}
	if inbound.Protocol != model.VLESS {
		t.Fatalf("protocol = %q, want vless", inbound.Protocol)
	}
	var stream map[string]any
	if err := json.Unmarshal([]byte(inbound.StreamSettings), &stream); err != nil {
		t.Fatalf("stream settings: %v", err)
	}
	if stream["network"] != "xhttp" || stream["security"] != "reality" {
		t.Fatalf("stream = %v/%v, want the node's xhttp/reality", stream["network"], stream["security"])
	}
	reality, _ := stream["realitySettings"].(map[string]any)
	if reality == nil {
		t.Fatalf("stream has no realitySettings: %v", stream)
	}
	privateKey := happString(reality["privateKey"])
	if privateKey == "" {
		t.Fatal("reality inbound has no server private key")
	}
	if got := fmt.Sprint(reality["serverNames"]); !strings.Contains(got, "www.example.com") {
		t.Fatalf("serverNames = %s, want the node's server name", got)
	}
	if got := happString(reality["target"]); got != "www.example.com:443" {
		t.Fatalf("target = %q, want www.example.com:443", got)
	}
	settings, _ := reality["settings"].(map[string]any)
	publicKey := happString(settings["publicKey"])
	if publicKey == "" || publicKey == "Tx5yj1bRcOPHkdvT2pIAQ2zh0gQ8m4OPdnzqXJxxV3o" {
		t.Fatalf("publicKey = %q, want a fresh panel key, not the provider's", publicKey)
	}
	shortIDs := fmt.Sprint(reality["shortIds"])

	if _, err := (&XrayService{}).GetXrayConfig(); err != nil {
		t.Fatalf("GetXrayConfig with a REALITY inbound: %v", err)
	}

	second, err := svc.Apply(sourceID)
	if err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	if second.Changed {
		t.Fatalf("second apply reported changes %+v; regenerated keys would break every link", second)
	}
	var reloaded model.Inbound
	if err := databaseGetFirstInbound("Reality", &reloaded); err != nil {
		t.Fatalf("reload inbound: %v", err)
	}
	var reloadedStream map[string]any
	if err := json.Unmarshal([]byte(reloaded.StreamSettings), &reloadedStream); err != nil {
		t.Fatalf("reload stream: %v", err)
	}
	reloadedReality, _ := reloadedStream["realitySettings"].(map[string]any)
	if got := happString(reloadedReality["privateKey"]); got != privateKey {
		t.Fatalf("REALITY private key changed across refresh: %q -> %q", privateKey, got)
	}
	if got := fmt.Sprint(reloadedReality["shortIds"]); got != shortIDs {
		t.Fatalf("REALITY shortIds changed across refresh: %s -> %s", shortIDs, got)
	}
}

func happRealityProfileJSON(remarks string) json.RawMessage {
	return json.RawMessage(`{
		"remarks":"` + remarks + `",
		"inbounds":[{"tag":"socks","port":10808,"listen":"127.0.0.1","protocol":"socks","settings":{"auth":"noauth","udp":true},"sniffing":{"enabled":true,"routeOnly":true,"destOverride":["http","tls"]}}],
		"outbounds":[
			{"tag":"proxy","protocol":"vless","settings":{"vnext":[{"address":"node.example.com","port":443,"users":[{"id":"11111111-1111-4111-8111-111111111111","encryption":"none","flow":""}]}]},"streamSettings":{"network":"xhttp","xhttpSettings":{"mode":"auto","host":"","path":"/media","extra":{"mode":"packet-up","xmux":{"maxConcurrency":"16-32"}}},"security":"reality","realitySettings":{"serverName":"www.example.com","publicKey":"Tx5yj1bRcOPHkdvT2pIAQ2zh0gQ8m4OPdnzqXJxxV3o","shortId":"0123456789abcdef","fingerprint":"chrome"}}},
			{"tag":"DIRECT","protocol":"freedom","settings":{}},
			{"tag":"BLOCK","protocol":"blackhole"}
		],
		"routing":{"balancers":[{"tag":"AUTO","selector":["proxy"],"fallbackTag":"DIRECT"}],"rules":[{"network":"tcp,udp","balancerTag":"AUTO"}]}
	}`)
}

func happProfileIDs(t *testing.T, profiles ...json.RawMessage) []string {
	t.Helper()
	infos, err := inspectHappProfiles(profiles)
	if err != nil {
		t.Fatalf("inspectHappProfiles: %v", err)
	}
	ids := make([]string, 0, len(infos))
	for _, info := range infos {
		ids = append(ids, info.ID)
	}
	return ids
}

func mustMarshalRaw(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return encoded
}
