package tgbot

import (
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/eventbus"
)

func TestTelegramDoesNotFormatPanelLogins(t *testing.T) {
	for _, status := range []string{"success", "fail"} {
		got := (&Tgbot{}).formatEventMessage(eventbus.Event{
			Type:   eventbus.EventLoginAttempt,
			Source: "192.0.2.1",
			Data: &eventbus.LoginEventData{
				Username: "admin", IP: "192.0.2.1", Time: "now", Status: status,
			},
		})
		if got != "" {
			t.Fatalf("login %s formatted a Telegram message: %q", status, got)
		}
	}
}
