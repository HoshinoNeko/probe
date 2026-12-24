package state

import (
	"context"
	"testing"
	"time"

	probev1 "github.com/hoshinoneko/probe/gen/probe/v1"
	"github.com/hoshinoneko/probe/internal/model"
	"github.com/hoshinoneko/probe/internal/server/visibility"
)

func TestPingFailureDoesNotTriggerAnomalyRedCard(t *testing.T) {
	vis := visibility.NewResolver(visibility.DefaultConfig())
	mgr := NewManager(nil, nil, nil, vis)
	mgr.UpsertNodeMeta(model.Node{
		ID:           1,
		UUID:         "11111111-1111-1111-1111-111111111111",
		Name:         "MY-IPH",
		Enabled:      true,
		GuestVisible: true,
		Cores:        1,
	})

	// Report healthy metrics
	mgr.HandleMetric(1, &probev1.MetricReport{
		TimestampMs: time.Now().UnixMilli(),
		CpuUsage:    5.2,
		MemUsed:     100,
		MemTotal:    1000,
		DiskUsed:    200,
		DiskTotal:   1000,
	})

	// Simulate 4 consecutive rounds where all 3 ISPs time out (100% loss)
	for i := 0; i < 4; i++ {
		mgr.HandlePingBatch(context.Background(), 1, &probev1.PingBatch{
			TimestampMs: time.Now().UnixMilli(),
			Results: []*probev1.PingResult{
				{Isp: "CT", TargetName: "CT", LossPct: 100, Timeout: true},
				{Isp: "CU", TargetName: "CU", LossPct: 100, Timeout: true},
				{Isp: "CM", TargetName: "CM", LossPct: 100, Timeout: true},
			},
		})
	}

	mgr.evaluateAll(time.Now())
	snap := mgr.BuildSnapshot(true, "CNY")
	if len(snap.Nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(snap.Nodes))
	}
	node := snap.Nodes[0]
	if node.Status != model.StatusOnline {
		t.Fatalf("expected status=online despite ping timeout, got %s (reasons=%v)", node.Status, node.AnomalyReasons)
	}
	if node.AlertHighlight != nil && *node.AlertHighlight {
		t.Fatal("expected alert_highlight=false when only ping fails")
	}
	if len(node.Ping) != 3 || !node.Ping[0].Timeout {
		t.Fatalf("expected ping timeout reflected in ping section, got %+v", node.Ping)
	}
}
