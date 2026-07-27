package syncer_test

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/example/tsx-history/internal/config"
	"github.com/example/tsx-history/internal/db"
	"github.com/example/tsx-history/internal/syncer"

	tsxtracker "github.com/example/tsx-tracker/gen/tsx/v1"
	tsxevaluator "github.com/example/tsx-evaluator/gen/tsx/v1"
)

// --- Mock tracker client ---

type mockTracker struct {
	companies []*tsxtracker.Company
	err       error
}

func (m *mockTracker) ListCompanies(ctx context.Context, in *tsxtracker.ListCompaniesRequest, opts ...any) (*tsxtracker.ListCompaniesResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &tsxtracker.ListCompaniesResponse{
		Companies: m.companies,
	}, nil
}

// --- Mock evaluator client ---

type mockEvaluator struct {
	scores []*tsxevaluator.ScoreSet
	err    error
}

func (m *mockEvaluator) ListScoredStocks(ctx context.Context, in *tsxevaluator.ListScoredStocksRequest, opts ...any) (*tsxevaluator.ListScoredStocksResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &tsxevaluator.ListScoredStocksResponse{
		Scores: m.scores,
	}, nil
}

// --- Helpers ---

func setupRepo(t *testing.T) *db.Repository {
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
	mappedPort, _ := container.MappedPort(ctx, "5432")
	dsn := "postgres://testuser:testpass@" + host + ":" + mappedPort.Port() + "/testdb?sslmode=disable"

	repo, err := db.NewRepository(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := repo.Migrate(ctx, db.InitSchemaSQL()); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	t.Cleanup(func() {
		repo.Close()
		container.Terminate(ctx)
	})

	return repo
}

func testConfig() *config.Config {
	return &config.Config{
		SyncInterval: 24 * time.Hour,
		TrackerAddr:  "unused",
		EvaluatorAddr: "unused",
	}
}

func makeFactory(tracker syncer.CompanyService, evaluator syncer.EvaluatorService) syncer.ClientFactory {
	return func(cfg *config.Config) (syncer.CompanyService, syncer.EvaluatorService, func(), error) {
		return tracker, evaluator, nil, nil
	}
}

func makeErrorFactory(err error) syncer.ClientFactory {
	return func(cfg *config.Config) (syncer.CompanyService, syncer.EvaluatorService, func(), error) {
		return nil, nil, nil, err
	}
}

// --- Tests ---

func TestTick_WithMockServices(t *testing.T) {
	repo := setupRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	now := time.Now().UTC()
	tracker := &mockTracker{
		companies: []*tsxtracker.Company{
			{Symbol: "SHOP", Name: "Shopify Inc.", Exchange: "TSX", Currency: "CAD"},
			{Symbol: "RY", Name: "Royal Bank", Exchange: "TSX", Currency: "CAD"},
		},
	}
	evaluator := &mockEvaluator{
		scores: []*tsxevaluator.ScoreSet{
			{Symbol: "SHOP", Financials: 0.5, Sentiment: 0.3, Leadership: 0.7, TypeSentiment: 0.1, EvaluatedAt: timestamppb.New(now)},
			{Symbol: "RY", Financials: 0.8, Sentiment: 0.6, Leadership: 0.9, TypeSentiment: 0.4, EvaluatedAt: timestamppb.New(now)},
		},
	}

	factory := makeFactory(tracker, evaluator)
	syn := syncer.New(testConfig(), repo, factory, log)

	go syn.Run(ctx)
	time.Sleep(2 * time.Second)
	cancel()
	time.Sleep(100 * time.Millisecond)

	// Verify snapshots were inserted.
	count, err := repo.LatestSymbolCount(context.Background())
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Errorf("LatestSymbolCount = %d, want 2", count)
	}

	// Verify scores were populated.
	snap, err := repo.GetAtTime(context.Background(), "SHOP", time.Now())
	if err != nil {
		t.Fatalf("GetAtTime: %v", err)
	}
	if snap.Financials == nil || *snap.Financials != 0.5 {
		t.Errorf("SHOP Financials = %v, want 0.5", snap.Financials)
	}
	if snap.Sentiment == nil || *snap.Sentiment != 0.3 {
		t.Errorf("SHOP Sentiment = %v, want 0.3", snap.Sentiment)
	}
}

