// Package snapshot reads and writes a model.Snapshot one task at a time, so
// that a large one never has to fit in memory. Everything but the tasks is
// small and is kept as a whole.
package snapshot

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/ksoichiro/milepost/internal/model"
)

// Source is a snapshot whose tasks are read one after another.
type Source interface {
	// Head is the snapshot without tasks: Tasks of every project is empty.
	Head() *model.Snapshot
	// EachTask calls fn with every task, project by project in the order of
	// Head, and with the index of its project there. It stops at the first
	// error and returns it. It can be called more than once.
	EachTask(fn func(project int, t *model.TaskSnapshot) error) error
}

// FromModel makes a source of a snapshot that is in memory.
func FromModel(s *model.Snapshot) Source {
	head := *s
	head.Projects = make([]model.ProjectSnapshot, len(s.Projects))
	for i, p := range s.Projects {
		p.Tasks = []model.TaskSnapshot{}
		head.Projects[i] = p
	}
	return &memory{head: &head, full: s}
}

type memory struct{ head, full *model.Snapshot }

func (m *memory) Head() *model.Snapshot { return m.head }

func (m *memory) EachTask(fn func(int, *model.TaskSnapshot) error) error {
	for i := range m.full.Projects {
		for j := range m.full.Projects[i].Tasks {
			if err := fn(i, &m.full.Projects[i].Tasks[j]); err != nil {
				return err
			}
		}
	}
	return nil
}

