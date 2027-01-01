package compat

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner"
)

func today(t *testing.T) *Snapshot {
	t.Helper()
	s, err := Today()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func stored(t *testing.T) map[int]*Snapshot {
	t.Helper()
	s, err := Stored()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The server promises to work with the programs of its own protocol and of the
// one before.
func TestTodayWorksWithStoredProtocols(t *testing.T) {
	t.Parallel()
	all := stored(t)
	if all[model.RunnerProtocol] == nil || all[model.RunnerProtocol-1] == nil || len(all) != 2 {
		t.Fatalf("the snapshots must be those of protocol %d and %d: run make compat", model.RunnerProtocol-1, model.RunnerProtocol)
	}
	for _, b := range Breaks(all, today(t)) {
		t.Errorf("%s (see \"Compatibility with older runners\" in CONTRIBUTING.md)", b)
	}
}

// What a published program of this protocol may rely on has to be in the
// snapshot, additions included.
func TestSnapshotIsUpToDate(t *testing.T) {
	t.Parallel()
	s := stored(t)[model.RunnerProtocol]
	next, err := Next(today(t), s)
	if err != nil {
		t.Fatal(err)
	}
	want, err := next.encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := files.ReadFile("snapshots/" + fileName(model.RunnerProtocol))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Error("the snapshot of the current protocol is out of date: run make compat")
	}
}

func TestEveryJobKindNeedsTypes(t *testing.T) {
	t.Parallel()
	kinds := map[string]model.RunnerJobKind{"a": {}, "b": {}}
	types := map[string]runner.JobTypes{"a": {Result: reflect.TypeFor[string]()}}
	if _, err := readJobs(kinds, types, map[string]*Schema{}); err == nil || !strings.Contains(err.Error(), "kind b has no types") {
		t.Errorf("err = %v", err)
	}
}

// Breaking changes of the real definitions, as a developer would make them.
func TestBreakingChangesOfTodayAreFound(t *testing.T) {
	t.Parallel()
	heartbeat := "POST /api/v1/runner/heartbeat"
	for name, tt := range map[string]struct {
		change func(s *Snapshot)
		want   string
	}{
		"operation removed": {func(s *Snapshot) { delete(s.Operations, heartbeat) }, heartbeat + ": the operation was removed"},
		"answer field removed": {func(s *Snapshot) { delete(s.Schemas["RunnerClaimReply"].Properties, "jobs") },
			"POST /api/v1/runner/claim answer.jobs: the field was removed"},
		"required request field added": {func(s *Snapshot) {
			h := s.Schemas["RunnerHeartbeat"]
			h.Properties["new"] = &Schema{Types: []string{"string"}}
			h.Required = append(h.Required, "new")
		}, heartbeat + " body.new: the field is now required"},
		"type changed": {func(s *Snapshot) { s.Schemas["RunnerHeartbeat"].Properties["version"].Types = []string{"integer"} },
			heartbeat + " body.version: the type changed from [string] to [integer]"},
		"payload field removed": {func(s *Snapshot) { delete(s.Schemas["agent.worktreeInput"].Properties, "branch") },
			"disk.report payload.branch: the field was removed"},
		"new step for old runners": {func(s *Snapshot) {
			p := s.Schemas["agent.worktreeInput"].Properties["step"]
			p.Enum = append(p.Enum, "new")
		}, "disk.report payload.step: older runners do not know the value new"},
		"input field removed": {func(s *Snapshot) { s.Schemas["refine.CheckInput"].Properties = nil }, "ai.blanks input."},
		"output type changed": {func(s *Snapshot) { s.Jobs["ai.difficulty"].Output.Types = []string{"integer"} },
			"ai.difficulty output: the type changed from [string] to [integer]"},
		"new kind without a new protocol": {func(s *Snapshot) { s.Jobs["new"] = &Job{MinProtocol: s.Protocol} },
			"new: the kind is new, so its MinProtocol must be a later protocol"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			now := today(t)
			next, err := Next(now, nil)
			if err != nil {
				t.Fatal(err)
			}
			if b := compare(next, now); len(b) > 0 {
				t.Fatalf("breaks without a change: %q", b)
			}
			tt.change(now)
			b := compare(next, now)
			if !slices.ContainsFunc(b, func(s string) bool { return strings.Contains(s, tt.want) }) {
				t.Errorf("breaks = %q, want %q", b, tt.want)
			}
		})
	}
}

