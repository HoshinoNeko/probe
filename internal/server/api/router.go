package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hoshinoneko/probe/internal/crypto"
	"github.com/hoshinoneko/probe/internal/model"
	"github.com/hoshinoneko/probe/internal/server/auth"
	"github.com/hoshinoneko/probe/internal/server/ingest"
	"github.com/hoshinoneko/probe/internal/server/notify"
	"github.com/hoshinoneko/probe/internal/server/state"
	"github.com/hoshinoneko/probe/internal/server/store/pg"
	"github.com/hoshinoneko/probe/internal/server/store/vm"
	"github.com/hoshinoneko/probe/internal/server/visibility"
	"github.com/hoshinoneko/probe/internal/server/ws"
	"github.com/hoshinoneko/probe/internal/webui"
)

type Server struct {
	pg              *pg.Store
	vm              *vm.Client
	state           *state.Manager
	vis             *visibility.Resolver
	auth            *auth.Service
	wsHub           *ws.Hub
	ingest          *ingest.Server
	notify          *notify.Dispatcher
	box             *crypto.Box
	certFingerprint string
	installScript   string
	version         string
}

type Deps struct {
	PG              *pg.Store
	VM              *vm.Client
	State           *state.Manager
	Vis             *visibility.Resolver
	Auth            *auth.Service
	WSHub           *ws.Hub
	Ingest          *ingest.Server
	Notify          *notify.Dispatcher
	Box             *crypto.Box
	CertFingerprint string
	InstallScript   string
	Version         string
}

