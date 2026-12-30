package job

import (
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
)

func TestStatsNotifyJobHonoursReportToggle(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	j := &StatsNotifyJob{}
	if !j.reportEnabled() {
		t.Fatal("periodic reports must default to enabled")
	}
	if err := j.settingService.SetTgReportEnable(false); err != nil {
		t.Fatal(err)
	}
	if j.reportEnabled() {
		t.Fatal("disabled periodic reports still allowed the scheduled report")
	}
}
