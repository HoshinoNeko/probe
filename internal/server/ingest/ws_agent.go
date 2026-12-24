package ingest

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	probev1 "github.com/hoshinoneko/probe/gen/probe/v1"
	"github.com/hoshinoneko/probe/internal/crypto"
)

var agentWSUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

type wsAgentConn struct {
	nodeID    int64
	remoteIP  string
	conn      *websocket.Conn
	sendCh    chan []byte
	closeOnce sync.Once
}

func (c *wsAgentConn) close() {
	c.closeOnce.Do(func() {
		close(c.sendCh)
		if c.conn != nil {
			_ = c.conn.Close()
		}
	})
}

func (s *Server) isActiveWS(nodeID int64, wsc *wsAgentConn) bool {
	s.mu.RLock()
	cur := s.wsConns[nodeID]
	s.mu.RUnlock()
	return cur == wsc
}

type wsPingTarget struct {
	ID     int64  `json:"id"`
	ISP    string `json:"isp"`
	Name   string `json:"name"`
	Host   string `json:"host"`
	Port   uint32 `json:"port"`
	Method string `json:"method"`
}

type wsAgentConfig struct {
	ReportSec  uint32         `json:"report_sec"`
	PingSec    uint32         `json:"ping_sec"`
	PingCnt    uint32         `json:"ping_cnt"`
	NetExclude []string       `json:"net_exclude"`
	Targets    []wsPingTarget `json:"targets"`
}

func pbConfigToWS(cfg *probev1.AgentConfig) wsAgentConfig {
	targets := make([]wsPingTarget, 0, len(cfg.PingTargets))
	for _, t := range cfg.PingTargets {
		targets = append(targets, wsPingTarget{
			ID:     t.Id,
			ISP:    t.Isp,
			Name:   t.Name,
			Host:   t.Host,
			Port:   t.Port,
			Method: t.Method,
		})
	}
	return wsAgentConfig{
		ReportSec:  cfg.ReportIntervalSec,
		PingSec:    cfg.PingIntervalSec,
		PingCnt:    cfg.PingCount,
		NetExclude: cfg.NetExcludePrefixes,
		Targets:    targets,
	}
}

