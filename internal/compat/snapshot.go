package compat

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/runner/ops"
	"github.com/ksoichiro/milepost/internal/server"
)

// Snapshot is what the programs of one protocol exchange with the server.
type Snapshot struct {
	Protocol   int                   `json:"protocol"`
	Operations map[string]*Operation `json:"operations"`
	Jobs       map[string]*Job       `json:"jobs"`
	Schemas    map[string]*Schema    `json:"schemas"`
}

// Job is a kind of job. Input and Output are the JSON that the payload and the
// result carry without a schema of their own.
type Job struct {
	// MinProtocol is the first protocol whose runners get the kind.
	MinProtocol int     `json:"min_protocol,omitempty"`
	Payload     *Schema `json:"payload,omitempty"`
	Input       *Schema `json:"input,omitempty"`
	Result      *Schema `json:"result,omitempty"`
	Output      *Schema `json:"output,omitempty"`
}

//go:embed snapshots
var files embed.FS

// Stored returns the committed snapshots by protocol.
func Stored() (map[int]*Snapshot, error) {
	sub, err := fs.Sub(files, "snapshots")
	if err != nil {
		return nil, err
	}
	return load(sub)
}

func load(dir fs.FS) (map[int]*Snapshot, error) {
	names, err := fs.Glob(dir, "protocol-*.json")
	if err != nil {
		return nil, err
	}
	out := map[int]*Snapshot{}
	for _, name := range names {
		b, err := fs.ReadFile(dir, name)
		if err != nil {
			return nil, err
		}
		s := &Snapshot{}
		if err := json.Unmarshal(b, s); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if name != fileName(s.Protocol) {
			return nil, fmt.Errorf("%s holds protocol %d", name, s.Protocol)
		}
		out[s.Protocol] = s
	}
	return out, nil
}

func fileName(protocol int) string { return fmt.Sprintf("protocol-%d.json", protocol) }

// Today returns everything the server of this build accepts and answers, with
// the forms that are marked deprecated.
func Today() (*Snapshot, error) {
	b, err := server.OpenAPIJSON("dev")
	if err != nil {
		return nil, err
	}
	var doc document
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	s := &Snapshot{Protocol: model.RunnerProtocol, Schemas: map[string]*Schema{}}
	if s.Operations, err = readOperations(doc); err != nil {
		return nil, err
	}
	if err := readSchemas(doc.Components.Schemas, s.Schemas); err != nil {
		return nil, err
	}
	s.Jobs, err = readJobs(model.RunnerJobKinds, ops.JobTypes(), s.Schemas)
	return s, err
}

// readJobs adds the schemas of the jobs' types to schemas.
func readJobs(kinds map[string]model.RunnerJobKind, types map[string]runner.JobTypes, schemas map[string]*Schema) (map[string]*Job, error) {
	// The package keeps types with the same name apart, from each other and
	// from the schemas of the API.
	reg := huma.NewMapRegistry(refPrefix, func(t reflect.Type, hint string) string {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Name() == "" {
			return "job." + hint
		}
		return path.Base(t.PkgPath()) + "." + t.Name()
	})
	out := map[string]*Job{}
	for _, kind := range slices.Sorted(maps.Keys(kinds)) {
		t, ok := types[kind]
		if !ok || t.Result == nil {
			return nil, fmt.Errorf("the job kind %s has no types: add them to JobTypes", kind)
		}
		job := &Job{MinProtocol: kinds[kind].MinProtocol}
		for _, part := range []struct {
			name string
			typ  reflect.Type
			to   **Schema
		}{
			{"payload", t.Payload, &job.Payload},
			{"input", t.Input, &job.Input},
			{"result", t.Result, &job.Result},
			{"output", t.Output, &job.Output},
		} {
			if part.typ == nil {
				continue
			}
			v, err := toJSON(reg.Schema(part.typ, true, kind+"."+part.name))
			if err == nil {
				*part.to, err = readSchema(v)
			}
			if err != nil {
				return nil, fmt.Errorf("%s of %s: %w", part.name, kind, err)
			}
		}
		out[kind] = job
	}
	v, err := toJSON(reg.Map())
	if err != nil {
		return nil, err
	}
	return out, readSchemas(v, schemas)
}