func NewServer(d Deps) *Server {
	return &Server{
		pg:              d.PG,
		vm:              d.VM,
		state:           d.State,
		vis:             d.Vis,
		auth:            d.Auth,
		wsHub:           d.WSHub,
		ingest:          d.Ingest,
		notify:          d.Notify,
		box:             d.Box,
		certFingerprint: d.CertFingerprint,
		installScript:   d.InstallScript,
		version:         d.Version,
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Health & installer script
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": s.version})
	})
	mux.HandleFunc("GET /install-agent.sh", s.handleInstallAgentScript)

	// WebSocket (dashboard + lightweight agents)
	mux.HandleFunc("GET /ws", s.handleWS)
	mux.HandleFunc("GET /agent/ws", s.ingest.ServeAgentWS)

	// Public / Guest-aware API
	mux.HandleFunc("GET /api/v1/public/bootstrap", s.handlePublicBootstrap)
	mux.HandleFunc("GET /api/v1/public/nodes/{id}/history", s.handleNodeHistory)
	mux.HandleFunc("GET /api/v1/public/traffic/stats", s.handleTrafficStats)

	// Auth API
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
	mux.HandleFunc("GET /api/v1/auth/me", s.handleMe)
	mux.HandleFunc("POST /api/v1/auth/password", s.requireAdmin(s.handleChangePassword))
	mux.HandleFunc("POST /api/v1/auth/totp/setup", s.requireAdmin(s.handleTOTPSetup))
	mux.HandleFunc("POST /api/v1/auth/totp/enable", s.requireAdmin(s.handleTOTPEnable))
	mux.HandleFunc("POST /api/v1/auth/totp/disable", s.requireAdmin(s.handleTOTPDisable))

	// Admin API - Nodes
	mux.HandleFunc("GET /api/v1/admin/nodes", s.requireAdmin(s.handleAdminListNodes))
	mux.HandleFunc("POST /api/v1/admin/nodes", s.requireAdmin(s.handleAdminCreateNode))
	mux.HandleFunc("PUT /api/v1/admin/nodes/{id}", s.requireAdmin(s.handleAdminUpdateNode))
	mux.HandleFunc("DELETE /api/v1/admin/nodes/{id}", s.requireAdmin(s.handleAdminDeleteNode))
	mux.HandleFunc("POST /api/v1/admin/nodes/{id}/rotate-secret", s.requireAdmin(s.handleAdminRotateSecret))
	mux.HandleFunc("POST /api/v1/admin/nodes/{id}/reset-traffic", s.requireAdmin(s.handleAdminResetNodeTraffic))
	mux.HandleFunc("POST /api/v1/admin/nodes/sort", s.requireAdmin(s.handleAdminSortNodes))
	mux.HandleFunc("POST /api/v1/admin/traffic/reset-all", s.requireAdmin(s.handleAdminResetAllTraffic))

	// Admin API - Visibility Matrix
	mux.HandleFunc("GET /api/v1/admin/visibility", s.requireAdmin(s.handleAdminGetVisibility))
	mux.HandleFunc("PUT /api/v1/admin/visibility", s.requireAdmin(s.handleAdminSaveVisibility))

	// Admin API - Ping Targets
	mux.HandleFunc("GET /api/v1/admin/ping-targets", s.requireAdmin(s.handleAdminListPingTargets))
	mux.HandleFunc("POST /api/v1/admin/ping-targets", s.requireAdmin(s.handleAdminCreatePingTarget))
	mux.HandleFunc("PUT /api/v1/admin/ping-targets/{id}", s.requireAdmin(s.handleAdminUpdatePingTarget))
	mux.HandleFunc("DELETE /api/v1/admin/ping-targets/{id}", s.requireAdmin(s.handleAdminDeletePingTarget))

	// Admin API - Alerts & Notify Channels
	mux.HandleFunc("GET /api/v1/admin/alert-rules", s.requireAdmin(s.handleAdminListAlertRules))
	mux.HandleFunc("PUT /api/v1/admin/alert-rules/{id}", s.requireAdmin(s.handleAdminUpdateAlertRule))
	mux.HandleFunc("GET /api/v1/admin/alert-events", s.requireAdmin(s.handleAdminListAlertEvents))
	mux.HandleFunc("GET /api/v1/admin/notify-channels", s.requireAdmin(s.handleAdminListNotifyChannels))
	mux.HandleFunc("POST /api/v1/admin/notify-channels", s.requireAdmin(s.handleAdminCreateNotifyChannel))
	mux.HandleFunc("PUT /api/v1/admin/notify-channels/{id}", s.requireAdmin(s.handleAdminUpdateNotifyChannel))
	mux.HandleFunc("DELETE /api/v1/admin/notify-channels/{id}", s.requireAdmin(s.handleAdminDeleteNotifyChannel))
	mux.HandleFunc("POST /api/v1/admin/notify-channels/{id}/toggle", s.requireAdmin(s.handleAdminToggleNotifyChannel))
	mux.HandleFunc("POST /api/v1/admin/notify-channels/{id}/test", s.requireAdmin(s.handleAdminTestNotifyChannel))

	// Admin API - Settings, Tokens, Audit Logs
	mux.HandleFunc("GET /api/v1/admin/settings", s.requireAdmin(s.handleAdminGetSettings))
	mux.HandleFunc("PUT /api/v1/admin/settings", s.requireAdmin(s.handleAdminSaveSettings))
	mux.HandleFunc("GET /api/v1/admin/tokens", s.requireAdmin(s.handleAdminListTokens))
	mux.HandleFunc("POST /api/v1/admin/tokens", s.requireAdmin(s.handleAdminCreateToken))
	mux.HandleFunc("DELETE /api/v1/admin/tokens/{id}", s.requireAdmin(s.handleAdminDeleteToken))
	mux.HandleFunc("GET /api/v1/admin/audit-logs", s.requireAdmin(s.handleAdminListAuditLogs))

	// Embedded Vue3 SPA
	distFS, err := webui.DistFS()
	if err == nil {
		fileServer := http.FileServer(http.FS(distFS))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeError(w, http.StatusNotFound, "not found")
				return
			}
			p := strings.TrimPrefix(r.URL.Path, "/")
			if p == "" {
				p = "index.html"
			}
			if _, statErr := fs.Stat(distFS, p); statErr != nil {
				// SPA fallback
				indexBytes, readErr := fs.ReadFile(distFS, "index.html")
				if readErr != nil {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write(indexBytes)
				return
			}
			fileServer.ServeHTTP(w, r)
		})
	}

	return s.securityHeaders(mux)
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self' ws: wss:;")
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB max request body
		}
		if r.Header.Get("Upgrade") == "" {
			w = &langWriter{ResponseWriter: w, preferZH: prefersZH(r.Header.Get("Accept-Language"))}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireAdmin(h func(http.ResponseWriter, *http.Request, *auth.Principal)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := s.auth.Resolve(r)
		if p == nil || !p.IsAdmin {
			writeError(w, http.StatusUnauthorized, "需要管理员登录")
			return
		}
		if !s.auth.VerifyCSRF(r, p) {
			writeError(w, http.StatusForbidden, "CSRF 校验失败")
			return
		}
		h(w, r, p)
	}
}

func (s *Server) handleInstallAgentScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	_, _ = w.Write([]byte(s.installScript))
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	p := s.auth.Resolve(r)
	isAdmin := p != nil && p.IsAdmin
	if !isAdmin && !s.vis.GuestEnabled() {
		writeError(w, http.StatusUnauthorized, "guest_disabled")
		return
	}
	currency := r.URL.Query().Get("currency")
	s.wsHub.ServeWS(w, r, isAdmin, currency)
}

func (s *Server) handlePublicBootstrap(w http.ResponseWriter, r *http.Request) {
	p := s.auth.Resolve(r)
	isAdmin := p != nil && p.IsAdmin
	if !isAdmin && !s.vis.GuestEnabled() {
		writeJSON(w, http.StatusOK, map[string]any{
			"guest_enabled": false,
			"is_admin":      false,
			"site_title":    s.state.Settings().SiteTitle,
		})
		return
	}
	currency := r.URL.Query().Get("currency")
	snap := s.state.BuildSnapshot(isAdmin, currency)
	st := s.state.Settings()
	writeJSON(w, http.StatusOK, map[string]any{
		"guest_enabled": true,
		"is_admin":      isAdmin,
		"snapshot":      snap,
		"thresholds": map[string]any{
			"ping_latency_yellow": st.PingLatencyYellow,
			"ping_latency_red":    st.PingLatencyRed,
			"ping_loss_yellow":    st.PingLossYellow,
			"ping_loss_red":       st.PingLossRed,
		},
	})
}

