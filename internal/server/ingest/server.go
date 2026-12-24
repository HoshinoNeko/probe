package ingest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"sync"
	"time"

	probev1 "github.com/hoshinoneko/probe/gen/probe/v1"
	"github.com/hoshinoneko/probe/internal/crypto"
	"github.com/hoshinoneko/probe/internal/server/state"
	"github.com/hoshinoneko/probe/internal/server/store/pg"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type agentConn struct {
	nodeID    int64
	sendCh    chan *probev1.ServerMessage
	closeOnce sync.Once
}

func (c *agentConn) close() {
	c.closeOnce.Do(func() {
		close(c.sendCh)
	})
}

type Server struct {
	probev1.UnimplementedProbeServiceServer
	pg    *pg.Store
	state *state.Manager
	box   *crypto.Box

	mu      sync.RWMutex
	conns   map[int64]*agentConn
	wsConns map[int64]*wsAgentConn
	nonces  map[string]time.Time // anti-replay nonce cache
}

func NewServer(pgStore *pg.Store, stateMgr *state.Manager, box *crypto.Box) *Server {
	s := &Server{
		pg:      pgStore,
		state:   stateMgr,
		box:     box,
		conns:   make(map[int64]*agentConn),
		wsConns: make(map[int64]*wsAgentConn),
		nonces:  make(map[string]time.Time),
	}
	return s
}

// BroadcastConfig pushes updated AgentConfig (ping targets, intervals, net excludes) to all connected agents.
func (s *Server) BroadcastConfig(ctx context.Context) {
	s.mu.RLock()
	conns := make([]*agentConn, 0, len(s.conns))
	for _, c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.RUnlock()

	for _, c := range conns {
		cfg := s.buildAgentConfig(ctx, c.nodeID)
		select {
		case c.sendCh <- &probev1.ServerMessage{
			Payload: &probev1.ServerMessage_AgentConfig{AgentConfig: cfg},
		}:
		default:
		}
	}
	s.broadcastWSConfig(ctx)
}

// DisconnectNode closes the active stream for a node (e.g. after secret rotation or deletion).
func (s *Server) DisconnectNode(nodeID int64) {
	s.mu.Lock()
	prevGRPC := s.conns[nodeID]
	delete(s.conns, nodeID)
	prevWS := s.wsConns[nodeID]
	delete(s.wsConns, nodeID)
	s.mu.Unlock()

	if prevGRPC != nil {
		prevGRPC.close()
	}
	if prevWS != nil {
		prevWS.close()
	}
}

