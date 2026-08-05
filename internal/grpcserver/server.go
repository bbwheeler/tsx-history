// Package grpcserver implements the tsx.v1.HistoryService gRPC API on
// top of the Postgres-backed repository.
package grpcserver

import (
	"context"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/example/tsx-history/internal/db"

	tsxv1 "github.com/example/tsx-history/gen/tsx/v1"
)

const (
	defaultPageSize = 50
	maxPageSize     = 500
)

type Server struct {
    tsxv1.UnimplementedHistoryServiceServer
    repo *db.Repository
    log  *slog.Logger
    maxResults int
}

func New(repo *db.Repository, log *slog.Logger) *Server {
	return &Server{repo: repo, log: log}
}

func (s *Server) GetStockAtTime(ctx context.Context, req *tsxv1.GetStockAtTimeRequest) (*tsxv1.GetStockAtTimeResponse, error) {
	if req.GetSymbol() == "" {
		return nil, status.Error(codes.InvalidArgument, "symbol is required")
	}
	if req.GetTimestamp() == nil {
		return nil, status.Error(codes.InvalidArgument, "timestamp is required")
	}
	ts := req.GetTimestamp().AsTime()
	if ts.IsZero() {
		return nil, status.Error(codes.InvalidArgument, "timestamp is required")
	}
	snap, err := s.repo.GetAtTime(ctx, req.GetSymbol(), ts)
	if err != nil {
		if err == db.ErrNotFound {
			return nil, status.Errorf(codes.NotFound, "no snapshot found for symbol %q at or before the given time", req.GetSymbol())
		}
		s.log.Error("GetStockAtTime failed", "symbol", req.GetSymbol(), "error", err)
		return nil, status.Error(codes.Internal, "internal error")
	}
	return &tsxv1.GetStockAtTimeResponse{Snapshot: toProto(snap)}, nil
}

func (s *Server) GetStockHistory(ctx context.Context, req *tsxv1.GetStockHistoryRequest) (*tsxv1.GetStockHistoryResponse, error) {
	if req.GetSymbol() == "" {
		return nil, status.Error(codes.InvalidArgument, "symbol is required")
	}
	pageSize := int(req.GetPageSize())
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}
	snaps, err := s.repo.GetHistory(ctx, req.GetSymbol(), req.GetPageToken(), pageSize)
	if err != nil {
		s.log.Error("GetStockHistory failed", "symbol", req.GetSymbol(), "error", err)
		return nil, status.Error(codes.Internal, "internal error")
	}
	total, err := s.repo.HistoryCount(ctx, req.GetSymbol())
	if err != nil {
		s.log.Error("HistoryCount failed", "symbol", req.GetSymbol(), "error", err)
		return nil, status.Error(codes.Internal, "internal error")
	}
	resp := &tsxv1.GetStockHistoryResponse{
		Snapshots:  make([]*tsxv1.StockSnapshot, 0, len(snaps)),
		TotalCount: int32(total),
	}
	for i := range snaps {
		resp.Snapshots = append(resp.Snapshots, toProto(&snaps[i]))
	}
	if len(snaps) == pageSize {
		resp.NextPageToken = snaps[len(snaps)-1].RecordedAt.Format("2006-01-02T15:04:05Z07:00")
	}
	return resp, nil
}

func (s *Server) ListLatestStocks(ctx context.Context, req *tsxv1.ListLatestStocksRequest) (*tsxv1.ListLatestStocksResponse, error) {
	pageSize := int(req.GetPageSize())
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}
	snaps, err := s.repo.ListLatest(ctx, req.GetPageToken(), pageSize)
	if err != nil {
		s.log.Error("ListLatestStocks failed", "error", err)
		return nil, status.Error(codes.Internal, "internal error")
	}
	total, err := s.repo.LatestSymbolCount(ctx)
	if err != nil {
		s.log.Error("LatestSymbolCount failed", "error", err)
		return nil, status.Error(codes.Internal, "internal error")
	}
	resp := &tsxv1.ListLatestStocksResponse{
		Snapshots:  make([]*tsxv1.StockSnapshot, 0, len(snaps)),
		TotalCount: int32(total),
	}
	for i := range snaps {
		resp.Snapshots = append(resp.Snapshots, toProto(&snaps[i]))
	}
	if len(snaps) == pageSize {
		resp.NextPageToken = snaps[len(snaps)-1].Symbol
	}
	return resp, nil
}

func toProto(s *db.StockSnapshot) *tsxv1.StockSnapshot {
	out := &tsxv1.StockSnapshot{
		Symbol:      s.Symbol,
		CompanyName: s.CompanyName,
		Exchange:    s.Exchange,
		Currency:    s.Currency,
	}
	if s.Financials != nil {
		out.Financials = *s.Financials
	}
	if s.Sentiment != nil {
		out.Sentiment = *s.Sentiment
	}
	if s.Leadership != nil {
		out.Leadership = *s.Leadership
	}
	if s.TypeSentiment != nil {
		out.TypeSentiment = *s.TypeSentiment
	}
	if s.EvaluatedAt != nil {
		out.EvaluatedAt = timestamppb.New(*s.EvaluatedAt)
	}
	out.RecordedAt = timestamppb.New(s.RecordedAt)
	return out
}
