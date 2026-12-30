package pg

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/hoshinoneko/probe/internal/crypto"
	"github.com/hoshinoneko/probe/internal/model"
	"github.com/hoshinoneko/probe/internal/server/visibility"
	"github.com/hoshinoneko/probe/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

type Store struct {
	pool *pgxpool.Pool
}

func Open(ctx context.Context, dsn string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse pg dsn: %w", err)
	}
	cfg.MaxConns = 15
	cfg.MinConns = 2
	cfg.MaxConnLifetime = 30 * time.Minute
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect pg: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping pg: %w", err)
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

func (s *Store) Migrate(ctx context.Context) error {
	db := stdlib.OpenDBFromPool(s.pool)
	defer db.Close()
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.UpContext(ctx, db, ".")
}

// SeedInitialAdmin ensures an admin user exists using initPassword if users table is empty.
func (s *Store) SeedInitialAdmin(ctx context.Context, initPassword string) error {
	var count int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	if initPassword == "" {
		var err error
		initPassword, err = crypto.RandomHex(12)
		if err != nil {
			return err
		}
	}
	hash, err := crypto.HashPassword(initPassword)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx,
		`INSERT INTO users (username, password_hash, must_change_password, role) VALUES ($1, $2, TRUE, 'admin')`,
		"admin", hash,
	)
	return err
}

func (s *Store) ResetAdminPassword(ctx context.Context, newPassword string) error {
	hash, err := crypto.HashPassword(newPassword)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE users SET password_hash=$1, totp_enabled=FALSE, totp_secret_enc='',
		must_change_password=TRUE, failed_attempts=0, locked_until=NULL
		WHERE username='admin'
	`, hash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return s.SeedInitialAdmin(ctx, newPassword)
	}
	_, _ = s.pool.Exec(ctx, `DELETE FROM sessions`)
	return nil
}

// --- Nodes ---

func (s *Store) ListNodes(ctx context.Context) ([]model.Node, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, uuid::text, name, guest_alias, secret_hash, secret_enc, country_code,
		       os_id, os_name, kernel, arch, virt, cpu_model, cores, mem_total, disk_total,
		       has_ipv4, has_ipv6, ipv4, ipv6, price_cents, currency, billing_cycle,
		       expire_at, auto_renew, traffic_quota_bytes, traffic_mode, reset_day, timezone,
		       sort_order, guest_visible, enabled, created_at, last_seen_at
		FROM nodes ORDER BY sort_order ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Node
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) GetNodeByID(ctx context.Context, id int64) (*model.Node, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, uuid::text, name, guest_alias, secret_hash, secret_enc, country_code,
		       os_id, os_name, kernel, arch, virt, cpu_model, cores, mem_total, disk_total,
		       has_ipv4, has_ipv6, ipv4, ipv6, price_cents, currency, billing_cycle,
		       expire_at, auto_renew, traffic_quota_bytes, traffic_mode, reset_day, timezone,
		       sort_order, guest_visible, enabled, created_at, last_seen_at
		FROM nodes WHERE id=$1
	`, id)
	n, err := scanNode(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

func (s *Store) GetNodeByUUID(ctx context.Context, nodeUUID string) (*model.Node, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, uuid::text, name, guest_alias, secret_hash, secret_enc, country_code,
		       os_id, os_name, kernel, arch, virt, cpu_model, cores, mem_total, disk_total,
		       has_ipv4, has_ipv6, ipv4, ipv6, price_cents, currency, billing_cycle,
		       expire_at, auto_renew, traffic_quota_bytes, traffic_mode, reset_day, timezone,
		       sort_order, guest_visible, enabled, created_at, last_seen_at
		FROM nodes WHERE uuid=$1::uuid
	`, nodeUUID)
	n, err := scanNode(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

func scanNode(row pgx.Row) (model.Node, error) {
	var n model.Node
	var memTotal, diskTotal, quota int64
	var cycle, mode string
	err := row.Scan(
		&n.ID, &n.UUID, &n.Name, &n.GuestAlias, &n.SecretHash, &n.SecretEnc, &n.CountryCode,
		&n.OSID, &n.OSName, &n.Kernel, &n.Arch, &n.Virt, &n.CPUModel, &n.Cores, &memTotal, &diskTotal,
		&n.HasIPv4, &n.HasIPv6, &n.IPv4, &n.IPv6, &n.PriceCents, &n.Currency, &cycle,
		&n.ExpireAt, &n.AutoRenew, &quota, &mode, &n.ResetDay, &n.Timezone,
		&n.SortOrder, &n.GuestVisible, &n.Enabled, &n.CreatedAt, &n.LastSeenAt,
	)
	n.MemTotal = uint64(max(0, memTotal))
	n.DiskTotal = uint64(max(0, diskTotal))
	n.TrafficQuotaBytes = uint64(max(0, quota))
	n.BillingCycle = model.BillingCycle(cycle)
	n.TrafficMode = model.TrafficMode(mode)
	return n, err
}

func (s *Store) CreateNode(ctx context.Context, n *model.Node) error {
	if n.Currency == "" {
		n.Currency = "USD"
	}
	if n.BillingCycle == "" {
		n.BillingCycle = model.CycleYearly
	}
	if n.TrafficMode == "" {
		n.TrafficMode = model.TrafficModeSum
	}
	if n.ResetDay < 1 || n.ResetDay > 31 {
		n.ResetDay = 1
	}
	if n.Timezone == "" {
		n.Timezone = "Asia/Shanghai"
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO nodes (
			uuid, name, guest_alias, secret_hash, secret_enc, country_code,
			price_cents, currency, billing_cycle, expire_at, auto_renew,
			traffic_quota_bytes, traffic_mode, reset_day, timezone,
			sort_order, guest_visible, enabled
		) VALUES (
			$1::uuid, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11,
			$12, $13, $14, $15,
			$16, $17, $18
		) RETURNING id, created_at
	`,
		n.UUID, n.Name, n.GuestAlias, n.SecretHash, n.SecretEnc, n.CountryCode,
		n.PriceCents, n.Currency, string(n.BillingCycle), n.ExpireAt, n.AutoRenew,
		int64(n.TrafficQuotaBytes), string(n.TrafficMode), n.ResetDay, n.Timezone,
		n.SortOrder, n.GuestVisible, n.Enabled,
	).Scan(&n.ID, &n.CreatedAt)
}

