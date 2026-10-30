package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type PostgresConfig struct {
	Host         string
	Database     string
	User         string
	Password     string
	ReadPort     int
	WritePort    int
	MaxOpenConns int
	MaxIdleConns int
	MaxIdleTime  time.Duration
}

func (p PostgresConfig) WriteDSN() string {
	return fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable",
		p.User, p.Password, p.Host, p.WritePort, p.Database)
}

func (p PostgresConfig) ReadDSN() string {
	return fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable",
		p.User, p.Password, p.Host, p.ReadPort, p.Database)
}

// MongoConfig holds the MongoDB connection settings. URI carries credentials,
// replica-set members and options, so a single value covers both a local
// container and a hosted cluster.
type MongoConfig struct {
	URI                    string
	Database               string
	ConnectTimeout         time.Duration
	ServerSelectionTimeout time.Duration
	MaxPoolSize            uint64
	MinPoolSize            uint64
}

// CDNConfig holds CDN endpoints for resolving document and media URLs.
type CDNConfig struct {
	PrivateImagePath string
	PublicImagePath  string
	ImageServer      string
}

func (c CDNConfig) DefaultCDNURL() string {
	if c.PrivateImagePath == "" || c.ImageServer == "" {
		return ""
	}
	return strings.TrimRight(c.PrivateImagePath, "/") + "/" + strings.Trim(c.ImageServer, "/") + "/"
}

func (c CDNConfig) FallbackCDNURL() string {
	if c.PublicImagePath == "" || c.ImageServer == "" {
		return ""
	}
	return strings.TrimRight(c.PublicImagePath, "/") + "/" + strings.Trim(c.ImageServer, "/") + "/"
}

// StripeConfig holds everything needed to talk to the Stripe Connect API.
type StripeConfig struct {
	// SecretKey is STRIPE_SECRET_KEY, used when Environment is "production".
	SecretKey string
	// TreasuryKey is TREASURY_SK, used for every other environment.
	TreasuryKey string
	// PublishableKey is STRIPE_PUBLISH_KEY, used when Environment is "production".
	PublishableKey string
	// TreasuryPublishKey is TREASURY_PK, used for every other environment.
	TreasuryPublishKey string
	// APIVersion is the Stripe-Version header sent with v2 account calls.
	APIVersion string
	// CloseAPIVersion is used for POST v2/core/accounts/{id}/close, pinned to a
	// newer preview version than the create call.
	CloseAPIVersion string
	// WebhookSecret verifies the Stripe-Signature header on incoming webhooks.
	WebhookSecret string
	// BaseURL is overridable so tests can point at an httptest server.
	BaseURL string
}

// Secret returns the secret key for the given environment.
func (s StripeConfig) Secret(environment string) string {
	if environment == "production" {
		return s.SecretKey
	}
	return s.TreasuryKey
}

// Publishable returns the publishable key for the given environment.
func (s StripeConfig) Publishable(environment string) string {
	if environment == "production" {
		return s.PublishableKey
	}
	return s.TreasuryPublishKey
}

type RedisConfig struct {
	Hosts        []string
	Port         int
	Password     string
	PoolSize     int
	MinIdleConns int
}

func (r RedisConfig) Addrs() []string {
	addrs := make([]string, 0, len(r.Hosts))
	for _, host := range r.Hosts {
		if host != "" {
			addrs = append(addrs, fmt.Sprintf("%s:%d", host, r.Port))
		}
	}
	return addrs
}

type RabbitMQConfig struct {
	Hosts    []string
	Port     int
	User     string
	Password string
}

func (r RabbitMQConfig) RabbitAddr() []string {
	uris := make([]string, 0, len(r.Hosts))
	for _, host := range r.Hosts {
		if host == "" {
			continue
		}
		uris = append(uris, fmt.Sprintf("amqp://%s:%s@%s:%d/", r.User, r.Password, host, r.Port))
	}
	return uris
}

// AppConfig holds process-level settings.
type AppConfig struct {
	Port int
	// Env is the deployment environment: development, staging or production.
	Env string
	// Environment is the raw ENVIRONMENT variable. It selects which Stripe
	// keys are used and must not be confused with Env.
	Environment string
}

