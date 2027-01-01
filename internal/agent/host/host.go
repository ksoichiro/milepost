// Package host is `milepost agent host`: the process that owns one claude
// conversation. It runs claude with stream-json on stdio, uploads what claude
// prints to the server as numbered events, and writes the commands it polls
// from the server to claude's stdin (design 4.3). It talks to the server only
// over HTTP and must not import package agent, which imports this package.
package host

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/ksoichiro/milepost/internal/agent/codex"
	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/agent/stream"
	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/plugins"
)

// backoffStart is the first retry delay after a failed request. A variable so
// TestMain can shorten it before any test starts.
var backoffStart = time.Second

// writeObservers lets a test learn that a host is about to write to claude's
// stdin, which cannot be seen from outside while the write blocks. Keyed by
// Config.SpoolDir (a func(n int) given the byte length of the line), so parallel tests do not see each
// other's writes. Nothing registers in production.
var writeObservers sync.Map

// StopGrace is how long the host gives claude to exit after its stdin closed,
// before it kills claude's process group. Whoever stops a host must wait
// longer than this before killing it, or claude is orphaned.
const StopGrace = 10 * time.Second

const (
	backoffMax = 30 * time.Second
	pollWait   = 25 * time.Second
	// flushTimeout bounds the final upload when the server is down. What is
	// left stays in the spool for the next host of the session.
	flushTimeout = 30 * time.Second
	// requestTimeout bounds one upload or ack, so a hung request cannot hold
	// up a stop.
	requestTimeout = 10 * time.Second
	// imageTimeout bounds moving one image, which can be several MiB.
	imageTimeout = 30 * time.Second
	batchEvents  = 100
	batchBytes   = 8 << 20
	stderrKeep   = 20
	stderrLine   = 64 << 10

	defaultIdleTimeout = 12 * time.Hour
)

// Config configures Run.
type Config struct {
	SessionID string
	Client    *client.Client
	// ClaudeArgv is the claude command; Run appends ClaudeArgs to it.
	ClaudeArgv []string
	// CodexArgv is the codex command for sessions of backend codex; Run appends
	// the app-server subcommand to it. Empty means "codex".
	CodexArgv []string
	// Env is claude's environment; nil means the host's own.
	Env []string
	// SpoolDir holds <session>.jsonl, every event until the server has it.
	// Empty keeps events in memory only.
	SpoolDir string
	// IdleTimeout ends claude after this long in the idle state (default 12h).
	IdleTimeout time.Duration
	// StopGrace is how long claude gets to exit after its stdin closed before
	// its process group is killed (default StopGrace). A field, not a package
	// variable, so parallel tests can each shorten it.
	StopGrace time.Duration
	// Logf writes the host's log; nil discards it.
	Logf func(string, ...any)
	// EnvWarning, when set, is recorded as a host/warning event. The CLI sets
	// it when it fell back to its own environment.
	EnvWarning string
	// Binary, URL and Token go into the injected plugin's wrapper script
	// (WritePlugin). Binary is this milepost executable.
	Binary, URL, Token string
}

// ClaudeArgs returns claude's flags for the session (design 4.4).
//
// pluginDir, when set, is the milepost plugin written for this session. It is
// passed on every start and resume, and replaces an installed plugin of the
// same name, so the owner's own copy never competes with it.
func ClaudeArgs(info client.AgentHostInfo, pluginDir string) []string {
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--replay-user-messages", "--permission-prompts", "host", "--permission-prompt-tool", "stdio"}
	if info.PermissionMode != "" {
		args = append(args, "--permission-mode", info.PermissionMode)
	}
	if info.Resume {
		args = append(args, "--resume", info.ConversationID)
		if r := info.Rewind; r != nil && r.ResumeAt != "" && r.DropsTurn != "" {
			// claude cuts its transcript back to the entry and refuses when
			// that would drop anything but the declared turn.
			args = append(args, "--resume-session-at", r.ResumeAt, "--resume-drops-turn", r.DropsTurn)
		}
	} else {
		args = append(args, "--session-id", info.ConversationID)
	}
	if info.Model != "" {
		args = append(args, "--model", info.Model)
	}
	if info.Effort != "" {
		args = append(args, "--effort", info.Effort)
	}
	if info.AppendSystemPrompt != "" {
		args = append(args, "--append-system-prompt", info.AppendSystemPrompt)
	}
	if len(info.DisallowedTools) > 0 {
		args = append(args, "--disallowedTools", strings.Join(info.DisallowedTools, ","))
	}
	if len(info.AllowedTools) > 0 {
		args = append(args, "--allowedTools", strings.Join(info.AllowedTools, ","))
	}
	for _, d := range info.AddDirs {
		args = append(args, "--add-dir", d)
	}
	if pluginDir != "" {
		args = append(args, "--plugin-dir", pluginDir)
	}
	return args
}

type exitPayload struct {
	Code    int      `json:"code"`
	Reason  string   `json:"reason,omitempty"`
	Message string   `json:"message,omitempty"`
	Stderr  []string `json:"stderr,omitempty"`
}

