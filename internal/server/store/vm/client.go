package vm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sample represents a single metric observation buffered for batch import to VictoriaMetrics.
type Sample struct {
	Metric    string
	Labels    map[string]string
	Value     float64
	Timestamp int64 // unix milliseconds
}

// SeriesPoint is a single (timestamp_sec, value) data point returned to history charts.
type SeriesPoint struct {
	Timestamp int64   `json:"ts"`
	Value     float64 `json:"v"`
}

// SeriesResult represents one labeled time-series returned from VM range query.
type SeriesResult struct {
	Labels map[string]string `json:"labels"`
	Points []SeriesPoint     `json:"points"`
}

type cacheEntry struct {
	expiresAt time.Time
	result    []SeriesResult
}

type Client struct {
	hotURL     string
	archiveURL string
	httpClient *http.Client

	mu     sync.Mutex
	buffer []Sample

	cacheMu sync.RWMutex
	cache   map[string]cacheEntry
}

func NewClient(hotURL, archiveURL string) *Client {
	return &Client{
		hotURL:     strings.TrimRight(hotURL, "/"),
		archiveURL: strings.TrimRight(archiveURL, "/"),
		httpClient: &http.Client{Timeout: 10 * time.Second},
		buffer:     make([]Sample, 0, 1024),
		cache:      make(map[string]cacheEntry),
	}
}

// StartFlusher periodically flushes buffered metrics to vm-hot.
func (c *Client) StartFlusher(ctx context.Context) {
	if c.hotURL == "" {
		return
	}
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				c.Flush(context.Background())
				return
			case <-ticker.C:
				c.Flush(ctx)
			}
		}
	}()
}

// Enqueue adds samples into the in-memory batch buffer; flushes immediately if >= 5000 points.
func (c *Client) Enqueue(samples ...Sample) {
	if c.hotURL == "" || len(samples) == 0 {
		return
	}
	var toFlush []Sample
	c.mu.Lock()
	c.buffer = append(c.buffer, samples...)
	if len(c.buffer) >= 5000 {
		toFlush = c.buffer
		c.buffer = make([]Sample, 0, 1024)
	}
	c.mu.Unlock()

	if len(toFlush) > 0 {
		go c.writeBatch(context.Background(), toFlush)
	}
}

func (c *Client) Flush(ctx context.Context) {
	if c.hotURL == "" {
		return
	}
	c.mu.Lock()
	if len(c.buffer) == 0 {
		c.mu.Unlock()
		return
	}
	batch := c.buffer
	c.buffer = make([]Sample, 0, 1024)
	c.mu.Unlock()

	c.writeBatch(ctx, batch)
}

func (c *Client) writeBatch(ctx context.Context, batch []Sample) {
	var buf bytes.Buffer
	for _, s := range batch {
		buf.WriteString(s.Metric)
		if len(s.Labels) > 0 {
			buf.WriteByte('{')
			first := true
			for k, v := range s.Labels {
				if !first {
					buf.WriteByte(',')
				}
				first = false
				buf.WriteString(k)
				buf.WriteString(`="`)
				buf.WriteString(escapeLabelVal(v))
				buf.WriteByte('"')
			}
			buf.WriteByte('}')
		}
		buf.WriteByte(' ')
		buf.WriteString(strconv.FormatFloat(s.Value, 'f', -1, 64))
		buf.WriteByte(' ')
		buf.WriteString(strconv.FormatInt(s.Timestamp, 10))
		buf.WriteByte('\n')
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.hotURL+"/api/v1/import/prometheus", &buf)
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "text/plain")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		slog.Warn("vm import failed", "err", err, "points", len(batch))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		slog.Warn("vm import bad status", "status", resp.StatusCode, "body", string(body))
	}
}

func escapeLabelVal(v string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
	return r.Replace(v)
}

// QueryRange automatically routes <= 7d queries to vm-hot and > 7d queries to vm-archive (rollup metrics).
func (c *Client) QueryRange(ctx context.Context, metricName string, nodeID int64, rng string) ([]SeriesResult, error) {
	dur, step, useArchive := resolveRange(rng)
	baseURL := c.hotURL
	queryMetric := metricName
	if useArchive && c.archiveURL != "" {
		baseURL = c.archiveURL
		queryMetric = archiveMetricName(metricName)
	}
	if baseURL == "" {
		return nil, nil
	}

	cacheKey := fmt.Sprintf("%s|%d|%s", queryMetric, nodeID, rng)
	c.cacheMu.RLock()
	if ent, ok := c.cache[cacheKey]; ok && time.Now().Before(ent.expiresAt) {
		c.cacheMu.RUnlock()
		return ent.result, nil
	}
	c.cacheMu.RUnlock()

	now := time.Now().UTC()
	start := now.Add(-dur)
	promQL := fmt.Sprintf(`%s{node="%d"}`, queryMetric, nodeID)

	u, err := url.Parse(baseURL + "/api/v1/query_range")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("query", promQL)
	q.Set("start", strconv.FormatInt(start.Unix(), 10))
	q.Set("end", strconv.FormatInt(now.Unix(), 10))
	q.Set("step", strconv.Itoa(step))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vm query status %d", resp.StatusCode)
	}

	var parsed struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Values [][]any           `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, err
	}

	var out []SeriesResult
	for _, r := range parsed.Data.Result {
		sr := SeriesResult{
			Labels: r.Metric,
			Points: make([]SeriesPoint, 0, len(r.Values)),
		}
		for _, pair := range r.Values {
			if len(pair) < 2 {
				continue
			}
			tsFloat, _ := pair[0].(float64)
			valStr, _ := pair[1].(string)
			val, err := strconv.ParseFloat(valStr, 64)
			if err != nil {
				continue
			}
			sr.Points = append(sr.Points, SeriesPoint{
				Timestamp: int64(tsFloat),
				Value:     val,
			})
		}
		out = append(out, sr)
	}

	c.cacheMu.Lock()
	c.cache[cacheKey] = cacheEntry{
		expiresAt: time.Now().Add(30 * time.Second),
		result:    out,
	}
	c.cacheMu.Unlock()
	return out, nil
}

func resolveRange(rng string) (dur time.Duration, stepSec int, useArchive bool) {
	switch rng {
	case "1h":
		return 1 * time.Hour, 15, false
	case "6h":
		return 6 * time.Hour, 60, false
	case "24h", "1d":
		return 24 * time.Hour, 240, false
	case "7d":
		return 7 * 24 * time.Hour, 1800, false
	case "30d":
		return 30 * 24 * time.Hour, 7200, true
	case "90d":
		return 90 * 24 * time.Hour, 21600, true
	case "1y":
		return 365 * 24 * time.Hour, 86400, true
	default:
		return 6 * time.Hour, 60, false
	}
}

func archiveMetricName(m string) string {
	switch m {
	case "probe_net_rx_bytes_total", "probe_net_tx_bytes_total":
		return m + ":last5m"
	default:
		return m + ":avg5m"
	}
}
