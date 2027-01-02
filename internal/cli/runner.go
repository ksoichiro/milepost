package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/binaries"
	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/config"
	"github.com/ksoichiro/milepost/internal/gitenv"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/refine"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/runner/ops"
	"github.com/ksoichiro/milepost/internal/runner/selfupdate"
	"github.com/ksoichiro/milepost/internal/runner/worker"
	"github.com/ksoichiro/milepost/internal/updater"
	"github.com/ksoichiro/milepost/internal/usageprobe"
)

func newRunnerCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "runner", Short: "Run work for a server on another machine, and manage such machines"}
	cmd.AddCommand(newRunnerListCmd(a), newRunnerAddCmd(a), newRunnerRevokeCmd(a), newRunnerDefaultCmd(a), newRunnerJobsCmd(a), newRunnerCancelCmd(a), newRunnerRegisterCmd(), newRunnerRunCmd(), newRunnerCheckCmd())
	return cmd
}

func newRunnerListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List runners",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			runners, err := a.client.ListRunners(ctx(cmd))
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), runners)
			}
			rows := make([][]string, 0, len(runners))
			for _, r := range runners {
				seen := ""
				if r.LastSeenAt != nil {
					seen = r.LastSeenAt.Local().Format("2006-01-02 15:04:05")
				}
				rows = append(rows, []string{r.Name, r.Status, r.Version, strings.Trim(r.OS+"/"+r.Arch, "/"), toolsText(r.Capabilities), seen})
			}
			printTable(cmd.OutOrStdout(), []string{"NAME", "STATUS", "VERSION", "MACHINE", "TOOLS", "LAST SEEN"}, rows)
			return nil
		},
	}
}

// toolsText names the tools a runner found, and what the owner has to sign in to.
func toolsText(c model.RunnerCapabilities) string {
	var out []string
	for _, name := range []string{binaries.Claude, binaries.Codex, ops.Git, ops.GH} {
		t := c.Tools[name]
		switch {
		case !t.Found:
		case t.SignedIn != nil && !*t.SignedIn:
			out = append(out, name+" (not signed in)")
		default:
			out = append(out, name)
		}
	}
	return strings.Join(out, ", ")
}

func newRunnerAddCmd(a *app) *cobra.Command {
	var newCode bool
	cmd := &cobra.Command{
		Use:   "add <NAME>",
		Short: "Add a runner and print the one-time code that registers it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			issue := a.client.AddRunner
			if newCode {
				issue = a.client.NewRunnerCode
			}
			e, err := issue(ctx(cmd), args[0])
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), e)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), `code for %s, valid until %s:

  %s

On that machine run this command and paste the code, then start `+"`milepost runner run`"+`:

  milepost runner register --url <URL of this server as that machine reaches it>
`, e.Runner.Name, e.ExpiresAt.Local().Format("15:04:05"), e.Code)
			return err
		},
	}
	cmd.Flags().BoolVar(&newCode, "new-code", false, "issue a new code for a runner that exists, when the first one ran out or its machine lost the token")
	return cmd
}

func newRunnerRevokeCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "revoke <NAME>",
		Short: "Take a runner's access away for good",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := a.client.RevokeRunner(ctx(cmd), args[0])
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), r)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "revoked runner %s\n", r.Name)
			return err
		},
	}
}

