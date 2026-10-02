package config

import (
	"fmt"
	"os"
	"strconv"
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

type Config struct {
	Postgres PostgresConfig
	RabbitMQ RabbitMQConfig
	Redis    RedisConfig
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

func (c *Config) CfgValidate() error {
	if c.Postgres.Host == "" {
		return fmt.Errorf("Postgres host is required")
	}
	if c.Postgres.Database == "" {
		return fmt.Errorf("Postgres database is required")
	}
	if len(c.RabbitMQ.Hosts) == 0 || c.RabbitMQ.Hosts[0] == "" {
		return fmt.Errorf("At least RabbitMQ Host 1 needs to be defined")
	}
	if len(c.Redis.Hosts) == 0 || c.Redis.Hosts[0] == "" {
		return fmt.Errorf("At least Redis Host 1 needs to be defined")
	}
	return nil
}

func Load() (*Config, error) {
	_ = godotenv.Load()
	cfg := &Config{
		Postgres: PostgresConfig{
			Host:         GetEnv("PG_CLUSTER_HOST", "localhost"),
			Database:     GetEnv("PG_CLUSTER_DATABASE_NAME", "postgres"),
			User:         GetEnv("PG_CLUSTER_USER_NAME", "postgres"),
			Password:     GetEnv("PG_CLUSTER_PASSWORD", "postgres"),
			WritePort:    GetEnvAsInt("PG_WRITE_PORT", 5432),
			ReadPort:     GetEnvAsInt("PG_READ_PORT", 5432),
			MaxOpenConns: GetEnvAsInt("PG_MAX_OPEN_CONNS", 25),
			MaxIdleConns: GetEnvAsInt("PG_MAX_IDLE_CONNS", 25),
			MaxIdleTime:  time.Duration(GetEnvAsDuration("PG_MAX_IDLE_TIME", 15)),
		},

		RabbitMQ: RabbitMQConfig{
			Hosts: []string{
				GetEnv("RABBITMQ_HOST_1", "localhost"),
				GetEnv("RABBITMQ_HOST_2", "localhost"),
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
	}

	if err := cfg.CfgValidate(); err != nil {
		return nil, fmt.Errorf("invalid config %w", err)
	}
	return cfg, nil
}
