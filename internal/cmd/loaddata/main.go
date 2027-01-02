// Command loaddata writes a data directory full of made-up tasks, agent events
// and images, to measure how a server of a given size behaves without a copy of
// real data (scripts/load-test.py). It only ever creates a new database.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/rank"
	"github.com/ksoichiro/milepost/internal/store"
)

type options struct {
	projects, tasks, comments, activity, sessions int
	bodyBytes, commentBytes, eventBytes           int
	dbMiB, imagesMiB, imageKiB                    int
	schema                                        int64
	seed                                          uint64
}

func main() {
	var o options
	dir := flag.String("dir", "", "data directory to fill, without a database in it (required)")
	flag.IntVar(&o.dbMiB, "db-mib", 1024, "size of the database; agent events fill what the rest leaves")
	flag.IntVar(&o.imagesMiB, "images-mib", 128, "size of all task images together")
	flag.IntVar(&o.imageKiB, "image-kib", 200, "size of one image")
	flag.IntVar(&o.projects, "projects", 8, "number of projects")
	flag.IntVar(&o.tasks, "tasks", 3000, "number of tasks")
	flag.IntVar(&o.comments, "comments", 6, "comments per task")
	flag.IntVar(&o.activity, "activity", 15, "activity rows per task")
	flag.IntVar(&o.sessions, "sessions", 2500, "number of agent sessions")
	flag.IntVar(&o.bodyBytes, "body-bytes", 2500, "average size of a task body")
	flag.IntVar(&o.commentBytes, "comment-bytes", 1200, "average size of a comment")
	flag.IntVar(&o.eventBytes, "event-bytes", 2000, "average size of an agent event")
	flag.Int64Var(&o.schema, "schema", 0, "stop at this migration, so that the next server start has to migrate (0 for the newest)")
	flag.Uint64Var(&o.seed, "seed", 1, "seed of the random text")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *dir, o); err != nil {
		fmt.Fprintln(os.Stderr, "loaddata:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, dir string, o options) error {
	if dir == "" {
		return errors.New("-dir is required")
	}
	if o.projects < 1 || o.tasks < 1 || o.sessions < 1 || o.imageKiB < 1 {
		return errors.New("-projects, -tasks, -sessions and -image-kib must be at least 1")
	}
	return generate(ctx, dir, o)
}

// The words follow a Zipf distribution over a fixed vocabulary, so that the
// search index has a few very common terms and many rare ones, like real text.
const vocabulary = 20000

// word returns the nth most common word. Every third one is Japanese.
func word(n int) string {
	const latin = "etaoinshrdlucmfwypvbgkjqxz"
	const kana = "のにをはがとでるしたいなれかすてもうこさらきつせあけよりんま変更確認実行設定画面"
	if n%3 != 0 {
		var b strings.Builder
		for i := n + 700; i > 0; i /= len(latin) {
			b.WriteByte(latin[i%len(latin)])
		}
		return b.String()
	}
	r := []rune(kana)
	var b strings.Builder
	for i := n + 1700; i > 0; i /= len(r) {
		b.WriteRune(r[i%len(r)])
	}
	return b.String()
}

type generator struct {
	o     options
	rnd   *rand.Rand
	zipf  *rand.Zipf
	words []string
	start time.Time
	span  time.Duration
}

func newGenerator(o options) *generator {
	rnd := rand.New(rand.NewPCG(o.seed, 2))
	g := &generator{o: o, rnd: rnd, zipf: rand.NewZipf(rnd, 1.1, 4, vocabulary-1), words: make([]string, vocabulary)}
	for i := range g.words {
		g.words[i] = word(i)
	}
	// Within the retention of agent events, or the server would start by
	// shortening them and the database would not keep its size.
	g.span = 60 * 24 * time.Hour
	g.start = time.Now().Add(-g.span - time.Hour)
	return g
}

// size varies around the average the way message sizes do: mostly short, a few
// very long.
func (g *generator) size(average int) int {
	const sigma = 1.2
	n := float64(average) * math.Exp(g.rnd.NormFloat64()*sigma-sigma*sigma/2)
	return max(20, min(int(n), average*40))
}

func (g *generator) text(bytes int) string {
	var b strings.Builder
	b.Grow(bytes + 20)
	for i := 1; b.Len() < bytes; i++ {
		b.WriteString(g.words[g.zipf.Uint64()])
		if i%12 == 0 {
			b.WriteByte('\n')
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.TrimSpace(b.String())
}

// at returns the time of the ith of n things spread over the whole span.
func (g *generator) at(i, n int) time.Time {
	return g.start.Add(time.Duration(float64(g.span) * float64(i) / float64(n)))
}

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000Z07:00") }

func newID(t time.Time) string {
	return ulid.MustNew(ulid.Timestamp(t), ulid.DefaultEntropy()).String()
}

type project struct {
	id, taskType string
	statuses     []string
	rank         string
	tasks        int
}

type taskRef struct {
	id, project string
}

func generate(ctx context.Context, dir string, o options) error {
	path := filepath.Join(dir, "milepost.db")
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s exists already", path)
	}
	open := store.Open
	if o.schema > 0 {
		open = func(ctx context.Context, path string) (*store.Store, error) {
			return store.OpenAt(ctx, path, o.schema)
		}
	}
	st, err := open(ctx, path)
	if err != nil {
		return err
	}
	g := newGenerator(o)
	err = g.fill(ctx, st.DB(), dir)
	return errors.Join(err, st.Close())
}

func (g *generator) fill(ctx context.Context, db *sql.DB, dir string) error {
	var projects []*project
	var tasks []taskRef
	err := inTx(ctx, db, func(tx *sql.Tx) (err error) {
		projects, err = g.addProjects(tx)
		return err
	})
	if err != nil {
		return err
	}
	const batch = 500
	for from := 0; from < g.o.tasks; from += batch {
		err := inTx(ctx, db, func(tx *sql.Tx) error {
			for i := from; i < min(from+batch, g.o.tasks); i++ {
				t, err := g.addTask(tx, projects[i%len(projects)], i)
				if err != nil {
					return err
				}
				tasks = append(tasks, t)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if err := inTx(ctx, db, func(tx *sql.Tx) error {
		for _, p := range projects {
			if _, err := tx.Exec(`UPDATE projects SET next_task_number = ? WHERE id = ?`, p.tasks+1, p.id); err != nil {
				return err
			}
		}
		if err := mapSearchRows(tx); err != nil {
			return err
		}
		return g.addImages(tx, images.NewTaskStore(dir), tasks)
	}); err != nil {
		return err
	}
	return g.addSessions(ctx, db, tasks)
}

// mapSearchRows records the search index row of every task, as the store does on
// a write. A schema from before the mapping gets it from the migration.
func mapSearchRows(tx *sql.Tx) error {
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = 'task_fts_rows'`).Scan(&n); err != nil || n == 0 {
		return err
	}
	_, err := tx.Exec(`INSERT INTO task_fts_rows (fts_rowid, task_id) SELECT rowid, task_id FROM tasks_fts`)
	return err
}

func inTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

func (g *generator) addProjects(tx *sql.Tx) ([]*project, error) {
	now := stamp(g.start)
	var out []*project
	for i := range g.o.projects {
		p := &project{id: newID(g.start), taskType: newID(g.start)}
		// No repository and nothing automatic: the server under test must not
		// look for claude, gh or git.
		if _, err := tx.Exec(
			`INSERT INTO projects (id, prefix, name, refine_auto_start, refine_analysis_enabled, created_at, updated_at) VALUES (?, ?, ?, 0, 0, ?, ?)`,
			p.id, fmt.Sprintf("LOAD%d", i+1), fmt.Sprintf("Load %d", i+1), now, now); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(
			`INSERT INTO task_types (id, project_id, name, rank, is_default, created_at, updated_at) VALUES (?, ?, 'Task', ?, 1, ?, ?)`,
			p.taskType, p.id, rank.Initial(), now, now); err != nil {
			return nil, err
		}
		pos := ""
		for _, s := range [][2]string{{"Backlog", "backlog"}, {"Todo", "todo"}, {"In Progress", "in_progress"},
			{"Waiting", "waiting"}, {"Done", "done"}, {"Canceled", "canceled"}} {
			var err error
			if pos, err = rank.Between(pos, ""); err != nil {
				return nil, err
			}
			id := newID(g.start)
			if _, err := tx.Exec(
				`INSERT INTO statuses (id, project_id, name, category, rank, is_default, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				id, p.id, s[0], s[1], pos, s[0] == "Backlog", now, now); err != nil {
				return nil, err
			}
			p.statuses = append(p.statuses, id)
		}
		out = append(out, p)
	}
	return out, nil
}

func (g *generator) addTask(tx *sql.Tx, p *project, i int) (taskRef, error) {
	at := g.at(i, g.o.tasks)
	created := stamp(at)
	id := newID(at)
	var err error
	if p.rank, err = rank.Between(p.rank, ""); err != nil {
		return taskRef{}, err
	}
	p.tasks++
	// One task in ten is still open, the rest is done.
	status, completed := p.statuses[4], any(created)
	if i%10 == 0 {
		status, completed = p.statuses[i/10%4], nil
	}
	title, body := g.text(60), g.text(g.size(g.o.bodyBytes))
	title = strings.ReplaceAll(title, "\n", " ")
	if _, err := tx.Exec(
		`INSERT INTO tasks (id, project_id, number, title, body, type_id, status_id, priority, rank, completed_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, p.id, p.tasks, title, body, p.taskType, status, fmt.Sprintf("P%d", i%4), p.rank, completed, created, created); err != nil {
		return taskRef{}, err
	}
	var comments []string
	for c := range g.o.comments {
		at := at.Add(time.Duration(c+1) * time.Minute)
		text := g.text(g.size(g.o.commentBytes))
		comments = append(comments, text)
		if _, err := tx.Exec(`INSERT INTO comments (id, task_id, body, actor, created_at, updated_at) VALUES (?, ?, ?, 'load', ?, ?)`,
			newID(at), id, text, stamp(at), stamp(at)); err != nil {
			return taskRef{}, err
		}
	}
	for a := range g.o.activity {
		at := at.Add(time.Duration(a+1) * time.Minute)
		if _, err := tx.Exec(
			`INSERT INTO activity (id, task_id, actor, at, field, old_value, new_value, created_at, updated_at) VALUES (?, ?, 'load', ?, 'status', 'Todo', 'In Progress', ?, ?)`,
			newID(at), id, stamp(at), stamp(at), stamp(at)); err != nil {
			return taskRef{}, err
		}
		if _, err := tx.Exec(
			`INSERT INTO events (id, at, type, project_id, task_id, actor, payload, created_at, updated_at) VALUES (?, ?, 'task.updated', ?, ?, 'load', '{"fields":["status"]}', ?, ?)`,
			newID(at), stamp(at), p.id, id, stamp(at), stamp(at)); err != nil {
			return taskRef{}, err
		}
	}
	_, err = tx.Exec(`INSERT INTO tasks_fts (task_id, title, body, comments) VALUES (?, ?, ?, ?)`,
		id, title, body, strings.Join(comments, "\n"))
	return taskRef{id: id, project: p.id}, err
}

func (g *generator) addImages(tx *sql.Tx, files *images.Store, tasks []taskRef) error {
	n := g.o.imagesMiB * 1024 / g.o.imageKiB
	for i := range n {
		// Random bytes behind a PNG signature: images do not compress either.
		data := make([]byte, g.o.imageKiB*1024)
		copy(data, "\x89PNG\r\n\x1a\n")
		for j := 8; j+8 <= len(data); j += 8 {
			v := g.rnd.Uint64()
			for k := range 8 {
				data[j+k] = byte(v >> (8 * k))
			}
		}
		t := tasks[i*len(tasks)/n]
		info, err := files.Save(t.id, data)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO task_images (task_id, comment_id, image_id, position) VALUES (?, '', ?, ?)`,
			t.id, info.ID, i); err != nil {
			return err
		}
	}
	return nil
}

// addSessions fills the rest of the database. The sessions grow in rounds, as
// the events of many sessions lie mixed in a database that was in use.
func (g *generator) addSessions(ctx context.Context, db *sql.DB, tasks []taskRef) error {
	ids := make([]string, g.o.sessions)
	seq := make([]int, g.o.sessions)
	if err := inTx(ctx, db, func(tx *sql.Tx) error {
		for i := range ids {
			at := g.at(i, len(ids))
			ids[i] = newID(at)
			t := tasks[i*len(tasks)/len(ids)]
			end := stamp(at.Add(time.Hour))
			if _, err := tx.Exec(
				`INSERT INTO agent_sessions (id, task_id, project_id, conversation_id, model, permission_mode, state, actor, created_at, updated_at, finished_at, prompt)
				 VALUES (?, ?, ?, ?, 'opus', 'auto', 'finished', 'load', ?, ?, ?, ?)`,
				ids[i], t.id, t.project, newID(at), stamp(at), end, end, g.text(1500)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	target := int64(g.o.dbMiB) << 20
	for i := 0; ; {
		size, err := databaseSize(ctx, db)
		if err != nil {
			return err
		}
		if size >= target {
			return nil
		}
		if err := inTx(ctx, db, func(tx *sql.Tx) error {
			insert, err := tx.Prepare(`INSERT INTO agent_events (id, session_id, seq, source, type, payload, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`)
			if err != nil {
				return err
			}
			defer func() { _ = insert.Close() }()
			for written := int64(0); written < min(target-size, 8<<20); i = (i + 1) % len(ids) {
				for range 20 {
					at := g.at(i, len(ids)).Add(time.Duration(seq[i]) * time.Second)
					seq[i]++
					source, typ, payload := g.event(seq[i])
					if _, err := insert.Exec(newID(at), ids[i], seq[i], source, typ, payload, stamp(at)); err != nil {
						return err
					}
					written += int64(len(payload)) + 200
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
}

func databaseSize(ctx context.Context, db *sql.DB) (int64, error) {
	var pages, pageSize int64
	if err := db.QueryRowContext(ctx, `SELECT page_count, page_size FROM pragma_page_count, pragma_page_size`).Scan(&pages, &pageSize); err != nil {
		return 0, err
	}
	return pages * pageSize, nil
}

// event returns one line of a Claude session: how it began, then what it said
// and what its tools returned.
func (g *generator) event(seq int) (source, typ, payload string) {
	if seq == 1 {
		return "claude", "system/init", `{"type":"system","subtype":"init"}`
	}
	typ = "assistant"
	block := map[string]any{"type": "text", "text": g.text(g.size(g.o.eventBytes))}
	if seq%2 == 0 {
		typ = "user"
		block = map[string]any{"type": "tool_result", "tool_use_id": fmt.Sprintf("tool-%d", seq), "content": block["text"]}
	}
	b, err := json.Marshal(map[string]any{"type": typ, "message": map[string]any{"role": typ, "content": []any{block}}})
	if err != nil {
		panic(err) // strings and maps always encode
	}
	return "claude", typ, string(b)
}
