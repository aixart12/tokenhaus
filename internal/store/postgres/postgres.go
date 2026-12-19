// SPDX-License-Identifier: AGPL-3.0-only

// Package postgres stores Tokenhaus data in Postgres with TimescaleDB.
package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aixart12/tokenhaus/internal/model"
	"github.com/aixart12/tokenhaus/internal/query"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Advisory lock keys. Arbitrary, but fixed forever.
const (
	lockMigrate     = 7_301_001
	lockAttribution = 7_301_002
)

// Store is a Postgres-backed store. It is safe for concurrent use.
type Store struct {
	pool *pgxpool.Pool
}

// Open connects to url and checks the connection.
func Open(ctx context.Context, url string) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases all connections.
func (s *Store) Close() { s.pool.Close() }

// Ping checks that the database is reachable.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Migrate applies any migrations not yet applied, in file-name order. It is
// safe to call from several replicas at once.
func (s *Store) Migrate(ctx context.Context) error {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", lockMigrate); err != nil {
		return fmt.Errorf("take migration lock: %w", err)
	}
	defer conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", lockMigrate) //nolint:errcheck // unlock also happens when the session ends

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version int PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return fmt.Errorf("list migrations: %w", err)
	}
	slices.Sort(names)
	for _, name := range names {
		base := strings.TrimPrefix(name, "migrations/")
		version, err := strconv.Atoi(strings.SplitN(base, "_", 2)[0])
		if err != nil {
			return fmt.Errorf("migration %q has no numeric prefix", base)
		}
		var applied bool
		if err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)", version).Scan(&applied); err != nil {
			return fmt.Errorf("check migration %d: %w", version, err)
		}
		if applied {
			continue
		}
		sql, err := migrations.ReadFile(name)
		if err != nil {
			return fmt.Errorf("read migration %q: %w", base, err)
		}
		err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version) VALUES ($1)", version)
			return err
		})
		if err != nil {
			return fmt.Errorf("apply migration %q: %w", base, err)
		}
	}
	return nil
}

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// WriteUsage inserts events in one statement. Events already stored (same
// event_id and time) are skipped, so retries are safe.
func (s *Store) WriteUsage(ctx context.Context, batch []model.UsageEvent) error {
	n := len(batch)
	ids, provs, models, custs, feats := make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	deps := make([]*string, n)
	ts := make([]time.Time, n)
	in, out, cached, dur := make([]int64, n), make([]int64, n), make([]int64, n), make([]int64, n)
	costs, prices := make([]*int64, n), make([]*int64, n)
	for i, e := range batch {
		ids[i], ts[i], provs[i], models[i], deps[i] = e.EventID, e.Time, e.Provider, e.Model, nullIfEmpty(e.Deployment)
		custs[i], feats[i] = e.CustomerID, e.Feature
		in[i], out[i], cached[i], dur[i] = e.InputTokens, e.OutputTokens, e.CachedTokens, e.DurationMs
		costs[i], prices[i] = e.APICost, e.PriceID
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO usage_events (event_id, ts, provider, model, deployment, customer_id, feature,
			input_tokens, output_tokens, cached_tokens, duration_ms, api_cost_musd, price_id)
		SELECT * FROM unnest($1::text[], $2::timestamptz[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[],
			$8::bigint[], $9::bigint[], $10::bigint[], $11::bigint[], $12::bigint[], $13::bigint[])
		ON CONFLICT DO NOTHING`,
		ids, ts, provs, models, deps, custs, feats, in, out, cached, dur, costs, prices)
	if err != nil {
		return fmt.Errorf("insert usage events: %w", err)
	}
	return nil
}

// WriteGPUSamples inserts GPU scrapes.
func (s *Store) WriteGPUSamples(ctx context.Context, batch []model.GPUSample) error {
	n := len(batch)
	ts := make([]time.Time, n)
	nodes, gpus := make([]string, n), make([]string, n)
	deps := make([]*string, n)
	busy := make([]float64, n)
	for i, g := range batch {
		ts[i], nodes[i], gpus[i], deps[i], busy[i] = g.Time, g.Node, g.GPUUUID, nullIfEmpty(g.Deployment), g.Busy
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO gpu_samples (ts, node, gpu_uuid, deployment, busy)
		SELECT * FROM unnest($1::timestamptz[], $2::text[], $3::text[], $4::text[], $5::real[])`,
		ts, nodes, gpus, deps, busy)
	if err != nil {
		return fmt.Errorf("insert gpu samples: %w", err)
	}
	return nil
}

// SeedTokenPrices inserts seed rows the database does not have yet. Existing
// rows are never changed.
func (s *Store) SeedTokenPrices(ctx context.Context, rows []model.TokenPrice) error {
	for _, p := range rows {
		_, err := s.pool.Exec(ctx, `
			INSERT INTO token_prices (provider, model, input_per_mtok, output_per_mtok, cached_per_mtok, valid_from, source)
			VALUES ($1, $2, $3, $4, $5, $6, 'seed') ON CONFLICT DO NOTHING`,
			p.Provider, p.Model, p.InputPerMTok, p.OutputPerMTok, p.CachedPerMTok, p.ValidFrom)
		if err != nil {
			return fmt.Errorf("seed price %s/%s: %w", p.Provider, p.Model, err)
		}
	}
	return nil
}

// AddTokenPrice stores an override price and returns its id.
func (s *Store) AddTokenPrice(ctx context.Context, p model.TokenPrice) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO token_prices (provider, model, input_per_mtok, output_per_mtok, cached_per_mtok, valid_from, source)
		VALUES ($1, $2, $3, $4, $5, $6, 'override') RETURNING id`,
		p.Provider, p.Model, p.InputPerMTok, p.OutputPerMTok, p.CachedPerMTok, p.ValidFrom).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert price: %w", err)
	}
	return id, nil
}

// TokenPrices returns every price row.
func (s *Store) TokenPrices(ctx context.Context) ([]model.TokenPrice, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, provider, model, input_per_mtok, output_per_mtok, cached_per_mtok, valid_from, source
		FROM token_prices ORDER BY provider, model, valid_from`)
	if err != nil {
		return nil, fmt.Errorf("list prices: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.TokenPrice, error) {
		var p model.TokenPrice
		err := r.Scan(&p.ID, &p.Provider, &p.Model, &p.InputPerMTok, &p.OutputPerMTok, &p.CachedPerMTok, &p.ValidFrom, &p.Source)
		return p, err
	})
}

