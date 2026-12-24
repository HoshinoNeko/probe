package traffic

import (
	"testing"
	"time"

	"github.com/hoshinoneko/probe/internal/model"
)

func TestComputeDeltaAcrossRebootAndWrap(t *testing.T) {
	// First observation: delta is 0
	if got := ComputeDelta(0, 5000, "", "boot-1", false, 3600); got != 0 {
		t.Fatalf("first observation delta = %d, want 0", got)
	}
	// Normal increment
	if got := ComputeDelta(5000, 8200, "boot-1", "boot-1", true, 3602); got != 3200 {
		t.Fatalf("normal delta = %d, want 3200", got)
	}
	// Genuine fresh reboot (boot_id changed & uptime <= 300s) -> take current counter as increment
	if got := ComputeDelta(8200, 1500, "boot-1", "boot-2", true, 45); got != 1500 {
		t.Fatalf("fresh reboot boot_id delta = %d, want 1500", got)
	}
	// Host switch / duplicate agent handoff (boot_id changed & uptime > 300s) -> must re-baseline to 0
	if got := ComputeDelta(5_800_000_000, 1_800_000_000, "boot-host-b", "boot-host-a", true, 614_551); got != 0 {
		t.Fatalf("host-switch boot_id delta = %d, want 0", got)
	}
	// Counter drop under SAME boot_id (e.g. NIC removed / net_exclude changed) -> re-baseline to 0
	if got := ComputeDelta(8200, 400, "boot-1", "boot-1", true, 5000); got != 0 {
		t.Fatalf("same-boot counter drop delta = %d, want 0", got)
	}
	// Legacy agent without boot_id after fresh reboot -> take currVal
	if got := ComputeDelta(8200, 400, "", "", true, 30); got != 400 {
		t.Fatalf("legacy fresh reboot delta = %d, want 400", got)
	}
}

func TestBillingModes(t *testing.T) {
	if got := UsedByMode(375, 366, model.TrafficModeSum); got != 741 {
		t.Fatalf("sum mode = %d, want 741", got)
	}
	if got := UsedByMode(375, 366, model.TrafficModeOut); got != 366 {
		t.Fatalf("out mode = %d, want 366", got)
	}
	if got := UsedByMode(375, 366, model.TrafficModeMax); got != 375 {
		t.Fatalf("max mode = %d, want 375", got)
	}
}

func TestComputePeriodWindowShortMonth(t *testing.T) {
	// Reset day 31 in non-leap year Feb 2025 -> clamps to Feb 28
	now := time.Date(2025, 2, 15, 12, 0, 0, 0, time.UTC)
	start, end := ComputePeriodWindow(now, 31, "UTC")
	if start.Month() != time.January || start.Day() != 31 {
		t.Fatalf("unexpected start: %v", start)
	}
	if end.Month() != time.February || end.Day() != 28 {
		t.Fatalf("expected Feb 28 clamp, got %v", end)
	}
}
