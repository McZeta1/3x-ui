package sub

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/web/global"
)

func TestUnifiedSubscriptionCarriesTelegramInviteLink(t *testing.T) {
	global.SetBotUsername("TestBot")
	t.Cleanup(func() { global.SetBotUsername("") })
	_, subID := seedHappJsonController(t)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	controller := NewSUBController(router.Group("/"), WithSUBJsonEnabled(true))
	t.Cleanup(controller.Close)
	req := httptest.NewRequest(http.MethodGet, "/sub/"+subID, nil)
	req.Host = "panel.example.com"
	req.Header.Set("User-Agent", "Happ/4.0")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	want := "https://t.me/TestBot?start=" + base64.RawURLEncoding.EncodeToString([]byte(subID))
	if got := rec.Header().Get("Support-Url"); got != want {
		t.Fatalf("Support-Url = %q, want %q", got, want)
	}
}
