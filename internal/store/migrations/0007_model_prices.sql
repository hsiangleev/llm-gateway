CREATE TABLE model_prices (
    provider TEXT NOT NULL,
    model TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    input_per_million REAL NOT NULL,
    output_per_million REAL NOT NULL,
    cache_read_per_million REAL,
    cache_write_per_million REAL,
    currency TEXT NOT NULL DEFAULT 'USD',
    synced_at INTEGER NOT NULL,
    PRIMARY KEY (provider, model)
);

CREATE TABLE resolved_model_prices (
    model TEXT PRIMARY KEY,
    provider TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    input_per_million REAL NOT NULL,
    output_per_million REAL NOT NULL,
    cache_read_per_million REAL NOT NULL,
    cache_write_per_million REAL NOT NULL,
    currency TEXT NOT NULL DEFAULT 'USD',
    synced_at INTEGER NOT NULL
);

CREATE TABLE pricing_meta (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    source TEXT NOT NULL DEFAULT '',
    source_url TEXT NOT NULL DEFAULT '',
    synced_at INTEGER NOT NULL DEFAULT 0,
    provider_count INTEGER NOT NULL DEFAULT 0,
    model_count INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT '',
    error TEXT NOT NULL DEFAULT ''
);

INSERT OR IGNORE INTO pricing_meta(id, source, source_url) VALUES(1, 'models.dev', 'https://models.dev/api.json');
