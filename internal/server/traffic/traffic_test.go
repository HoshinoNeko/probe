package traffic

import (
	"testing"
	"time"

	"github.com/hoshinoneko/probe/internal/model"
)

func TestComputeDeltaAcrossRebootAndWrap(t *testing.T) {
	// First observation: delta is 0
	if got := ComputeDelta(0, 5000, "", "boot-1", false); got != 0 {
		t.Fatalf("first observation delta = %d, want 0", got)
	}
	// Normal increment
	if got := ComputeDelta(5000, 8200, "boot-1", "boot-1", true); got != 3200 {
		t.Fatalf("normal delta = %d, want 3200", got)
	}
	// Reboot detected via boot_id change -> take current counter as increment
	if got := ComputeDelta(8200, 1500, "boot-1", "boot-2", true); got != 1500 {
		t.Fatalf("reboot boot_id delta = %d, want 1500", got)
	}
	// Counter wrap / reset without boot_id change
	if got := ComputeDelta(8200, 400, "boot-1", "boot-1", true); got != 400 {
		t.Fatalf("counter wrap delta = %d, want 400", got)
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
