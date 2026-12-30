package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hoshinoneko/probe/internal/crypto"
)

// SupportedEmailProviders lists all built-in email providers (HTTP APIs + SMTP).
var SupportedEmailProviders = map[string]bool{
	"smtp":       true,
	"resend":     true,
	"sendgrid":   true,
	"mailgun":    true,
	"brevo":      true,
	"postmark":   true,
	"mailjet":    true,
	"mailersend": true,
	"aliyun":     true,
}

type emailPayload struct {
	FromName  string
	FromEmail string
	FromRaw   string
	To        []string
	Subject   string
	HTMLBody  string
	TextBody  string
}

// ValidateEmailConfig checks required fields and prevents CRLF/SSRF injection.
func ValidateEmailConfig(cfg map[string]string) error {
	provider := strings.ToLower(strings.TrimSpace(cfg["provider"]))
	if !SupportedEmailProviders[provider] {
		return errors.New("不支持的邮件服务商")
	}
	if _, _, err := parseSender(cfg["from"]); err != nil {
		return errors.New("发件人邮箱格式无效")
	}
	if to, err := parseRecipients(cfg["to"]); err != nil || len(to) == 0 {
		return errors.New("收件人邮箱格式无效")
	}
	if base := strings.TrimSpace(cfg["api_base"]); base != "" {
		if err := ValidateOutboundURL(base); err != nil {
			return err
		}
	}

	switch provider {
	case "smtp":
		host := strings.TrimSpace(cfg["smtp_host"])
		if host == "" || strings.ContainsAny(host, "\r\n ") {
			return errors.New("SMTP 主机地址无效")
		}
		port, err := strconv.Atoi(strings.TrimSpace(cfg["smtp_port"]))
		if err != nil || port < 1 || port > 65535 {
			return errors.New("SMTP 端口无效 (1-65535)")
		}
		tlsMode := strings.ToLower(strings.TrimSpace(cfg["smtp_tls"]))
		if tlsMode != "" && tlsMode != "starttls" && tlsMode != "ssl" && tlsMode != "none" {
			return errors.New("SMTP 加密方式仅支持 starttls / ssl / none")
		}
	case "resend", "sendgrid", "brevo", "postmark", "mailersend":
		if strings.TrimSpace(cfg["api_key"]) == "" {
			return errors.New("API Key 不能为空")
		}
	case "mailgun":
		if strings.TrimSpace(cfg["api_key"]) == "" || strings.TrimSpace(cfg["domain"]) == "" {
			return errors.New("Mailgun 需要填写 API Key 与发信域名 (domain)")
		}
		domain := strings.TrimSpace(cfg["domain"])
		if strings.ContainsAny(domain, "/\\?# \r\n") {
			return errors.New("Mailgun 发信域名格式无效")
		}
	case "mailjet":
		if strings.TrimSpace(cfg["api_key"]) == "" || strings.TrimSpace(cfg["api_secret"]) == "" {
			return errors.New("Mailjet 需要填写 API Key 与 API Secret")
		}
	case "aliyun":
		if strings.TrimSpace(cfg["api_key"]) == "" || strings.TrimSpace(cfg["api_secret"]) == "" {
			return errors.New("阿里云邮件推送需要填写 AccessKey ID 与 AccessKey Secret")
		}
	}
	return nil
}

func parseSender(raw string) (name, addr string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "\r\n") {
		return "", "", errors.New("invalid sender")
	}
	parsed, err := mail.ParseAddress(s)
	if err != nil || parsed.Address == "" {
		return "", "", errors.New("invalid sender address")
	}
	return parsed.Name, parsed.Address, nil
}

func parseRecipients(raw string) ([]string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "\r\n") {
		return nil, errors.New("empty recipients")
	}
	normalized := strings.ReplaceAll(s, ";", ",")
	parts := strings.Split(normalized, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		parsed, err := mail.ParseAddress(part)
		if err != nil || parsed.Address == "" {
			return nil, fmt.Errorf("invalid recipient %q", part)
		}
		lower := strings.ToLower(parsed.Address)
		if _, dup := seen[lower]; !dup {
			seen[lower] = struct{}{}
			out = append(out, parsed.Address)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no valid recipients")
	}
	return out, nil
}

