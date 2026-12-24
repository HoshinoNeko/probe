package fx

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/hoshinoneko/probe/internal/model"
)

type RateStore interface {
	ListExchangeRates(ctx context.Context) ([]model.ExchangeRate, error)
	UpsertExchangeRates(ctx context.Context, rates []model.ExchangeRate) error
}

type Snapshot struct {
	Rates       map[string]float64 `json:"rates"` // 1 USD = rate <Currency>
	UpdatedAt   *time.Time         `json:"updated_at,omitempty"`
	Stale       bool               `json:"stale"`
	Calculating bool               `json:"calculating"`
}

type Service struct {
	store      RateStore
	httpClient *http.Client
	endpoint   string

	mu          sync.RWMutex
	rates       map[string]float64
	updatedAt   *time.Time
	stale       bool
	calculating bool
}

func NewService(store RateStore) *Service {
	return &Service{
		store:       store,
		httpClient:  &http.Client{Timeout: 10 * time.Second},
		endpoint:    "https://api.frankfurter.app/latest?from=USD",
		rates:       map[string]float64{"USD": 1.0},
		calculating: true,
	}
}

// Start loads cached rates from DB, performs an immediate fetch, and refreshes hourly.
func (s *Service) Start(ctx context.Context) {
	if s.store != nil {
		if cached, err := s.store.ListExchangeRates(ctx); err == nil && len(cached) > 0 {
			s.mu.Lock()
			s.rates = map[string]float64{"USD": 1.0}
			var latest time.Time
			for _, r := range cached {
				s.rates[strings.ToUpper(r.Currency)] = r.RateToUSD
				if r.FetchedAt.After(latest) {
					latest = r.FetchedAt
				}
			}
			if !latest.IsZero() {
				t := latest
				s.updatedAt = &t
				s.stale = time.Since(latest) > 3*time.Hour
				s.calculating = false
			}
			s.mu.Unlock()
		}
	}

	go func() {
		s.Refresh(ctx)
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.Refresh(ctx)
			}
		}
	}()
}

func (s *Service) Refresh(ctx context.Context) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoint, nil)
	if err != nil {
		s.markStale()
		return
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		slog.Warn("fx refresh failed", "err", err)
		s.markStale()
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		slog.Warn("fx refresh bad status", "status", resp.StatusCode)
		s.markStale()
		return
	}

	var body struct {
		Base  string             `json:"base"`
		Rates map[string]float64 `json:"rates"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || len(body.Rates) == 0 {
		slog.Warn("fx decode failed", "err", err)
		s.markStale()
		return
	}

	now := time.Now().UTC()
	next := make(map[string]float64, len(body.Rates)+1)
	next["USD"] = 1.0
	var rows []model.ExchangeRate
	rows = append(rows, model.ExchangeRate{Currency: "USD", RateToUSD: 1.0, FetchedAt: now})
	for k, v := range body.Rates {
		if v <= 0 {
			continue
		}
		code := strings.ToUpper(k)
		next[code] = v
		rows = append(rows, model.ExchangeRate{Currency: code, RateToUSD: v, FetchedAt: now})
	}
	// Ensure HKD/TWD fallback approximation if ECB doesn't include TWD
	if _, ok := next["HKD"]; !ok {
		next["HKD"] = 7.78
	}

	if s.store != nil {
		if err := s.store.UpsertExchangeRates(ctx, rows); err != nil {
			slog.Warn("fx persist failed", "err", err)
		}
	}

	s.mu.Lock()
	s.rates = next
	s.updatedAt = &now
	s.stale = false
	s.calculating = false
	s.mu.Unlock()
}

func (s *Service) markStale() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.updatedAt != nil {
		s.stale = true
		s.calculating = false
	}
}

func (s *Service) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make(map[string]float64, len(s.rates))
	for k, v := range s.rates {
		cp[k] = v
	}
	return Snapshot{
		Rates:       cp,
		UpdatedAt:   s.updatedAt,
		Stale:       s.stale,
		Calculating: s.calculating,
	}
}

// Convert converts amount from `from` currency into `to` currency.
func Convert(amount float64, from, to string, rates map[string]float64) (float64, error) {
	from = strings.ToUpper(strings.TrimSpace(from))
	to = strings.ToUpper(strings.TrimSpace(to))
	if from == "" {
		from = "USD"
	}
	if to == "" {
		to = "USD"
	}
	if from == to {
		return amount, nil
	}
	rFrom, ok1 := rates[from]
	rTo, ok2 := rates[to]
	if !ok1 || rFrom <= 0 || !ok2 || rTo <= 0 {
		return 0, fmt.Errorf("missing exchange rate for %s -> %s", from, to)
	}
	usd := amount / rFrom
	return usd * rTo, nil
}