func (s *Server) Stream(stream probev1.ProbeService_StreamServer) error {
	ctx := stream.Context()

	// 1. Expect AuthHello
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	hello := first.GetAuthHello()
	if hello == nil || hello.NodeUuid == "" {
		return status.Error(codes.Unauthenticated, "expected auth_hello")
	}

	node, err := s.pg.GetNodeByUUID(ctx, hello.NodeUuid)
	if err != nil || node == nil || !node.Enabled {
		return status.Error(codes.Unauthenticated, "unknown or disabled node")
	}

	// 2. Send AuthChallenge (nonce + server time)
	nonce, err := crypto.RandomHex(16)
	if err != nil {
		return status.Error(codes.Internal, "nonce generation failed")
	}
	nowUnix := time.Now().Unix()
	if err := stream.Send(&probev1.ServerMessage{
		Payload: &probev1.ServerMessage_AuthChallenge{
			AuthChallenge: &probev1.AuthChallenge{
				Nonce:          nonce,
				ServerTimeUnix: nowUnix,
			},
		},
	}); err != nil {
		return err
	}

	// 3. Receive AuthResponse and verify HMAC-SHA256 + timestamp + anti-replay
	respMsg, err := stream.Recv()
	if err != nil {
		return err
	}
	authResp := respMsg.GetAuthResponse()
	if authResp == nil || authResp.NodeUuid != node.UUID || authResp.Nonce != nonce {
		return status.Error(codes.Unauthenticated, "invalid auth_response")
	}
	if math.Abs(float64(time.Now().Unix()-authResp.ClientTimeUnix)) > 120 {
		return status.Error(codes.Unauthenticated, "clock skew exceeds 120s")
	}
	if !s.claimNonce(nonce) {
		return status.Error(codes.Unauthenticated, "replayed nonce")
	}

	secret, err := s.box.Decrypt(node.SecretEnc)
	if err != nil {
		return status.Error(codes.Internal, "decrypt node secret failed")
	}
	if !crypto.VerifyAgentHMAC(secret, node.UUID, nonce, authResp.ClientTimeUnix, authResp.HmacHex) {
		_ = stream.Send(&probev1.ServerMessage{
			Payload: &probev1.ServerMessage_AuthResult{
				AuthResult: &probev1.AuthResult{Ok: false, Message: "authentication failed"},
			},
		})
		return status.Error(codes.Unauthenticated, "invalid signature")
	}

	// 4. Auth succeeded — send initial AgentConfig
	initCfg := s.buildAgentConfig(ctx, node.ID)
	if err := stream.Send(&probev1.ServerMessage{
		Payload: &probev1.ServerMessage_AuthResult{
			AuthResult: &probev1.AuthResult{
				Ok:            true,
				Message:       "authenticated",
				InitialConfig: initCfg,
			},
		},
	}); err != nil {
		return err
	}

	slog.Info("agent connected", "node_id", node.ID, "name", node.Name, "version", hello.AgentVersion)

	conn := &agentConn{
		nodeID: node.ID,
		sendCh: make(chan *probev1.ServerMessage, 16),
	}
	s.mu.Lock()
	prevGRPC := s.conns[node.ID]
	prevWS := s.wsConns[node.ID]
	delete(s.wsConns, node.ID)
	s.conns[node.ID] = conn
	s.mu.Unlock()
	if prevGRPC != nil {
		slog.Warn("grpc-agent evicted previous gRPC connection", "node_id", node.ID, "name", node.Name)
		prevGRPC.close()
	}
	if prevWS != nil {
		slog.Warn("grpc-agent evicted previous WS connection", "node_id", node.ID, "name", node.Name)
		prevWS.close()
	}

	defer func() {
		s.mu.Lock()
		if cur, ok := s.conns[node.ID]; ok && cur == conn {
			delete(s.conns, node.ID)
		}
		s.mu.Unlock()
		slog.Info("agent disconnected", "node_id", node.ID, "name", node.Name)
	}()

	// Writer goroutine for async config pushes
	writeErrCh := make(chan error, 1)
	go func() {
		for msg := range conn.sendCh {
			if err := stream.Send(msg); err != nil {
				writeErrCh <- err
				return
			}
		}
		writeErrCh <- status.Error(codes.Aborted, "disconnected by server")
	}()

	// Simple per-connection rate limiter (max 15 messages/sec sustained)
	winStart := time.Now()
	winCount := 0

	for {
		select {
		case err := <-writeErrCh:
			return err
		default:
		}

		msg, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}

		now := time.Now()
		if now.Sub(winStart) >= time.Second {
			winStart = now
			winCount = 0
		}
		winCount++
		if winCount > 30 {
			slog.Warn("agent rate limit exceeded", "node_id", node.ID)
			return status.Error(codes.ResourceExhausted, "report rate limit exceeded")
		}

		switch p := msg.Payload.(type) {
		case *probev1.AgentMessage_StaticInfo:
			s.state.HandleStaticInfo(ctx, node.ID, p.StaticInfo)
		case *probev1.AgentMessage_MetricReport:
			s.state.HandleMetric(node.ID, p.MetricReport)
		case *probev1.AgentMessage_PingBatch:
			s.state.HandlePingBatch(ctx, node.ID, p.PingBatch)
		}
	}
}

func (s *Server) claimNonce(nonce string) bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, exp := range s.nonces {
		if now.After(exp) {
			delete(s.nonces, k)
		}
	}
	if _, exists := s.nonces[nonce]; exists {
		return false
	}
	s.nonces[nonce] = now.Add(5 * time.Minute)
	return true
}

func (s *Server) buildAgentConfig(ctx context.Context, nodeID int64) *probev1.AgentConfig {
	st := s.state.Settings()
	targets, err := s.pg.GetNodePingTargets(ctx, nodeID)
	if err != nil {
		slog.Warn("load node ping targets failed", "node_id", nodeID, "err", err)
	}
	pbTargets := make([]*probev1.PingTargetSpec, 0, len(targets))
	for _, t := range targets {
		pbTargets = append(pbTargets, &probev1.PingTargetSpec{
			Id:     t.ID,
			Isp:    t.ISP,
			Name:   t.Name,
			Host:   t.Host,
			Port:   uint32(t.Port),
			Method: t.Method,
		})
	}
	return &probev1.AgentConfig{
		ReportIntervalSec:  uint32(max(1, st.ReportIntervalSec)),
		PingIntervalSec:    uint32(max(15, st.PingIntervalSec)),
		PingCount:          uint32(max(3, st.PingCount)),
		NetExcludePrefixes: st.NetExcludePrefixes,
		PingTargets:        pbTargets,
	}
}
