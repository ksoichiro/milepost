package server_test

import (
	"net/http"
	"testing"
)

func TestHTTPClientTransportIsolation(t *testing.T) {
	t.Parallel()
	first := testHTTPClient(t)
	second := testHTTPClient(t)
	if first.Transport == nil || first.Transport == http.DefaultTransport || first.Transport == second.Transport {
		t.Fatal("test clients must own independent transports")
	}
}

// Each client owns its pool so another test server's Close cannot interrupt it.
func testHTTPClient(t *testing.T) *http.Client {
	t.Helper()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport}
}
