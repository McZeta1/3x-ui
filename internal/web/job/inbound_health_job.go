package job

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/web/locale"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service/tgbot"
)

// InboundHealthJob probes the endpoints a client would use and reports a
// sustained availability drop to every admin, once per outage.
type InboundHealthJob struct {
	mu             sync.Mutex
	lastCheck      time.Time
	running        bool
	degraded       bool
	tgbotService   tgbot.Tgbot
	settingService service.SettingService
}

func NewInboundHealthJob() *InboundHealthJob {
	return new(InboundHealthJob)
}

func (j *InboundHealthJob) Run() {
	enabled, err := j.settingService.GetInboundHealthEnable()
	if err != nil || !enabled {
		j.mu.Lock()
		j.degraded = false
		j.mu.Unlock()
		return
	}
	interval, _ := j.settingService.GetInboundHealthInterval()
	threshold, _ := j.settingService.GetInboundHealthThreshold()

	j.mu.Lock()
	if j.running || time.Since(j.lastCheck) < time.Duration(interval)*time.Minute {
		j.mu.Unlock()
		return
	}
	j.running = true
	j.lastCheck = time.Now()
	j.mu.Unlock()
	defer func() {
		j.mu.Lock()
		j.running = false
		j.mu.Unlock()
	}()

	report, err := (&service.InboundHealthService{}).CheckInbounds()
	if err != nil {
		logger.Warning("inbound health check failed:", err)
		return
	}
	service.LogInboundHealthReport(report)
	if report.Checked == 0 {
		return
	}
	healthy := report.Percent >= float64(threshold)
	j.mu.Lock()
	degraded, notify, recovered := healthAlertTransition(j.degraded, healthy)
	j.degraded = degraded
	j.mu.Unlock()
	if !notify {
		return
	}
	message := j.formatReport(report, threshold, recovered)
	j.tgbotService.NotifyAdmins(message)
	logger.Infof("inbound health alert: %.1f%% reachable, threshold %d%%, recovered=%t",
		report.Percent, threshold, recovered)
}

func healthAlertTransition(degraded, healthy bool) (nextDegraded, notify, recovered bool) {
	if !healthy {
		return true, !degraded, false
	}
	if degraded {
		return false, true, true
	}
	return false, false, false
}

func (j *InboundHealthJob) formatReport(report *service.InboundHealthReport, threshold int, recovered bool) string {
	lines := make([]string, 0, len(report.Probes))
	for _, probe := range report.Probes {
		address := strings.TrimSpace(probe.Address)
		if address == "" {
			address = "—"
		}
		switch {
		case !probe.Checked:
			lines = append(lines, j.tgbotService.I18nBot("tgbot.messages.inboundHealthLineSkipped",
				"Remark=="+probe.Remark, "Reason=="+probe.SkipReason))
		case probe.Healthy:
			lines = append(lines, j.tgbotService.I18nBot("tgbot.messages.inboundHealthLineUp",
				"Remark=="+probe.Remark, "Address=="+address,
				"Latency=="+strconv.FormatInt(probe.LatencyMs, 10)))
		default:
			lines = append(lines, j.tgbotService.I18nBot("tgbot.messages.inboundHealthLineDown",
				"Remark=="+probe.Remark, "Address=="+address, "Error=="+probe.Error))
		}
	}
	details := strings.Join(lines, "\r\n")
	key := "tgbot.messages.inboundHealthDown"
	if recovered {
		key = "tgbot.messages.inboundHealthUp"
	}
	return locale.I18n(locale.TgBot, key,
		"Percent=="+fmt.Sprintf("%.1f", report.Percent),
		"Threshold=="+strconv.Itoa(threshold),
		"Details=="+details)
}
