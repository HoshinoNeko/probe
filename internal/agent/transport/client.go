package transport

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	probev1 "github.com/hoshinoneko/probe/gen/probe/v1"
	"github.com/hoshinoneko/probe/internal/agent/collector"
	"github.com/hoshinoneko/probe/internal/agent/ping"
	"github.com/hoshinoneko/probe/internal/crypto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
)

const backfillCap = 150 // ~5 minutes at 2s interval

type Config struct {
	ServerAddr     string
	NodeUUID       string
	NodeSecret     string
	TLSFingerprint string // optional SHA-256 hex for self-signed pinning
	Insecure       bool   // plaintext gRPC (local dev only)
	AgentVersion   string
}

type Runner struct {
	cfg       Config
	collector *collector.Collector

	cfgMu       sync.RWMutex
	agentCfg    *probev1.AgentConfig
	configCh    chan struct{}

	bufMu    sync.Mutex
	backfill []*probev1.MetricReport
}

func NewRunner(cfg Config) *Runner {
	return &Runner{
		cfg:       cfg,
		collector: collector.New(),
		agentCfg: &probev1.AgentConfig{
			ReportIntervalSec: 2,
			PingIntervalSec:   60,
			PingCount:         10,
		},
		configCh: make(chan struct{}, 1),
		backfill: make([]*probev1.MetricReport, 0, backfillCap),
	}
}

func (r *Runner) Run(ctx context.Context) {
	// Background metric collector continues buffering during disconnect
	metricCh := make(chan *probev1.MetricReport, 32)
	pingCh := make(chan *probev1.PingBatch, 4)

	go r.metricLoop(ctx, metricCh)
	go r.pingLoop(ctx, pingCh)

	backoff := 1 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := r.connectAndServe(ctx, metricCh, pingCh)
		if ctx.Err() != nil {
			return
		}
		slog.Warn("stream disconnected, will retry", "err", err, "backoff", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > 60*time.Second {
			backoff = 60 * time.Second
		}
	}
}

func (r *Runner) metricLoop(ctx context.Context, out chan<- *probev1.MetricReport) {
	for {
		interval := r.getReportInterval()
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
		rep := r.collector.CollectMetric(ctx)
		select {
		case out <- rep:
		default:
			r.pushBackfill(rep)
		}
	}
}