func TestTick_CompaniesWithoutScores(t *testing.T) {
	repo := setupRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	tracker := &mockTracker{
		companies: []*tsxtracker.Company{
			{Symbol: "AC", Name: "Air Canada", Exchange: "TSX", Currency: "CAD"},
		},
	}
	evaluator := &mockEvaluator{
		scores: []*tsxevaluator.ScoreSet{}, // no scores
	}

	factory := makeFactory(tracker, evaluator)
	syn := syncer.New(testConfig(), repo, factory, log)

	go syn.Run(ctx)
	time.Sleep(2 * time.Second)
	cancel()
	time.Sleep(100 * time.Millisecond)

	snap, err := repo.GetAtTime(context.Background(), "AC", time.Now())
	if err != nil {
		t.Fatalf("GetAtTime: %v", err)
	}
	if snap.CompanyName != "Air Canada" {
		t.Errorf("CompanyName = %q, want Air Canada", snap.CompanyName)
	}
	// Scores should be nil.
	if snap.Financials != nil {
		t.Errorf("Financials should be nil, got %v", snap.Financials)
	}
}

func TestTick_PruneDelisted(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	// Seed existing snapshots.
	now := time.Now().UTC()
	if err := repo.InsertSnapshots(ctx, []db.StockSnapshot{
		{Symbol: "KEEP", CompanyName: "Keep Corp", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
		{Symbol: "DROP", CompanyName: "Drop Corp", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Tracker only returns KEEP.
	tracker := &mockTracker{
		companies: []*tsxtracker.Company{
			{Symbol: "KEEP", Name: "Keep Corp", Exchange: "TSX", Currency: "CAD"},
		},
	}
	evaluator := &mockEvaluator{
		scores: []*tsxevaluator.ScoreSet{},
	}

	factory := makeFactory(tracker, evaluator)
	syn := syncer.New(testConfig(), repo, factory, log)

	ctx2, cancel := context.WithCancel(context.Background())
	go syn.Run(ctx2)
	time.Sleep(2 * time.Second)
	cancel()
	time.Sleep(100 * time.Millisecond)

	// DROP should be gone.
	_, err := repo.GetAtTime(ctx, "DROP", time.Now())
	if err != db.ErrNotFound {
		t.Errorf("DROP should have been pruned, got err = %v", err)
	}

	// KEEP should still exist.
	_, err = repo.GetAtTime(ctx, "KEEP", time.Now())
	if err != nil {
		t.Errorf("KEEP should still exist: %v", err)
	}
}

func TestTick_TrackerError(t *testing.T) {
	repo := setupRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	factory := makeErrorFactory(nil)
	// Override: tracker returns error.
	factory = func(cfg *config.Config) (syncer.CompanyService, syncer.EvaluatorService, func(), error) {
		return &mockTracker{err: context.DeadlineExceeded}, nil, nil, nil
	}

	syn := syncer.New(testConfig(), repo, factory, log)
	go syn.Run(ctx)
	time.Sleep(2 * time.Second)
	cancel()
	time.Sleep(100 * time.Millisecond)

	// No snapshots should be inserted.
	count, err := repo.LatestSymbolCount(context.Background())
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Errorf("LatestSymbolCount = %d, want 0", count)
	}
}

func TestTick_ConnectionError(t *testing.T) {
	repo := setupRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	factory := func(cfg *config.Config) (syncer.CompanyService, syncer.EvaluatorService, func(), error) {
		return nil, nil, nil, context.DeadlineExceeded
	}

	syn := syncer.New(testConfig(), repo, factory, log)
	go syn.Run(ctx)
	time.Sleep(2 * time.Second)
	cancel()
	time.Sleep(100 * time.Millisecond)

	count, err := repo.LatestSymbolCount(context.Background())
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Errorf("LatestSymbolCount = %d, want 0", count)
	}
}

func TestTick_ContextCancellation(t *testing.T) {
	repo := setupRepo(t)
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	tracker := &mockTracker{
		companies: []*tsxtracker.Company{
			{Symbol: "A", Name: "A Corp", Exchange: "TSX", Currency: "CAD"},
		},
	}
	evaluator := &mockEvaluator{scores: []*tsxevaluator.ScoreSet{}}
	factory := makeFactory(tracker, evaluator)

	syn := syncer.New(testConfig(), repo, factory, log)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	go func() {
		syn.Run(ctx)
		close(done)
	}()

	time.Sleep(100 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not exit after context cancellation")
	}
}

func TestTick_IdempotentSync(t *testing.T) {
	repo := setupRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	tracker := &mockTracker{
		companies: []*tsxtracker.Company{
			{Symbol: "SHOP", Name: "Shopify Inc.", Exchange: "TSX", Currency: "CAD"},
		},
	}
	evaluator := &mockEvaluator{
		scores: []*tsxevaluator.ScoreSet{
			{Symbol: "SHOP", Financials: 0.5, Sentiment: 0.3, Leadership: 0.7, TypeSentiment: 0.1},
		},
	}

	cfg := testConfig()
	cfg.SyncInterval = 500 * time.Millisecond // short interval for test
	factory := makeFactory(tracker, evaluator)
	syn := syncer.New(cfg, repo, factory, log)

	go syn.Run(ctx)
	time.Sleep(3 * time.Second) // enough for initial tick + 1 more tick
	cancel()
	time.Sleep(100 * time.Millisecond)

	// Should have at least 2 snapshots (one per tick).
	count, err := repo.HistoryCount(context.Background(), "SHOP")
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count < 2 {
		t.Errorf("HistoryCount = %d, want >= 2", count)
	}
}

func TestTick_EvaluatorError(t *testing.T) {
	repo := setupRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	tracker := &mockTracker{
		companies: []*tsxtracker.Company{
			{Symbol: "SHOP", Name: "Shopify Inc.", Exchange: "TSX", Currency: "CAD"},
		},
	}
	evaluator := &mockEvaluator{err: context.DeadlineExceeded}

	factory := makeFactory(tracker, evaluator)
	syn := syncer.New(testConfig(), repo, factory, log)

	go syn.Run(ctx)
	time.Sleep(2 * time.Second)
	cancel()
	time.Sleep(100 * time.Millisecond)

	// No snapshots should be inserted because evaluator failed.
	count, err := repo.LatestSymbolCount(context.Background())
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Errorf("LatestSymbolCount = %d, want 0", count)
	}
}

func TestTick_EmptyTrackerList(t *testing.T) {
	repo := setupRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	// Seed with some existing data that should be pruned.
	now := time.Now().UTC()
	if err := repo.InsertSnapshots(ctx, []db.StockSnapshot{
		{Symbol: "OLD", CompanyName: "Old Corp", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	tracker := &mockTracker{companies: []*tsxtracker.Company{}}
	evaluator := &mockEvaluator{scores: []*tsxevaluator.ScoreSet{}}

	factory := makeFactory(tracker, evaluator)
	syn := syncer.New(testConfig(), repo, factory, log)

	go syn.Run(ctx)
	time.Sleep(2 * time.Second)
	cancel()
	time.Sleep(100 * time.Millisecond)

	// OLD should be pruned.
	_, err := repo.GetAtTime(context.Background(), "OLD", time.Now())
	if err != db.ErrNotFound {
		t.Errorf("OLD should have been pruned, got err = %v", err)
	}
}
