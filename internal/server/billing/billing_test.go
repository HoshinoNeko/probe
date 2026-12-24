package billing

import (
	"testing"
	"time"

	"github.com/hoshinoneko/probe/internal/model"
	"github.com/hoshinoneko/probe/internal/server/fx"
)

func TestAssetCalculation(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	exp := now.AddDate(0, 0, 182) // ~half year left
	nodes := []model.Node{
		{
			PriceCents:   10000, // $100/year
			Currency:     "USD",
			BillingCycle: model.CycleYearly,
			ExpireAt:     &exp,
		},
		{
			PriceCents:   7000, // ¥70/month -> ¥840/year (~$120)
			Currency:     "CNY",
			BillingCycle: model.CycleMonthly,
		},
	}
	snap := fx.Snapshot{
		Rates:       map[string]float64{"USD": 1.0, "CNY": 7.0},
		Calculating: false,
	}

	res := Calculate(nodes, "CNY", snap, now)
	if res.PricedCount != 2 {
		t.Fatalf("expected priced_count=2, got %d", res.PricedCount)
	}
	if res.AnnualTotal <= 1500 || res.AnnualTotal >= 1600 {
		t.Fatalf("unexpected annual_total in CNY: %.2f", res.AnnualTotal)
	}
	if res.RemainingValue < 340 || res.RemainingValue > 360 {
		t.Fatalf("unexpected remaining_value in CNY: %.2f", res.RemainingValue)
	}
}
