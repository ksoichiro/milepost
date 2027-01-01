package snapshot

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func fixture() *model.Snapshot {
	at := time.Date(2027, 1, 1, 2, 3, 4, 0, time.UTC)
	body := "text with <html> and \u2028"
	task := func(id string) model.TaskSnapshot {
		return model.TaskSnapshot{
			Task:         model.Task{ID: id, Title: "title " + id, Body: &body, Labels: []model.TaskLabel{}, CreatedAt: at, UpdatedAt: at},
			Images:       []model.Image{{ID: "img", Data: []byte{1, 2, 3}}},
			Comments:     []model.Comment{{ID: "c" + id, TaskID: id, Body: "hi", CreatedAt: at, UpdatedAt: at}},
			Activity:     []model.Activity{},
			PullRequests: []model.PullRequestSnapshot{},
			Branches:     []model.TaskBranchSnapshot{},
		}
	}
	project := func(prefix string, tasks ...model.TaskSnapshot) model.ProjectSnapshot {
		if tasks == nil {
			tasks = []model.TaskSnapshot{}
		}
		return model.ProjectSnapshot{
			Project:   model.Project{ID: "p" + prefix, Prefix: prefix, AgentLocalFiles: []string{}, CreatedAt: at, UpdatedAt: at},
			TaskTypes: []model.TaskType{}, Statuses: []model.Status{}, Milestones: []model.Milestone{}, Labels: []model.Label{},
			Tasks: tasks, Schedules: []model.Schedule{}, ScheduleRuns: []model.ScheduleRun{},
			TaskAliases: []model.TaskAlias{{Number: 3, TaskID: "t1", CreatedAt: at}},
		}
	}
	return &model.Snapshot{
		Version: model.SnapshotVersion, ExportedAt: at,
		// Projects without tasks at the start, in the middle and at the end.
		Projects:  []model.ProjectSnapshot{project("A"), project("B", task("t1"), task("t2")), project("C"), project("D", task("t3")), project("E")},
		Relations: []model.Relation{{TaskAID: "t1", TaskBID: "t2", Kind: "related", CreatedAt: at}},
	}
}