type Config struct {
	App      AppConfig
	Postgres PostgresConfig
	Mongo    MongoConfig
	CDN      CDNConfig
	RabbitMQ RabbitMQConfig
	Redis    RedisConfig
	Stripe   StripeConfig
	// CryptoSecret is the CryptoJS passphrase used for field-level encryption.
	// It must match CRYPTOJS_SECRET in the Node app or existing `dob` and bank
	// values migrated from MongoDB cannot be decrypted.
	CryptoSecret string
	// JWTSecret verifies Authorization: Bearer tokens.
	JWTSecret string
}

func GetEnv(key, fallback string) string {
	if value, exists := os.LookupEnv(key); exists && value != "" {
		return value
	}
	return fallback
}

func GetEnvAsInt(key string, fallback int) int {
	valueStr := GetEnv(key, "")
	if value, err := strconv.Atoi(valueStr); err == nil {
		return value
	}
	return fallback
}

func GetEnvAsDuration(key string, fallback time.Duration) time.Duration {
	valueStr := GetEnv(key, "")
	if value, err := time.ParseDuration(valueStr); err == nil {
		return value
	}
	return fallback
}

func GetEnvAsUint64(key string, fallback uint64) uint64 {
	valueStr := GetEnv(key, "")
	value, err := strconv.ParseUint(valueStr, 10, 64)
	if err != nil {
		return fallback
	}
	return value
}

func (c *Config) CfgValidate() error {
	if c.App.Port <= 0 || c.App.Port > 65535 {
		return fmt.Errorf("APP_PORT must be between 1 and 65535, got %d", c.App.Port)
	}
	if c.Postgres.Host == "" {
		return fmt.Errorf("Postgres host is required")
	}
	if c.Postgres.Database == "" {
		return fmt.Errorf("Postgres database is required")
	}
	if c.Mongo.URI == "" {
		return fmt.Errorf("MongoDB URI is required")
	}
	if c.Mongo.Database == "" {
		return fmt.Errorf("MongoDB database is required")
	}
	if len(c.RabbitMQ.Hosts) == 0 || c.RabbitMQ.Hosts[0] == "" {
		return fmt.Errorf("At least RabbitMQ Host 1 needs to be defined")
	}
	if len(c.Redis.Hosts) == 0 || c.Redis.Hosts[0] == "" {
		return fmt.Errorf("At least Redis Host 1 needs to be defined")
	}
	// Stripe and crypto are required because every endpoint in this slice
	// talks to Stripe, and `dob` is stored encrypted.
	if c.Stripe.Secret(c.App.Environment) == "" {
		if c.App.Environment == "production" {
			return fmt.Errorf("STRIPE_SECRET_KEY is required in production")
		}
		return fmt.Errorf("TREASURY_SK is required when ENVIRONMENT is not production")
	}
	if c.CryptoSecret == "" {
		return fmt.Errorf("CRYPTOJS_SECRET is required to decrypt stored dob/bank fields")
	}
	if c.JWTSecret == "" {
		return fmt.Errorf("JWT_SECRET_KEY is required to authenticate requests")
	}
	// Without this the service boots healthy while every inbound Stripe event
	// fails signature verification — a silent failure. Failing at boot turns it
	// into an obvious startup error.
	if c.Stripe.WebhookSecret == "" {
		return fmt.Errorf("STRIPE_WEBHOOK_SECRET is required to verify inbound Stripe webhooks")
	}
	return nil
}

