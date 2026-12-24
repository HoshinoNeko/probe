package visibility

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hoshinoneko/probe/internal/model"
)

func sampleFullNode() FullNodeView {
	exp := 120
	ms := 12.5
	loss := 0.0
	return FullNodeView{
		ID:                  1,
		UUID:                "11111111-1111-1111-1111-111111111111",
		Name:                "DMIT-LAX",
		GuestAlias:          "US-Node-A",
		GuestVisible:        true,
		SortOrder:           1,
		CountryCode:         "US",
		OSID:                "debian",
		HasIPv4:             true,
		HasIPv6:             true,
		IPv4:                "1.2.3.4",
		IPv6:                "2001:db8::1",
		Status:              model.StatusAnomaly,
		Warning:             "CPU high",
		AnomalyReasons:      []string{"三网拨测数据缺失"},
		Cores:               2,
		CPUUsage:            18.5,
		MemUsed:             1024,
		MemTotal:            4096,
		MemPct:              25,
		DiskUsed:            2048,
		DiskTotal:           8192,
		DiskPct:             25,
		Load1:               0.5,
		LoadRatio:           0.25,
		NetRxBPS:            1000,
		NetTxBPS:            2000,
		TrafficBytesIn:      5000,
		TrafficBytesOut:     6000,
		TrafficMode:         model.TrafficModeSum,
		QuotaUsedBytes:      11000,
		QuotaTotalBytes:     100000,
		QuotaRemainingBytes: 89000,
		DaysUntilReset:      4,
		Ping: []model.ISPPingState{
			{ISP: "CT", LatestMS: &ms, LatestLoss: &loss},
		},
		UptimeSec:  86400 * 64,
		ExpireDays: &exp,
		PriceCents: 4990,
		Currency:   "USD",
		PriceLabel: "$49.90/年",
	}
}

func TestGuestPruneDefaultHidesSensitiveFields(t *testing.T) {
	r := NewResolver(DefaultConfig())
	mask := r.NodeMask(1)
	dto := PruneNodeCard(sampleFullNode(), mask, 1)

	rawBytes, err := json.Marshal(dto)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	raw := string(rawBytes)

	// Sensitive fields MUST NOT appear in serialized guest JSON by default
	forbidden := []string{
		`"ipv4"`, `"ipv6"`, `"1.2.3.4"`, `"2001:db8::1"`,
		`"expire_days"`, `"expired"`,
		`"price_label"`, `"price_cents"`, `"$49.90"`,
		`"anomaly_reasons"`, `"三网拨测数据缺失"`,
		`"uuid"`,
	}
	for _, token := range forbidden {
		if strings.Contains(raw, token) {
			t.Errorf("guest payload leaked forbidden token %s: %s", token, raw)
		}
	}

	// Default-allowed fields MUST appear
	required := []string{`"DMIT-LAX"`, `"country_code"`, `"cpu"`, `"memory"`, `"disk"`, `"ping"`, `"alert_highlight":true`}
	for _, token := range required {
		if !strings.Contains(raw, token) {
			t.Errorf("guest payload missing expected token %s: %s", token, raw)
		}
	}
}

func TestNodeThreeStateOverrideAndNameMasking(t *testing.T) {
	cfg := DefaultConfig()
	cfg.NodeOverrides[1] = map[string]model.OverrideMode{
		FieldNodeName:  model.OverrideHide, // should fall back to guest_alias
		FieldNodePrice: model.OverrideShow, // override global false -> true
		FieldNodePing:  model.OverrideHide, // override global true -> false
	}
	r := NewResolver(cfg)
	dto := PruneNodeCard(sampleFullNode(), r.NodeMask(1), 1)
	rawBytes, _ := json.Marshal(dto)
	raw := string(rawBytes)

	if dto.Name != "US-Node-A" {
		t.Fatalf("expected guest_alias US-Node-A, got %s", dto.Name)
	}
	if strings.Contains(raw, "DMIT-LAX") {
		t.Errorf("real node name leaked when node.name hidden: %s", raw)
	}
	if !strings.Contains(raw, `"$49.90/年"`) {
		t.Errorf("expected overridden price_label to be shown: %s", raw)
	}
	if strings.Contains(raw, `"ping"`) {
		t.Errorf("expected overridden ping to be omitted: %s", raw)
	}
}

func TestMasterSwitchBlocksAllGuestVisibility(t *testing.T) {
	cfg := DefaultConfig()
	cfg.GuestEnabled = false
	r := NewResolver(cfg)

	if r.GuestEnabled() {
		t.Fatal("expected GuestEnabled=false")
	}
	if r.IsNodeVisibleToGuest(1, true) {
		t.Fatal("expected node hidden when master switch is off")
	}
	if r.AllowOverview(FieldOverviewOnline) {
		t.Fatal("expected overview hidden when master switch is off")
	}
	if r.CanGuestViewField(1, true, FieldNodeHistory) {
		t.Fatal("expected history blocked when master switch is off")
	}
}
