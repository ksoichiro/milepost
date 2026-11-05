package server_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// doJSON sends a request to the test server and returns the status and body.
func doJSON(t *testing.T, method, url, body string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestLabelEndpoints(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	setupProject(t, c)

	code, b := doJSON(t, http.MethodPost, ts.URL+"/api/v1/projects/mod/labels", `{"name":"bug","color":"#d73a4a"}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, b)
	}
	var l struct{ ID string }
	if err := json.Unmarshal(b, &l); err != nil || l.ID == "" {
		t.Fatalf("create body = %s, %v", b, err)
	}
	if code, b := doJSON(t, http.MethodPost, ts.URL+"/api/v1/projects/MOD/labels", `{"name":"BUG"}`); code != http.StatusConflict {
		t.Errorf("duplicate = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodPost, ts.URL+"/api/v1/projects/MOD/labels", `{"name":"x","color":"red"}`); code != http.StatusUnprocessableEntity {
		t.Errorf("bad color = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodPatch, ts.URL+"/api/v1/labels/"+l.ID, `{"description":"broken"}`); code != http.StatusOK {
		t.Errorf("update = %d %s", code, b)
	}
	code, b = doJSON(t, http.MethodGet, ts.URL+"/api/v1/projects/MOD/labels", "")
	if code != http.StatusOK || !strings.Contains(string(b), `"open_task_count":0`) || !strings.Contains(string(b), `"description":"broken"`) {
		t.Errorf("list = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodDelete, ts.URL+"/api/v1/labels/"+l.ID, ""); code != http.StatusNoContent {
		t.Errorf("delete = %d %s", code, b)
	}
	if code, _ := doJSON(t, http.MethodDelete, ts.URL+"/api/v1/labels/"+l.ID, ""); code != http.StatusNotFound {
		t.Errorf("second delete = %d", code)
	}
}