type host struct {
	cfg  Config
	logf func(string, ...any)

	// mu orders events: a command is written to stdin and recorded under
	// it, so claude's reply, read after the write, always gets a later seq.
	// A write can block while claude does not read, so ending claude must
	// never need mu.
	mu          sync.Mutex
	nextSeq     int64
	spool       *os.File
	pending     []model.AgentEvent // recorded, not yet acknowledged by the server
	idleTimer   *time.Timer
	spoolClaude bool // the spool holds claude events the server has not seen
	// answered holds the request_ids of the control_responses already
	// written to this claude process, so a re-sent answer is not written twice.
	answered map[string]bool
	// taken holds the IDs of the messages written to claude, by this host and
	// the ones before it (loadTaken). The server repeats a stored message until
	// it hears that it was taken.
	taken map[string]bool

	kick chan struct{}

	// stdin and pid are set once claude started, before any goroutine that
	// uses them.
	stdin io.WriteCloser
	pid   int

	// gone means the server no longer knows the session. Lock-free like
	// ending, because the paths that set it must not wait for a blocked
	// write.
	gone atomic.Bool
	// replaced means a newer host took over the session (409). It implies
	// gone, and also keeps this host from writing the shared spool.
	replaced atomic.Bool
	// remote means the host runs on a Remote Runner, with a session token.
	remote bool
	// unauthorized counts the 401 answers in a row (tokenEnded).
	unauthorized atomic.Int32

	ending    atomic.Bool
	endOnce   sync.Once
	endMu     sync.Mutex
	endReason string
	killTimer *time.Timer

	// cmds holds commands waiting to be written. A writer goroutine owns the
	// writes, so the poll loop keeps polling (and can take a stop) while a
	// write blocks.
	cmdMu   sync.Mutex
	cmds    []model.AgentCommand
	cmdKick chan struct{}

	// worktree and environ are where and how "shell" commands run. They are
	// set before the goroutines that use them start.
	worktree string
	environ  []string
	notes    shellNotes
}