func (s *Server) handleNodeHistory(w http.ResponseWriter, r *http.Request) {
	nodeID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid node id")
		return
	}
	p := s.auth.Resolve(r)
	isAdmin := p != nil && p.IsAdmin
	node, err := s.pg.GetNodeByID(r.Context(), nodeID)
	if err != nil || node == nil {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}
	if !isAdmin {
		if !s.vis.CanGuestViewField(node.ID, node.GuestVisible, visibility.FieldNodeHistory) {
			writeError(w, http.StatusForbidden, "无权查看历史图表")
			return
		}
	}

	rng := r.URL.Query().Get("range")
	if rng == "" {
		rng = "6h"
	}
	ctx := r.Context()
	mask := s.vis.NodeMask(node.ID)

	resp := map[string]any{"node_id": nodeID, "range": rng}
	queryIfAllowed := func(key, field, metric string) {
		if isAdmin || visibility.HasField(mask, field) {
			if series, qErr := s.vm.QueryRange(ctx, metric, nodeID, rng); qErr == nil {
				resp[key] = series
			}
		}
	}

	queryIfAllowed("cpu", visibility.FieldNodeCPU, "probe_cpu_usage_percent")
	queryIfAllowed("load1", visibility.FieldNodeLoad, "probe_load1")
	queryIfAllowed("mem_used", visibility.FieldNodeMemory, "probe_mem_used_bytes")
	queryIfAllowed("mem_total", visibility.FieldNodeMemory, "probe_mem_total_bytes")
	queryIfAllowed("disk_used", visibility.FieldNodeDisk, "probe_disk_used_bytes")
	queryIfAllowed("net_rx", visibility.FieldNodeSpeed, "probe_net_rx_bps")
	queryIfAllowed("net_tx", visibility.FieldNodeSpeed, "probe_net_tx_bps")
	queryIfAllowed("ping_latency", visibility.FieldNodePing, "probe_ping_latency_ms")
	queryIfAllowed("ping_loss", visibility.FieldNodePing, "probe_ping_loss_percent")

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleTrafficStats(w http.ResponseWriter, r *http.Request) {
	p := s.auth.Resolve(r)
	isAdmin := p != nil && p.IsAdmin
	if !isAdmin && !s.vis.AllowOverview(visibility.FieldOverviewTraffic) {
		writeError(w, http.StatusForbidden, "无权查看流量统计")
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > 365 {
		days = 30
	}

	var allowedIDs []int64
	if !isAdmin {
		nodes, _ := s.pg.ListNodes(r.Context())
		for _, n := range nodes {
			if s.vis.IsNodeVisibleToGuest(n.ID, n.GuestVisible) {
				allowedIDs = append(allowedIDs, n.ID)
			}
		}
		if len(allowedIDs) == 0 {
			writeJSON(w, http.StatusOK, map[string]any{"days": days, "daily": []any{}})
			return
		}
	}

	rows, err := s.pg.ListTrafficDaily(r.Context(), allowedIDs, days)
	if err != nil {
		writeInternalError(w, "list traffic daily", err)
		return
	}

	// Aggregate by date across allowed nodes
	type dayAgg struct {
		Date     string `json:"date"`
		BytesIn  uint64 `json:"bytes_in"`
		BytesOut uint64 `json:"bytes_out"`
	}
	byDate := map[string]*dayAgg{}
	var order []string
	for _, row := range rows {
		a := byDate[row.Date]
		if a == nil {
			a = &dayAgg{Date: row.Date}
			byDate[row.Date] = a
			order = append(order, row.Date)
		}
		a.BytesIn += row.BytesIn
		a.BytesOut += row.BytesOut
	}
	aggList := make([]dayAgg, 0, len(order))
	for _, d := range order {
		aggList = append(aggList, *byDate[d])
	}
	writeJSON(w, http.StatusOK, map[string]any{"days": days, "daily": aggList, "by_node": rows})
}

// --- Auth handlers ---

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	user, sess, err := s.auth.Login(r.Context(), req.Username, req.Password, req.TOTPCode, s.auth.ClientIP(r), r.UserAgent())
	if errors.Is(err, auth.ErrTOTPRequired) {
		writeJSON(w, http.StatusOK, map[string]any{"totp_required": true})
		return
	}
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	s.auth.SetSessionCookies(w, sess)
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       user,
		"csrf_token": sess.CSRFToken,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if p := s.auth.Resolve(r); p != nil {
		if !s.auth.VerifyCSRF(r, p) {
			writeError(w, http.StatusForbidden, "CSRF 校验失败")
			return
		}
	}
	if c, err := r.Cookie(auth.SessionCookieName); err == nil && c.Value != "" {
		_ = s.pg.DeleteSession(r.Context(), c.Value)
	}
	s.auth.ClearSessionCookies(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p := s.auth.Resolve(r)
	if p == nil || p.User == nil {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"user":          p.User,
		"csrf_token":    p.CSRFToken,
	})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if p.User == nil {
		writeError(w, http.StatusForbidden, "仅限会话用户修改密码")
		return
	}
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if len(req.NewPassword) < 8 {
		writeError(w, http.StatusBadRequest, "新密码长度不能少于 8 位")
		return
	}
	if !crypto.VerifyPassword(req.CurrentPassword, p.User.PasswordHash) {
		writeError(w, http.StatusBadRequest, "当前密码错误")
		return
	}
	hash, err := crypto.HashPassword(req.NewPassword)
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	if err := s.pg.UpdateUserPassword(r.Context(), p.User.ID, hash); err != nil {
		writeInternalError(w, "update password", err)
		return
	}
	if c, err := r.Cookie(auth.SessionCookieName); err == nil && c.Value != "" {
		_ = s.pg.DeleteUserSessionsExcept(r.Context(), p.User.ID, c.Value)
	}
	_ = s.pg.AddAuditLog(r.Context(), p.User.Username, "change_password", "", "修改管理员密码并吊销其他会话", s.auth.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if p.User == nil {
		writeError(w, http.StatusForbidden, "session required")
		return
	}
	secret, url, err := s.auth.GenerateTOTP(p.User.Username, s.state.Settings().SiteTitle)
	if err != nil {
		writeInternalError(w, "generate totp", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secret": secret, "otpauth_url": url})
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if p.User == nil {
		writeError(w, http.StatusForbidden, "session required")
		return
	}
	var req struct {
		Secret string `json:"secret"`
		Code   string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.auth.EnableTOTP(r.Context(), p.User.ID, req.Secret, req.Code); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	_ = s.pg.AddAuditLog(r.Context(), p.User.Username, "enable_totp", "", "开启二步验证", s.auth.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if p.User == nil {
		writeError(w, http.StatusForbidden, "session required")
		return
	}
	var req struct {
		CurrentPassword string `json:"current_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "请输入当前密码以确认关闭二步验证")
		return
	}
	if !crypto.VerifyPassword(req.CurrentPassword, p.User.PasswordHash) {
		writeError(w, http.StatusForbidden, "当前密码错误")
		return
	}
	if err := s.pg.SaveUserTOTP(r.Context(), p.User.ID, "", false); err != nil {
		writeInternalError(w, "disable totp", err)
		return
	}
	_ = s.pg.AddAuditLog(r.Context(), p.User.Username, "disable_totp", "", "关闭二步验证", s.auth.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Admin Node CRUD ---

func (s *Server) handleAdminListNodes(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	nodes, err := s.pg.ListNodes(r.Context())
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes})
}

type nodeUpsertReq struct {
	Name              string  `json:"name"`
	GuestAlias        string  `json:"guest_alias"`
	CountryCode       string  `json:"country_code"`
	PriceCents        int64   `json:"price_cents"`
	Currency          string  `json:"currency"`
	BillingCycle      string  `json:"billing_cycle"`
	ExpireAt          *string `json:"expire_at"` // RFC3339 or YYYY-MM-DD
	AutoRenew         bool    `json:"auto_renew"`
	TrafficQuotaBytes uint64  `json:"traffic_quota_bytes"`
	TrafficMode       string  `json:"traffic_mode"`
	ResetDay          int     `json:"reset_day"`
	Timezone          string  `json:"timezone"`
	SortOrder         int     `json:"sort_order"`
	GuestVisible      *bool   `json:"guest_visible"`
	Enabled           *bool   `json:"enabled"`
}

func (s *Server) handleAdminCreateNode(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var req nodeUpsertReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "节点名称不能为空")
		return
	}

	rawSecret, err := crypto.RandomHex(32)
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	secretHash, err := crypto.HashPassword(rawSecret)
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	secretEnc, err := s.box.Encrypt(rawSecret)
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}

	n := &model.Node{
		UUID:              uuid.NewString(),
		Name:              strings.TrimSpace(req.Name),
		GuestAlias:        strings.TrimSpace(req.GuestAlias),
		SecretHash:        secretHash,
		SecretEnc:         secretEnc,
		CountryCode:       strings.ToUpper(strings.TrimSpace(req.CountryCode)),
		PriceCents:        req.PriceCents,
		Currency:          strings.ToUpper(strings.TrimSpace(req.Currency)),
		BillingCycle:      model.BillingCycle(req.BillingCycle),
		ExpireAt:          parseOptionalTime(req.ExpireAt),
		AutoRenew:         req.AutoRenew,
		TrafficQuotaBytes: req.TrafficQuotaBytes,
		TrafficMode:       model.TrafficMode(req.TrafficMode),
		ResetDay:          req.ResetDay,
		Timezone:          req.Timezone,
		SortOrder:         req.SortOrder,
		GuestVisible:      true,
		Enabled:           true,
	}
	if req.GuestVisible != nil {
		n.GuestVisible = *req.GuestVisible
	}
	if req.Enabled != nil {
		n.Enabled = *req.Enabled
	}

	if err := s.pg.CreateNode(r.Context(), n); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	s.state.UpsertNodeMeta(*n)
	s.reloadVisibility(r)
	s.wsHub.BroadcastNow()
	_ = s.pg.AddAuditLog(r.Context(), actorName(p), "create_node", n.Name, fmt.Sprintf("id=%d uuid=%s", n.ID, n.UUID), s.auth.ClientIP(r))

	writeJSON(w, http.StatusCreated, map[string]any{
		"node":            n,
		"secret":          rawSecret,
		"install_command": s.buildInstallCommand(r, n.UUID, rawSecret),
	})
}

func (s *Server) handleAdminUpdateNode(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	existing, err := s.pg.GetNodeByID(r.Context(), id)
	if err != nil || existing == nil {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}
	var req nodeUpsertReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(req.Name) != "" {
		existing.Name = strings.TrimSpace(req.Name)
	}
	existing.GuestAlias = strings.TrimSpace(req.GuestAlias)
	existing.CountryCode = strings.ToUpper(strings.TrimSpace(req.CountryCode))
	existing.PriceCents = req.PriceCents
	if req.Currency != "" {
		existing.Currency = strings.ToUpper(strings.TrimSpace(req.Currency))
	}
	if req.BillingCycle != "" {
		existing.BillingCycle = model.BillingCycle(req.BillingCycle)
	}
	existing.ExpireAt = parseOptionalTime(req.ExpireAt)
	existing.AutoRenew = req.AutoRenew
	existing.TrafficQuotaBytes = req.TrafficQuotaBytes
	if req.TrafficMode != "" {
		existing.TrafficMode = model.TrafficMode(req.TrafficMode)
	}
	if req.ResetDay >= 1 && req.ResetDay <= 31 {
		existing.ResetDay = req.ResetDay
	}
	if req.Timezone != "" {
		existing.Timezone = req.Timezone
	}
	existing.SortOrder = req.SortOrder
	if req.GuestVisible != nil {
		existing.GuestVisible = *req.GuestVisible
	}
	if req.Enabled != nil {
		existing.Enabled = *req.Enabled
	}

	if err := s.pg.UpdateNode(r.Context(), existing); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	s.state.UpsertNodeMeta(*existing)
	s.reloadVisibility(r)
	s.wsHub.BroadcastNow()
	_ = s.pg.AddAuditLog(r.Context(), actorName(p), "update_node", existing.Name, fmt.Sprintf("id=%d", id), s.auth.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"node": existing})
}

func (s *Server) handleAdminDeleteNode(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	s.ingest.DisconnectNode(id)
	if err := s.pg.DeleteNode(r.Context(), id); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	s.state.RemoveNode(id)
	s.reloadVisibility(r)
	s.wsHub.BroadcastNow()
	_ = s.pg.AddAuditLog(r.Context(), actorName(p), "delete_node", strconv.FormatInt(id, 10), "", s.auth.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminRotateSecret(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	node, err := s.pg.GetNodeByID(r.Context(), id)
	if err != nil || node == nil {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}
	rawSecret, err := crypto.RandomHex(32)
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	hash, err := crypto.HashPassword(rawSecret)
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	enc, err := s.box.Encrypt(rawSecret)
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	if err := s.pg.RotateNodeSecret(r.Context(), id, hash, enc); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	s.ingest.DisconnectNode(id)
	_ = s.pg.AddAuditLog(r.Context(), actorName(p), "rotate_secret", node.Name, fmt.Sprintf("id=%d", id), s.auth.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"secret":          rawSecret,
		"install_command": s.buildInstallCommand(r, node.UUID, rawSecret),
	})
}

func (s *Server) handleAdminSortNodes(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var req struct {
		Orders map[int64]int `json:"orders"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.pg.UpdateNodeSortOrders(r.Context(), req.Orders); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	_ = s.state.LoadFromDB(r.Context())
	s.wsHub.BroadcastNow()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminResetAllTraffic(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	if err := s.pg.ResetAllTrafficPeriods(r.Context()); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	s.state.ResetAllTraffic()
	s.wsHub.BroadcastNow()
	_ = s.pg.AddAuditLog(r.Context(), actorName(p), "reset_all_traffic", "all", "手动重置全局流量基线", s.auth.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminResetNodeTraffic(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.pg.ResetNodeTrafficPeriod(r.Context(), id); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	s.state.ResetNodeTraffic(id)
	s.wsHub.BroadcastNow()
	_ = s.pg.AddAuditLog(r.Context(), actorName(p), "reset_node_traffic", strconv.FormatInt(id, 10), "", s.auth.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Visibility Matrix ---

func (s *Server) handleAdminGetVisibility(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	cfg, err := s.pg.LoadGuestVisibility(r.Context())
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	nodes, _ := s.pg.ListNodes(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"fields": visibility.AllFields,
		"config": cfg,
		"nodes":  nodes,
	})
}

func (s *Server) handleAdminSaveVisibility(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var cfg model.GuestVisibilityConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.pg.SaveGuestVisibility(r.Context(), cfg); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	s.vis.Update(cfg)
	_ = s.state.LoadFromDB(r.Context())
	s.wsHub.BroadcastNow()
	_ = s.pg.AddAuditLog(r.Context(), actorName(p), "update_visibility", "guest_matrix", fmt.Sprintf("guest_enabled=%v", cfg.GuestEnabled), s.auth.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Ping Targets ---

func (s *Server) handleAdminListPingTargets(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	list, err := s.pg.ListPingTargets(r.Context())
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"targets": list})
}

func (s *Server) handleAdminCreatePingTarget(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var t model.PingTarget
	if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	t.ISP = strings.ToUpper(strings.TrimSpace(t.ISP))
	if t.ISP != "CT" && t.ISP != "CU" && t.ISP != "CM" {
		writeError(w, http.StatusBadRequest, "ISP 必须为 CT/CU/CM")
		return
	}
	if err := s.pg.CreatePingTarget(r.Context(), &t); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	s.ingest.BroadcastConfig(r.Context())
	_ = s.pg.AddAuditLog(r.Context(), actorName(p), "create_ping_target", t.Name, t.Host, s.auth.ClientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{"target": t})
}

func (s *Server) handleAdminUpdatePingTarget(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var t model.PingTarget
	if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	t.ID = id
	t.ISP = strings.ToUpper(strings.TrimSpace(t.ISP))
	if err := s.pg.UpdatePingTarget(r.Context(), &t); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	s.ingest.BroadcastConfig(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"target": t})
}

func (s *Server) handleAdminDeletePingTarget(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.pg.DeletePingTarget(r.Context(), id); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	s.ingest.BroadcastConfig(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Alerts & Notify ---

func (s *Server) handleAdminListAlertRules(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	rules, err := s.pg.ListAlertRules(r.Context())
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rules})
}

func (s *Server) handleAdminUpdateAlertRule(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var rule model.AlertRule
	if err := json.NewDecoder(r.Body).Decode(&rule); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	rule.ID = id
	if err := s.pg.UpdateAlertRule(r.Context(), &rule); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rule": rule})
}

func (s *Server) handleAdminListAlertEvents(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events, err := s.pg.ListAlertEvents(r.Context(), limit)
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *Server) handleAdminListNotifyChannels(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	list, err := s.pg.ListNotifyChannels(r.Context())
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	for i := range list {
		if plain, err := s.box.Decrypt(list[i].ConfigEncrypted); err == nil {
			var cfg map[string]string
			if json.Unmarshal([]byte(plain), &cfg) == nil {
				// Mask sensitive credentials partially
				for k, v := range cfg {
					switch k {
					case "bot_token", "secret", "api_key", "api_secret", "smtp_password":
						if len(v) > 8 {
							cfg[k] = v[:4] + "****" + v[len(v)-4:]
						} else if v != "" {
							cfg[k] = "****"
						}
					}
				}
				list[i].Config = cfg
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": list})
}

func (s *Server) handleAdminCreateNotifyChannel(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var req struct {
		Name    string            `json:"name"`
		Type    string            `json:"type"`
		Config  map[string]string `json:"config"`
		Enabled bool              `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	req.Type = strings.ToLower(strings.TrimSpace(req.Type))
	if req.Type != "telegram" && req.Type != "webhook" && req.Type != "email" {
		writeError(w, http.StatusBadRequest, "渠道类型仅支持 telegram / webhook / email")
		return
	}
	if err := validateChannelConfig(req.Type, req.Config); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rawCfg, _ := json.Marshal(req.Config)
	enc, err := s.box.Encrypt(string(rawCfg))
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	ch := &model.NotifyChannel{
		Name:            req.Name,
		Type:            req.Type,
		ConfigEncrypted: enc,
		Enabled:         req.Enabled,
	}
	if err := s.pg.CreateNotifyChannel(r.Context(), ch); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	_ = s.pg.AddAuditLog(r.Context(), actorName(p), "create_notify_channel", ch.Name, ch.Type, s.auth.ClientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{"channel": ch})
}

func (s *Server) handleAdminUpdateNotifyChannel(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		Name    string            `json:"name"`
		Type    string            `json:"type"`
		Config  map[string]string `json:"config"`
		Enabled bool              `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	chType := strings.ToLower(strings.TrimSpace(req.Type))
	if chType != "telegram" && chType != "webhook" && chType != "email" {
		writeError(w, http.StatusBadRequest, "渠道类型仅支持 telegram / webhook / email")
		return
	}
	if err := validateChannelConfig(chType, req.Config); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rawCfg, _ := json.Marshal(req.Config)
	enc, err := s.box.Encrypt(string(rawCfg))
	if err != nil {
		writeInternalError(w, "encrypt notify config", err)
		return
	}
	ch := &model.NotifyChannel{
		ID:              id,
		Name:            req.Name,
		Type:            chType,
		ConfigEncrypted: enc,
		Enabled:         req.Enabled,
	}
	if err := s.pg.UpdateNotifyChannel(r.Context(), ch); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channel": ch})
}

func validateChannelConfig(chType string, cfg map[string]string) error {
	switch chType {
	case "webhook":
		return notify.ValidateOutboundURL(cfg["url"])
	case "telegram":
		if strings.TrimSpace(cfg["api_base"]) != "" {
			return notify.ValidateOutboundURL(cfg["api_base"])
		}
		return nil
	case "email":
		return notify.ValidateEmailConfig(cfg)
	default:
		return errors.New("渠道类型仅支持 telegram / webhook / email")
	}
}

func (s *Server) handleAdminToggleNotifyChannel(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.pg.SetNotifyChannelEnabled(r.Context(), id, req.Enabled); err != nil {
		writeInternalError(w, "toggle notify channel", err)
		return
	}
	_ = s.pg.AddAuditLog(r.Context(), actorName(p), "toggle_notify_channel", strconv.FormatInt(id, 10), strconv.FormatBool(req.Enabled), s.auth.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": req.Enabled})
}

func (s *Server) handleAdminDeleteNotifyChannel(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.pg.DeleteNotifyChannel(r.Context(), id); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminTestNotifyChannel(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	channels, err := s.pg.ListNotifyChannels(r.Context())
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	for _, ch := range channels {
		if ch.ID == id {
			title := "Probe Test Notification"
			body := "If you received this message, your notification channel is configured correctly."
			if prefersZH(r.Header.Get("Accept-Language")) {
				title = "Probe 测试通知"
				body = "如果你收到这条消息，说明通知渠道配置成功。"
			}
			if err := s.notify.SendOne(r.Context(), ch, notify.Message{
				Event:     "test",
				Level:     "info",
				Title:     title,
				Body:      body,
				Timestamp: time.Now(),
			}); err != nil {
				writeError(w, http.StatusBadGateway, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
	}
	writeError(w, http.StatusNotFound, "channel not found")
}

// --- Settings, Tokens, Audit ---

func (s *Server) handleAdminGetSettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	st, err := s.pg.GetSystemSettings(r.Context())
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": st})
}

func (s *Server) handleAdminSaveSettings(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var st model.SystemSettings
	if err := json.NewDecoder(r.Body).Decode(&st); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.pg.SaveSystemSettings(r.Context(), st); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	s.state.UpdateSettings(st)
	s.ingest.BroadcastConfig(r.Context())
	s.wsHub.BroadcastNow()
	_ = s.pg.AddAuditLog(r.Context(), actorName(p), "update_settings", "system", "", s.auth.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"settings": st})
}

func (s *Server) handleAdminListTokens(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	tokens, err := s.pg.ListAPITokens(r.Context())
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": tokens})
}

func (s *Server) handleAdminCreateToken(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	var req struct {
		Name      string `json:"name"`
		Scope     string `json:"scope"`
		ExpiresIn int    `json:"expires_days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Scope != "admin" {
		req.Scope = "read"
	}
	raw, err := crypto.RandomHex(24)
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	plainToken := "prb_" + raw
	tok := &model.APIToken{
		Name:      req.Name,
		TokenHash: crypto.HashToken(plainToken),
		Scope:     req.Scope,
	}
	if req.ExpiresIn > 0 {
		exp := time.Now().AddDate(0, 0, req.ExpiresIn)
		tok.ExpiresAt = &exp
	}
	if err := s.pg.CreateAPIToken(r.Context(), tok); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	_ = s.pg.AddAuditLog(r.Context(), actorName(p), "create_api_token", tok.Name, tok.Scope, s.auth.ClientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{"token": tok, "plaintext": plainToken})
}

func (s *Server) handleAdminDeleteToken(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.pg.DeleteAPIToken(r.Context(), id); err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminListAuditLogs(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	logs, err := s.pg.ListAuditLogs(r.Context(), limit)
	if err != nil {
		writeInternalError(w, "internal", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

// --- Helpers ---

func (s *Server) reloadVisibility(r *http.Request) {
	if cfg, err := s.pg.LoadGuestVisibility(r.Context()); err == nil {
		s.vis.Update(cfg)
	}
}

func (s *Server) buildInstallCommand(r *http.Request, nodeUUID, rawSecret string) string {
	scheme := "https"
	if r.TLS == nil && r.Header.Get("X-Forwarded-Proto") != "https" {
		scheme = "http"
	}
	var safeHostRe = regexp.MustCompile(`^[a-zA-Z0-9.\-:\[\]]+$`)
	host := strings.TrimSpace(r.Host)
	if !safeHostRe.MatchString(host) {
		host = "probe.example.com"
	}
	grpcAddr := host
	if !strings.Contains(grpcAddr, ":") {
		if scheme == "https" {
			grpcAddr += ":443"
		} else {
			grpcAddr += ":80"
		}
	}
	fpFlag := ""
	if s.certFingerprint != "" {
		fpFlag = fmt.Sprintf(" --fingerprint '%s'", s.certFingerprint)
	}
	repoFlag := ""
	if repo := strings.TrimSpace(os.Getenv("PROBE_REPO")); repo != "" {
		var safeRepoRe = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
		if safeRepoRe.MatchString(repo) {
			repoFlag = fmt.Sprintf(" --repo '%s'", repo)
		}
	}
	return fmt.Sprintf("curl -fsSL '%s://%s/install-agent.sh' | sudo sh -s --%s --server '%s' --uuid '%s' --secret '%s'%s",
		scheme, host, repoFlag, grpcAddr, nodeUUID, rawSecret, fpFlag)
}

func parseOptionalTime(s *string) *time.Time {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil
	}
	v := strings.TrimSpace(*s)
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return &t
	}
	if t, err := time.Parse("2006-01-02", v); err == nil {
		return &t
	}
	return nil
}

func actorName(p *auth.Principal) string {
	if p.User != nil {
		return p.User.Username
	}
	if p.Token != nil {
		return "token:" + p.Token.Name
	}
	return "system"
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

type langWriter struct {
	http.ResponseWriter
	preferZH bool
}

func (lw *langWriter) Unwrap() http.ResponseWriter {
	return lw.ResponseWriter
}

func prefersZH(acceptLang string) bool {
	al := strings.ToLower(strings.TrimSpace(acceptLang))
	if al == "" {
		return false
	}
	first := strings.Split(al, ",")[0]
	return strings.HasPrefix(strings.TrimSpace(first), "zh")
}

var errorMsgEN = map[string]string{
	"需要管理员登录":                    "Administrator login required",
	"CSRF 校验失败":                  "CSRF verification failed",
	"无权查看历史图表":                   "Permission denied to view historical charts",
	"无权查看流量统计":                   "Permission denied to view traffic statistics",
	"仅限会话用户修改密码":                 "Password change requires a session login",
	"新密码长度不能少于 8 位":              "New password must be at least 8 characters",
	"当前密码错误":                     "Current password is incorrect",
	"请输入当前密码以确认关闭二步验证":           "Please enter your current password to disable 2FA",
	"节点名称不能为空":                   "Node name is required",
	"ISP 必须为 CT/CU/CM":           "ISP must be one of CT, CU, or CM",
	"渠道类型仅支持 telegram / webhook":       "Channel type must be telegram or webhook",
	"渠道类型仅支持 telegram / webhook / email": "Channel type must be telegram, webhook, or email",
	"不支持的邮件服务商":                          "Unsupported email provider",
	"发件人邮箱格式无效":                          "Invalid sender email address",
	"收件人邮箱格式无效":                          "Invalid recipient email address",
	"SMTP 主机地址无效":                        "Invalid SMTP host",
	"SMTP 端口无效 (1-65535)":                "Invalid SMTP port (1-65535)",
	"SMTP 加密方式仅支持 starttls / ssl / none": "SMTP TLS mode must be starttls, ssl, or none",
	"API Key 不能为空":                       "API key is required",
	"Mailgun 需要填写 API Key 与发信域名 (domain)": "Mailgun requires both API key and domain",
	"Mailgun 发信域名格式无效":                   "Invalid Mailgun domain",
	"Mailjet 需要填写 API Key 与 API Secret":  "Mailjet requires both API key and API secret",
	"阿里云邮件推送需要填写 AccessKey ID 与 AccessKey Secret": "Aliyun DirectMail requires AccessKey ID and AccessKey Secret",
	"服务器内部错误":                    "Internal server error",
	"登录尝试过于频繁，请 5 分钟后再试":         "Too many login attempts, please try again in 5 minutes",
	"用户名或密码错误":                   "Invalid username or password",
	"账号已暂时锁定，请稍后再试":              "Account temporarily locked, please try again later",
	"二步验证码错误":                    "Invalid TOTP verification code",
	"验证码无效，请核对手机时间或重新扫描":         "Invalid code; please check your device clock or re-scan",
	"无效的 URL":                    "Invalid URL",
	"仅支持 http/https 协议":          "Only http/https schemes are supported",
	"URL 缺少主机名":                  "URL is missing a hostname",
}

func writeError(w http.ResponseWriter, code int, msg string) {
	if lw, ok := w.(*langWriter); ok && !lw.preferZH {
		if en, found := errorMsgEN[msg]; found {
			msg = en
		}
	}
	writeJSON(w, code, map[string]any{"error": msg})
}

func writeInternalError(w http.ResponseWriter, op string, err error) {
	slog.Error("api internal error", "op", op, "err", err)
	writeError(w, http.StatusInternalServerError, "服务器内部错误")
}
