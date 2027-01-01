// Package ops does the work of the runner jobs. It is the closed list of what
// the server can ask a runner to do: there is no operation that runs a command
// the server sends as text.
package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/binaries"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/preview"
	"github.com/ksoichiro/milepost/internal/refine"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/runner/load"
)

// Names of the tools a runner reports.
const (
	Git = "git"
	GH  = "gh"
)

// checkTimeout bounds each program that is started to look at the machine.
const checkTimeout = 10 * time.Second

// maxPreviews is the most the server reads in a heartbeat.
const maxPreviews = 200

// Runner runs jobs on this machine.
type Runner struct {
	// Detector finds claude and codex.
	Detector *binaries.Detector
	// Find returns the path of git or gh, empty when it is missing.
	Find func(name string) string
	// Usage reads the plan usage of a backend.
	Usage func(ctx context.Context, backend string) (json.RawMessage, error)
	// Repos reads repositories.
	Repos runner.RepoReader
	// Env is the environment of the programs, nil for this process's own.
	Env []string
	// KeepDetection leaves the detector alone on a Refresh. The server's own
	// detection belongs to the server, and the owner can repeat it.
	KeepDetection bool
	// SkipSignIn leaves out whether the tools are signed in, for a throwaway
	// server that must not look at the owner's accounts.
	SkipSignIn bool
	// AI runs the ai.* jobs.
	AI *refine.Executor
	// Agent does the operations of agent sessions.
	Agent *agent.RemoteExecutor
	// PreviewRegistry is where this machine's previews are; a zero Root means
	// the default place.
	PreviewRegistry preview.Registry
	// Meter reads how busy this machine is.
	Meter load.Meter

	mu   sync.Mutex
	caps model.RunnerCapabilities
}

// Capabilities implements worker.Executor.
func (r *Runner) Capabilities() model.RunnerCapabilities {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.caps
}

// Sessions implements worker.SessionLister.
func (r *Runner) Sessions() ([]string, bool) {
	if r.Agent == nil {
		return nil, false
	}
	return r.Agent.Sessions()
}

// Load implements worker.LoadReader.
func (r *Runner) Load() *model.RunnerLoad { return r.Meter.Load() }

// Previews implements worker.PreviewLister. A preview without a public origin
// has a loopback address, which is of no use on another machine. The server
// compares the worktree with the path of a session and cannot resolve links on
// this machine, so the path is given as sessions record it.
func (r *Runner) Previews() []model.RunnerPreview {
	reg := r.PreviewRegistry
	if reg.Root == "" {
		reg = preview.DefaultRegistry()
	}
	entries, err := reg.List()
	if err != nil {
		return nil
	}
	// Each is asked whether it answers, which must not hold up the heartbeat.
	found := make([]string, len(entries))
	var wg sync.WaitGroup
	for i, e := range entries {
		if u := preview.PublicURL(reg, e); strings.HasPrefix(u, "https://") {
			wg.Go(func() {
				if e.Running() {
					found[i] = u
				}
			})
		}
	}
	wg.Wait()
	var out []model.RunnerPreview
	for i, u := range found {
		if u != "" && len(out) < maxPreviews {
			wt := entries[i].Worktree
			if r.Agent != nil {
				wt = r.Agent.Worktrees.SessionPath(wt)
			}
			out = append(out, model.RunnerPreview{Worktree: wt, URL: u})
		}
	}
	return out
}

// KeepFiles implements worker.FileKeeper.
func (r *Runner) KeepFiles(retention time.Duration) {
	if r.Agent != nil {
		r.Agent.KeepFiles(retention)
	}
}

// Refresh implements worker.Executor.
func (r *Runner) Refresh(ctx context.Context) { r.refresh(ctx, !r.KeepDetection) }

