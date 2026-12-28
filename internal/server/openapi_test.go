package server_test

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"testing"

	"github.com/ksoichiro/milepost/internal/server"
)

func TestOpenAPIJSONListsAllRoutes(t *testing.T) {
	t.Parallel()
	b, err := server.OpenAPIJSON("test")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/api/v1/tasks/{id}/move", "/api/v1/statuses/{id}/move", "/api/v1/search"} {
		if _, ok := doc.Paths[p]; !ok {
			t.Errorf("path %s missing from the OpenAPI document", p)
		}
	}
}

// Both endpoints answer 422 for a bad request, so the document must say so.
func TestOpenAPIDeclares422ForFinishAndMerge(t *testing.T) {
	t.Parallel()
	b, err := server.OpenAPIJSON("test")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			Responses map[string]any `json:"responses"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/api/v1/tasks/{id}/finish", "/api/v1/tasks/{id}/merge"} {
		if _, ok := doc.Paths[p]["post"].Responses["422"]; !ok {
			t.Errorf("%s declares no 422 response", p)
		}
	}
}

func TestOpenAPIJSONMatchesServedDocument(t *testing.T) {
	t.Parallel()
	ts, _ := newTestServer(t)
	resp, err := testHTTPClient(t).Get(ts.URL + "/api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	served, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	generated, err := server.OpenAPIJSON("test")
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	if err := json.Unmarshal(served, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(generated, &b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Error("OpenAPIJSON differs from the document served at /api/openapi.json")
	}
}

func TestCommittedOpenAPIIsCurrent(t *testing.T) {
	t.Parallel()
	committed, err := os.ReadFile("../../web/openapi.json")
	if err != nil {
		t.Fatalf("read committed document (run make openapi): %v", err)
	}
	want, err := server.OpenAPIJSON("dev")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(committed, want) {
		t.Error("web/openapi.json is stale: run make openapi")
	}
}
