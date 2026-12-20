-- +goose Up
CREATE TABLE mcp_oauth_clients (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    redirect_uri TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE TABLE mcp_oauth_grants (
    id TEXT PRIMARY KEY,
    client_id TEXT NOT NULL REFERENCES mcp_oauth_clients(id) ON DELETE CASCADE,
    resource TEXT NOT NULL,
    project_ids TEXT NOT NULL,
    can_write BOOLEAN NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE TABLE mcp_oauth_tokens (
    id INTEGER PRIMARY KEY,
    grant_id TEXT NOT NULL REFERENCES mcp_oauth_grants(id) ON DELETE CASCADE,
    code_digest BLOB UNIQUE,
    access_digest BLOB UNIQUE,
    refresh_digest BLOB UNIQUE,
    data BLOB NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE INDEX idx_mcp_oauth_tokens_grant ON mcp_oauth_tokens(grant_id);
CREATE TABLE mcp_oauth_spent_refresh (
    digest BLOB PRIMARY KEY,
    grant_id TEXT NOT NULL REFERENCES mcp_oauth_grants(id) ON DELETE CASCADE
);
CREATE INDEX idx_mcp_oauth_spent_grant ON mcp_oauth_spent_refresh(grant_id);

-- +goose Down
DROP TABLE mcp_oauth_spent_refresh;
DROP TABLE mcp_oauth_tokens;
DROP TABLE mcp_oauth_grants;
DROP TABLE mcp_oauth_clients;
