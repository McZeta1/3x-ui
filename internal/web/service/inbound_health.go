package service

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	xlink "github.com/mhsanaei/3x-ui/v3/internal/util/link"
)

const (
	inboundProbeTimeout  = 5 * time.Second
	inboundProbeWorkers  = 8
	inboundProbeDeadline = 90 * time.Second
)

// InboundHealthProbe is one inbound's reachability result.
type InboundHealthProbe struct {
	InboundID  int
	Remark     string
	Protocol   model.Protocol
	Address    string
	Checked    bool
	Healthy    bool
	LatencyMs  int64
	Error      string
	SkipReason string
}

// InboundHealthReport is one sweep over the enabled subscription inbounds.
type InboundHealthReport struct {
	CheckedAt time.Time
	Total     int
	Checked   int
	Healthy   int
	Skipped   int
	Percent   float64
	Probes    []InboundHealthProbe
}

type InboundHealthService struct {
	settingService SettingService
	inboundService InboundService
	serverService  ServerService
}

type healthEndpoint struct {
	address string
	port    int
	tls     bool
	sni     string
}

type healthPlan struct {
	inbound    *model.Inbound
	email      string
	endpoints  []healthEndpoint
	skipReason string
}

// CheckInbounds probes the endpoint a client would connect to for every
// enabled inbound included in subscriptions.
func (s *InboundHealthService) CheckInbounds() (*InboundHealthReport, error) {
	inbounds, err := s.inboundService.GetAllInbounds()
	if err != nil {
		return nil, err
	}
	host := s.healthHost()
	plans := make([]healthPlan, 0, len(inbounds))
	for _, inbound := range inbounds {
		if inbound == nil || !inbound.Enable || inbound.ExcludeFromSub {
			continue
		}
		email := ""
		for _, client := range inbound.ClientStats {
			if client.Enable {
				email = strings.TrimSpace(client.Email)
				if email != "" {
					break
				}
			}
		}
		plan := healthPlan{inbound: inbound, email: email}
		if email == "" {
			plan.skipReason = "нет включённых клиентов в подписке"
			plans = append(plans, plan)
			continue
		}
		links := s.inboundService.GetInboundClientLinks(host, inbound, email)
		if len(links) == 0 {
			plan.skipReason = "нет ссылок для клиента"
			plans = append(plans, plan)
			continue
		}
		plan.endpoints, plan.skipReason = healthEndpoints(links)
		plans = append(plans, plan)
	}

	report := &InboundHealthReport{CheckedAt: time.Now(), Probes: make([]InboundHealthProbe, len(plans))}
	ctx, cancel := context.WithTimeout(context.Background(), inboundProbeDeadline)
	defer cancel()
	sem := make(chan struct{}, inboundProbeWorkers)
	var wg sync.WaitGroup
	for i := range plans {
		plan := plans[i]
		probe := InboundHealthProbe{
			InboundID: plan.inbound.Id,
			Remark:    plan.inbound.Remark,
			Protocol:  plan.inbound.Protocol,
		}
		if len(plan.endpoints) == 0 {
			probe.SkipReason = plan.skipReason
			report.Probes[i] = probe
			continue
		}
		probe.Checked = true
		probe.Address = formatHealthEndpoint(plan.endpoints[0])
		report.Probes[i] = probe
		wg.Add(1)
		go func(index int, endpoints []healthEndpoint) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			for _, endpoint := range endpoints {
				latency, err := probeHealthEndpoint(ctx, endpoint)
				if err == nil {
					report.Probes[index].Healthy = true
					report.Probes[index].LatencyMs = latency.Milliseconds()
					return
				}
				if report.Probes[index].Error == "" {
					report.Probes[index].Error = err.Error()
				}
			}
		}(i, plan.endpoints)
	}
	wg.Wait()

	for _, probe := range report.Probes {
		report.Total++
		switch {
		case !probe.Checked:
			report.Skipped++
		case probe.Healthy:
			report.Checked++
			report.Healthy++
		default:
			report.Checked++
		}
	}
	if report.Checked > 0 {
		report.Percent = float64(report.Healthy) * 100 / float64(report.Checked)
	}
	return report, nil
}

func (s *InboundHealthService) healthHost() string {
	if domain, err := s.settingService.GetSubDomain(); err == nil {
		if host := extractHostname(strings.TrimSpace(domain)); host != "" {
			return host
		}
	}
	if domain, err := s.settingService.GetWebDomain(); err == nil {
		if host := extractHostname(strings.TrimSpace(domain)); host != "" {
			return host
		}
	}
	s.serverService.resolvePublicIPs()
	if ipv4, ipv6 := s.serverService.publicIPs(); ipv4 != "" && ipv4 != "N/A" {
		return ipv4
	} else if ipv6 != "" && ipv6 != "N/A" {
		return ipv6
	}
	return ""
}