func sanitizeHeaderValue(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(strings.TrimSpace(s))
}

func (d *Dispatcher) sendEmail(ctx context.Context, cfg map[string]string, msg Message) error {
	subject, htmlBody, textBody := FormatEmail(msg)
	return d.dispatchEmail(ctx, cfg, subject, htmlBody, textBody)
}

func (d *Dispatcher) sendEmailBatch(ctx context.Context, cfg map[string]string, msgs []Message) error {
	subject, htmlBody, textBody := FormatEmailBatch(msgs)
	return d.dispatchEmail(ctx, cfg, subject, htmlBody, textBody)
}

func (d *Dispatcher) dispatchEmail(ctx context.Context, cfg map[string]string, subject, htmlBody, textBody string) error {
	if err := ValidateEmailConfig(cfg); err != nil {
		return err
	}
	fromName, fromEmail, err := parseSender(cfg["from"])
	if err != nil {
		return err
	}
	toList, err := parseRecipients(cfg["to"])
	if err != nil {
		return err
	}
	fromRaw := fromEmail
	if fromName != "" {
		fromRaw = (&mail.Address{Name: fromName, Address: fromEmail}).String()
	}

	ep := emailPayload{
		FromName:  fromName,
		FromEmail: fromEmail,
		FromRaw:   fromRaw,
		To:        toList,
		Subject:   sanitizeHeaderValue(subject),
		HTMLBody:  htmlBody,
		TextBody:  textBody,
	}

	provider := strings.ToLower(strings.TrimSpace(cfg["provider"]))
	switch provider {
	case "smtp":
		return d.sendEmailSMTP(ctx, cfg, ep)
	case "resend":
		return d.sendEmailResend(ctx, cfg, ep)
	case "sendgrid":
		return d.sendEmailSendGrid(ctx, cfg, ep)
	case "mailgun":
		return d.sendEmailMailgun(ctx, cfg, ep)
	case "brevo":
		return d.sendEmailBrevo(ctx, cfg, ep)
	case "postmark":
		return d.sendEmailPostmark(ctx, cfg, ep)
	case "mailjet":
		return d.sendEmailMailjet(ctx, cfg, ep)
	case "mailersend":
		return d.sendEmailMailerSend(ctx, cfg, ep)
	case "aliyun":
		return d.sendEmailAliyun(ctx, cfg, ep)
	default:
		return fmt.Errorf("unsupported email provider: %s", provider)
	}
}