func (s *Store) UpdateNode(ctx context.Context, n *model.Node) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE nodes SET
			name=$2, guest_alias=$3, country_code=$4,
			price_cents=$5, currency=$6, billing_cycle=$7, expire_at=$8, auto_renew=$9,
			traffic_quota_bytes=$10, traffic_mode=$11, reset_day=$12, timezone=$13,
			sort_order=$14, guest_visible=$15, enabled=$16
		WHERE id=$1
	`,
		n.ID, n.Name, n.GuestAlias, n.CountryCode,
		n.PriceCents, n.Currency, string(n.BillingCycle), n.ExpireAt, n.AutoRenew,
		int64(n.TrafficQuotaBytes), string(n.TrafficMode), n.ResetDay, n.Timezone,
		n.SortOrder, n.GuestVisible, n.Enabled,
	)
	return err
}

func (s *Store) UpdateNodeStaticInfo(ctx context.Context, n *model.Node) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE nodes SET
			os_id=$2, os_name=$3, kernel=$4, arch=$5, virt=$6, cpu_model=$7,
			cores=$8, mem_total=$9, disk_total=$10,
			has_ipv4=$11, has_ipv6=$12, ipv4=$13, ipv6=$14,
			country_code = CASE WHEN country_code = '' THEN $15 ELSE country_code END,
			last_seen_at = NOW()
		WHERE id=$1
	`,
		n.ID, n.OSID, n.OSName, n.Kernel, n.Arch, n.Virt, n.CPUModel,
		n.Cores, int64(n.MemTotal), int64(n.DiskTotal),
		n.HasIPv4, n.HasIPv6, n.IPv4, n.IPv6, n.CountryCode,
	)
	return err
}

func (s *Store) TouchNodeLastSeen(ctx context.Context, nodeID int64, t time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE nodes SET last_seen_at=$2 WHERE id=$1`, nodeID, t)
	return err
}

func (s *Store) RotateNodeSecret(ctx context.Context, nodeID int64, secretHash, secretEnc string) error {
	_, err := s.pool.Exec(ctx, `UPDATE nodes SET secret_hash=$2, secret_enc=$3 WHERE id=$1`, nodeID, secretHash, secretEnc)
	return err
}

func (s *Store) DeleteNode(ctx context.Context, nodeID int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM nodes WHERE id=$1`, nodeID)
	return err
}

