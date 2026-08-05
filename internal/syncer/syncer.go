// Package syncer runs a background loop that keeps stock history
// snapshots up to date by fetching data from the tracker and
// evaluator services.
package syncer

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/example/tsx-history/internal/config"
	"github.com/example/tsx-history/internal/db"

	tsxtracker "github.com/example/tsx-tracker/gen/tsx/v1"
	tsxevaluator "github.com/example/tsx-evaluator/gen/tsx/v1"
)

// CompanyService is the subset of the tracker's CompanyServiceClient
// that the syncer needs.
type CompanyService interface {
	ListCompanies(ctx context.Context, in *tsxtracker.ListCompaniesRequest, opts ...any) (*tsxtracker.ListCompaniesResponse, error)
}

// EvaluatorService is the subset of the evaluator's EvaluatorServiceClient
// that the syncer needs.
type EvaluatorService interface {
	ListScoredStocks(ctx context.Context, in *tsxevaluator.ListScoredStocksRequest, opts ...any) (*tsxevaluator.ListScoredStocksResponse, error)
}

// ClientFactory creates gRPC clients for the upstream services.
// It returns the clients and a cleanup function that should be called
// when the clients are no longer needed.
type ClientFactory func(cfg *config.Config) (CompanyService, EvaluatorService, func(), error)

type Syncer struct {
	cfg     *config.Config
	repo    *db.Repository
	factory ClientFactory
	log     *slog.Logger
}

func New(cfg *config.Config, repo *db.Repository, factory ClientFactory, log *slog.Logger) *Syncer {
	return &Syncer{cfg: cfg, repo: repo, factory: factory, log: log}
}

// Run blocks, performing an immediate sync and then repeating every
// cfg.SyncInterval, until ctx is cancelled.
func (s *Syncer) Run(ctx context.Context) {
	s.tick(ctx)
	ticker := time.NewTicker(s.cfg.SyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.tick(ctx)
		}
	}
}

func (s *Syncer) tick(ctx context.Context) {
	s.log.Info("sync cycle starting")

	trackerClient, evaluatorClient, cleanup, err := s.factory(s.cfg)
	if err != nil {
		s.log.Error("connect to upstream services failed", "error", err)
		return
	}
	if cleanup != nil {
		defer cleanup()
	}

	// Phase 1: Fetch all companies from tracker.
	companies, err := s.fetchAllCompanies(ctx, trackerClient)
	if err != nil {
		s.log.Error("fetch companies failed", "error", err)
		return
	}
	s.log.Info("fetched companies from tracker", "count", len(companies))

	// Phase 2: Fetch all scores from evaluator.
	scores, err := s.fetchAllScores(ctx, evaluatorClient)
	if err != nil {
		s.log.Error("fetch scores failed", "error", err)
		return
	}
	s.log.Info("fetched scores from evaluator", "count", len(scores))

	// Phase 3: Build and insert snapshots.
	now := time.Now().UTC()
	snapshots := s.buildSnapshots(companies, scores, now)
	if len(snapshots) > 0 {
		if err := s.repo.InsertSnapshots(ctx, snapshots); err != nil {
			s.log.Error("insert snapshots failed", "error", err)
			return
		}
		s.log.Info("inserted snapshots", "count", len(snapshots))
	}

	// Phase 4: Prune symbols that no longer exist in tracker.
	if err := s.pruneDelisted(ctx, companies); err != nil {
		s.log.Error("prune delisted failed", "error", err)
		return
	}

	s.log.Info("sync cycle complete")
}

type companyInfo struct {
	Symbol   string
	Name     string
	Exchange string
	Currency string
}

func (s *Syncer) fetchAllCompanies(ctx context.Context, client CompanyService) (map[string]*companyInfo, error) {
	result := make(map[string]*companyInfo)
	var pageToken string
	for {
		resp, err := client.ListCompanies(ctx, &tsxtracker.ListCompaniesRequest{
			PageSize:  500,
			PageToken: pageToken,
		})
		if err != nil {
			return nil, err
		}
		for _, c := range resp.Companies {
			result[c.Symbol] = &companyInfo{
				Symbol:   c.Symbol,
				Name:     c.Name,
				Exchange: c.Exchange,
				Currency: c.Currency,
			}
		}
		if resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}
	return result, nil
}