func parse(t *testing.T, s string) *Schema {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	out, err := readSchema(v)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Each pair is compared in every direction. An empty want means no break.
func TestCompareSchemas(t *testing.T) {
	t.Parallel()
	object := func(props, required string) string {
		return `{"type":"object","additionalProperties":false,"properties":{` + props + `},"required":[` + required + `]}`
	}
	const str, strNull = `{"type":"string"}`, `{"type":["string","null"]}`
	for name, tt := range map[string]struct {
		old, now                  string
		toServer, answer, payload string
	}{
		"same":              {old: str, now: str},
		"text only changes": {old: str, now: `{"type":"string","description":"d","examples":["x"],"default":"x","title":"t"}`},
		"optional field added": {
			old: object(`"a":`+str, `"a"`), now: object(`"a":`+str+`,"b":`+str, `"a"`),
		},
		"required field added": {
			old: object(`"a":`+str, `"a"`), now: object(`"a":`+str+`,"b":`+str, `"a","b"`),
			toServer: ".b: the field is now required",
		},
		"field made required": {
			old: object(`"a":`+str, ``), now: object(`"a":`+str, `"a"`),
			toServer: ".a: the field is now required",
		},
		"field made optional": {old: object(`"a":`+str, `"a"`), now: object(`"a":`+str, ``)},
		"field removed": {
			old: object(`"a":`+str, ``), now: object(``, ``),
			toServer: ".a: the field was removed", answer: ".a: the field was removed", payload: ".a: the field was removed",
		},
		"nested type changed": {
			old: object(`"a":{"type":"array","items":`+str+`}`, ``), now: object(`"a":{"type":"array","items":{"type":"boolean"}}`, ``),
			toServer: ".a[]: the type changed", answer: ".a[]: the type changed", payload: ".a[]: the type changed",
		},
		"null no longer": {old: strNull, now: str, toServer: "null is no longer accepted"},
		"null added":     {old: str, now: strNull},
		"integer to number": {
			old: `{"type":"integer","format":"int64"}`, now: `{"type":"number","format":"double"}`,
			answer: "the type changed", payload: "the type changed",
		},
		"any to string": {old: `{}`, now: str, toServer: "the type changed from any"},
		"string to any": {old: str, now: `{}`, answer: "to any", payload: "to any"},
		"format changed": {
			old: str, now: `{"type":"string","format":"date-time"}`,
			toServer: "the format changed", answer: "the format changed", payload: "the format changed",
		},
		"encoding changed": {
			old: str, now: `{"type":"string","contentEncoding":"base64"}`,
			toServer: "the encoding changed", answer: "the encoding changed", payload: "the encoding changed",
		},
		"value added":        {old: `{"type":"string","enum":["a"]}`, now: `{"type":"string","enum":["b","a"]}`, payload: "do not know the value b"},
		"value removed":      {old: `{"type":"string","enum":["a","b"]}`, now: `{"type":"string","enum":["a"]}`, toServer: "the value b is no longer accepted"},
		"enum introduced":    {old: str, now: `{"type":"string","enum":["a"]}`, toServer: "the accepted values changed"},
		"enum dropped":       {old: `{"type":"string","enum":["a"]}`, now: str, payload: "the accepted values changed"},
		"limit tightened":    {old: `{"type":"string","maxLength":9}`, now: `{"type":"string","maxLength":8}`, toServer: "maxLength is tighter"},
		"limit introduced":   {old: str, now: `{"type":"string","minLength":1}`, toServer: "minLength is tighter"},
		"limit loosened":     {old: `{"type":"integer","minimum":1,"maximum":2}`, now: `{"type":"integer","minimum":0}`},
		"list limited":       {old: `{"type":"array","items":{},"maxItems":3}`, now: `{"type":"array","items":{},"maxItems":2,"minItems":1}`, toServer: "maxItems is tighter"},
		"pattern introduced": {old: str, now: `{"type":"string","pattern":"^a"}`, toServer: "the pattern changed"},
		"map value changed": {
			old: `{"type":"object","additionalProperties":` + str + `}`, now: `{"type":"object","additionalProperties":{"type":"integer"}}`,
			toServer: ".*: the type changed", answer: ".*: the type changed", payload: ".*: the type changed",
		},
		"map closed": {
			old: `{"type":"object","additionalProperties":` + str + `}`, now: object(``, ``),
			toServer: "other names are gone", answer: "other names are gone", payload: "other names are gone",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for f, want := range map[flow]string{toServer: tt.toServer, answer: tt.answer, payload: tt.payload} {
				c := &comparison{old: &Snapshot{Protocol: 1}, now: &Snapshot{Protocol: 2}, seen: map[seenKey]bool{}}
				c.schema("x", parse(t, tt.old), parse(t, tt.now), f)
				got := strings.Join(c.breaks, "\n")
				if want == "" && got != "" || !strings.Contains(got, want) {
					t.Errorf("flow %d: breaks = %q, want %q", f, got, want)
				}
			}
		})
	}
}

