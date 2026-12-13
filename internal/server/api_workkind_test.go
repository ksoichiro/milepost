package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestWorkKindEndpoints(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	setupProject(t, c)

	code, b := doJSON(t, http.MethodGet, ts.URL+"/api/v1/work-kinds", "")
	if code != http.StatusOK || !strings.Contains(string(b), `"work_kinds":[]`) || !strings.Contains(string(b), `"name":"review"`) {
		t.Fatalf("list empty = %d %s", code, b)
	}
	code, b = doJSON(t, http.MethodPost, ts.URL+"/api/v1/work-kinds", `{"name":"review","agent_instructions":"Answer it."}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, b)
	}
	var k model.WorkKind
	if err := json.Unmarshal(b, &k); err != nil || k.ID == "" {
		t.Fatalf("create body = %s, %v", b, err)
	}
	if code, b := doJSON(t, http.MethodPost, ts.URL+"/api/v1/work-kinds", `{"name":"Review"}`); code != http.StatusConflict {
		t.Errorf("duplicate = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodPost, ts.URL+"/api/v1/work-kinds", `{"name":"feat"}`); code != http.StatusUnprocessableEntity {
		t.Errorf("fixed label name = %d %s", code, b)
	}
	p, err := c.UpdateProject(context.Background(), "MOD", model.UpdateProjectInput{WorkKinds: &[]string{"review"}})
	if err != nil || len(p.WorkKinds) != 1 {
		t.Fatalf("use kind = %+v, %v", p, err)
	}
	if code, b := doJSON(t, http.MethodPatch, ts.URL+"/api/v1/work-kinds/"+k.ID, `{"name":"pr-review"}`); code != http.StatusOK {
		t.Errorf("update = %d %s", code, b)
	}
	code, b = doJSON(t, http.MethodGet, ts.URL+"/api/v1/projects/MOD", "")
	if code != http.StatusOK || !strings.Contains(string(b), `"work_kinds":["pr-review"]`) {
		t.Errorf("project after rename = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodDelete, ts.URL+"/api/v1/work-kinds/"+k.ID, ""); code != http.StatusNoContent {
		t.Errorf("delete = %d %s", code, b)
	}
	if code, _ := doJSON(t, http.MethodDelete, ts.URL+"/api/v1/work-kinds/"+k.ID, ""); code != http.StatusNotFound {
		t.Errorf("second delete = %d", code)
	}
}