// Next returns the snapshot to store for today's protocol. It keeps the
// operations of stored, the snapshot of the same protocol if there is one:
// programs of this protocol that are already published may still call them.
func Next(today, stored *Snapshot) (*Snapshot, error) {
	used, err := usedOperations(today.Operations)
	if err != nil {
		return nil, err
	}
	if stored != nil {
		used = slices.AppendSeq(used, maps.Keys(stored.Operations))
	}
	return today.prune(used), nil
}

// prune copies s with only the given operations, the schemas in use and no
// deprecated form.
func (s *Snapshot) prune(operations []string) *Snapshot {
	out := &Snapshot{Protocol: s.Protocol, Operations: map[string]*Operation{}, Jobs: map[string]*Job{}, Schemas: map[string]*Schema{}}
	var keep func(*Schema) *Schema
	keep = func(in *Schema) *Schema {
		if in == nil {
			return nil
		}
		c := *in
		if c.Ref != "" && out.Schemas[c.Ref] == nil {
			out.Schemas[c.Ref] = &Schema{} // ends the recursion of a schema that contains itself
			out.Schemas[c.Ref] = keep(s.Schemas[c.Ref])
		}
		c.Items, c.Values = keep(in.Items), keep(in.Values)
		if in.Properties != nil {
			c.Properties, c.Required = map[string]*Schema{}, nil
			for name, p := range in.Properties {
				if !p.Deprecated {
					c.Properties[name] = keep(p)
				}
			}
			for _, name := range in.Required {
				if c.Properties[name] != nil {
					c.Required = append(c.Required, name)
				}
			}
		}
		return &c
	}
	for _, key := range operations {
		op := s.Operations[key]
		if op == nil {
			continue
		}
		c := &Operation{Parameters: map[string]*Parameter{}, Body: map[string]*Schema{}, Answer: map[string]*Schema{}, BodyRequired: op.BodyRequired}
		for name, p := range op.Parameters {
			if !p.Schema.Deprecated {
				c.Parameters[name] = &Parameter{Required: p.Required, Schema: keep(p.Schema)}
			}
		}
		for media, b := range op.Body {
			c.Body[media] = keep(b)
		}
		for key, a := range op.Answer {
			c.Answer[key] = keep(a)
		}
		out.Operations[key] = c
	}
	for kind, j := range s.Jobs {
		out.Jobs[kind] = &Job{
			MinProtocol: j.MinProtocol, Payload: keep(j.Payload), Input: keep(j.Input), Result: keep(j.Result), Output: keep(j.Output),
		}
	}
	return out
}

func (s *Snapshot) encode() ([]byte, error) {
	b, err := json.MarshalIndent(s, "", " ")
	return append(b, '\n'), err
}

// Update writes the snapshot of today's protocol to dir and deletes those that
// the server no longer supports. It writes nothing when today's definitions
// break a stored snapshot.
func Update(dir string, today *Snapshot) error {
	stored, err := load(os.DirFS(dir))
	if err != nil {
		return err
	}
	if breaks := Breaks(stored, today); len(breaks) > 0 {
		return errors.New("the change breaks programs in use, see \"Compatibility with older runners\" in CONTRIBUTING.md:\n  " + strings.Join(breaks, "\n  "))
	}
	next, err := Next(today, stored[today.Protocol])
	if err != nil {
		return err
	}
	b, err := next.encode()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, fileName(today.Protocol)), b, 0o644); err != nil {
		return err
	}
	for protocol := range stored {
		if protocol < today.Protocol-1 {
			if err := os.Remove(filepath.Join(dir, fileName(protocol))); err != nil {
				return err
			}
		}
	}
	return nil
}
