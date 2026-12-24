package traffic

import (
	"math"
	"time"

	"github.com/hoshinoneko/probe/internal/model"
)

// QuotaSummary describes a node's current billing period traffic usage.
type QuotaSummary struct {
	PeriodStart    time.Time         `json:"period_start"`
	PeriodEnd      time.Time         `json:"period_end"`
	BytesIn        uint64            `json:"bytes_in"`
	BytesOut       uint64            `json:"bytes_out"`
	UsedBytes      uint64            `json:"used_bytes"`
	QuotaBytes     uint64            `json:"quota_bytes"`
	RemainingBytes uint64            `json:"remaining_bytes"`
	Unlimited      bool              `json:"unlimited"`
	UsagePct       float64           `json:"usage_pct"`
	Mode           model.TrafficMode `json:"mode"`
	DaysUntilReset int               `json:"days_until_reset"`
	ResetToday     bool              `json:"reset_today"`
}

// ComputePeriodWindow returns [start, end) for the billing cycle containing `now`
// based on resetDay (1..31) in the node's configured timezone.
func ComputePeriodWindow(now time.Time, resetDay int, tzName string) (time.Time, time.Time) {
	if resetDay < 1 {
		resetDay = 1
	}
	if resetDay > 31 {
		resetDay = 31
	}
	loc := time.Local
	if tzName != "" {
		if l, err := time.LoadLocation(tzName); err == nil {
			loc = l
		}
	}
	localNow := now.In(loc)
	y, m, d := localNow.Date()

	thisMonthReset := clampDay(y, m, resetDay)
	var startYear int
	var startMonth time.Month
	if d >= thisMonthReset {
		startYear, startMonth = y, m
	} else {
		prev := time.Date(y, m, 1, 0, 0, 0, 0, loc).AddDate(0, -1, 0)
		startYear, startMonth = prev.Year(), prev.Month()
	}
	startDay := clampDay(startYear, startMonth, resetDay)
	start := time.Date(startYear, startMonth, startDay, 0, 0, 0, 0, loc)

	nextBase := time.Date(startYear, startMonth, 1, 0, 0, 0, 0, loc).AddDate(0, 1, 0)
	endDay := clampDay(nextBase.Year(), nextBase.Month(), resetDay)
	end := time.Date(nextBase.Year(), nextBase.Month(), endDay, 0, 0, 0, 0, loc)
	return start, end
}

func clampDay(year int, month time.Month, day int) int {
	lastDay := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if day > lastDay {
		return lastDay
	}
	return day
}

// ComputeDelta calculates counter increment safely across reboots or counter wraps.
// On first observation (hasPrev == false), delta is 0 so we don't attribute historical NIC bytes.
// If bootID changed or counter decreased (wrap/reboot), the new counter value itself is the increment.
func ComputeDelta(prevVal, currVal uint64, prevBootID, currBootID string, hasPrev bool) uint64 {
	if !hasPrev {
		return 0
	}
	if prevBootID != "" && currBootID != "" && prevBootID != currBootID {
		return currVal
	}
	if currVal < prevVal {
		return currVal
	}
	return currVal - prevVal
}

// UsedByMode returns counted traffic according to the node's billing mode.
func UsedByMode(bytesIn, bytesOut uint64, mode model.TrafficMode) uint64 {
	switch mode {
	case model.TrafficModeOut:
		return bytesOut
	case model.TrafficModeMax:
		if bytesIn > bytesOut {
			return bytesIn
		}
		return bytesOut
	default: // sum
		return bytesIn + bytesOut
	}
}

// Summarize computes the quota summary for a node at `now`.
func Summarize(node model.Node, p model.TrafficPeriod, now time.Time) QuotaSummary {
	start, end := p.PeriodStart, p.PeriodEnd
	if start.IsZero() || end.IsZero() {
		start, end = ComputePeriodWindow(now, node.ResetDay, node.Timezone)
	}
	used := UsedByMode(p.BytesIn, p.BytesOut, node.TrafficMode)

	loc := time.Local
	if node.Timezone != "" {
		if l, err := time.LoadLocation(node.Timezone); err == nil {
			loc = l
		}
	}
	localNow := now.In(loc)
	todayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
	endLocal := end.In(loc)
	endDayStart := time.Date(endLocal.Year(), endLocal.Month(), endLocal.Day(), 0, 0, 0, 0, loc)

	daysUntil := int(math.Round(endDayStart.Sub(todayStart).Hours() / 24))
	if daysUntil < 0 {
		daysUntil = 0
	}
	startLocal := start.In(loc)
	startDayStart := time.Date(startLocal.Year(), startLocal.Month(), startLocal.Day(), 0, 0, 0, 0, loc)
	resetToday := daysUntil == 0 || todayStart.Equal(startDayStart)

	sum := QuotaSummary{
		PeriodStart:    start,
		PeriodEnd:      end,
		BytesIn:        p.BytesIn,
		BytesOut:       p.BytesOut,
		UsedBytes:      used,
		QuotaBytes:     node.TrafficQuotaBytes,
		Unlimited:      node.TrafficQuotaBytes == 0,
		Mode:           node.TrafficMode,
		DaysUntilReset: daysUntil,
		ResetToday:     resetToday,
	}
	if !sum.Unlimited {
		if used < node.TrafficQuotaBytes {
			sum.RemainingBytes = node.TrafficQuotaBytes - used
		}
		sum.UsagePct = (float64(used) / float64(node.TrafficQuotaBytes)) * 100
		if sum.UsagePct > 100 {
			sum.UsagePct = 100
		}
	}
	return sum
}
