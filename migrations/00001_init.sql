-- +goose Up
CREATE TABLE IF NOT EXISTS nodes (
    id                  BIGSERIAL PRIMARY KEY,
    uuid                UUID NOT NULL UNIQUE,
    name                TEXT NOT NULL,
    guest_alias         TEXT NOT NULL DEFAULT '',
    secret_hash         TEXT NOT NULL,
    secret_enc          TEXT NOT NULL,
    country_code        VARCHAR(8) NOT NULL DEFAULT '',
    os_id               VARCHAR(64) NOT NULL DEFAULT '',
    os_name             TEXT NOT NULL DEFAULT '',
    kernel              TEXT NOT NULL DEFAULT '',
    arch                VARCHAR(32) NOT NULL DEFAULT '',
    virt                VARCHAR(32) NOT NULL DEFAULT '',
    cpu_model           TEXT NOT NULL DEFAULT '',
    cores               INT NOT NULL DEFAULT 0,
    mem_total           BIGINT NOT NULL DEFAULT 0,
    disk_total          BIGINT NOT NULL DEFAULT 0,
    has_ipv4            BOOLEAN NOT NULL DEFAULT FALSE,
    has_ipv6            BOOLEAN NOT NULL DEFAULT FALSE,
    ipv4                TEXT NOT NULL DEFAULT '',
    ipv6                TEXT NOT NULL DEFAULT '',
    price_cents         BIGINT NOT NULL DEFAULT 0,
    currency            VARCHAR(8) NOT NULL DEFAULT 'USD',
    billing_cycle       VARCHAR(16) NOT NULL DEFAULT 'yearly',
    expire_at           TIMESTAMPTZ,
    auto_renew          BOOLEAN NOT NULL DEFAULT FALSE,
    traffic_quota_bytes BIGINT NOT NULL DEFAULT 0,
    traffic_mode        VARCHAR(8) NOT NULL DEFAULT 'sum',
    reset_day           INT NOT NULL DEFAULT 1,
    timezone            TEXT NOT NULL DEFAULT 'Asia/Shanghai',
    sort_order          INT NOT NULL DEFAULT 0,
    guest_visible       BOOLEAN NOT NULL DEFAULT TRUE,
    enabled             BOOLEAN NOT NULL DEFAULT TRUE,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen_at        TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS traffic_period (
    node_id          BIGINT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    period_start     TIMESTAMPTZ NOT NULL,
    period_end       TIMESTAMPTZ NOT NULL,
    bytes_in         BIGINT NOT NULL DEFAULT 0,
    bytes_out        BIGINT NOT NULL DEFAULT 0,
    last_counter_in  BIGINT NOT NULL DEFAULT 0,
    last_counter_out BIGINT NOT NULL DEFAULT 0,
    boot_id          TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (node_id, period_start)
);

CREATE TABLE IF NOT EXISTS traffic_daily (
    node_id   BIGINT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    date      DATE NOT NULL,
    bytes_in  BIGINT NOT NULL DEFAULT 0,
    bytes_out BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (node_id, date)
);

CREATE TABLE IF NOT EXISTS ping_targets (
    id      BIGSERIAL PRIMARY KEY,
    isp     VARCHAR(8) NOT NULL, -- CT, CU, CM
    name    TEXT NOT NULL,
    host    TEXT NOT NULL,
    port    INT NOT NULL DEFAULT 80,
    method  VARCHAR(8) NOT NULL DEFAULT 'tcp',
    enabled BOOLEAN NOT NULL DEFAULT TRUE
);

CREATE TABLE IF NOT EXISTS node_ping_targets (
    node_id   BIGINT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    target_id BIGINT NOT NULL REFERENCES ping_targets(id) ON DELETE CASCADE,
    PRIMARY KEY (node_id, target_id)
);

CREATE TABLE IF NOT EXISTS ping_daily (
    node_id  BIGINT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    isp      VARCHAR(8) NOT NULL,
    date     DATE NOT NULL,
    avg_ms   DOUBLE PRECISION NOT NULL DEFAULT 0,
    p95_ms   DOUBLE PRECISION NOT NULL DEFAULT 0,
    loss_pct DOUBLE PRECISION NOT NULL DEFAULT 0,
    samples  INT NOT NULL DEFAULT 0,
    PRIMARY KEY (node_id, isp, date)
);

CREATE TABLE IF NOT EXISTS uptime_daily (
    node_id        BIGINT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    date           DATE NOT NULL,
    online_seconds INT NOT NULL DEFAULT 0,
    PRIMARY KEY (node_id, date)
);

CREATE TABLE IF NOT EXISTS alert_rules (
    id             BIGSERIAL PRIMARY KEY,
    name           TEXT NOT NULL,
    type           VARCHAR(32) NOT NULL,
    threshold      DOUBLE PRECISION NOT NULL DEFAULT 0,
    duration_count INT NOT NULL DEFAULT 3,
    recover_count  INT NOT NULL DEFAULT 2,
    silence_sec    INT NOT NULL DEFAULT 1800,
    level          VARCHAR(16) NOT NULL DEFAULT 'critical',
    enabled        BOOLEAN NOT NULL DEFAULT TRUE
);

CREATE TABLE IF NOT EXISTS alert_events (
    id          BIGSERIAL PRIMARY KEY,
    node_id     BIGINT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    type        VARCHAR(32) NOT NULL,
    level       VARCHAR(16) NOT NULL,
    message     TEXT NOT NULL,
    started_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_alert_events_node_open ON alert_events(node_id, type) WHERE resolved_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_alert_events_started ON alert_events(started_at DESC);

CREATE TABLE IF NOT EXISTS notify_channels (
    id               BIGSERIAL PRIMARY KEY,
    name             TEXT NOT NULL,
    type             VARCHAR(16) NOT NULL, -- telegram, webhook
    config_encrypted TEXT NOT NULL,
    enabled          BOOLEAN NOT NULL DEFAULT TRUE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS exchange_rates (
    currency    VARCHAR(8) PRIMARY KEY,
    rate_to_usd DOUBLE PRECISION NOT NULL,
    fetched_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS settings (
    key   TEXT PRIMARY KEY,
    value JSONB NOT NULL
);

CREATE TABLE IF NOT EXISTS node_guest_override (
    node_id BIGINT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    field   VARCHAR(64) NOT NULL,
    mode    SMALLINT NOT NULL DEFAULT 0, -- 0 inherit, 1 show, 2 hide
    PRIMARY KEY (node_id, field)
);

CREATE TABLE IF NOT EXISTS users (
    id                   BIGSERIAL PRIMARY KEY,
    username             VARCHAR(64) NOT NULL UNIQUE,
    password_hash        TEXT NOT NULL,
    totp_secret_enc      TEXT NOT NULL DEFAULT '',
    totp_enabled         BOOLEAN NOT NULL DEFAULT FALSE,
    must_change_password BOOLEAN NOT NULL DEFAULT TRUE,
    role                 VARCHAR(16) NOT NULL DEFAULT 'admin',
    failed_attempts      INT NOT NULL DEFAULT 0,
    locked_until         TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS sessions (
    id         TEXT PRIMARY KEY,
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    csrf_token TEXT NOT NULL,
    ip         TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT '',
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);

CREATE TABLE IF NOT EXISTS api_tokens (
    id           BIGSERIAL PRIMARY KEY,
    name         TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    scope        VARCHAR(16) NOT NULL DEFAULT 'read',
    last_used_at TIMESTAMPTZ,
    expires_at   TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS audit_logs (
    id         BIGSERIAL PRIMARY KEY,
    actor      TEXT NOT NULL,
    action     TEXT NOT NULL,
    target     TEXT NOT NULL DEFAULT '',
    detail     TEXT NOT NULL DEFAULT '',
    ip         TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_audit_logs_created ON audit_logs(created_at DESC);

-- Built-in default three-network (CT/CU/CM) TCP ping targets (customizable in admin panel)
INSERT INTO ping_targets (isp, name, host, port, method, enabled)
SELECT * FROM (VALUES
    ('CT', '广州电信', 'gd.189.cn', 443, 'tcp', TRUE),
    ('CU', '北京联通', 'www.chinaunicom.com.cn', 443, 'tcp', TRUE),
    ('CM', '上海移动', 'sh.10086.cn', 443, 'tcp', TRUE)
) AS v(isp, name, host, port, method, enabled)
WHERE NOT EXISTS (SELECT 1 FROM ping_targets);

-- Default alert rules
INSERT INTO alert_rules (name, type, threshold, duration_count, recover_count, silence_sec, level, enabled)
SELECT * FROM (VALUES
    ('节点离线', 'offline', 30, 3, 2, 1800, 'critical', TRUE),
    ('节点数据异常', 'anomaly', 1, 3, 2, 1800, 'critical', TRUE),
    ('CPU 持续高负载', 'cpu', 90, 15, 3, 1800, 'warning', TRUE),
    ('内存占用过高', 'mem', 95, 5, 3, 1800, 'warning', TRUE),
    ('磁盘空间不足', 'disk', 90, 3, 2, 3600, 'critical', TRUE),
    ('流量配额预警 80%', 'traffic', 80, 1, 1, 86400, 'warning', TRUE),
    ('流量配额告警 95%', 'traffic', 95, 1, 1, 43200, 'critical', TRUE),
    ('节点即将到期', 'expire', 7, 1, 1, 86400, 'warning', TRUE)
) AS r(name, type, threshold, duration_count, recover_count, silence_sec, level, enabled)
WHERE NOT EXISTS (SELECT 1 FROM alert_rules);

-- +goose Down
DROP TABLE IF EXISTS audit_logs;
DROP TABLE IF EXISTS api_tokens;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS node_guest_override;
DROP TABLE IF EXISTS settings;
DROP TABLE IF EXISTS exchange_rates;
DROP TABLE IF EXISTS notify_channels;
DROP TABLE IF EXISTS alert_events;
DROP TABLE IF EXISTS alert_rules;
DROP TABLE IF EXISTS uptime_daily;
DROP TABLE IF EXISTS ping_daily;
DROP TABLE IF EXISTS node_ping_targets;
DROP TABLE IF EXISTS ping_targets;
DROP TABLE IF EXISTS traffic_daily;
DROP TABLE IF EXISTS traffic_period;
DROP TABLE IF EXISTS nodes;