// Run starts claude for the session and returns when claude has exited and
// the events are uploaded (or kept in the spool). It returns an error only
// when claude could not be started; claude's own exit is reported in the
// host/exit event.
func Run(ctx context.Context, cfg Config) error {
	h := &host{cfg: cfg, logf: cfg.Logf, kick: make(chan struct{}, 1), cmdKick: make(chan struct{}, 1)}
	if h.logf == nil {
		h.logf = func(string, ...any) {}
	}
	if h.cfg.StopGrace <= 0 {
		h.cfg.StopGrace = StopGrace
	}
	if h.cfg.IdleTimeout <= 0 {
		h.cfg.IdleTimeout = defaultIdleTimeout
	}
	if len(cfg.ClaudeArgv) == 0 {
		return errors.New("no claude command")
	}
	h.remote = model.IsSessionToken(cfg.Token)
	// The server numbers its own events of the session after the spool, or it
	// would take numbers that events still in the spool have.
	info, err := cfg.Client.AgentHostInfo(ctx, cfg.SessionID, h.spoolSeq())
	if err != nil {
		return fmt.Errorf("fetch session %s: %w", cfg.SessionID, err)
	}
	// From here on every request names this host, so the server can refuse it
	// once a newer host has fetched the start parameters.
	h.cfg.Client = cfg.Client.WithHostToken(info.HostToken)
	isCodex := info.Backend == model.AgentBackendCodex
	h.loadTaken()
	if err := h.openSpool(info.LastSeq); err != nil {
		// Without a spool the events still go up from memory.
		h.logf("spool: %v", err)
	}
	defer h.closeSpool()
	if h.spoolClaude && !info.Resume {
		// An earlier host started claude, which printed events the server
		// never got. claude already knows the session ID, so resume it.
		id := info.ConversationID
		if isCodex && id == "" {
			// The thread ID was in the init event the server never got.
			id = h.spooledConversationID()
		}
		if id != "" {
			h.logf("the spool has claude events the server lacks; resuming")
			info.Resume, info.Prompt, info.ConversationID = true, "", id
		}
	}

	upCtx, stopUploads := context.WithCancel(context.Background())
	upDone := make(chan struct{})
	go func() { defer close(upDone); h.uploader(upCtx) }()
	flush := func() {
		h.flush()
		stopUploads()
		<-upDone
	}

	if h.remote && info.Worktree == "" {
		// A chat without a repository. Without a directory of its own the agent
		// would run in the runner's. One of a project gets its own, which keeps
		// what an approved command leaves there away from other projects. It is
		// named after the session and not the project, because the chat can move
		// to another project and claude resumes only in the same directory.
		info.Worktree = filepath.Join(cfg.SpoolDir, "help-chat")
		if info.ProjectPrefix != "" {
			info.Worktree = filepath.Join(cfg.SpoolDir, "ask-chat", cfg.SessionID)
		}
		if err := os.MkdirAll(info.Worktree, 0o700); err != nil {
			return fmt.Errorf("make the directory of the chat: %w", err)
		}
	}

	pluginDir, pluginErr := "", error(nil)
	// A Codex session cannot load the Claude Code plugin, but it gets the same
	// wrapper script as an MCP server (CodexMCPArgs). That includes an Ask
	// chat, limited to ChatMilepostTools.
	if (info.InjectPlugin || (isCodex && info.ReadOnly)) && cfg.SpoolDir != "" {
		pluginDir = filepath.Join(cfg.SpoolDir, "plugin", cfg.SessionID)
		if pluginErr = WritePlugin(plugins.FS(), pluginDir, cfg.Binary, cfg.URL, cfg.Token, cfg.SessionID); pluginErr != nil {
			pluginDir = ""
		}
	}
	if h.remote && cfg.SpoolDir != "" {
		// After WritePlugin, which empties the directory. A chat has no plugin,
		// but its agent may run the CLI as well.
		tokenFile, err := WriteTokenFile(filepath.Join(cfg.SpoolDir, "plugin", cfg.SessionID), cfg.Token,
			ProjectFacts{Prefix: info.ProjectPrefix, InstructionPaths: info.InstructionPaths, Worktree: info.Worktree})
		if err != nil {
			h.logf("session token file: %v", err)
		} else {
			cfg.Env = append(slices.Clip(cfg.Env), "MILEPOST_URL="+cfg.URL, "MILEPOST_TOKEN_FILE="+tokenFile)
		}
	}
	argv := append(slices.Clone(cfg.ClaudeArgv), ClaudeArgs(*info, pluginDir)...)
	procEnv := cfg.Env
	if !isCodex {
		procEnv = CheckpointEnv(cfg.Env, info.ReadOnly)
	}
	if isCodex {
		codexArgv := cfg.CodexArgv
		if len(codexArgv) == 0 {
			codexArgv = []string{"codex"}
		}
		argv = slices.Clone(codexArgv)
		if pluginDir != "" {
			var tools []string
			if info.ReadOnly {
				// A help chat lists its own tools; a project chat gets the default.
				tools = info.MilepostTools
				if len(tools) == 0 {
					tools = ChatMilepostTools
				}
			} else {
				// Codex has no deny list, so a task session names every tool
				// but the one it may not call.
				tools = TaskMilepostTools()
			}
			argv = append(argv, CodexMCPArgsFor(filepath.Join(pluginDir, "scripts", "milepost"), tools)...)
			if !info.ReadOnly {
				argv = append(argv, CodexGuardArgs(filepath.Join(pluginDir, "scripts", "milepost"))...)
			}
		}
		var store string
		procEnv, store = CodexPnpmStore(CodexEnv(cfg.Env), runtime.GOOS)
		// make ci needs the Go caches as well as the pnpm store. They go in one
		// override because a repeated key replaces the earlier value.
		roots := append([]string{store}, CodexGoCaches(procEnv, runtime.GOOS)...)
		argv = append(argv, CodexWritableRoots(roots...)...)
		argv = append(argv, codex.Args()...)
	}
	if r := info.Rewind; r != nil && r.RestoreFilesTo != "" && info.Resume && !isCodex {
		h.restoreFiles(ctx, cfg.ClaudeArgv, info, r.RestoreFilesTo, procEnv)
	}
	// Codex resumes through the bridge options, not argv, so the timeline
	// cannot tell a resume from argv alone.
	h.record("host", "host/start", mustJSON(map[string]any{"argv": argv, "resume": info.Resume}))
	if cfg.EnvWarning != "" {
		h.record("host", "host/warning", mustJSON(map[string]string{"message": cfg.EnvWarning}))
	}
	if pluginErr != nil {
		h.record("host", "host/warning", mustJSON(map[string]string{"message": "milepost plugin not injected: " + pluginErr.Error()}))
	}

	cmd, stdout, stderr, err := startClaude(argv, info.Worktree, procEnv)
	if err != nil {
		msg := fmt.Sprintf("Could not start %s: %v", filepath.Base(argv[0]), err)
		h.logf("%s", msg)
		h.record("host", "host/exit", mustJSON(exitPayload{Code: -1, Reason: "start_failed", Message: msg}))
		flush()
		return errors.New(msg)
	}
	h.stdin, h.pid = cmd.stdin, cmd.Process.Pid
	h.worktree, h.environ = info.Worktree, procEnv
	h.notes.note = info.ResumeNote
	if isCodex {
		// The bridge makes the app-server look like a claude stream-json
		// process, so everything below stays the same for both backends.
		h.stdin, stdout = codex.Wrap(cmd.stdin, stdout, codex.Options{
			Cwd: info.Worktree, Model: info.Model, Effort: info.Effort, Mode: info.PermissionMode,
			ReadOnlyChat: info.ReadOnly, ThreadID: info.ConversationID, Resume: info.Resume,
			DeveloperInstructions: info.AppendSystemPrompt, Logf: h.logf})
	}
	h.logf("%s started (pid %d): %q", filepath.Base(argv[0]), h.pid, argv)

	readDone := make(chan struct{})
	go func() { defer close(readDone); h.readStdout(stdout) }()
	stderrTail := make(chan []string, 1)
	go func() { stderrTail <- h.readStderr(stderr) }()

	if !info.Resume && info.Prompt != "" {
		// No ID: the prompt comes from the session, not from the queue, so
		// there is nothing to ack.
		line := stream.UserMessage(info.Prompt)
		if len(info.PromptImages) > 0 {
			// The images are in the session's directory already, where the
			// write loop fetches them like those of any other message.
			refs := make([]stream.ImageRef, len(info.PromptImages))
			for i, id := range info.PromptImages {
				refs[i] = stream.ImageRef{ID: id, MediaType: images.MediaType(id)}
			}
			line = stream.UserMessageWithImages(info.Prompt, refs)
		}
		h.enqueue(model.AgentCommand{Kind: "message", Line: line})
	}

	pollCtx, stopPoll := context.WithCancel(ctx)
	pollDone := make(chan struct{})
	go func() { defer close(pollDone); h.pollLoop(pollCtx) }()
	writeDone := make(chan struct{})
	go func() { defer close(writeDone); h.writeLoop(pollCtx) }()

	select {
	case <-readDone:
	case <-ctx.Done():
		h.end("host_stopped")
		<-readDone
	}
	tail := <-stderrTail
	if isCodex {
		// The wrapper owns the app-server's stdin through a writer goroutine;
		// closing it lets that goroutine finish instead of waiting forever.
		_ = h.stdin.Close()
	}
	waitErr := cmd.Wait()
	// Tools claude ran in the background (a dev server, a watcher) are still
	// in its process group and would outlive it. A preview started by
	// `make preview` runs in its own session and is spared, as intended.
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		h.logf("kill claude's process group: %v", err)
	}
	stopPoll()
	<-pollDone
	<-writeDone

	h.mu.Lock()
	if h.idleTimer != nil {
		h.idleTimer.Stop()
	}
	h.mu.Unlock()
	h.endMu.Lock()
	if h.killTimer != nil {
		h.killTimer.Stop()
	}
	reason := h.endReason
	h.endMu.Unlock()

	exit := exitPayload{Code: cmd.ProcessState.ExitCode(), Reason: reason, Stderr: tail}
	// The reason names the program, so a Codex session does not read as claude.
	program := "claude"
	if isCodex {
		program = "codex"
	}
	if reason == "" {
		exit.Reason = program + "_exited"
		if exit.Code != 0 {
			exit.Message = fmt.Sprintf("%s exited with code %d", program, exit.Code)
			if exit.Code == -1 && waitErr != nil {
				// ExitCode is -1 for a process ended by a signal, and the signal
				// is the only clue to why.
				exit.Message += fmt.Sprintf(" (%v)", waitErr)
			}
			if len(tail) > 0 {
				exit.Message += ": " + tail[len(tail)-1]
			}
		}
	}
	h.logf("claude ended: %v (reason %s)", waitErr, exit.Reason)
	h.record("host", "host/exit", mustJSON(exit))
	flush()
	return nil
}