func newRunnerDefaultCmd(a *app) *cobra.Command {
	var clearList bool
	cmd := &cobra.Command{
		Use:   "default [NAME...]",
		Short: "Show or set the runners of work that belongs to no project",
		Long: "Show or set the runners of work that belongs to no project with its own list,\n" +
			"such as AI search and Inbox sort. The names are in order of preference, and\n" +
			"\"local\" is the server's own machine. An empty list runs the work on the server.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if clearList && len(args) > 0 {
				return errors.New("give either runner names or --clear")
			}
			var list []model.ProjectRunner
			var err error
			if clearList || len(args) > 0 {
				list, err = a.client.SetDefaultRunners(ctx(cmd), args)
			} else {
				list, err = a.client.DefaultRunners(ctx(cmd))
			}
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), list)
			}
			if len(list) == 0 {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), "no default runners, the work runs on the server")
				return err
			}
			rows := make([][]string, 0, len(list))
			for _, r := range list {
				rows = append(rows, []string{r.Name, r.Status})
			}
			printTable(cmd.OutOrStdout(), []string{"NAME", "STATUS"}, rows)
			return nil
		},
	}
	cmd.Flags().BoolVar(&clearList, "clear", false, "empty the list, so that the work runs on the server")
	return cmd
}

func newRunnerJobsCmd(a *app) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "jobs",
		Short: "List the jobs that wait for a runner or run on one",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// One request per state: the server cuts a long list off, and ended
			// jobs must not push out what still waits.
			states := []string{model.RunnerJobWaiting, model.RunnerJobRunning}
			if all {
				states = []string{""}
			}
			jobs := []model.RunnerJob{}
			for _, state := range states {
				got, err := a.client.ListRunnerJobs(ctx(cmd), state, "")
				if err != nil {
					return err
				}
				jobs = append(jobs, got...)
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), jobs)
			}
			rows := make([][]string, 0, len(jobs))
			for _, j := range jobs {
				on := j.Runner
				if on == "" {
					on = j.PinnedRunner
				}
				rows = append(rows, []string{j.ID, j.Kind, j.State, on, j.ProjectPrefix, j.CreatedAt.Local().Format("2006-01-02 15:04:05"), j.Error})
			}
			printTable(cmd.OutOrStdout(), []string{"ID", "KIND", "STATE", "RUNNER", "PROJECT", "CREATED", "ERROR"}, rows)
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "also list jobs that ended")
	return cmd
}

func newRunnerCancelCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "cancel <JOB-ID>",
		Short: "Cancel a job that waits for a runner or runs on one",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			j, err := a.client.CancelRunnerJob(ctx(cmd), args[0])
			if err != nil {
				return err
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), j)
			}
			// A running job ends once its runner has stopped it.
			text := "canceled"
			if !j.Final() {
				text = "asked the runner to stop"
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", j.ID, text)
			return err
		},
	}
}

func newRunnerRegisterCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "register",
		Short: "Register this machine as a runner with a one-time code read from standard input",
		Long: "Register this machine as a runner. The code comes from `milepost runner add` on\n" +
			"the server's side and is read from standard input. The token it is exchanged for\n" +
			"is written to runner.toml next to config.toml.",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.LoadWithoutToken()
			if err != nil {
				return err
			}
			url := cfg.URL
			if cmd.Flags().Changed("url") {
				url, _ = cmd.Flags().GetString("url")
			}
			if err := config.CheckRunnerURL(url); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Paste the code for %s and press Enter: ", url)
			line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return fmt.Errorf("read the code: %w", err)
			}
			code := strings.TrimSpace(line)
			if code == "" {
				return errors.New("no code was given")
			}
			reg, err := client.NewRunner(url, "").Register(ctx(cmd), code)
			if err != nil {
				return err
			}
			r := config.Runner{URL: url, Name: reg.Name, Token: reg.Token, MaxAI: model.DefaultRunnerMaxAI, MaxOps: model.DefaultRunnerMaxOps}
			// A second registration keeps the limits the owner set by hand.
			if old, err := config.LoadRunner(); err == nil {
				r.MaxAI, r.MaxOps = old.MaxAI, old.MaxOps
			}
			if err := config.SaveRunner(r); err != nil {
				return fmt.Errorf("the code is used up but its token could not be stored, issue a new one with `milepost runner add --new-code %s`: %w", reg.Name, err)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "registered as %s, written to %s\nstart it with `milepost runner run`\n", reg.Name, config.RunnerFilePath())
			return err
		},
	}
}

func newRunnerRunCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "run",
		Short:       "Run work for the server this machine is registered with",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.LoadWithoutToken()
			if err != nil {
				return err
			}
			r, err := config.LoadRunner()
			if err != nil {
				return err
			}
			// Before anything that could fail in a new version: what fails below counts
			// against it.
			up, err := newSelfUpdater(cfg)
			if err != nil {
				return err
			}
			if up.Start() {
				return nil
			}
			c, stop := notifyContext(ctx(cmd), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			login := serverLoginEnv(cfg)
			gitenv.Set(login)
			det := newDetector(cfg.Refine)
			exec := newRunnerOps(cfg, det, login)
			if exec.Agent.Hosts, err = newHostSet(cfg, det, r.URL); err != nil {
				return err
			}
			if exec.Agent.Terminals, err = newTerminalSet(cfg, r.URL); err != nil {
				return err
			}
			slog.Info("milepost runner started", "version", Version, "name", r.Name, "server", r.URL)
			err = worker.New(worker.Options{
				API:      worker.Remote{Client: client.NewRunner(r.URL, r.Token)},
				Exec:     exec,
				StateDir: runnerStateDir(cfg),
				Version:  Version, MaxAI: r.MaxAI, MaxOps: r.MaxOps,
				Updater: up,
			}).Run(c)
			if errors.Is(err, worker.ErrRunning) {
				// A second start by hand says nothing about a version on trial.
				up.Unreachable()
			}
			if errors.Is(err, worker.ErrRevoked) {
				return fmt.Errorf("%w, register this machine again with `milepost runner register`", err)
			}
			return err
		},
	}
}

func runnerStateDir(cfg config.Config) string { return filepath.Join(cfg.DataDir, "runner") }

// newSelfUpdater lets this process follow the version of the server.
func newSelfUpdater(cfg config.Config) (*selfupdate.Updater, error) {
	binary, err := os.Executable()
	if err == nil {
		// The swap has to replace the file, not a link to it.
		binary, err = filepath.EvalSymlinks(binary)
	}
	if err != nil {
		return nil, fmt.Errorf("find this binary: %w", err)
	}
	return selfupdate.New(selfupdate.Config{
		Dir: runnerStateDir(cfg), Binary: binary, Commit: cleanCommit(), Enabled: cfg.Runner.AutoUpdate,
		Source: updater.PublishedBuilds(), Platform: goruntime.GOOS + "-" + goruntime.GOARCH,
	}), nil
}

// exitError ends the process with a code of its own.
type exitError struct {
	error
	code int
}

func (e exitError) Unwrap() error { return e.error }

// ExitCode is the exit code for an error of Execute.
func ExitCode(err error) int {
	var e exitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &e):
		return e.code
	}
	return 1
}

func newRunnerCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Check that this binary can run as the runner of this machine",
		Long: "Read the configuration and the registration of this machine and ask the server\n" +
			"for its health. Nothing is changed. A runner that updates itself runs this with\n" +
			"the new version first. The exit code is 3 when only the server did not answer.",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := config.LoadWithoutToken(); err != nil {
				return err
			}
			r, err := config.LoadRunner()
			if err != nil {
				return err
			}
			c, cancel := context.WithTimeout(ctx(cmd), 20*time.Second)
			defer cancel()
			if _, err := client.New(r.URL, "", "").Health(c); err != nil {
				return exitError{fmt.Errorf("ask the server for its health: %w", err), selfupdate.ExitUnreachable}
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "milepost %s can run as %s for %s\n", Version, r.Name, r.URL)
			return err
		},
	}
}