type scoreInfo struct {
	Financials    float64
	Sentiment     float64
	Leadership    float64
	TypeSentiment float64
	EvaluatedAt   time.Time
}

func (s *Syncer) fetchAllScores(ctx context.Context, client EvaluatorService) (map[string]*scoreInfo, error) {
	result := make(map[string]*scoreInfo)
	var pageToken string
	for {
		resp, err := client.ListScoredStocks(ctx, &tsxevaluator.ListScoredStocksRequest{
			PageSize:  500,
			PageToken: pageToken,
		})
		if err != nil {
			return nil, err
		}
		for _, sc := range resp.Scores {
			info := &scoreInfo{
				Financials:    sc.Financials,
				Sentiment:     sc.Sentiment,
				Leadership:    sc.Leadership,
				TypeSentiment: sc.TypeSentiment,
			}
			if sc.EvaluatedAt != nil {
				info.EvaluatedAt = sc.EvaluatedAt.AsTime()
			}
			result[sc.Symbol] = info
		}
		if resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}
	return result, nil
}

func (s *Syncer) buildSnapshots(companies map[string]*companyInfo, scores map[string]*scoreInfo, now time.Time) []db.StockSnapshot {
	out := make([]db.StockSnapshot, 0, len(companies))
	for sym, co := range companies {
		snap := db.StockSnapshot{
			Symbol:      co.Symbol,
			CompanyName: co.Name,
			Exchange:    co.Exchange,
			Currency:    co.Currency,
			RecordedAt:  now,
		}
		if sc, ok := scores[sym]; ok {
			snap.Financials = &sc.Financials
			snap.Sentiment = &sc.Sentiment
			snap.Leadership = &sc.Leadership
			snap.TypeSentiment = &sc.TypeSentiment
			if !sc.EvaluatedAt.IsZero() {
				snap.EvaluatedAt = &sc.EvaluatedAt
			}
		}
		out = append(out, snap)
	}
	return out
}

func (s *Syncer) pruneDelisted(ctx context.Context, currentCompanies map[string]*companyInfo) error {
	tracked, err := s.repo.AllTrackedSymbols(ctx)
	if err != nil {
		return err
	}
	current := make(map[string]struct{}, len(currentCompanies))
	for sym := range currentCompanies {
		current[strings.ToUpper(sym)] = struct{}{}
	}
	var toDelete []string
	for _, sym := range tracked {
		if _, ok := current[strings.ToUpper(sym)]; !ok {
			toDelete = append(toDelete, sym)
		}
	}
	if len(toDelete) == 0 {
		return nil
	}
	deletedCount, err := s.repo.DeleteBySymbols(ctx, toDelete)
	if err != nil {
		return err
	}
	s.log.Info("pruned delisted symbols", "count", deletedCount)
	return nil
}

// NewGRPCClientFactory returns a ClientFactory that creates real gRPC
// connections to the tracker and evaluator services.
func NewGRPCClientFactory() ClientFactory {
	return func(cfg *config.Config) (CompanyService, EvaluatorService, func(), error) {
		trackerConn, err := newGRPCConn(cfg.TrackerAddr)
		if err != nil {
			return nil, nil, nil, err
		}
		evaluatorConn, err := newGRPCConn(cfg.EvaluatorAddr)
		if err != nil {
			trackerConn.Close()
			return nil, nil, nil, err
		}
		cleanup := func() {
			trackerConn.Close()
			evaluatorConn.Close()
		}
		cs := &grpcClientSet{
			tracker:   tsxtracker.NewCompanyServiceClient(trackerConn),
			evaluator: tsxevaluator.NewEvaluatorServiceClient(evaluatorConn),
		}
		return cs, cs, cleanup, nil
	}
}

type grpcClientSet struct {
	tracker   tsxtracker.CompanyServiceClient
	evaluator tsxevaluator.EvaluatorServiceClient
}

func (g *grpcClientSet) ListCompanies(ctx context.Context, in *tsxtracker.ListCompaniesRequest, opts ...any) (*tsxtracker.ListCompaniesResponse, error) {
	return g.tracker.ListCompanies(ctx, in)
}

func (g *grpcClientSet) ListScoredStocks(ctx context.Context, in *tsxevaluator.ListScoredStocksRequest, opts ...any) (*tsxevaluator.ListScoredStocksResponse, error) {
	return g.evaluator.ListScoredStocks(ctx, in)
}
