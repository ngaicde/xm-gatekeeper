
CREATE TABLE cap_sessions (
 request_id TEXT PRIMARY KEY REFERENCES join_requests(id) ON DELETE CASCADE,
 ticket_hash TEXT UNIQUE NOT NULL,
 expires_at INTEGER NOT NULL,
 challenge_count INTEGER NOT NULL DEFAULT 0,
 last_challenge_at INTEGER NOT NULL DEFAULT 0,
 passed_at INTEGER
);
CREATE TABLE cap_nonces (hash TEXT PRIMARY KEY, expires_at INTEGER NOT NULL);
