// Package mongo owns the MongoDB connection lifecycle. Repositories in each
// bounded context take a *Client (or a Collection) from here rather than
// opening their own connections, so there is a single pool per process.
package mongo

import (
	"context"
	"fmt"
	"time"

	mongodriver "go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"GoBank/internal/shared/config"
)

// Client is the MongoDB handle shared by every module. It exposes the driver
// client and the configured database, mirroring the postgres.Pool wrapper.
type Client struct {
	client   *mongodriver.Client
	database *mongodriver.Database
}

// NewClient opens a MongoDB client, verifies the deployment is reachable, and
// binds the configured database. Like postgres.NewPool it fails fast: a service
// that starts without its database only fails later, on the first request.
func NewClient(ctx context.Context, cfg config.MongoConfig) (*Client, error) {
	opts := options.Client().ApplyURI(cfg.URI)
	// Legacy collections use ObjectId for _id while domain IDs are strings.
	// Decode those IDs as their hexadecimal representation across repositories.
	opts.SetBSONOptions(&options.BSONOptions{ObjectIDAsHexString: true})
	if cfg.MaxPoolSize > 0 {
		opts.SetMaxPoolSize(cfg.MaxPoolSize)
	}
	if cfg.MinPoolSize > 0 {
		opts.SetMinPoolSize(cfg.MinPoolSize)
	}
	if cfg.ConnectTimeout > 0 {
		opts.SetConnectTimeout(cfg.ConnectTimeout)
	}
	if cfg.ServerSelectionTimeout > 0 {
		opts.SetServerSelectionTimeout(cfg.ServerSelectionTimeout)
	}

	client, err := mongodriver.Connect(opts)
	if err != nil {
		return nil, fmt.Errorf("create mongo client: %w", err)
	}

	c := &Client{
		client:   client,
		database: client.Database(cfg.Database),
	}

	// Ping issues a real round-trip; Connect alone does not prove the server is
	// reachable. Server selection is bounded by the client options, and the
	// context bounds the whole probe.
	timeout := cfg.ConnectTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	pingCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := c.Ping(pingCtx); err != nil {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer closeCancel()
		_ = c.close(closeCtx)
		return nil, fmt.Errorf("connect mongo: %w", err)
	}

	return c, nil
}

// Driver returns the underlying driver client for operations that need the
// full API (sessions, transactions, change streams).
func (c *Client) Driver() *mongodriver.Client {
	return c.client
}

// Database returns the configured database handle.
func (c *Client) Database() *mongodriver.Database {
	return c.database
}

// Collection returns a collection from the configured database.
func (c *Client) Collection(name string) *mongodriver.Collection {
	return c.database.Collection(name)
}

// Ping verifies connectivity for the health endpoint.
func (c *Client) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if err := c.client.Ping(ctx, nil); err != nil {
		return fmt.Errorf("ping: %w", err)
	}
	return nil
}

// Close releases the connection pool. The context bounds how long the driver
// waits for in-flight operations to return their connections.
func (c *Client) Close(ctx context.Context) error {
	if err := c.close(ctx); err != nil {
		return fmt.Errorf("disconnect mongo: %w", err)
	}
	return nil
}

func (c *Client) close(ctx context.Context) error {
	if c.client == nil {
		return nil
	}
	return c.client.Disconnect(ctx)
}