// ServeAgentWS handles lightweight WebSocket-based agents (e.g. Rust agent) on /agent/ws
// using the exact same HMAC-SHA256 challenge-response authentication and anti-replay checks.
func (s *Server) ServeAgentWS(w http.ResponseWriter, r *http.Request) {
	conn, err := agentWSUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(65536)

	ctx := r.Context()

	// 1. Expect hello
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		return
	}
	var hello struct {
		Type    string `json:"t"`
		UUID    string `json:"uuid"`
		Version string `json:"v"`
	}
	if json.Unmarshal(raw, &hello) != nil || hello.Type != "hello" || hello.UUID == "" {
		return
	}

	node, err := s.pg.GetNodeByUUID(ctx, hello.UUID)
	if err != nil || node == nil || !node.Enabled {
		_ = conn.WriteJSON(map[string]any{"t": "auth_ok", "ok": false, "msg": "unknown or disabled node"})
		return
	}

	// 2. Send challenge
	nonce, err := crypto.RandomHex(16)
	if err != nil {
		return
	}
	if err := conn.WriteJSON(map[string]any{
		"t":     "challenge",
		"nonce": nonce,
		"ts":    time.Now().Unix(),
	}); err != nil {
		return
	}

	// 3. Receive auth response & verify HMAC-SHA256 + timestamp + anti-replay
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	_, raw, err = conn.ReadMessage()
	if err != nil {
		return
	}
	var authResp struct {
		Type  string `json:"t"`
		UUID  string `json:"uuid"`
		Nonce string `json:"nonce"`
		TS    int64  `json:"ts"`
		HMAC  string `json:"hmac"`
	}
	if json.Unmarshal(raw, &authResp) != nil || authResp.Type != "auth" ||
		authResp.UUID != node.UUID || authResp.Nonce != nonce {
		return
	}
	if math.Abs(float64(time.Now().Unix()-authResp.TS)) > 120 {
		_ = conn.WriteJSON(map[string]any{"t": "auth_ok", "ok": false, "msg": "clock skew exceeds 120s"})
		return
	}
	if !s.claimNonce(nonce) {
		_ = conn.WriteJSON(map[string]any{"t": "auth_ok", "ok": false, "msg": "replayed nonce"})
		return
	}
	secret, err := s.box.Decrypt(node.SecretEnc)
	if err != nil || !crypto.VerifyAgentHMAC(secret, node.UUID, nonce, authResp.TS, authResp.HMAC) {
		_ = conn.WriteJSON(map[string]any{"t": "auth_ok", "ok": false, "msg": "authentication failed"})
		return
	}

	// 4. Send auth_ok + initial config
	initCfg := pbConfigToWS(s.buildAgentConfig(ctx, node.ID))
	if err := conn.WriteJSON(map[string]any{
		"t":   "auth_ok",
		"ok":  true,
		"cfg": initCfg,
	}); err != nil {
		return
	}

	remoteIP := r.Header.Get("X-Real-IP")
	if remoteIP == "" {
		remoteIP = r.RemoteAddr
	}
	slog.Info("ws-agent connected", "node_id", node.ID, "name", node.Name, "version", hello.Version, "remote_ip", remoteIP)

	wsc := &wsAgentConn{
		nodeID:   node.ID,
		remoteIP: remoteIP,
		conn:     conn,
		sendCh:   make(chan []byte, 16),
	}
	s.mu.Lock()
	prevGRPC := s.conns[node.ID]
	delete(s.conns, node.ID)
	prevWS := s.wsConns[node.ID]
	s.wsConns[node.ID] = wsc
	s.mu.Unlock()

	if prevGRPC != nil {
		slog.Warn("ws-agent evicted previous gRPC connection", "node_id", node.ID, "name", node.Name, "new_remote_ip", remoteIP)
		prevGRPC.close()
	}
	if prevWS != nil {
		slog.Warn("ws-agent evicted previous WS connection (check for duplicate node credentials)",
			"node_id", node.ID, "name", node.Name,
			"prev_remote_ip", prevWS.remoteIP, "new_remote_ip", remoteIP)
		prevWS.close()
	}

	defer func() {
		s.mu.Lock()
		if cur, ok := s.wsConns[node.ID]; ok && cur == wsc {
			delete(s.wsConns, node.ID)
		}
		s.mu.Unlock()
		wsc.close()
		slog.Info("ws-agent disconnected", "node_id", node.ID, "name", node.Name, "remote_ip", remoteIP)
	}()

	// Writer goroutine for async config pushes + WS pings
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		pingTicker := time.NewTicker(30 * time.Second)
		defer pingTicker.Stop()
		for {
			select {
			case msg, ok := <-wsc.sendCh:
				if !ok {
					_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
					_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "disconnected"))
					_ = conn.Close()
					return
				}
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if err := conn.WriteMessage(websocket.TextMessage, msg); err != nil {
					return
				}
			case <-pingTicker.C:
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	winStart := time.Now()
	winCount := 0

	for {
		if !s.isActiveWS(node.ID, wsc) {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		_, payload, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if !s.isActiveWS(node.ID, wsc) {
			return
		}

		now := time.Now()
		if now.Sub(winStart) >= time.Second {
			winStart = now
			winCount = 0
		}
		winCount++
		if winCount > 30 {
			slog.Warn("ws-agent rate limit exceeded", "node_id", node.ID)
			return
		}

		var env struct {
			Type string `json:"t"`
		}
		if json.Unmarshal(payload, &env) != nil {
			continue
		}

		switch env.Type {
		case "static":
			var m struct {
				OSID      string `json:"os_id"`
				OSName    string `json:"os_name"`
				Kernel    string `json:"kernel"`
				Arch      string `json:"arch"`
				Virt      string `json:"virt"`
				CPUModel  string `json:"cpu_model"`
				Cores     uint32 `json:"cores"`
				MemTotal  uint64 `json:"mem_total"`
				DiskTotal uint64 `json:"disk_total"`
				HasV4     bool   `json:"has_v4"`
				HasV6     bool   `json:"has_v6"`
				V4        string `json:"v4"`
				V6        string `json:"v6"`
				BootID    string `json:"boot_id"`
			}
			if json.Unmarshal(payload, &m) == nil {
				s.state.HandleStaticInfo(ctx, node.ID, &probev1.StaticInfo{
					OsId: m.OSID, OsName: m.OSName, Kernel: m.Kernel, Arch: m.Arch, Virt: m.Virt,
					CpuModel: m.CPUModel, CpuCores: m.Cores, MemTotal: m.MemTotal, DiskTotal: m.DiskTotal,
					HasIpv4: m.HasV4, HasIpv6: m.HasV6, Ipv4: m.V4, Ipv6: m.V6, BootId: m.BootID,
				})
			}

		case "metric":
			var m struct {
				TS       int64   `json:"ts"`
				CPU      float64 `json:"cpu"`
				MemU     uint64  `json:"mem_u"`
				MemT     uint64  `json:"mem_t"`
				SwapU    uint64  `json:"swap_u"`
				SwapT    uint64  `json:"swap_t"`
				DiskU    uint64  `json:"disk_u"`
				DiskT    uint64  `json:"disk_t"`
				L1       float64 `json:"l1"`
				L5       float64 `json:"l5"`
				L15      float64 `json:"l15"`
				RxBPS    uint64  `json:"rx_bps"`
				TxBPS    uint64  `json:"tx_bps"`
				RxTot    uint64  `json:"rx_tot"`
				TxTot    uint64  `json:"tx_tot"`
				Up       uint64  `json:"up"`
				BootID   string  `json:"boot_id"`
				Backfill bool    `json:"bf"`
			}
			if json.Unmarshal(payload, &m) == nil {
				s.state.HandleMetric(node.ID, &probev1.MetricReport{
					TimestampMs: m.TS, CpuUsage: m.CPU,
					MemUsed: m.MemU, MemTotal: m.MemT, SwapUsed: m.SwapU, SwapTotal: m.SwapT,
					DiskUsed: m.DiskU, DiskTotal: m.DiskT,
					Load1: m.L1, Load5: m.L5, Load15: m.L15,
					NetRxBps: m.RxBPS, NetTxBps: m.TxBPS,
					NetRxBytesTotal: m.RxTot, NetTxBytesTotal: m.TxTot,
					UptimeSec: m.Up, BootId: m.BootID, IsBackfill: m.Backfill,
				})
			}

		case "ping":
			var m struct {
				TS  int64 `json:"ts"`
				Res []struct {
					ID   int64   `json:"id"`
					ISP  string  `json:"isp"`
					Name string  `json:"name"`
					Avg  float64 `json:"avg"`
					Min  float64 `json:"min"`
					Max  float64 `json:"max"`
					Loss float64 `json:"loss"`
					TO   bool    `json:"to"`
				} `json:"res"`
			}
			if json.Unmarshal(payload, &m) == nil {
				pbRes := make([]*probev1.PingResult, 0, len(m.Res))
				for _, r := range m.Res {
					pbRes = append(pbRes, &probev1.PingResult{
						TargetId: r.ID, Isp: r.ISP, TargetName: r.Name,
						AvgMs: r.Avg, MinMs: r.Min, MaxMs: r.Max, LossPct: r.Loss, Timeout: r.TO,
					})
				}
				s.state.HandlePingBatch(ctx, node.ID, &probev1.PingBatch{
					TimestampMs: m.TS,
					Results:     pbRes,
				})
			}
		}
	}
}

func (s *Server) broadcastWSConfig(ctx context.Context) {
	s.mu.RLock()
	conns := make([]*wsAgentConn, 0, len(s.wsConns))
	for _, c := range s.wsConns {
		conns = append(conns, c)
	}
	s.mu.RUnlock()

	for _, c := range conns {
		cfg := pbConfigToWS(s.buildAgentConfig(ctx, c.nodeID))
		raw, err := json.Marshal(map[string]any{"t": "cfg", "cfg": cfg})
		if err != nil {
			continue
		}
		select {
		case c.sendCh <- raw:
		default:
		}
	}
}
