package runner

import "reflect"

// JobTypes are the Go types behind the JSON of a kind of job. The API
// describes payloads and results only as JSON, so internal/compat compares
// these to find a change that an older runner would not understand.
type JobTypes struct {
	// Payload is what the server sends, nil for a job without one.
	Payload reflect.Type
	// Input is the type behind a raw "input" in the payload, nil for none.
	Input reflect.Type
	// Result is what the runner reports.
	Result reflect.Type
	// Output is the type behind a raw "output" in the result, nil for none.
	Output reflect.Type
}
