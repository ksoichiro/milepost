package mcpoauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	oauth "github.com/go-oauth2/oauth2/v4"
	"github.com/go-oauth2/oauth2/v4/models"

	"github.com/ksoichiro/milepost/internal/store"
)

type queryKey struct{}

func withQueries(ctx context.Context, q *store.OAuthQueries) context.Context {
	return context.WithValue(ctx, queryKey{}, q)
}
func queries(ctx context.Context) *store.OAuthQueries {
	return ctx.Value(queryKey{}).(*store.OAuthQueries)
}

func newSecret() string { return rand.Text() + rand.Text() }
func digest(s string) []byte {
	if s == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

func validChallenge(s string) bool {
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return err == nil && len(b) == 32
}

func validVerifier(s string) bool {
	if len(s) < 43 || len(s) > 128 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '.', r == '_', r == '~':
		default:
			return false
		}
	}
	return true
}

type codeGenerator struct{}

func (codeGenerator) Token(context.Context, *oauth.GenerateBasic) (string, error) {
	return newSecret(), nil
}

type tokenGenerator struct{}

func (tokenGenerator) Token(_ context.Context, _ *oauth.GenerateBasic, refresh bool) (string, string, error) {
	r := ""
	if refresh {
		r = newSecret()
	}
	return newSecret(), r, nil
}

type persistence struct{}

func (persistence) GetByID(ctx context.Context, id string) (oauth.ClientInfo, error) {
	c, err := queries(ctx).Client(id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &models.Client{ID: c.ID, Domain: c.RedirectURI, Public: true}, nil
}

func (persistence) Create(ctx context.Context, info oauth.TokenInfo) error {
	original, ok := info.(*models.Token)
	if !ok {
		return errors.New("unexpected OAuth token type")
	}
	safe := *original
	safe.Code, safe.Access, safe.Refresh = "", "", ""
	raw, err := json.Marshal(&safe)
	if err != nil {
		return err
	}
	expires := info.GetCodeCreateAt().Add(info.GetCodeExpiresIn())
	if info.GetAccess() != "" {
		expires = info.GetAccessCreateAt().Add(info.GetAccessExpiresIn())
	}
	if info.GetRefresh() != "" {
		expires = info.GetRefreshCreateAt().Add(info.GetRefreshExpiresIn())
	}
	return queries(ctx).SaveToken(store.OAuthToken{GrantID: info.GetUserID(), CodeDigest: digest(info.GetCode()), AccessDigest: digest(info.GetAccess()), RefreshDigest: digest(info.GetRefresh()), Data: raw, ExpiresAt: expires.Unix()})
}
func (persistence) RemoveByCode(ctx context.Context, v string) error {
	return queries(ctx).RemoveToken("code", digest(v))
}
func (persistence) RemoveByAccess(ctx context.Context, v string) error {
	return queries(ctx).RemoveToken("access", digest(v))
}
func (persistence) RemoveByRefresh(ctx context.Context, v string) error {
	return queries(ctx).RemoveToken("refresh", digest(v))
}
func (persistence) GetByCode(ctx context.Context, v string) (oauth.TokenInfo, error) {
	return readToken(ctx, "code", v)
}
func (persistence) GetByAccess(ctx context.Context, v string) (oauth.TokenInfo, error) {
	return readToken(ctx, "access", v)
}
func (persistence) GetByRefresh(ctx context.Context, v string) (oauth.TokenInfo, error) {
	return readToken(ctx, "refresh", v)
}
func readToken(ctx context.Context, kind, value string) (oauth.TokenInfo, error) {
	record, err := queries(ctx).Token(kind, digest(value))
	if errors.Is(err, store.ErrNotFound) || (err == nil && record.ExpiresAt <= time.Now().Unix()) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var t models.Token
	if err = json.Unmarshal(record.Data, &t); err != nil {
		return nil, err
	}
	switch kind {
	case "code":
		t.Code = value
	case "access":
		t.Access = value
	case "refresh":
		t.Refresh = value
	}
	return &t, nil
}
