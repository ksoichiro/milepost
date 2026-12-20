package store

import (
	"errors"
	"testing"
	"time"
)

func TestMCPOAuthPersistence(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	p := mustProject(t, s, "OAUTH")
	now := time.Now().Unix()
	grant := OAuthGrant{ID: "grant", ClientID: "client", Resource: "https://example.test/mcp", ProjectIDs: []string{p.ID}, Write: true, ExpiresAt: now + 60}
	err := s.OAuthWrite(ctx, func(q *OAuthQueries) error {
		if err := q.Register("client", "Local Codex", "http://localhost:3000/callback", now); err != nil {
			return err
		}
		if err := q.Approve(grant); err != nil {
			return err
		}
		return q.SaveToken(OAuthToken{GrantID: "grant", AccessDigest: []byte("hash"), Data: []byte("{}"), ExpiresAt: now + 60})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.OAuthRead(ctx, func(q *OAuthQueries) error {
		v, err := q.Token("access", []byte("hash"))
		if err != nil {
			return err
		}
		if v.GrantID != "grant" {
			t.Fatalf("token = %+v", v)
		}
		g, err := q.Grant(v.GrantID)
		if err != nil {
			return err
		}
		if !g.Write || len(g.ProjectIDs) != 1 || g.ProjectIDs[0] != p.ID {
			t.Fatalf("grant = %+v", g)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.OAuthWrite(ctx, func(q *OAuthQueries) error { return q.Revoke("grant") }); err != nil {
		t.Fatal(err)
	}
	if err := s.OAuthRead(ctx, func(q *OAuthQueries) error { _, err := q.Token("access", []byte("hash")); return err }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked token: %v", err)
	}
}
