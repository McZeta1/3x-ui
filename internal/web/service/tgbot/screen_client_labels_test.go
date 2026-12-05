package tgbot

import (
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
	if got := tb.backRow()[0].Text; got != "⬅️ Назад" {
		t.Errorf("back button = %q, want Russian", got)
	}
	link := tb.I18nBot("tgbot.messages.subURL", "URL==https://example.test/sub/x")
	if !strings.Contains(link, "Ссылка") || strings.Contains(link, "Subscription") {
		t.Errorf("subscription line = %q, want the Russian label", link)
	}
}
