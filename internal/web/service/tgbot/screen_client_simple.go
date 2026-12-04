package tgbot

import (
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/util/common"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// screenClientSummary is the client's only subscription card: status, last
// online, expiry, total traffic, plus subscription and device controls.
func (t *Tgbot) screenClientSummary(chatID int64, email string, root bool, delivery ...screenDelivery) {
	traffic, err := t.inboundService.GetClientTrafficByEmail(email)
	if err != nil || traffic == nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.noResult"))
		return
	}
	body := t.clientSubscriptionSummary(traffic)
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.subscription", t.encodeQuery("client_subscription "+email))),
		tu.InlineKeyboardRow(t.btn("tgbot.buttons.myDevices", t.encodeQuery("client_devices "+email))),
	}
	if root {
		sc := t.rootScreen("overview", body, rows...)
		t.setScreenTitle(sc, t.I18nBot("tgbot.screens.overview"))
		t.renderScreen(chatID, sc, delivery...)
		return
	}
	sc := t.newScreen("overview", body, append(rows, t.backRow())...)
	t.setScreenTitle(sc, t.I18nBot("tgbot.screens.overview"))
	t.renderScreen(chatID, sc)
}

func (t *Tgbot) clientSubscriptionSummary(traffic *xray.ClientTraffic) string {
	active := t.I18nBot("tgbot.messages.no")
	if traffic.Enable {
		active = t.I18nBot("tgbot.messages.yes")
	}
	lastOnline := t.I18nBot("tgbot.noValue")
	if traffic.LastOnline > 0 {
		lastOnline = time.UnixMilli(traffic.LastOnline).Format("2006-01-02 15:04:05")
	}
	var body strings.Builder
	body.WriteString(t.I18nBot("tgbot.messages.active", "Enable=="+active))
	body.WriteString(t.I18nBot("tgbot.messages.lastOnline", "Time=="+lastOnline))
	if traffic.ExpiryTime < 0 {
		body.WriteString(t.I18nBot("tgbot.messages.expire",
			"Time=="+fmt.Sprintf("%d %s", traffic.ExpiryTime/-86400000, t.I18nBot("tgbot.days"))))
	} else if traffic.ExpiryTime > 0 {
		body.WriteString(t.I18nBot("tgbot.messages.expire",
			"Time=="+time.UnixMilli(traffic.ExpiryTime).Format("2006-01-02 15:04:05")))
	}
	used := common.FormatTraffic(traffic.Up + traffic.Down)
	if traffic.Total > 0 {
		body.WriteString(t.I18nBot("tgbot.messages.trafficTotal",
			"Used=="+used, "Total=="+common.FormatTraffic(traffic.Total)))
	} else {
		body.WriteString(t.I18nBot("tgbot.messages.traffic", "Used=="+used))
	}
	return body.String()
}

// screenClientSubscription shows the subscription URL and its QR only.
func (t *Tgbot) screenClientSubscription(chatID int64, email string) {
	subURL, _, err := t.buildSubscriptionURLs(email)
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	body := t.I18nBot("tgbot.messages.subURL", "URL=="+subURL)
	code := subscriptionQRCode{content: subURL, kind: "sub"}
	sc := t.newScreen("subscription", body, t.backRow())
	t.setScreenTitle(sc, t.I18nBot("tgbot.screens.subscription"))
	sc.qrPicture = qrSheetPicture([]subscriptionQRCode{code})
	sc.qrSource = subURL
	if sc.qrPicture == nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	t.renderScreen(chatID, sc)
}

