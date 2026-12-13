package tgbot

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

// The client bot is Russian-only: the card and the way back must not fall back
// to the English bundles even when tgLang says otherwise.
func TestClientCardUsesRussianLabels(t *testing.T) {
	localizeWithRealBundle(t)
	tb := &Tgbot{}

	card := tb.clientSubscriptionSummary(&xray.ClientTraffic{Enable: true})
	if !strings.Contains(card, "Подписка активна") {
		t.Errorf("active card = %q, want the Russian subscription status", card)
	}
	if strings.Contains(card, "Активен:") {
		t.Errorf("active card still says the old label: %q", card)
	}
	if strings.Contains(card, "<no value>") {
		t.Errorf("active card contains an unrendered template value: %q", card)
	}
	if got := tb.backRow()[0].Text; got != "⬅️ Назад" {
		t.Errorf("back button = %q, want Russian", got)
	}
	link := tb.I18nBot("tgbot.messages.subURL", "URL==https://example.test/sub/x")
	if !strings.Contains(link, "Ссылка") || strings.Contains(link, "Subscription") {
		t.Errorf("subscription line = %q, want the Russian label", link)
	}
}

// An account listed as an admin gets the panel, not the client card; this is the
// UI half of the Admin Chat ID wiring.
func TestAdminStartRendersAdminMenu(t *testing.T) {
	tb, _ := newScreenTgbot(t, false)
	localizeWithRealBundle(t)
	initReportDB(t)
	setTestAdmins(t, 4242)

	tb.screenHome(4242, 4242, screenSendNew)

	sc, ok := tb.screens().get(4242)
	if !ok {
		t.Fatal("the admin start drew no screen")
	}
	if sc.kind != "main" {
		t.Fatalf("screen kind = %q, want the admin menu", sc.kind)
	}
	if strings.Contains(sc.text, "<no value>") {
		t.Errorf("admin menu contains an unrendered template value: %q", sc.text)
	}
	if !strings.Contains(sc.text, "Трафик") {
		t.Errorf("admin menu has no traffic line: %q", sc.text)
	}
	markup, _ := json.Marshal(sc.markup)
	for _, want := range []string{"cat:server", "cat:clients", "cat:traffic", "cat:maintenance"} {
		if !strings.Contains(string(markup), want) {
			t.Errorf("admin menu lacks %s: %s", want, markup)
		}
	}
}
