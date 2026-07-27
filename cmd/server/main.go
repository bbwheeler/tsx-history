// Command tsx-history runs a service that keeps historical snapshots of
// TSX-listed stocks (company info + evaluator scores) in PostgreSQL,
// and exposes them over gRPC.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"

	"github.com/example/tsx-history/internal/config"
	"github.com/example/tsx-history/internal/db"
	"github.com/example/tsx-history/internal/grpcserver"
	"github.com/example/tsx-history/internal/syncer"

	tsxv1 "github.com/example/tsx-history/gen/tsx/v1"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	if err := run(log); err != nil {
		log.Error("fatal error", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	repo, err := db.NewRepository(ctx, cfg.PostgresDSN())
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer repo.Close()

	if err := repo.Migrate(ctx, db.InitSchemaSQL()); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}
	log.Info("database ready")

	// Background sync loop.
	var wg sync.WaitGroup
	factory := syncer.NewGRPCClientFactory()
	syn := syncer.New(cfg, repo, factory, log)
	wg.Add(1)
	go func() {
		defer wg.Done()
		syn.Run(ctx)
	}()

	// gRPC server
	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.GRPCPort))
	if err != nil {
		return fmt.Errorf("listen on port %d: %w", cfg.GRPCPort, err)
	}

	grpcSrv := grpc.NewServer()
	tsxv1.RegisterHistoryServiceServer(grpcSrv, grpcserver.New(repo, log))
	reflection.Register(grpcSrv)

	go func() {
		<-ctx.Done()
		log.Info("shutting down gRPC server")
		grpcSrv.GracefulStop()
	}()

	log.Info("gRPC server listening", "port", cfg.GRPCPort)
	if err := grpcSrv.Serve(lis); err != nil {
		return fmt.Errorf("grpc serve: %w", err)
	}

	// Wait for the syncer goroutine to finish its current tick.
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		log.Info("syncer stopped cleanly")
	case <-time.After(30 * time.Second):
		log.Warn("syncer did not stop within timeout, continuing")
	}

	return nil
}
