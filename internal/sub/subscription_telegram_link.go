package sub

import (
	"encoding/base64"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/web/global"
)

// telegramInviteURL is the same first-claim link the bot's Invite Link screen
// issues. A missing/stopped bot deliberately produces no header.
const maxTelegramInvitePayload = 64

func telegramInviteURL(subID string) string {
	username := global.GetBotUsername()
	if username == "" || subID == "" {
		return ""
	}
	payload := base64.RawURLEncoding.EncodeToString([]byte(subID))
	if len(payload) > maxTelegramInvitePayload {
		return ""
	}
	return "https://t.me/" + username + "?start=" + payload
}

func applyTelegramSupportHeader(c *gin.Context, subID string) {
	if c == nil {
		return
	}
	if link := telegramInviteURL(subID); link != "" {
		c.Header("Support-Url", link)
	}
}
