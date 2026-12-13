package tgbot

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

func TestClientCanListAndDeleteOwnDevice(t *testing.T) {
	tb, _ := newScreenTgbot(t, false)
	localizeWithRealBundle(t)
	initReportDB(t)
	setTestAdmins(t)
	seedClientForTgUser(t, 4242, "devices@x")
	device := &model.ClientHwid{
		SubID:       "sub-devices@x",
		HwidHash:    "0123456789abcdef",
		DeviceModel: "Pixel 7",
		DeviceOS:    "Android",
		OsVersion:   "14",
		UserAgent:   "Happ/1.2.0 (Android)",
		LastSeen:    time.Now().Add(-time.Hour).UnixMilli(),
	}
	if err := database.GetDB().Create(device).Error; err != nil {
		t.Fatal(err)
	}

	if !tb.clientOwnedByTgUser(4242, "devices@x") {
		t.Fatal("seeded client is not owned by its Telegram user")
	}
	tb.screenClientDevices(4242, "devices@x")
	sc, ok := tb.screens().get(4242)
	if !ok {
		t.Fatal("no device screen was tracked")
	}
	markup, _ := json.Marshal(sc.markup)
	if !strings.Contains(sc.body, "Pixel 7") || !strings.Contains(string(markup), "client_device_del") {
		t.Fatalf("device screen lacks its device/delete button: body=%q markup=%s", sc.body, markup)
	}
	if !strings.Contains(sc.body, "Приложение: Happ") {
		t.Errorf("device screen does not name the app that connected: body=%q", sc.body)
	}
	if strings.Contains(sc.body, "из ∞") {
		t.Errorf("device screen still prints an unlimited total: body=%q", sc.body)
	}
	if strings.Contains(sc.body, "Занято устройств: 1 из") {
		t.Errorf("unlimited devices must not be shown as a fraction: body=%q", sc.body)
	}
	deleteLabel := ""
	for _, row := range sc.markup.InlineKeyboard {
		for _, button := range row {
			if strings.HasPrefix(button.Text, "🗑") {
				deleteLabel = button.Text
			}
		}
	}
	if want := tb.I18nBot("tgbot.buttons.deleteDevice") + " " + clientDeviceLabel(service.ClientHwidInfo{DeviceModel: "Pixel 7", DeviceOS: "Android", OsVersion: "14", UserAgent: "Happ/1.2.0 (Android)"}); deleteLabel != want {
		t.Errorf("delete button = %q, want %q", deleteLabel, want)
	}

	data := "client_device_del devices@x " + strconv.Itoa(device.Id)
	if !isClientSelfCallback(data) {
		t.Fatalf("device callback is not allowed: %q", data)
	}
	if action, email, id, ok := splitClientLinkCallback(data); !ok || action != "client_device_del" || email != "devices@x" || id != device.Id {
		t.Fatalf("parsed device callback = %q %q %d %v", action, email, id, ok)
	}
	tapClientLinks(t, tb, 4242, data)
	if sc, _ := tb.screens().get(4242); sc == nil || !strings.Contains(sc.body, "Удалить это устройство?") {
		t.Fatalf("delete confirmation missing: %#v", sc)
	}
	tapClientLinks(t, tb, 4242, "client_device_del_c devices@x "+strconv.Itoa(device.Id))
	var count int64
	if err := database.GetDB().Model(&model.ClientHwid{}).Where("id = ?", device.Id).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("device was not deleted")
	}
}

func TestDeviceKindUsesOnlyFiveIcons(t *testing.T) {
	for _, tc := range []struct {
		name   string
		device service.ClientHwidInfo
		want   deviceKind
		icon   string
	}{
		{"windows desktop", service.ClientHwidInfo{DeviceOS: "Windows", UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64)"}, devicePC, "🖥️"},
		{"android phone", service.ClientHwidInfo{DeviceOS: "Android", DeviceModel: "Pixel 7", UserAgent: "Happ/1.2.0 (Android 14; Pixel 7)"}, devicePhone, "📱"},
		{"android tv", service.ClientHwidInfo{DeviceOS: "Android", UserAgent: "Happ/1.2.0 (Android TV)"}, deviceTV, "📺"},
		{"ipad", service.ClientHwidInfo{DeviceOS: "iOS", DeviceModel: "iPad Pro"}, deviceTablet, "📲"},
		{"android tablet", service.ClientHwidInfo{DeviceOS: "Android", DeviceModel: "SM-T870"}, deviceTablet, "📲"},
		{"unknown", service.ClientHwidInfo{}, deviceUnknown, "❓"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := deviceKindOf(tc.device); got != tc.want {
				t.Errorf("deviceKindOf(%+v) = %v, want %v", tc.device, got, tc.want)
			}
			if got := deviceIcon(tc.device); got != tc.icon {
				t.Errorf("deviceIcon(%+v) = %q, want %q", tc.device, got, tc.icon)
			}
		})
	}
}
