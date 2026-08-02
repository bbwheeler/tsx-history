// Package db implements persistence for stock history snapshots against
// PostgreSQL.
package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("stock snapshot not found")

// StockSnapshot is the internal domain representation of a stock history record.
type StockSnapshot struct {
	ID             int64
	Symbol         string
	CompanyName    string
	Exchange       string
	Currency       string
	Financials     *float64
	Sentiment      *float64
	Leadership     *float64
	TypeSentiment  *float64
	EvaluatedAt    *time.Time
	RecordedAt     time.Time
}

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(ctx context.Context, dsn string) (*Repository, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("connect to postgres: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return &Repository{pool: pool}, nil
}

func (r *Repository) Close() {
	r.pool.Close()
}

func (r *Repository) Migrate(ctx context.Context, migrationSQL string) error {
	_, err := r.pool.Exec(ctx, migrationSQL)
	if err != nil {
		return fmt.Errorf("run migration: %w", err)
	}
	return nil
}

// InsertSnapshots inserts a batch of stock snapshots in a single statement.
func (r *Repository) InsertSnapshots(ctx context.Context, snapshots []StockSnapshot) error {
	if len(snapshots) == 0 {
		return nil
	}
	const colsPerRow = 10
	args := make([]any, 0, len(snapshots)*colsPerRow)
	var b strings.Builder
	b.WriteString(`INSERT INTO stock_snapshots
		(symbol, company_name, exchange, currency, financials, sentiment, leadership, type_sentiment, evaluated_at, recorded_at)
		VALUES `)
	for i, s := range snapshots {
		if i > 0 {
			b.WriteByte(',')
		}
		n := i * colsPerRow
		fmt.Fprintf(&b, "($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d)",
			n+1, n+2, n+3, n+4, n+5, n+6, n+7, n+8, n+9, n+10)
		args = append(args,
			s.Symbol, s.CompanyName, s.Exchange, s.Currency,
			s.Financials, s.Sentiment, s.Leadership, s.TypeSentiment,
			s.EvaluatedAt, s.RecordedAt,
		)
	}
	if _, err := r.pool.Exec(ctx, b.String(), args...); err != nil {
		return fmt.Errorf("insert snapshots: %w", err)
	}
	return nil
}

// GetAtTime returns the most recent snapshot for a symbol recorded at or
// before the given timestamp.
func (r *Repository) GetAtTime(ctx context.Context, symbol string, timestamp time.Time) (*StockSnapshot, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT id, symbol, company_name, exchange, currency,
		       financials, sentiment, leadership, type_sentiment,
		       evaluated_at, recorded_at
		FROM stock_snapshots
		WHERE upper(symbol) = upper($1) AND recorded_at <= $2
		ORDER BY recorded_at DESC
		LIMIT 1
	`, symbol, timestamp)
	s, err := scanSnapshotRow(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return s, nil
}

// GetHistory returns paginated snapshots for a symbol, ordered by
// recorded_at descending. Cursor-based pagination via page_token
// (the recorded_at of the last returned row, as RFC3339).
func (r *Repository) GetHistory(ctx context.Context, symbol string, afterRecordedAt string, pageSize int) ([]StockSnapshot, error) {
	var args []any
	query := `
		SELECT id, symbol, company_name, exchange, currency,
		       financials, sentiment, leadership, type_sentiment,
		       evaluated_at, recorded_at
		FROM stock_snapshots
		WHERE upper(symbol) = upper($1)`
	args = append(args, symbol)

	if afterRecordedAt != "" {
		t, err := time.Parse(time.RFC3339, afterRecordedAt)
		if err != nil {
			return nil, fmt.Errorf("parse page_token timestamp: %w", err)
		}
		query += fmt.Sprintf(` AND recorded_at < $%d`, len(args)+1)
		args = append(args, t)
	}

	query += ` ORDER BY recorded_at DESC`
	query += fmt.Sprintf(` LIMIT $%d`, len(args)+1)
	args = append(args, pageSize)

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query history: %w", err)
	}
	defer rows.Close()

	var out []StockSnapshot
	for rows.Next() {
		s, err := scanSnapshotRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

// HistoryCount returns the total number of snapshots for a symbol.
func (r *Repository) HistoryCount(ctx context.Context, symbol string) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM stock_snapshots WHERE upper(symbol) = upper($1)`, symbol,
	).Scan(&n)
	return n, err
}

// ListLatest returns the most recent snapshot per symbol, ordered by
// symbol ascending with cursor-based pagination.
func (r *Repository) ListLatest(ctx context.Context, afterSymbol string, pageSize int) ([]StockSnapshot, error) {
	query := `
		SELECT DISTINCT ON (upper(symbol))
		       id, symbol, company_name, exchange, currency,
		       financials, sentiment, leadership, type_sentiment,
		       evaluated_at, recorded_at
		FROM stock_snapshots`
	var args []any
	if afterSymbol != "" {
		query += ` WHERE upper(symbol) > upper($1)`
		args = append(args, afterSymbol)
	}
	query += ` ORDER BY upper(symbol) ASC, recorded_at DESC`
	query += fmt.Sprintf(` LIMIT $%d`, len(args)+1)
	args = append(args, pageSize)

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list latest: %w", err)
	}
	defer rows.Close()

	var out []StockSnapshot
	for rows.Next() {
		s, err := scanSnapshotRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

// LatestSymbolCount returns the number of distinct symbols with at least
// one snapshot.
func (r *Repository) LatestSymbolCount(ctx context.Context) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx,
		`SELECT count(DISTINCT upper(symbol)) FROM stock_snapshots`,
	).Scan(&n)
	return n, err
}

