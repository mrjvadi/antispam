package config

import (
	"os"
	"strconv"
	"time"
)

// Base holds infra config shared by every service.
type Base struct {
	NATS  NATSConfig
	Redis RedisConfig
	Mongo MongoConfig
	Otel  OtelConfig
	Log   LogConfig
}

type NATSConfig struct {
	URL            string
	StreamName     string
	PublishTimeout time.Duration
	AckWait        time.Duration
	MaxDeliver     int
	MaxAckPending  int
}

type RedisConfig struct {
	Addr     string
	Password string
	DB       int
}

type MongoConfig struct {
	URI string
	DB  string
}

type OtelConfig struct {
	Endpoint    string
	ServiceName string
	Enabled     bool
}

type LogConfig struct {
	Level string
}

func LoadBase(serviceName string) Base {
	return Base{
		NATS: NATSConfig{
			URL:            Env("NATS_URL", "nats://localhost:4222"),
			StreamName:     Env("NATS_STREAM", "TELEGRAM"),
			PublishTimeout: Duration("NATS_PUBLISH_TIMEOUT", 500*time.Millisecond),
			AckWait:        Duration("NATS_ACK_WAIT", 30*time.Second),
			MaxDeliver:     Int("NATS_MAX_DELIVER", 5),
			MaxAckPending:  Int("NATS_MAX_ACK_PENDING", 1000),
		},
		Redis: RedisConfig{
			Addr:     Env("REDIS_ADDR", "localhost:6379"),
			Password: Env("REDIS_PASSWORD", ""),
			DB:       Int("REDIS_DB", 0),
		},
		Mongo: MongoConfig{
			URI: Env("MONGO_URI", "mongodb://localhost:27017"),
			DB:  Env("MONGO_DB", "antispam"),
		},
		Otel: OtelConfig{
			Endpoint:    Env("OTEL_EXPORTER_OTLP_ENDPOINT", "http://jaeger:4318"),
			ServiceName: Env("OTEL_SERVICE_NAME", serviceName),
			Enabled:     Bool("OTEL_ENABLED", true),
		},
		Log: LogConfig{
			Level: Env("LOG_LEVEL", "info"),
		},
	}
}

// ── Helpers (exported so service-level configs can reuse) ─────────────────────

func Env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func Duration(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}

func Int(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return i
}

func Bool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func Float(key string, fallback float64) float64 {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return fallback
	}
	return f
}
