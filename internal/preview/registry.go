package preview

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ErrNoPreview means no registry entry exists for the requested name.
var ErrNoPreview = errors.New("no such preview")

// Entry describes one running (or recently running) preview server.
type Entry struct {
	Name      string    `json:"name"`
	Worktree  string    `json:"worktree"`
	Port      int       `json:"port"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
	Commit    string    `json:"commit"`
	// Task is the fuda task ID the preview was started for, if any. It is
	// omitted when empty because the proxy is installed from main and may
	// read entries written by older or newer branches.
	Task string `json:"task,omitempty"`
}

// Label is how the preview is shown to the owner: the task ID next to the
// name when there is one, since the owner thinks of work by task ID.
func (e Entry) Label() string {
	if e.Task == "" {
		return e.Name
	}
	return e.Task + " · " + e.Name
}

// Registry is the on-disk store of preview entries, one directory per name.
type Registry struct {
	Root string
}

// DefaultRegistry roots the registry at $XDG_DATA_HOME/milepost-preview,
// falling back to ~/.local/share/milepost-preview. The project was renamed
// from fuda: while only the old fuda-preview directory exists it stays in use,
// so the proxy and make preview keep seeing the same previews (and the origin
// file) until the owner moves it.
func DefaultRegistry() Registry {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		base = filepath.Join(homeDir(), ".local", "share")
	}
	nu, old := filepath.Join(base, "milepost-preview"), filepath.Join(base, "fuda-preview")
	if _, err := os.Stat(nu); err != nil {
		if _, err := os.Stat(old); err == nil {
			return Registry{Root: old}
		}
	}
	return Registry{Root: nu}
}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return "."
}

func (r Registry) Dir(name string) string       { return filepath.Join(r.Root, name) }
func (r Registry) DataDir(name string) string   { return filepath.Join(r.Dir(name), "data") }
func (r Registry) ConfigDir(name string) string { return filepath.Join(r.Dir(name), "config") }
func (r Registry) LogPath(name string) string   { return filepath.Join(r.Dir(name), "server.log") }

// errInvalidName guards every operation that turns a name into a path.
func errInvalidName(name string) error {
	return fmt.Errorf("invalid preview name %q (want lowercase letters, digits and \"-\")", name)
}

func (r Registry) entryPath(name string) string { return filepath.Join(r.Dir(name), "preview.json") }

// Load reads one entry. It returns ErrNoPreview when none is registered.
func (r Registry) Load(name string) (Entry, error) {
	if !validName(name) {
		return Entry{}, errInvalidName(name)
	}
	b, err := os.ReadFile(r.entryPath(name))
	if errors.Is(err, fs.ErrNotExist) {
		return Entry{}, fmt.Errorf("%w: %s", ErrNoPreview, name)
	}
	if err != nil {
		return Entry{}, err
	}
	var e Entry
	if err := json.Unmarshal(b, &e); err != nil {
		return Entry{}, fmt.Errorf("read %s: %w", r.entryPath(name), err)
	}
	return e, nil
}

// List returns all entries sorted by name. Directories without a readable
// preview.json are skipped so a half-created preview does not hide the rest.
func (r Registry) List() ([]Entry, error) {
	des, err := os.ReadDir(r.Root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, de := range des {
		if !de.IsDir() {
			continue
		}
		e, err := r.Load(de.Name())
		// The file's own name is what callers delete by, so it must be the
		// directory's name. Anything else is a corrupt or hostile entry.
		if err != nil || e.Name != de.Name() {
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Save writes the entry atomically (temp file, then rename) so the proxy and
// sweeper never read a partial file.
func (r Registry) Save(e Entry) error {
	if !validName(e.Name) {
		return errInvalidName(e.Name)
	}
	dir := r.Dir(e.Name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "preview.json.*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), r.entryPath(e.Name))
}

// ModTime is when the entry file was last written.
func (r Registry) ModTime(name string) (time.Time, error) {
	if !validName(name) {
		return time.Time{}, errInvalidName(name)
	}
	fi, err := os.Stat(r.entryPath(name))
	if err != nil {
		return time.Time{}, err
	}
	return fi.ModTime(), nil
}

// Remove deletes the whole preview directory (entry, data, config, log).
func (r Registry) Remove(name string) error {
	if !validName(name) {
		return errInvalidName(name)
	}
	return os.RemoveAll(r.Dir(name))
}

// Origin is the public origin previews are reached at: MILEPOST_PREVIEW_ORIGIN,
// else the trimmed first line of <root>/origin, else "".
func Origin(reg Registry) string {
	if v := strings.TrimSpace(os.Getenv("MILEPOST_PREVIEW_ORIGIN")); v != "" {
		return v
	}
	b, err := os.ReadFile(filepath.Join(reg.Root, "origin"))
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line)
}

// PublicURL is where the preview is reachable. Without a configured origin it
// falls back to the loopback port, which works only on this machine.
func PublicURL(reg Registry, e Entry) string {
	if o := Origin(reg); o != "" {
		return strings.TrimRight(o, "/") + "/" + e.Name + "/"
	}
	return fmt.Sprintf("http://127.0.0.1:%d/%s/", e.Port, e.Name)
}
