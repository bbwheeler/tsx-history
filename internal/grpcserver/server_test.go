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

func ptrFloat(f float64) *float64 { return &f }
func ptrTime(t time.Time) *time.Time { return &t }

type testEnv struct {
	container testcontainers.Container
	ctx       context.Context
	repo      *db.Repository
	client    tsxv1.HistoryServiceClient
}

func setupTestEnv(t *testing.T) *testEnv {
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

	host, _ := container.Host(ctx)
	port, _ := container.MappedPort(ctx, "5432")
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
	t.Cleanup(cleanup)

	return &testEnv{
		container: container,
		ctx:       ctx,
		repo:      repo,
		client:    tsxv1.NewHistoryServiceClient(conn),
	}
}

func seedStocks(t *testing.T, env *testEnv) {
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
	if err := env.repo.InsertSnapshots(env.ctx, snaps); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

// --- GetStockAtTime tests ---

func TestGetStockAtTime(t *testing.T) {
	env := setupTestEnv(t)

	t.Run("validationEmptySymbol", func(t *testing.T) {
		_, err := env.client.GetStockAtTime(env.ctx, &tsxv1.GetStockAtTimeRequest{Symbol: "", Timestamp: timestamppb.Now()})
		if status.Code(err) != codes.InvalidArgument {
			t.Errorf("invalid arg code = %v", status.Code(err))
		}
	})

	t.Run("validationEmptyTimestamp", func(t *testing.T) {
		_, err := env.client.GetStockAtTime(env.ctx, &tsxv1.GetStockAtTimeRequest{Symbol: "AC"})
		if status.Code(err) != codes.InvalidArgument {
			t.Errorf("invalid arg code = %v", status.Code(err))
		}
	})

	t.Run("notFound", func(t *testing.T) {
		_, err := env.client.GetStockAtTime(env.ctx, &tsxv1.GetStockAtTimeRequest{Symbol: "NOPE", Timestamp: timestamppb.Now()})
		if status.Code(err) != codes.NotFound {
			t.Errorf("code = %v, want NotFound", status.Code(err))
		}
	})

	now := time.Now().UTC()
	t1 := now.Add(-2 * time.Hour)
	t2 := now.Add(-1 * time.Hour)
	env.repo.InsertSnapshots(env.ctx, []db.StockSnapshot{
		{Symbol: "AC", CompanyName: "v1", Exchange: "TSX", Currency: "CAD", RecordedAt: t1},
		{Symbol: "AC", CompanyName: "v2", Exchange: "TSX", Currency: "CAD", RecordedAt: t2},
	})

	t.Run("atT1", func(t *testing.T) {
		resp, err := env.client.GetStockAtTime(env.ctx, &tsxv1.GetStockAtTimeRequest{Symbol: "AC", Timestamp: timestamppb.New(t1)})
		if err != nil {
			t.Fatalf("GetStockAtTime: %v", err)
		}
		if resp.Snapshot.CompanyName != "v1" {
			t.Errorf("CompanyName = %q, want v1", resp.Snapshot.CompanyName)
		}
	})

	t.Run("atT2", func(t *testing.T) {
		resp, err := env.client.GetStockAtTime(env.ctx, &tsxv1.GetStockAtTimeRequest{Symbol: "AC", Timestamp: timestamppb.New(t2)})
		if resp.Snapshot.CompanyName != "v2" {
			t.Errorf("CompanyName = %q, want v2", resp.Snapshot.CompanyName)
		}
	})

	t.Run("betweenT1AndT2", func(t *testing.T) {
		mid := t1.Add(30 * time.Minute)
		resp, err := env.client.GetStockAtTime(env.ctx, &tsxv1.GetStockAtTimeRequest{Symbol: "AC", Timestamp: timestamppb.New(mid)})
		if resp.Snapshot.CompanyName != "v1" {
			t.Errorf("CompanyName = %q, want v1", resp.Snapshot.CompanyName)
		}
	})

	t.Run("afterAll", func(t *testing.T) {
		resp, err := env.client.GetStockAtTime(env.ctx, &tsxv1.GetStockAtTimeRequest{Symbol: "AC", Timestamp: timestamppb.New(now)})
		if resp.Snapshot.CompanyName != "v2" {
			t.Errorf("CompanyName = %q, want v2", resp.Snapshot.CompanyName)
		}
	})

	t.Run("beforeAll", func(t *testing.T) {
		_, err := env.client.GetStockAtTime(env.ctx, &tsxv1.GetStockAtTimeRequest{Symbol: "AC", Timestamp: timestamppb.New(t1.Add(-time.Hour))})
		if status.Code(err) != codes.NotFound {
			t.Errorf("code = %v, want NotFound", status.Code(err))
		}
	})

	t.Run("caseInsensitive", func(t *testing.T) {
		resp, err := env.client.GetStockAtTime(env.ctx, &tsxv1.GetStockAtTimeRequest{Symbol: "ac", Timestamp: timestamppb.New(now)})
		if resp.Snapshot.Symbol != "AC" {
			t.Errorf("Symbol = %q, want AC", resp.Snapshot.Symbol)
		}
	})
}

// --- GetStockHistory tests ---

func TestGetStockHistory(t *testing.T) {
	env := setupTestEnv(t)
	now := time.Now().UTC()
	var snaps []db.StockSnapshot
	for i := range 5 {
		snaps = append(snaps, db.StockSnapshot{Symbol: "AC", CompanyName: "Shopify Corp", Exchange: "TSX", Currency: "CAD", RecordedAt: now.Add(time.Duration(i) * time.Hour)})
	}
	env.repo.InsertSnapshots(env.ctx, snaps)

	t.Run("allResults", func(t *testing.T) {
		resp, err := env.client.GetStockHistory(env.ctx, &tsxv1.GetStockHistoryRequest{Symbol: "AC"})
		if len(resp.Snapshots) != 5 || resp.TotalCount != 5 || resp.NextPageToken != "" {
			t.Errorf("resp = %d/%d/«%s», want 5/5/empty", len(resp.Snapshots), resp.TotalCount, resp.NextPageToken)
		}
	})

	t.Run("pagination", func(t *testing.T) {
		r1, err := env.client.GetStockHistory(env.ctx, &tsxv1.GetStockHistoryRequest{Symbol: "AC", PageSize: 2})
		if len(r1.Snapshots) != 2 || r1.NextPageToken == "" {
			t.Fatalf("page 1 wrong")
		}

		r2, err := env.client.GetStockHistory(env.ctx, &tsxv1.GetStockHistoryRequest{Symbol: "AC", PageSize: 2, PageToken: r1.NextPageToken})
		if len(r2.Snapshots) != 2 {
			t.Fatalf("page 2 wrong")
		}

		r3, err := env.client.GetStockHistory(env.ctx, &tsxv1.GetStockHistoryRequest{Symbol: "AC", PageSize: 2, PageToken: r2.NextPageToken})
		if len(r3.Snapshots) != 1 || r3.NextPageToken != "" {
			t.Fatalf("page 3 wrong")
		}
	})

	t.Run("noSnapshots", func(t *testing.T) {
		r, _ := env.client.GetStockHistory(env.ctx, &tsxv1.GetStockHistoryRequest{Symbol: "NOSUCH"})
		if r.TotalCount != 0 || len(r.Snapshots) != 0 {
			t.Errorf("zero symbol should give count=0")
		}
	})

	t.Run("pageSizeClamping", func(t *testing.T) {
		r, _ := env.client.GetStockHistory(env.ctx, &tsxv1.GetStockHistoryRequest{Symbol: "AC", PageSize: 9999})
		if len(r.Snapshots) != 5 {
			t.Errorf("PageSize=9999 gave %d results", len(r.Snapshots))
		}
	})

	t.Run("emptySymbol", func(t *testing.T) {
		_, err := env.client.GetStockHistory(env.ctx, &tsxv1.GetStockHistoryRequest{Symbol: ""})
		if status.Code(err) != codes.InvalidArgument {
			t.Errorf("invalid arg code = %v", status.Code(err))
		}
	})

	t.Run("ordering", func(t *testing.T) {
		resp, _ := env.client.GetStockHistory(env.ctx, &tsxv1.GetStockHistoryRequest{Symbol: "AC"})
		for i := 0; i < len(resp.Snapshots)-1; i++ {
			if !resp.Snapshots[i].RecordedAt.AsTime().After(resp.Snapshots[i+1].RecordedAt.AsTime()) {
				t.Error("snapshots not ordered by recorded_at desc")
				break
			}
		}
	})
}

// --- ListLatestStocks tests ---

func TestListLatestStocks(t *testing.T) {
	env := setupTestEnv(t)
	seedStocks(t, env)

	t.Run("allResults", func(t *testing.T) {
		resp, err := env.client.ListLatestStocks(env.ctx, &tsxv1.ListLatestStocksRequest{PageSize: 10})
		if len(resp.Snapshots) != 3 || resp.TotalCount != 3 || resp.NextPageToken != "" {
			t.Errorf("resp = %d/%d/«%s», want 3/3/empty", len(resp.Snapshots), resp.TotalCount, resp.NextPageToken)
		}
	})

	t.Run("pagination", func(t *testing.T) {
		r1, err := env.client.ListLatestStocks(env.ctx, &tsxv1.ListLatestStocksRequest{PageSize: 2})
		if len(r1.Snapshots) != 2 || r1.NextPageToken == "" {
			t.Fatalf("page 1 wrong")
		}

		r2, err := env.client.ListLatestStocks(env.ctx, &tsxv1.ListLatestStocksRequest{PageSize: 2, PageToken: r1.NextPageToken})
		if len(r2.Snapshots) != 1 || r2.NextPageToken != "" {
			t.Fatalf("page 2 wrong")
		}
	})

	t.Run("latestVersionDedup", func(t *testing.T) {
		resp, _ := env.client.ListLatestStocks(env.ctx, &tsxv1.ListLatestStocksRequest{PageSize: 5})
		for _, s := range resp.Snapshots {
			if s.Symbol == "AC" && s.CompanyName != "Air Canada Updated" {
				t.Errorf("AC CompanyName = %q, want Air Canada Updated", s.CompanyName)
			}
			if s.Symbol == "AC" && (s.Financials != 0.6) {
				t.Errorf("AC Financials = %f, want 0.6", s.Financials)
			}
		}
	})

	t.Run("emptyDB", func(t *testing.T) {
		env2 := setupTestEnv(t)
		r, _ := env2.client.ListLatestStocks(env2.ctx, &tsxv1.ListLatestStocksRequest{})
		if len(r.Snapshots) != 0 || r.TotalCount != 0 {
			t.Errorf("empty db: got %d/%d", len(r.Snapshots), r.TotalCount)
		}
	})

	t.Run("pageSizeClamping", func(t *testing.T) {
		r, _ := env.client.ListLatestStocks(env.ctx, &tsxv1.ListLatestStocksRequest{PageSize: 9999})
		if len(r.Snapshots) != 3 {
			t.Errorf("PageSize=9999 gave %d results", len(r.Snapshots))
		}
	})

	t.Run("orderedBySymbol", func(t *testing.T) {
		r, _ := env.client.ListLatestStocks(env.ctx, &tsxv1.ListLatestStocksRequest{PageSize: 10})
		symbols := make([]string, len(r.Snapshots))
		for i, s := range r.Snapshots {
			symbols[i] = s.Symbol
		}
		for i := 0; i < len(symbols)-1; i++ {
			if symbols[i] >= symbols[i+1] {
				t.Errorf("symbols not sorted: %s >= %s", symbols[i], symbols[i+1])
			}
		}
	})

	t.Run("scoresPopulated", func(t *testing.T) {
		r, _ := env.client.ListLatestStocks(env.ctx, &tsxv1.ListLatestStocksRequest{PageSize: 5})
		for _, s := range r.Snapshots {
			if s.Symbol == "RY" && s.Financials != 0.7 {
				t.Errorf("RY Financials = %f, want 0.7", s.Financials)
			}
			if s.Symbol == "TD" && s.Leadership != 0.5 {
				t.Errorf("TD Leadership = %f, want 0.5", s.Leadership)
			}
		}
	})
}

// --- RankStocks (exchange filter + score sorting) tests ---

func TestRankStocks(t *testing.T) {
	env := setupTestEnv(t)
	if env == nil {
		t.Skip("Docker not available")
		return
	}

	now := time.Now().UTC()
	snaps := []db.StockSnapshot{
		{Symbol: "A", CompanyName: "Company A", Exchange: "TSX", Currency: "CAD", Financials: ptrFloat(0.9), Sentiment: ptrFloat(0.8), Leadership: ptrFloat(0.7), RecordedAt: now},
		{Symbol: "B", CompanyName: "Company B", Exchange: "TSX", Currency: "CAD", Financials: ptrFloat(0.3), Sentiment: ptrFloat(0.2), Leadership: ptrFloat(0.1), RecordedAt: now},
		{Symbol: "C", CompanyName: "Company C", Exchange: "OTHER", Currency: "USD", Financials: ptrFloat(0.8), Sentiment: ptrFloat(0.9), Leadership: ptrFloat(0.6), RecordedAt: now},
		{Symbol: "D", CompanyName: "Company D", Exchange: "TSX", Currency: "CAD", Financials: nil, Sentiment: nil, Leadership: nil, RecordedAt: now},
	}
	env.repo.InsertSnapshots(env.ctx, snaps)

	t.Run("exchangeFilter_TSX", func(t *testing.T) {
		resp, _ := env.client.RankStocks(env.ctx, &tsxv1.RankStocksRequest{Exchange: "TSX", PageSize: 5})
		if len(resp.Snapshots) != 3 {
			t.Errorf("TSX count = %d, want 3 (including nil-score D)", len(resp.Snapshots))
		}
		for _, s := range resp.Snapshots {
			if s.Exchange != "TSX" {
				t.Errorf("Exchange = %q, want TSX", s.Exchange)
			}
		}
	})

	t.Run("allExchanges", func(t *testing.T) {
		resp, _ := env.client.RankStocks(env.ctx, &tsxv1.RankStocksRequest{PageSize: 5})
		if resp.Exchange != "" {
			t.Errorf("Exchange = %q, want empty", resp.Exchange)
		}
		if len(resp.Snapshots) != 4 {
			t.Errorf("TotalCount = %d, want 4", len(resp.Snapshots))
		}
	})
}
