CREATE TABLE IF NOT EXISTS stock_snapshots (
    id              BIGSERIAL PRIMARY KEY,
    symbol          TEXT NOT NULL,
    company_name    TEXT NOT NULL,
    exchange        TEXT NOT NULL DEFAULT 'TSX',
    currency        TEXT NOT NULL DEFAULT 'CAD',
    financials      DOUBLE PRECISION,
    sentiment       DOUBLE PRECISION,
    leadership      DOUBLE PRECISION,
    type_sentiment  DOUBLE PRECISION,
    evaluated_at    TIMESTAMPTZ,
    recorded_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_stock_snapshots_symbol ON stock_snapshots (symbol);
CREATE INDEX IF NOT EXISTS idx_stock_snapshots_symbol_recorded_at ON stock_snapshots (symbol, recorded_at DESC);
