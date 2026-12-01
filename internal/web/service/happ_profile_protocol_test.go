package service

import (
	"encoding/json"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func happHysteriaProfileJSON(remarks string) json.RawMessage {
	return json.RawMessage(`{
		"remarks":"` + remarks + `",
		"inbounds":[{"tag":"socks","port":10808,"listen":"127.0.0.1","protocol":"socks","settings":{"udp":true,"auth":"noauth"}}],
		"outbounds":[
			{"tag":"proxy","protocol":"hysteria","settings":{"address":"game.example.com","port":443,"version":2},"streamSettings":{"network":"hysteria","hysteriaSettings":{"version":2,"auth":"provider-auth"},"security":"tls","tlsSettings":{"serverName":"game.example.com","fingerprint":"chrome","alpn":["h3"]}}},
			{"tag":"DIRECT","protocol":"freedom","settings":{}},
			{"tag":"BLOCK","protocol":"blackhole"}
		],
		"routing":{"balancers":[{"tag":"AUTO","selector":["proxy"],"fallbackTag":"DIRECT"}],"rules":[{"network":"tcp,udp","balancerTag":"AUTO"}]}
	}`)
}

// A Hysteria2 node must become a Hysteria2 panel inbound with the same TLS
// transport, not a VLESS inbound that clients cannot use with the provider's
// protocol.
func TestBuildHappPlanMirrorsHysteriaProtocolWithPanelTLS(t *testing.T) {
	profile := mustParseHappProfile(t, string(happHysteriaProfileJSON("Hysteria")))
	plan, err := buildHappPlan([]*happProfileConfig{profile}, happPlanOptions{
		TLSCertFile:   "/panel/cert.pem",
		TLSKeyFile:    "/panel/key.pem",
		TLSServerName: "panel.example.com",
	})
	if err != nil {
		t.Fatalf("buildHappPlan: %v", err)
	}
	if len(plan.Inbounds) != 1 {
		t.Fatalf("inbounds = %d, want 1", len(plan.Inbounds))
	}
	inbound := plan.Inbounds[0]
	if inbound.Protocol != model.Hysteria {
		t.Fatalf("protocol = %q, want hysteria", inbound.Protocol)
	}
	var settings map[string]any
	if err := json.Unmarshal([]byte(inbound.Settings), &settings); err != nil {
		t.Fatalf("settings: %v", err)
	}
	if settings["version"] != float64(2) {
		t.Fatalf("settings.version = %v, want 2", settings["version"])
	}
	var stream map[string]any
	if err := json.Unmarshal([]byte(inbound.StreamSettings), &stream); err != nil {
		t.Fatalf("stream: %v", err)
	}
	if stream["network"] != "hysteria" || stream["security"] != "tls" {
		t.Fatalf("stream = %v/%v, want hysteria/tls", stream["network"], stream["security"])
	}
	tlsSettings, _ := stream["tlsSettings"].(map[string]any)
	if tlsSettings == nil || tlsSettings["serverName"] != "panel.example.com" {
		t.Fatalf("tlsSettings = %v, want the panel host as SNI", stream["tlsSettings"])
	}
	certs, _ := tlsSettings["certificates"].([]any)
	if len(certs) != 1 {
		t.Fatalf("certificates = %v, want the panel certificate", tlsSettings["certificates"])
	}
	cert, _ := certs[0].(map[string]any)
	if cert["certificateFile"] != "/panel/cert.pem" || cert["keyFile"] != "/panel/key.pem" {
		t.Fatalf("certificate = %v, want the panel files", cert)
	}
	alpn, _ := tlsSettings["alpn"].([]any)
	if len(alpn) != 1 || alpn[0] != "h3" {
		t.Fatalf("alpn = %v, want h3", alpn)
	}
}

// Without a panel certificate a Hysteria2 inbound cannot be valid, so the
// plan keeps the outbounds but skips the inbound and its rule.
func TestBuildHappPlanSkipsHysteriaWithoutPanelTLS(t *testing.T) {
	profile := mustParseHappProfile(t, string(happHysteriaProfileJSON("NoTLS")))
	plan, err := buildHappPlan([]*happProfileConfig{profile}, happPlanOptions{})
	if err != nil {
		t.Fatalf("buildHappPlan: %v", err)
	}
	if len(plan.Inbounds) != 0 {
		t.Fatalf("inbounds = %d, want none without a panel certificate", len(plan.Inbounds))
	}
	if len(plan.Rules) != 0 {
		t.Fatalf("rules = %d, want none when the inbound was skipped", len(plan.Rules))
	}
	if !strings.Contains(strings.Join(plan.Warnings, "\n"), "inbound skipped") {
		t.Fatalf("warnings do not explain the skipped inbound: %v", plan.Warnings)
	}
}

// The panel certificate and domain must drive a Hysteria2 inbound, and the
// random port must stay in the published range rather than the provider's 443.
func TestHappApplyCreatesHysteriaInboundWithPanelCertificate(t *testing.T) {
	seedHappApplyTest(t)
	certPath, keyPath := writeTestCertificate(t)
	settings := &SettingService{}
	for key, value := range map[string]string{
		"webDomain":   "golden-fixture.test",
		"webCertFile": certPath,
		"webKeyFile":  keyPath,
	} {
		if err := settings.saveSetting(key, value); err != nil {
			t.Fatalf("save %s: %v", key, err)
		}
	}
	profile := happHysteriaProfileJSON("Hysteria")
	sourceID := seedHappSource(t, []json.RawMessage{profile}, happProfileIDs(t, profile))
	if _, err := (&HappProfileSubscriptionService{}).Apply(sourceID); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	var inbound model.Inbound
	if err := databaseGetFirstInbound("Hysteria", &inbound); err != nil {
		t.Fatalf("load inbound: %v", err)
	}
	if inbound.Protocol != model.Hysteria {
		t.Fatalf("protocol = %q, want hysteria", inbound.Protocol)
	}
	if inbound.Port < happInboundPortMin || inbound.Port > happInboundPortMax {
		t.Fatalf("port = %d, want the allowed %d-%d range", inbound.Port, happInboundPortMin, happInboundPortMax)
	}
	var stream map[string]any
	if err := json.Unmarshal([]byte(inbound.StreamSettings), &stream); err != nil {
		t.Fatalf("stream: %v", err)
	}
	tlsSettings, _ := stream["tlsSettings"].(map[string]any)
	if tlsSettings == nil || tlsSettings["serverName"] != "golden-fixture.test" {
		t.Fatalf("tlsSettings = %v, want the panel domain", stream["tlsSettings"])
	}
	if _, err := (&XrayService{}).GetXrayConfig(); err != nil {
		t.Fatalf("GetXrayConfig with a Hysteria inbound: %v", err)
	}
}

func TestHappApplyReservesPanelAndSubPorts(t *testing.T) {
	seedHappApplyTest(t)
	settings := &SettingService{}
	if err := settings.saveSetting("webPort", "10000"); err != nil {
		t.Fatal(err)
	}
	if err := settings.saveSetting("subPort", "10001"); err != nil {
		t.Fatal(err)
	}
	alpha := happTestProfileJSON("Alpha", "UseIP", false)
	beta := happTestProfileJSON("Beta", "UseIP", false)
	sourceID := seedHappSource(t, []json.RawMessage{alpha, beta}, happProfileIDs(t, alpha, beta))
	if _, err := (&HappProfileSubscriptionService{}).Apply(sourceID); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	var first, second model.Inbound
	if err := databaseGetFirstInbound("Alpha", &first); err != nil {
		t.Fatal(err)
	}
	if err := databaseGetFirstInbound("Beta", &second); err != nil {
		t.Fatal(err)
	}
	for name, port := range map[string]int{"Alpha": first.Port, "Beta": second.Port} {
		if port < happInboundPortMin || port > happInboundPortMax {
			t.Fatalf("%s port = %d, want the allowed range", name, port)
		}
		if port == 10000 || port == 10001 {
			t.Fatalf("%s used a reserved panel/sub port: %d", name, port)
		}
	}
	if first.Port == second.Port {
		t.Fatalf("both inbounds share port %d", first.Port)
	}
}

func TestHappEmptySelectionRemovesAllOwnedEntities(t *testing.T) {
	seedHappApplyTest(t)
	alpha := happTestProfileJSON("Alpha", "UseIP", false)
	sourceID := seedHappSource(t, []json.RawMessage{alpha}, happProfileIDs(t, alpha))
	svc := &HappProfileSubscriptionService{}
	if _, err := svc.Apply(sourceID); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	before := happTemplateMap(t)
	burst, _ := before["burstObservatory"].(map[string]any)
	if burst == nil || !happAnyStringEquals(burst["subjectSelector"].([]any), "Alpha · proxy") {
		t.Fatalf("apply did not register the observatory subject: %v", before["burstObservatory"])
	}

	if err := svc.SetSelection(sourceID, []string{}, nil); err != nil {
		t.Fatalf("SetSelection empty: %v", err)
	}
	after := happTemplateMap(t)
	for _, tag := range []string{"Alpha · proxy", "Alpha · DIRECT", "Alpha · BLOCK"} {
		if containsString(happTemplateTags(t, after, "outbounds"), tag) {
			t.Fatalf("outbound %q survived an empty selection: %v", tag, happTemplateTags(t, after, "outbounds"))
		}
	}
	if balancers := happTemplateTags(t, after, "balancers"); len(balancers) != 0 {
		t.Fatalf("balancers survived an empty selection: %v", balancers)
	}
	if inbounds := happInboundTags(t); containsString(inbounds, "Alpha") {
		t.Fatalf("inbound survived an empty selection: %v", inbounds)
	}
	if after["burstObservatory"] != nil {
		t.Fatalf("observatory block survived an empty selection: %v", after["burstObservatory"])
	}
	var row model.HappProfileSubscription
	if err := databaseGetRow(sourceID, &row); err != nil {
		t.Fatal(err)
	}
	if len(decodeSelectedHappIDs(row.SelectedProfileIDs)) != 0 {
		t.Fatalf("stored selection = %q, want empty", row.SelectedProfileIDs)
	}
	if !decodeHappApplyState(row.ApplyState).empty() {
		t.Fatalf("stored apply state = %q, want empty", row.ApplyState)
	}
}

func TestHappSourcesUseDistinctNamespacesAndDeleteIsolated(t *testing.T) {
	seedHappApplyTest(t)
	alpha := happTestProfileJSON("Alpha", "UseIP", false)
	first := seedHappSource(t, []json.RawMessage{alpha}, happProfileIDs(t, alpha))
	second := seedHappSource(t, []json.RawMessage{alpha}, happProfileIDs(t, alpha))
	firstTag := "feed #" + strconv.Itoa(first) + " · Alpha · proxy"
	secondTag := "feed #" + strconv.Itoa(second) + " · Alpha · proxy"
	svc := &HappProfileSubscriptionService{}
	for _, id := range []int{first, second} {
		if _, err := svc.Apply(id); err != nil {
			t.Fatalf("Apply(%d): %v", id, err)
		}
	}
	tags := happTemplateTags(t, happTemplateMap(t), "outbounds")
	if !containsString(tags, firstTag) || !containsString(tags, secondTag) {
		t.Fatalf("outbounds = %v, want both source namespaces", tags)
	}
	if err := svc.Delete(first); err != nil {
		t.Fatalf("Delete first: %v", err)
	}
	after := happTemplateTags(t, happTemplateMap(t), "outbounds")
	if containsString(after, firstTag) || !containsString(after, secondTag) {
		t.Fatalf("outbounds after deleting the first source = %v", after)
	}
	if inbounds := happInboundTags(t); !containsString(inbounds, "feed #"+strconv.Itoa(second)+" · Alpha") {
		t.Fatalf("the second source's inbound was removed: %v", inbounds)
	}
}

func TestHappPortAvailableRejectsSystemBoundPort(t *testing.T) {
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	if happPortAvailable(port) {
		t.Fatalf("port %d is held by another process but was reported free", port)
	}
}

func TestHappApplyPreservesClientsOnRefresh(t *testing.T) {
	seedHappApplyTest(t)
	alpha := happTestProfileJSON("Alpha", "UseIP", false)
	sourceID := seedHappSource(t, []json.RawMessage{alpha}, happProfileIDs(t, alpha))
	svc := &HappProfileSubscriptionService{}
	if _, err := svc.Apply(sourceID); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	const clientEmail = "keep@example.com"
	settings := `{"clients":[{"id":"11111111-1111-4111-8111-111111111111","email":"` + clientEmail + `","enable":true,"subId":"keep-sub"}],"decryption":"none","encryption":"none"}`
	if err := database.GetDB().Model(&model.Inbound{}).Where("tag = ?", "Alpha").
		Updates(map[string]any{"settings": settings, "remark": "Old"}).Error; err != nil {
		t.Fatalf("seed client: %v", err)
	}
	if _, err := svc.Apply(sourceID); err != nil {
		t.Fatalf("refresh Apply: %v", err)
	}
	var inbound model.Inbound
	if err := databaseGetFirstInbound("Alpha", &inbound); err != nil {
		t.Fatalf("reload inbound: %v", err)
	}
	var parsed struct {
		Clients []struct {
			Email string `json:"email"`
		} `json:"clients"`
	}
	if err := json.Unmarshal([]byte(inbound.Settings), &parsed); err != nil {
		t.Fatalf("settings: %v", err)
	}
	if len(parsed.Clients) != 1 || parsed.Clients[0].Email != clientEmail {
		t.Fatalf("clients after refresh = %+v, want %s preserved", parsed.Clients, clientEmail)
	}
}