func write(t *testing.T, s *model.Snapshot) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := Write(&buf, FromModel(s)); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func read(t *testing.T, doc []byte) *model.Snapshot {
	t.Helper()
	r, err := Open(bytes.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Collect(r)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A reader that knows nothing of this package must get the same snapshot.
func TestWriteIsTheSameDocument(t *testing.T) {
	want := fixture()
	var got model.Snapshot
	if err := json.Unmarshal(write(t, want), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(&got, want) {
		t.Errorf("got  %s\nwant %s", asJSON(t, got), asJSON(t, want))
	}
}

// A person may open the file, so it is laid out as encoding/json indents.
func TestWriteIndents(t *testing.T) {
	empty := &model.Snapshot{Version: 3, Projects: []model.ProjectSnapshot{}, Relations: []model.Relation{}}
	for _, s := range []*model.Snapshot{fixture(), empty} {
		got := write(t, s)
		var want bytes.Buffer
		if err := json.Indent(&want, got, "", "  "); err != nil {
			t.Fatal(err)
		}
		if string(got) != want.String() || !bytes.HasSuffix(got, []byte("}\n")) {
			t.Errorf("got\n%s\nwant\n%s", got, want.String())
		}
	}
}

func TestWriteWithoutProjects(t *testing.T) {
	want := &model.Snapshot{Version: 3, Projects: []model.ProjectSnapshot{}, Relations: []model.Relation{}}
	if got := read(t, write(t, want)); !reflect.DeepEqual(got, want) {
		t.Errorf("got %s", asJSON(t, got))
	}
}

func TestReadAnyKeyOrder(t *testing.T) {
	want := fixture()
	// encoding/json writes tasks in the middle of a project, as older
	// versions did, and a map writes every object in alphabetical order.
	plain := []byte(asJSON(t, want))
	var m map[string]any
	if err := json.Unmarshal(plain, &m); err != nil {
		t.Fatal(err)
	}
	indented, err := json.MarshalIndent(want, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string][]byte{"struct": plain, "sorted": []byte(asJSON(t, m)), "indented": indented, "own": write(t, want)} {
		if got := read(t, doc); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %s", name, asJSON(t, got))
		}
	}
}

// Files of older versions lack keys. ProjectSnapshot fills in defaults for
// some of them, which must survive reading in pieces.
func TestReadKeepsProjectDefaults(t *testing.T) {
	doc := `{"version":1,"projects":[{"id":"p","prefix":"A","tasks":[{"id":"t"}]},{"id":"q"},{"id":"r","tasks":null}]}`
	var want model.Snapshot
	if err := json.Unmarshal([]byte(doc), &want); err != nil {
		t.Fatal(err)
	}
	got := read(t, []byte(doc))
	if !got.Projects[0].RefineAutoApply || asJSON(t, got.Projects[0]) != asJSON(t, want.Projects[0]) {
		t.Errorf("got  %s\nwant %s", asJSON(t, got), asJSON(t, want))
	}
}

func TestEachTaskCanRunAgain(t *testing.T) {
	r, err := Open(bytes.NewReader(write(t, fixture())))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		var got []string
		if err := r.EachTask(func(p int, task *model.TaskSnapshot) error {
			got = append(got, r.Head().Projects[p].Prefix+task.ID)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if s := strings.Join(got, " "); s != "Bt1 Bt2 Dt3" {
			t.Errorf("tasks = %s", s)
		}
	}
	stop := errors.New("stop")
	if err := r.EachTask(func(int, *model.TaskSnapshot) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("err = %v, want the callback's", err)
	}
}

func TestReadRejects(t *testing.T) {
	good := string(write(t, fixture()))
	for name, doc := range map[string]string{
		"empty":              "",
		"not an object":      `[]`,
		"null":               `null`,
		"cut off":            good[:len(good)/2],
		"cut off at the end": strings.TrimRight(good, "}\n"),
		"trailing data":      good + "{}",
		"projects object":    `{"projects":{}}`,
		"project not object": `{"projects":[1]}`,
		"tasks not array":    `{"projects":[{"tasks":"x"}]}`,
		// The last one would win in encoding/json, but the tasks of the first
		// one have been handed out by then.
		"projects twice": `{"projects":[],"projects":[]}`,
		"tasks twice":    `{"projects":[{"tasks":[],"tasks":[]}]}`,
		"wrong type":     `{"version":"x","projects":[]}`,
	} {
		if _, err := Open(strings.NewReader(doc)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	r, err := Open(strings.NewReader(`{"projects":[{"tasks":[{"id":1}]}]}`))
	if err == nil {
		err = r.EachTask(func(int, *model.TaskSnapshot) error { return nil })
	}
	if err == nil {
		t.Error("task with a wrong type: no error")
	}
}

func TestScanHandsOutRawParts(t *testing.T) {
	doc := `{"projects":[{"tasks":[{"b":1},2],"x":[1]},{"tasks":null},{}],"extra":1}`
	type part struct {
		p, i int
		raw  string
	}
	var got []part
	head, err := Scan(strings.NewReader(doc), func(p, i int, raw json.RawMessage) error {
		got = append(got, part{p, i, string(raw)})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []part{{0, 0, `{"b":1}`}, {0, 1, `2`}}; !reflect.DeepEqual(got, want) {
		t.Errorf("tasks = %v", got)
	}
	// A missing key and null stay different, so a schema can tell them apart.
	if want := `{"projects":[{"tasks":[],"x":[1]},{"tasks":null},{}],"extra":1}`; string(head) != want {
		t.Errorf("head = %s, want %s", head, want)
	}
}

// endless is a document of n tasks that is never in memory as a whole.
type endless struct {
	n, i int
	rest []byte
}

func (e *endless) Read(p []byte) (int, error) {
	if len(e.rest) == 0 {
		switch {
		case e.i == 0:
			e.rest = []byte(`{"projects":[{"tasks":[{"id":"0"}`)
		case e.i < e.n:
			e.rest = []byte(`,{"id":"` + strings.Repeat("x", 1<<20) + `"}`)
		case e.i == e.n:
			e.rest = []byte(`]}]}`)
		default:
			return 0, io.EOF
		}
		e.i++
	}
	n := copy(p, e.rest)
	e.rest = e.rest[n:]
	return n, nil
}

func TestScanKeepsNoTasks(t *testing.T) {
	tasks := 0
	head, err := Scan(&endless{n: 300}, func(int, int, json.RawMessage) error { tasks++; return nil })
	if err != nil || tasks != 300 {
		t.Fatalf("%d tasks, %v", tasks, err)
	}
	if len(head) > 100 {
		t.Errorf("the head has %d bytes", len(head))
	}
}
