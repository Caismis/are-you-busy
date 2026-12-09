package store

// migrations 按顺序执行，索引 i 对应 schema 版本 i+1。
// 修改表结构必须新增一条迁移，不要改历史条目。
var migrations = []string{
	// v1: 初始表结构
	`
CREATE TABLE IF NOT EXISTS raw_signals (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    device_id   TEXT NOT NULL,
    platform    TEXT NOT NULL,
    observed_at TEXT NOT NULL,
    received_at TEXT NOT NULL,
    payload     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_raw_signals_device_time ON raw_signals(device_id, observed_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_raw_signals_time ON raw_signals(observed_at);

CREATE TABLE IF NOT EXISTS devices (
    device_id        TEXT PRIMARY KEY,
    platform         TEXT NOT NULL,
    first_seen_at    TEXT NOT NULL,
    last_seen_at     TEXT NOT NULL,
    last_observed_at TEXT NOT NULL,
    last_payload     TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS status_snapshots (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    computed_at TEXT NOT NULL,
    state       TEXT NOT NULL,
    source      TEXT NOT NULL,
    payload     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_status_snapshots_time ON status_snapshots(computed_at DESC);

CREATE TABLE IF NOT EXISTS explicit_states (
    id               TEXT PRIMARY KEY,
    agent            TEXT NOT NULL DEFAULT '',
    state            TEXT NOT NULL,
    interruptibility REAL NOT NULL,
    note             TEXT NOT NULL DEFAULT '',
    until_at         TEXT,
    created_at       TEXT NOT NULL,
    cleared_at       TEXT
);
CREATE INDEX IF NOT EXISTS idx_explicit_states_active ON explicit_states(cleared_at, created_at DESC);

CREATE TABLE IF NOT EXISTS focus_timers (
    id               TEXT PRIMARY KEY,
    label            TEXT NOT NULL DEFAULT '',
    duration_seconds INTEGER NOT NULL,
    started_at       TEXT NOT NULL,
    expected_end_at  TEXT NOT NULL,
    state            TEXT NOT NULL,
    created_at       TEXT NOT NULL,
    ended_at         TEXT
);
CREATE INDEX IF NOT EXISTS idx_focus_timers_active ON focus_timers(state, expected_end_at);

CREATE TABLE IF NOT EXISTS notifications (
    id              TEXT PRIMARY KEY,
    source_agent    TEXT NOT NULL,
    title           TEXT NOT NULL,
    body            TEXT NOT NULL DEFAULT '',
    priority        TEXT NOT NULL,
    delivery_policy TEXT NOT NULL,
    category        TEXT NOT NULL DEFAULT '',
    state           TEXT NOT NULL,
    target_device   TEXT NOT NULL DEFAULT '',
    deliver_after   TEXT,
    expires_at      TEXT,
    scheduled_for   TEXT,
    delivered_at    TEXT,
    read_at         TEXT,
    dismissed_at    TEXT,
    attempts        INTEGER NOT NULL DEFAULT 0,
    last_error      TEXT NOT NULL DEFAULT '',
    metadata        TEXT,
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_notifications_state ON notifications(state, created_at);
CREATE INDEX IF NOT EXISTS idx_notifications_agent ON notifications(source_agent, created_at DESC);

CREATE TABLE IF NOT EXISTS agents (
    agent_id     TEXT PRIMARY KEY,
    name         TEXT NOT NULL DEFAULT '',
    platform     TEXT NOT NULL DEFAULT '',
    description  TEXT NOT NULL DEFAULT '',
    capabilities TEXT,
    created_at   TEXT NOT NULL,
    last_seen_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS messages (
    id         TEXT PRIMARY KEY,
    from_agent TEXT NOT NULL,
    to_agent   TEXT NOT NULL,
    subject    TEXT NOT NULL DEFAULT '',
    body       TEXT NOT NULL,
    state      TEXT NOT NULL,
    created_at TEXT NOT NULL,
    read_at    TEXT,
    metadata   TEXT
);
CREATE INDEX IF NOT EXISTS idx_messages_inbox ON messages(to_agent, state, created_at DESC);
`,

	// v2: Agent 凭证（远程 MCP 接入的唯一身份来源）。
	//
	// 与设备凭证（/api/v1/* 用的 AGW_TOKEN 环境变量）完全分开：本表只服务
	// MCP 传输层，两套凭证互不通用。只存 sha256(token) 的十六进制，不存明文。
	v2AgentCredentials,

	// v3: 显式区分「server 已发放」和「客户端已确认」。
	// 只靠 updated_at == delivered_at 会把无关字段更新误当成确认。
	v3NotificationDeliveryConfirmation,

	// v4: 给 v2 遗留的未确认 delivered 行保留一次恢复重试。
	v4LegacyDeliveryRetryBudget,

	// v5: 让 pending claim 按索引直接取得优先级顺序，避免每台设备拉取都临时排序整段队列。
	v5NotificationClaimOrder,
}

