package service

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func loadHappProfileFixture(t *testing.T, name string) json.RawMessage {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	if !json.Valid(content) {
		t.Fatalf("fixture %s is not valid JSON", name)
	}
	return content
}

// The real provider feed carries sections the panel never had a Happ path for:
// this pins that the parser reads every one of them instead of only outbounds.
func TestParseHappProfileReadsEverySection(t *testing.T) {
	profile, err := parseHappProfile(loadHappProfileFixture(t, "happ_profile_autobrute.json"))
	if err != nil {
		t.Fatalf("parseHappProfile: %v", err)
	}
	if !strings.Contains(profile.Remarks, "Авто") {
		t.Fatalf("remarks = %q, want the profile name", profile.Remarks)
	}
	if got, want := len(profile.Outbounds), 21; got != want {
		t.Fatalf("outbounds = %d, want %d", got, want)
	}
	if got, want := len(profile.Inbounds), 2; got != want {
		t.Fatalf("inbounds = %d, want %d", got, want)
	}
	if got, want := len(profile.Balancers), 2; got != want {
		t.Fatalf("balancers = %d, want %d", got, want)
	}
	if got, want := len(profile.Rules), 13; got != want {
		t.Fatalf("routing rules = %d, want %d", got, want)
	}
	if len(profile.DNS) == 0 {
		t.Fatal("dns section was not read")
	}
	if len(profile.BurstObservatory) == 0 {
		t.Fatal("burstObservatory section was not read")
	}
	if profile.DomainStrategy != "IPIfNonMatch" || profile.DomainMatcher != "hybrid" {
		t.Fatalf("routing strategy = %q/%q, want IPIfNonMatch/hybrid", profile.DomainStrategy, profile.DomainMatcher)
	}
	if profile.Inbounds[0].Protocol != "socks" || profile.Inbounds[0].Port != 10808 {
		t.Fatalf("first inbound = %q/%d, want socks/10808", profile.Inbounds[0].Protocol, profile.Inbounds[0].Port)
	}
}

// Every imported entity must live under the profile's own namespace, because
// all 24 profiles of the feed reuse proxy, DIRECT, BLOCK and AUTO.
func TestBuildHappPlanNamespacesRealProfile(t *testing.T) {
	profile, err := parseHappProfile(loadHappProfileFixture(t, "happ_profile_autobrute.json"))
	if err != nil {
		t.Fatalf("parseHappProfile: %v", err)
	}
	plan, err := buildHappPlan([]*happProfileConfig{profile}, happPlanOptions{
		TLSCertFile: "/etc/x-ui/cert.pem",
		TLSKeyFile:  "/etc/x-ui/key.pem",
	})
	if err != nil {
		t.Fatalf("buildHappPlan: %v", err)
	}
	prefix := profile.Remarks + happProfileTagSeparator

	if got, want := len(plan.Outbounds), 20; got != want {
		t.Fatalf("planned outbounds = %d, want %d (the loopback targets a missing inbound)", got, want)
	}
	for _, entity := range plan.Outbounds {
		if !strings.HasPrefix(entity.Tag, prefix) {
			t.Fatalf("outbound tag %q is not namespaced with %q", entity.Tag, prefix)
		}
	}
	for _, entity := range plan.Outbounds {
		if strings.HasSuffix(entity.Tag, "YT_AUTO_FALLBACK") {
			t.Fatalf("loopback outbound %q was imported; it points at an inbound the profile does not define", entity.Tag)
		}
	}
	if got, want := len(plan.Inbounds), 1; got != want {
		t.Fatalf("planned inbounds = %d, want %d (one client-capable inbound per profile)", got, want)
	}
	inbound := plan.Inbounds[0]
	if inbound.Tag != profile.Remarks || inbound.Remark != profile.Remarks {
		t.Fatalf("inbound tag/remark = %q/%q, want the profile name %q", inbound.Tag, inbound.Remark, profile.Remarks)
	}
	if inbound.Protocol != model.VLESS {
		t.Fatalf("inbound protocol = %q, want vless", inbound.Protocol)
	}
	var stream map[string]any
	if err := json.Unmarshal([]byte(inbound.StreamSettings), &stream); err != nil {
		t.Fatalf("inbound stream settings: %v", err)
	}
	if stream["network"] != "xhttp" {
		t.Fatalf("inbound network = %v, want the node's xhttp transport", stream["network"])
	}
	if stream["security"] != "tls" {
		t.Fatalf("inbound security = %v, want tls", stream["security"])
	}
	tlsSettings, _ := stream["tlsSettings"].(map[string]any)
	if tlsSettings == nil || tlsSettings["serverName"] == "" {
		t.Fatalf("inbound tlsSettings = %v, want the node's server name", stream["tlsSettings"])
	}
	if certificates, _ := tlsSettings["certificates"].([]any); len(certificates) != 1 {
		t.Fatalf("inbound certificates = %v, want the panel default certificate", tlsSettings["certificates"])
	}

	inboundTags := map[string]bool{}
	for _, entity := range plan.Inbounds {
		inboundTags[entity.Tag] = true
	}
	for _, entity := range plan.Balancers {
		if !strings.HasPrefix(entity.Tag, prefix) {
			t.Fatalf("balancer tag %q is not namespaced", entity.Tag)
		}
		var balancer map[string]any
		if err := json.Unmarshal(entity.Raw, &balancer); err != nil {
			t.Fatalf("balancer %q raw: %v", entity.Tag, err)
		}
		selector, _ := balancer["selector"].([]any)
		if len(selector) == 0 {
			t.Fatalf("balancer %q has no selector", entity.Tag)
		}
		for _, entry := range selector {
			if !strings.HasPrefix(entry.(string), prefix) {
				t.Fatalf("balancer %q selector %q is not namespaced", entity.Tag, entry)
			}
		}
		if strings.HasSuffix(entity.Tag, "YT_AUTO") {
			if got := balancer["fallbackTag"].(string); got != prefix+"DIRECT" {
				t.Fatalf("YT_AUTO fallbackTag = %q, want %q", got, prefix+"DIRECT")
			}
		}
	}
	if got, want := len(plan.Rules), 12; got != want {
		t.Fatalf("planned rules = %d, want %d (the fallback-inbound rule cannot be scoped)", got, want)
	}
	for _, rule := range plan.Rules {
		tags := readInboundTags(rule.Rule["inboundTag"])
		if len(tags) == 0 {
			t.Fatalf("rule %v was imported without an inbound scope", rule.Rule)
		}
		for _, tag := range tags {
			if !inboundTags[tag] {
				t.Fatalf("rule references %q, which is not one of the profile's panel inbounds", tag)
			}
		}
		target, _ := rule.Rule["balancerTag"].(string)
		if target == "" {
			target, _ = rule.Rule["outboundTag"].(string)
		}
		if !strings.HasPrefix(target, prefix) {
			t.Fatalf("rule target %q is not namespaced", target)
		}
	}
	if len(plan.Warnings) == 0 {
		t.Fatal("dropping the loopback must be reported")
	}
}