// AddGPURate stores a GPU hourly rate and returns its id.
func (s *Store) AddGPURate(ctx context.Context, r model.GPURate) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO gpu_rates (match_gpu, per_hour_musd, valid_from) VALUES ($1, $2, $3) RETURNING id`,
		r.MatchGPU, r.PerHourMUSD, r.ValidFrom).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert gpu rate: %w", err)
	}
	return id, nil
}

// GPURates returns every GPU rate row.
func (s *Store) GPURates(ctx context.Context) ([]model.GPURate, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, match_gpu, per_hour_musd, valid_from FROM gpu_rates ORDER BY match_gpu, valid_from`)
	if err != nil {
		return nil, fmt.Errorf("list gpu rates: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.GPURate, error) {
		var g model.GPURate
		err := r.Scan(&g.ID, &g.MatchGPU, &g.PerHourMUSD, &g.ValidFrom)
		return g, err
	})
}

// WithLock runs fn while holding the attribution advisory lock, so only one
// replica runs the job. It returns false if another session holds the lock.
func (s *Store) WithLock(ctx context.Context, fn func(context.Context) error) (bool, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return false, fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", lockAttribution).Scan(&got); err != nil {
		return false, fmt.Errorf("take attribution lock: %w", err)
	}
	if !got {
		return false, nil
	}
	defer conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", lockAttribution) //nolint:errcheck // unlock also happens when the session ends
	return true, fn(ctx)
}

// Watermark returns the start of the first window that is not final.
func (s *Store) Watermark(ctx context.Context) (time.Time, bool, error) {
	var t time.Time
	err := s.pool.QueryRow(ctx, "SELECT watermark FROM attribution_state").Scan(&t)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("read watermark: %w", err)
	}
	return t, true, nil
}

// EarliestGPUSample returns the time of the oldest GPU sample.
func (s *Store) EarliestGPUSample(ctx context.Context) (time.Time, bool, error) {
	var t *time.Time
	if err := s.pool.QueryRow(ctx, "SELECT min(ts) FROM gpu_samples").Scan(&t); err != nil {
		return time.Time{}, false, fmt.Errorf("read earliest sample: %w", err)
	}
	if t == nil {
		return time.Time{}, false, nil
	}
	return *t, true, nil
}

// GPUInWindow returns the GPU samples in [from, to).
func (s *Store) GPUInWindow(ctx context.Context, from, to time.Time) ([]model.GPUSample, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT ts, node, gpu_uuid, coalesce(deployment, ''), busy FROM gpu_samples
		WHERE ts >= $1 AND ts < $2`, from, to)
	if err != nil {
		return nil, fmt.Errorf("load gpu samples: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.GPUSample, error) {
		var g model.GPUSample
		var busy float32
		err := r.Scan(&g.Time, &g.Node, &g.GPUUUID, &g.Deployment, &busy)
		g.Busy = float64(busy)
		return g, err
	})
}

// SelfHostedUsageInWindow returns self-hosted usage events in [from, to).
func (s *Store) SelfHostedUsageInWindow(ctx context.Context, from, to time.Time) ([]model.UsageEvent, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT event_id, ts, provider, model, deployment, customer_id, feature, input_tokens, output_tokens
		FROM usage_events WHERE deployment IS NOT NULL AND ts >= $1 AND ts < $2`, from, to)
	if err != nil {
		return nil, fmt.Errorf("load usage: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.UsageEvent, error) {
		var e model.UsageEvent
		err := r.Scan(&e.EventID, &e.Time, &e.Provider, &e.Model, &e.Deployment, &e.CustomerID, &e.Feature, &e.InputTokens, &e.OutputTokens)
		return e, err
	})
}

