package grpcserver_test

import (
	"context"
	"log/slog"
	"net"
	"os"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/example/tsx-history/internal/db"
	"github.com/example/tsx-history/internal/grpcserver"

	tsxv1 "github.com/example/tsx-history/gen/tsx/v1"
)

func setupGRPC(t *testing.T) (tsxv1.HistoryServiceClient, *db.Repository, func()) {
	t.Helper()
	ctx := context.Background()

	req := testcontainers.ContainerRequest{
		Image:        "postgres:16-alpine",
		ExposedPorts: []string{"5432/tcp"},
		Env: map[string]string{
			"POSTGRES_USER":     "testuser",
			"POSTGRES_PASSWORD": "testpass",
			"POSTGRES_DB":       "testdb",
		},
		WaitingFor: wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).
			WithStartupTimeout(30 * time.Second),
	}

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Skipf("Docker not available: %v", err)
	}

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("host: %v", err)
	}
	port, err := container.MappedPort(ctx, "5432")
	if err != nil {
		t.Fatalf("port: %v", err)
	}

	dsn := "postgres://testuser:testpass@" + host + ":" + port.Port() + "/testdb?sslmode=disable"
	repo, err := db.NewRepository(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := repo.Migrate(ctx, db.InitSchemaSQL()); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	srv := grpc.NewServer()
	tsxv1.RegisterHistoryServiceServer(srv, grpcserver.New(repo, log))
	go srv.Serve(lis)

	conn, err := grpc.NewClient(lis.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	cleanup := func() {
		conn.Close()
		srv.Stop()
		repo.Close()
		container.Terminate(ctx)
	}

	return tsxv1.NewHistoryServiceClient(conn), repo, cleanup
}

func seedSnapshots(t *testing.T, repo *db.Repository, ctx context.Context) {
	t.Helper()
	now := time.Now().UTC()
	snaps := []db.StockSnapshot{
		{Symbol: "AC", CompanyName: "Air Canada", Exchange: "TSX", Currency: "CAD",
			Financials: ptrFloat(0.5), Sentiment: ptrFloat(0.3), Leadership: ptrFloat(0.7), TypeSentiment: ptrFloat(0.1),
			EvaluatedAt: ptrTime(now.Add(-1 * time.Hour)), RecordedAt: now.Add(-2 * time.Hour)},
		{Symbol: "AC", CompanyName: "Air Canada Updated", Exchange: "TSX", Currency: "CAD",
			Financials: ptrFloat(0.6), Sentiment: ptrFloat(0.4), Leadership: ptrFloat(0.8), TypeSentiment: ptrFloat(0.2),
			EvaluatedAt: ptrTime(now), RecordedAt: now},
		{Symbol: "RY", CompanyName: "Royal Bank", Exchange: "TSX", Currency: "CAD",
			Financials: ptrFloat(0.7), Sentiment: ptrFloat(0.5), Leadership: ptrFloat(0.9), TypeSentiment: ptrFloat(0.3),
			EvaluatedAt: ptrTime(now), RecordedAt: now},
		{Symbol: "TD", CompanyName: "TD Bank", Exchange: "TSX", Currency: "CAD",
			Financials: ptrFloat(0.4), Sentiment: ptrFloat(0.6), Leadership: ptrFloat(0.5), TypeSentiment: ptrFloat(0.4),
			EvaluatedAt: ptrTime(now), RecordedAt: now},
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func ptrFloat(f float64) *float64 { return &f }
func ptrTime(t time.Time) *time.Time { return &t }

// --- Tests ---

func TestGetStockAtTime_NotFound(t *testing.T) {
	client, _, cleanup := setupGRPC(t)
	defer cleanup()

	_, err := client.GetStockAtTime(context.Background(), &tsxv1.GetStockAtTimeRequest{
		Symbol:    "NOPE",
		Timestamp: timestamppb.Now(),
	})
	if err == nil {
		t.Fatal("expected error for missing symbol")
	}
	if c := status.Code(err); c != codes.NotFound {
		t.Errorf("code = %v, want NotFound", c)
	}
}

func TestGetStockAtTime_EmptySymbol(t *testing.T) {
	client, _, cleanup := setupGRPC(t)
	defer cleanup()

	_, err := client.GetStockAtTime(context.Background(), &tsxv1.GetStockAtTimeRequest{})
	if err == nil {
		t.Fatal("expected error for empty symbol")
	}
	if c := status.Code(err); c != codes.InvalidArgument {
		t.Errorf("code = %v, want InvalidArgument", c)
	}
}

func TestGetStockAtTime_EmptyTimestamp(t *testing.T) {
	client, _, cleanup := setupGRPC(t)
	defer cleanup()

	_, err := client.GetStockAtTime(context.Background(), &tsxv1.GetStockAtTimeRequest{
		Symbol: "AC",
	})
	if err == nil {
		t.Fatal("expected error for empty timestamp")
	}
	if c := status.Code(err); c != codes.InvalidArgument {
		t.Errorf("code = %v, want InvalidArgument", c)
	}
}

func TestIntegration_GetStockAtTime(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	req := testcontainers.ContainerRequest{
		Image:        "postgres:16-alpine",
		ExposedPorts: []string{"5432/tcp"},
		Env: map[string]string{
			"POSTGRES_USER":     "testuser",
			"POSTGRES_PASSWORD": "testpass",
			"POSTGRES_DB":       "testdb",
		},
		WaitingFor: wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).
			WithStartupTimeout(30 * time.Second),
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Skipf("Docker not available: %v", err)
	}
	t.Cleanup(func() { container.Terminate(ctx) })

	host, _ := container.Host(ctx)
	mappedPort, _ := container.MappedPort(ctx, "5432")
	dsn := "postgres://testuser:testpass@" + host + ":" + mappedPort.Port() + "/testdb?sslmode=disable"

	repo, err := db.NewRepository(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer repo.Close()
	if err := repo.Migrate(ctx, db.InitSchemaSQL()); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Now().UTC()
	t1 := now.Add(-2 * time.Hour)
	t2 := now.Add(-1 * time.Hour)

	snaps := []db.StockSnapshot{
		{Symbol: "AC", CompanyName: "Air Canada v1", Exchange: "TSX", Currency: "CAD", RecordedAt: t1},
		{Symbol: "AC", CompanyName: "Air Canada v2", Exchange: "TSX", Currency: "CAD", RecordedAt: t2},
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("seed: %v", err)
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	grpcSrv := grpc.NewServer()
	tsxv1.RegisterHistoryServiceServer(grpcSrv, grpcserver.New(repo, log))
	go grpcSrv.Serve(lis)
	t.Cleanup(func() { grpcSrv.Stop() })

	conn, err := grpc.NewClient(lis.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	client := tsxv1.NewHistoryServiceClient(conn)

	t.Run("GetStockAtTime_AtT1", func(t *testing.T) {
		resp, err := client.GetStockAtTime(ctx, &tsxv1.GetStockAtTimeRequest{
			Symbol:    "AC",
			Timestamp: timestamppb.New(t1),
		})
		if err != nil {
			t.Fatalf("GetStockAtTime: %v", err)
		}
		if resp.Snapshot.CompanyName != "Air Canada v1" {
			t.Errorf("CompanyName = %q, want Air Canada v1", resp.Snapshot.CompanyName)
		}
	})

	t.Run("GetStockAtTime_BetweenT1AndT2", func(t *testing.T) {
		mid := t1.Add(30 * time.Minute)
		resp, err := client.GetStockAtTime(ctx, &tsxv1.GetStockAtTimeRequest{
			Symbol:    "AC",
			Timestamp: timestamppb.New(mid),
		})
		if err != nil {
			t.Fatalf("GetStockAtTime: %v", err)
		}
		if resp.Snapshot.CompanyName != "Air Canada v1" {
			t.Errorf("CompanyName = %q, want Air Canada v1", resp.Snapshot.CompanyName)
		}
	})

	t.Run("GetStockAtTime_AtT2", func(t *testing.T) {
		resp, err := client.GetStockAtTime(ctx, &tsxv1.GetStockAtTimeRequest{
			Symbol:    "AC",
			Timestamp: timestamppb.New(t2),
		})
		if err != nil {
			t.Fatalf("GetStockAtTime: %v", err)
		}
		if resp.Snapshot.CompanyName != "Air Canada v2" {
			t.Errorf("CompanyName = %q, want Air Canada v2", resp.Snapshot.CompanyName)
		}
	})

	t.Run("GetStockAtTime_AfterAll", func(t *testing.T) {
		resp, err := client.GetStockAtTime(ctx, &tsxv1.GetStockAtTimeRequest{
			Symbol:    "AC",
			Timestamp: timestamppb.New(now),
		})
		if err != nil {
			t.Fatalf("GetStockAtTime: %v", err)
		}
		if resp.Snapshot.CompanyName != "Air Canada v2" {
			t.Errorf("CompanyName = %q, want Air Canada v2", resp.Snapshot.CompanyName)
		}
	})

	t.Run("GetStockAtTime_BeforeAll", func(t *testing.T) {
		_, err := client.GetStockAtTime(ctx, &tsxv1.GetStockAtTimeRequest{
			Symbol:    "AC",
			Timestamp: timestamppb.New(t1.Add(-1 * time.Hour)),
		})
		if c := status.Code(err); c != codes.NotFound {
			t.Errorf("code = %v, want NotFound", c)
		}
	})
}

func TestIntegration_GetStockHistory(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	req := testcontainers.ContainerRequest{
		Image:        "postgres:16-alpine",
		ExposedPorts: []string{"5432/tcp"},
		Env: map[string]string{
			"POSTGRES_USER":     "testuser",
			"POSTGRES_PASSWORD": "testpass",
			"POSTGRES_DB":       "testdb",
		},
		WaitingFor: wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).
			WithStartupTimeout(30 * time.Second),
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Skipf("Docker not available: %v", err)
	}
	t.Cleanup(func() { container.Terminate(ctx) })

	host, _ := container.Host(ctx)
	mappedPort, _ := container.MappedPort(ctx, "5432")
	dsn := "postgres://testuser:testpass@" + host + ":" + mappedPort.Port() + "/testdb?sslmode=disable"

	repo, err := db.NewRepository(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer repo.Close()
	if err := repo.Migrate(ctx, db.InitSchemaSQL()); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Now().UTC()
	snaps := make([]db.StockSnapshot, 5)
	for i := range snaps {
		snaps[i] = db.StockSnapshot{
			Symbol:      "AC",
			CompanyName: "Air Canada",
			Exchange:    "TSX",
			Currency:    "CAD",
			RecordedAt:  now.Add(time.Duration(i) * time.Hour),
		}
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("seed: %v", err)
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	grpcSrv := grpc.NewServer()
	tsxv1.RegisterHistoryServiceServer(grpcSrv, grpcserver.New(repo, log))
	go grpcSrv.Serve(lis)
	t.Cleanup(func() { grpcSrv.Stop() })

	conn, err := grpc.NewClient(lis.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	client := tsxv1.NewHistoryServiceClient(conn)

	t.Run("GetStockHistory_All", func(t *testing.T) {
		resp, err := client.GetStockHistory(ctx, &tsxv1.GetStockHistoryRequest{
			Symbol:   "AC",
			PageSize: 10,
		})
		if err != nil {
			t.Fatalf("GetStockHistory: %v", err)
		}
		if resp.TotalCount != 5 {
			t.Errorf("TotalCount = %d, want 5", resp.TotalCount)
		}
		if len(resp.Snapshots) != 5 {
			t.Errorf("len = %d, want 5", len(resp.Snapshots))
		}
		if resp.NextPageToken != "" {
			t.Errorf("NextPageToken = %q, want empty", resp.NextPageToken)
		}
	})

	t.Run("GetStockHistory_Pagination", func(t *testing.T) {
		resp, err := client.GetStockHistory(ctx, &tsxv1.GetStockHistoryRequest{
			Symbol:   "AC",
			PageSize: 2,
		})
		if err != nil {
			t.Fatalf("GetStockHistory: %v", err)
		}
		if len(resp.Snapshots) != 2 {
			t.Fatalf("page1 len = %d, want 2", len(resp.Snapshots))
		}
		if resp.NextPageToken == "" {
			t.Fatal("expected non-empty NextPageToken")
		}

		resp2, err := client.GetStockHistory(ctx, &tsxv1.GetStockHistoryRequest{
			Symbol:    "AC",
			PageSize:  2,
			PageToken: resp.NextPageToken,
		})
		if err != nil {
			t.Fatalf("GetStockHistory page 2: %v", err)
		}
		if len(resp2.Snapshots) != 2 {
			t.Errorf("page2 len = %d, want 2", len(resp2.Snapshots))
		}
	})

	t.Run("GetStockHistory_EmptySymbol", func(t *testing.T) {
		_, err := client.GetStockHistory(ctx, &tsxv1.GetStockHistoryRequest{})
		if c := status.Code(err); c != codes.InvalidArgument {
			t.Errorf("code = %v, want InvalidArgument", c)
		}
	})

	t.Run("GetStockHistory_NoSnapshots", func(t *testing.T) {
		resp, err := client.GetStockHistory(ctx, &tsxv1.GetStockHistoryRequest{
			Symbol:   "NOPE",
			PageSize: 10,
		})
		if err != nil {
			t.Fatalf("GetStockHistory: %v", err)
		}
		if len(resp.Snapshots) != 0 {
			t.Errorf("got %d snapshots, want 0", len(resp.Snapshots))
		}
		if resp.TotalCount != 0 {
			t.Errorf("TotalCount = %d, want 0", resp.TotalCount)
		}
	})

	t.Run("GetStockHistory_DefaultPageSize", func(t *testing.T) {
		resp, err := client.GetStockHistory(ctx, &tsxv1.GetStockHistoryRequest{
			Symbol: "AC",
		})
		if err != nil {
			t.Fatalf("GetStockHistory: %v", err)
		}
		// Default page size is 50, we have 5.
		if len(resp.Snapshots) != 5 {
			t.Errorf("len = %d, want 5", len(resp.Snapshots))
		}
	})
}

func TestIntegration_ListLatestStocks(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	req := testcontainers.ContainerRequest{
		Image:        "postgres:16-alpine",
		ExposedPorts: []string{"5432/tcp"},
		Env: map[string]string{
			"POSTGRES_USER":     "testuser",
			"POSTGRES_PASSWORD": "testpass",
			"POSTGRES_DB":       "testdb",
		},
		WaitingFor: wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).
			WithStartupTimeout(30 * time.Second),
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Skipf("Docker not available: %v", err)
	}
	t.Cleanup(func() { container.Terminate(ctx) })

	host, _ := container.Host(ctx)
	mappedPort, _ := container.MappedPort(ctx, "5432")
	dsn := "postgres://testuser:testpass@" + host + ":" + mappedPort.Port() + "/testdb?sslmode=disable"

	repo, err := db.NewRepository(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer repo.Close()
	if err := repo.Migrate(ctx, db.InitSchemaSQL()); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	seedSnapshots(t, repo, ctx)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	grpcSrv := grpc.NewServer()
	tsxv1.RegisterHistoryServiceServer(grpcSrv, grpcserver.New(repo, log))
	go grpcSrv.Serve(lis)
	t.Cleanup(func() { grpcSrv.Stop() })

	conn, err := grpc.NewClient(lis.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	client := tsxv1.NewHistoryServiceClient(conn)

	t.Run("ListLatestStocks_All", func(t *testing.T) {
		resp, err := client.ListLatestStocks(ctx, &tsxv1.ListLatestStocksRequest{PageSize: 10})
		if err != nil {
			t.Fatalf("ListLatestStocks: %v", err)
		}
		if resp.TotalCount != 3 {
			t.Errorf("TotalCount = %d, want 3", resp.TotalCount)
		}
		if len(resp.Snapshots) != 3 {
			t.Errorf("len = %d, want 3", len(resp.Snapshots))
		}
		if resp.NextPageToken != "" {
			t.Errorf("NextPageToken = %q, want empty", resp.NextPageToken)
		}
	})

	t.Run("ListLatestStocks_Pagination", func(t *testing.T) {
		resp, err := client.ListLatestStocks(ctx, &tsxv1.ListLatestStocksRequest{PageSize: 2})
		if err != nil {
			t.Fatalf("ListLatestStocks: %v", err)
		}
		if len(resp.Snapshots) != 2 {
			t.Fatalf("page1 len = %d, want 2", len(resp.Snapshots))
		}
		if resp.NextPageToken == "" {
			t.Fatal("expected non-empty NextPageToken")
		}

		resp2, err := client.ListLatestStocks(ctx, &tsxv1.ListLatestStocksRequest{
			PageSize:  2,
			PageToken: resp.NextPageToken,
		})
		if err != nil {
			t.Fatalf("ListLatestStocks page 2: %v", err)
		}
		if len(resp2.Snapshots) != 1 {
			t.Errorf("page2 len = %d, want 1", len(resp2.Snapshots))
		}
		if resp2.NextPageToken != "" {
			t.Errorf("NextPageToken = %q, want empty (last page)", resp2.NextPageToken)
		}
	})

	t.Run("ListLatestStocks_LatestVersion", func(t *testing.T) {
		resp, err := client.ListLatestStocks(ctx, &tsxv1.ListLatestStocksRequest{PageSize: 10})
		if err != nil {
			t.Fatalf("ListLatestStocks: %v", err)
		}
		for _, s := range resp.Snapshots {
			if s.Symbol == "AC" && s.CompanyName != "Air Canada Updated" {
				t.Errorf("AC CompanyName = %q, want Air Canada Updated (latest snapshot)", s.CompanyName)
			}
		}
	})

	t.Run("ListLatestStocks_ScoresPopulated", func(t *testing.T) {
		resp, err := client.ListLatestStocks(ctx, &tsxv1.ListLatestStocksRequest{PageSize: 10})
		if err != nil {
			t.Fatalf("ListLatestStocks: %v", err)
		}
		for _, s := range resp.Snapshots {
			if s.Symbol == "AC" {
				if s.Financials != 0.6 {
					t.Errorf("AC Financials = %f, want 0.6", s.Financials)
				}
				if s.Sentiment != 0.4 {
					t.Errorf("AC Sentiment = %f, want 0.4", s.Sentiment)
				}
			}
		}
	})

	t.Run("ListLatestStocks_Empty", func(t *testing.T) {
		// Use a fresh DB for this test.
		req2 := testcontainers.ContainerRequest{
			Image:        "postgres:16-alpine",
			ExposedPorts: []string{"5432/tcp"},
			Env: map[string]string{
				"POSTGRES_USER":     "testuser",
				"POSTGRES_PASSWORD": "testpass",
				"POSTGRES_DB":       "testdb2",
			},
			WaitingFor: wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(30 * time.Second),
		}
		c2, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
			ContainerRequest: req2,
			Started:          true,
		})
		if err != nil {
			t.Skipf("Docker not available: %v", err)
		}
		t.Cleanup(func() { c2.Terminate(ctx) })

		h2, _ := c2.Host(ctx)
		p2, _ := c2.MappedPort(ctx, "5432")
		dsn2 := "postgres://testuser:testpass@" + h2 + ":" + p2.Port() + "/testdb2?sslmode=disable"
		repo2, err := db.NewRepository(ctx, dsn2)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		defer repo2.Close()
		if err := repo2.Migrate(ctx, db.InitSchemaSQL()); err != nil {
			t.Fatalf("migrate: %v", err)
		}

		lis2, _ := net.Listen("tcp", "127.0.0.1:0")
		srv2 := grpc.NewServer()
		tsxv1.RegisterHistoryServiceServer(srv2, grpcserver.New(repo2, log))
		go srv2.Serve(lis2)
		t.Cleanup(func() { srv2.Stop() })

		conn2, _ := grpc.NewClient(lis2.Addr().String(),
			grpc.WithTransportCredentials(insecure.NewCredentials()))
		defer conn2.Close()
		client2 := tsxv1.NewHistoryServiceClient(conn2)

		resp, err := client2.ListLatestStocks(ctx, &tsxv1.ListLatestStocksRequest{PageSize: 10})
		if err != nil {
			t.Fatalf("ListLatestStocks: %v", err)
		}
		if len(resp.Snapshots) != 0 {
			t.Errorf("got %d snapshots, want 0", len(resp.Snapshots))
		}
		if resp.TotalCount != 0 {
			t.Errorf("TotalCount = %d, want 0", resp.TotalCount)
		}
	})

	t.Run("ListLatestStocks_PageSizeBounds", func(t *testing.T) {
		resp, err := client.ListLatestStocks(ctx, &tsxv1.ListLatestStocksRequest{PageSize: 9999})
		if err != nil {
			t.Fatalf("ListLatestStocks: %v", err)
		}
		// Should clamp to max 500, we have 3.
		if len(resp.Snapshots) != 3 {
			t.Errorf("len = %d, want 3", len(resp.Snapshots))
		}
	})
}
