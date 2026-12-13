package sub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

func enableInfoNodeTemplate(t *testing.T, key, value string) {
	t.Helper()
	for _, setting := range []model.Setting{
		{Key: "subInfoNodeEnable", Value: "true"},
		{Key: key, Value: value},
	} {
		if err := database.GetDB().Where("key = ?", setting.Key).Delete(&model.Setting{}).Error; err != nil {
			t.Fatal(err)
		}
		if err := database.GetDB().Create(&setting).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func requestHappJsonWithUA(t *testing.T, router *gin.Engine, path, ua string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "panel.example.com"
	req.Header.Set("User-Agent", ua)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestInfoNodeTemplatesReplaceAllHappConfigs(t *testing.T) {
	for _, tc := range []struct {
		name, setting, template, want string
		setup                         func(t *testing.T, subID string)
	}{
		{
			name: "expired", setting: "subExpiredTemplate", template: "EXPIRED {{EMAIL}}", want: "EXPIRED happ@example.com",
			setup: func(t *testing.T, subID string) {
				if err := database.GetDB().Model(&model.ClientRecord{}).Where("sub_id = ?", subID).
					Update("expiry_time", time.Now().Add(-time.Hour).UnixMilli()).Error; err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "depleted", setting: "subTrafficDepletedTemplate", template: "DEPLETED {{EMAIL}}", want: "DEPLETED happ@example.com",
			setup: func(t *testing.T, subID string) {
				if err := database.GetDB().Create(&xray.ClientTraffic{
					Email: "happ@example.com", Enable: true, Total: 100, Up: 60, Down: 40,
				}).Error; err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "disabled", setting: "subDisabledTemplate", template: "DISABLED {{EMAIL}}", want: "DISABLED happ@example.com",
			setup: func(t *testing.T, subID string) {
				if err := database.GetDB().Model(&model.ClientRecord{}).Where("sub_id = ?", subID).
					Update("enable", false).Error; err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "disabled expired", setting: "subExpiredTemplate", template: "EXPIRED {{EMAIL}}", want: "EXPIRED happ@example.com",
			setup: func(t *testing.T, subID string) {
				if err := database.GetDB().Model(&model.ClientRecord{}).Where("sub_id = ?", subID).
					Updates(map[string]any{"enable": false, "expiry_time": time.Now().Add(-time.Hour).UnixMilli()}).Error; err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "disabled depleted", setting: "subTrafficDepletedTemplate", template: "DEPLETED {{EMAIL}}", want: "DEPLETED happ@example.com",
			setup: func(t *testing.T, subID string) {
				if err := database.GetDB().Model(&model.ClientRecord{}).Where("sub_id = ?", subID).
					Update("enable", false).Error; err != nil {
					t.Fatal(err)
				}
				if err := database.GetDB().Create(&xray.ClientTraffic{
					Email: "happ@example.com", Enable: true, Total: 100, Up: 60, Down: 40,
				}).Error; err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, subID := seedHappJsonController(t)
			enableInfoNodeTemplate(t, tc.setting, tc.template)
			tc.setup(t, subID)
			gin.SetMode(gin.TestMode)
			router := gin.New()
			controller := NewSUBController(router.Group("/"), WithSUBJsonEnabled(true), WithSUBTitle("Status subscription"))
			t.Cleanup(controller.Close)
			for _, path := range []string{"/sub/" + subID, "/happ-json/" + subID} {
				rec := requestHappJsonWithUA(t, router, path, "Happ/4.0")
				if rec.Code != http.StatusOK {
					t.Fatalf("%s status = %d, want 200; body=%s", path, rec.Code, rec.Body.String())
				}
				if got := rec.Header().Get("Profile-Title"); got != "base64:U3RhdHVzIHN1YnNjcmlwdGlvbg==" {
					t.Fatalf("%s Profile-Title = %q, want the subscription title", path, got)
				}
				var profiles []map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &profiles); err != nil {
					t.Fatalf("%s body = %s: %v", path, rec.Body.String(), err)
				}
				if len(profiles) != 1 || profiles[0]["remarks"] != tc.want {
					t.Fatalf("%s profiles = %v, want exactly the %q status profile", path, profiles, tc.want)
				}
				if strings.Contains(rec.Body.String(), "Happ profile") {
					t.Fatalf("%s status response still contains real configs: %s", path, rec.Body.String())
				}
			}
		})
	}
}
