// Wosch WA — API própria de WhatsApp multi-instância.
// Um binário com papéis: ROLES=api,engine,ingestor,webhook (padrão: todos).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wosch/wosch-wa/internal/api"
	"github.com/wosch/wosch-wa/internal/auth"
	"github.com/wosch/wosch-wa/internal/bus"
	"github.com/wosch/wosch-wa/internal/config"
	"github.com/wosch/wosch-wa/internal/db"
	"github.com/wosch/wosch-wa/internal/engine"
	"github.com/wosch/wosch-wa/internal/ingest"
	"github.com/wosch/wosch-wa/internal/logs"
	"github.com/wosch/wosch-wa/internal/web"
	"github.com/wosch/wosch-wa/internal/webhook"
)

func main() {
	level := slog.LevelInfo
	if os.Getenv("LOG_LEVEL") == "debug" {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})))
	cfg := config.Load()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		fatal("postgres", err)
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		fatal("migrations", err)
	}
	if err := db.EnsurePartitions(ctx, pool); err != nil {
		fatal("partições", err)
	}
	go maintenance(ctx, pool, cfg)
	go backfillMentions(ctx, pool)
	bootstrapAdmin(ctx, pool, cfg)

	b, err := bus.Connect(ctx, cfg.NATSURL, cfg.NATSDataDir)
	if err != nil {
		fatal("nats", err)
	}
	defer b.Close()

	lw := logs.NewWriter(pool)
	logCtx, logCancel := context.WithCancel(context.Background())
	logDone := make(chan struct{})
	go func() { lw.Run(logCtx); close(logDone) }()

	hooks := webhook.New(pool, b, lw)
	if cfg.Roles["ingestor"] {
		if err := ingest.New(pool, b, lw).Run(ctx); err != nil {
			fatal("ingestor", err)
		}
	}
	if cfg.Roles["webhook"] {
		if err := hooks.Run(ctx); err != nil {
			fatal("webhook", err)
		}
	}
	var mgr *engine.Manager
	if cfg.Roles["engine"] {
		mgr = engine.NewManager(cfg, pool, b, lw)
		if err := mgr.Start(ctx); err != nil {
			fatal("engine", err)
		}
	}
	var srv *http.Server
	if cfg.Roles["api"] {
		srv = &http.Server{Addr: cfg.HTTPAddr, Handler: api.NewServer(cfg, pool, b, lw, hooks, web.FS()).Router(),
			ReadHeaderTimeout: 10 * time.Second}
		go func() {
			slog.Info("API e painel no ar", "addr", cfg.HTTPAddr, "url", cfg.PublicURL, "docs", cfg.PublicURL+"/docs")
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				fatal("http", err)
			}
		}()
	}

	<-ctx.Done()
	slog.Info("encerrando...")
	shCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if srv != nil {
		_ = srv.Shutdown(shCtx)
	}
	if mgr != nil {
		mgr.Stop()
	}
	logCancel()
	<-logDone
}

func fatal(what string, err error) {
	slog.Error("falha ao iniciar "+what, "err", err)
	os.Exit(1)
}

// bootstrapAdmin cria o primeiro administrador se não houver usuários.
func bootstrapAdmin(ctx context.Context, pool *pgxpool.Pool, cfg config.Config) {
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n)
	if n > 0 {
		return
	}
	pass := cfg.AdminPassword
	generated := pass == ""
	if generated {
		pass = auth.RandomPassword()
	}
	hash, _ := auth.HashPassword(pass)
	if _, err := pool.Exec(ctx, `INSERT INTO users (name, email, password_hash, role) VALUES ('Administrador', lower($1), $2, 'admin')`, cfg.AdminEmail, hash); err != nil {
		slog.Error("criar admin", "err", err)
		return
	}
	if generated {
		slog.Warn("ADMIN CRIADO — anote a senha (exibida só agora)", "email", cfg.AdminEmail, "senha", pass)
	} else {
		slog.Info("admin criado", "email", cfg.AdminEmail)
	}
}

func maintenance(ctx context.Context, pool *pgxpool.Pool, cfg config.Config) {
	t := time.NewTicker(12 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := db.EnsurePartitions(ctx, pool); err != nil {
				slog.Error("manutenção de partições", "err", err)
			}
			db.DropOldLogPartitions(ctx, pool, cfg.LogRetention)
			_, _ = pool.Exec(ctx, `DELETE FROM user_sessions WHERE expires_at < now()`)
			_, _ = pool.Exec(ctx, `DELETE FROM send_jobs WHERE created_at < now() - interval '90 days'`)
		}
	}
}

// backfillMentions preenche messages.mentions das mensagens gravadas antes da coluna existir,
// lendo o protobuf original. Roda em lotes e só onde há "@" no texto.
func backfillMentions(ctx context.Context, pool *pgxpool.Pool) {
	var lastID int64
	total := 0
	for ctx.Err() == nil {
		rows, err := pool.Query(ctx, `SELECT id, ts, raw FROM messages WHERE id > $1 AND mentions IS NULL AND raw IS NOT NULL
			AND body LIKE '%@%' ORDER BY id LIMIT 1000`, lastID)
		if err != nil {
			return
		}
		type item struct {
			id int64
			ts time.Time
			m  []string
		}
		var batch []item
		n := 0
		for rows.Next() {
			var id int64
			var ts time.Time
			var raw []byte
			if rows.Scan(&id, &ts, &raw) == nil {
				n++
				lastID = id
				if m := engine.MentionsFromRaw(raw); len(m) > 0 {
					batch = append(batch, item{id, ts, m})
				}
			}
		}
		rows.Close()
		for _, it := range batch {
			_, _ = pool.Exec(ctx, `UPDATE messages SET mentions=$3 WHERE id=$1 AND ts=$2`, it.id, it.ts, it.m)
		}
		total += len(batch)
		if n < 1000 {
			break
		}
	}
	if total > 0 {
		slog.Info("menções preenchidas em mensagens antigas", "total", total)
	}
}
