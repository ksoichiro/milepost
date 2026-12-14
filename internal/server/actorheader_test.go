package server_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// commentAs posts a comment on MOD-1 with the given headers.
func commentAs(t *testing.T, url string, headers map[string]string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+"/api/v1/tasks/MOD-1/comments", strings.NewReader(`{"body":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST comment = %d", resp.StatusCode)
	}
}

func TestActorHeader(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cases := []struct {
		name    string
		headers map[string]string
		want    string
	}{
		{"new name", map[string]string{"X-Milepost-Actor": "new"}, "new"},
		// The header name from before the rename to milepost is not read.
		{"pre-rename name", map[string]string{"X-Fuda-Actor": "old"}, "unknown"},
		{"neither", map[string]string{}, "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ts, c := newTestServer(t)
			setupProject(t, c)
			mkTask(t, c, "A")
			commentAs(t, ts.URL, tc.headers)
			cms, err := c.ListComments(ctx, "MOD-1")
			if err != nil || len(cms) != 1 {
				t.Fatalf("comments = %+v, err %v", cms, err)
			}
			if cms[0].Actor != tc.want {
				t.Errorf("actor = %q, want %q", cms[0].Actor, tc.want)
			}
		})
	}
}
