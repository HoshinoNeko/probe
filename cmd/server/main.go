package main

import (
	"compress/gzip"
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hoshinoneko/probe/deploy"
	probev1 "github.com/hoshinoneko/probe/gen/probe/v1"
	"github.com/hoshinoneko/probe/internal/crypto"
	"github.com/hoshinoneko/probe/internal/server/alert"
	"github.com/hoshinoneko/probe/internal/server/api"
	"github.com/hoshinoneko/probe/internal/server/auth"
	"github.com/hoshinoneko/probe/internal/server/fx"
	"github.com/hoshinoneko/probe/internal/server/ingest"
	"github.com/hoshinoneko/probe/internal/server/notify"
	"github.com/hoshinoneko/probe/internal/server/state"
	"github.com/hoshinoneko/probe/internal/server/store/pg"
	"github.com/hoshinoneko/probe/internal/server/store/vm"
	"github.com/hoshinoneko/probe/internal/server/visibility"
	"github.com/hoshinoneko/probe/internal/server/ws"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
	"google.golang.org/grpc"
)

var version = "dev"

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version":
			fmt.Println("probe-server", version)
			return
		case "migrate":
			runMigrate()
			return
		case "admin":
			runAdminCmd(os.Args[2:])
			return
		case "backup":
			runBackup(os.Args[2:])
			return
		}
	}

	runServer()
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func runMigrate() {
	dsn := envOr("PROBE_DB_DSN", "")
	if dsn == "" {
		slog.Error("PROBE_DB_DSN is required")
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := pg.Open(ctx, dsn)
	if err != nil {
		slog.Error("open db failed", "err", err)
		os.Exit(1)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		slog.Error("migrate failed", "err", err)
		os.Exit(1)
	}
	slog.Info("database migrations applied successfully")
}

func runAdminCmd(args []string) {
	if len(args) == 0 || args[0] != "reset" {
		fmt.Println("Usage: probe-server admin reset [--password <new-password>]")
		os.Exit(1)
	}
	fs := flag.NewFlagSet("admin reset", flag.ExitOnError)
	newPass := fs.String("password", "", "new admin password (random if omitted)")
	_ = fs.Parse(args[1:])

	dsn := envOr("PROBE_DB_DSN", "")
	if dsn == "" {
		slog.Error("PROBE_DB_DSN is required")
		os.Exit(1)
	}
	pw := strings.TrimSpace(*newPass)
	if pw == "" {
		var err error
		pw, err = crypto.RandomHex(12)
		if err != nil {
			slog.Error("random password failed", "err", err)
			os.Exit(1)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	store, err := pg.Open(ctx, dsn)
	if err != nil {
		slog.Error("open db failed", "err", err)
		os.Exit(1)
	}
	defer store.Close()
	if err := store.ResetAdminPassword(ctx, pw); err != nil {
		slog.Error("reset admin password failed", "err", err)
		os.Exit(1)
	}
	fmt.Printf("Admin password reset successfully.\nUsername: admin\nPassword: %s\n(TOTP disabled; password change required on next login)\n", pw)
}

func runBackup(args []string) {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	s3Dst := fs.String("s3", "", "S3 destination prefix, e.g. s3://my-bucket/probe-backup")
	outDir := fs.String("dir", "/tmp/probe-backup", "local backup directory")
	_ = fs.Parse(args)

	dsn := envOr("PROBE_DB_DSN", "")
	vmHot := envOr("PROBE_VM_HOT_URL", "http://127.0.0.1:8428")
	vmArch := envOr("PROBE_VM_ARCHIVE_URL", "http://127.0.0.1:8429")
	dataDir := envOr("PROBE_DATA_DIR", "/var/lib/probe")

	ts := time.Now().UTC().Format("20060102-150405")
	if err := os.MkdirAll(*outDir, 0o700); err != nil {
		slog.Error("mkdir backup dir failed", "err", err)
		os.Exit(1)
	}

	pgFile := filepath.Join(*outDir, fmt.Sprintf("pg-%s.sql.gz", ts))
	slog.Info("running pg_dump", "output", pgFile)
	if err := runPGDumpGzip(dsn, pgFile); err != nil {
		slog.Error("pg_dump failed", "err", err)
		os.Exit(1)
	}

	if *s3Dst != "" {
		dstHot := strings.TrimRight(*s3Dst, "/") + "/vm-hot"
		dstArch := strings.TrimRight(*s3Dst, "/") + "/vm-archive"
		slog.Info("running vmbackup-prod for vm-hot", "dst", dstHot)
		cmdHot := exec.Command("vmbackup-prod",
			"-storageDataPath="+filepath.Join(dataDir, "vm-hot"),
			"-snapshot.createURL="+vmHot+"/snapshot/create",
			"-dst="+dstHot,
		)
		cmdHot.Stdout = os.Stdout
		cmdHot.Stderr = os.Stderr
		if err := cmdHot.Run(); err != nil {
			slog.Warn("vmbackup vm-hot failed", "err", err)
		}

		slog.Info("running vmbackup-prod for vm-archive", "dst", dstArch)
		cmdArch := exec.Command("vmbackup-prod",
			"-storageDataPath="+filepath.Join(dataDir, "vm-archive"),
			"-snapshot.createURL="+vmArch+"/snapshot/create",
			"-dst="+dstArch,
		)
		cmdArch.Stdout = os.Stdout
		cmdArch.Stderr = os.Stderr
		if err := cmdArch.Run(); err != nil {
			slog.Warn("vmbackup vm-archive failed", "err", err)
		}
	}
	slog.Info("backup completed", "pg_dump", pgFile)
}

func runPGDumpGzip(dsn, outPath string) error {
	f, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	gz := gzip.NewWriter(f)
	cmd := exec.Command("pg_dump", dsn)
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = gz.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = gz.Close()
		return err
	}
	_, copyErr := io.Copy(gz, stdout)
	waitErr := cmd.Wait()
	closeErr := gz.Close()
	if copyErr != nil {
		return copyErr
	}
	if waitErr != nil {
		return waitErr
	}
	return closeErr
}

func runServer() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	dsn := envOr("PROBE_DB_DSN", "")
	if dsn == "" {
		slog.Error("PROBE_DB_DSN is required")
		os.Exit(1)
	}
	secretKey := envOr("PROBE_SECRET_KEY", "")
	if secretKey == "" {
		slog.Error("PROBE_SECRET_KEY is required")
		os.Exit(1)
	}
	box, err := crypto.NewBox(secretKey)
	if err != nil {
		slog.Error("init crypto box failed", "err", err)
		os.Exit(1)
	}

	dataDir := envOr("PROBE_DATA_DIR", "/data")
	tlsMode := strings.ToLower(envOr("PROBE_TLS_MODE", "self")) // "proxy" (behind Caddy on :8080 h2c) or "self" (self-signed TLS 1.3 on :8443)
	vmHotURL := envOr("PROBE_VM_HOT_URL", "http://127.0.0.1:8428")
	vmArchiveURL := envOr("PROBE_VM_ARCHIVE_URL", "http://127.0.0.1:8429")
	initAdminPass := envOr("PROBE_ADMIN_INIT_PASSWORD", "")

	// Open PG & run embedded goose migrations
	pgStore, err := pg.Open(ctx, dsn)
	if err != nil {
		slog.Error("connect postgresql failed", "err", err)
		os.Exit(1)
	}
	defer pgStore.Close()

	if err := pgStore.Migrate(ctx); err != nil {
		slog.Error("database migration failed", "err", err)
		os.Exit(1)
	}
	if err := pgStore.SeedInitialAdmin(ctx, initAdminPass); err != nil {
		slog.Error("seed initial admin failed", "err", err)
		os.Exit(1)
	}

	// Services
	vmClient := vm.NewClient(vmHotURL, vmArchiveURL)
	vmClient.StartFlusher(ctx)

	fxSvc := fx.NewService(pgStore)
	fxSvc.Start(ctx)

	visResolver := visibility.NewResolver(visibility.DefaultConfig())
	stateMgr := state.NewManager(pgStore, vmClient, fxSvc, visResolver)
	if err := stateMgr.LoadFromDB(ctx); err != nil {
		slog.Error("load state from db failed", "err", err)
		os.Exit(1)
	}
	stateMgr.StartBackgroundJobs(ctx)

	dispatcher := notify.NewDispatcher(box)
	alertEngine := alert.NewEngine(pgStore, stateMgr, dispatcher)
	alertEngine.Start(ctx)

	ingestSrv := ingest.NewServer(pgStore, stateMgr, box)
	grpcServer := grpc.NewServer()
	probev1.RegisterProbeServiceServer(grpcServer, ingestSrv)

	allowedOrigins := []string{}
	if corsEnv := strings.TrimSpace(os.Getenv("PROBE_CORS_ORIGINS")); corsEnv != "" {
		allowedOrigins = strings.Split(corsEnv, ",")
	}
	wsHub := ws.NewHub(stateMgr, allowedOrigins)
	wsHub.Start(ctx)

	// Periodic expired session pruning
	go func() {
		t := time.NewTicker(1 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				_ = pgStore.PruneExpiredSessions(ctx)
			}
		}
	}()

	var certPath, keyPath, fingerprint string
	secureCookie := tlsMode != "insecure"
	if tlsMode == "self" {
		certPath, keyPath, fingerprint, err = crypto.EnsureSelfSignedCert(filepath.Join(dataDir, "tls"))
		if err != nil {
			slog.Error("ensure self-signed cert failed", "err", err)
			os.Exit(1)
		}
		slog.Info("self-signed TLS ready", "fingerprint", fingerprint)
	}

	trustProxy := tlsMode == "proxy"
	authSvc := auth.NewService(pgStore, box, secureCookie, trustProxy)
	apiSrv := api.NewServer(api.Deps{
		PG:              pgStore,
		VM:              vmClient,
		State:           stateMgr,
		Vis:             visResolver,
		Auth:            authSvc,
		WSHub:           wsHub,
		Ingest:          ingestSrv,
		Notify:          dispatcher,
		Box:             box,
		CertFingerprint: fingerprint,
		InstallScript:   deploy.InstallAgentScript,
		Version:         version,
	})

	httpHandler := apiSrv.Handler()
	// Multiplex gRPC + HTTP/WebSocket on a single listener
	mixedHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 2 && strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
			grpcServer.ServeHTTP(w, r)
			return
		}
		httpHandler.ServeHTTP(w, r)
	})

	addr := envOr("PROBE_LISTEN_ADDR", "")
	if addr == "" {
		if tlsMode == "self" {
			addr = ":8443"
		} else {
			addr = ":8080"
		}
	}

	var srv *http.Server
	if tlsMode == "self" {
		tlsCfg := &tls.Config{
			MinVersion: tls.VersionTLS13,
			NextProtos: []string{"h2", "http/1.1"},
		}
		srv = &http.Server{
			Addr:              addr,
			Handler:           mixedHandler,
			TLSConfig:         tlsCfg,
			ReadHeaderTimeout: 10 * time.Second,
		}
	} else {
		h2s := &http2.Server{}
		srv = &http.Server{
			Addr:              addr,
			Handler:           h2c.NewHandler(mixedHandler, h2s),
			ReadHeaderTimeout: 10 * time.Second,
		}
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		slog.Error("listen failed", "addr", addr, "err", err)
		os.Exit(1)
	}

	go func() {
		<-ctx.Done()
		slog.Info("shutting down probe-server...")
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutCancel()
		grpcServer.GracefulStop()
		_ = srv.Shutdown(shutCtx)
	}()

	slog.Info("probe-server listening", "addr", addr, "tls_mode", tlsMode, "version", version)
	if tlsMode == "self" {
		err = srv.ServeTLS(ln, certPath, keyPath)
	} else {
		err = srv.Serve(ln)
	}
	if err != nil && err != http.ErrServerClosed {
		slog.Error("server exited with error", "err", err)
		os.Exit(1)
	}
}
