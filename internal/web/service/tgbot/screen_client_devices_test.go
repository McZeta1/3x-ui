package tgbot

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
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

	data := "client_device_del devices@x " + strconv.Itoa(device.Id)
	if !isClientSelfCallback(data) {
		t.Fatalf("device callback is not allowed: %q", data)
	}
	if action, email, id, ok := splitClientLinkCallback(data); !ok || action != "client_device_del" || email != "devices@x" || id != device.Id {
		t.Fatalf("parsed device callback = %q %q %d %v", action, email, id, ok)
	}
	tapClientLinks(t, tb, 4242, data)
	if sc, _ := tb.screens().get(4242); sc == nil || !strings.Contains(sc.body, "Delete this device") {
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
