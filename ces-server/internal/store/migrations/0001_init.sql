CREATE TABLE settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE machines (
    id TEXT PRIMARY KEY,
    install_id TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    hostname TEXT NOT NULL DEFAULT '',
    os TEXT NOT NULL,
    arch TEXT NOT NULL,
    client_version TEXT NOT NULL DEFAULT '',
    group_name TEXT NOT NULL DEFAULT '',
    last_seen_at TEXT,
    last_sync_status TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE device_tokens (
    id TEXT PRIMARY KEY,
    token_hash TEXT NOT NULL UNIQUE,
    token_prefix TEXT NOT NULL,
    name TEXT NOT NULL DEFAULT '',
    group_name TEXT NOT NULL DEFAULT '',
    machine_id TEXT REFERENCES machines(id) ON DELETE SET NULL,
    created_at TEXT NOT NULL,
    last_used_at TEXT,
    revoked_at TEXT
);
CREATE INDEX idx_device_tokens_machine ON device_tokens(machine_id);

CREATE TABLE tools (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL DEFAULT 'tool',
    name TEXT NOT NULL UNIQUE,
    driver TEXT NOT NULL,
    source_json TEXT NOT NULL,
    install_json TEXT NOT NULL,
    track TEXT NOT NULL DEFAULT 'latest',
    channel TEXT NOT NULL DEFAULT 'stable',
    enabled INTEGER NOT NULL DEFAULT 1,
    target_mode TEXT NOT NULL DEFAULT 'all',
    desired_version_id TEXT REFERENCES tool_versions(id) ON DELETE SET NULL,
    last_checked_at TEXT,
    last_check_status TEXT NOT NULL DEFAULT '',
    last_check_error TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE INDEX idx_tools_kind ON tools(kind);

CREATE TABLE tool_targets (
    tool_id TEXT NOT NULL REFERENCES tools(id) ON DELETE CASCADE,
    target_type TEXT NOT NULL CHECK (target_type IN ('machine', 'group')),
    target_id TEXT NOT NULL,
    PRIMARY KEY (tool_id, target_type, target_id)
);

CREATE TABLE tool_versions (
    id TEXT PRIMARY KEY,
    tool_id TEXT NOT NULL REFERENCES tools(id) ON DELETE CASCADE,
    version TEXT NOT NULL,
    upstream_tag TEXT NOT NULL DEFAULT '',
    upstream_url TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'ready',
    block_reason TEXT NOT NULL DEFAULT '',
    discovered_at TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (tool_id, version)
);
CREATE INDEX idx_tool_versions_tool ON tool_versions(tool_id);

CREATE TABLE tool_assets (
    id TEXT PRIMARY KEY,
    version_id TEXT NOT NULL REFERENCES tool_versions(id) ON DELETE CASCADE,
    os TEXT NOT NULL,
    arch TEXT NOT NULL,
    url TEXT NOT NULL,
    filename TEXT NOT NULL DEFAULT '',
    sha256 TEXT NOT NULL DEFAULT '',
    size INTEGER NOT NULL DEFAULT 0,
    format TEXT NOT NULL DEFAULT '',
    entry TEXT NOT NULL DEFAULT '',
    UNIQUE (version_id, os, arch)
);

CREATE TABLE desired_states (
    id TEXT PRIMARY KEY,
    machine_id TEXT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    payload_json TEXT NOT NULL
);
CREATE INDEX idx_desired_states_machine ON desired_states(machine_id, created_at DESC);

CREATE TABLE sync_runs (
    id TEXT PRIMARY KEY,
    state_id TEXT NOT NULL UNIQUE REFERENCES desired_states(id) ON DELETE CASCADE,
    machine_id TEXT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    trigger TEXT NOT NULL DEFAULT 'sync',
    status TEXT NOT NULL DEFAULT 'pending',
    started_at TEXT NOT NULL,
    finished_at TEXT
);
CREATE INDEX idx_sync_runs_machine ON sync_runs(machine_id, started_at DESC);

CREATE TABLE sync_results (
    id TEXT PRIMARY KEY,
    state_id TEXT NOT NULL REFERENCES desired_states(id) ON DELETE CASCADE,
    sync_run_id TEXT NOT NULL REFERENCES sync_runs(id) ON DELETE CASCADE,
    machine_id TEXT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    surface TEXT NOT NULL,
    kind TEXT NOT NULL,
    item_id TEXT NOT NULL,
    action TEXT NOT NULL,
    status TEXT NOT NULL,
    from_version TEXT NOT NULL DEFAULT '',
    to_version TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE (state_id, surface, kind, item_id)
);
CREATE INDEX idx_sync_results_machine ON sync_results(machine_id, created_at DESC);

CREATE TABLE machine_inventory (
    machine_id TEXT NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    item_id TEXT NOT NULL,
    version TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    managed INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (machine_id, kind, item_id)
);

CREATE TABLE audit_events (
    id TEXT PRIMARY KEY,
    actor TEXT NOT NULL,
    action TEXT NOT NULL,
    entity_type TEXT NOT NULL,
    entity_id TEXT NOT NULL,
    summary TEXT NOT NULL DEFAULT '',
    detail_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL
);
CREATE INDEX idx_audit_events_created ON audit_events(created_at DESC);

CREATE TABLE admin_sessions (
    session_hash TEXT PRIMARY KEY,
    csrf_token TEXT NOT NULL,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL
);
