package config

import (
	"os"
	"strconv"
	"time"
)

type Config struct {
	HTTPAddr        string
	PublicURL       string
	DatabaseURL     string
	DBMaxConns      int32
	NATSURL         string // vazio = NATS JetStream embutido no processo
	NATSDataDir     string
	WorkerID        string
	WorkerCapacity  int
	SyncConcurrency int
	LeaseTTL        time.Duration
	AdminEmail      string
	AdminPassword   string
	LogRetention    int // meses
	SessionTTL      time.Duration
	Roles           map[string]bool // api, engine, ingestor, webhook
}

func Load() Config {
	host, _ := os.Hostname()
	c := Config{
		HTTPAddr:        env("HTTP_ADDR", ":8080"),
		PublicURL:       env("PUBLIC_URL", "http://localhost:8080"),
		DatabaseURL:     env("DATABASE_URL", "postgres://localhost:5432/wosch_wa?sslmode=disable"),
		DBMaxConns:      int32(envInt("DB_MAX_CONNS", 20)),
		NATSURL:         env("NATS_URL", ""),
		NATSDataDir:     env("NATS_DATA_DIR", "./data/nats"),
		WorkerID:        env("WORKER_ID", host),
		WorkerCapacity:  envInt("WORKER_CAPACITY", 300),
		SyncConcurrency: envInt("SYNC_CONCURRENCY", 4),
		LeaseTTL:        time.Duration(envInt("LEASE_TTL_SECONDS", 30)) * time.Second,
		AdminEmail:      env("ADMIN_EMAIL", "admin@wosch.local"),
		AdminPassword:   env("ADMIN_PASSWORD", ""),
		LogRetention:    envInt("LOG_RETENTION_MONTHS", 3),
		SessionTTL:      time.Duration(envInt("SESSION_TTL_HOURS", 12)) * time.Hour,
		Roles:           map[string]bool{},
	}
	// ROLES=api,engine,ingestor,webhook permite separar os serviços em máquinas diferentes.
	for _, r := range splitComma(env("ROLES", "api,engine,ingestor,webhook")) {
		c.Roles[r] = true
	}
	return c
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return def
}

func splitComma(s string) []string {
	var out []string
	cur := ""
	for _, ch := range s {
		if ch == ',' {
			if cur != "" {
				out = append(out, cur)
			}
			cur = ""
			continue
		}
		if ch != ' ' {
			cur += string(ch)
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
