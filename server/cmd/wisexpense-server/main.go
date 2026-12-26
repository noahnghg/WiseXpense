// Command wisexpense-server runs the WiseXpense gRPC API.
//
// Configuration comes from the environment (see .env.example at the repo root).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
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
	"github.com/noahnghg/WiseXpense/server/internal/web"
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

	// The gRPC API has no login, so it only listens on this machine unless
	// told otherwise.
	addr := env("WISEXPENSE_ADDR", "127.0.0.1:50051")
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

	webSrv, err := webServer(ctx, svc, st)
	if err != nil {
		return err
	}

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
	failed := make(chan error, 1)
	if webSrv != nil {
		go func() {
			slog.Info("web app listening", "addr", webSrv.Addr)
			if err := webSrv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				failed <- err
				stop()
			}
		}()
	}
	go func() {
		<-ctx.Done()
		slog.Info("shutting down")
		if webSrv != nil {
			c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			webSrv.Shutdown(c)
		}
		srv.GracefulStop()
	}()
	slog.Info("gRPC listening", "addr", addr, "db", dbPath)
	if err := srv.Serve(lis); err != nil {
		return err
	}
	select {
	case err := <-failed:
		return err
	default:
		return nil
	}
}

// webServer builds the web app, or returns nil when WISEXPENSE_WEB_DIR is
// unset. It refuses to start without a password rather than run open.
func webServer(ctx context.Context, svc *service.Service, st *store.Store) (*http.Server, error) {
	dir := os.Getenv("WISEXPENSE_WEB_DIR")
	if dir == "" {
		slog.Info("web app off (no WISEXPENSE_WEB_DIR)")
		return nil, nil
	}
	if os.Getenv("WISEXPENSE_RESET_2FA") == "1" {
		slog.Warn("two-factor sign-in reset; unset WISEXPENSE_RESET_2FA now")
		if err := web.ResetTwoFactor(ctx, st); err != nil {
			return nil, err
		}
	}
	w, err := web.New(svc, st, web.Config{
		Password:       os.Getenv("WISEXPENSE_PASSWORD"),
		Insecure:       os.Getenv("WISEXPENSE_INSECURE_HTTP") == "1",
		ClientIPHeader: os.Getenv("WISEXPENSE_CLIENT_IP_HEADER"),
		Files:          os.DirFS(dir),
	})
	if err != nil {
		return nil, err
	}
	return &http.Server{
		Addr: env("WISEXPENSE_WEB_ADDR", "127.0.0.1:3000"), Handler: w.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      3 * time.Minute, // questions to Claude can take a while
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    32 << 10,
	}, nil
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
