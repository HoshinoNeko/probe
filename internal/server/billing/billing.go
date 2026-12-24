package billing

import (
	"math"
	"strings"
	"time"

	"github.com/hoshinoneko/probe/internal/model"
	"github.com/hoshinoneko/probe/internal/server/fx"
)

type AssetSummary struct {
	Currency       string  `json:"currency"`
	AnnualTotal    float64 `json:"annual_total"`
	MonthlyAvg     float64 `json:"monthly_avg"`
	RemainingValue float64 `json:"remaining_value"`
	TotalPaid      float64 `json:"total_paid"`
	PricedCount    int     `json:"priced_count"`
	Calculating    bool    `json:"calculating"`
	Stale          bool    `json:"stale"`
}

// Calculate computes annualized cost, monthly average, and remaining asset value
// in targetCurrency across the provided visible nodes.
func Calculate(nodes []model.Node, targetCurrency string, fxSnap fx.Snapshot, now time.Time) AssetSummary {
	if strings.TrimSpace(targetCurrency) == "" {
		targetCurrency = "CNY"
	}
	targetCurrency = strings.ToUpper(targetCurrency)

	out := AssetSummary{
		Currency:    targetCurrency,
		Calculating: fxSnap.Calculating,
		Stale:       fxSnap.Stale,
	}
	if fxSnap.Calculating {
		return out
	}

	for _, n := range nodes {
		if n.PriceCents <= 0 {
			continue
		}
		price := float64(n.PriceCents) / 100.0
		converted, err := fx.Convert(price, n.Currency, targetCurrency, fxSnap.Rates)
		if err != nil {
			continue
		}
		out.PricedCount++
		out.TotalPaid += converted

		cycleDays := n.BillingCycle.Days()
		if cycleDays > 0 {
			out.AnnualTotal += converted * (365.0 / cycleDays)
			if n.ExpireAt != nil {
				remDays := n.ExpireAt.Sub(now).Hours() / 24.0
				if remDays > 0 {
					ratio := remDays / cycleDays
					if ratio > 1 {
						ratio = 1
					}
					out.RemainingValue += converted * ratio
				}
			}
		} else if n.BillingCycle == model.CycleOneTime {
			out.RemainingValue += converted
		}
	}

	out.AnnualTotal = round2(out.AnnualTotal)
	out.MonthlyAvg = round2(out.AnnualTotal / 12.0)
	out.RemainingValue = round2(out.RemainingValue)
	out.TotalPaid = round2(out.TotalPaid)
	return out
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
