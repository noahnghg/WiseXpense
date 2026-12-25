// Command wisexpense-server runs the WiseXpense gRPC API.
//
// Configuration comes from the environment (see .env.example at the repo root).
package main

import (
	"context"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	// Bundle the timezone database so TZ works in a scratch image.
	_ "time/tzdata"

	pb "github.com/noahnghg/WiseXpense/server/gen/wisexpense/v1"
	"github.com/noahnghg/WiseXpense/server/internal/insights"
	"github.com/noahnghg/WiseXpense/server/internal/service"
	"github.com/noahnghg/WiseXpense/server/internal/store"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	addr := env("WISEXPENSE_ADDR", ":50051")
	dbPath := env("WISEXPENSE_DB", "wisexpense.db")
	interval, err := time.ParseDuration(env("SYNC_INTERVAL", "6h"))
	if err != nil {
		return err
	}

	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	var claude *insights.Claude
	if key := os.Getenv("ANTHROPIC_API_KEY"); key != "" {
		claude = insights.NewClaude(key, os.Getenv("ANTHROPIC_MODEL"))
		slog.Info("AI insights on", "model", claude.Model())
	} else {
		slog.Info("AI insights off (no ANTHROPIC_API_KEY); using built-in rules")
	}

	svc, err := service.New(ctx, st, claude, service.Config{
		SetupToken: os.Getenv("SIMPLEFIN_SETUP_TOKEN"),
		AccessURL:  os.Getenv("SIMPLEFIN_ACCESS_URL"),
	})
	if err != nil {
		return err
	}
	if svc.Live() {
		slog.Info("live mode: SimpleFIN connected")
	} else {
		slog.Info("demo mode: no SimpleFIN credentials, serving sample data")
	}

	// Sync on start if the data is missing or stale, then on a timer.
	// Each pass also labels any merchants Claude hasn't seen yet.
	go func() {
		syncIfStale(ctx, svc, interval)
		svc.EnrichInBackground()
		if interval <= 0 {
			return
		}
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				syncIfStale(ctx, svc, interval)
				svc.EnrichInBackground()
			}
		}
	}()

	srv := grpc.NewServer()
	pb.RegisterWiseXpenseServer(srv, svc)
	hs := health.NewServer()
	hs.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(srv, hs)
	reflection.Register(srv) // lets grpcurl / grpcui discover the API

	lis, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		slog.Info("shutting down")
		srv.GracefulStop()
	}()
	slog.Info("gRPC listening", "addr", addr, "db", dbPath)
	return srv.Serve(lis)
}

func syncIfStale(ctx context.Context, svc *service.Service, interval time.Duration) {
	// Demo data is regenerated whenever it's a day old so dates stay current.
	maxAge := interval
	if !svc.Live() || maxAge <= 0 {
		maxAge = 24 * time.Hour
	}
	if !svc.Stale(ctx, maxAge) {
		return
	}
	resp, err := svc.DoSync(ctx, 0)
	if err != nil {
		slog.Error("sync failed", "err", err)
		return
	}
	slog.Info("synced", "accounts", resp.Accounts, "transactions", resp.Transactions, "warnings", resp.Warnings)
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