func Load() (*Config, error) {
	// A malformed .env makes godotenv abandon the whole file, silently leaving
	// every variable unset; surface that as a startup error.
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("load .env: %w", err)
	}
	cfg := &Config{
		App: AppConfig{
			Port:        GetEnvAsInt("APP_PORT", 4000),
			Env:         GetEnv("APP_ENV", "development"),
			Environment: GetEnv("ENVIRONMENT", "development"),
		},

		Postgres: PostgresConfig{
			Host:         GetEnv("PG_CLUSTER_HOST", "localhost"),
			Database:     GetEnv("PG_CLUSTER_DATABASE_NAME", "postgres"),
			User:         GetEnv("PG_CLUSTER_USER_NAME", "postgres"),
			Password:     GetEnv("PG_CLUSTER_PASSWORD", "postgres"),
			WritePort:    GetEnvAsInt("PG_WRITE_PORT", 5432),
			ReadPort:     GetEnvAsInt("PG_READ_PORT", 5432),
			MaxOpenConns: GetEnvAsInt("PG_MAX_OPEN_CONNS", 25),
			MaxIdleConns: GetEnvAsInt("PG_MAX_IDLE_CONNS", 25),
			// The fallback must carry its time unit: an untyped 15 would mean
			// 15 nanoseconds, not 15 minutes.
			MaxIdleTime: GetEnvAsDuration("PG_MAX_IDLE_TIME", 15*time.Minute),
		},

		Mongo: MongoConfig{
			URI:                    GetEnv("MONGO_URI", GetEnv("MONGODB_URI", "mongodb://localhost:27017")),
			Database:               GetEnv("MONGO_DATABASE", "bankdb"),
			ConnectTimeout:         GetEnvAsDuration("MONGO_CONNECT_TIMEOUT", 10*time.Second),
			ServerSelectionTimeout: GetEnvAsDuration("MONGO_SERVER_SELECTION_TIMEOUT", 10*time.Second),
			MaxPoolSize:            GetEnvAsUint64("MONGO_MAX_POOL_SIZE", 100),
			MinPoolSize:            GetEnvAsUint64("MONGO_MIN_POOL_SIZE", 5),
		},

		CDN: CDNConfig{
			PrivateImagePath: GetEnv("PRIVATE_IMAGE_PATH", "https://cdn.yoicons.com"),
			PublicImagePath:  GetEnv("PUBLIC_IMAGE_PATH", "https://cdn.yoicons.com"),
			ImageServer:      GetEnv("IMAGE_SERVER", "prod"),
		},

		RabbitMQ: RabbitMQConfig{
			Hosts: []string{
				GetEnv("RABBITMQ_HOST_1", "localhost"),
				GetEnv("RABBITMQ_HOST_2", ""),
			},
			Port:     GetEnvAsInt("RABBITMQ_PORT", 5672),
			User:     GetEnv("RABBITMQ_USER", "guest"),
			Password: GetEnv("RABBITMQ_PASS", "guest"),
		},

		Redis: RedisConfig{
			Hosts: []string{
				GetEnv("REDIS_HOST_1", "localhost"),
				GetEnv("REDIS_HOST_2", ""),
				GetEnv("REDIS_HOST_3", ""),
			},
			Port:         GetEnvAsInt("REDIS_PORT", 6379),
			Password:     GetEnv("REDIS_PASSWORD", "guest"),
			PoolSize:     GetEnvAsInt("REDIS_POOL_SIZE", 20),
			MinIdleConns: GetEnvAsInt("REDIS_MIN_IDLE_CONNS", 5),
		},

		Stripe: StripeConfig{
			SecretKey:          GetEnv("STRIPE_SECRET_KEY", ""),
			TreasuryKey:        GetEnv("TREASURY_SK", ""),
			PublishableKey:     GetEnv("STRIPE_PUBLISH_KEY", ""),
			TreasuryPublishKey: GetEnv("TREASURY_PK", ""),
			APIVersion:         GetEnv("STRIPE_API_VERSION", "2025-12-15.preview"),
			CloseAPIVersion:    GetEnv("STRIPE_CLOSE_API_VERSION", "2026-03-25.preview"),
			WebhookSecret:      GetEnv("STRIPE_WEBHOOK_SECRET", ""),
			BaseURL:            GetEnv("STRIPE_BASE_URL", "https://api.stripe.com"),
		},

		CryptoSecret: GetEnv("CRYPTOJS_SECRET", ""),
		JWTSecret:    GetEnv("JWT_SECRET_KEY", ""),
	}

	if err := cfg.CfgValidate(); err != nil {
		return nil, fmt.Errorf("invalid config %w", err)
	}
	return cfg, nil
}