func TestCompareFollowsReferences(t *testing.T) {
	t.Parallel()
	// A node that contains itself, like the children of a task.
	node := func(value string) map[string]*Schema {
		return map[string]*Schema{"Node": parse(t, `{"type":"object","additionalProperties":false,"properties":{
			"value":`+value+`,"next":{"oneOf":[{"$ref":"#/components/schemas/Node"},{"type":"null"}]}}}`)}
	}
	old := &Snapshot{Protocol: 1, Schemas: node(`{"type":"string"}`)}
	now := &Snapshot{Protocol: 2, Schemas: node(`{"type":"integer"}`)}
	ref := parse(t, `{"$ref":"#/components/schemas/Node"}`)
	c := &comparison{old: old, now: now, seen: map[seenKey]bool{}}
	c.schema("x", ref, ref, answer)
	if want := []string{"x.value: the type changed from [string] to [integer]"}; !slices.Equal(c.breaks, want) {
		t.Errorf("breaks = %q, want %q", c.breaks, want)
	}
	// Null is a matter of the place, not of the shared schema, so a place
	// that stops accepting it counts even when the schema was seen before.
	optional := parse(t, `{"oneOf":[{"$ref":"#/components/schemas/Node"},{"type":"null"}]}`)
	c = &comparison{old: old, now: old, seen: map[seenKey]bool{}}
	c.schema("a", ref, ref, toServer)
	c.schema("b", optional, ref, toServer)
	if want := []string{"b: null is no longer accepted"}; !slices.Equal(c.breaks, want) {
		t.Errorf("breaks = %q, want %q", c.breaks, want)
	}
}

