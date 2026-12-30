package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/hoshinoneko/probe/internal/crypto"
	"github.com/hoshinoneko/probe/internal/model"
)

type Message struct {
	Event       string    `json:"event"` // alert_triggered, alert_resolved, test
	NodeID      int64     `json:"node_id,omitempty"`
	NodeName    string    `json:"node_name,omitempty"`
	CountryCode string    `json:"country_code,omitempty"`
	NodeIP      string    `json:"node_ip,omitempty"`
	Type        string    `json:"type,omitempty"`
	RuleName    string    `json:"rule_name,omitempty"`
	Level       string    `json:"level"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	Detail      string    `json:"detail,omitempty"` // Concise detail without repeating node/rule names
	Renotify    bool      `json:"renotify,omitempty"`
	StartedAt   time.Time `json:"started_at,omitempty"`
	DurationSec int64     `json:"duration_sec,omitempty"`
	Timestamp   time.Time `json:"timestamp"`
}

type tgMsgKey struct {
	channelID int64
	nodeID    int64
	ruleType  string
}

type tgMsgRef struct {
	messageID int64
	savedAt   time.Time
}

type Dispatcher struct {
	box          *crypto.Box
	httpClient   *http.Client
	allowPrivate bool

	tgMu     sync.Mutex
	tgMsgIDs map[tgMsgKey]tgMsgRef
}

func NewDispatcher(box *crypto.Box) *Dispatcher {
	allowPrivate := strings.EqualFold(os.Getenv("PROBE_NOTIFY_ALLOW_PRIVATE"), "true")
	d := &Dispatcher{
		box:          box,
		allowPrivate: allowPrivate,
		tgMsgIDs:     make(map[tgMsgKey]tgMsgRef),
	}

	transport := &http.Transport{
		DialContext: d.dialSafe,
	}
	d.httpClient = &http.Client{
		Timeout:   10 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return errors.New("redirects are disabled for outbound notifications")
		},
	}
	return d
}

func (d *Dispatcher) dialSafe(ctx context.Context, network, addr string) (net.Conn, error) {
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
		if isBlockedSSRFIP(ipAddr.IP, d.allowPrivate) {
			return nil, fmt.Errorf("blocked target IP %s (SSRF protection)", ipAddr.IP.String())
		}
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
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

// SendBatch dispatches a group of same-tick alerts.
// For Telegram, >=2 messages are merged into a single blockquote digest to avoid chat flooding;
// for Webhooks, each event is still delivered individually for automation compatibility.
func (d *Dispatcher) SendBatch(ctx context.Context, channels []model.NotifyChannel, msgs []Message) {
	if len(msgs) == 0 {
		return
	}
	if len(msgs) == 1 {
		d.SendAll(ctx, channels, msgs[0])
		return
	}
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		switch strings.ToLower(ch.Type) {
		case "telegram":
			cfg, err := d.resolveConfig(ch)
			if err != nil {
				slog.Warn("notify config decrypt failed", "channel", ch.Name, "err", err)
				continue
			}
			if err := d.sendTelegramBatch(ctx, ch.ID, cfg, msgs); err != nil {
				slog.Warn("notify batch send failed", "channel", ch.Name, "type", ch.Type, "err", err)
			}
		case "email":
			cfg, err := d.resolveConfig(ch)
			if err != nil {
				slog.Warn("notify config decrypt failed", "channel", ch.Name, "err", err)
				continue
			}
			if err := d.sendEmailBatch(ctx, cfg, msgs); err != nil {
				slog.Warn("notify email batch send failed", "channel", ch.Name, "type", ch.Type, "err", err)
			}
		default:
			for _, m := range msgs {
				if err := d.SendOne(ctx, ch, m); err != nil {
					slog.Warn("notify send failed", "channel", ch.Name, "type", ch.Type, "err", err)
				}
			}
		}
	}
}

func (d *Dispatcher) resolveConfig(ch model.NotifyChannel) (map[string]string, error) {
	cfg := ch.Config
	if len(cfg) == 0 && ch.ConfigEncrypted != "" && d.box != nil {
		plain, err := d.box.Decrypt(ch.ConfigEncrypted)
		if err != nil {
			return nil, fmt.Errorf("decrypt channel config: %w", err)
		}
		if err := json.Unmarshal([]byte(plain), &cfg); err != nil {
			return nil, fmt.Errorf("unmarshal channel config: %w", err)
		}
	}
	return cfg, nil
}

func (d *Dispatcher) SendOne(ctx context.Context, ch model.NotifyChannel, msg Message) error {
	cfg, err := d.resolveConfig(ch)
	if err != nil {
		return err
	}

	switch strings.ToLower(ch.Type) {
	case "telegram":
		return d.sendTelegram(ctx, ch.ID, cfg, msg)
	case "webhook":
		return d.sendWebhook(ctx, cfg, msg)
	case "email":
		return d.sendEmail(ctx, cfg, msg)
	default:
		return fmt.Errorf("unsupported notify channel type: %s", ch.Type)
	}
}

func (d *Dispatcher) saveTGMsgID(channelID, nodeID int64, ruleType string, messageID int64) {
	if messageID <= 0 || nodeID <= 0 || ruleType == "" {
		return
	}
	now := time.Now()
	d.tgMu.Lock()
	defer d.tgMu.Unlock()
	if len(d.tgMsgIDs) >= 1024 {
		cutoff := now.Add(-7 * 24 * time.Hour)
		for k, v := range d.tgMsgIDs {
			if v.savedAt.Before(cutoff) {
				delete(d.tgMsgIDs, k)
			}
		}
	}
	d.tgMsgIDs[tgMsgKey{channelID: channelID, nodeID: nodeID, ruleType: ruleType}] = tgMsgRef{
		messageID: messageID,
		savedAt:   now,
	}
}

func (d *Dispatcher) lookupTGMsgID(channelID, nodeID int64, ruleType string, consume bool) int64 {
	if nodeID <= 0 || ruleType == "" {
		return 0
	}
	k := tgMsgKey{channelID: channelID, nodeID: nodeID, ruleType: ruleType}
	d.tgMu.Lock()
	defer d.tgMu.Unlock()
	ref, ok := d.tgMsgIDs[k]
	if !ok {
		return 0
	}
	if consume {
		delete(d.tgMsgIDs, k)
	}
	return ref.messageID
}

func (d *Dispatcher) sendTelegram(ctx context.Context, channelID int64, cfg map[string]string, msg Message) error {
	text := FormatTelegramHTML(msg)
	var replyTo int64
	disableNotify := false

	switch msg.Event {
	case "alert_resolved":
		replyTo = d.lookupTGMsgID(channelID, msg.NodeID, msg.Type, true)
	case "alert_triggered":
		if msg.Renotify {
			replyTo = d.lookupTGMsgID(channelID, msg.NodeID, msg.Type, false)
			disableNotify = true
		}
	}

	sentID, err := d.postTelegramHTML(ctx, cfg, text, replyTo, disableNotify)
	if err != nil {
		return err
	}
	if msg.Event == "alert_triggered" && !msg.Renotify && sentID > 0 {
		d.saveTGMsgID(channelID, msg.NodeID, msg.Type, sentID)
	}
	return nil
}

func (d *Dispatcher) sendTelegramBatch(ctx context.Context, channelID int64, cfg map[string]string, msgs []Message) error {
	text := FormatTelegramBatchHTML(msgs)
	allRenotify := true
	for _, m := range msgs {
		if !m.Renotify {
			allRenotify = false
			break
		}
	}
	sentID, err := d.postTelegramHTML(ctx, cfg, text, 0, allRenotify)
	if err != nil {
		return err
	}
	for _, m := range msgs {
		switch m.Event {
		case "alert_triggered":
			if !m.Renotify && sentID > 0 {
				d.saveTGMsgID(channelID, m.NodeID, m.Type, sentID)
			}
		case "alert_resolved":
			d.lookupTGMsgID(channelID, m.NodeID, m.Type, true)
		}
	}
	return nil
}

func (d *Dispatcher) postTelegramHTML(ctx context.Context, cfg map[string]string, text string, replyToMsgID int64, disableNotification bool) (int64, error) {
	token := strings.TrimSpace(cfg["bot_token"])
	chatID := strings.TrimSpace(cfg["chat_id"])
	if token == "" || chatID == "" {
		return 0, fmt.Errorf("telegram bot_token or chat_id missing")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg["api_base"]), "/")
	if baseURL == "" {
		baseURL = "https://api.telegram.org"
	}
	if err := ValidateOutboundURL(baseURL); err != nil {
		return 0, err
	}

	bodyMap := map[string]any{
		"chat_id":    chatID,
		"text":       text,
		"parse_mode": "HTML",
		"link_preview_options": map[string]any{
			"is_disabled": true,
		},
	}
	if replyToMsgID > 0 {
		bodyMap["reply_parameters"] = map[string]any{
			"message_id":                replyToMsgID,
			"allow_sending_without_reply": true,
		}
	}
	if disableNotification {
		bodyMap["disable_notification"] = true
	}

	payload, _ := json.Marshal(bodyMap)
	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", baseURL, token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return 0, fmt.Errorf("telegram status %d: %s", resp.StatusCode, string(respBytes))
	}
	var tgResp struct {
		OK     bool `json:"ok"`
		Result struct {
			MessageID int64 `json:"message_id"`
		} `json:"result"`
	}
	_ = json.Unmarshal(respBytes, &tgResp)
	return tgResp.Result.MessageID, nil
}

// FormatTelegramHTML renders a single alert/test message using Telegram HTML + blockquote.
func FormatTelegramHTML(msg Message) string {
	esc := html.EscapeString
	ts := msg.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}
	timeStr := ts.Format("2006-01-02 15:04:05")

	// Test or generic message without node metadata
	if msg.NodeName == "" {
		return fmt.Sprintf("🔔 <b>%s</b>\n<blockquote>%s</blockquote>\n<i>🕒 %s</i>",
			esc(msg.Title),
			esc(msg.Body),
			timeStr,
		)
	}

	nodeHeader := formatNodeDisplay(msg.CountryCode, msg.NodeName)
	ruleLabel := msg.RuleName
	if ruleLabel == "" {
		ruleLabel = msg.Type
	}
	detail := strings.TrimSpace(msg.Detail)
	if detail == "" {
		detail = msg.Body
	}

	var icon, badge string
	var quoteLines []string

	switch msg.Event {
	case "alert_resolved":
		icon = "✅"
		badge = "已恢复"
		if ruleLabel != "" {
			quoteLines = append(quoteLines, fmt.Sprintf("告警项：%s", esc(ruleLabel)))
		}
		if msg.DurationSec > 0 {
			durLine := fmt.Sprintf("持续时长：<b>%s</b>", FormatDuration(time.Duration(msg.DurationSec)*time.Second))
			if !msg.StartedAt.IsZero() {
				durLine += fmt.Sprintf("（%s → %s）", msg.StartedAt.Format("15:04:05"), ts.Format("15:04:05"))
			}
			quoteLines = append(quoteLines, durLine)
		} else {
			quoteLines = append(quoteLines, esc(detail))
		}
	case "alert_triggered":
		if msg.Renotify {
			icon = "🟠"
			badge = "持续告警"
			if ruleLabel != "" {
				badge = "持续告警 · " + ruleLabel
			}
		} else if msg.Level == "critical" {
			icon = "🔴"
			badge = ruleLabel
		} else {
			icon = "🟡"
			badge = ruleLabel
		}
		if detail != "" {
			quoteLines = append(quoteLines, esc(detail))
		}
		var meta []string
		if msg.Renotify && msg.DurationSec > 0 {
			meta = append(meta, fmt.Sprintf("已持续 <b>%s</b>", FormatDuration(time.Duration(msg.DurationSec)*time.Second)))
		}
		if msg.NodeIP != "" {
			meta = append(meta, fmt.Sprintf("IP <code>%s</code>", esc(msg.NodeIP)))
		}
		if len(meta) > 0 {
			quoteLines = append(quoteLines, strings.Join(meta, " · "))
		}
	default:
		icon = "🔔"
		badge = ruleLabel
		quoteLines = append(quoteLines, esc(detail))
	}

	header := fmt.Sprintf("%s <b>%s</b>", icon, nodeHeader)
	if badge != "" {
		header += fmt.Sprintf(" · <code>%s</code>", esc(badge))
	}
	return fmt.Sprintf("%s\n<blockquote>%s</blockquote>\n<i>🕒 %s</i>",
		header,
		strings.Join(quoteLines, "\n"),
		timeStr,
	)
}

// FormatTelegramBatchHTML renders >=2 same-tick alerts into one compact blockquote digest.
func FormatTelegramBatchHTML(msgs []Message) string {
	esc := html.EscapeString
	first := msgs[0]
	ts := first.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}

	icon := "🔴"
	heading := fmt.Sprintf("批量告警（%d 项）", len(msgs))
	switch {
	case first.Event == "alert_resolved":
		icon = "✅"
		heading = fmt.Sprintf("批量恢复（%d 项）", len(msgs))
	case first.Renotify:
		icon = "🟠"
		heading = fmt.Sprintf("持续告警汇总（%d 项）", len(msgs))
	default:
		hasCritical := false
		for _, m := range msgs {
			if m.Level == "critical" {
				hasCritical = true
				break
			}
		}
		if !hasCritical {
			icon = "🟡"
		}
	}

	lines := make([]string, 0, len(msgs))
	for _, m := range msgs {
		nodeDisp := formatNodeDisplay(m.CountryCode, m.NodeName)
		ruleLbl := m.RuleName
		if ruleLbl == "" {
			ruleLbl = m.Type
		}
		detail := strings.TrimSpace(m.Detail)
		if detail == "" {
			detail = m.Body
		}
		if m.Event == "alert_resolved" {
			line := fmt.Sprintf("• <b>%s</b> · <code>%s</code>", nodeDisp, esc(ruleLbl))
			if m.DurationSec > 0 {
				line += fmt.Sprintf("（持续 %s）", FormatDuration(time.Duration(m.DurationSec)*time.Second))
			}
			lines = append(lines, line)
		} else {
			line := fmt.Sprintf("• <b>%s</b> · <code>%s</code>", nodeDisp, esc(ruleLbl))
			if detail != "" {
				line += " — " + esc(detail)
			}
			if m.Renotify && m.DurationSec > 0 {
				line += fmt.Sprintf("（已持续 %s）", FormatDuration(time.Duration(m.DurationSec)*time.Second))
			}
			lines = append(lines, line)
		}
	}

	quoteOpen := "<blockquote>"
	if len(msgs) > 5 {
		quoteOpen = "<blockquote expandable>"
	}
	return fmt.Sprintf("%s <b>%s</b>\n%s%s</blockquote>\n<i>🕒 %s</i>",
		icon,
		esc(heading),
		quoteOpen,
		strings.Join(lines, "\n"),
		ts.Format("2006-01-02 15:04:05"),
	)
}

func formatNodeDisplay(countryCode, nodeName string) string {
	flag := countryFlagEmoji(countryCode)
	if flag != "" {
		return flag + " " + html.EscapeString(nodeName)
	}
	return html.EscapeString(nodeName)
}

func countryFlagEmoji(code string) string {
	c := strings.ToUpper(strings.TrimSpace(code))
	if len(c) != 2 || c[0] < 'A' || c[0] > 'Z' || c[1] < 'A' || c[1] > 'Z' {
		return ""
	}
	r1 := rune(0x1F1E6) + rune(c[0]-'A')
	r2 := rune(0x1F1E6) + rune(c[1]-'A')
	return string([]rune{r1, r2})
}

// FormatDuration formats an alert duration concisely (e.g. 45s, 11m 45s, 2h 15m, 1d 3h).
func FormatDuration(d time.Duration) string {
	if d < time.Second {
		return "0s"
	}
	totalSec := int64(d.Seconds())
	days := totalSec / 86400
	hours := (totalSec % 86400) / 3600
	mins := (totalSec % 3600) / 60
	secs := totalSec % 60
	switch {
	case days > 0:
		if hours > 0 {
			return fmt.Sprintf("%dd %dh", days, hours)
		}
		return fmt.Sprintf("%dd", days)
	case hours > 0:
		if mins > 0 {
			return fmt.Sprintf("%dh %dm", hours, mins)
		}
		return fmt.Sprintf("%dh", hours)
	case mins > 0:
		if secs > 0 {
			return fmt.Sprintf("%dm %ds", mins, secs)
		}
		return fmt.Sprintf("%dm", mins)
	default:
		return fmt.Sprintf("%ds", secs)
	}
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