// Collect reads the whole source into memory.
func Collect(src Source) (*model.Snapshot, error) {
	s := src.Head()
	err := src.EachTask(func(i int, t *model.TaskSnapshot) error {
		s.Projects[i].Tasks = append(s.Projects[i].Tasks, *t)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Write writes src as the JSON document of a model.Snapshot, indented by two
// spaces. projects is the last key, and tasks the last one of each project, so a
// reader knows everything else before the first task.
func Write(w io.Writer, src Source) error {
	head := src.Head()
	bw := bufio.NewWriterSize(w, 64<<10)
	if err := writeOpen(bw, "", struct {
		model.Snapshot
		// Shadows the key of the embedded struct, which leaves it out.
		Projects *struct{} `json:"projects,omitempty"`
	}{Snapshot: *head}, "projects"); err != nil {
		return err
	}
	// Projects up to index open have been started.
	open, tasks := -1, 0
	advance := func(to int) error {
		for open < to {
			if open >= 0 {
				writeClose(bw, "    ", tasks)
			}
			open++
			if open == len(head.Projects) {
				return nil
			}
			tasks = 0
			if open > 0 {
				_ = bw.WriteByte(',')
			}
			_, _ = bw.WriteString("\n    ")
			if err := writeOpen(bw, "    ", struct {
				model.ProjectSnapshot
				Tasks *struct{} `json:"tasks,omitempty"`
			}{ProjectSnapshot: head.Projects[open]}, "tasks"); err != nil {
				return err
			}
		}
		return nil
	}
	err := src.EachTask(func(i int, t *model.TaskSnapshot) error {
		if i < open || i >= len(head.Projects) {
			return fmt.Errorf("task %s is out of order", t.ID)
		}
		if err := advance(i); err != nil {
			return err
		}
		b, err := json.MarshalIndent(t, "        ", "  ")
		if err != nil {
			return fmt.Errorf("encode task %s: %w", t.ID, err)
		}
		if tasks > 0 {
			_ = bw.WriteByte(',')
		}
		tasks++
		_, _ = bw.WriteString("\n        ")
		// A failed write stays in bw, so checking this one covers the others
		// and ends the loop early.
		_, err = bw.Write(b)
		return err
	})
	if err != nil {
		return err
	}
	if err := advance(len(head.Projects)); err != nil {
		return err
	}
	writeClose(bw, "", len(head.Projects))
	_ = bw.WriteByte('\n')
	return bw.Flush()
}

// writeOpen writes the object v, which has at least one key, with the array
// key added at the end, and leaves both open. prefix is the indentation of the
// object.
func writeOpen(w *bufio.Writer, prefix string, v any, key string) error {
	b, err := json.MarshalIndent(v, prefix, "  ")
	if err != nil {
		return fmt.Errorf("encode snapshot: %w", err)
	}
	_, _ = w.Write(bytes.TrimSuffix(b, []byte("\n"+prefix+"}")))
	_, err = w.WriteString(",\n" + prefix + `  "` + key + `": [`)
	return err
}

// writeClose closes what writeOpen opened. n is the number of elements that the
// array has got.
func writeClose(w *bufio.Writer, prefix string, n int) {
	if n > 0 {
		_, _ = w.WriteString("\n" + prefix + "  ")
	}
	_, _ = w.WriteString("]\n" + prefix + "}")
}

// Reader is a source that reads a JSON document.
type Reader struct {
	r    io.ReadSeeker
	head *model.Snapshot
}

// Open reads r once to the end. An error means that it is not the document of a
// snapshot. The tasks are decoded by EachTask, which starts at the beginning of
// r again.
func Open(r io.ReadSeeker) (*Reader, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	b, err := Scan(r, func(int, int, json.RawMessage) error { return nil })
	if err != nil {
		return nil, err
	}
	var head model.Snapshot
	if err := json.Unmarshal(b, &head); err != nil {
		return nil, err
	}
	return &Reader{r: r, head: &head}, nil
}

// Head implements Source.
func (r *Reader) Head() *model.Snapshot { return r.head }

// EachTask implements Source.
func (r *Reader) EachTask(fn func(project int, t *model.TaskSnapshot) error) error {
	if _, err := r.r.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err := Scan(r.r, func(p, _ int, raw json.RawMessage) error {
		var t model.TaskSnapshot
		if err := json.Unmarshal(raw, &t); err != nil {
			return err
		}
		return fn(p, &t)
	})
	return err
}

// Scan reads the JSON document of a snapshot from r to the end. It calls task
// with each element of the tasks of each project, and with the index of the
// project and of the task in it. It returns the document without those elements,
// for everything else. Keys may be in any order. Only the structure down to the
// tasks is checked.
func Scan(r io.Reader, task func(project, index int, raw json.RawMessage) error) (json.RawMessage, error) {
	dec := json.NewDecoder(bufio.NewReaderSize(r, 64<<10))
	var head bytes.Buffer
	err := scanObject(dec, &head, "projects", func() error {
		return scanArray(dec, &head, "projects", func(p int) error {
			if p > 0 {
				head.WriteByte(',')
			}
			return scanObject(dec, &head, "tasks", func() error {
				return scanArray(dec, &head, "tasks", func(i int) error {
					var raw json.RawMessage
					if err := dec.Decode(&raw); err != nil {
						return err
					}
					return task(p, i, raw)
				})
			})
		})
	})
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("unexpected data after the snapshot")
		}
		return nil, err
	}
	return head.Bytes(), nil
}

// scanObject copies an object to out. The value of key is left to value.
func scanObject(dec *json.Decoder, out *bytes.Buffer, key string, value func() error) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok != json.Delim('{') {
		return fmt.Errorf("expected an object with %q, got %v", key, tok)
	}
	out.WriteByte('{')
	found := false
	for n := 0; dec.More(); n++ {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		name, err := json.Marshal(tok)
		if err != nil {
			return err
		}
		if n > 0 {
			out.WriteByte(',')
		}
		out.Write(name)
		out.WriteByte(':')
		if tok == key {
			if found {
				return fmt.Errorf("duplicate key %q", key)
			}
			found = true
			if err := value(); err != nil {
				return err
			}
			continue
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		out.Write(raw)
	}
	out.WriteByte('}')
	_, err = dec.Token()
	return err
}

// scanArray copies the brackets of an array, or null, to out. The elements are
// left to element.
func scanArray(dec *json.Decoder, out *bytes.Buffer, key string, element func(i int) error) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok == nil {
		out.WriteString("null")
		return nil
	}
	if tok != json.Delim('[') {
		return fmt.Errorf("%q is not an array", key)
	}
	out.WriteByte('[')
	for i := 0; dec.More(); i++ {
		if err := element(i); err != nil {
			return err
		}
	}
	out.WriteByte(']')
	_, err = dec.Token()
	return err
}