type claudeCmd struct {
	*exec.Cmd
	stdin io.WriteCloser
}

// lookPathIn resolves a bare command name against the PATH of env, the
// owner's login shell environment, instead of the host's own PATH. The server
// runs under launchd with a minimal PATH, so a CLI installed by mise or npm
// is only found this way. A name with a slash, an empty env or no match is
// returned as is, and exec then reports the failure.
func lookPathIn(name string, env []string) string {
	if strings.Contains(name, "/") {
		return name
	}
	for _, kv := range env {
		path, ok := strings.CutPrefix(kv, "PATH=")
		if !ok {
			continue
		}
		for _, dir := range filepath.SplitList(path) {
			if dir == "" {
				continue
			}
			p := filepath.Join(dir, name)
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode().Perm()&0o111 != 0 {
				return p
			}
		}
	}
	return name
}

// LookPathIn is lookPathIn with an error when name is not found, for callers
// that resolve a binary before any session starts.
func LookPathIn(name string, env []string) (string, error) {
	p := lookPathIn(name, env)
	if p == name && !strings.Contains(name, "/") {
		return "", fmt.Errorf("%s not found in the login shell PATH", name)
	}
	return p, nil
}

func startClaude(argv []string, dir string, env []string) (*claudeCmd, io.Reader, io.Reader, error) {
	cmd := exec.Command(lookPathIn(argv[0], env), argv[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	// Its own process group, so ending claude also ends the tools it runs.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, nil, err
	}
	return &claudeCmd{Cmd: cmd, stdin: stdin}, stdout, stderr, nil
}

// restoreTimeout bounds `claude --rewind-files`, which only copies files back.
const restoreTimeout = time.Minute

// restoreFiles puts the worktree files back to their state at the owner prompt
// promptUUID with `claude --rewind-files`. It covers what Claude Code
// checkpointed (edits by its own tools, not shell commands), and nothing at
// all for a session that ran before checkpoints were switched on. A failure is
// a warning: the conversation is rewound either way.
func (h *host) restoreFiles(stop context.Context, claudeArgv []string, info *client.AgentHostInfo, promptUUID string, procEnv []string) {
	argv := append(slices.Clone(claudeArgv), "--resume", info.ConversationID, "--rewind-files", promptUUID)
	// Derived from the host's stop context, so a stop request does not wait
	// out the timeout. The copy may be half done then, and the checkpoint is
	// the same on the next rewind, which restores it again.
	ctx, cancel := context.WithTimeout(stop, restoreTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, lookPathIn(argv[0], procEnv), argv[1:]...)
	cmd.Dir = info.Worktree
	cmd.Env = procEnv
	out, err := cmd.CombinedOutput()
	if err != nil && stop.Err() != nil {
		h.record("host", "host/warning", mustJSON(map[string]string{
			"message": "File restore was interrupted because the host was asked to stop"}))
		return
	}
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		h.record("host", "host/warning", mustJSON(map[string]string{
			"message": "Files were not restored to their state before the message: " + msg}))
	}
}