// ReplaceAllocations rewrites one window and moves the watermark past it in
// one transaction, so a crash leaves either the old window or the new one.
func (s *Store) ReplaceAllocations(ctx context.Context, window time.Time, rows []model.Allocation) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM gpu_allocations WHERE window_start = $1", window); err != nil {
			return fmt.Errorf("delete window: %w", err)
		}
		if len(rows) > 0 {
			n := len(rows)
			ws := make([]time.Time, n)
			gpus, custs, feats, models := make([]string, n), make([]string, n), make([]string, n), make([]string, n)
			costs, weights := make([]int64, n), make([]int64, n)
			for i, r := range rows {
				ws[i], gpus[i], custs[i], feats[i], models[i] = r.WindowStart, r.GPUUUID, r.CustomerID, r.Feature, r.Model
				costs[i], weights[i] = r.CostMUSD, r.Weight
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO gpu_allocations (window_start, gpu_uuid, customer_id, feature, model, cost_musd, weight)
				SELECT * FROM unnest($1::timestamptz[], $2::text[], $3::text[], $4::text[], $5::text[], $6::bigint[], $7::bigint[])`,
				ws, gpus, custs, feats, models, costs, weights); err != nil {
				return fmt.Errorf("insert allocations: %w", err)
			}
		}
		next := window.Add(time.Minute)
		if _, err := tx.Exec(ctx, `
			INSERT INTO attribution_state (watermark) VALUES ($1)
			ON CONFLICT (workspace_id) DO UPDATE SET watermark = greatest(attribution_state.watermark, excluded.watermark)`,
			next); err != nil {
			return fmt.Errorf("advance watermark: %w", err)
		}
		return nil
	})
}

// groupColumns maps query dimensions to SQL columns. Only these strings are
// ever put into SQL text; all values go in as parameters.
var groupColumns = map[string]string{
	query.Customer: "customer_id",
	query.Feature:  "feature",
	query.Model:    "model",
	query.Provider: "provider",
}

// Costs answers a cost query from raw usage and GPU allocations.
func (s *Store) Costs(ctx context.Context, f query.Filter) ([]query.Row, error) {
	cols := make([]string, 0, len(f.GroupBy))
	for _, d := range f.GroupBy {
		c, ok := groupColumns[d]
		if !ok {
			return nil, fmt.Errorf("%w: cannot group by %q", query.ErrBadQuery, d)
		}
		cols = append(cols, c)
	}
	selectCols, groupBy := "", ""
	if len(cols) > 0 {
		selectCols = strings.Join(cols, ", ") + ", "
		groupBy = "GROUP BY " + strings.Join(cols, ", ")
	}
	sql := `
		WITH facts AS (
			SELECT customer_id, feature, model, provider,
				coalesce(api_cost_musd, 0) AS api, 0::bigint AS gpu,
				input_tokens AS tin, output_tokens AS tout, 1 AS reqs,
				CASE WHEN api_cost_musd IS NULL AND deployment IS NULL THEN 1 ELSE 0 END AS unknown
			FROM usage_events WHERE ts >= $1 AND ts < $2
			UNION ALL
			SELECT customer_id, feature, model, 'self-hosted', 0, cost_musd, 0, 0, 0, 0
			FROM gpu_allocations WHERE window_start >= $1 AND window_start < $2
		)
		SELECT ` + selectCols + `
			coalesce(sum(api), 0)::bigint, coalesce(sum(gpu), 0)::bigint,
			coalesce(sum(tin), 0)::bigint, coalesce(sum(tout), 0)::bigint,
			coalesce(sum(reqs), 0)::bigint, coalesce(sum(unknown), 0)::bigint
		FROM facts ` + groupBy + `
		ORDER BY coalesce(sum(api), 0) + coalesce(sum(gpu), 0) DESC`
	rows, err := s.pool.Query(ctx, sql, f.From, f.To)
	if err != nil {
		return nil, fmt.Errorf("query costs: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (query.Row, error) {
		var out query.Row
		dests := make([]any, 0, len(f.GroupBy)+6)
		for _, d := range f.GroupBy {
			switch d {
			case query.Customer:
				dests = append(dests, &out.Customer)
			case query.Feature:
				dests = append(dests, &out.Feature)
			case query.Model:
				dests = append(dests, &out.Model)
			case query.Provider:
				dests = append(dests, &out.Provider)
			}
		}
		dests = append(dests, &out.APICost, &out.GPUCost, &out.InputTokens, &out.OutputTokens, &out.Requests, &out.UnknownCostRequests)
		err := r.Scan(dests...)
		out.TotalCost = out.APICost + out.GPUCost
		return out, err
	})
}
