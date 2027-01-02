package server_test

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/server"
)

// A runner of any age updates itself through its heartbeat, so these requests
// have to work for ever, whatever RunnerProtocol is. They are written out as
// text on purpose. Never change this test to make it pass: if the contract has
// to change, serve the old form beside the new one.
func TestUpdateContract(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t, withServerToken)
	e, err := c.AddRunner(t.Context(), "studio")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := client.NewRunner(ts.URL, "").WithHTTPClient(testHTTPClient(t)).Register(t.Context(), e.Code)
	if err != nil {
		t.Fatal(err)
	}
	post := func(path, token, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := testHTTPClient(t).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(b)
	}

	const heartbeat = `{"instance_id":"i1","protocol":4,"version":"v","os":"darwin","arch":"arm64","capabilities":{"tools":{}}}`
	// The first one of a process says so, which takes the runner over.
	starting := strings.Replace(heartbeat, "{", `{"starting":true,`, 1)
	for _, body := range []string{starting, heartbeat} {
		if status, answer := post("/api/v1/runner/heartbeat", reg.Token, body); status != http.StatusOK {
			t.Errorf("heartbeat = %d %s", status, answer)
		}
	}
	if status, _ := post("/api/v1/runner/heartbeat", "wrong", heartbeat); status != http.StatusUnauthorized {
		t.Errorf("heartbeat with a wrong token = %d", status)
	}
	// A runner that is too old for any job still reports that it is there.
	if status, body := post("/api/v1/runner/heartbeat", reg.Token, strings.Replace(heartbeat, `"protocol":4`, `"protocol":1`, 1)); status != http.StatusOK {
		t.Errorf("heartbeat of an old runner = %d %s", status, body)
	}

	// A job that was claimed before the server was updated.
	if _, err := c.ProbeRunner(t.Context(), "studio", model.RunnerProbeInput{Kind: model.RunnerJobProbeVersions}); err != nil {
		t.Fatal(err)
	}
	// Only a supported protocol gets a job to claim, so this one follows
	// RunnerProtocol. It is setup, not a part of the contract.
	current := strings.Replace(heartbeat, `"protocol":4`, `"protocol":`+strconv.Itoa(model.RunnerProtocol), 1)
	if status, body := post("/api/v1/runner/heartbeat", reg.Token, current); status != http.StatusOK {
		t.Fatalf("heartbeat = %d %s", status, body)
	}
	r := client.NewRunner(ts.URL, reg.Token).WithHTTPClient(testHTTPClient(t))
	claimed, err := r.Claim(t.Context(), claimOps, 0)
	if err != nil || len(claimed.Jobs) != 1 {
		t.Fatalf("claim = %+v, %v", claimed, err)
	}
	job := claimed.Jobs[0]
	if status, body := post("/api/v1/runner/jobs/"+job.ID+"/result", reg.Token,
		`{"claim_token":"`+job.ClaimToken+`","outcome":"success","result":{"tools":{}}}`); status >= 300 {
		t.Errorf("result = %d %s", status, body)
	}
}

// The heartbeat may get new fields, but never a required one.
func TestHeartbeatRequiresNothingNew(t *testing.T) {
	t.Parallel()
	b, err := server.OpenAPIJSON("dev")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]struct{ Required []string }
		}
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	for name, frozen := range map[string][]string{
		"RunnerHeartbeat":    {"instance_id", "protocol", "version", "os", "arch", "capabilities"},
		"RunnerCapabilities": {"tools"},
	} {
		s, ok := doc.Components.Schemas[name]
		if !ok {
			t.Errorf("the schema %s is gone", name)
		}
		for _, field := range s.Required {
			if !slices.Contains(frozen, field) {
				t.Errorf("%s requires %s, which old runners do not send", name, field)
			}
		}
	}
}