func (d *Dispatcher) postJSONRequest(ctx context.Context, endpoint string, body any, headers map[string]string, basicUser, basicPass string) error {
	if err := ValidateOutboundURL(endpoint); err != nil {
		return err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "probe-notifier/1.0")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if basicUser != "" || basicPass != "" {
		req.SetBasicAuth(basicUser, basicPass)
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("email api status %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

// 1. Resend (https://resend.com/docs/api-reference/emails/send-email)
func (d *Dispatcher) sendEmailResend(ctx context.Context, cfg map[string]string, ep emailPayload) error {
	base := strings.TrimRight(strings.TrimSpace(cfg["api_base"]), "/")
	if base == "" {
		base = "https://api.resend.com"
	}
	payload := map[string]any{
		"from":    ep.FromRaw,
		"to":      ep.To,
		"subject": ep.Subject,
		"html":    ep.HTMLBody,
		"text":    ep.TextBody,
	}
	return d.postJSONRequest(ctx, base+"/emails", payload, map[string]string{
		"Authorization": "Bearer " + strings.TrimSpace(cfg["api_key"]),
	}, "", "")
}

// 2. SendGrid v3 (https://docs.sendgrid.com/api-reference/mail-send/mail-send)
func (d *Dispatcher) sendEmailSendGrid(ctx context.Context, cfg map[string]string, ep emailPayload) error {
	base := strings.TrimRight(strings.TrimSpace(cfg["api_base"]), "/")
	if base == "" {
		base = "https://api.sendgrid.com"
	}
	toObjs := make([]map[string]string, 0, len(ep.To))
	for _, addr := range ep.To {
		toObjs = append(toObjs, map[string]string{"email": addr})
	}
	fromObj := map[string]string{"email": ep.FromEmail}
	if ep.FromName != "" {
		fromObj["name"] = ep.FromName
	}
	payload := map[string]any{
		"personalizations": []map[string]any{{"to": toObjs}},
		"from":             fromObj,
		"subject":          ep.Subject,
		"content": []map[string]string{
			{"type": "text/plain", "value": ep.TextBody},
			{"type": "text/html", "value": ep.HTMLBody},
		},
	}
	return d.postJSONRequest(ctx, base+"/v3/mail/send", payload, map[string]string{
		"Authorization": "Bearer " + strings.TrimSpace(cfg["api_key"]),
	}, "", "")
}

// 3. Mailgun v3 (US & EU regions)
func (d *Dispatcher) sendEmailMailgun(ctx context.Context, cfg map[string]string, ep emailPayload) error {
	base := strings.TrimRight(strings.TrimSpace(cfg["api_base"]), "/")
	if base == "" {
		if strings.EqualFold(strings.TrimSpace(cfg["region"]), "eu") {
			base = "https://api.eu.mailgun.net"
		} else {
			base = "https://api.mailgun.net"
		}
	}
	domain := strings.TrimSpace(cfg["domain"])
	endpoint := fmt.Sprintf("%s/v3/%s/messages", base, url.PathEscape(domain))
	if err := ValidateOutboundURL(endpoint); err != nil {
		return err
	}
	form := url.Values{}
	form.Set("from", ep.FromRaw)
	for _, addr := range ep.To {
		form.Add("to", addr)
	}
	form.Set("subject", ep.Subject)
	form.Set("text", ep.TextBody)
	form.Set("html", ep.HTMLBody)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "probe-notifier/1.0")
	req.SetBasicAuth("api", strings.TrimSpace(cfg["api_key"]))

	resp, err := d.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("mailgun status %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

// 4. Brevo / Sendinblue v3 (https://developers.brevo.com/reference/sendtransacemail)
func (d *Dispatcher) sendEmailBrevo(ctx context.Context, cfg map[string]string, ep emailPayload) error {
	base := strings.TrimRight(strings.TrimSpace(cfg["api_base"]), "/")
	if base == "" {
		base = "https://api.brevo.com"
	}
	sender := map[string]string{"email": ep.FromEmail}
	if ep.FromName != "" {
		sender["name"] = ep.FromName
	}
	toObjs := make([]map[string]string, 0, len(ep.To))
	for _, addr := range ep.To {
		toObjs = append(toObjs, map[string]string{"email": addr})
	}
	payload := map[string]any{
		"sender":      sender,
		"to":          toObjs,
		"subject":     ep.Subject,
		"htmlContent": ep.HTMLBody,
		"textContent": ep.TextBody,
	}
	return d.postJSONRequest(ctx, base+"/v3/smtp/email", payload, map[string]string{
		"api-key": strings.TrimSpace(cfg["api_key"]),
	}, "", "")
}

// 5. Postmark (https://postmarkapp.com/developer/api/email-api)
func (d *Dispatcher) sendEmailPostmark(ctx context.Context, cfg map[string]string, ep emailPayload) error {
	base := strings.TrimRight(strings.TrimSpace(cfg["api_base"]), "/")
	if base == "" {
		base = "https://api.postmarkapp.com"
	}
	payload := map[string]any{
		"From":     ep.FromRaw,
		"To":       strings.Join(ep.To, ","),
		"Subject":  ep.Subject,
		"HtmlBody": ep.HTMLBody,
		"TextBody": ep.TextBody,
	}
	return d.postJSONRequest(ctx, base+"/email", payload, map[string]string{
		"X-Postmark-Server-Token": strings.TrimSpace(cfg["api_key"]),
	}, "", "")
}

// 6. Mailjet v3.1 (https://dev.mailjet.com/email/guides/send-api-v31/)
func (d *Dispatcher) sendEmailMailjet(ctx context.Context, cfg map[string]string, ep emailPayload) error {
	base := strings.TrimRight(strings.TrimSpace(cfg["api_base"]), "/")
	if base == "" {
		base = "https://api.mailjet.com"
	}
	fromObj := map[string]string{"Email": ep.FromEmail}
	if ep.FromName != "" {
		fromObj["Name"] = ep.FromName
	}
	toObjs := make([]map[string]string, 0, len(ep.To))
	for _, addr := range ep.To {
		toObjs = append(toObjs, map[string]string{"Email": addr})
	}
	payload := map[string]any{
		"Messages": []map[string]any{
			{
				"From":     fromObj,
				"To":       toObjs,
				"Subject":  ep.Subject,
				"TextPart": ep.TextBody,
				"HTMLPart": ep.HTMLBody,
			},
		},
	}
	return d.postJSONRequest(ctx, base+"/v3.1/send", payload, nil,
		strings.TrimSpace(cfg["api_key"]),
		strings.TrimSpace(cfg["api_secret"]),
	)
}

// 7. MailerSend v1 (https://developers.mailersend.com/api/v1/email.html)
func (d *Dispatcher) sendEmailMailerSend(ctx context.Context, cfg map[string]string, ep emailPayload) error {
	base := strings.TrimRight(strings.TrimSpace(cfg["api_base"]), "/")
	if base == "" {
		base = "https://api.mailersend.com"
	}
	fromObj := map[string]string{"email": ep.FromEmail}
	if ep.FromName != "" {
		fromObj["name"] = ep.FromName
	}
	toObjs := make([]map[string]string, 0, len(ep.To))
	for _, addr := range ep.To {
		toObjs = append(toObjs, map[string]string{"email": addr})
	}
	payload := map[string]any{
		"from":    fromObj,
		"to":      toObjs,
		"subject": ep.Subject,
		"text":    ep.TextBody,
		"html":    ep.HTMLBody,
	}
	return d.postJSONRequest(ctx, base+"/v1/email", payload, map[string]string{
		"Authorization": "Bearer " + strings.TrimSpace(cfg["api_key"]),
	}, "", "")
}

// 8. Aliyun DirectMail (SingleSendMail RPC HMAC-SHA1)
func (d *Dispatcher) sendEmailAliyun(ctx context.Context, cfg map[string]string, ep emailPayload) error {
	endpoint := strings.TrimSpace(cfg["api_base"])
	region := strings.TrimSpace(cfg["region"])
	if region == "" {
		region = "cn-hangzhou"
	}
	if endpoint == "" {
		switch region {
		case "ap-southeast-1":
			endpoint = "https://dm.ap-southeast-1.aliyuncs.com/"
		case "ap-southeast-2":
			endpoint = "https://dm.ap-southeast-2.aliyuncs.com/"
		default:
			endpoint = "https://dm.aliyuncs.com/"
		}
	}
	if err := ValidateOutboundURL(endpoint); err != nil {
		return err
	}

	nonce, err := crypto.RandomHex(12)
	if err != nil {
		return err
	}
	params := map[string]string{
		"Action":           "SingleSendMail",
		"AccountName":      ep.FromEmail,
		"AddressType":      "1",
		"ReplyToAddress":   "false",
		"ToAddress":        strings.Join(ep.To, ","),
		"Subject":          ep.Subject,
		"HtmlBody":         ep.HTMLBody,
		"TextBody":         ep.TextBody,
		"Format":           "JSON",
		"Version":          "2015-11-23",
		"RegionId":         region,
		"AccessKeyId":      strings.TrimSpace(cfg["api_key"]),
		"SignatureMethod":  "HMAC-SHA1",
		"Timestamp":        time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"SignatureVersion": "1.0",
		"SignatureNonce":   nonce,
	}
	if ep.FromName != "" {
		params["FromAlias"] = ep.FromName
	}

	params["Signature"] = signAliyunRPC("POST", params, strings.TrimSpace(cfg["api_secret"]))

	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "probe-notifier/1.0")
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("aliyun dm status %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

func aliyunPercentEncode(s string) string {
	enc := url.QueryEscape(s)
	enc = strings.ReplaceAll(enc, "+", "%20")
	enc = strings.ReplaceAll(enc, "*", "%2A")
	enc = strings.ReplaceAll(enc, "%7E", "~")
	return enc
}

func signAliyunRPC(method string, params map[string]string, accessSecret string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k == "Signature" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, aliyunPercentEncode(k)+"="+aliyunPercentEncode(params[k]))
	}
	canonicalQuery := strings.Join(parts, "&")
	stringToSign := method + "&" + aliyunPercentEncode("/") + "&" + aliyunPercentEncode(canonicalQuery)
	mac := hmac.New(sha1.New, []byte(accessSecret+"&"))
	mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// 9. Standard SMTP (STARTTLS / SSL / Plain) using SSRF-safe dialer
func (d *Dispatcher) sendEmailSMTP(ctx context.Context, cfg map[string]string, ep emailPayload) error {
	host := strings.TrimSpace(cfg["smtp_host"])
	port := strings.TrimSpace(cfg["smtp_port"])
	if port == "" {
		port = "587"
	}
	tlsMode := strings.ToLower(strings.TrimSpace(cfg["smtp_tls"]))
	if tlsMode == "" {
		if port == "465" {
			tlsMode = "ssl"
		} else {
			tlsMode = "starttls"
		}
	}

	rawConn, err := d.dialSafe(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = rawConn.SetDeadline(dl)
	} else {
		_ = rawConn.SetDeadline(time.Now().Add(15 * time.Second))
	}

	tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	var conn net.Conn = rawConn
	if tlsMode == "ssl" {
		tlsConn := tls.Client(rawConn, tlsCfg)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = rawConn.Close()
			return fmt.Errorf("smtp tls handshake: %w", err)
		}
		conn = tlsConn
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer func() {
		_ = client.Quit()
		_ = client.Close()
	}()

	if tlsMode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsCfg); err != nil {
				return fmt.Errorf("smtp starttls: %w", err)
			}
		}
	}

	user := strings.TrimSpace(cfg["smtp_username"])
	pass := cfg["smtp_password"]
	if user != "" {
		auth := smtp.PlainAuth("", user, pass, host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}

	if err := client.Mail(ep.FromEmail); err != nil {
		return err
	}
	for _, rcpt := range ep.To {
		if err := client.Rcpt(rcpt); err != nil {
			return err
		}
	}

	wc, err := client.Data()
	if err != nil {
		return err
	}
	mimeMsg := buildMIMEMessage(ep)
	if _, err := wc.Write(mimeMsg); err != nil {
		_ = wc.Close()
		return err
	}
	return wc.Close()
}

func buildMIMEMessage(ep emailPayload) []byte {
	boundary := "probe-boundary-7f9a3e2c"
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "From: %s\r\n", ep.FromRaw)
	fmt.Fprintf(&buf, "To: %s\r\n", strings.Join(ep.To, ", "))
	fmt.Fprintf(&buf, "Subject: =?UTF-8?B?%s?=\r\n", base64.StdEncoding.EncodeToString([]byte(ep.Subject)))
	fmt.Fprintf(&buf, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	buf.WriteString("MIME-Version: 1.0\r\n")
	fmt.Fprintf(&buf, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", boundary)

	fmt.Fprintf(&buf, "--%s\r\n", boundary)
	buf.WriteString("Content-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
	buf.WriteString(wrapBase64(ep.TextBody))
	buf.WriteString("\r\n")

	fmt.Fprintf(&buf, "--%s\r\n", boundary)
	buf.WriteString("Content-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
	buf.WriteString(wrapBase64(ep.HTMLBody))
	buf.WriteString("\r\n")

	fmt.Fprintf(&buf, "--%s--\r\n", boundary)
	return buf.Bytes()
}

func wrapBase64(s string) string {
	b64 := base64.StdEncoding.EncodeToString([]byte(s))
	var out strings.Builder
	for i := 0; i < len(b64); i += 76 {
		end := i + 76
		if end > len(b64) {
			end = len(b64)
		}
		out.WriteString(b64[i:end])
		out.WriteString("\r\n")
	}
	return out.String()
}

// FormatEmail builds subject, responsive HTML card, and plain-text fallback for a single message.
func FormatEmail(msg Message) (subject, htmlBody, textBody string) {
	ts := msg.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}
	timeStr := ts.Format("2006-01-02 15:04:05 MST")

	if msg.NodeName == "" {
		subject = msg.Title
		textBody = fmt.Sprintf("%s\n\n%s\n\n%s", msg.Title, msg.Body, timeStr)
		htmlBody = renderEmailCard("#3b82f6", "🔔", msg.Title, "", []string{html.EscapeString(msg.Body)}, timeStr)
		return
	}

	ruleLabel := msg.RuleName
	if ruleLabel == "" {
		ruleLabel = msg.Type
	}
	detail := strings.TrimSpace(msg.Detail)
	if detail == "" {
		detail = msg.Body
	}
	flag := countryFlagEmoji(msg.CountryCode)
	nodeDisp := msg.NodeName
	if flag != "" {
		nodeDisp = flag + " " + msg.NodeName
	}

	accent := "#ef4444"
	icon := "🔴"
	badge := ruleLabel
	var htmlLines, textLines []string

	switch msg.Event {
	case "alert_resolved":
		accent = "#10b981"
		icon = "✅"
		badge = "已恢复 / Resolved"
		subject = fmt.Sprintf("[Probe 已恢复] %s - %s", msg.NodeName, ruleLabel)
		htmlLines = append(htmlLines, fmt.Sprintf("告警项：<b>%s</b>", html.EscapeString(ruleLabel)))
		textLines = append(textLines, fmt.Sprintf("告警项: %s", ruleLabel))
		if msg.DurationSec > 0 {
			dur := FormatDuration(time.Duration(msg.DurationSec) * time.Second)
			span := ""
			if !msg.StartedAt.IsZero() {
				span = fmt.Sprintf("（%s → %s）", msg.StartedAt.Format("15:04:05"), ts.Format("15:04:05"))
			}
			htmlLines = append(htmlLines, fmt.Sprintf("持续时长：<b>%s</b>%s", html.EscapeString(dur), html.EscapeString(span)))
			textLines = append(textLines, fmt.Sprintf("持续时长: %s%s", dur, span))
		}
	case "alert_triggered":
		if msg.Renotify {
			accent = "#f59e0b"
			icon = "🟠"
			badge = "持续告警 · " + ruleLabel
			subject = fmt.Sprintf("[Probe 持续告警] %s - %s", msg.NodeName, ruleLabel)
		} else if msg.Level != "critical" {
			accent = "#f59e0b"
			icon = "🟡"
			subject = fmt.Sprintf("[Probe 告警] %s - %s", msg.NodeName, ruleLabel)
		} else {
			subject = fmt.Sprintf("[Probe 告警] %s - %s", msg.NodeName, ruleLabel)
		}
		if detail != "" {
			htmlLines = append(htmlLines, html.EscapeString(detail))
			textLines = append(textLines, detail)
		}
		if msg.Renotify && msg.DurationSec > 0 {
			dur := FormatDuration(time.Duration(msg.DurationSec) * time.Second)
			htmlLines = append(htmlLines, fmt.Sprintf("已持续：<b>%s</b>", html.EscapeString(dur)))
			textLines = append(textLines, "已持续: "+dur)
		}
		if msg.NodeIP != "" {
			htmlLines = append(htmlLines, fmt.Sprintf("IP：<code>%s</code>", html.EscapeString(msg.NodeIP)))
			textLines = append(textLines, "IP: "+msg.NodeIP)
		}
	default:
		accent = "#3b82f6"
		icon = "🔔"
		subject = msg.Title
		htmlLines = append(htmlLines, html.EscapeString(detail))
		textLines = append(textLines, detail)
	}

	htmlBody = renderEmailCard(accent, icon, nodeDisp, badge, htmlLines, timeStr)
	textBody = fmt.Sprintf("%s %s (%s)\n%s\n\n%s", icon, nodeDisp, badge, strings.Join(textLines, "\n"), timeStr)
	return
}

// FormatEmailBatch builds a digest email for >=2 same-tick alerts.
func FormatEmailBatch(msgs []Message) (subject, htmlBody, textBody string) {
	first := msgs[0]
	ts := first.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}
	timeStr := ts.Format("2006-01-02 15:04:05 MST")

	accent := "#ef4444"
	icon := "🔴"
	heading := fmt.Sprintf("批量告警（%d 项）", len(msgs))
	switch {
	case first.Event == "alert_resolved":
		accent = "#10b981"
		icon = "✅"
		heading = fmt.Sprintf("批量恢复（%d 项）", len(msgs))
	case first.Renotify:
		accent = "#f59e0b"
		icon = "🟠"
		heading = fmt.Sprintf("持续告警汇总（%d 项）", len(msgs))
	}
	subject = fmt.Sprintf("[Probe] %s", heading)

	htmlLines := make([]string, 0, len(msgs))
	textLines := make([]string, 0, len(msgs))
	for _, m := range msgs {
		ruleLbl := m.RuleName
		if ruleLbl == "" {
			ruleLbl = m.Type
		}
		detail := strings.TrimSpace(m.Detail)
		if detail == "" {
			detail = m.Body
		}
		flag := countryFlagEmoji(m.CountryCode)
		nodeDisp := m.NodeName
		if flag != "" {
			nodeDisp = flag + " " + m.NodeName
		}
		if m.Event == "alert_resolved" {
			dur := ""
			if m.DurationSec > 0 {
				dur = fmt.Sprintf("（持续 %s）", FormatDuration(time.Duration(m.DurationSec)*time.Second))
			}
			htmlLines = append(htmlLines, fmt.Sprintf("• <b>%s</b> · <code>%s</code>%s", html.EscapeString(nodeDisp), html.EscapeString(ruleLbl), html.EscapeString(dur)))
			textLines = append(textLines, fmt.Sprintf("- %s [%s]%s", nodeDisp, ruleLbl, dur))
		} else {
			htmlLines = append(htmlLines, fmt.Sprintf("• <b>%s</b> · <code>%s</code> — %s", html.EscapeString(nodeDisp), html.EscapeString(ruleLbl), html.EscapeString(detail)))
			textLines = append(textLines, fmt.Sprintf("- %s [%s]: %s", nodeDisp, ruleLbl, detail))
		}
	}

	htmlBody = renderEmailCard(accent, icon, heading, "", htmlLines, timeStr)
	textBody = fmt.Sprintf("%s %s\n\n%s\n\n%s", icon, heading, strings.Join(textLines, "\n"), timeStr)
	return
}

func renderEmailCard(accent, icon, title, badge string, htmlLines []string, timeStr string) string {
	badgeHTML := ""
	if badge != "" {
		badgeHTML = fmt.Sprintf(`<span style="display:inline-block;margin-left:8px;padding:2px 8px;border-radius:6px;background:#f1f5f9;color:#334155;font-size:12px;font-weight:600;">%s</span>`, html.EscapeString(badge))
	}
	return fmt.Sprintf(`<!doctype html>
<html><body style="margin:0;padding:20px;background:#f8fafc;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;color:#0f172a;">
  <div style="max-width:560px;margin:0 auto;background:#ffffff;border:1px solid #e2e8f0;border-top:4px solid %s;border-radius:12px;padding:20px 24px;">
    <div style="font-size:16px;font-weight:700;margin-bottom:14px;line-height:1.4;">
      %s %s%s
    </div>
    <div style="background:#f8fafc;border-left:3px solid %s;border-radius:6px;padding:12px 14px;font-size:13px;line-height:1.7;color:#334155;">
      %s
    </div>
    <div style="margin-top:14px;font-size:12px;color:#64748b;">
      🕒 %s · Probe Monitor
    </div>
  </div>
</body></html>`,
		accent,
		icon,
		html.EscapeString(title),
		badgeHTML,
		accent,
		strings.Join(htmlLines, "<br/>"),
		html.EscapeString(timeStr),
	)
}
