package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/hoshinoneko/probe/internal/agent/transport"
)

var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println("probe-agent", version)
		return
	}

	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	cfg := transport.Config{
		ServerAddr:     strings.TrimSpace(os.Getenv("PROBE_SERVER")),
		NodeUUID:       strings.TrimSpace(os.Getenv("PROBE_UUID")),
		NodeSecret:     strings.TrimSpace(os.Getenv("PROBE_SECRET")),
		TLSFingerprint: strings.TrimSpace(os.Getenv("PROBE_TLS_FINGERPRINT")),
		Insecure:       strings.EqualFold(os.Getenv("PROBE_INSECURE"), "true"),
		AgentVersion:   version,
	}
	if cfg.ServerAddr == "" || cfg.NodeUUID == "" || cfg.NodeSecret == "" {
		slog.Error("PROBE_SERVER, PROBE_UUID, and PROBE_SECRET are required")
		os.Exit(1)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	slog.Info("starting probe-agent", "version", version, "server", cfg.ServerAddr, "uuid", cfg.NodeUUID)
	runner := transport.NewRunner(cfg)
	runner.Run(ctx)
}