// TrackedByExchange returns all distinct symbols grouped by exchange.
// AllTrackedSymbols returns all distinct symbols that have snapshots.
func (r *Repository) AllTrackedSymbols(ctx context.Context) ([]string, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT symbol FROM stock_snapshots GROUP BY symbol`,
	)
	if err != nil {
		return nil, fmt.Errorf("query tracked symbols: %w", err)
	}
	defer rows.Close()
	var symbols []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		symbols = append(symbols, s)
	}
	return symbols, rows.Err()
}

// DeleteByExchange deletes all snapshots for the given exchange.
func (r *Repository) DeleteByExchange(ctx context.Context, exchange string) (int64, error) {
	n, err := r.pool.Exec(ctx, `DELETE FROM stock_snapshots WHERE upper(exchange) = upper($1)`, exchange)
	if err != nil {
		return 0, fmt.Errorf("delete by exchange: %w", err)
	}
	return n.RowsAffected(), nil
}

// RankStocks returns the latest snapshot per symbol for a given exchange,
// ranked by the provided score dimension (desc), then filtered to top N.
type ByScore string

const (
	ByFinancials   ByScore = "financials"
	BySentiment    ByScore = "sentiment"
	ByLeadership   ByScore = "leadership"
	ByTypeSentiment ByScore = "type_sentiment"
)

// RankStocksResults is the set of latest snapshots ranked by a score dimension.
type RankStocksResults struct {
	Snapshots []db.StockSnapshot
	TotalCount int
}

func (r *Repository) RankStocks(ctx context.Context, exchange string, scoreBy ByScore, pageSize int, pageToken string) (*RankStocksResults, error) {
	scoreCol := ""
	switch scoreBy {
	case "":
		scoreCol = "financials"
	default:
		scoreCol = string(scoreBy)
	}

	query := `SELECT DISTINCT ON (upper(symbol))
		id, symbol, company_name, exchange, currency,
		financials, sentiment, leadership, type_sentiment, evaluated_at, recorded_at
		FROM stock_snapshots`
	var args []any
	if exchange != "" {
		query += ` WHERE upper(exchange) = upper($1)`
		args = append(args, exchange)
	}

	qs := fmt.Sprintf(` ORDER BY upper(symbol) ASC, %s DESC NULLS LAST`, scoreCol)
	query += qs
	query += fmt.Sprintf(` LIMIT $%d`, len(args)+1)
	args = append(args, pageSize)

	if pageToken != "" {
		query += ` AND upper(symbol) > upper($` + fmt.Sprintf("%d", len(args)+1) + `)`
		args = append(args, pageToken)
	}

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("rank stocks: %w", err)
	}
	defer rows.Close()

	var snapshots []db.StockSnapshot
	for rows.Next() {
		s, err := scanSnapshotRow(rows)
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, *s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rank stocks: %w", err)
	}

	countQuery := `SELECT count(DISTINCT upper(symbol)) FROM stock_snapshots`
	countArgs := []any{}
	if exchange != "" {
		countQuery += ` WHERE upper(exchange) = upper($1)`
		countArgs = append(countArgs, exchange)
	}
	var totalCount int
	err = r.pool.QueryRow(ctx, countQuery, countArgs...).Scan(&totalCount)
	if err != nil {
		return nil, fmt.Errorf("rank stocks count: %w", err)
	}

	return &RankStocksResults{
		Snapshots:  snapshots,
		TotalCount: totalCount,
	}, nil
}

// DeleteBySymbols deletes all snapshots for the given symbols.
func (r *Repository) DeleteBySymbols(ctx context.Context, symbols []string) (int64, error) {
	if len(symbols) == 0 {
		return 0, nil
	}
	n, err := r.pool.Exec(ctx,
		`DELETE FROM stock_snapshots WHERE upper(symbol) = ANY(SELECT upper(unnest($1::text[])))`, symbols,
	)
	if err != nil {
		return 0, fmt.Errorf("delete by symbols: %w", err)
	}
	return n.RowsAffected(), nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanSnapshotRow(row rowScanner) (*StockSnapshot, error) {
	var s StockSnapshot
	err := row.Scan(
		&s.ID, &s.Symbol, &s.CompanyName, &s.Exchange, &s.Currency,
		&s.Financials, &s.Sentiment, &s.Leadership, &s.TypeSentiment,
		&s.EvaluatedAt, &s.RecordedAt,
	)
	if err != nil {
		return nil, err
	}
	return &s, nil
}
