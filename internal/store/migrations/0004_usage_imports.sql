CREATE TABLE usage_imports (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    format TEXT NOT NULL,
    filename TEXT NOT NULL DEFAULT '',
    device TEXT NOT NULL DEFAULT '',
    label TEXT NOT NULL DEFAULT '',
    instance_id TEXT NOT NULL DEFAULT '',
    generated_at INTEGER NOT NULL DEFAULT 0,
    rows_count INTEGER NOT NULL DEFAULT 0,
    requests_count INTEGER NOT NULL DEFAULT 0,
    prompt_tokens INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    total_tokens INTEGER NOT NULL DEFAULT 0,
    cached_tokens INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0,
    start_day TEXT NOT NULL DEFAULT '',
    end_day TEXT NOT NULL DEFAULT '',
    source_hash TEXT NOT NULL UNIQUE,
    imported_at INTEGER NOT NULL
);

CREATE TABLE usage_import_hourly (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    batch_id INTEGER NOT NULL REFERENCES usage_imports(id) ON DELETE CASCADE,
    bucket_ms INTEGER NOT NULL,
    day TEXT NOT NULL,
    endpoint TEXT NOT NULL DEFAULT 'chat.completions',
    model TEXT NOT NULL,
    requests INTEGER NOT NULL,
    prompt_tokens INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    total_tokens INTEGER NOT NULL DEFAULT 0,
    cached_tokens INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX idx_usage_import_hourly_bucket ON usage_import_hourly(bucket_ms);
CREATE INDEX idx_usage_import_hourly_day ON usage_import_hourly(day);
CREATE INDEX idx_usage_import_hourly_model ON usage_import_hourly(model);
CREATE INDEX idx_usage_import_hourly_batch ON usage_import_hourly(batch_id);
