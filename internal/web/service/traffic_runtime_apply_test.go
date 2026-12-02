package service

import (
	"encoding/json"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/runtime"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

func enableClientLimitEnforcementForTest(t *testing.T) {
	t.Helper()
	if err := (&SettingService{}).saveSetting("disableClientsOnLimit", "true"); err != nil {
		t.Fatal(err)
	}
}

func TestTrafficDisableImmediatelyUpdatesNodeRuntime(t *testing.T) {
	setupConflictDB(t)
	enableClientLimitEnforcementForTest(t)
	nodeID, fake := setupNodeRuntime(t)
	client := model.Client{Email: "spent-node", Enable: true}
	ib := nodeInbound(t, nodeID, 46301, []model.Client{client})
	if err := database.GetDB().Create(&xray.ClientTraffic{
		InboundId: ib.Id, Email: client.Email, Enable: true, Up: 100, Total: 100,
	}).Error; err != nil {
		t.Fatalf("seed traffic: %v", err)
	}

	if _, _, err := (&InboundService{}).AddTraffic(nil, nil); err != nil {
		t.Fatalf("AddTraffic: %v", err)
	}
	if got := fake.updateInbound.Load(); got != 1 {
		t.Fatalf("remote UpdateInbound calls = %d, want 1 after commit", got)
	}
}

func TestTrafficDisableRefreshesLocalMTProtoSidecar(t *testing.T) {
	setupConflictDB(t)
	enableClientLimitEnforcementForTest(t)
	mgr := runtime.NewManager(runtime.LocalDeps{APIPort: func() int { return 0 }})
	fake := &fakeNodeRuntime{}
	mgr.SetLocalRuntimeOverride(fake)
	runtime.SetManager(mgr)
	t.Cleanup(func() { runtime.SetManager(nil) })

	seedInboundConflict(t, "mt-spent", "", 46302, model.MTProto, "",
		`{"clients":[{"email":"spent-mt","secret":"`+mtprotoTestSecretA+`","enable":true}]}`)
	ib := loadInboundByTag(t, "mt-spent")
	clients, err := (&InboundService{}).GetClients(ib)
	if err != nil {
		t.Fatalf("GetClients: %v", err)
	}
	if err := (&ClientService{}).SyncInbound(nil, ib.Id, clients); err != nil {
		t.Fatalf("SyncInbound: %v", err)
	}
	seedClientTraffic(t, ib.Id, "spent-mt", true)
	if err := database.GetDB().Model(&xray.ClientTraffic{}).Where("email = ?", "spent-mt").
		Updates(map[string]any{"up": 100, "total": 100}).Error; err != nil {
		t.Fatalf("deplete traffic: %v", err)
	}

	if _, _, err := (&InboundService{}).AddTraffic(nil, nil); err != nil {
		t.Fatalf("AddTraffic: %v", err)
	}
	if got := fake.updateInbound.Load(); got != 1 {
		t.Fatalf("MTProto sidecar UpdateInbound calls = %d, want 1 after commit", got)
	}
}

func TestDelDepletedClientsCleansRuntimeAfterCommit(t *testing.T) {
	setupConflictDB(t)
	enableClientLimitEnforcementForTest(t)
	mgr := runtime.NewManager(runtime.LocalDeps{APIPort: func() int { return 0 }})
	fake := &fakeNodeRuntime{}
	mgr.SetLocalRuntimeOverride(fake)
	runtime.SetManager(mgr)
	t.Cleanup(func() { runtime.SetManager(nil) })

	seedInboundConflict(t, "depleted-only", "", 46303, model.VLESS, `{"network":"tcp"}`,
		`{"clients":[{"email":"gone","enable":true}]}`)
	ib := loadInboundByTag(t, "depleted-only")
	seedClientTraffic(t, ib.Id, "gone", true)
	if err := database.GetDB().Model(&xray.ClientTraffic{}).Where("email = ?", "gone").
		Updates(map[string]any{"up": 100, "total": 100, "reset": 0}).Error; err != nil {
		t.Fatalf("deplete traffic: %v", err)
	}
	balancer := &model.SubBalancer{Remark: "depleted", InboundIds: []int{ib.Id}, Enabled: true}
	if err := database.GetDB().Create(balancer).Error; err != nil {
		t.Fatalf("create balancer: %v", err)
	}

	if err := (&InboundService{}).DelDepletedClients(-1); err != nil {
		t.Fatalf("DelDepletedClients: %v", err)
	}
	if got := fake.delInbound.Load(); got != 1 {
		t.Fatalf("runtime DelInbound calls = %d, want 1 after commit", got)
	}
	if err := database.GetDB().First(balancer, balancer.Id).Error; err != nil {
		t.Fatalf("reload balancer: %v", err)
	}
	if len(balancer.InboundIds) != 0 {
		t.Fatalf("balancer members after the inbound went = %v, want none", balancer.InboundIds)
	}
}

func TestTrafficDepletionKeepsClientWhenEnforcementDisabled(t *testing.T) {
	setupConflictDB(t)
	seedInboundConflict(t, "keep-spent", "", 46304, model.VLESS, `{"network":"tcp"}`,
		`{"clients":[{"email":"keep-spent@test","enable":true}]}`)
	ib := loadInboundByTag(t, "keep-spent")
	clients, err := (&InboundService{}).GetClients(ib)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&ClientService{}).SyncInbound(nil, ib.Id, clients); err != nil {
		t.Fatal(err)
	}
	seedClientTraffic(t, ib.Id, "keep-spent@test", true)
	if err := database.GetDB().Model(&xray.ClientTraffic{}).Where("email = ?", "keep-spent@test").
		Updates(map[string]any{"up": 100, "total": 100}).Error; err != nil {
		t.Fatal(err)
	}

	if _, disabled, err := (&InboundService{}).AddTraffic(nil, nil); err != nil || disabled {
		t.Fatalf("AddTraffic disabled=%v err=%v, want limits left unenforced", disabled, err)
	}
	var traffic xray.ClientTraffic
	if err := database.GetDB().Where("email = ?", "keep-spent@test").First(&traffic).Error; err != nil {
		t.Fatal(err)
	}
	if !traffic.Enable {
		t.Fatal("traffic row was disabled while enforcement was off")
	}
	var record model.ClientRecord
	if err := database.GetDB().Where("email = ?", "keep-spent@test").First(&record).Error; err != nil {
		t.Fatal(err)
	}
	if !record.Enable {
		t.Fatal("client record was disabled while enforcement was off")
	}
	ib = loadInboundByTag(t, "keep-spent")
	var settings struct {
		Clients []map[string]any `json:"clients"`
	}
	if err := json.Unmarshal([]byte(ib.Settings), &settings); err != nil {
		t.Fatal(err)
	}
	if len(settings.Clients) != 1 || settings.Clients[0]["enable"] != true {
		t.Fatalf("inbound client settings = %#v, want it left enabled", settings.Clients)
	}
}
