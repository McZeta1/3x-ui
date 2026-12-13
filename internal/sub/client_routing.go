package sub

import (
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"
)

// clientRoutingConfig returns the app-level routing document that must also be
// embedded into full provider profiles, because some clients ignore the
// subscription Routing header once a profile carries its own balancers.
func (a *SUBController) clientRoutingConfig(c *gin.Context) map[string]any {
	if c == nil {
		return nil
	}
	ua := c.GetHeader("User-Agent")
	var raw string
	if IsIncyClient(ua) && a.subIncyEnableRouting && strings.TrimSpace(a.subIncyRoutingRules) != "" {
		if resolved, _, err := resolveIncyRoutingSource(a.subIncyRoutingRules); err == nil {
			raw = resolved
		}
	}
	if raw == "" && a.subEnableRouting && strings.TrimSpace(a.subRoutingRules) != "" {
		if resolved, _, err := resolveRoutingSource(remoteRoutingHapp, a.subRoutingRules); err == nil {
			raw = resolved
		}
	}
	if raw == "" {
		raw = a.subJsonRoutingRules
	}
	return decodeClientRouting(raw)
}

func decodeClientRouting(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "happ://routing/off" || raw == "incy://routing/off" {
		return nil
	}
	payload := raw
	for _, prefix := range []string{
		"happ://routing/onadd/", "happ://routing/add/",
		"incy://routing/onadd/", "incy://routing/add/",
	} {
		if strings.HasPrefix(raw, prefix) {
			payload = strings.TrimPrefix(raw, prefix)
			decoded, err := decodeRoutingBase64(payload)
			if err != nil {
				return nil
			}
			payload = string(decoded)
			break
		}
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(payload), &cfg); err != nil || cfg == nil {
		return nil
	}
	return cfg
}

func (a *SUBController) applyClientRouting(c *gin.Context, raw json.RawMessage) json.RawMessage {
	return applyClientRoutingToProfile(raw, a.clientRoutingConfig(c))
}

// applyClientRoutingToProfile prepends the app's block/proxy/direct selectors
// to a provider profile while keeping its outbounds and balancers intact.
func applyClientRoutingToProfile(raw json.RawMessage, cfg map[string]any) json.RawMessage {
	if len(cfg) == 0 {
		return raw
	}
	var profile map[string]any
	if err := json.Unmarshal(raw, &profile); err != nil || profile == nil {
		return raw
	}
	routing, _ := profile["routing"].(map[string]any)
	if routing == nil {
		routing = map[string]any{}
		profile["routing"] = routing
	}
	rules, _ := routing["rules"].([]any)
	proxyTag := firstBalancerTag(routing)
	if proxyTag == "" {
		proxyTag = "proxy"
	}
	ensureRoutingOutbounds(profile)
	var prepended []any
	order := "block-proxy-direct"
	if value, ok := cfg["RouteOrder"].(string); ok && strings.TrimSpace(value) != "" {
		order = value
	}
	for _, kind := range strings.Split(order, "-") {
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "block":
			prepended = append(prepended, rulesForGeo(cfg, "BlockSites", "BlockIp", "BLOCK", "")...)
		case "proxy":
			prepended = append(prepended, rulesForGeo(cfg, "ProxySites", "ProxyIp", "", proxyTag)...)
		case "direct":
			prepended = append(prepended, rulesForGeo(cfg, "DirectSites", "DirectIp", "DIRECT", "")...)
		}
	}
	if global, ok := cfg["GlobalProxy"].(string); ok && strings.EqualFold(global, "false") && len(prepended) > 0 {
		prepended = append(prepended, map[string]any{"network": "tcp,udp", "outboundTag": "DIRECT", "type": "field"})
	}
	if len(prepended) > 0 {
		routing["rules"] = append(prepended, rules...)
	}
	if strategy, ok := cfg["DomainStrategy"].(string); ok && strings.TrimSpace(strategy) != "" {
		routing["domainStrategy"] = strategy
	}
	applyClientDNS(profile, cfg)
	encoded, err := json.Marshal(profile)
	if err != nil {
		return raw
	}
	return encoded
}

func rulesForGeo(cfg map[string]any, sitesKey, ipsKey, outbound, balancer string) []any {
	var out []any
	if domains := routingGeoStrings(cfg[sitesKey]); len(domains) > 0 {
		rule := map[string]any{"type": "field", "domain": domains}
		if balancer != "" {
			rule["balancerTag"] = balancer
		} else {
			rule["outboundTag"] = outbound
		}
		out = append(out, rule)
	}
	if ips := routingGeoStrings(cfg[ipsKey]); len(ips) > 0 {
		rule := map[string]any{"type": "field", "ip": ips}
		if balancer != "" {
			rule["balancerTag"] = balancer
		} else {
			rule["outboundTag"] = outbound
		}
		out = append(out, rule)
	}
	return out
}

func routingGeoStrings(value any) []any {
	items, _ := value.([]any)
	out := make([]any, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
			out = append(out, text)
		}
	}
	return out
}

func firstBalancerTag(routing map[string]any) string {
	balancers, _ := routing["balancers"].([]any)
	for _, item := range balancers {
		balancer, _ := item.(map[string]any)
		if tag, _ := balancer["tag"].(string); tag != "" {
			return tag
		}
	}
	return ""
}

func ensureRoutingOutbounds(profile map[string]any) {
	outbounds, _ := profile["outbounds"].([]any)
	hasDirect, hasBlock := false, false
	for _, item := range outbounds {
		outbound, _ := item.(map[string]any)
		switch outbound["tag"] {
		case "DIRECT":
			hasDirect = true
		case "BLOCK":
			hasBlock = true
		}
	}
	if !hasDirect {
		outbounds = append(outbounds, map[string]any{"tag": "DIRECT", "protocol": "freedom", "settings": map[string]any{}})
	}
	if !hasBlock {
		outbounds = append(outbounds, map[string]any{"tag": "BLOCK", "protocol": "blackhole", "settings": map[string]any{}})
	}
	profile["outbounds"] = outbounds
}

func applyClientDNS(profile map[string]any, cfg map[string]any) {
	hosts, _ := cfg["DnsHosts"].(map[string]any)
	if len(hosts) == 0 {
		return
	}
	dns, _ := profile["dns"].(map[string]any)
	if dns == nil {
		dns = map[string]any{}
		profile["dns"] = dns
	}
	existing, _ := dns["hosts"].(map[string]any)
	if existing == nil {
		existing = map[string]any{}
	}
	for domain, ip := range hosts {
		existing[domain] = ip
	}
	dns["hosts"] = existing
}
