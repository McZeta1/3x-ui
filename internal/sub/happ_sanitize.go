package sub

import (
	"encoding/json"
	"strings"
)

// These categories are not present in every shipped geosite.dat/geoip.dat.
// Removing them keeps the core startable; the provider's proxy outbounds and
// balancers are untouched.
var unsupportedGeoDomains = []string{
	"geosite:torrent", "geosite:win-spy", "geosite:whitelist",
}

var unsupportedGeoIPs = []string{"geoip:whitelist"}

func sanitizeHappWhitelist(raw json.RawMessage) json.RawMessage {
	var profile map[string]any
	if err := json.Unmarshal(raw, &profile); err != nil {
		return raw
	}
	if dns, ok := profile["dns"].(map[string]any); ok {
		sanitizeHappDNS(dns)
	}
	routing, _ := profile["routing"].(map[string]any)
	rules, _ := routing["rules"].([]any)
	if len(rules) == 0 {
		encoded, err := json.Marshal(profile)
		if err != nil {
			return raw
		}
		return encoded
	}
	keptRules := make([]any, 0, len(rules))
	for _, item := range rules {
		rule, _ := item.(map[string]any)
		if rule == nil {
			continue
		}
		if filterGeoField(rule, "domain", unsupportedGeoDomains) && onlyOutboundSelector(rule) {
			continue
		}
		if filterGeoField(rule, "ip", unsupportedGeoIPs) && onlyOutboundSelector(rule) {
			continue
		}
		keptRules = append(keptRules, rule)
	}
	routing["rules"] = keptRules
	encoded, err := json.Marshal(profile)
	if err != nil {
		return raw
	}
	return encoded
}

// filterGeoField returns true when the field existed and every value was
// removed, so the caller can drop a rule that no longer selects anything.
func sanitizeHappDNS(dns map[string]any) {
	servers, _ := dns["servers"].([]any)
	for _, item := range servers {
		server, _ := item.(map[string]any)
		if server == nil {
			continue
		}
		domains, ok := server["domains"].([]any)
		if !ok {
			continue
		}
		filtered := make([]any, 0, len(domains))
		for _, domain := range domains {
			text, _ := domain.(string)
			if blockedGeoToken(strings.ToLower(strings.TrimSpace(text)), unsupportedGeoDomains) {
				continue
			}
			filtered = append(filtered, domain)
		}
		server["domains"] = filtered
	}
}

func filterGeoField(rule map[string]any, field string, blocked []string) bool {
	value, ok := rule[field]
	if !ok {
		return false
	}
	items, _ := value.([]any)
	out := make([]any, 0, len(items))
	for _, item := range items {
		text, _ := item.(string)
		lower := strings.ToLower(strings.TrimSpace(text))
		if blockedGeoToken(lower, blocked) {
			continue
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		delete(rule, field)
		return true
	}
	rule[field] = out
	return false
}

func blockedGeoToken(value string, blocked []string) bool {
	for _, prefix := range blocked {
		if value == prefix || strings.HasPrefix(value, prefix+"@") {
			return true
		}
	}
	return false
}

func onlyOutboundSelector(rule map[string]any) bool {
	for key := range rule {
		if key != "outboundTag" && key != "balancerTag" && key != "type" {
			return false
		}
	}
	return true
}
