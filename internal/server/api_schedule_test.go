package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestScheduleEndpoints(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	setupProject(t, c)

	code, b := doJSON(t, http.MethodPost, ts.URL+"/api/v1/projects/mod/schedules",
		`{"title":"Report {date}","cron":"0 9 * * *","skip_if_open":true}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, b)
	}
	var sc struct {
		ID       string `json:"id"`
		Cron     string `json:"cron"`
		Enabled  bool   `json:"enabled"`
		Template struct {
			DisplayID string `json:"display_id"`
			Title     string `json:"title"`
		} `json:"template"`
		NextRuns []string `json:"next_runs"`
	}
	if err := json.Unmarshal(b, &sc); err != nil || sc.ID == "" {
		t.Fatalf("create body = %s, %v", b, err)
	}
	if sc.Cron != "0 9 * * *" || !sc.Enabled || sc.Template.Title != "Report {date}" || len(sc.NextRuns) != 3 {
		t.Errorf("create = %s", b)
	}

	if code, b := doJSON(t, http.MethodPost, ts.URL+"/api/v1/projects/MOD/schedules", `{"title":"x","cron":"61 * * * *"}`); code != http.StatusUnprocessableEntity {
		t.Errorf("bad cron = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodPost, ts.URL+"/api/v1/projects/NOPE/schedules", `{"title":"x","cron":"* * * * *"}`); code != http.StatusNotFound {
		t.Errorf("unknown project = %d %s", code, b)
	}

	code, b = doJSON(t, http.MethodGet, ts.URL+"/api/v1/projects/MOD/schedules", "")
	if code != http.StatusOK || !strings.Contains(string(b), sc.ID) {
		t.Errorf("list = %d %s", code, b)
	}

	code, b = doJSON(t, http.MethodPatch, ts.URL+"/api/v1/schedules/"+sc.ID, `{"cron":"30 8 * * 1","enabled":false}`)
	if code != http.StatusOK || !strings.Contains(string(b), `"cron":"30 8 * * 1"`) || !strings.Contains(string(b), `"enabled":false`) {
		t.Errorf("update = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodPatch, ts.URL+"/api/v1/schedules/"+sc.ID, `{"cron":"nope"}`); code != http.StatusUnprocessableEntity {
		t.Errorf("update bad cron = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodPatch, ts.URL+"/api/v1/schedules/NOPE", `{"enabled":true}`); code != http.StatusNotFound {
		t.Errorf("update unknown = %d %s", code, b)
	}

	d, err := c.GetTask(context.Background(), sc.Template.DisplayID)
	if err != nil {
		t.Fatal(err)
	}
	if d.ScheduleTemplate == nil || d.ScheduleTemplate.ScheduleID != sc.ID {
		t.Errorf("schedule_template = %+v", d.ScheduleTemplate)
	}

	if code, b := doJSON(t, http.MethodDelete, ts.URL+"/api/v1/schedules/"+sc.ID, ""); code != http.StatusNoContent {
		t.Errorf("delete = %d %s", code, b)
	}
	if code, _ := doJSON(t, http.MethodDelete, ts.URL+"/api/v1/schedules/"+sc.ID, ""); code != http.StatusNotFound {
		t.Errorf("second delete = %d", code)
	}
}

func TestCronPreview(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t)
	code, b := doJSON(t, http.MethodGet, ts.URL+"/api/v1/cron/preview?expr=0+9+*+*+*", "")
	if code != http.StatusOK {
		t.Fatalf("preview = %d %s", code, b)
	}
	var out struct {
		Next []string `json:"next"`
	}
	if err := json.Unmarshal(b, &out); err != nil || len(out.Next) != 5 {
		t.Errorf("preview body = %s, %v", b, err)
	}
	if code, b := doJSON(t, http.MethodGet, ts.URL+"/api/v1/cron/preview?expr=bad", ""); code != http.StatusUnprocessableEntity {
		t.Errorf("bad preview = %d %s", code, b)
	}
}