func (s *Store) UpdateNodeSortOrders(ctx context.Context, orders map[int64]int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for id, ord := range orders {
		if _, err := tx.Exec(ctx, `UPDATE nodes SET sort_order=$2 WHERE id=$1`, id, ord); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// --- Traffic ---

func (s *Store) GetLatestTrafficPeriod(ctx context.Context, nodeID int64) (*model.TrafficPeriod, error) {
	var p model.TrafficPeriod
	var inB, outB, lastIn, lastOut int64
	err := s.pool.QueryRow(ctx, `
		SELECT node_id, period_start, period_end, bytes_in, bytes_out, last_counter_in, last_counter_out, boot_id
		FROM traffic_period WHERE node_id=$1 ORDER BY period_start DESC LIMIT 1
	`, nodeID).Scan(&p.NodeID, &p.PeriodStart, &p.PeriodEnd, &inB, &outB, &lastIn, &lastOut, &p.BootID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.BytesIn = uint64(max(0, inB))
	p.BytesOut = uint64(max(0, outB))
	p.LastCounterIn = uint64(max(0, lastIn))
	p.LastCounterOut = uint64(max(0, lastOut))
	return &p, nil
}

func (s *Store) UpsertTrafficPeriod(ctx context.Context, p model.TrafficPeriod) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO traffic_period (node_id, period_start, period_end, bytes_in, bytes_out, last_counter_in, last_counter_out, boot_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (node_id, period_start) DO UPDATE SET
			period_end = EXCLUDED.period_end,
			bytes_in = EXCLUDED.bytes_in,
			bytes_out = EXCLUDED.bytes_out,
			last_counter_in = EXCLUDED.last_counter_in,
			last_counter_out = EXCLUDED.last_counter_out,
			boot_id = EXCLUDED.boot_id
	`, p.NodeID, p.PeriodStart, p.PeriodEnd, int64(p.BytesIn), int64(p.BytesOut), int64(p.LastCounterIn), int64(p.LastCounterOut), p.BootID)
	return err
}

func (s *Store) AddTrafficDaily(ctx context.Context, nodeID int64, date string, deltaIn, deltaOut uint64) error {
	if deltaIn == 0 && deltaOut == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO traffic_daily (node_id, date, bytes_in, bytes_out)
		VALUES ($1, $2::date, $3, $4)
		ON CONFLICT (node_id, date) DO UPDATE SET
			bytes_in = traffic_daily.bytes_in + EXCLUDED.bytes_in,
			bytes_out = traffic_daily.bytes_out + EXCLUDED.bytes_out
	`, nodeID, date, int64(deltaIn), int64(deltaOut))
	return err
}

func (s *Store) ListTrafficDaily(ctx context.Context, nodeIDs []int64, days int) ([]model.TrafficDaily, error) {
	if days <= 0 {
		days = 30
	}
	rows, err := s.pool.Query(ctx, `
		SELECT node_id, to_char(date, 'YYYY-MM-DD'), bytes_in, bytes_out
		FROM traffic_daily
		WHERE ($1::bigint[] IS NULL OR node_id = ANY($1))
		  AND date >= CURRENT_DATE - ($2::int || ' days')::interval
		ORDER BY date ASC, node_id ASC
	`, nodeIDs, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.TrafficDaily
	for rows.Next() {
		var d model.TrafficDaily
		var inB, outB int64
		if err := rows.Scan(&d.NodeID, &d.Date, &inB, &outB); err != nil {
			return nil, err
		}
		d.BytesIn = uint64(max(0, inB))
		d.BytesOut = uint64(max(0, outB))
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) ResetAllTrafficPeriods(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `UPDATE traffic_period SET bytes_in = 0, bytes_out = 0`)
	return err
}

func (s *Store) ResetNodeTrafficPeriod(ctx context.Context, nodeID int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE traffic_period SET bytes_in = 0, bytes_out = 0 WHERE node_id = $1`, nodeID)
	return err
}

// --- Ping Targets & Daily Summaries ---

func (s *Store) ListPingTargets(ctx context.Context) ([]model.PingTarget, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, isp, name, host, port, method, enabled FROM ping_targets ORDER BY isp, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.PingTarget
	for rows.Next() {
		var t model.PingTarget
		if err := rows.Scan(&t.ID, &t.ISP, &t.Name, &t.Host, &t.Port, &t.Method, &t.Enabled); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) CreatePingTarget(ctx context.Context, t *model.PingTarget) error {
	if t.Port <= 0 {
		t.Port = 443
	}
	if t.Method == "" {
		t.Method = "tcp"
	}
	return s.pool.QueryRow(ctx, `
		INSERT INTO ping_targets (isp, name, host, port, method, enabled)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id
	`, t.ISP, t.Name, t.Host, t.Port, t.Method, t.Enabled).Scan(&t.ID)
}

func (s *Store) UpdatePingTarget(ctx context.Context, t *model.PingTarget) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE ping_targets SET isp=$2, name=$3, host=$4, port=$5, method=$6, enabled=$7 WHERE id=$1
	`, t.ID, t.ISP, t.Name, t.Host, t.Port, t.Method, t.Enabled)
	return err
}

func (s *Store) DeletePingTarget(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM ping_targets WHERE id=$1`, id)
	return err
}

func (s *Store) GetNodePingTargets(ctx context.Context, nodeID int64) ([]model.PingTarget, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT pt.id, pt.isp, pt.name, pt.host, pt.port, pt.method, pt.enabled
		FROM ping_targets pt
		JOIN node_ping_targets npt ON npt.target_id = pt.id
		WHERE npt.node_id = $1 AND pt.enabled = TRUE
		ORDER BY pt.isp, pt.id
	`, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var custom []model.PingTarget
	for rows.Next() {
		var t model.PingTarget
		if err := rows.Scan(&t.ID, &t.ISP, &t.Name, &t.Host, &t.Port, &t.Method, &t.Enabled); err != nil {
			return nil, err
		}
		custom = append(custom, t)
	}
	if len(custom) > 0 {
		return custom, nil
	}
	all, err := s.ListPingTargets(ctx)
	if err != nil {
		return nil, err
	}
	var enabled []model.PingTarget
	for _, t := range all {
		if t.Enabled {
			enabled = append(enabled, t)
		}
	}
	return enabled, nil
}

func (s *Store) RecordPingDaily(ctx context.Context, nodeID int64, isp, date string, avgMS, lossPct float64) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO ping_daily (node_id, isp, date, avg_ms, p95_ms, loss_pct, samples)
		VALUES ($1, $2, $3::date, $4, $4, $5, 1)
		ON CONFLICT (node_id, isp, date) DO UPDATE SET
			avg_ms   = (ping_daily.avg_ms * ping_daily.samples + EXCLUDED.avg_ms) / (ping_daily.samples + 1),
			p95_ms   = GREATEST(ping_daily.p95_ms, EXCLUDED.avg_ms),
			loss_pct = (ping_daily.loss_pct * ping_daily.samples + EXCLUDED.loss_pct) / (ping_daily.samples + 1),
			samples  = ping_daily.samples + 1
	`, nodeID, isp, date, avgMS, lossPct)
	return err
}

func (s *Store) AddUptimeDaily(ctx context.Context, nodeID int64, date string, sec int) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO uptime_daily (node_id, date, online_seconds)
		VALUES ($1, $2::date, $3)
		ON CONFLICT (node_id, date) DO UPDATE SET
			online_seconds = LEAST(86400, uptime_daily.online_seconds + EXCLUDED.online_seconds)
	`, nodeID, date, sec)
	return err
}