func TestCompareOperations(t *testing.T) {
	t.Parallel()
	str := &Schema{Types: []string{"string"}}
	op := func(change func(o *Operation)) *Snapshot {
		o := &Operation{
			Parameters: map[string]*Parameter{"query a": {Schema: str}},
			Body:       map[string]*Schema{"application/json": str},
			Answer:     map[string]*Schema{"ok application/json": str},
		}
		change(o)
		return &Snapshot{Protocol: 1, Operations: map[string]*Operation{"GET /x": o}}
	}
	for name, tt := range map[string]struct {
		change func(o *Operation)
		want   string
	}{
		"nothing":                 {func(*Operation) {}, ""},
		"optional parameter":      {func(o *Operation) { o.Parameters["query b"] = &Parameter{Schema: str} }, ""},
		"required parameter":      {func(o *Operation) { o.Parameters["query b"] = &Parameter{Required: true, Schema: str} }, "query b: the new parameter is required"},
		"parameter made required": {func(o *Operation) { o.Parameters["query a"].Required = true }, "query a: the parameter is now required"},
		"parameter removed":       {func(o *Operation) { delete(o.Parameters, "query a") }, "query a: the parameter was removed"},
		"body required":           {func(o *Operation) { o.BodyRequired = true }, "the body is now required"},
		"media type removed":      {func(o *Operation) { delete(o.Body, "application/json") }, "body: application/json was removed"},
		"answer removed":          {func(o *Operation) { delete(o.Answer, "ok application/json") }, "answer: ok application/json was removed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := strings.Join(compare(op(func(*Operation) {}), op(tt.change)), "\n")
			if tt.want == "" && got != "" || !strings.Contains(got, tt.want) {
				t.Errorf("breaks = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCompareJobs(t *testing.T) {
	t.Parallel()
	str := &Schema{Types: []string{"string"}}
	for name, tt := range map[string]struct {
		old, now *Job
		want     string
	}{
		"kind gone":             {&Job{}, nil, ""},
		"kind for later ones":   {nil, &Job{MinProtocol: 2}, ""},
		"kind for everyone":     {nil, &Job{}, "must be a later protocol"},
		"kind withdrawn":        {&Job{}, &Job{MinProtocol: 2}, "no longer get the kind"},
		"payload added":         {&Job{}, &Job{Payload: str}, ""},
		"payload removed":       {&Job{Payload: str}, &Job{}, "payload: was removed"},
		"output now expected":   {&Job{}, &Job{Output: str}, "output: is new"},
		"output no longer read": {&Job{Output: str}, &Job{}, "output: was removed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := func(protocol int, j *Job) *Snapshot {
				out := &Snapshot{Protocol: protocol, Jobs: map[string]*Job{}}
				if j != nil {
					out.Jobs["k"] = j
				}
				return out
			}
			got := strings.Join(compare(s(1, tt.old), s(2, tt.now)), "\n")
			if tt.want == "" && got != "" || !strings.Contains(got, tt.want) {
				t.Errorf("breaks = %q, want %q", got, tt.want)
			}
		})
	}
}

// Removing a field takes two protocols. This walks through both.
func TestRemovalInTwoSteps(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// The operation has to be one that the clients call.
	const key = "GET /api/v1/health"
	def := func(protocol int, props string) *Snapshot {
		s := &Snapshot{Protocol: protocol, Operations: map[string]*Operation{}, Schemas: map[string]*Schema{
			"X": parse(t, `{"type":"object","properties":{`+props+`},"required":["old"]}`),
		}}
		for k := range today(t).Operations {
			s.Operations[k] = &Operation{}
		}
		s.Operations[key] = &Operation{Answer: map[string]*Schema{"ok application/json": {Ref: "X"}}}
		return s
	}
	const field, marked, renamed = `"old":{"type":"string"}`, `"old":{"type":"string","deprecated":true}`, `"new":{"type":"string"}`
	update := func(s *Snapshot, want string) {
		t.Helper()
		err := Update(dir, s)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Fatalf("err = %v, want %q", err, want)
		}
	}
	update(def(1, field), "")
	update(def(2, field), "")
	update(def(2, marked+","+renamed), "is marked deprecated, which needs a new protocol")
	update(def(3, renamed), "protocol 2: "+key+" answer.old: the field was removed")
	update(def(3, marked+","+renamed), "")
	update(def(3, renamed), "protocol 2: "+key+" answer.old: the field was removed")
	update(def(4, renamed), "")

	got, err := load(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	if got[3] == nil || got[4] == nil || len(got) != 2 {
		t.Errorf("stored = %v, want 3 and 4", got)
	}
	if x := got[3].Schemas["X"]; x.Properties["old"] != nil || x.Properties["new"] == nil || len(x.Required) != 0 {
		t.Errorf("protocol 3 stored %+v", x)
	}
}

// A published program may still make a call that today's client dropped.
func TestNextKeepsOperationsOfTheSameProtocol(t *testing.T) {
	t.Parallel()
	const unused = "GET /api/v1/cron/preview"
	now := today(t)
	for _, tt := range []struct {
		stored *Snapshot
		want   bool
	}{{nil, false}, {&Snapshot{Operations: map[string]*Operation{unused: {}}}, true}} {
		next, err := Next(now, tt.stored)
		if err != nil {
			t.Fatal(err)
		}
		if got := next.Operations[unused] != nil; got != tt.want {
			t.Errorf("kept = %v, want %v", got, tt.want)
		}
	}
}

func TestReadSchemaRefusesWhatItCannotCompare(t *testing.T) {
	t.Parallel()
	for _, s := range []string{
		`3`, `{"allOf":[]}`, `{"oneOf":[{"type":"string"}]}`, `{"oneOf":[{"type":"string"},{"type":"integer"}]}`,
		`{"oneOf":[{"not":{}},{}]}`, `{"oneOf":[{},{"not":{}}]}`, `{"properties":{"a":{"not":{}}}}`,
	} {
		var v any
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			t.Fatal(err)
		}
		if _, err := readSchema(v); err == nil {
			t.Errorf("%s was read", s)
		}
	}
}

func TestMatchOperation(t *testing.T) {
	t.Parallel()
	ops := map[string]*Operation{"GET /a/{}": {}, "GET /a/b": {}, "POST /a/{}": {}}
	for call, want := range map[string]string{"GET /a/b": "GET /a/b", "GET /a/c": "GET /a/{}", "GET /b/c": "", "GET /a": ""} {
		if got := matchOperation(ops, call); got != want {
			t.Errorf("%s = %q, want %q", call, got, want)
		}
	}
	if _, err := usedOperations(ops); err == nil {
		t.Error("calls that the API does not have were accepted")
	}
}

func TestLoadRefusesWrongFiles(t *testing.T) {
	t.Parallel()
	for name, content := range map[string]string{"protocol-1.json": `{"protocol":2}`, "protocol-2.json": `{`} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := load(os.DirFS(dir)); err == nil {
			t.Errorf("%s with %s was loaded", name, content)
		}
		if err := Update(dir, &Snapshot{}); err == nil || errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Update over %s: %v", name, err)
		}
	}
}
