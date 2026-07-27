package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/example/tsx-history/internal/db"
)

func TestMain(m *testing.M) {
	m.Run()
}

func setupDB(t *testing.T) *db.Repository {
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
		t.Skipf("Docker not available or postgres container failed to start: %v", err)
	}

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("get container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "5432")
	if err != nil {
		t.Fatalf("get mapped port: %v", err)
	}

	dsn := "postgres://testuser:testpass@" + host + ":" + port.Port() + "/testdb?sslmode=disable"
	repo, err := db.NewRepository(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to test db: %v", err)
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

func sampleSnapshot(symbol string) db.StockSnapshot {
	fin := 0.5
	sent := 0.3
	lead := 0.7
	ts := 0.1
	now := time.Now().UTC()
	return db.StockSnapshot{
		Symbol:        symbol,
		CompanyName:   symbol + " Corp",
		Exchange:      "TSX",
		Currency:      "CAD",
		Financials:    &fin,
		Sentiment:     &sent,
		Leadership:    &lead,
		TypeSentiment: &ts,
		EvaluatedAt:   &now,
		RecordedAt:    now,
	}
}

func TestMigrate_Idempotent(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	if err := repo.Migrate(ctx, db.InitSchemaSQL()); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
}

func TestInsertSnapshots(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	snaps := []db.StockSnapshot{
		sampleSnapshot("SHOP.TO"),
		sampleSnapshot("RY.TO"),
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("insert: %v", err)
	}

	count, err := repo.LatestSymbolCount(ctx)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Errorf("count = %d, want 2", count)
	}
}

func TestInsertSnapshots_EmptySlice(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	if err := repo.InsertSnapshots(ctx, nil); err != nil {
		t.Fatalf("insert empty: %v", err)
	}
}

func TestGetAtTime(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	snap := sampleSnapshot("SHOP.TO")
	snap.RecordedAt = time.Date(2025, 1, 15, 12, 0, 0, 0, time.UTC)
	if err := repo.InsertSnapshots(ctx, []db.StockSnapshot{snap}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	got, err := repo.GetAtTime(ctx, "SHOP.TO", time.Date(2025, 1, 15, 13, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("get at time: %v", err)
	}
	if got.Symbol != "SHOP.TO" {
		t.Errorf("Symbol = %q, want SHOP.TO", got.Symbol)
	}
	if got.CompanyName != "SHOP.TO Corp" {
		t.Errorf("CompanyName = %q, want SHOP.TO Corp", got.CompanyName)
	}
}

func TestGetAtTime_ExactlyAtTime(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	snap := sampleSnapshot("SHOP.TO")
	snap.RecordedAt = time.Date(2025, 1, 15, 12, 0, 0, 0, time.UTC)
	if err := repo.InsertSnapshots(ctx, []db.StockSnapshot{snap}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	got, err := repo.GetAtTime(ctx, "SHOP.TO", snap.RecordedAt)
	if err != nil {
		t.Fatalf("get at time: %v", err)
	}
	if got.Symbol != "SHOP.TO" {
		t.Errorf("Symbol = %q, want SHOP.TO", got.Symbol)
	}
}

func TestGetAtTime_BeforeAnySnapshot(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	snap := sampleSnapshot("SHOP.TO")
	snap.RecordedAt = time.Date(2025, 1, 15, 12, 0, 0, 0, time.UTC)
	if err := repo.InsertSnapshots(ctx, []db.StockSnapshot{snap}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	_, err := repo.GetAtTime(ctx, "SHOP.TO", time.Date(2025, 1, 14, 0, 0, 0, 0, time.UTC))
	if err != db.ErrNotFound {
		t.Errorf("got err = %v, want ErrNotFound", err)
	}
}

func TestGetAtTime_NotFound(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	_, err := repo.GetAtTime(ctx, "NOPE.TO", time.Now())
	if err != db.ErrNotFound {
		t.Errorf("got err = %v, want ErrNotFound", err)
	}
}

func TestGetAtTime_MultipleSnapshots_ReturnsClosest(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	t1 := time.Date(2025, 1, 10, 12, 0, 0, 0, time.UTC)
	t2 := time.Date(2025, 1, 12, 12, 0, 0, 0, time.UTC)
	t3 := time.Date(2025, 1, 15, 12, 0, 0, 0, time.UTC)

	snaps := []db.StockSnapshot{
		{Symbol: "SHOP.TO", CompanyName: "v1", Exchange: "TSX", Currency: "CAD", RecordedAt: t1},
		{Symbol: "SHOP.TO", CompanyName: "v2", Exchange: "TSX", Currency: "CAD", RecordedAt: t2},
		{Symbol: "SHOP.TO", CompanyName: "v3", Exchange: "TSX", Currency: "CAD", RecordedAt: t3},
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// Query at t2 should return the v2 snapshot.
	got, err := repo.GetAtTime(ctx, "SHOP.TO", t2)
	if err != nil {
		t.Fatalf("get at time: %v", err)
	}
	if got.CompanyName != "v2" {
		t.Errorf("CompanyName = %q, want v2 (should be closest at or before timestamp)", got.CompanyName)
	}

	// Query at t3 should return v3.
	got, err = repo.GetAtTime(ctx, "SHOP.TO", t3)
	if err != nil {
		t.Fatalf("get at time: %v", err)
	}
	if got.CompanyName != "v3" {
		t.Errorf("CompanyName = %q, want v3", got.CompanyName)
	}
}

func TestGetAtTime_CaseInsensitive(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	snap := sampleSnapshot("SHOP.TO")
	if err := repo.InsertSnapshots(ctx, []db.StockSnapshot{snap}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	got, err := repo.GetAtTime(ctx, "shop.to", time.Now())
	if err != nil {
		t.Fatalf("get at time: %v", err)
	}
	if got.Symbol != "SHOP.TO" {
		t.Errorf("Symbol = %q, want SHOP.TO", got.Symbol)
	}
}

func TestGetHistory_Pagination(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	now := time.Now().UTC()
	snaps := make([]db.StockSnapshot, 5)
	for i := range snaps {
		snaps[i] = db.StockSnapshot{
			Symbol:       "SHOP.TO",
			CompanyName:  "Shopify Corp",
			Exchange:     "TSX",
			Currency:     "CAD",
			RecordedAt:   now.Add(time.Duration(i) * time.Hour),
		}
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// Page 1: 3 items, newest first.
	page1, err := repo.GetHistory(ctx, "SHOP.TO", "", 3)
	if err != nil {
		t.Fatalf("history page 1: %v", err)
	}
	if len(page1) != 3 {
		t.Fatalf("page1 len = %d, want 3", len(page1))
	}
	// First should be the newest.
	if !page1[0].RecordedAt.After(page1[1].RecordedAt) {
		t.Error("page1 not ordered by recorded_at desc")
	}

	// Page 2 using cursor.
	cursor := page1[len(page1)-1].RecordedAt.Format(time.RFC3339)
	page2, err := repo.GetHistory(ctx, "SHOP.TO", cursor, 3)
	if err != nil {
		t.Fatalf("history page 2: %v", err)
	}
	if len(page2) != 2 {
		t.Errorf("page2 len = %d, want 2", len(page2))
	}
}

func TestGetHistory_Empty(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	snaps, err := repo.GetHistory(ctx, "NOPE.TO", "", 50)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(snaps) != 0 {
		t.Errorf("got %d results, want 0", len(snaps))
	}
}

func TestHistoryCount(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	now := time.Now().UTC()
	snaps := []db.StockSnapshot{
		{Symbol: "SHOP.TO", CompanyName: "v1", Exchange: "TSX", Currency: "CAD", RecordedAt: now.Add(-2 * time.Hour)},
		{Symbol: "SHOP.TO", CompanyName: "v2", Exchange: "TSX", Currency: "CAD", RecordedAt: now.Add(-1 * time.Hour)},
		{Symbol: "RY.TO", CompanyName: "RY", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("insert: %v", err)
	}

	count, err := repo.HistoryCount(ctx, "SHOP.TO")
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Errorf("count = %d, want 2", count)
	}
}

func TestHistoryCount_CaseInsensitive(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	snap := sampleSnapshot("SHOP.TO")
	if err := repo.InsertSnapshots(ctx, []db.StockSnapshot{snap}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	count, err := repo.HistoryCount(ctx, "shop.to")
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Errorf("count = %d, want 1", count)
	}
}

func TestListLatest(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	now := time.Now().UTC()
	snaps := []db.StockSnapshot{
		{Symbol: "AC", CompanyName: "Air Canada", Exchange: "TSX", Currency: "CAD", RecordedAt: now.Add(-2 * time.Hour)},
		{Symbol: "AC", CompanyName: "Air Canada Updated", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
		{Symbol: "RY", CompanyName: "Royal Bank", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
		{Symbol: "TD", CompanyName: "TD Bank", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("insert: %v", err)
	}

	latest, err := repo.ListLatest(ctx, "", 50)
	if err != nil {
		t.Fatalf("list latest: %v", err)
	}
	// Should have 3 distinct symbols (AC, RY, TD).
	if len(latest) != 3 {
		t.Fatalf("got %d results, want 3", len(latest))
	}
	// AC should be the latest version.
	for _, s := range latest {
		if s.Symbol == "AC" && s.CompanyName != "Air Canada Updated" {
			t.Errorf("AC CompanyName = %q, want Air Canada Updated", s.CompanyName)
		}
	}
}

func TestListLatest_Pagination(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	now := time.Now().UTC()
	snaps := []db.StockSnapshot{
		{Symbol: "A.TO", CompanyName: "A Corp", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
		{Symbol: "B.TO", CompanyName: "B Corp", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
		{Symbol: "C.TO", CompanyName: "C Corp", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
		{Symbol: "D.TO", CompanyName: "D Corp", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
		{Symbol: "E.TO", CompanyName: "E Corp", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("insert: %v", err)
	}

	page1, err := repo.ListLatest(ctx, "", 3)
	if err != nil {
		t.Fatalf("list page 1: %v", err)
	}
	if len(page1) != 3 {
		t.Fatalf("page1 len = %d, want 3", len(page1))
	}
	if page1[0].Symbol != "A.TO" || page1[2].Symbol != "C.TO" {
		t.Errorf("page1 = [%s %s %s], want [A.TO B.TO C.TO]",
			page1[0].Symbol, page1[1].Symbol, page1[2].Symbol)
	}

	page2, err := repo.ListLatest(ctx, page1[len(page1)-1].Symbol, 3)
	if err != nil {
		t.Fatalf("list page 2: %v", err)
	}
	if len(page2) != 2 {
		t.Fatalf("page2 len = %d, want 2", len(page2))
	}
	if page2[0].Symbol != "D.TO" {
		t.Errorf("page2[0].Symbol = %q, want D.TO", page2[0].Symbol)
	}
}

func TestListLatest_Empty(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	latest, err := repo.ListLatest(ctx, "", 50)
	if err != nil {
		t.Fatalf("list latest: %v", err)
	}
	if len(latest) != 0 {
		t.Errorf("got %d results, want 0", len(latest))
	}
}

func TestLatestSymbolCount(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	count, err := repo.LatestSymbolCount(ctx)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Errorf("count = %d, want 0", count)
	}

	now := time.Now().UTC()
	snaps := []db.StockSnapshot{
		{Symbol: "A.TO", CompanyName: "A", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
		{Symbol: "B.TO", CompanyName: "B", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
		{Symbol: "C.TO", CompanyName: "C", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("insert: %v", err)
	}

	count, err = repo.LatestSymbolCount(ctx)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 3 {
		t.Errorf("count = %d, want 3", count)
	}
}

func TestAllTrackedSymbols(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	now := time.Now().UTC()
	snaps := []db.StockSnapshot{
		{Symbol: "A.TO", CompanyName: "A", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
		{Symbol: "B.TO", CompanyName: "B", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
		{Symbol: "C.TO", CompanyName: "C", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("insert: %v", err)
	}

	symbols, err := repo.AllTrackedSymbols(ctx)
	if err != nil {
		t.Fatalf("all tracked: %v", err)
	}
	if len(symbols) != 3 {
		t.Fatalf("got %d symbols, want 3", len(symbols))
	}

	set := make(map[string]bool)
	for _, s := range symbols {
		set[s] = true
	}
	for _, want := range []string{"A.TO", "B.TO", "C.TO"} {
		if !set[want] {
			t.Errorf("missing symbol %q", want)
		}
	}
}

func TestAllTrackedSymbols_Empty(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	symbols, err := repo.AllTrackedSymbols(ctx)
	if err != nil {
		t.Fatalf("all tracked: %v", err)
	}
	if len(symbols) != 0 {
		t.Errorf("got %d symbols, want 0", len(symbols))
	}
}

func TestDeleteBySymbols(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	now := time.Now().UTC()
	snaps := []db.StockSnapshot{
		{Symbol: "A.TO", CompanyName: "A", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
		{Symbol: "B.TO", CompanyName: "B", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
		{Symbol: "C.TO", CompanyName: "C", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("insert: %v", err)
	}

	deleted, err := repo.DeleteBySymbols(ctx, []string{"A.TO", "C.TO"})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if deleted != 2 {
		t.Errorf("deleted = %d, want 2", deleted)
	}

	count, err := repo.LatestSymbolCount(ctx)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Errorf("count = %d, want 1", count)
	}

	// B.TO should still be there.
	_, err = repo.GetAtTime(ctx, "B.TO", now.Add(time.Hour))
	if err != nil {
		t.Errorf("B.TO should still exist: %v", err)
	}
}

func TestDeleteBySymbols_Empty(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	now := time.Now().UTC()
	snaps := []db.StockSnapshot{
		{Symbol: "A.TO", CompanyName: "A", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("insert: %v", err)
	}

	deleted, err := repo.DeleteBySymbols(ctx, nil)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if deleted != 0 {
		t.Errorf("deleted = %d, want 0", deleted)
	}

	count, err := repo.LatestSymbolCount(ctx)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Errorf("count = %d, want 1", count)
	}
}

func TestDeleteBySymbols_MultipleSnapshots(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	now := time.Now().UTC()
	snaps := []db.StockSnapshot{
		{Symbol: "A.TO", CompanyName: "v1", Exchange: "TSX", Currency: "CAD", RecordedAt: now.Add(-2 * time.Hour)},
		{Symbol: "A.TO", CompanyName: "v2", Exchange: "TSX", Currency: "CAD", RecordedAt: now.Add(-1 * time.Hour)},
		{Symbol: "A.TO", CompanyName: "v3", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
		{Symbol: "B.TO", CompanyName: "B", Exchange: "TSX", Currency: "CAD", RecordedAt: now},
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("insert: %v", err)
	}

	deleted, err := repo.DeleteBySymbols(ctx, []string{"A.TO"})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if deleted != 3 {
		t.Errorf("deleted = %d, want 3 (all A.TO snapshots)", deleted)
	}
}

func TestInsertSnapshots_MultipleTimestamps(t *testing.T) {
	repo := setupDB(t)
	ctx := context.Background()

	t1 := time.Date(2025, 1, 10, 12, 0, 0, 0, time.UTC)
	t2 := time.Date(2025, 1, 11, 12, 0, 0, 0, time.UTC)

	snaps := []db.StockSnapshot{
		{Symbol: "SHOP.TO", CompanyName: "v1", Exchange: "TSX", Currency: "CAD", RecordedAt: t1},
		{Symbol: "SHOP.TO", CompanyName: "v2", Exchange: "TSX", Currency: "CAD", RecordedAt: t2},
	}
	if err := repo.InsertSnapshots(ctx, snaps); err != nil {
		t.Fatalf("insert: %v", err)
	}

	count, err := repo.HistoryCount(ctx, "SHOP.TO")
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Errorf("count = %d, want 2 (multiple snapshots for same symbol)", count)
	}
}