// --- Alerts & Notify ---

func (s *Store) ListAlertRules(ctx context.Context) ([]model.AlertRule, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, type, threshold, duration_count, recover_count, silence_sec, level, enabled
		FROM alert_rules ORDER BY id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.AlertRule
	for rows.Next() {
		var r model.AlertRule
		if err := rows.Scan(&r.ID, &r.Name, &r.Type, &r.Threshold, &r.DurationCount, &r.RecoverCount, &r.SilenceSec, &r.Level, &r.Enabled); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) UpdateAlertRule(ctx context.Context, r *model.AlertRule) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE alert_rules SET name=$2, threshold=$3, duration_count=$4, recover_count=$5,
		       silence_sec=$6, level=$7, enabled=$8 WHERE id=$1
	`, r.ID, r.Name, r.Threshold, r.DurationCount, r.RecoverCount, r.SilenceSec, r.Level, r.Enabled)
	return err
}

func (s *Store) CreateAlertEvent(ctx context.Context, ev *model.AlertEvent) error {
	return s.pool.QueryRow(ctx, `
		INSERT INTO alert_events (node_id, type, level, message, started_at)
		VALUES ($1, $2, $3, $4, $5) RETURNING id
	`, ev.NodeID, ev.Type, ev.Level, ev.Message, ev.StartedAt).Scan(&ev.ID)
}

func (s *Store) ResolveAlertEvents(ctx context.Context, nodeID int64, alertType string, resolvedAt time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE alert_events SET resolved_at=$3 WHERE node_id=$1 AND type=$2 AND resolved_at IS NULL
	`, nodeID, alertType, resolvedAt)
	return err
}

