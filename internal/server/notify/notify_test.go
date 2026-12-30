package notify

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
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

func TestValidateEmailConfig(t *testing.T) {
	validCases := []map[string]string{
		{"provider": "resend", "from": "Probe <alerts@example.com>", "to": "a@example.com, b@example.com", "api_key": "re_123"},
		{"provider": "sendgrid", "from": "alerts@example.com", "to": "ops@example.com", "api_key": "SG.abc"},
		{"provider": "mailgun", "from": "alerts@mg.example.com", "to": "ops@example.com", "api_key": "key-1", "domain": "mg.example.com", "region": "eu"},
		{"provider": "mailjet", "from": "alerts@example.com", "to": "ops@example.com", "api_key": "k", "api_secret": "s"},
		{"provider": "aliyun", "from": "alerts@mail.example.com", "to": "ops@example.com", "api_key": "ak", "api_secret": "sk", "region": "cn-hangzhou"},
		{"provider": "smtp", "from": "alerts@example.com", "to": "ops@example.com", "smtp_host": "smtp.gmail.com", "smtp_port": "587", "smtp_tls": "starttls"},
	}
	for _, cfg := range validCases {
		if err := ValidateEmailConfig(cfg); err != nil {
			t.Errorf("expected valid config for %s, got error: %v", cfg["provider"], err)
		}
	}

	invalidCases := []map[string]string{
		{"provider": "unknown", "from": "a@b.com", "to": "c@d.com"},
		{"provider": "resend", "from": "bad\r\nheader@b.com", "to": "c@d.com", "api_key": "k"},
		{"provider": "resend", "from": "a@b.com", "to": "bad-email", "api_key": "k"},
		{"provider": "resend", "from": "a@b.com", "to": "c@d.com", "api_key": ""},
		{"provider": "mailgun", "from": "a@b.com", "to": "c@d.com", "api_key": "k", "domain": "bad/domain"},
		{"provider": "mailjet", "from": "a@b.com", "to": "c@d.com", "api_key": "k"},
		{"provider": "smtp", "from": "a@b.com", "to": "c@d.com", "smtp_host": "smtp.example.com", "smtp_port": "99999"},
		{"provider": "resend", "from": "a@b.com", "to": "c@d.com", "api_key": "k", "api_base": "file:///etc/passwd"},
	}
	for _, cfg := range invalidCases {
		if err := ValidateEmailConfig(cfg); err == nil {
			t.Errorf("expected invalid config %+v to fail", cfg)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEmailProvidersHTTPPayloads(t *testing.T) {
	var lastPath, lastAuth, lastHeaderKey string
	var lastBody map[string]any
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			lastPath = r.URL.Path
			lastAuth = r.Header.Get("Authorization")
			if v := r.Header.Get("api-key"); v != "" {
				lastHeaderKey = v
			} else if v := r.Header.Get("X-Postmark-Server-Token"); v != "" {
				lastHeaderKey = v
			} else {
				lastHeaderKey = ""
			}
			lastBody = nil
			if r.Body != nil {
				_ = json.NewDecoder(r.Body).Decode(&lastBody)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"id":"ok"}`)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	d := &Dispatcher{httpClient: client, tgMsgIDs: make(map[tgMsgKey]tgMsgRef)}
	msg := Message{
		Event:       "alert_triggered",
		NodeName:    "US-SJC",
		CountryCode: "US",
		NodeIP:      "107.175.53.21",
		RuleName:    "节点离线",
		Level:       "critical",
		Detail:      "最后上报 23:02:07",
		Timestamp:   time.Date(2026, 12, 29, 23, 4, 4, 0, time.UTC),
	}

	mockBase := "https://mock.email.test"
	tests := []struct {
		provider string
		cfg      map[string]string
		wantPath string
	}{
		{"resend", map[string]string{"provider": "resend", "api_key": "re_test", "from": "Probe <a@ex.com>", "to": "b@ex.com", "api_base": mockBase}, "/emails"},
		{"sendgrid", map[string]string{"provider": "sendgrid", "api_key": "sg_test", "from": "a@ex.com", "to": "b@ex.com", "api_base": mockBase}, "/v3/mail/send"},
		{"mailgun", map[string]string{"provider": "mailgun", "api_key": "mg_test", "domain": "mg.ex.com", "from": "a@mg.ex.com", "to": "b@ex.com", "api_base": mockBase}, "/v3/mg.ex.com/messages"},
		{"brevo", map[string]string{"provider": "brevo", "api_key": "br_test", "from": "a@ex.com", "to": "b@ex.com", "api_base": mockBase}, "/v3/smtp/email"},
		{"postmark", map[string]string{"provider": "postmark", "api_key": "pm_test", "from": "a@ex.com", "to": "b@ex.com", "api_base": mockBase}, "/email"},
		{"mailjet", map[string]string{"provider": "mailjet", "api_key": "mj_k", "api_secret": "mj_s", "from": "a@ex.com", "to": "b@ex.com", "api_base": mockBase}, "/v3.1/send"},
		{"mailersend", map[string]string{"provider": "mailersend", "api_key": "ms_test", "from": "a@ex.com", "to": "b@ex.com", "api_base": mockBase}, "/v1/email"},
		{"aliyun", map[string]string{"provider": "aliyun", "api_key": "ak_id", "api_secret": "ak_sec", "from": "a@ex.com", "to": "b@ex.com", "api_base": mockBase + "/"}, "/"},
	}

	for _, tc := range tests {
		if err := d.sendEmail(context.Background(), tc.cfg, msg); err != nil {
			t.Fatalf("provider %s failed: %v", tc.provider, err)
		}
		if lastPath != tc.wantPath {
			t.Errorf("provider %s path = %q, want %q", tc.provider, lastPath, tc.wantPath)
		}
		if tc.provider == "resend" && lastAuth != "Bearer re_test" {
			t.Errorf("resend auth = %q", lastAuth)
		}
		if tc.provider == "brevo" && lastHeaderKey != "br_test" {
			t.Errorf("brevo api-key = %q", lastHeaderKey)
		}
		if tc.provider == "postmark" && lastHeaderKey != "pm_test" {
			t.Errorf("postmark token = %q", lastHeaderKey)
		}
	}
}

func TestFormatEmailAndBatch(t *testing.T) {
	ts := time.Date(2026, 12, 29, 23, 15, 49, 0, time.UTC)
	subj, htmlBody, textBody := FormatEmail(Message{
		Event:       "alert_resolved",
		NodeName:    "US-SJC",
		CountryCode: "US",
		RuleName:    "节点离线",
		StartedAt:   ts.Add(-11*time.Minute - 45*time.Second),
		DurationSec: 705,
		Timestamp:   ts,
	})
	if !strings.Contains(subj, "US-SJC") || !strings.Contains(htmlBody, "11m 45s") || !strings.Contains(textBody, "11m 45s") {
		t.Fatalf("unexpected resolved email: subj=%q", subj)
	}

	bSubj, bHTML, _ := FormatEmailBatch([]Message{
		{Event: "alert_triggered", NodeName: "US-SJC", CountryCode: "US", RuleName: "节点离线", Detail: "最后上报 23:02:07", Timestamp: ts},
		{Event: "alert_triggered", NodeName: "US-LAX", CountryCode: "US", RuleName: "节点离线", Detail: "最后上报 23:02:08", Timestamp: ts},
	})
	if !strings.Contains(bSubj, "批量告警（2 项）") || !strings.Contains(bHTML, "US-LAX") {
		t.Fatalf("unexpected batch email: subj=%q", bSubj)
	}
}
