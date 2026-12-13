package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestSavedFilterEndpoints(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t)
	url := ts.URL + "/api/v1/saved-filters"

	if code, b := doJSON(t, http.MethodGet, url, ""); code != http.StatusOK || strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("list empty = %d %s", code, b)
	}
	code, b := doJSON(t, http.MethodPost, url, `{"name":"Bugs","query":"status:Todo label:bug"}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, b)
	}
	var f model.SavedFilter
	if err := json.Unmarshal(b, &f); err != nil || f.ID == "" {
		t.Fatalf("create body = %s, %v", b, err)
	}
	if code, b := doJSON(t, http.MethodPost, url, `{"name":"bugs","query":"x"}`); code != http.StatusConflict {
		t.Errorf("duplicate = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodPost, url, `{"name":"n","query":" "}`); code != http.StatusUnprocessableEntity {
		t.Errorf("empty query = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodPatch, url+"/"+f.ID, `{"name":"Defects"}`); code != http.StatusOK || !strings.Contains(string(b), `"Defects"`) {
		t.Errorf("update = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodDelete, url+"/"+f.ID, ""); code != http.StatusNoContent {
		t.Errorf("delete = %d %s", code, b)
	}
	if code, _ := doJSON(t, http.MethodDelete, url+"/"+f.ID, ""); code != http.StatusNotFound {
		t.Errorf("delete twice = %d", code)
	}
}
