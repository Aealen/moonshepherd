-- 牧云 Herd SQLite schema（docs/01 §7 + docs/04 §2.2 + docs/06 §2.5）
-- 约定：所有时间戳为 Unix 秒；JSON 字段以 TEXT 存储。

CREATE TABLE IF NOT EXISTS users (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    username      TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    totp_secret   TEXT,
    role          TEXT NOT NULL DEFAULT 'admin',
    created_at    INTEGER NOT NULL
);

-- 节点表：credential_enc 为 AES-256-GCM 加密的 node_secret（docs/05 §3.4）
CREATE TABLE IF NOT EXISTS nodes (
    id             TEXT PRIMARY KEY,          -- n_ 前缀 UUID
    name           TEXT NOT NULL,
    agent_version  TEXT NOT NULL DEFAULT '',
    proto_version  TEXT NOT NULL DEFAULT '',
    os_name        TEXT NOT NULL DEFAULT '',
    os_version     TEXT NOT NULL DEFAULT '',
    os_arch        TEXT NOT NULL DEFAULT '',
    cpu_model      TEXT NOT NULL DEFAULT '',  -- CPU 型号(hello OSInfo 扩展)
    cpu_cores      INTEGER NOT NULL DEFAULT 0,-- 物理核心数
    virt           TEXT NOT NULL DEFAULT '',  -- 虚拟化类型(kvm/docker/lxc/物理机...)
    kernel_version TEXT NOT NULL DEFAULT '',  -- 内核版本
    net_ifaces     TEXT NOT NULL DEFAULT '[]', -- 网卡与地址列表 JSON(心跳刷新)
    hostname       TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'offline', -- online/offline/pending→注册成功即 online
    enabled        INTEGER NOT NULL DEFAULT 1,
    last_seen      INTEGER NOT NULL DEFAULT 0,
    tags           TEXT NOT NULL DEFAULT '[]',
    capabilities   TEXT NOT NULL DEFAULT '[]',
    credential_enc TEXT NOT NULL,
    created_at     INTEGER NOT NULL
);

-- 一次性注册 Token（只存哈希，docs/04 §2.2）
CREATE TABLE IF NOT EXISTS registration_tokens (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    token_hash TEXT NOT NULL UNIQUE,
    note       TEXT NOT NULL DEFAULT '',
    status     TEXT NOT NULL DEFAULT 'active', -- active/used/revoked
    node_id    TEXT,                           -- 使用后回填
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);

-- 应用清单（每次全量探测覆盖式更新该节点该探测器行）
CREATE TABLE IF NOT EXISTS app_inventory (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    node_id     TEXT NOT NULL,
    probe_name  TEXT NOT NULL,
    app_name    TEXT NOT NULL,
    app_type    TEXT NOT NULL,
    version     TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'unknown',
    detail      TEXT NOT NULL DEFAULT '{}',
    detected_at INTEGER NOT NULL,
    UNIQUE (node_id, probe_name, app_name)
);
CREATE INDEX IF NOT EXISTS idx_app_node ON app_inventory (node_id);
CREATE INDEX IF NOT EXISTS idx_app_type ON app_inventory (app_type);

