ALTER TABLE admins ADD COLUMN webauthn_user_handle TEXT NOT NULL DEFAULT '';

CREATE TABLE webauthn_credentials (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    credential_id TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    credential_enc TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    last_used_at INTEGER
);

CREATE TABLE webauthn_ceremonies (
    ceremony_id TEXT PRIMARY KEY,
    session_id INTEGER NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    purpose TEXT NOT NULL CHECK (purpose IN ('login', 'register')),
    payload_enc TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);

CREATE INDEX idx_webauthn_ceremonies_session ON webauthn_ceremonies(session_id, purpose);
CREATE INDEX idx_webauthn_ceremonies_expires ON webauthn_ceremonies(expires_at);
