package notify

import (
	"net"
	"strings"
	"testing"
	"time"
)

func TestSSRFIPBlocking(t *testing.T) {
	blocked := []string{"127.0.0.1", "::1", "169.254.169.254", "10.0.0.1", "172.16.0.5", "192.168.1.1", "0.0.0.0"}
	for _, s := range blocked {
		if !isBlockedSSRFIP(net.ParseIP(s), false) {
			t.Errorf("expected %s to be blocked when allowPrivate=false", s)
		}
	}
	// Loopback and cloud IMDS remain blocked even when allowPrivate=true
	for _, s := range []string{"127.0.0.1", "::1", "169.254.169.254"} {
		if !isBlockedSSRFIP(net.ParseIP(s), true) {
			t.Errorf("expected %s to remain blocked even when allowPrivate=true", s)
		}
	}
	// Public IPs are allowed
	for _, s := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"} {
		if isBlockedSSRFIP(net.ParseIP(s), false) {
			t.Errorf("expected public IP %s to be allowed", s)
		}
	}
}

func TestValidateOutboundURL(t *testing.T) {
	if err := ValidateOutboundURL("https://hooks.slack.com/services/a/b/c"); err != nil {
		t.Errorf("valid https url rejected: %v", err)
	}
	for _, bad := range []string{"", "file:///etc/passwd", "gopher://127.0.0.1:6379", "ftp://example.com"} {
		if err := ValidateOutboundURL(bad); err == nil {
			t.Errorf("expected bad url %q to fail validation", bad)
		}
	}
}

func TestFormatTelegramHTMLNoBackslashesAndBlockquote(t *testing.T) {
	ts := time.Date(2026, 12, 29, 23, 4, 4, 0, time.UTC)
	started := time.Date(2026, 12, 29, 23, 4, 4, 0, time.UTC)
	resolvedAt := time.Date(2026, 12, 29, 23, 15, 49, 0, time.UTC)

	trig := FormatTelegramHTML(Message{
		Event:       "alert_triggered",
		NodeID:      4,
		NodeName:    "US-SJC",
		CountryCode: "US",
		NodeIP:      "107.175.53.21",
		Type:        "offline",
		RuleName:    "节点离线",
		Level:       "critical",
		Detail:      "最后上报 23:02:07",
		Timestamp:   ts,
	})
	if strings.Contains(trig, `\[`) || strings.Contains(trig, `\_`) {
		t.Fatalf("unexpected markdown backslash escape in HTML output: %s", trig)
	}
	if !strings.Contains(trig, "<blockquote>") || !strings.Contains(trig, "🇺🇸 US-SJC") || !strings.Contains(trig, "107.175.53.21") {
		t.Fatalf("missing expected HTML blockquote fields: %s", trig)
	}

	res := FormatTelegramHTML(Message{
		Event:       "alert_resolved",
		NodeID:      4,
		NodeName:    "US-SJC",
		CountryCode: "US",
		Type:        "offline",
		RuleName:    "节点离线",
		Level:       "info",
		StartedAt:   started,
		DurationSec: int64(resolvedAt.Sub(started).Seconds()),
		Timestamp:   resolvedAt,
	})
	if !strings.Contains(res, "11m 45s") || !strings.Contains(res, "23:04:04 → 23:15:49") || !strings.Contains(res, "<blockquote>") {
		t.Fatalf("unexpected resolved HTML output: %s", res)
	}

	// HTML injection escaping
	escaped := FormatTelegramHTML(Message{
		Event:     "alert_triggered",
		NodeName:  "node<script>&1",
		RuleName:  "CPU",
		Detail:    "a < b & c > d",
		Level:     "warning",
		Timestamp: ts,
	})
	if strings.Contains(escaped, "<script>") {
		t.Fatalf("raw HTML tag not escaped: %s", escaped)
	}
}

func TestFormatTelegramBatchHTML(t *testing.T) {
	ts := time.Date(2026, 12, 29, 23, 4, 4, 0, time.UTC)
	msgs := make([]Message, 0, 6)
	for i := 0; i < 6; i++ {
		msgs = append(msgs, Message{
			Event:       "alert_triggered",
			NodeName:    "US-SJC",
			CountryCode: "US",
			RuleName:    "节点离线",
			Level:       "critical",
			Detail:      "最后上报 23:02:07",
			Timestamp:   ts,
		})
	}
	out := FormatTelegramBatchHTML(msgs)
	if !strings.Contains(out, "<blockquote expandable>") {
		t.Fatalf("expected expandable blockquote for >5 items, got: %s", out)
	}
	if !strings.Contains(out, "批量告警（6 项）") {
		t.Fatalf("missing batch header: %s", out)
	}
}

func TestTGMsgIDQuoteTracking(t *testing.T) {
	d := NewDispatcher(nil)
	d.saveTGMsgID(1, 4, "offline", 98765)
	if got := d.lookupTGMsgID(1, 4, "offline", false); got != 98765 {
		t.Fatalf("lookup non-consume = %d, want 98765", got)
	}
	if got := d.lookupTGMsgID(1, 4, "offline", true); got != 98765 {
		t.Fatalf("lookup consume = %d, want 98765", got)
	}
	if got := d.lookupTGMsgID(1, 4, "offline", false); got != 0 {
		t.Fatalf("expected cleared after consume, got %d", got)
	}
}
