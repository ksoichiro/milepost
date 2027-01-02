package compat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ksoichiro/milepost/internal/client"
)

// Operation is an API operation that one of our programs calls.
type Operation struct {
	// Parameters are keyed by place and name, such as "query limit". A path
	// parameter has its position for a name, since a caller never sees it.
	Parameters map[string]*Parameter `json:"parameters,omitempty"`
	// Body holds a schema per media type.
	Body         map[string]*Schema `json:"body,omitempty"`
	BodyRequired bool               `json:"body_required,omitempty"`
	// Answer holds a schema per status and media type, where every success
	// counts as the status "ok".
	Answer map[string]*Schema `json:"answer,omitempty"`
}

// Parameter is a parameter of the path, the query or a header.
type Parameter struct {
	Required bool    `json:"required,omitempty"`
	Schema   *Schema `json:"schema"`
}

var pathParam = regexp.MustCompile(`\{([^}]*)\}`)

// operationKey names an operation without the names of its path parameters.
func operationKey(method, path string) string {
	return strings.ToUpper(method) + " " + pathParam.ReplaceAllString(path, "{}")
}

type document struct {
	Paths      map[string]map[string]json.RawMessage
	Components struct{ Schemas map[string]any }
}

type docContent map[string]struct{ Schema any }

func (c docContent) read(prefix string, into map[string]*Schema) error {
	for media, m := range c {
		s := &Schema{}
		if m.Schema != nil {
			var err error
			if s, err = readSchema(m.Schema); err != nil {
				return err
			}
		}
		key := prefix + media
		if old := into[key]; old != nil && !reflect.DeepEqual(old, s) {
			return fmt.Errorf("two different answers of %s", key)
		}
		into[key] = s
	}
	return nil
}

// readOperations reads every operation of an OpenAPI document.
func readOperations(doc document) (map[string]*Operation, error) {
	out := map[string]*Operation{}
	for path, methods := range doc.Paths {
		for method, raw := range methods {
			key := operationKey(method, path)
			op, err := readOperation(path, raw)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			out[key] = op
		}
	}
	return out, nil
}

func readOperation(path string, raw json.RawMessage) (*Operation, error) {
	var in struct {
		Parameters []struct {
			Name, In             string
			Required, Deprecated bool
			Schema               any
		}
		RequestBody struct {
			Required bool
			Content  docContent
		}
		Responses map[string]struct{ Content docContent }
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	op := &Operation{
		Parameters: map[string]*Parameter{}, Body: map[string]*Schema{}, Answer: map[string]*Schema{},
		BodyRequired: in.RequestBody.Required,
	}
	for _, p := range in.Parameters {
		s, err := readSchema(p.Schema)
		if err != nil {
			return nil, fmt.Errorf("parameter %s: %w", p.Name, err)
		}
		s.Deprecated = s.Deprecated || p.Deprecated
		name := p.Name
		if p.In == "path" {
			names := pathParam.FindAllStringSubmatch(path, -1)
			name = strconv.Itoa(1 + slices.IndexFunc(names, func(m []string) bool { return m[1] == p.Name }))
		}
		op.Parameters[p.In+" "+name] = &Parameter{Required: p.Required, Schema: s}
	}
	if err := in.RequestBody.Content.read("", op.Body); err != nil {
		return nil, fmt.Errorf("body: %w", err)
	}
	for status, r := range in.Responses {
		prefix := "error " + status + " "
		if strings.HasPrefix(status, "2") {
			prefix = "ok " // the clients do not look at the exact status
		}
		if err := r.Content.read(prefix, op.Answer); err != nil {
			return nil, fmt.Errorf("answer: %w", err)
		}
	}
	// A status that is listed only for its description answers like all others.
	const common = "error default application/problem+json"
	maps.DeleteFunc(op.Answer, func(key string, s *Schema) bool {
		return key != common && strings.HasPrefix(key, "error ") && reflect.DeepEqual(s, op.Answer[common])
	})
	return op, nil
}

// recorder is a transport that answers everything with an empty object.
type recorder struct{ calls []string }

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.calls = append(r.calls, req.Method+" "+req.URL.Path)
	return &http.Response{
		StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader("{}")), Request: req,
	}, nil
}

// clientCalls calls every method of the API clients and returns the requests
// they made. The runner, the hosts, the CLI and the MCP server reach the
// server only through these, so a new method is covered without being listed.
func clientCalls() ([]string, error) {
	f, err := os.CreateTemp("", "compat")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if err := f.Close(); err != nil {
		return nil, err
	}
	rec := &recorder{}
	hc := &http.Client{Transport: rec}
	for _, c := range []any{
		client.New("http://server", "compat", "token").WithHTTPClient(hc),
		client.NewRunner("http://server", "token").WithHTTPClient(hc),
		client.NewTerminal("http://server", "token").WithHTTPClient(hc),
	} {
		v := reflect.ValueOf(c)
		for i := range v.NumMethod() {
			name, method := v.Type().Method(i).Name, v.Method(i)
			if method.Type().NumOut() == 1 && method.Type().Out(0) == v.Type() {
				continue // returns another client
			}
			args := make([]reflect.Value, method.Type().NumIn())
			for j := range args {
				args[j] = placeholder(method.Type().In(j), f.Name())
			}
			before := len(rec.calls)
			method.Call(args) // the errors are about the empty answer
			if len(rec.calls) == before {
				return nil, fmt.Errorf("%s.%s made no request with placeholder arguments", v.Type(), name)
			}
		}
	}
	return rec.calls, nil
}

// placeholder returns an argument that gets a client method to its request.
func placeholder(t reflect.Type, file string) reflect.Value {
	switch t {
	case reflect.TypeFor[context.Context]():
		return reflect.ValueOf(context.Background())
	case reflect.TypeFor[io.Reader]():
		return reflect.ValueOf(bytes.NewReader(nil))
	case reflect.TypeFor[io.Writer]():
		return reflect.ValueOf(io.Discard)
	case reflect.TypeFor[[]string]():
		return reflect.ValueOf([]string{file})
	}
	switch t.Kind() {
	case reflect.String:
		return reflect.ValueOf("placeholder").Convert(t)
	case reflect.Pointer:
		return reflect.New(t.Elem())
	default:
		return reflect.Zero(t)
	}
}

// usedOperations returns the keys of the operations that the clients call.
func usedOperations(ops map[string]*Operation) ([]string, error) {
	calls, err := clientCalls()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, call := range calls {
		key := matchOperation(ops, call)
		if key == "" {
			return nil, fmt.Errorf("the client calls %s, which is not in the API", call)
		}
		out = append(out, key)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// matchOperation finds the operation of a request, preferring literal parts of
// the path to parameters as the router does.
func matchOperation(ops map[string]*Operation, call string) string {
	parts := strings.Split(call, "/")
	best, params := "", len(parts)+1
	for key := range ops {
		want := strings.Split(key, "/")
		if len(want) != len(parts) {
			continue
		}
		n := 0
		for i, w := range want {
			if w == "{}" {
				n++
			} else if w != parts[i] {
				n = len(parts) + 1
				break
			}
		}
		if n < params {
			best, params = key, n
		}
	}
	return best
}