-- 指令审计（不可删除）
CREATE TABLE IF NOT EXISTS commands (
    id          TEXT PRIMARY KEY,             -- c_ 前缀 UUID
    node_id     TEXT NOT NULL,
    parent_id   TEXT NOT NULL DEFAULT '',     -- 批量下发组 ID(同批次子指令共享;单发为空串)
    type        TEXT NOT NULL,
    payload     TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT 'pending', -- pending/sent/running/success/failed/expired/lost
    stdout      TEXT NOT NULL DEFAULT '',
    stderr      TEXT NOT NULL DEFAULT '',
    truncated   INTEGER NOT NULL DEFAULT 0,
    exit_code   INTEGER,
    stages      TEXT NOT NULL DEFAULT '[]',
    error       TEXT NOT NULL DEFAULT '',
    timeout_s   INTEGER NOT NULL DEFAULT 120,
    created_by  TEXT NOT NULL,
    created_at  INTEGER NOT NULL,
    sent_at     INTEGER NOT NULL DEFAULT 0,
    finished_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_cmd_node ON commands (node_id, created_at);
CREATE INDEX IF NOT EXISTS idx_cmd_parent ON commands (parent_id) WHERE parent_id != '';
CREATE INDEX IF NOT EXISTS idx_cmd_status ON commands (status);

-- 配置目标：node × app_type × target_path（docs/06 §2.5）
CREATE TABLE IF NOT EXISTS config_targets (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    node_id     TEXT NOT NULL,
    app_type    TEXT NOT NULL,
    target_path TEXT NOT NULL,
    created_at  INTEGER NOT NULL,
    UNIQUE (node_id, app_type, target_path)
);

-- 配置版本历史（draft/applied/rolled_back）
CREATE TABLE IF NOT EXISTS config_versions (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    target_id    INTEGER NOT NULL REFERENCES config_targets (id),
    content      TEXT NOT NULL,
    checksum     TEXT NOT NULL,
    status       TEXT NOT NULL DEFAULT 'draft',
    command_id   TEXT NOT NULL DEFAULT '',
    apply_result TEXT NOT NULL DEFAULT '{}',
    created_by   TEXT NOT NULL,
    created_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_cfgv_target ON config_versions (target_id, created_at);

-- 资源快照时序（按保留策略清理，默认 7 天）
CREATE TABLE IF NOT EXISTS metrics (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    node_id    TEXT NOT NULL,
    ts         INTEGER NOT NULL,
    cpu        REAL NOT NULL DEFAULT 0,
    mem_used   INTEGER NOT NULL DEFAULT 0,
    mem_total  INTEGER NOT NULL DEFAULT 0,
    disk_used  INTEGER NOT NULL DEFAULT 0,
    disk_total INTEGER NOT NULL DEFAULT 0,
    net_rx     REAL NOT NULL DEFAULT 0,
    net_tx     REAL NOT NULL DEFAULT 0,
    load1      REAL NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_metrics_node ON metrics (node_id, ts);
-- 牧群吞吐时序按 ts 窗口过滤聚合(net-series),独立于 node 前导索引
CREATE INDEX IF NOT EXISTS idx_metrics_ts ON metrics (ts);

-- 面板侧操作审计（不可删除）
CREATE TABLE IF NOT EXISTS audit_logs (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL DEFAULT 0,
    username   TEXT NOT NULL DEFAULT '',
    action     TEXT NOT NULL,
    target     TEXT NOT NULL DEFAULT '',
    detail     TEXT NOT NULL DEFAULT '{}',
    ip         TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_time ON audit_logs (created_at);

-- MCP Keys(docs/07 §8):hash 存储,明文仅创建时返回一次
CREATE TABLE IF NOT EXISTS mcp_keys (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT NOT NULL UNIQUE,
    key_hash    TEXT NOT NULL UNIQUE,        -- sha256 hex
    scopes      TEXT NOT NULL DEFAULT '[]',  -- JSON: ["read","logs",...]
    node_scope  TEXT NOT NULL DEFAULT 'all', -- 'all' 或 JSON 数组 ["n_xxx"]
    enabled     INTEGER NOT NULL DEFAULT 1,
    last_used   INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL
);

-- 告警全局配置：仅保存加密后的 SMTP 密码；单例 id 固定为 1。
CREATE TABLE IF NOT EXISTS global_alert_settings (
    id                    INTEGER PRIMARY KEY CHECK (id = 1),
    enabled               INTEGER NOT NULL DEFAULT 0,
    smtp_host             TEXT NOT NULL DEFAULT '',
    smtp_port             INTEGER NOT NULL DEFAULT 587,
    smtp_security         TEXT NOT NULL DEFAULT 'starttls',
    smtp_username         TEXT NOT NULL DEFAULT '',
    smtp_from             TEXT NOT NULL DEFAULT '',
    smtp_recipients       TEXT NOT NULL DEFAULT '[]',
    smtp_password_enc     TEXT NOT NULL DEFAULT '',
    cpu_threshold_pct     REAL NOT NULL DEFAULT 85,
    mem_threshold_pct     REAL NOT NULL DEFAULT 90,
    disk_threshold_pct    REAL NOT NULL DEFAULT 90,
    consecutive_samples   INTEGER NOT NULL DEFAULT 2,
    send_recovery         INTEGER NOT NULL DEFAULT 1,
    updated_at            INTEGER NOT NULL DEFAULT 0
);

-- 节点级阈值覆盖：NULL 表示继承全局值。
CREATE TABLE IF NOT EXISTS node_alert_overrides (
    node_id            TEXT PRIMARY KEY REFERENCES nodes (id) ON DELETE CASCADE,
    enabled            INTEGER,
    cpu_threshold_pct  REAL,
    mem_threshold_pct  REAL,
    disk_threshold_pct REAL,
    updated_at         INTEGER NOT NULL DEFAULT 0
);

-- 资源历史快照对应的各挂载点磁盘数据。
CREATE TABLE IF NOT EXISTS metric_disks (
    metric_id  INTEGER NOT NULL REFERENCES metrics (id) ON DELETE CASCADE,
    path       TEXT NOT NULL,
    used_bytes INTEGER NOT NULL DEFAULT 0,
    total_bytes INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (metric_id, path)
);
CREATE INDEX IF NOT EXISTS idx_metric_disks_path ON metric_disks (path);

-- 自定义指标定义(节点级命令探测:Agent 随心跳执行命令,stdout 首个数值即指标值)。
CREATE TABLE IF NOT EXISTS node_custom_metrics (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    node_id    TEXT NOT NULL,
    key        TEXT NOT NULL,
    name       TEXT NOT NULL,
    command    TEXT NOT NULL,
    unit       TEXT NOT NULL DEFAULT '',
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0,
    UNIQUE (node_id, key)
);

-- 自定义指标历史序列(与 metrics 行关联,随保留策略级联清理)。
CREATE TABLE IF NOT EXISTS metric_custom (
    metric_id INTEGER NOT NULL REFERENCES metrics (id) ON DELETE CASCADE,
    key       TEXT NOT NULL,
    value     REAL NOT NULL,
    PRIMARY KEY (metric_id, key)
);
CREATE INDEX IF NOT EXISTS idx_metric_custom_key ON metric_custom (key);

-- 线路探测结果(每次探测整体覆盖;hops 为各目标逐跳明细)。
CREATE TABLE IF NOT EXISTS node_routes (
    node_id   TEXT PRIMARY KEY,
    lines     TEXT NOT NULL DEFAULT '[]', -- 判定出的线路标签数组 JSON
    hops      TEXT NOT NULL DEFAULT '[]', -- 各目标逐跳明细 JSON
    raw       TEXT NOT NULL DEFAULT '',   -- tracepath 原文(排障用)
    probed_at INTEGER NOT NULL DEFAULT 0
);

-- 面板级 KV 偏好(概览卡片顺序等,JSON 值)。
CREATE TABLE IF NOT EXISTS panel_kv (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at INTEGER NOT NULL DEFAULT 0
);

-- IP→ASN 判定缓存(在线查询一次,永久复用;面板侧线路探测用)。
CREATE TABLE IF NOT EXISTS ip_asn_cache (
    ip         TEXT PRIMARY KEY,
    asn        INTEGER NOT NULL DEFAULT 0,
    org        TEXT NOT NULL DEFAULT '',
    source     TEXT NOT NULL DEFAULT '', -- rule=内置规则表 / cymru=DNS 查询
    queried_at INTEGER NOT NULL DEFAULT 0
);

-- 新版心跳的指标有效性；旧行没有关联记录时由读取方按未知处理。
CREATE TABLE IF NOT EXISTS metric_alert_validity (
    metric_id INTEGER PRIMARY KEY REFERENCES metrics (id) ON DELETE CASCADE,
    cpu_valid INTEGER NOT NULL DEFAULT 0,
    mem_valid INTEGER NOT NULL DEFAULT 0,
    disk_valid INTEGER NOT NULL DEFAULT 0
);

-- 告警状态按节点与指标键独立追踪；状态变更事件与状态更新在同一事务提交。
CREATE TABLE IF NOT EXISTS alert_states (
    node_id        TEXT NOT NULL REFERENCES nodes (id) ON DELETE CASCADE,
    alert_key      TEXT NOT NULL,
    active         INTEGER NOT NULL DEFAULT 0,
    over_count     INTEGER NOT NULL DEFAULT 0,
    last_sample_ts INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (node_id, alert_key)
);
CREATE INDEX IF NOT EXISTS idx_alert_states_active ON alert_states (active, node_id);

-- 每节点告警扫描游标，工作进程崩溃后可继续补扫。
CREATE TABLE IF NOT EXISTS alert_metric_cursors (
    node_id        TEXT PRIMARY KEY REFERENCES nodes (id) ON DELETE CASCADE,
    last_sample_ts INTEGER NOT NULL DEFAULT 0
);

-- SMTP 发送 outbox：保留已发送记录，失败时延迟重试。
CREATE TABLE IF NOT EXISTS alert_outbox (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    node_id          TEXT NOT NULL,
    alert_key        TEXT NOT NULL,
    kind             TEXT NOT NULL CHECK (kind IN ('triggered', 'recovered')),
    value_pct        REAL NOT NULL,
    threshold_pct    REAL NOT NULL,
    created_at       INTEGER NOT NULL,
    attempts         INTEGER NOT NULL DEFAULT 0,
    next_attempt_at  INTEGER NOT NULL DEFAULT 0,
    last_error       TEXT NOT NULL DEFAULT '',
    sent_at          INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_alert_outbox_pending ON alert_outbox (sent_at, next_attempt_at, id);

-- 面板访问安全设置：单例。access_mode 取 require_tls / lan_plaintext / allow_plaintext。
-- plaintext_cidrs 为明文字段: JSON 数组,留空=该档位默认最大范围;
-- 仅影响"是否接受明文访问",不负责启用 HTTPS;证书仍需 TLS 参数或前置反代。
CREATE TABLE IF NOT EXISTS server_settings (
    id              INTEGER PRIMARY KEY CHECK (id = 1),
    access_mode     TEXT NOT NULL DEFAULT 'require_tls',
    plaintext_cidrs TEXT NOT NULL DEFAULT '[]',
    updated_at      INTEGER NOT NULL DEFAULT 0
);