// end closes claude's stdin, which makes claude exit, and kills its process
// group if it is still there after the grace period.
func (h *host) end(reason string) {
	h.endOnce.Do(func() {
		h.ending.Store(true)
		h.logf("ending claude: %s", reason)
		pid := h.pid
		h.endMu.Lock()
		h.endReason = reason
		h.killTimer = time.AfterFunc(h.cfg.StopGrace, func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
		h.endMu.Unlock()
		// Closing also fails a write that is blocked on a full pipe, which
		// releases mu.
		_ = h.stdin.Close()
	})
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// --- events and spool ---

func (h *host) spoolPath() string {
	return filepath.Join(h.cfg.SpoolDir, h.cfg.SessionID+".jsonl")
}

// spoolSeq returns the highest event number in the spool, 0 without one.
// openSpool reports what is wrong with a spool, so this does not.
func (h *host) spoolSeq() int64 {
	if h.cfg.SpoolDir == "" || h.cfg.SessionID != filepath.Base(h.cfg.SessionID) {
		return 0
	}
	f, err := os.Open(h.spoolPath())
	if err != nil {
		return 0
	}
	defer func() { _ = f.Close() }()
	var top int64
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		line, tooLong, err := readLine(r, 2*stream.MaxLine)
		var ev struct {
			Seq int64 `json:"seq"`
		}
		if len(line) > 0 && !tooLong && json.Unmarshal(line, &ev) == nil {
			top = max(top, ev.Seq)
		}
		if err != nil {
			return top
		}
	}
}

// openSpool loads events an earlier host of the session recorded but the
// server does not have yet, and numbers new events after both.
func (h *host) openSpool(serverSeq int64) error {
	h.nextSeq = serverSeq + 1
	if h.cfg.SpoolDir == "" {
		return nil
	}
	if h.cfg.SessionID != filepath.Base(h.cfg.SessionID) {
		return fmt.Errorf("session ID %q cannot name a spool file", h.cfg.SessionID)
	}
	if err := os.MkdirAll(h.cfg.SpoolDir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(h.spoolPath(), os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	r := bufio.NewReaderSize(f, 64<<10)
	stale := false
	for {
		line, tooLong, err := readLine(r, 2*stream.MaxLine)
		var ev model.AgentEvent
		if len(line) > 0 && !tooLong && json.Unmarshal(line, &ev) == nil {
			if ev.Seq > serverSeq {
				h.pending = append(h.pending, ev)
				h.spoolClaude = h.spoolClaude || ev.Source == "claude"
			} else {
				stale = true
			}
			if ev.Seq >= h.nextSeq {
				h.nextSeq = ev.Seq + 1
			}
		}
		if err != nil {
			break
		}
	}
	if stale {
		// Without this the spool grows for the life of the session and every
		// host reads all of it again.
		if nf, err := h.rewriteSpool(); err != nil {
			h.logf("spool: drop events the server has: %v", err)
		} else {
			_ = f.Close()
			f = nf
		}
	}
	// A host killed in the middle of a write leaves a cut line. Start the
	// next event on a fresh line so it is not glued to it.
	if st, err := f.Stat(); err == nil && st.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, st.Size()-1); err == nil && last[0] != '\n' {
			if _, err := f.Write([]byte{'\n'}); err != nil {
				h.logf("spool: %v", err)
			}
		}
	}
	h.spool = f
	return nil
}

// rewriteSpool replaces the spool with the pending events and opens it for
// appending. It writes a temporary file and renames it over the spool, so a
// host killed midway leaves the old spool whole. The temporary file's
// descriptor is the new spool's after the rename, so nothing is reopened.
func (h *host) rewriteSpool() (*os.File, error) {
	tmp := h.spoolPath() + ".tmp"
	t, err := os.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	w := bufio.NewWriter(t)
	for _, ev := range h.pending {
		_, _ = w.Write(append(mustJSON(ev), '\n'))
	}
	err = w.Flush()
	if err == nil {
		err = t.Sync()
	}
	if err == nil {
		err = os.Rename(tmp, h.spoolPath())
	}
	if err != nil {
		_ = t.Close()
		_ = os.Remove(tmp)
		return nil, err
	}
	return t, nil
}

// spooledConversationID is the session_id of the init event in the spool, the
// conversation ID of a Codex thread the server was never told about.
func (h *host) spooledConversationID() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, ev := range h.pending {
		if ev.Source != "claude" || ev.Type != "system/init" {
			continue
		}
		var p struct {
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal(ev.Payload, &p) == nil && p.SessionID != "" {
			return p.SessionID
		}
	}
	return ""
}

func (h *host) closeSpool() {
	if h.spool != nil {
		_ = h.spool.Close()
	}
}

func (h *host) record(source, typ string, payload []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.recordLocked(source, typ, payload)
}

func (h *host) recordLocked(source, typ string, payload []byte) {
	if h.replaced.Load() {
		// The successor owns the spool and the event numbers now.
		return
	}
	ev := model.AgentEvent{SessionID: h.cfg.SessionID, Seq: h.nextSeq, Source: source, Type: typ,
		Payload: payload, CreatedAt: time.Now().UTC()}
	h.nextSeq++
	if h.spool != nil {
		if _, err := h.spool.Write(append(mustJSON(ev), '\n')); err != nil {
			h.logf("spool: %v", err)
		}
	}
	h.pending = append(h.pending, ev)
	select {
	case h.kick <- struct{}{}:
	default:
	}
}

// --- claude output ---

// readLine reads one line of at most max bytes, without the newline. A
// longer line is consumed and reported with tooLong.
func readLine(r *bufio.Reader, max int) (line []byte, tooLong bool, err error) {
	for {
		frag, err := r.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(frag) > max {
				tooLong, line = true, nil
			} else {
				line = append(line, frag...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return bytes.TrimSpace(line), tooLong, err
	}
}

// readStdout reads claude's output without ever waiting on the server. Lines
// are handled by a second goroutine, in order, because handling one that
// carries an image uploads it, which can take up to imageTimeout per image.
// Handled on this goroutine, that would stop reading claude's output, and
// claude would block on a full pipe.
func (h *host) readStdout(stdout io.Reader) {
	var (
		mu     sync.Mutex
		wake   = sync.NewCond(&mu)
		lines  [][]byte
		closed bool
	)
	handled := make(chan struct{})
	go func() {
		defer close(handled)
		for {
			mu.Lock()
			for len(lines) == 0 && !closed {
				wake.Wait()
			}
			if len(lines) == 0 {
				mu.Unlock()
				return
			}
			line := lines[0]
			lines = lines[1:]
			mu.Unlock()
			h.handleLine(line)
		}
	}()
	// Every line is handled before readStdout returns, so the exit event comes
	// after claude's last output.
	defer func() {
		mu.Lock()
		closed = true
		mu.Unlock()
		wake.Signal()
		<-handled
	}()

	r := bufio.NewReaderSize(stdout, 64<<10)
	for {
		line, tooLong, err := readLine(r, stream.MaxLine)
		switch {
		case tooLong:
			h.logf("dropped a claude output line over %d bytes", stream.MaxLine)
		case len(line) > 0:
			mu.Lock()
			lines = append(lines, bytes.Clone(line))
			mu.Unlock()
			wake.Signal()
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				h.logf("read claude output: %v", err)
			}
			return
		}
	}
}

func (h *host) handleLine(line []byte) {
	e, err := stream.Parse(line)
	if err != nil {
		h.logf("skipped claude output: %v", err)
		return
	}
	if !stream.Keep(e) {
		return
	}
	kind := stream.Kind(e)
	// Images leave the line before Truncate, which would cut base64 in the
	// middle, and before the lock: uploading is slow and only this goroutine
	// handles claude's output, so the order of events is kept.
	line = stream.ExtractImages(line, h.saveImage)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.recordLocked("claude", kind, stream.Truncate(line))
	// A turn ends with a result. session_state_changed says the same, but
	// claude only emits it when CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS is set,
	// so the idle timeout must not depend on it.
	switch {
	case kind == "system/session_state_changed":
		h.idleLocked(e.State == "idle")
	case e.Type == "result":
		h.idleLocked(true)
	case e.Type == "assistant":
		h.idleLocked(false)
	}
}

// idleLocked starts the idle timeout when claude went idle and cancels it
// when it is busy again.
func (h *host) idleLocked(idle bool) {
	if h.idleTimer != nil {
		h.idleTimer.Stop()
		h.idleTimer = nil
	}
	if idle {
		h.idleTimer = time.AfterFunc(h.cfg.IdleTimeout, func() { h.end("idle_timeout") })
	}
}

// readStderr logs claude's stderr and returns its last lines.
func (h *host) readStderr(stderr io.Reader) []string {
	r := bufio.NewReaderSize(stderr, 4<<10)
	var tail []string
	for {
		line, tooLong, err := readLine(r, stderrLine)
		if tooLong {
			line = []byte("[a line too long to keep]")
		}
		if len(line) > 0 {
			h.logf("claude: %s", line)
			tail = append(tail, string(line))
			if len(tail) > stderrKeep {
				tail = tail[1:]
			}
		}
		if err != nil {
			return tail
		}
	}
}

// --- commands ---

// write sends a message, answer or interrupt to claude and records it as an
// owner event. A message whose images cannot be fetched fails with an
// *imageFetchError. The write and the record share the lock that numbers claude's
// output, so the owner event comes before claude's reply.
func (h *host) write(c model.AgentCommand) error {
	var line bytes.Buffer
	if err := json.Compact(&line, c.Line); err != nil {
		return fmt.Errorf("command %s: %w", c.ID, err)
	}
	e, err := stream.Parse(line.Bytes())
	if err != nil {
		return fmt.Errorf("command %s: %w", c.ID, err)
	}
	if h.ending.Load() {
		return fmt.Errorf("command %s: claude is ending", c.ID)
	}
	if c.Kind == "message" && h.wasTaken(c.ID) {
		h.logf("command %s: the message was already taken; not written again", c.ID)
		return nil
	}
	// claude reads base64 images, the server and the events keep references.
	// Fetching comes before the lock because it is slow.
	toClaude := line.Bytes()
	if c.Kind == "message" {
		toClaude = h.withShellNotes(toClaude)
	}
	if ids := stream.RefIDs(toClaude); len(ids) > 0 {
		var failed string
		inlined, err := stream.InlineImages(toClaude, func(id string) ([]byte, string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), imageTimeout)
			defer cancel()
			data, mediaType, err := h.cfg.Client.FetchAgentImage(ctx, h.cfg.SessionID, id)
			if err != nil {
				failed = id
			}
			return data, mediaType, err
		})
		if err != nil {
			// Nothing reaches claude. The command is failed rather than left
			// unacked, so the owner sees why instead of "not reachable".
			h.record("host", "host/warning", mustJSON(map[string]string{
				"message": fmt.Sprintf("Could not fetch image %s for a message; it was not sent: %v", failed, err)}))
			return &imageFetchError{cmd: c.ID, image: failed, err: err}
		}
		toClaude = inlined
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	// The server gives up waiting for an ack after a while, and the owner may
	// answer again while the first write is still blocked. Writes are serial,
	// so by the time the repeat is here the first one is done: drop it and let
	// the caller ack, as claude must see one response per request.
	reqID := ""
	if c.Kind == "answer" {
		reqID = stream.ResponseRequestID(line.Bytes())
	}
	if reqID != "" && h.answered[reqID] {
		h.logf("command %s: request %s was already answered; not written again", c.ID, reqID)
		return nil
	}
	if f, ok := writeObservers.Load(h.cfg.SpoolDir); ok {
		f.(func(n int))(len(toClaude))
	}
	if _, err := h.stdin.Write(append(bytes.Clone(toClaude), '\n')); err != nil {
		return fmt.Errorf("command %s: write to claude: %w", c.ID, err)
	}
	if reqID != "" {
		if h.answered == nil {
			h.answered = map[string]bool{}
		}
		h.answered[reqID] = true
	}
	if c.Kind == "message" {
		h.takeLocked(c.ID)
	}
	h.recordLocked("owner", stream.Kind(e), line.Bytes())
	return nil
}

func (h *host) takenPath() string {
	return filepath.Join(h.cfg.SpoolDir, h.cfg.SessionID+".taken")
}

// loadTaken reads which messages earlier hosts of the session took. Only a
// host on a Remote Runner gets stored messages.
func (h *host) loadTaken() {
	h.taken = map[string]bool{}
	if !h.remote || h.cfg.SpoolDir == "" {
		return
	}
	b, err := os.ReadFile(h.takenPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		h.logf("read the taken messages: %v", err)
	}
	for id := range strings.FieldsSeq(string(b)) {
		h.taken[id] = true
	}
}

func (h *host) wasTaken(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return id != "" && h.taken[id]
}

func (h *host) takeLocked(id string) {
	if !h.remote || id == "" {
		return
	}
	h.taken[id] = true
	if h.cfg.SpoolDir == "" {
		return
	}
	f, err := os.OpenFile(h.takenPath(), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err == nil {
		_, err = f.WriteString(id + "\n")
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		h.logf("note a taken message: %v", err)
	}
}

// imageFetchError is a message the host could not send because an image of it
// could not be fetched from the server.
type imageFetchError struct {
	cmd, image string
	err        error
}

func (e *imageFetchError) Error() string {
	return fmt.Sprintf("command %s: fetch image %s: %v", e.cmd, e.image, e.err)
}

func (e *imageFetchError) Unwrap() error { return e.err }

// reason is what the owner is told. It is cut short because the server limits
// the length of a reason.
func (e *imageFetchError) reason() string {
	r := fmt.Sprintf("The message was not sent: could not fetch image %s: %v", e.image, e.err)
	if len(r) > 500 {
		r = strings.ToValidUTF8(r[:500], "") + "..."
	}
	return r
}

// saveImage uploads an image claude printed. The server detects its type.
func (h *host) saveImage(data []byte) (stream.ImageRef, error) {
	ctx, cancel := context.WithTimeout(context.Background(), imageTimeout)
	defer cancel()
	info, err := h.cfg.Client.UploadAgentImage(ctx, h.cfg.SessionID, data)
	if err != nil {
		h.logf("upload image: %v", err)
		return stream.ImageRef{}, err
	}
	return stream.ImageRef{ID: info.ID, MediaType: info.MediaType}, nil
}

func apiStatus(err error) int {
	var ae *client.APIError
	if errors.As(err, &ae) {
		return ae.Status
	}
	return 0
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

func nextBackoff(d time.Duration) time.Duration {
	return min(2*d, backoffMax)
}

// markReplaced notes that the server refused this host's token. Events stop
// being recorded or uploaded, since the successor writes them.
func (h *host) markReplaced() {
	h.logf("another host has taken over the session; stopping")
	h.replaced.Store(true)
	h.gone.Store(true)
}

// maxUnauthorized is how many 401 answers in a row end a host on a runner.
const maxUnauthorized = 5

// tokenEnded reports whether the answer to a request (nil for a success) means
// that a host on a runner has to stop, and notes it. An ended session token
// answers 410. A 401 may be a passing error, so only a row of them counts. A
// host on the server's own machine goes on as before: its server token does not
// end with the session, and the server still takes the last events of a
// finished one.
func (h *host) tokenEnded(err error) bool {
	if !h.remote {
		return false
	}
	switch status := apiStatus(err); {
	case status == http.StatusGone:
	case status == http.StatusUnauthorized:
		if h.unauthorized.Add(1) < maxUnauthorized {
			return false
		}
	case err == nil || status != 0:
		h.unauthorized.Store(0)
		return false
	default:
		// A server that cannot be reached says nothing about the token.
		return false
	}
	h.gone.Store(true)
	return true
}

func (h *host) pollLoop(ctx context.Context) {
	sid := h.cfg.SessionID
	backoff := backoffStart
	for ctx.Err() == nil {
		cmds, err := h.cfg.Client.PollAgentCommands(ctx, sid, pollWait)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if h.tokenEnded(err) {
				h.logf("the session token is no longer accepted; stopping: %v", err)
				h.end("session_finished")
				return
			}
			switch apiStatus(err) {
			case http.StatusNotFound:
				h.end("session_gone")
				h.gone.Store(true)
				return
			case http.StatusGone:
				h.end("session_finished")
				return
			case http.StatusConflict:
				h.markReplaced()
				h.end("host_replaced")
				return
			}
			h.logf("poll commands: %v", err)
			sleepCtx(ctx, backoff)
			backoff = nextBackoff(backoff)
			continue
		}
		h.tokenEnded(nil)
		backoff = backoffStart
		for _, c := range cmds {
			switch c.Kind {
			case "stop":
				// Acked first: once stdin closes, the poll context ends with
				// claude and an ack sent afterwards would be cut off.
				h.ack(ctx, c.ID)
				h.end("stop")
			case "shell":
				// Acked at once: the run may outlast the server's ack wait.
				command, err := shellCommand(c.Line)
				if err != nil {
					h.logf("command %s: %v", c.ID, err)
					h.fail(ctx, c.ID, "The shell command could not be read.")
					continue
				}
				h.ack(ctx, c.ID)
				h.startShell(ctx, command)
			case "message", "answer", "interrupt":
				h.enqueue(c)
			default:
				h.logf("unknown command kind %q", c.Kind)
			}
		}
	}
}

func (h *host) enqueue(c model.AgentCommand) {
	h.cmdMu.Lock()
	h.cmds = append(h.cmds, c)
	h.cmdMu.Unlock()
	select {
	case h.cmdKick <- struct{}{}:
	default:
	}
}

// writeLoop writes queued commands to claude in order and acks each one
// after its write. A command that could not be written is not acked, so the
// server tells the owner it did not arrive.
func (h *host) writeLoop(ctx context.Context) {
	for {
		h.cmdMu.Lock()
		var c model.AgentCommand
		ok := len(h.cmds) > 0
		if ok {
			c, h.cmds = h.cmds[0], h.cmds[1:]
		}
		h.cmdMu.Unlock()
		if !ok {
			select {
			case <-h.cmdKick:
				continue
			case <-ctx.Done():
				return
			}
		}
		if err := h.write(c); err != nil {
			h.logf("%v", err)
			var fetch *imageFetchError
			if errors.As(err, &fetch) && c.ID != "" {
				h.fail(ctx, c.ID, fetch.reason())
			}
			continue
		}
		if c.ID != "" {
			h.ack(ctx, c.ID)
		}
	}
}

func (h *host) ack(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if err := h.cfg.Client.AckAgentCommand(ctx, h.cfg.SessionID, id); err != nil {
		h.logf("ack command %s: %v", id, err)
	}
}

// fail tells the server the command could not be carried out, and why.
func (h *host) fail(ctx context.Context, id, reason string) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if err := h.cfg.Client.FailAgentCommand(ctx, h.cfg.SessionID, id, reason); err != nil {
		h.logf("fail command %s: %v", id, err)
	}
}

// --- uploads ---

// nextBatch returns the oldest unacknowledged events, at most batchEvents and
// about batchBytes, and at least one when any is pending. ok is false when
// there is nothing to send or the session is gone.
func (h *host) nextBatch() (batch []model.AgentEvent, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gone.Load() {
		return nil, false
	}
	size := 0
	for _, e := range h.pending {
		if len(batch) == batchEvents || (len(batch) > 0 && size+len(e.Payload) > batchBytes) {
			break
		}
		batch = append(batch, e)
		size += len(e.Payload)
	}
	return batch, len(batch) > 0
}

func (h *host) acked(upTo int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	i := 0
	for i < len(h.pending) && h.pending[i].Seq <= upTo {
		i++
	}
	h.pending = slices.Delete(h.pending, 0, i)
}

// drained reports whether nothing is left to upload.
func (h *host) drained() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gone.Load() || len(h.pending) == 0
}