// newRunnerOps builds what does the work of a runner on this machine.
func newRunnerOps(cfg config.Config, det *binaries.Detector, login []string) *ops.Runner {
	look := newLookPath(exec.LookPath, func() ([]string, error) { return login, nil })
	find := func(name string) string {
		var p string
		if name == ops.GH {
			p, _ = agent.ResolveGH(cfg.GitHub.GhPath, look)
		} else if p, _ = look(name); p == "" && name == ops.Git {
			p, _ = lookGit()
		}
		return p
	}
	readTools, _ := refine.CleanReadTools(cfg.Sort.ReadTools)
	return &ops.Runner{
		AI:         refine.NewExecutor(newAIBackend(cfg.Refine, det), readTools, cfg.Sort.CodexRead),
		Agent:      newRemoteExecutor(cfg, login, look),
		Detector:   det,
		Find:       find,
		Usage:      usageprobe.Prober{Path: det.Path, Reason: det.Reason}.Probe,
		Repos:      runner.Local{},
		Env:        login,
		SkipSignIn: cfg.Agent.Stub,
	}
}

// newAIBackend returns how this machine starts claude and codex for a job. The
// path is read for every job, since the detection can find another one later.
func newAIBackend(rc config.Refine, det *binaries.Detector) func(string, time.Duration) (refine.Runner, error) {
	// Empty turns the read step of an inbox sort off, as on the server.
	guard, err := os.Executable()
	if err != nil {
		slog.Warn("inbox sort: the read step is off, the milepost binary was not found", "err", err)
		guard = ""
	}
	return func(name string, timeout time.Duration) (refine.Runner, error) {
		path := det.Path(name)
		if path == "" {
			if reason := det.Reason(name); reason != "" {
				return nil, errors.New(reason)
			}
			return nil, fmt.Errorf("%s was not found on this machine", name)
		}
		if timeout <= 0 {
			timeout = time.Duration(rc.Timeout)
		}
		if name == model.RefineBackendCodex {
			return &refine.CodexRunner{Path: path, Timeout: timeout}, nil
		}
		return &refine.ClaudeRunner{Path: path, Timeout: timeout, GuardPath: guard}, nil
	}
}

// parseProjectRunners reads the --runner values of project update.
func parseProjectRunners(args []string) ([]model.ProjectRunnerInput, error) {
	out := []model.ProjectRunnerInput{}
	if len(args) == 1 && args[0] == "" {
		return out, nil
	}
	for _, a := range args {
		name, path, found := strings.Cut(a, "=")
		if name == "" || (found && path == "") || (!found && name != model.LocalRunnerID) {
			return nil, fmt.Errorf("--runner %q: want name=path, or local for the server's own machine", a)
		}
		out = append(out, model.ProjectRunnerInput{Runner: name, RepoPath: path})
	}
	return out, nil
}

// pathCheckText says what a runner found at a project's path.
func pathCheckText(c *model.RunnerPathCheck) string {
	switch {
	case c == nil:
		return "not checked yet"
	case c.OK:
		return "ok"
	}
	return c.Error
}

// runnerSweepEvery is how often expired leases are looked for. runnerGap is a
// pause between two looks that only a sleep of the machine explains.
const (
	runnerSweepEvery = 5 * time.Second
	runnerGap        = 30 * time.Second
)

// runnerQueue is the part of the store the sweep works on.
type runnerQueue interface {
	GraceRunners(ctx context.Context, stopped time.Time) error
	SweepRunnerJobs(ctx context.Context) error
}

// sweepRunnerJobs ends expired leases until ctx ends. After the machine slept
// it first gives every runner time to be heard again.
func sweepRunnerJobs(ctx context.Context, st runnerQueue, every time.Duration, now func() time.Time) {
	// A wall clock time, since the monotonic clock stands still during a sleep.
	last := now().Round(0)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		at := now().Round(0)
		if at.Sub(last) > runnerGap {
			if err := st.GraceRunners(ctx, last); err != nil && ctx.Err() == nil {
				slog.Error("extend runner leases after a pause", "err", err)
				continue // without the extension the sweep would take jobs from good runners
			}
		}
		last = at
		if err := st.SweepRunnerJobs(ctx); err != nil && ctx.Err() == nil {
			slog.Error("sweep runner jobs", "err", err)
		}
	}
}
