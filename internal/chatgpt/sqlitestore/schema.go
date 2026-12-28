package sqlitestore

// schema aman dijalankan berulang. Waktu = detik Unix, 0 = belum pernah.
// Kolom hash berisi SHA-256; rahasia aslinya tidak pernah disimpan.
const schema = `
CREATE TABLE IF NOT EXISTS chatgpt_oauth_clients (
	id            TEXT PRIMARY KEY,
	secret_hash   TEXT NOT NULL DEFAULT '',
	name          TEXT NOT NULL DEFAULT '',
	redirect_uris TEXT NOT NULL,
	auth_method   TEXT NOT NULL,
	registered_ip TEXT NOT NULL DEFAULT '',
	created_at    INTEGER NOT NULL,
	last_used_at  INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS chatgpt_oauth_grants (
	id             TEXT PRIMARY KEY,
	client_id      TEXT NOT NULL,
	user_id        TEXT NOT NULL,
	user_version   TEXT NOT NULL,
	scope          TEXT NOT NULL,
	resource       TEXT NOT NULL,
	created_at     INTEGER NOT NULL,
	last_used_at   INTEGER NOT NULL DEFAULT 0,
	revoked_at     INTEGER NOT NULL DEFAULT 0,
	revoked_reason TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS chatgpt_oauth_grants_client ON chatgpt_oauth_grants(client_id);

CREATE TABLE IF NOT EXISTS chatgpt_oauth_codes (
	hash           TEXT PRIMARY KEY,
	grant_id       TEXT NOT NULL,
	redirect_uri   TEXT NOT NULL,
	code_challenge TEXT NOT NULL,
	created_at     INTEGER NOT NULL,
	expires_at     INTEGER NOT NULL,
	used_at        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS chatgpt_oauth_codes_grant ON chatgpt_oauth_codes(grant_id);

CREATE TABLE IF NOT EXISTS chatgpt_oauth_tokens (
	refresh_hash       TEXT PRIMARY KEY,
	access_hash        TEXT NOT NULL UNIQUE,
	grant_id           TEXT NOT NULL,
	created_at         INTEGER NOT NULL,
	access_expires_at  INTEGER NOT NULL,
	refresh_expires_at INTEGER NOT NULL,
	rotated_at         INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS chatgpt_oauth_tokens_grant ON chatgpt_oauth_tokens(grant_id);
`