// screenClientDevices lists only devices belonging to this client's subscription.
func (t *Tgbot) screenClientDevices(chatID int64, email string) {
	devices, err := t.clientService.ListClientHwids(email)
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	used, total := clientDeviceCount(t, email, devices)
	body := t.I18nBot("tgbot.messages.devicesCount",
		"Used=="+strconv.Itoa(used), "Total=="+total)
	if len(devices) == 0 {
		body += t.I18nBot("tgbot.messages.devicesEmpty") + "\n"
	}
	var rows [][]telego.InlineKeyboardButton
	for _, device := range devices {
		label := clientDeviceLabel(device)
		body += "\n" + deviceIcon(device) + " <b>" + html.EscapeString(label) + "</b>\n"
		if device.Blocked {
			body += "  " + t.I18nBot("tgbot.messages.deviceBlocked") + "\n"
		}
		if device.LastSeen > 0 {
			body += "  " + t.I18nBot("tgbot.messages.deviceLastSeen",
				"Time=="+time.UnixMilli(device.LastSeen).Format("2006-01-02 15:04:05")) + "\n"
		}
		if !device.Blocked {
			rows = append(rows, tu.InlineKeyboardRow(t.btn2(
				t.I18nBot("tgbot.buttons.deleteDevice")+"  "+truncateText(label, 24),
				t.encodeQuery("client_device_del "+email+" "+strconv.Itoa(device.Id)),
			)))
		}
	}
	rows = append(rows, t.backRow())
	sc := t.newScreen("devices", body, rows...)
	t.setScreenTitle(sc, t.I18nBot("tgbot.screens.devices"))
	t.renderScreen(chatID, sc)
}

func clientDeviceCount(t *Tgbot, email string, devices []service.ClientHwidInfo) (int, string) {
	used := 0
	for _, device := range devices {
		if !device.Blocked {
			used++
		}
	}
	total := "∞"
	record, err := t.clientService.GetRecordByEmail(nil, email)
	if err == nil && record != nil {
		if status, found, statusErr := t.clientService.HwidSlotStatusForSubID(record.SubID); statusErr == nil && found && status.Active {
			if status.Registered > used {
				used = status.Registered
			}
			total = strconv.Itoa(status.Limit)
		}
	}
	return used, total
}

func (t *Tgbot) screenClientDeviceDelete(chatID int64, email string, id int) {
	devices, err := t.clientService.ListClientHwids(email)
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	label := ""
	for _, device := range devices {
		if device.Id == id {
			label = clientDeviceLabel(device)
			break
		}
	}
	if label == "" {
		t.sendNotice(chatID, t.I18nBot("tgbot.noResult"))
		return
	}
	body := t.I18nBot("tgbot.messages.deviceDeleteConfirm", "Device=="+label)
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(
			t.btn2(t.I18nBot("tgbot.buttons.cancel"), t.encodeQuery("client_devices "+email)),
			t.btn2(t.I18nBot("tgbot.buttons.confirmDeleteDevice"),
				t.encodeQuery("client_device_del_c "+email+" "+strconv.Itoa(id))),
		),
	}
	sc := t.newScreen("devices", body, rows...)
	t.setScreenTitle(sc, t.I18nBot("tgbot.screens.devices"))
	t.renderScreen(chatID, sc)
}

func (t *Tgbot) deleteClientDevice(chatID int64, email string, id int) {
	if err := t.clientService.DeleteClientHwid(email, id); err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		t.screenClientDevices(chatID, email)
		return
	}
	t.sendNotice(chatID, t.I18nBot("tgbot.messages.deviceDeleted"))
	t.screenClientDevices(chatID, email)
}

func clientDeviceLabel(device service.ClientHwidInfo) string {
	parts := make([]string, 0, 3)
	if device.DeviceModel != "" {
		parts = append(parts, device.DeviceModel)
	}
	if device.DeviceOS != "" {
		parts = append(parts, device.DeviceOS)
	}
	if device.OsVersion != "" {
		parts = append(parts, device.OsVersion)
	}
	if len(parts) == 0 && device.UserAgent != "" {
		parts = append(parts, device.UserAgent)
	}
	if len(parts) == 0 {
		return "device " + device.Fingerprint
	}
	return strings.Join(parts, " · ")
}

func deviceIcon(device service.ClientHwidInfo) string {
	text := strings.ToLower(device.DeviceOS + " " + device.UserAgent)
	switch {
	case strings.Contains(text, "android"):
		return "🤖"
	case strings.Contains(text, "ios"), strings.Contains(text, "iphone"), strings.Contains(text, "ipad"):
		return "📱"
	case strings.Contains(text, "windows"):
		return "🖥️"
	case strings.Contains(text, "mac"), strings.Contains(text, "darwin"):
		return "💻"
	case strings.Contains(text, "linux"):
		return "🐧"
	default:
		return "📱"
	}
}

func truncateText(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit-1]) + "…"
}
