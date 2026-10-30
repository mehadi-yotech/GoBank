// Package postgres owns PostgreSQL connection lifecycle. The sqlc-generated
// queries target pgx/v5, so the pool — not database/sql — is the primary
// handle; database/sql pools remain for reporting queries.
package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"GoBank/internal/modules/stripe_account/infrastructure/postgres/sqlc"
	"GoBank/internal/shared/config"
)

// Pool is the primary read/write handle used by the generated queries. The
// compile-time assertions below prove it satisfies sqlc.DBTX, so signature
// drift between pgx and the generated code fails the build.
type Pool struct {
	Writer *pgxpool.Pool
	Reader *pgxpool.Pool
}

var (
	_ sqlc.DBTX = (*pgxpool.Pool)(nil)
	_ sqlc.DBTX = (pgx.Tx)(nil)
)

// Queries returns the generated query set bound to the writer pool.
func (p *Pool) Queries() *sqlc.Queries {
	return sqlc.New(p.Writer)
}

// ReaderQueries returns the generated query set bound to the reader pool, for
// read-only paths.
func (p *Pool) ReaderQueries() *sqlc.Queries {
	return sqlc.New(p.Reader)
}

// WithTx builds a query set bound to a transaction. Nested calls reuse the
// existing tx so transactional composition stays safe.
func (p *Pool) WithTx(tx pgx.Tx) *sqlc.Queries {
	return sqlc.New(tx)
}

// Ping verifies both pools are reachable.
func (p *Pool) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if err := p.Writer.Ping(ctx); err != nil {
		return fmt.Errorf("writer pool: %w", err)
	}
	if err := p.Reader.Ping(ctx); err != nil {
		return fmt.Errorf("reader pool: %w", err)
	}
	return nil
}

// InTx runs fn inside a transaction, rolling back on error or panic; a panic
// would otherwise commit partial writes.
func (p *Pool) InTx(ctx context.Context, fn func(pgx.Tx) error) (err error) {
	tx, err := p.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}

	defer func() {
		if rec := recover(); rec != nil {
			_ = tx.Rollback(context.WithoutCancel(ctx))
			panic(rec)
		}
		if err != nil {
			// WithoutCancel so the rollback still runs when the request context
			// is already cancelled, which is the common case on timeouts.
			if rbErr := tx.Rollback(context.WithoutCancel(ctx)); rbErr != nil &&
				!isTxClosed(rbErr) {
				err = fmt.Errorf("%w (rollback failed: %v)", err, rbErr)
			}
		}
	}()

	if err = fn(tx); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func isTxClosed(err error) bool {
	return err != nil && (err == pgx.ErrTxClosed ||
		err.Error() == "tx is closed")
}

// Close releases both pools, closing a shared writer/reader exactly once.
func (p *Pool) Close() error {
	if p.Writer != nil {
		p.Writer.Close()
	}
	if p.Reader != nil && p.Reader != p.Writer {
		p.Reader.Close()
	}
	return nil
}

// NewPool opens pgx pools for the configured read and write endpoints.
// Identical DSNs share a single pool.
func NewPool(ctx context.Context, cfg config.PostgresConfig) (*Pool, error) {
	writerCfg, err := pgxpool.ParseConfig(cfg.WriteDSN())
	if err != nil {
		return nil, fmt.Errorf("parse write dsn: %w", err)
	}
	applyPoolLimits(writerCfg, cfg)

	writer, err := pgxpool.NewWithConfig(ctx, writerCfg)
	if err != nil {
		return nil, fmt.Errorf("create writer pool: %w", err)
	}

	reader := writer
	if cfg.ReadDSN() != cfg.WriteDSN() {
		readerCfg, err := pgxpool.ParseConfig(cfg.ReadDSN())
		if err != nil {
			writer.Close()
			return nil, fmt.Errorf("parse read dsn: %w", err)
		}
		applyPoolLimits(readerCfg, cfg)

		reader, err = pgxpool.NewWithConfig(ctx, readerCfg)
		if err != nil {
			writer.Close()
			return nil, fmt.Errorf("create reader pool: %w", err)
		}
	}

	pool := &Pool{Writer: writer, Reader: reader}

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, err
	}

	return pool, nil
}

func applyPoolLimits(cfg *pgxpool.Config, pg config.PostgresConfig) {
	if pg.MaxOpenConns > 0 {
		cfg.MaxConns = int32(pg.MaxOpenConns)
	}
	if pg.MaxIdleConns > 0 {
		cfg.MinConns = int32(pg.MaxIdleConns)
	}
	if pg.MaxIdleTime > 0 {
		cfg.MaxConnIdleTime = pg.MaxIdleTime
	}
	cfg.MaxConnLifetime = time.Hour
}

// Stats exposes pool metrics for a health endpoint.
func (p *Pool) Stats() *pgxpool.Stat {
	return p.Writer.Stat()
}

// DB is the legacy database/sql pair, retained for reporting queries that were
// not regenerated with sqlc.
type DB struct {
	Writer *sql.DB
	Reader *sql.DB
}

func openSQLPool(ctx context.Context, cfg config.PostgresConfig, dsn string) (*sql.DB, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}

	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetConnMaxIdleTime(cfg.MaxIdleTime)

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, err
	}

	return db, nil
}

// NewDB opens the legacy database/sql pools.
func NewDB(ctx context.Context, cfg config.PostgresConfig) (*DB, error) {
	writer, err := openSQLPool(ctx, cfg, cfg.WriteDSN())
	if err != nil {
		return nil, fmt.Errorf("failed to connect read/write database: %w", err)
	}

	reader, err := openSQLPool(ctx, cfg, cfg.ReadDSN())
	if err != nil {
		writer.Close()
		return nil, fmt.Errorf("failed to connect read database: %w", err)
	}

	return &DB{Writer: writer, Reader: reader}, nil
}

// Close releases the legacy pools.
func (d *DB) Close() error {
	if err := d.Writer.Close(); err != nil {
		return err
	}
	return d.Reader.Close()
}