func (h *host) uploader(ctx context.Context) {
	backoff := backoffStart
	for {
		batch, ok := h.nextBatch()
		if !ok {
			select {
			case <-h.kick:
				continue
			case <-ctx.Done():
				return
			}
		}
		reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
		_, err := h.cfg.Client.PostAgentEvents(reqCtx, h.cfg.SessionID, batch)
		cancel()
		if err == nil {
			h.tokenEnded(nil)
			h.acked(batch[len(batch)-1].Seq)
			backoff = backoffStart
			continue
		}
		if ctx.Err() != nil {
			return
		}
		if apiStatus(err) == http.StatusConflict {
			// The poll loop sees the same 409 and ends claude. It is not ended
			// here because the uploader starts before claude does, so there is
			// no stdin to close yet. The poll returns within pollWait.
			h.markReplaced()
			continue
		}
		if apiStatus(err) == http.StatusNotFound {
			// The poll loop sees the same 404 and ends claude.
			h.logf("upload events: the session is gone: %v", err)
			h.gone.Store(true)
			continue
		}
		if h.tokenEnded(err) {
			// The poll loop gets the same answer and ends claude.
			h.logf("upload events: the session token is no longer accepted: %v", err)
			continue
		}
		h.logf("upload events: %v (retrying in %v)", err, backoff)
		sleepCtx(ctx, backoff)
		backoff = nextBackoff(backoff)
	}
}

// flush waits until every event is uploaded, up to flushTimeout.
func (h *host) flush() {
	deadline := time.Now().Add(flushTimeout)
	for !h.drained() {
		if time.Now().After(deadline) {
			h.logf("events not uploaded in %v; they stay in %s", flushTimeout, h.spoolPath())
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}