func (s *Store) ListAlertEvents(ctx context.Context, limit int) ([]model.AlertEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		SELECT e.id, e.node_id, COALESCE(n.name, ''), e.type, e.level, e.message, e.started_at, e.resolved_at
		FROM alert_events e LEFT JOIN nodes n ON n.id = e.node_id
		ORDER BY e.started_at DESC LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.AlertEvent
	for rows.Next() {
		var e model.AlertEvent
		if err := rows.Scan(&e.ID, &e.NodeID, &e.NodeName, &e.Type, &e.Level, &e.Message, &e.StartedAt, &e.ResolvedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) ListNotifyChannels(ctx context.Context) ([]model.NotifyChannel, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, type, config_encrypted, enabled, created_at FROM notify_channels ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.NotifyChannel
	for rows.Next() {
		var c model.NotifyChannel
		if err := rows.Scan(&c.ID, &c.Name, &c.Type, &c.ConfigEncrypted, &c.Enabled, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) CreateNotifyChannel(ctx context.Context, c *model.NotifyChannel) error {
	return s.pool.QueryRow(ctx, `
		INSERT INTO notify_channels (name, type, config_encrypted, enabled)
		VALUES ($1, $2, $3, $4) RETURNING id, created_at
	`, c.Name, c.Type, c.ConfigEncrypted, c.Enabled).Scan(&c.ID, &c.CreatedAt)
}

func (s *Store) UpdateNotifyChannel(ctx context.Context, c *model.NotifyChannel) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE notify_channels SET name=$2, type=$3, config_encrypted=$4, enabled=$5 WHERE id=$1
	`, c.ID, c.Name, c.Type, c.ConfigEncrypted, c.Enabled)
	return err
}

func (s *Store) SetNotifyChannelEnabled(ctx context.Context, id int64, enabled bool) error {
	_, err := s.pool.Exec(ctx, `UPDATE notify_channels SET enabled=$2 WHERE id=$1`, id, enabled)
	return err
}

func (s *Store) DeleteNotifyChannel(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM notify_channels WHERE id=$1`, id)
	return err
}

// --- FX Rates ---

func (s *Store) ListExchangeRates(ctx context.Context) ([]model.ExchangeRate, error) {
	rows, err := s.pool.Query(ctx, `SELECT currency, rate_to_usd, fetched_at FROM exchange_rates`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.ExchangeRate
	for rows.Next() {
		var r model.ExchangeRate
		if err := rows.Scan(&r.Currency, &r.RateToUSD, &r.FetchedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) UpsertExchangeRates(ctx context.Context, rates []model.ExchangeRate) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, r := range rates {
		if _, err := tx.Exec(ctx, `
			INSERT INTO exchange_rates (currency, rate_to_usd, fetched_at)
			VALUES ($1, $2, $3)
			ON CONFLICT (currency) DO UPDATE SET rate_to_usd=EXCLUDED.rate_to_usd, fetched_at=EXCLUDED.fetched_at
		`, r.Currency, r.RateToUSD, r.FetchedAt); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// --- Settings & Visibility ---

func (s *Store) GetSetting(ctx context.Context, key string, dest any) (bool, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM settings WHERE key=$1`, key).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(raw, dest); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) SetSetting(ctx context.Context, key string, val any) error {
	raw, err := json.Marshal(val)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO settings (key, value) VALUES ($1, $2::jsonb)
		ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value
	`, key, raw)
	return err
}

func (s *Store) GetSystemSettings(ctx context.Context) (model.SystemSettings, error) {
	st := model.DefaultSystemSettings()
	_, err := s.GetSetting(ctx, "system", &st)
	return st, err
}

func (s *Store) SaveSystemSettings(ctx context.Context, st model.SystemSettings) error {
	return s.SetSetting(ctx, "system", st)
}

func (s *Store) LoadGuestVisibility(ctx context.Context) (model.GuestVisibilityConfig, error) {
	cfg := visibility.DefaultConfig()
	var saved struct {
		GuestEnabled  bool            `json:"guest_enabled"`
		FieldDefaults map[string]bool `json:"field_defaults"`
	}
	found, err := s.GetSetting(ctx, "guest_visibility", &saved)
	if err != nil {
		return cfg, err
	}
	if found {
		cfg.GuestEnabled = saved.GuestEnabled
		for k, v := range saved.FieldDefaults {
			cfg.FieldDefaults[k] = v
		}
	}

	nodes, err := s.ListNodes(ctx)
	if err != nil {
		return cfg, err
	}
	for _, n := range nodes {
		cfg.NodeVisibility[n.ID] = n.GuestVisible
	}

	rows, err := s.pool.Query(ctx, `SELECT node_id, field, mode FROM node_guest_override`)
	if err != nil {
		return cfg, err
	}
	defer rows.Close()
	for rows.Next() {
		var nodeID int64
		var field string
		var mode int
		if err := rows.Scan(&nodeID, &field, &mode); err != nil {
			return cfg, err
		}
		if cfg.NodeOverrides[nodeID] == nil {
			cfg.NodeOverrides[nodeID] = map[string]model.OverrideMode{}
		}
		cfg.NodeOverrides[nodeID][field] = model.OverrideMode(mode)
	}
	return cfg, rows.Err()
}

func (s *Store) SaveGuestVisibility(ctx context.Context, cfg model.GuestVisibilityConfig) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	payload, err := json.Marshal(map[string]any{
		"guest_enabled":  cfg.GuestEnabled,
		"field_defaults": cfg.FieldDefaults,
	})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO settings (key, value) VALUES ('guest_visibility', $1::jsonb)
		ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value
	`, payload); err != nil {
		return err
	}

	for nodeID, vis := range cfg.NodeVisibility {
		if _, err := tx.Exec(ctx, `UPDATE nodes SET guest_visible=$2 WHERE id=$1`, nodeID, vis); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM node_guest_override`); err != nil {
		return err
	}
	for nodeID, fields := range cfg.NodeOverrides {
		for field, mode := range fields {
			if mode == model.OverrideInherit {
				continue
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO node_guest_override (node_id, field, mode) VALUES ($1, $2, $3)
			`, nodeID, field, int(mode)); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

// --- Users, Sessions, API Tokens, Audit ---

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*model.User, error) {
	var u model.User
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, password_hash, totp_secret_enc, totp_enabled, must_change_password,
		       role, failed_attempts, locked_until, created_at
		FROM users WHERE username=$1
	`, username).Scan(
		&u.ID, &u.Username, &u.PasswordHash, &u.TOTPSecretEnc, &u.TOTPEnabled,
		&u.MustChangePassword, &u.Role, &u.FailedAttempts, &u.LockedUntil, &u.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &u, err
}

func (s *Store) GetUserByID(ctx context.Context, id int64) (*model.User, error) {
	var u model.User
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, password_hash, totp_secret_enc, totp_enabled, must_change_password,
		       role, failed_attempts, locked_until, created_at
		FROM users WHERE id=$1
	`, id).Scan(
		&u.ID, &u.Username, &u.PasswordHash, &u.TOTPSecretEnc, &u.TOTPEnabled,
		&u.MustChangePassword, &u.Role, &u.FailedAttempts, &u.LockedUntil, &u.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &u, err
}

func (s *Store) RecordLoginFailure(ctx context.Context, userID int64, maxAttempts int, lockDuration time.Duration) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE users SET
			failed_attempts = failed_attempts + 1,
			locked_until = CASE WHEN failed_attempts + 1 >= $2 THEN NOW() + ($3::int || ' seconds')::interval ELSE locked_until END
		WHERE id = $1
	`, userID, maxAttempts, int(lockDuration.Seconds()))
	return err
}

func (s *Store) ClearLoginFailures(ctx context.Context, userID int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE users SET failed_attempts = 0, locked_until = NULL WHERE id = $1`, userID)
	return err
}

func (s *Store) UpdateUserPassword(ctx context.Context, userID int64, passwordHash string) error {
	_, err := s.pool.Exec(ctx, `UPDATE users SET password_hash=$2, must_change_password=FALSE WHERE id=$1`, userID, passwordHash)
	return err
}

func (s *Store) SaveUserTOTP(ctx context.Context, userID int64, secretEnc string, enabled bool) error {
	_, err := s.pool.Exec(ctx, `UPDATE users SET totp_secret_enc=$2, totp_enabled=$3 WHERE id=$1`, userID, secretEnc, enabled)
	return err
}

type Session struct {
	ID        string
	UserID    int64
	CSRFToken string
	IP        string
	UserAgent string
	ExpiresAt time.Time
}

func (s *Store) CreateSession(ctx context.Context, sess Session) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO sessions (id, user_id, csrf_token, ip, user_agent, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, sess.ID, sess.UserID, sess.CSRFToken, sess.IP, sess.UserAgent, sess.ExpiresAt)
	return err
}

func (s *Store) GetSession(ctx context.Context, id string) (*Session, error) {
	var sess Session
	err := s.pool.QueryRow(ctx, `
		SELECT id, user_id, csrf_token, ip, user_agent, expires_at
		FROM sessions WHERE id=$1 AND expires_at > NOW()
	`, id).Scan(&sess.ID, &sess.UserID, &sess.CSRFToken, &sess.IP, &sess.UserAgent, &sess.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &sess, err
}

func (s *Store) DeleteSession(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE id=$1`, id)
	return err
}

func (s *Store) DeleteUserSessionsExcept(ctx context.Context, userID int64, keepSessionID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE user_id=$1 AND id<>$2`, userID, keepSessionID)
	return err
}

func (s *Store) PruneExpiredSessions(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= NOW()`)
	return err
}

func (s *Store) CreateAPIToken(ctx context.Context, t *model.APIToken) error {
	return s.pool.QueryRow(ctx, `
		INSERT INTO api_tokens (name, token_hash, scope, expires_at)
		VALUES ($1, $2, $3, $4) RETURNING id, created_at
	`, t.Name, t.TokenHash, t.Scope, t.ExpiresAt).Scan(&t.ID, &t.CreatedAt)
}

func (s *Store) ListAPITokens(ctx context.Context) ([]model.APIToken, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, scope, last_used_at, expires_at, created_at FROM api_tokens ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.APIToken
	for rows.Next() {
		var t model.APIToken
		if err := rows.Scan(&t.ID, &t.Name, &t.Scope, &t.LastUsedAt, &t.ExpiresAt, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) VerifyAPIToken(ctx context.Context, tokenHash string) (*model.APIToken, error) {
	var t model.APIToken
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, scope, last_used_at, expires_at, created_at
		FROM api_tokens WHERE token_hash=$1 AND (expires_at IS NULL OR expires_at > NOW())
	`, tokenHash).Scan(&t.ID, &t.Name, &t.Scope, &t.LastUsedAt, &t.ExpiresAt, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_, _ = s.pool.Exec(ctx, `UPDATE api_tokens SET last_used_at=NOW() WHERE id=$1`, t.ID)
	return &t, nil
}

func (s *Store) DeleteAPIToken(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM api_tokens WHERE id=$1`, id)
	return err
}

func (s *Store) AddAuditLog(ctx context.Context, actor, action, target, detail, ip string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO audit_logs (actor, action, target, detail, ip)
		VALUES ($1, $2, $3, $4, $5)
	`, actor, action, target, detail, ip)
	return err
}

func (s *Store) ListAuditLogs(ctx context.Context, limit int) ([]model.AuditLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, actor, action, target, detail, ip, created_at
		FROM audit_logs ORDER BY created_at DESC LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.AuditLog
	for rows.Next() {
		var l model.AuditLog
		if err := rows.Scan(&l.ID, &l.Actor, &l.Action, &l.Target, &l.Detail, &l.IP, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

var _ = sql.ErrNoRows