func (r *Runner) refresh(ctx context.Context, detect bool) model.RunnerCapabilities {
	if detect {
		r.Detector.Detect(ctx)
	}
	tools := map[string]model.RunnerTool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	add := func(name, path, version string, signedIn func(context.Context, string) *bool) {
		wg.Go(func() {
			t := model.RunnerTool{Found: path != "", Version: version}
			if t.Found && version == "" {
				t.Version = r.version(ctx, path)
			}
			if t.Found && signedIn != nil && !r.SkipSignIn {
				t.SignedIn = signedIn(ctx, path)
			}
			mu.Lock()
			defer mu.Unlock()
			tools[name] = t
		})
	}
	versions := map[string]string{}
	for _, i := range r.Detector.Snapshot() {
		versions[i.Name] = i.Version
	}
	add(binaries.Claude, r.Detector.Path(binaries.Claude), versions[binaries.Claude], r.claudeSignedIn)
	add(binaries.Codex, r.Detector.Path(binaries.Codex), versions[binaries.Codex], r.exitZero("login", "status"))
	add(Git, r.Find(Git), "", nil)
	add(GH, r.Find(GH), "", r.exitZero("auth", "token"))
	wg.Wait()
	caps := model.RunnerCapabilities{Tools: tools}
	if ctx.Err() != nil {
		// The checks were cut off, so they say nothing about the machine.
		return r.Capabilities()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.caps = caps
	return caps
}

// output runs a program and returns what it wrote. It ends the program's whole
// process group when ctx ends.
func (r *Runner) output(ctx context.Context, path string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // a detected tool with fixed arguments
	cmd.Env = r.Env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	return cmd.Output()
}

func (r *Runner) version(ctx context.Context, path string) string {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	out, err := r.output(ctx, path, "--version")
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return line[:min(len(line), 200)]
}

// exitZero tells from the exit code whether a tool is signed in. What the tool
// prints, which for gh is the token itself, is dropped.
func (r *Runner) exitZero(args ...string) func(context.Context, string) *bool {
	return func(ctx context.Context, path string) *bool {
		ctx, cancel := context.WithTimeout(ctx, checkTimeout)
		defer cancel()
		_, err := r.output(ctx, path, args...)
		return signedIn(ctx, err)
	}
}

// signedIn reads the exit code. Nil means that the tool gave no answer.
func signedIn(ctx context.Context, err error) *bool {
	var exit *exec.ExitError
	ok := err == nil
	if !ok && (ctx.Err() != nil || !errors.As(err, &exit)) {
		return nil
	}
	return &ok
}

// claudeSignedIn asks claude, which answers in JSON with loggedIn, and falls
// back to the exit code.
func (r *Runner) claudeSignedIn(ctx context.Context, path string) *bool {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	out, err := r.output(ctx, path, "auth", "status")
	var status struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	if json.Unmarshal(out, &status) == nil && status.LoggedIn != nil {
		return status.LoggedIn
	}
	return signedIn(ctx, err)
}

// Run implements worker.Executor.
func (r *Runner) Run(ctx context.Context, job model.RunnerClaimedJob, log io.Writer, image func(context.Context, string) (model.RefineImage, error)) (json.RawMessage, error) {
	if r.AI != nil && strings.HasPrefix(job.Kind, "ai.") {
		return r.AI.Do(ctx, job, log, image)
	}
	if r.Agent != nil && r.Agent.Handles(job.Kind) {
		return r.Agent.Do(ctx, job)
	}
	switch job.Kind {
	case model.RunnerJobRepoCheck:
		var in model.RunnerRepoCheckPayload
		if err := decode(job.Payload, &in); err != nil {
			return nil, err
		}
		return encode(ctx, r.checkRepo(ctx, in.Path))
	case model.RunnerJobProbeVersions:
		return encode(ctx, r.refresh(ctx, true))
	case model.RunnerJobProbeCodexModels:
		models, err := r.codexModels(ctx)
		if err != nil {
			return nil, err
		}
		return encode(ctx, models)
	case model.RunnerJobProbeUsage:
		var in model.RunnerProbeUsagePayload
		if err := decode(job.Payload, &in); err != nil {
			return nil, err
		}
		return r.Usage(ctx, in.Backend)
	}
	return nil, fmt.Errorf("this runner does not know the operation %q, update milepost on it", job.Kind)
}

// JobTypes returns the types of every kind of job that Run does.
func JobTypes() map[string]runner.JobTypes {
	out := map[string]runner.JobTypes{
		model.RunnerJobRepoCheck:        {Payload: reflect.TypeFor[model.RunnerRepoCheckPayload](), Result: reflect.TypeFor[model.RunnerPathCheck]()},
		model.RunnerJobProbeVersions:    {Result: reflect.TypeFor[model.RunnerCapabilities]()},
		model.RunnerJobProbeCodexModels: {Result: reflect.TypeFor[model.RunnerCodexModels]()},
		// The usage is passed on as the CLI of the backend wrote it.
		model.RunnerJobProbeUsage: {Payload: reflect.TypeFor[model.RunnerProbeUsagePayload](), Result: reflect.TypeFor[json.RawMessage]()},
	}
	maps.Copy(out, refine.JobTypes())
	maps.Copy(out, agent.RemoteJobTypes())
	return out
}

func decode(payload json.RawMessage, v any) error {
	if err := json.Unmarshal(payload, v); err != nil {
		return fmt.Errorf("read the job's payload: %w", err)
	}
	return nil
}

// encode returns v as a result, unless ctx ended meanwhile: a check that was
// cut off looks like a failed one.
func encode(ctx context.Context, v any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func (r *Runner) checkRepo(ctx context.Context, path string) model.RunnerPathCheck {
	out := model.RunnerPathCheck{Path: path}
	fail := func(msg string) model.RunnerPathCheck {
		out.Error, out.CheckedAt = msg, time.Now().UTC()
		return out
	}
	if err := r.Repos.CheckDir(ctx, path); err != nil {
		return fail(err.Error())
	}
	git := r.Find(Git)
	if git == "" {
		return fail("git was not found on this machine")
	}
	if _, err := r.output(ctx, git, "-C", path, "rev-parse", "--git-dir"); err != nil {
		msg := err.Error()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			msg = string(bytes.TrimSpace(exit.Stderr))
		}
		return fail("git cannot read it: " + msg)
	}
	out.OK = true
	out.OriginURL = r.Repos.OriginURL(ctx, path)
	// A repository without a commit has no main branch yet, which is fine here.
	out.MainBranch, _ = r.Repos.MainBranch(ctx, path)
	out.CheckedAt = time.Now().UTC()
	return out
}

// codexModels returns the models Codex offers in its own picker.
func (r *Runner) codexModels(ctx context.Context) (model.RunnerCodexModels, error) {
	out := model.RunnerCodexModels{Models: []model.RunnerCodexModel{}}
	path := r.Detector.Path(binaries.Codex)
	if path == "" {
		return out, errors.New("codex was not found on this machine")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*checkTimeout)
	defer cancel()
	b, err := r.output(ctx, path, "debug", "models")
	if err != nil {
		return out, fmt.Errorf("read the models of codex: %w", err)
	}
	var list struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Visibility  string `json:"visibility"`
		} `json:"models"`
	}
	if err := json.Unmarshal(b, &list); err != nil {
		return out, fmt.Errorf("read the models of codex: %w", err)
	}
	for _, m := range list.Models {
		if m.Slug != "" && m.Visibility == "list" {
			name := m.DisplayName
			if name == "" {
				name = m.Slug
			}
			out.Models = append(out.Models, model.RunnerCodexModel{ID: m.Slug, Name: name})
		}
	}
	return out, nil
}
