package server

import (
	"encoding/json"

	"github.com/go-chi/chi/v5"
)

// OpenAPIJSON returns the API's OpenAPI document without a running server or
// database, so the web build can generate its TypeScript types from it.
func OpenAPIJSON(version string) ([]byte, error) {
	api := registerAPI(chi.NewRouter(), nil, Options{Version: version})
	b, err := json.MarshalIndent(api.OpenAPI(), "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}