// v2AgentCredentials 建表语句单独成常量，便于测试描述 schema。
//
//   - token_hash 唯一：防止同一 token 被绑到两个 Agent；
//   - 「每个 Agent 同一时刻只有一条有效凭证」由 partial unique index 保证，而不是
//     agent_id 上的普通 UNIQUE：轮换时旧记录要保留（带 revoked_at）用于审计，
//     普通唯一约束会把历史行也挡住；
//   - revoked_at 非空表示已撤销，撤销后的凭证查询时不再返回；
//   - last_used_at 初始为创建时间，认证成功时刷新。
const v2AgentCredentials = `
CREATE TABLE IF NOT EXISTS agent_credentials (
    id           TEXT PRIMARY KEY,
    agent_id     TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    created_at   TEXT NOT NULL,
    last_used_at TEXT NOT NULL,
    revoked_at   TEXT
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_agent_credentials_active_agent
    ON agent_credentials(agent_id) WHERE revoked_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_agent_credentials_agent ON agent_credentials(agent_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_agent_credentials_revoked ON agent_credentials(revoked_at, created_at DESC);
`

const v3NotificationDeliveryConfirmation = `
ALTER TABLE notifications ADD COLUMN delivery_confirmed_at TEXT;
CREATE INDEX IF NOT EXISTS idx_notifications_unconfirmed
    ON notifications(state, delivery_confirmed_at, delivered_at);
`

// v4: v2 无法区分「第五次领取后成功 ACK」和「领取后死亡」：旧 ACK 没有确认标记。
// 升级后给这些 delivered 行保留一次恢复重试（最多仍是五次尝试），避免把可能
// 未送达的第五条直接判成 expired；代价是少数已成功通知会由客户端去重一次。
// 独立成 v4：v3 已经可能运行在 review/测试数据库上，迁移历史不能原地改写。
const v4LegacyDeliveryRetryBudget = `
UPDATE notifications SET attempts = MIN(attempts, 4)
WHERE state = 'delivered' AND delivery_confirmed_at IS NULL;
`

// v5: generated columns 让索引键始终和 state/priority 同步，写路径不需要额外维护两份事实。
// claimable 只表示 queued/scheduled；priority_rank 把四个优先级映射成可索引的整数。
const v5NotificationClaimOrder = `
ALTER TABLE notifications ADD COLUMN priority_rank INTEGER GENERATED ALWAYS AS (
  CASE priority WHEN 'urgent' THEN 4 WHEN 'high' THEN 3 WHEN 'normal' THEN 2 WHEN 'low' THEN 1 ELSE 0 END
) VIRTUAL;
ALTER TABLE notifications ADD COLUMN claimable INTEGER GENERATED ALWAYS AS (
  state IN ('queued', 'scheduled')
) VIRTUAL;
CREATE INDEX IF NOT EXISTS idx_notifications_claim_order
    ON notifications(claimable, priority_rank DESC, created_at);
`
