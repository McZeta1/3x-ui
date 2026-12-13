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
	lastOnline := t.I18nBot("tgbot.noValue")
	if traffic.LastOnline > 0 {
		lastOnline = time.UnixMilli(traffic.LastOnline).Format("2006-01-02 15:04:05")
	}
	var body strings.Builder
	if traffic.Enable {
		body.WriteString(t.I18nBot("tgbot.messages.subscriptionActive"))
	} else {
		body.WriteString(t.I18nBot("tgbot.messages.subscriptionInactive"))
	}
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
		body.WriteString(t.I18nBot("tgbot.messages.trafficUsed", "Used=="+used))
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
	used, limit, limited := clientDeviceCount(t, email, devices)
	body := ""
	if limited {
		body = t.I18nBot("tgbot.messages.devicesCount",
			"Used=="+strconv.Itoa(used), "Total=="+strconv.Itoa(limit))
	} else {
		body = t.I18nBot("tgbot.messages.devicesCountUnlimited", "Used=="+strconv.Itoa(used))
	}
	if len(devices) == 0 {
		body += t.I18nBot("tgbot.messages.devicesEmpty") + "\n"
	}
	var rows [][]telego.InlineKeyboardButton
	for _, device := range devices {
		label := clientDeviceLabel(device)
		body += "\n" + deviceIcon(device) + " <b>" + html.EscapeString(label) + "</b>\n"
		body += "  " + t.I18nBot("tgbot.messages.deviceApp", "App=="+clientDeviceApp(t, device))
		if device.Blocked {
			body += "  " + t.I18nBot("tgbot.messages.deviceBlocked") + "\n"
		}
		if device.LastSeen > 0 {
			body += "  " + t.I18nBot("tgbot.messages.deviceLastSeen",
				"Time=="+time.UnixMilli(device.LastSeen).Format("2006-01-02 15:04:05")) + "\n"
		}
		if !device.Blocked {
			rows = append(rows, tu.InlineKeyboardRow(t.btn2(
				t.I18nBot("tgbot.buttons.deleteDevice")+" "+truncateText(label, 24),
				t.encodeQuery("client_device_del "+email+" "+strconv.Itoa(device.Id)),
			)))
		}
	}
	rows = append(rows, t.backRow())
	sc := t.newScreen("devices", body, rows...)
	t.setScreenTitle(sc, t.I18nBot("tgbot.screens.devices"))
	t.renderScreen(chatID, sc)
}

func clientDeviceCount(t *Tgbot, email string, devices []service.ClientHwidInfo) (used, limit int, limited bool) {
	for _, device := range devices {
		if !device.Blocked {
			used++
		}
	}
	record, err := t.clientService.GetRecordByEmail(nil, email)
	if err == nil && record != nil {
		if status, found, statusErr := t.clientService.HwidSlotStatusForSubID(record.SubID); statusErr == nil && found && status.Active && status.Limit > 0 {
			if status.Registered > used {
				used = status.Registered
			}
			return used, status.Limit, true
		}
	}
	return used, 0, false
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
		return "Устройство " + device.Fingerprint
	}
	return strings.Join(parts, " · ")
}

type deviceKind uint8

const (
	deviceUnknown deviceKind = iota
	devicePC
	devicePhone
	deviceTablet
	deviceTV
)

func deviceIcon(device service.ClientHwidInfo) string {
	switch deviceKindOf(device) {
	case devicePC:
		return "🖥️"
	case devicePhone:
		return "📱"
	case deviceTablet:
		return "📲"
	case deviceTV:
		return "📺"
	default:
		return "❓"
	}
}

// deviceKindOf reduces the metadata clients report to the five kinds the
// device screen distinguishes; TV and tablet win over a generic Android UA.
func deviceKindOf(device service.ClientHwidInfo) deviceKind {
	text := strings.ToLower(strings.Join([]string{device.DeviceOS, device.DeviceModel, device.UserAgent}, " "))
	switch {
	case containsAnyOf(text, "android tv", "androidtv", "apple tv", "appletv", "tvos", "smart-tv", "smarttv", "smart tv", "firetv", "fire tv", "roku", "bravia", "webos", "tizen", " tv", "tv "):
		return deviceTV
	case containsAnyOf(text, "ipad", "tablet", " tab", "tab ", "kindle", "sm-t", "nexus 7", "nexus 9", "nexus 10", "matepad", "mediapad"):
		return deviceTablet
	case containsAnyOf(text, "iphone", "phone", "mobile", "pixel", "sm-g", "sm-a", "sm-n", "sm-s", "sm-j", "sm-m", "sm-f", "redmi", "oneplus", "xiaomi", "huawei", "honor", "oppo", "vivo", "motorola", "nokia", "galaxy", "poco", "realme", "moto", "xperia"):
		return devicePhone
	case strings.Contains(text, "android"):
		// Android tablets often omit "Mobile"; a known phone model was caught above.
		if strings.Contains(text, "mobile") {
			return devicePhone
		}
		return deviceTablet
	case containsAnyOf(text, "windows", "win32", "win64", "macos", "mac os", "darwin", "linux", "ubuntu", "debian", "fedora", "chrome os", "chromebook", "freebsd", "desktop", "x11", " pc"):
		return devicePC
	default:
		return deviceUnknown
	}
}

func containsAnyOf(text string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

var clientApps = []struct {
	match string
	name  string
}{
	{"v2raytun", "V2RayTun"},
	{"v2rayng", "v2rayNG"},
	{"shadowrocket", "Shadowrocket"},
	{"streisand", "Streisand"},
	{"hiddify", "Hiddify"},
	{"nekobox", "NekoBox"},
	{"nekoray", "NekoRay"},
	{"sing-box", "sing-box"},
	{"singbox", "sing-box"},
	{"quantumult", "Quantumult"},
	{"surfboard", "Surfboard"},
	{"v2box", "V2Box"},
	{"mihomo", "Mihomo"},
	{"clash", "Clash"},
	{"foxray", "FoXray"},
	{"incy", "Incy"},
	{"happ", "Happ"},
	{"loon", "Loon"},
	{"stash", "Stash"},
}

// clientDeviceApp names the app a device last used, falling back to the
// user-agent's product token so an unknown client is still identifiable.
func clientDeviceApp(t *Tgbot, device service.ClientHwidInfo) string {
	ua := strings.TrimSpace(device.UserAgent)
	lower := strings.ToLower(ua)
	for _, app := range clientApps {
		if strings.Contains(lower, app.match) {
			return app.name
		}
	}
	if ua == "" {
		return t.I18nBot("tgbot.unknown")
	}
	product := ua
	if cut := strings.IndexAny(product, "/ ;"); cut >= 0 {
		product = product[:cut]
	}
	product = strings.TrimSpace(product)
	if product == "" {
		return t.I18nBot("tgbot.unknown")
	}
	if len([]rune(product)) > 32 {
		product = string([]rune(product)[:32])
	}
	return product
}

func truncateText(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit-1]) + "…"
}
