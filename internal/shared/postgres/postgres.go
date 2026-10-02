package postgres

import (
	"GoBank/internal/shared/config"
	"context"
	"database/sql"
	"fmt"
	"time"
)

type DB struct {
	Writer *sql.DB
	Reader *sql.DB
}

func openPool(ctx context.Context, cfg config.PostgresConfig, dsn string) (*sql.DB, error) {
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

func (d *DB) Close() error {
	if err := d.Writer.Close(); err != nil {
		return err
	}
	return d.Reader.Close()
}

func NewDB(ctx context.Context, cfg config.PostgresConfig) (*DB, error) {
	writer, err := openPool(ctx, cfg, cfg.WriteDSN())
	if err != nil {
		return nil, fmt.Errorf("Failed to connect right database: %w", err)
	}

	reader, err := openPool(ctx, cfg, cfg.ReadDSN())
	if err != nil {
		writer.Close()
		return nil, fmt.Errorf("Failed to connect read database: %w", err)
	}

	return &DB{
		Writer: writer,
		Reader: reader,
	}, nil
}
