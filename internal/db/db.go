package db

import (
	"context"
	"embed"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Open cria o pool de conexões. Em produção aponte para o PgBouncer (modo transaction).
func Open(ctx context.Context, dsn string, maxConns int32) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = maxConns
	cfg.MinConns = 2
	cfg.MaxConnIdleTime = 5 * time.Minute
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		return nil, fmt.Errorf("postgres indisponível: %w", err)
	}
	return pool, nil
}

// Migrate aplica as migrations embutidas em ordem, uma única vez cada.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name=$1)`, name).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		sqlBytes, _ := migrationsFS.ReadFile("migrations/" + name)
		tx, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations(name) VALUES ($1)`, name); err != nil {
			_ = tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		slog.Info("migration aplicada", "name", name)
	}
	return nil
}

var partitioned = []string{"messages", "api_logs", "event_logs", "webhook_logs"}

// EnsurePartitions cria partições mensais de 13 meses atrás até 3 meses à frente.
// Roda no start e uma vez por dia. Criar antes dos dados chegarem evita linhas na partição default.
func EnsurePartitions(ctx context.Context, pool *pgxpool.Pool) error {
	now := time.Now().UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -13, 0)
	for _, table := range partitioned {
		from := start
		if table != "messages" {
			from = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
		}
		for m := from; m.Before(now.AddDate(0, 4, 0)); m = m.AddDate(0, 1, 0) {
			name := fmt.Sprintf("%s_%04d%02d", table, m.Year(), int(m.Month()))
			stmt := fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s PARTITION OF %s FOR VALUES FROM ('%s') TO ('%s')`,
				name, table, m.Format("2006-01-02"), m.AddDate(0, 1, 0).Format("2006-01-02"))
			if _, err := pool.Exec(ctx, stmt); err != nil {
				if strings.Contains(err.Error(), "would be violated") {
					slog.Warn("partição não criada: há linhas na default para este intervalo", "partition", name)
					continue
				}
				return fmt.Errorf("partição %s: %w", name, err)
			}
		}
	}
	return nil
}

// DropOldLogPartitions remove partições de log mais antigas que retentionMonths (DROP é instantâneo).
func DropOldLogPartitions(ctx context.Context, pool *pgxpool.Pool, retentionMonths int) {
	limit := time.Now().UTC().AddDate(0, -retentionMonths, 0)
	for _, table := range []string{"api_logs", "event_logs", "webhook_logs"} {
		rows, err := pool.Query(ctx, `SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid=i.inhrelid
			JOIN pg_class p ON p.oid=i.inhparent WHERE p.relname=$1`, table)
		if err != nil {
			continue
		}
		var names []string
		for rows.Next() {
			var n string
			_ = rows.Scan(&n)
			names = append(names, n)
		}
		rows.Close()
		for _, n := range names {
			var y, mo int
			if _, err := fmt.Sscanf(strings.TrimPrefix(n, table+"_"), "%04d%02d", &y, &mo); err != nil {
				continue
			}
			if time.Date(y, time.Month(mo), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, 0).Before(limit) {
				if _, err := pool.Exec(ctx, "DROP TABLE IF EXISTS "+n); err == nil {
					slog.Info("partição de log removida", "partition", n)
				}
			}
		}
	}
}