// Two profiles of one feed share every tag; the namespaced plan must not let
// one profile's rules, balancers or selectors reach the other's nodes.
func TestBuildHappPlanKeepsSharedTagsApart(t *testing.T) {
	alpha := mustParseHappProfile(t, `{
		"remarks":"Alpha",
		"inbounds":[{"tag":"socks","port":10808,"listen":"127.0.0.1","protocol":"socks","settings":{"auth":"noauth","udp":true}}],
		"outbounds":[
			{"tag":"proxy","protocol":"freedom","settings":{}},
			{"tag":"DIRECT","protocol":"freedom","settings":{}},
			{"tag":"BLOCK","protocol":"blackhole"}
		],
		"routing":{
			"balancers":[{"tag":"AUTO","selector":["proxy"],"fallbackTag":"DIRECT"}],
			"rules":[{"network":"tcp,udp","balancerTag":"AUTO"}]
		}
	}`)
	beta := mustParseHappProfile(t, `{
		"remarks":"Beta",
		"inbounds":[{"tag":"socks","port":10808,"listen":"127.0.0.1","protocol":"socks","settings":{"auth":"noauth","udp":true}}],
		"outbounds":[
			{"tag":"proxy","protocol":"freedom","settings":{}},
			{"tag":"DIRECT","protocol":"freedom","settings":{}},
			{"tag":"BLOCK","protocol":"blackhole"}
		],
		"routing":{
			"balancers":[{"tag":"AUTO","selector":["proxy"],"fallbackTag":"DIRECT"}],
			"rules":[{"network":"tcp,udp","balancerTag":"AUTO"}]
		}
	}`)

	plan, err := buildHappPlan([]*happProfileConfig{alpha, beta}, happPlanOptions{})
	if err != nil {
		t.Fatalf("buildHappPlan: %v", err)
	}
	if got, want := len(plan.Outbounds), 6; got != want {
		t.Fatalf("outbounds = %d, want %d", got, want)
	}
	if got, want := len(plan.Balancers), 2; got != want {
		t.Fatalf("balancers = %d, want %d", got, want)
	}
	if plan.Balancers[0].Tag != "Alpha"+happProfileTagSeparator+"AUTO" {
		t.Fatalf("first balancer = %q", plan.Balancers[0].Tag)
	}
	if plan.Balancers[1].Tag != "Beta"+happProfileTagSeparator+"AUTO" {
		t.Fatalf("second balancer = %q", plan.Balancers[1].Tag)
	}
	if len(plan.Rules) != 2 {
		t.Fatalf("rules = %d, want 2", len(plan.Rules))
	}
	if got, want := len(plan.Inbounds), 2; got != want {
		t.Fatalf("inbounds = %d, want one per profile (%d)", got, want)
	}
	if plan.Inbounds[0].Tag != "Alpha" || plan.Inbounds[1].Tag != "Beta" {
		t.Fatalf("inbound tags = %q/%q, want the profile names", plan.Inbounds[0].Tag, plan.Inbounds[1].Tag)
	}
	for i, profile := range []string{"Alpha", "Beta"} {
		rule := plan.Rules[i].Rule
		scoped := readInboundTags(rule["inboundTag"])
		if len(scoped) != 1 || scoped[0] != profile {
			t.Fatalf("%s rule scope = %v, want [%s]", profile, scoped, profile)
		}
		if got, want := rule["balancerTag"], profile+happProfileTagSeparator+"AUTO"; got != want {
			t.Fatalf("%s rule balancerTag = %v, want %v", profile, got, want)
		}
	}
}

