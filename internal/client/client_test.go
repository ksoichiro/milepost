package client_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ksoichiro/fuda/internal/client"
)

func TestAPIErrorDecoded(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"title":"Not Found","status":404,"detail":"nope"}`))
	}))
	defer ts.Close()
	_, err := client.New(ts.URL, "", "").GetProject(context.Background(), "X")
	var ae *client.APIError
	if !errors.As(err, &ae) || ae.Status != 404 || ae.Title != "Not Found" || ae.Detail != "nope" {
		t.Fatalf("err = %#v", err)
	}
}

func TestHeaders(t *testing.T) {
	var got http.Header
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","version":"v"}`))
	})
	ts := httptest.NewServer(h)
	defer ts.Close()

	if _, err := client.New(ts.URL, "bob", "tok").Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got.Get("X-Fuda-Actor") != "bob" || got.Get("Authorization") != "Bearer tok" || got.Get("Accept") != "application/json" {
		t.Errorf("headers = %v", got)
	}
	if _, err := client.New(ts.URL, "", "").Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["X-Fuda-Actor"]; ok {
		t.Error("actor header must be omitted when empty")
	}
	if _, ok := got["Authorization"]; ok {
		t.Error("authorization must be omitted when no token")
	}
	if _, err := client.NewInProcess(h, "x").Health(context.Background()); err != nil {
		t.Fatalf("in-process: %v", err)
	}
	if got.Get("X-Fuda-Actor") != "x" {
		t.Errorf("in-process actor header missing")
	}
}