func healthEndpoints(links []string) ([]healthEndpoint, string) {
	var out []healthEndpoint
	seen := map[string]bool{}
	reason := ""
	for _, raw := range links {
		endpoints, why := healthEndpointsFromLink(raw)
		if len(endpoints) == 0 {
			if reason == "" {
				reason = why
			}
			continue
		}
		for _, endpoint := range endpoints {
			key := net.JoinHostPort(endpoint.address, strconv.Itoa(endpoint.port)) + fmt.Sprintf("/%t/%s", endpoint.tls, endpoint.sni)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, endpoint)
		}
	}
	if len(out) == 0 && reason == "" {
		reason = "не удалось определить адрес"
	}
	return out, reason
}

func healthEndpointsFromLink(raw string) ([]healthEndpoint, string) {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.HasPrefix(lower, "hysteria2://"), strings.HasPrefix(lower, "hy2://"),
		strings.HasPrefix(lower, "wireguard://"), strings.HasPrefix(lower, "wg://"),
		strings.HasPrefix(lower, "vpn://"), strings.HasPrefix(lower, "tuic://"),
		strings.HasPrefix(lower, "masque://"):
		return nil, "UDP-протокол не проверяется по TCP"
	}
	res, err := xlink.ParseLink(raw)
	if err == nil {
		settings, _ := res.Outbound["settings"].(map[string]any)
		address, port := addressFromSettings(settings)
		if address != "" && port > 0 {
			stream, _ := res.Outbound["streamSettings"].(map[string]any)
			security := strings.ToLower(stringFromMap(stream, "security"))
			tls := security == "tls" || security == "reality" || security == "xtls"
			sni := ""
			if tlsSettings, ok := stream["tlsSettings"].(map[string]any); ok {
				sni = stringFromMap(tlsSettings, "serverName")
			}
			if sno, ok := stream["realitySettings"].(map[string]any); ok && sni == "" {
				sni = stringFromMap(sno, "serverName")
			}
			if sni == "" {
				sni = address
			}
			return []healthEndpoint{{address: address, port: port, tls: tls, sni: sni}}, ""
		}
	}
	u, parseErr := url.Parse(strings.TrimSpace(raw))
	if parseErr == nil && u.Hostname() != "" {
		port := 0
		if rawPort := u.Port(); rawPort != "" {
			port, _ = strconv.Atoi(rawPort)
		}
		if port == 0 {
			switch strings.ToLower(u.Scheme) {
			case "https":
				port = 443
			case "http":
				port = 80
			default:
				return nil, "не удалось определить порт"
			}
		}
		return []healthEndpoint{{address: u.Hostname(), port: port, tls: strings.EqualFold(u.Scheme, "https"), sni: u.Hostname()}}, ""
	}
	return nil, "неподдерживаемая ссылка"
}

func probeHealthEndpoint(ctx context.Context, endpoint healthEndpoint) (time.Duration, error) {
	start := time.Now()
	dialer := net.Dialer{Timeout: inboundProbeTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(endpoint.address, strconv.Itoa(endpoint.port)))
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	if !endpoint.tls {
		return time.Since(start), nil
	}
	serverName := endpoint.sni
	if serverName == "" {
		serverName = endpoint.address
	}
	tlsConn := tls.Client(conn, &tls.Config{
		ServerName:         serverName,
		InsecureSkipVerify: true,
		NextProtos:         []string{"h2", "http/1.1"},
	})
	handshakeCtx, cancel := context.WithTimeout(ctx, inboundProbeTimeout)
	defer cancel()
	if err := tlsConn.HandshakeContext(handshakeCtx); err != nil {
		return 0, err
	}
	_ = tlsConn.Close()
	return time.Since(start), nil
}

func formatHealthEndpoint(endpoint healthEndpoint) string {
	return net.JoinHostPort(endpoint.address, strconv.Itoa(endpoint.port))
}

// addressFromSettings covers the flat vless shape and the vnext/servers lists
// vmess, trojan, and shadowsocks links use.
func addressFromSettings(settings map[string]any) (string, int) {
	if address := stringFromMap(settings, "address"); address != "" {
		if port := intFromMap(settings, "port"); port > 0 {
			return address, port
		}
	}
	for _, key := range []string{"vnext", "servers"} {
		list, _ := settings[key].([]any)
		if len(list) == 0 {
			continue
		}
		entry, _ := list[0].(map[string]any)
		if address := stringFromMap(entry, "address"); address != "" {
			if port := intFromMap(entry, "port"); port > 0 {
				return address, port
			}
		}
	}
	return "", 0
}

func stringFromMap(values map[string]any, key string) string {
	if values == nil {
		return ""
	}
	value, _ := values[key].(string)
	return strings.TrimSpace(value)
}

func intFromMap(values map[string]any, key string) int {
	if values == nil {
		return 0
	}
	switch value := values[key].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	case string:
		n, _ := strconv.Atoi(value)
		return n
	default:
		return 0
	}
}

// LogInboundHealthReport keeps one line per sweep for the panel log without
// leaking probes into the UI thread.
func LogInboundHealthReport(report *InboundHealthReport) {
	if report == nil {
		return
	}
	logger.Debugf("inbound health: %d/%d reachable (%.1f%%), %d skipped",
		report.Healthy, report.Checked, report.Percent, report.Skipped)
}