// A rule aimed at an outbound the plan dropped must be dropped with the
// outbound, not left in the routing table pointing at nothing.
func TestHappRewriteRuleDropsDanglingTargets(t *testing.T) {
	rule := map[string]any{"type": "field", "domain": []any{"geosite:youtube"}, "outboundTag": "missing"}
	rewritten, reason := happRewriteRule(rule, "P · ", map[string]string{"socks": "P · socks"}, map[string]string{"proxy": "P · proxy"}, nil, []string{"P · socks"})
	if reason == "" {
		t.Fatalf("rewritten rule = %v, want it dropped", rewritten)
	}
	if !strings.Contains(reason, "missing") {
		t.Fatalf("reason = %q, want the missing tag named", reason)
	}
}

// The feed ships 24 profiles that all reuse the same tags; the plan must keep
// every one of them distinct and complete.
func TestBuildHappPlanScalesToEveryProfileOfTheFeed(t *testing.T) {
	raw := loadHappProfileFixture(t, "happ_profile_autobrute.json")
	profiles := make([]*happProfileConfig, 0, 24)
	for i := 1; i <= 24; i++ {
		profile, err := parseHappProfile(raw)
		if err != nil {
			t.Fatalf("parseHappProfile: %v", err)
		}
		profile.Remarks = fmt.Sprintf("Profile %02d", i)
		profiles = append(profiles, profile)
	}

	plan, err := buildHappPlan(profiles, happPlanOptions{TLSCertFile: "/cert.pem", TLSKeyFile: "/key.pem"})
	if err != nil {
		t.Fatalf("buildHappPlan: %v", err)
	}
	if got, want := len(plan.Outbounds), 480; got != want {
		t.Fatalf("outbounds = %d, want %d", got, want)
	}
	if got, want := len(plan.Balancers), 48; got != want {
		t.Fatalf("balancers = %d, want %d", got, want)
	}
	if got, want := len(plan.Rules), 288; got != want {
		t.Fatalf("rules = %d, want %d", got, want)
	}
	if got, want := len(plan.Inbounds), 24; got != want {
		t.Fatalf("inbounds = %d, want one per profile (%d)", got, want)
	}
	seenInbounds := make(map[string]bool, len(plan.Inbounds))
	for _, entity := range plan.Inbounds {
		if seenInbounds[entity.Tag] {
			t.Fatalf("duplicate inbound tag %q", entity.Tag)
		}
		seenInbounds[entity.Tag] = true
	}
	seen := make(map[string]bool, len(plan.Outbounds))
	for _, entity := range plan.Outbounds {
		if seen[entity.Tag] {
			t.Fatalf("duplicate outbound tag %q", entity.Tag)
		}
		seen[entity.Tag] = true
	}
	if len(observatorySubjects(plan.BurstObservatory)) != 48 {
		t.Fatalf("burstObservatory subjects = %d, want 48", len(observatorySubjects(plan.BurstObservatory)))
	}
}

// Whatever the provider sends must survive the panel's own template validator,
// otherwise the apply would leave the core unable to start.
func TestHappPlanPassesPanelTemplateValidation(t *testing.T) {
	profile, err := parseHappProfile(loadHappProfileFixture(t, "happ_profile_autobrute.json"))
	if err != nil {
		t.Fatalf("parseHappProfile: %v", err)
	}
	plan, err := buildHappPlan([]*happProfileConfig{profile}, happPlanOptions{})
	if err != nil {
		t.Fatalf("buildHappPlan: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(defaultXrayTemplateForTest(t)), &cfg); err != nil {
		t.Fatalf("parse template: %v", err)
	}
	happApplyPlanToTemplate(cfg, plan, happApplyState{}, &HappApplyResult{})
	encoded, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("encode template: %v", err)
	}
	if err := (&XraySettingService{}).CheckXrayConfig(string(encoded)); err != nil {
		t.Fatalf("the imported profile does not pass panel validation: %v", err)
	}
}

