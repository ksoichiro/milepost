package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// OAuthQueries is valid only during its enclosing OAuthRead or OAuthWrite call.
type OAuthQueries struct{ tx *sql.Tx }

type OAuthGrant struct {
	ID         string
	ClientID   string
	Resource   string
	ProjectIDs []string
	Write      bool
	ExpiresAt  int64
}

type OAuthToken struct {
	GrantID                                 string
	CodeDigest, AccessDigest, RefreshDigest []byte
	Data                                    []byte
	ExpiresAt                               int64
}

type OAuthClient struct {
	ID, Name, RedirectURI string
}

func (s *Store) OAuthRead(ctx context.Context, f func(*OAuthQueries) error) error {
	return s.readTx(ctx, func(tx *sql.Tx) error { return f(&OAuthQueries{tx}) })
}

func (s *Store) OAuthWrite(ctx context.Context, f func(*OAuthQueries) error) error {
	return s.withTx(ctx, func(tx *sql.Tx) error { return f(&OAuthQueries{tx}) })
}

func (q *OAuthQueries) Prune(now int64) error {
	if _, err := q.tx.Exec(`DELETE FROM mcp_oauth_tokens WHERE expires_at <= ?`, now); err != nil {
		return err
	}
	if _, err := q.tx.Exec(`DELETE FROM mcp_oauth_grants WHERE expires_at <= ?`, now); err != nil {
		return err
	}
	// Keep pending registrations for a day.
	_, err := q.tx.Exec(`DELETE FROM mcp_oauth_clients WHERE created_at <= ? AND id NOT IN (SELECT client_id FROM mcp_oauth_grants)`, now-86400)
	return err
}

func (q *OAuthQueries) Register(id, name, redirect string, now int64) error {
	var n int
	if err := q.tx.QueryRow(`SELECT count(*) FROM mcp_oauth_clients`).Scan(&n); err != nil {
		return err
	}
	if n >= 256 {
		return ErrConflict
	}
	_, err := q.tx.Exec(`INSERT INTO mcp_oauth_clients(id,name,redirect_uri,created_at) VALUES(?,?,?,?)`, id, name, redirect, now)
	return err
}

func (q *OAuthQueries) Client(id string) (OAuthClient, error) {
	var v OAuthClient
	err := q.tx.QueryRow(`SELECT id,name,redirect_uri FROM mcp_oauth_clients WHERE id=?`, id).Scan(&v.ID, &v.Name, &v.RedirectURI)
	return v, oauthNotFound(err)
}

func (q *OAuthQueries) Approve(g OAuthGrant) error {
	if len(g.ProjectIDs) == 0 || len(g.ProjectIDs) > 100 {
		return ErrInvalid
	}
	for _, id := range g.ProjectIDs {
		var allowed bool
		if err := q.tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM projects WHERE id=? AND archived_at IS NULL)`, id).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return ErrNotFound
		}
	}
	b, err := json.Marshal(g.ProjectIDs)
	if err != nil {
		return err
	}
	_, err = q.tx.Exec(`INSERT INTO mcp_oauth_grants(id,client_id,resource,project_ids,can_write,expires_at) VALUES(?,?,?,?,?,?)`, g.ID, g.ClientID, g.Resource, b, g.Write, g.ExpiresAt)
	return err
}

func (q *OAuthQueries) Grant(id string) (OAuthGrant, error) {
	var v OAuthGrant
	var b []byte
	err := q.tx.QueryRow(`SELECT id,client_id,resource,project_ids,can_write,expires_at FROM mcp_oauth_grants WHERE id=?`, id).Scan(&v.ID, &v.ClientID, &v.Resource, &b, &v.Write, &v.ExpiresAt)
	if err != nil {
		return v, oauthNotFound(err)
	}
	return v, json.Unmarshal(b, &v.ProjectIDs)
}

func (q *OAuthQueries) Grants() ([]OAuthGrant, error) {
	rows, err := q.tx.Query(`SELECT id,client_id,resource,project_ids,can_write,expires_at FROM mcp_oauth_grants ORDER BY expires_at DESC,id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []OAuthGrant{}
	for rows.Next() {
		var g OAuthGrant
		var b []byte
		if err := rows.Scan(&g.ID, &g.ClientID, &g.Resource, &b, &g.Write, &g.ExpiresAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &g.ProjectIDs); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (q *OAuthQueries) Revoke(id string) error {
	_, err := q.tx.Exec(`DELETE FROM mcp_oauth_grants WHERE id=?`, id)
	return err
}

func (q *OAuthQueries) SaveToken(t OAuthToken) error {
	_, err := q.tx.Exec(`INSERT INTO mcp_oauth_tokens(grant_id,code_digest,access_digest,refresh_digest,data,expires_at) VALUES(?,?,?,?,?,?)`, t.GrantID, t.CodeDigest, t.AccessDigest, t.RefreshDigest, t.Data, t.ExpiresAt)
	return err
}

func oauthColumn(kind string) (string, error) {
	switch kind {
	case "code", "access", "refresh":
		return kind + "_digest", nil
	default:
		return "", ErrInvalid
	}
}

func (q *OAuthQueries) Token(kind string, digest []byte) (OAuthToken, error) {
	col, err := oauthColumn(kind)
	if err != nil {
		return OAuthToken{}, err
	}
	var t OAuthToken
	err = q.tx.QueryRow(`SELECT grant_id,data,expires_at FROM mcp_oauth_tokens WHERE `+col+`=?`, digest).Scan(&t.GrantID, &t.Data, &t.ExpiresAt)
	return t, oauthNotFound(err)
}

func (q *OAuthQueries) RemoveToken(kind string, digest []byte) error {
	col, err := oauthColumn(kind)
	if err != nil {
		return err
	}
	switch kind {
	case "refresh":
		if _, err := q.tx.Exec(`INSERT OR IGNORE INTO mcp_oauth_spent_refresh(digest,grant_id) SELECT refresh_digest,grant_id FROM mcp_oauth_tokens WHERE refresh_digest=?`, digest); err != nil {
			return err
		}
	case "access":
		// Retain the refresh index until the refresh removal hook records it.
		_, err := q.tx.Exec(`UPDATE mcp_oauth_tokens SET access_digest=NULL WHERE access_digest=?`, digest)
		return err
	}
	_, err = q.tx.Exec(`DELETE FROM mcp_oauth_tokens WHERE `+col+`=?`, digest)
	return err
}

func (q *OAuthQueries) SpentRefresh(digest []byte) (string, error) {
	var grant string
	err := q.tx.QueryRow(`SELECT grant_id FROM mcp_oauth_spent_refresh WHERE digest=?`, digest).Scan(&grant)
	return grant, oauthNotFound(err)
}

func oauthNotFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