func (r *Runner) pingLoop(ctx context.Context, out chan<- *probev1.PingBatch) {
	// Run an initial ping shortly after config arrives
	select {
	case <-ctx.Done():
		return
	case <-r.configCh:
	case <-time.After(15 * time.Second):
	}

	for {
		targets, count, interval := r.getPingConfig()
		if len(targets) > 0 {
			batch := ping.RunBatch(ctx, targets, count)
			select {
			case out <- batch:
			default:
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

func (r *Runner) connectAndServe(ctx context.Context, metricCh <-chan *probev1.MetricReport, pingCh <-chan *probev1.PingBatch) error {
	creds, err := r.dialCredentials()
	if err != nil {
		return err
	}
	conn, err := grpc.NewClient(r.cfg.ServerAddr, grpc.WithTransportCredentials(creds))
	if err != nil {
		return err
	}
	defer conn.Close()

	client := probev1.NewProbeServiceClient(conn)
	stream, err := client.Stream(ctx)
	if err != nil {
		return err
	}

	// 1. Send AuthHello
	if err := stream.Send(&probev1.AgentMessage{
		Payload: &probev1.AgentMessage_AuthHello{
			AuthHello: &probev1.AuthHello{
				NodeUuid:     r.cfg.NodeUUID,
				AgentVersion: r.cfg.AgentVersion,
			},
		},
	}); err != nil {
		return fmt.Errorf("send auth_hello: %w", err)
	}

	// 2. Receive AuthChallenge
	challengeMsg, err := stream.Recv()
	if err != nil {
		return fmt.Errorf("recv auth_challenge: %w", err)
	}
	ch := challengeMsg.GetAuthChallenge()
	if ch == nil || ch.Nonce == "" {
		return errors.New("invalid auth_challenge from server")
	}

	// 3. Send AuthResponse (HMAC-SHA256)
	nowUnix := time.Now().Unix()
	sig := crypto.ComputeAgentHMAC(r.cfg.NodeSecret, r.cfg.NodeUUID, ch.Nonce, nowUnix)
	if err := stream.Send(&probev1.AgentMessage{
		Payload: &probev1.AgentMessage_AuthResponse{
			AuthResponse: &probev1.AuthResponse{
				NodeUuid:       r.cfg.NodeUUID,
				ClientTimeUnix: nowUnix,
				Nonce:          ch.Nonce,
				HmacHex:        sig,
			},
		},
	}); err != nil {
		return fmt.Errorf("send auth_response: %w", err)
	}

	// 4. Receive AuthResult
	resMsg, err := stream.Recv()
	if err != nil {
		return fmt.Errorf("recv auth_result: %w", err)
	}
	ar := resMsg.GetAuthResult()
	if ar == nil || !ar.Ok {
		msg := "rejected"
		if ar != nil {
			msg = ar.Message
		}
		return fmt.Errorf("auth failed: %s", msg)
	}
	r.applyConfig(ar.InitialConfig)
	slog.Info("connected and authenticated to probe-server", "server", r.cfg.ServerAddr)

	// 5. Send StaticInfo & drain backfill buffer
	staticInfo := r.collector.CollectStatic(ctx)
	if err := stream.Send(&probev1.AgentMessage{
		Payload: &probev1.AgentMessage_StaticInfo{StaticInfo: staticInfo},
	}); err != nil {
		return err
	}

	for _, bf := range r.popBackfill() {
		bf.IsBackfill = true
		if err := stream.Send(&probev1.AgentMessage{
			Payload: &probev1.AgentMessage_MetricReport{MetricReport: bf},
		}); err != nil {
			return err
		}
	}

	// Reader goroutine for dynamic AgentConfig updates
	recvErrCh := make(chan error, 1)
	go func() {
		for {
			msg, err := stream.Recv()
			if err != nil {
				recvErrCh <- err
				return
			}
			if cfg := msg.GetAgentConfig(); cfg != nil {
				r.applyConfig(cfg)
				slog.Info("applied updated agent config", "ping_targets", len(cfg.PingTargets))
			}
		}
	}()

	staticTicker := time.NewTicker(30 * time.Minute)
	defer staticTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-recvErrCh:
			return err
		case <-staticTicker.C:
			si := r.collector.CollectStatic(ctx)
			if err := stream.Send(&probev1.AgentMessage{
				Payload: &probev1.AgentMessage_StaticInfo{StaticInfo: si},
			}); err != nil {
				return err
			}
		case rep := <-metricCh:
			if err := stream.Send(&probev1.AgentMessage{
				Payload: &probev1.AgentMessage_MetricReport{MetricReport: rep},
			}); err != nil {
				r.pushBackfill(rep)
				return err
			}
		case batch := <-pingCh:
			if err := stream.Send(&probev1.AgentMessage{
				Payload: &probev1.AgentMessage_PingBatch{PingBatch: batch},
			}); err != nil {
				return err
			}
		}
	}
}

func (r *Runner) dialCredentials() (credentials.TransportCredentials, error) {
	if r.cfg.Insecure {
		return insecure.NewCredentials(), nil
	}
	fp := strings.ToLower(strings.TrimSpace(r.cfg.TLSFingerprint))
	if fp != "" {
		tlsCfg := &tls.Config{
			MinVersion:         tls.VersionTLS13,
			InsecureSkipVerify: true, // Verified explicitly via SHA-256 leaf fingerprint pinning below
			VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
				if len(rawCerts) == 0 {
					return errors.New("no peer certificate")
				}
				sum := sha256.Sum256(rawCerts[0])
				got := hex.EncodeToString(sum[:])
				if got != fp {
					return fmt.Errorf("tls fingerprint mismatch: got %s want %s", got, fp)
				}
				return nil
			},
		}
		return credentials.NewTLS(tlsCfg), nil
	}
	return credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13}), nil
}

func (r *Runner) applyConfig(cfg *probev1.AgentConfig) {
	if cfg == nil {
		return
	}
	r.cfgMu.Lock()
	r.agentCfg = cfg
	r.cfgMu.Unlock()
	r.collector.SetNetExcludePrefixes(cfg.NetExcludePrefixes)
	select {
	case r.configCh <- struct{}{}:
	default:
	}
}

func (r *Runner) getReportInterval() time.Duration {
	r.cfgMu.RLock()
	defer r.cfgMu.RUnlock()
	sec := int(r.agentCfg.GetReportIntervalSec())
	if sec < 1 {
		sec = 2
	}
	return time.Duration(sec) * time.Second
}

func (r *Runner) getPingConfig() ([]*probev1.PingTargetSpec, int, time.Duration) {
	r.cfgMu.RLock()
	defer r.cfgMu.RUnlock()
	sec := int(r.agentCfg.GetPingIntervalSec())
	if sec < 15 {
		sec = 60
	}
	cnt := int(r.agentCfg.GetPingCount())
	if cnt < 1 {
		cnt = 10
	}
	return r.agentCfg.GetPingTargets(), cnt, time.Duration(sec) * time.Second
}

func (r *Runner) pushBackfill(rep *probev1.MetricReport) {
	r.bufMu.Lock()
	r.backfill = append(r.backfill, rep)
	if len(r.backfill) > backfillCap {
		r.backfill = r.backfill[len(r.backfill)-backfillCap:]
	}
	r.bufMu.Unlock()
}

func (r *Runner) popBackfill() []*probev1.MetricReport {
	r.bufMu.Lock()
	out := r.backfill
	r.backfill = make([]*probev1.MetricReport, 0, backfillCap)
	r.bufMu.Unlock()
	return out
}
