package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/hoshinoneko/probe/internal/crypto"
	"github.com/hoshinoneko/probe/internal/model"
)

type Message struct {
	Event     string    `json:"event"` // alert_triggered, alert_resolved, test
	NodeID    int64     `json:"node_id,omitempty"`
	NodeName  string    `json:"node_name,omitempty"`
	Type      string    `json:"type,omitempty"`
	Level     string    `json:"level"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Timestamp time.Time `json:"timestamp"`
}

type Dispatcher struct {
	box          *crypto.Box
	httpClient   *http.Client
	allowPrivate bool
}

func NewDispatcher(box *crypto.Box) *Dispatcher {
	allowPrivate := strings.EqualFold(os.Getenv("PROBE_NOTIFY_ALLOW_PRIVATE"), "true")
	dialer := &net.Dialer{Timeout: 8 * time.Second}

	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, errors.New("no resolved IP addresses")
			}
			for _, ipAddr := range ips {
				if isBlockedSSRFIP(ipAddr.IP, allowPrivate) {
					return nil, fmt.Errorf("blocked target IP %s (SSRF protection)", ipAddr.IP.String())
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}

	return &Dispatcher{
		box:          box,
		allowPrivate: allowPrivate,
		httpClient: &http.Client{
			Timeout:   10 * time.Second,
			Transport: transport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return errors.New("redirects are disabled for outbound notifications")
			},
		},
	}
}

func isBlockedSSRFIP(ip net.IP, allowPrivate bool) bool {
	if ip == nil {
		return true
	}
	// Always block loopback, link-local (including cloud metadata 169.254.169.254), multicast, unspecified
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if !allowPrivate && ip.IsPrivate() {
		return true
	}
	return false
}

// ValidateOutboundURL verifies that an outbound webhook/API URL uses http/https and a valid host.
func ValidateOutboundURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return errors.New("无效的 URL")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return errors.New("仅支持 http/https 协议")
	}
	if u.Host == "" {
		return errors.New("URL 缺少主机名")
	}
	return nil
}

func (d *Dispatcher) SendAll(ctx context.Context, channels []model.NotifyChannel, msg Message) {
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		if err := d.SendOne(ctx, ch, msg); err != nil {
			slog.Warn("notify send failed", "channel", ch.Name, "type", ch.Type, "err", err)
		}
	}
}

func (d *Dispatcher) SendOne(ctx context.Context, ch model.NotifyChannel, msg Message) error {
	cfg := ch.Config
	if len(cfg) == 0 && ch.ConfigEncrypted != "" && d.box != nil {
		plain, err := d.box.Decrypt(ch.ConfigEncrypted)
		if err != nil {
			return fmt.Errorf("decrypt channel config: %w", err)
		}
		if err := json.Unmarshal([]byte(plain), &cfg); err != nil {
			return fmt.Errorf("unmarshal channel config: %w", err)
		}
	}

	switch strings.ToLower(ch.Type) {
	case "telegram":
		return d.sendTelegram(ctx, cfg, msg)
	case "webhook":
		return d.sendWebhook(ctx, cfg, msg)
	default:
		return fmt.Errorf("unsupported notify channel type: %s", ch.Type)
	}
}

func (d *Dispatcher) sendTelegram(ctx context.Context, cfg map[string]string, msg Message) error {
	token := strings.TrimSpace(cfg["bot_token"])
	chatID := strings.TrimSpace(cfg["chat_id"])
	if token == "" || chatID == "" {
		return fmt.Errorf("telegram bot_token or chat_id missing")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg["api_base"]), "/")
	if baseURL == "" {
		baseURL = "https://api.telegram.org"
	}
	if err := ValidateOutboundURL(baseURL); err != nil {
		return err
	}

	icon := "🔔"
	switch msg.Event {
	case "alert_resolved":
		icon = "✅"
	case "alert_triggered":
		if msg.Level == "critical" {
			icon = "🔴"
		} else {
			icon = "🟡"
		}
	}
	text := fmt.Sprintf("%s *%s*\n%s\n`%s`",
		icon,
		escapeTG(msg.Title),
		escapeTG(msg.Body),
		msg.Timestamp.Format("2006-01-02 15:04:05 MST"),
	)

	payload, _ := json.Marshal(map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"parse_mode":               "Markdown",
		"disable_web_page_preview": true,
	})
	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", baseURL, token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("telegram status %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

func escapeTG(s string) string {
	r := strings.NewReplacer("_", "\\_", "*", "\\*", "`", "\\`", "[", "\\[")
	return r.Replace(s)
}

func (d *Dispatcher) sendWebhook(ctx context.Context, cfg map[string]string, msg Message) error {
	urlStr := strings.TrimSpace(cfg["url"])
	if err := ValidateOutboundURL(urlStr); err != nil {
		return err
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, urlStr, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "probe-notifier/1.0")
	if secret := strings.TrimSpace(cfg["secret"]); secret != "" {
		req.Header.Set("X-Probe-Signature", crypto.ComputeWebhookHMAC(secret, payload))
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("webhook status %d: %s", resp.StatusCode, string(b))
	}
	return nil
}