// A template without geodata rules: the panel's stock "direct" outbound carries
// geoip:private finalRules, which the core cannot build without geoip.dat.
func defaultXrayTemplateForTest(t *testing.T) string {
	t.Helper()
	return `{
		"inbounds": [{"listen": "127.0.0.1", "port": 62789, "protocol": "tunnel", "settings": {"rewriteAddress": "127.0.0.1"}, "tag": "api"}],
		"outbounds": [
			{"tag": "direct", "protocol": "freedom", "settings": {}},
			{"tag": "blocked", "protocol": "blackhole"}
		],
		"routing": {"domainStrategy": "AsIs", "rules": [{"type": "field", "inboundTag": ["api"], "outboundTag": "api"}]}
	}`
}

func observatorySubjects(raw json.RawMessage) []string {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil
	}
	values, _ := obj["subjectSelector"].([]any)
	out := make([]string, 0, len(values))
	for _, value := range values {
		if text, ok := value.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

// A geosite/geoip token the installed databases cannot resolve makes the core
// refuse to start, so the plan must drop those tokens instead of emitting them.
func TestBuildHappPlanDropsUnavailableGeodata(t *testing.T) {
	validator := func(_ bool, tokens []string) []GeodataTokenIssue {
		issues := make([]GeodataTokenIssue, 0, len(tokens))
		for _, token := range tokens {
			if strings.Contains(token, "missing") {
				issues = append(issues, GeodataTokenIssue{Token: token, Reason: geodataReasonFileMissing})
			}
		}
		return issues
	}
	profile := mustParseHappProfile(t, `{
		"remarks":"Geo",
		"inbounds":[{"tag":"socks","port":10808,"protocol":"socks"}],
		"outbounds":[
			{"tag":"proxy","protocol":"freedom","settings":{}},
			{"tag":"DIRECT","protocol":"freedom","settings":{}},
			{"tag":"BLOCK","protocol":"blackhole"}
		],
		"routing":{
			"balancers":[{"tag":"AUTO","selector":["proxy"],"fallbackTag":"DIRECT"}],
			"rules":[
				{"domain":["geosite:missing","domain:keep.example"],"outboundTag":"DIRECT"},
				{"domain":["geosite:missing"],"outboundTag":"BLOCK"},
				{"ip":["geoip:missing","geoip:private"],"outboundTag":"DIRECT"}
			]
		},
		"dns":{"servers":[
			"8.8.8.8",
			{"address":"77.88.8.8","domains":["geosite:missing"],"skipFallback":true},
			{"address":"1.1.1.1","domains":["geosite:missing","domain:keep.example"],"skipFallback":true}
		]}
	}`)
	plan, err := buildHappPlan([]*happProfileConfig{profile}, happPlanOptions{ValidateTokens: validator})
	if err != nil {
		t.Fatalf("buildHappPlan: %v", err)
	}
	if got, want := len(plan.Rules), 2; got != want {
		t.Fatalf("rules = %d, want %d: %v", got, want, plan.Rules)
	}
	first := plan.Rules[0].Rule
	domains, _ := first["domain"].([]any)
	if len(domains) != 1 || domains[0] != "domain:keep.example" {
		t.Fatalf("first rule domain = %v, want only the plain domain", first["domain"])
	}
	second := plan.Rules[1].Rule
	ips, _ := second["ip"].([]any)
	if len(ips) != 1 || ips[0] != "geoip:private" {
		t.Fatalf("second rule ip = %v, want only geoip:private", second["ip"])
	}

	var dns struct {
		Servers []any `json:"servers"`
	}
	if err := json.Unmarshal(plan.DNS, &dns); err != nil {
		t.Fatalf("dns: %v", err)
	}
	if len(dns.Servers) != 2 {
		t.Fatalf("dns servers = %v, want the plain server plus the partially kept one", dns.Servers)
	}
	kept, _ := dns.Servers[1].(map[string]any)
	if got := fmt.Sprint(kept["domains"]); !strings.Contains(got, "domain:keep.example") {
		t.Fatalf("kept dns server domains = %v", kept["domains"])
	}
	if _, ok := kept["domains"].([]any); !ok || len(kept["domains"].([]any)) != 1 {
		t.Fatalf("kept dns server domains = %v, want only the plain domain", kept["domains"])
	}

	joined := strings.Join(plan.Warnings, "\n")
	if !strings.Contains(joined, "geosite:missing") {
		t.Fatalf("warnings do not name the dropped token: %v", plan.Warnings)
	}
}

func mustParseHappProfile(t *testing.T, raw string) *happProfileConfig {
	t.Helper()
	profile, err := parseHappProfile(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("parseHappProfile: %v", err)
	}
	return profile
}
