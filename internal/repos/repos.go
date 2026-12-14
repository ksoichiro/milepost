// Package repos creates and clones the repositories milepost owns for projects
// (design: fuda-inbox, section 8). git runs in the server process with the
// owner's credentials, like the fetches of agent sessions and Refine.
package repos

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/gitenv"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

const (
	// cloneTimeout bounds a clone: a large repository over a slow link still
	// fits, a hung transport does not hold the lock forever.
	cloneTimeout = 10 * time.Minute
	initTimeout  = time.Minute
)

// scpURL is git's scp-like syntax, user@host:path. The host part cannot hold
// ":", so transport prefixes such as ext:: never match.
var scpURL = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9][A-Za-z0-9.-]*:[^:\s][^\s]*$`)

// CheckURL accepts the remote URLs Create repository may clone: https://,
// ssh:// and scp-style user@host:path. Other transports (file://, ext::) could
// read local files or run commands, and a leading "-" would be an option.
func CheckURL(u string) error {
	bad := func(why string) error {
		return fmt.Errorf("%w: remote URL %q %s", store.ErrInvalid, u, why)
	}
	if u == "" {
		return bad("is empty")
	}
	if strings.HasPrefix(u, "-") {
		return bad("must not start with -")
	}
	if strings.IndexFunc(u, func(r rune) bool { return r <= ' ' || r == 0x7f }) >= 0 {
		return bad("must not contain spaces or control characters")
	}
	if strings.Contains(u, "://") {
		pu, err := url.Parse(u)
		if err != nil || (pu.Scheme != "https" && pu.Scheme != "ssh") || pu.Host == "" {
			return bad("must use https://, ssh:// or user@host:path")
		}
		return nil
	}
	if !scpURL.MatchString(u) {
		return bad("must use https://, ssh:// or user@host:path")
	}
	return nil
}

// Manager creates repositories under its root, one directory per project.
type Manager struct {
	root string
	// allowProtocol is GIT_ALLOW_PROTOCOL for clones, and checkURL vets a URL
	// before git sees it. Tests widen both to clone local repositories.
	allowProtocol string
	checkURL      func(string) error

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// New returns a Manager for the repos directory root (config [repos] dir).
func New(root string) *Manager {
	return &Manager{root: root, allowProtocol: "https:ssh", checkURL: CheckURL, locks: map[string]*sync.Mutex{}}
}

// Root is the directory managed repositories live in.
func (m *Manager) Root() string { return m.root }

// lock serializes creation and cloning per project, so two requests (or a
// request and a session start) cannot work on the same directory at once.
func (m *Manager) lock(projectID string) func() {
	m.mu.Lock()
	l, ok := m.locks[projectID]
	if !ok {
		l = &sync.Mutex{}
		m.locks[projectID] = l
	}
	m.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// Create makes the project's repository under the root and records it: git
// init with a README commit when cloneURL is empty, git clone otherwise. The
// directory is named after the lowercase prefix and must not exist yet. A
// failure leaves the project unchanged and removes what it created.
func (m *Manager) Create(ctx context.Context, st *store.Store, actor, prefix, cloneURL string) (*model.Project, error) {
	if cloneURL != "" {
		if err := m.checkURL(cloneURL); err != nil {
			return nil, err
		}
	}
	p, err := st.GetProject(ctx, prefix)
	if err != nil {
		return nil, err
	}
	unlock := m.lock(p.ID)
	defer unlock()
	// Read again under the lock: a request that held it may have finished.
	if p, err = st.GetProject(ctx, prefix); err != nil {
		return nil, err
	}
	if p.RepoPath != nil {
		return nil, fmt.Errorf("%w: project %s already has a repository at %s", store.ErrConflict, p.Prefix, *p.RepoPath)
	}
	dir := filepath.Join(m.root, strings.ToLower(p.Prefix))
	if _, err := os.Lstat(dir); err == nil {
		return nil, fmt.Errorf("%w: %s already exists; move or delete it first, it is not adopted", store.ErrInvalid, dir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("check %s: %w", dir, err)
	}
	if err := os.MkdirAll(m.root, 0o755); err != nil {
		return nil, fmt.Errorf("create repos directory: %w", err)
	}
	if cloneURL == "" {
		err = m.initRepo(ctx, dir, p)
	} else {
		err = m.clone(ctx, cloneURL, dir)
	}
	if err == nil {
		var out *model.Project
		if out, err = st.SetProjectRepository(ctx, actor, p.Prefix, dir, cloneURL); err == nil {
			return out, nil
		}
	}
	// dir did not exist before, so all of it is this attempt's.
	_ = os.RemoveAll(dir)
	return nil, err
}

// EnsureCheckout clones a project's repository again when it has a clone URL
// and its directory is missing (a new machine, a deleted folder). Anything
// else is left to the caller's own check of the path.
func (m *Manager) EnsureCheckout(ctx context.Context, p *model.Project) error {
	if p.RepoPath == nil || p.RepoCloneURL == "" {
		return nil
	}
	dir := *p.RepoPath
	if _, err := os.Lstat(dir); err == nil {
		return nil
	}
	unlock := m.lock(p.ID)
	defer unlock()
	if _, err := os.Lstat(dir); err == nil {
		return nil
	}
	// The value may come from an import, not from Create.
	if err := m.checkURL(p.RepoCloneURL); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(dir), err)
	}
	if err := m.clone(ctx, p.RepoCloneURL, dir); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	return nil
}

func (m *Manager) clone(ctx context.Context, cloneURL, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, cloneTimeout)
	defer cancel()
	// "--" ends the options, so the URL and the path are never read as one.
	if out, err := m.run(ctx, filepath.Dir(dir), "clone", "--quiet", "--", cloneURL, dir); err != nil {
		return fmt.Errorf("%w: git clone %s failed: %s", store.ErrInvalid, cloneURL, gitMessage(out, err))
	}
	return nil
}

func (m *Manager) initRepo(ctx context.Context, dir string, p *model.Project) error {
	ctx, cancel := context.WithTimeout(ctx, initTimeout)
	defer cancel()
	fail := func(step string, out []byte, err error) error {
		return fmt.Errorf("%w: git %s failed: %s", store.ErrInvalid, step, gitMessage(out, err))
	}
	if out, err := m.run(ctx, m.root, "init", "--quiet", "-b", "main", "--", dir); err != nil {
		return fail("init", out, err)
	}
	readme := "# " + p.Name + "\n"
	if d := strings.TrimSpace(p.Description); d != "" {
		readme += "\n" + d + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte(readme), 0o644); err != nil {
		return fmt.Errorf("write README.md: %w", err)
	}
	if out, err := m.run(ctx, dir, "add", "README.md"); err != nil {
		return fail("add", out, err)
	}
	// The owner's git config applies (identity, signing), as for the merges
	// milepost makes.
	if out, err := m.run(ctx, dir, "commit", "--quiet", "-m", "Initial commit"); err != nil {
		return fail("commit", out, err)
	}
	return nil
}

func (m *Manager) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	// A credential prompt would hang the server: fail instead.
	cmd.Env = append(gitenv.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL="+m.allowProtocol)
	// ssh or git-remote-https can hold the pipes after git was killed at the
	// deadline, so stop waiting for them shortly after.
	cmd.WaitDelay = 2 * time.Second
	return cmd.CombinedOutput()
}

// gitMessage is git's own explanation, or the exit error when it printed none.
func gitMessage(out []byte, err error) string {
	if s := strings.TrimSpace(string(out)); s != "" {
		return s
	}
	return err.Error()
}
