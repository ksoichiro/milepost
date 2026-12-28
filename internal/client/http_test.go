package client

import (
	"net/http"
	"testing"
)

func TestWithHTTPClientCopiesClient(t *testing.T) {
	original := New("http://example.test", "actor", "token").WithAgent("session").WithHostToken("host")
	hc := &http.Client{Transport: &http.Transport{}}
	copy := original.WithHTTPClient(hc)
	if copy == original || original.http == hc || copy.http != hc {
		t.Fatal("HTTP client injection must return an independent copy")
	}
	if copy.base != original.base || copy.actor != original.actor || copy.token != original.token || copy.agent != original.agent || copy.hostToken != original.hostToken {
		t.Fatal("copy lost request configuration")
	}
}

func TestRunnerWithHTTPClientRetainsRedirectPolicy(t *testing.T) {
	original := NewRunner("http://example.test", "token")
	hc := &http.Client{Transport: &http.Transport{}}
	copy := original.WithHTTPClient(hc)
	if copy == original || copy.c == original.c || copy.c.http == hc || copy.c.http.Transport != hc.Transport {
		t.Fatal("runner must copy the supplied client and retain its transport")
	}
	if hc.CheckRedirect != nil || original.c.http.Transport != nil {
		t.Fatal("copy changed an original client")
	}
	if err := copy.c.http.CheckRedirect(nil, nil); err != http.ErrUseLastResponse {
		t.Fatalf("redirect policy = %v", err)
	}
}
