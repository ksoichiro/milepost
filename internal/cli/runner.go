package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"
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
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/runner/ops"
	"github.com/ksoichiro/milepost/internal/runner/worker"
	"github.com/ksoichiro/milepost/internal/usageprobe"
)

func newRunnerCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "runner", Short: "Run work for a server on another machine, and manage such machines"}
	cmd.AddCommand(newRunnerListCmd(a), newRunnerAddCmd(a), newRunnerRevokeCmd(a), newRunnerRegisterCmd(), newRunnerRunCmd())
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
			c, stop := notifyContext(ctx(cmd), syscall.SIGINT, syscall.SIGTERM)
			defer stop()
			login := serverLoginEnv(cfg)
			gitenv.Set(login)
			slog.Info("milepost runner started", "version", Version, "name", r.Name, "server", r.URL)
			err = worker.New(worker.Options{
				API:      worker.Remote{Client: client.NewRunner(r.URL, r.Token)},
				Exec:     newRunnerOps(cfg, newDetector(cfg.Refine), login),
				StateDir: filepath.Join(cfg.DataDir, "runner"),
				Version:  Version, MaxAI: r.MaxAI, MaxOps: r.MaxOps,
			}).Run(c)
			if errors.Is(err, worker.ErrRevoked) {
				return fmt.Errorf("%w, register this machine again with `milepost runner register`", err)
			}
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
	return &ops.Runner{
		Detector:   det,
		Find:       find,
		Usage:      usageprobe.Prober{Path: det.Path, Reason: det.Reason}.Probe,
		Repos:      runner.Local{},
		Env:        login,
		SkipSignIn: cfg.Agent.Stub,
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
