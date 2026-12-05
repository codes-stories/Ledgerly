package database

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/your-github-username/ledgerly/internal/config"
)

func NewPool(ctx context.Context, c config.Config) (*pgxpool.Pool, error) {
	pc, e := pgxpool.ParseConfig(c.DatabaseURL)
	if e != nil {
		return nil, fmt.Errorf("parse database URL: %w", e)
	}
	pc.MaxConns = c.DBMaxConns
	pc.MinConns = c.DBMinConns
	pc.MaxConnLifetime = c.DBMaxConnLifetime
	pc.HealthCheckPeriod = time.Minute
	cc, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	p, e := pgxpool.NewWithConfig(cc, pc)
	if e != nil {
		return nil, fmt.Errorf("create pool: %w", e)
	}
	if e = p.Ping(cc); e != nil {
		p.Close()
		return nil, fmt.Errorf("ping postgres: %w", e)
	}
	return p, nil
}
