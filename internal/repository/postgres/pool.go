package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Pools struct {
	Primary *pgxpool.Pool
	Replica *pgxpool.Pool
}

func NewPools(ctx context.Context, primaryDSN, replicaDSN string, minConns, maxConns int32) (*Pools, error) {
	primary, err := newPool(ctx, primaryDSN, minConns, maxConns)
	if err != nil {
		return nil, err
	}
	replica, err := newPool(ctx, replicaDSN, minConns, maxConns)
	if err != nil {
		primary.Close()
		return nil, err
	}
	return &Pools{Primary: primary, Replica: replica}, nil
}

func newPool(ctx context.Context, dsn string, minConns, maxConns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.MinConns = minConns
	cfg.MaxConns = maxConns
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute
	// Simple protocol mode is PgBouncer transaction-pooling friendly
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func (p *Pools) Close() {
	if p.Primary != nil {
		p.Primary.Close()
	}
	if p.Replica != nil && p.Replica != p.Primary {
		p.Replica.Close()
	}
}
