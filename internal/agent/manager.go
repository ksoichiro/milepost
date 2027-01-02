package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ksoichiro/milepost/internal/agent/host"
	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/preview"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/terminal"
)

// DefaultStartWait is how long Start waits for claude's system/init event.
const DefaultStartWait = 30 * time.Second

// logTailBytes is how much of a host's log goes into a start failure reason.
const logTailBytes = 2048

// ErrStartFailed means the host did not get claude running. The message is
// the reason; the session is already marked failed and the worktree removed.
var ErrStartFailed = errors.New("the agent session did not start")

// HostProcess is a started host, wherever its spawner runs it. Done is closed once the process has exited
// and been reaped; a nil Done means the spawner cannot tell.
type HostProcess struct {
	PID  int
	Done <-chan struct{}
	// Signal sends a signal to the process. os.Process.Signal refuses once the
	// process was waited for, so a pid that was freed and reused before Done
	// closed is never signalled. Nil means ManagerConfig.Kill by pid.
	Signal func(syscall.Signal) error
	// Stop ends a host on a Remote Runner, which has no PID here, and reports
	// whether the runner did it.
	Stop func(ctx context.Context) bool
}

// Spawner starts the detached host process of a session.
type Spawner func(sessionID string) (HostProcess, error)

// DefaultStopGrace is how long a host gets to exit after SIGTERM before
// SIGKILL, and again after SIGKILL. It exceeds the host's own grace for
// claude, so the host can kill claude's process group before it is killed.
const DefaultStopGrace = host.StopGrace + 5*time.Second

// PermissionModes are the values Start accepts for StartInput.PermissionMode,
// besides the empty string (claude's default).
var PermissionModes = model.AgentPermissionModes

// StartInput is what the owner chooses when starting a session. Empty Model,
// Effort and PermissionMode mean claude's defaults.
type StartInput struct {
	Prompt, Model, Effort, PermissionMode string
	// Backend is model.AgentBackendClaude or model.AgentBackendCodex; empty
	// means Claude Code. Model, Effort and PermissionMode are checked against
	// the choices of this backend.
	Backend string
	// ImageIDs are images uploaded with SavePendingImage, sent with the prompt.
	ImageIDs []string
	// Trigger is model.AgentTriggerSchedule for the scheduler; empty means manual.
	Trigger string
	// BaseBranch is a recorded branch of one of the task's prerequisites to
	// start from. Empty means origin/HEAD, except that a scheduled start
	// picks the branch of its open prerequisite by itself.
	BaseBranch string
	// ReleasedBy is the display ID of the prerequisite whose finish made the
	// scheduler start the task outside its windows. Only the start comment uses it.
	ReleasedBy string
	// Runner names a runner of the project's list to start on. Empty means the
	// first one that is there.
	Runner string
	// WithinRunnerLimit makes Start return store.ErrRunnerFull when the runner
	// has no free slot. Starts the owner did not ask for just now set it.
	WithinRunnerLimit bool
}

// startBase is where a new session's branch is cut from another task's
// branch: the branch and the prerequisite it belongs to.
type startBase struct {
	Base
	Task string
}

// ErrSessionFinished is returned to a host polling a finished session, so it
// stops claude.
var ErrSessionFinished = errors.New("the agent session is finished")

// ErrFinishedNotResumed is returned by SendAutoResume when the session was
// finished before the message could start a host. The owner finishing a
// session wins over an automatic resume, so the session stays finished.
var ErrFinishedNotResumed = errors.New("the agent session is finished and was not resumed")

// ErrHostReplaced is returned to a host whose token is no longer the
// session's: a newer host took over, and this one must stop claude and exit.
var ErrHostReplaced = errors.New("another host has taken over the agent session")

// ManagerConfig configures a Manager. A nil Queue gets a new one, and a zero
// StartWait means DefaultStartWait.
type ManagerConfig struct {
	// RestrictedRepoRoot limits repository operations when nonempty.
	RestrictedRepoRoot string
	Queue              *Queue
	// Worktrees makes and removes the worktrees; nil means Worktrees{}, the
	// server's own machine without a root.
	Worktrees WorktreeRunner
	// RepoReader answers questions about the checkouts; nil means
	// runner.Local{}.
	RepoReader runner.RepoReader
	Spawn      Spawner
	// Terminals passes what is typed and printed in terminals; nil means that
	// this server has none. SpawnTerminal starts the host of one on the
	// server's own machine.
	Terminals     *terminal.Hub
	SpawnTerminal func(in SessionLaunch) (HostProcess, error)
	// Kill sends a signal to a host pid; nil means syscall.Kill. StopGrace
	// zero means DefaultStopGrace.
	Kill      func(pid int, sig syscall.Signal)
	StopGrace time.Duration
	StartWait time.Duration
	// StartedAt is when the server started; zero means now. Hosts get
	// hostStaleAfter from it before they count as gone.
	StartedAt time.Time
	// LogDir holds the hosts' logs, <session>.log; a start failure quotes the
	// tail of the log.
	LogDir string
	// HelpDir is the empty working directory of help chats; created on use.
	HelpDir string
	// ChatDir holds the empty working directories of the chats of projects
	// without a repository, one per project ID; created on use. Empty refuses
	// such chats.
	ChatDir string
	// LogRetention is how long the spool and log of a finished session stay
	// in LogDir; zero keeps them.
	LogRetention time.Duration
	// GitHub views and merges pull requests; nil means gh is not available.
	GitHub GitHub
	// LocalGit merges branches for projects with local-merge integration; nil
	// means GitMerger.
	LocalGit LocalGit
	// MergeCheck runs the auto-merge checks; nil means MergeCheck{}. A
	// MergeCheck without a Dir gets .checks under the root of Worktrees.
	MergeCheck BranchChecker
	// Previews is where per-worktree previews are registered; a zero Root
	// means preview.DefaultRegistry().
	Previews preview.Registry
	// Images keeps the images attached to messages; nil means attaching is not
	// available.
	Images *images.Store
	// PendingImages keeps the images attached to a first prompt until the
	// session that owns them starts; nil means attaching to a first prompt is
	// not configured.
	PendingImages *images.Store
	// DefaultLanguage is the language a chat replies in when its project has
	// no refine language: the server's refine language.
	DefaultLanguage string
	// Repos clones a project's repository again when its checkout is missing;
	// nil leaves a missing checkout to the directory checks.
	Repos Repos
	// WorktreeCleanAfter is how long a stopped or failed session's worktree is
	// left alone before its ignored files are removed; zero means
	// DefaultWorktreeCleanAfter.
	WorktreeCleanAfter time.Duration
	// RemoteSessions lets sessions start on Remote Runners. Without it a project
	// with a runner list works on the server's own machine as before.
	RemoteSessions bool
	// LocalReason says why the server cannot run agents itself, "" when it can.
	// Nil means that it can.
	LocalReason func() string
	// RemoteWait is how long a call that somebody waits for gives a runner;
	// zero means the default.
	RemoteWait time.Duration
	// RemoteStartWait is how long Start waits for a start on a Remote Runner;
	// zero means the default.
	RemoteStartWait time.Duration
}

// Repos is what the manager needs from the repos manager.
type Repos interface {
	// EnsureCheckout clones p's repository when it has a clone URL and its
	// directory is missing, and does nothing otherwise.
	EnsureCheckout(ctx context.Context, p *model.Project) error
}

// Manager is the server side of agent sessions.
type Manager struct {
	st    *store.Store
	queue *Queue
	cfg   ManagerConfig

	mu       sync.Mutex
	starting map[string]struct{}
	// cleaned holds, per session, the updated_at its worktree was last cleaned
	// at, so the sweep does not walk the same tree every five minutes. Not
	// stored: after a restart one more pass finds nothing left to remove
	// (local files copied back are not counted, see CleanIgnored).
	cleaned map[string]time.Time
	subs    map[string]map[chan struct{}]struct{}
	// procs are the hosts this server started, by session. A host started
	// before a restart is not here; the sweep then relies on host_seen_at.
	procs        map[string]HostProcess
	awaitingPoll map[string]struct{}
	started      time.Time
	// provisioning holds the sessions a background start is still bringing up.
	// The sweep leaves them alone: they have no host for as long as the
	// worktree is being made, which can outlast hostStaleAfter. A server restart
	// drops it, so a start that died with the server is swept as usual.
	provisioning map[string]*place
	// resuming holds a channel per session whose host is being resumed; it is
	// closed when that is done.
	resuming map[string]chan struct{}
	// outbox delivers the stored messages of sessions on Remote Runners.
	outbox outbox
	// answering holds "<session>/<request>" of answers that are in flight or
	// were delivered, with the seq of the request event they answer, so two
	// quick answers cannot both reach claude before the host's owner event is
	// stored. A newer request with the same ID (after a resume) supersedes it.
	answering map[string]int64
	// restartAfter holds the sessions asked to restart when their turn ends
	// (RestartAfterTurn). It is not stored: a server restart drops it.
	restartAfter map[string]struct{}
	// rewinds holds, per session, the cut the next host start applies to the
	// conversation (Rewind). HostInfo hands it out once. Not stored: a server
	// restart drops it, and the owner sends the edit again.
	rewinds map[string]model.AgentRewind
	// resumeNotes holds the note about a recreated worktree for the next
	// host of a session, which puts it before the first message.
	resumeNotes map[string]string
	// finishHook is called after a finish job is completed.
	finishHook func(job model.AgentJob)
	// am is the gated auto-merge's bookkeeping.
	am    autoMergeState
	terms terminals
}

// NewManager returns a manager over st.
func NewManager(st *store.Store, cfg ManagerConfig) *Manager {
	q := cfg.Queue
	if q == nil {
		q = NewQueue()
	}
	if cfg.Kill == nil {
		cfg.Kill = func(pid int, sig syscall.Signal) { _ = syscall.Kill(pid, sig) }
	}
	if cfg.StartedAt.IsZero() {
		cfg.StartedAt = time.Now()
	}
	if cfg.StopGrace <= 0 {
		cfg.StopGrace = DefaultStopGrace
	}
	if cfg.StartWait <= 0 {
		cfg.StartWait = DefaultStartWait
	}
	if cfg.Worktrees == nil {
		cfg.Worktrees = Worktrees{}
	}
	if cfg.RepoReader == nil {
		cfg.RepoReader = runner.Local{}
	}
	if cfg.MergeCheck == nil {
		cfg.MergeCheck = MergeCheck{}
	}
	if c, ok := cfg.MergeCheck.(MergeCheck); ok && c.Dir == "" {
		if w, ok := cfg.Worktrees.(Worktrees); ok && w.Root != "" {
			c.Dir = filepath.Join(w.Root, CheckDirName)
			cfg.MergeCheck = c
		}
	}
	m := &Manager{st: st, queue: q, cfg: cfg, starting: map[string]struct{}{}, subs: map[string]map[chan struct{}]struct{}{},
		started: cfg.StartedAt, resuming: map[string]chan struct{}{}, procs: map[string]HostProcess{}, awaitingPoll: map[string]struct{}{}, provisioning: map[string]*place{}, answering: map[string]int64{},
		restartAfter: map[string]struct{}{}, rewinds: map[string]model.AgentRewind{},
		resumeNotes: map[string]string{}, cleaned: map[string]time.Time{}}
	q.SetAlive(m.hostStillThere)
	return m
}

// hostStillThere is the queue's check when a command's wait runs out: the
// session still has a host, so the command keeps waiting. A store error counts
// as yes, since a database busy under load must not fail a command whose host
// is fine; the command's own limit ends the wait anyway.
func (m *Manager) hostStillThere(sessionID string) bool {
	a, err := m.st.GetAgentSession(context.Background(), sessionID)
	if err != nil {
		return !errors.Is(err, store.ErrNotFound)
	}
	switch a.State {
	case model.AgentStopped, model.AgentFailed, model.AgentFinished:
		// A process that is still winding down must not keep a sender waiting.
		return false
	}
	if onRemote(a) && !m.queue.Polling(sessionID) && m.silent(a, time.Now()) {
		// It may still work where the server cannot see it, but takes nothing.
		return false
	}
	return !m.hostGone(a, time.Now()) || m.hostAlive(sessionID)
}

// Subscribe returns a channel that gets a signal after events were stored for
// the session, and a function that ends the subscription. Signals coalesce:
// the reader reads the events itself.
func (m *Manager) Subscribe(sessionID string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	if m.subs[sessionID] == nil {
		m.subs[sessionID] = map[chan struct{}]struct{}{}
	}
	m.subs[sessionID][ch] = struct{}{}
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.subs[sessionID], ch)
		if len(m.subs[sessionID]) == 0 {
			delete(m.subs, sessionID)
		}
	}
}

// Notify wakes the session's subscribers.
func (m *Manager) Notify(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for ch := range m.subs[sessionID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// NotifyAll wakes the subscribers of every session, after a write that can have
// changed many.
func (m *Manager) NotifyAll() {
	m.mu.Lock()
	ids := slices.Collect(maps.Keys(m.subs))
	m.mu.Unlock()
	for _, id := range ids {
		m.Notify(id)
	}
}

// HostInfo returns what the session's host needs to start claude.
// Every session gets the instruction to ask with AskUserQuestion. A chat also
// gets its own instructions and the tools it may not use, on every start and
// resume.
//
// The host that fetches it becomes the session's only host: the token in the
// result replaces the one of any earlier host, whose later requests are then
// refused with ErrHostReplaced (CheckHost). A fetch that fails claims nothing.
func (m *Manager) HostInfo(ctx context.Context, sessionID string) (*model.AgentHostInfo, error) {
	info, err := m.hostInfo(ctx, sessionID)
	if err != nil {
		return info, err
	}
	var raw [16]byte
	_, err = rand.Read(raw[:])
	if err == nil {
		info.HostToken = hex.EncodeToString(raw[:])
		err = m.st.ClaimAgentHost(ctx, sessionID, info.HostToken)
	}
	if err != nil {
		// hostInfo took the rewind, which is handed out once. The host will
		// fetch again, and still needs it.
		if info.Rewind != nil {
			m.mu.Lock()
			m.rewinds[sessionID] = *info.Rewind
			m.mu.Unlock()
		}
		return nil, err
	}
	return info, nil
}

// CheckHost returns ErrHostReplaced when token is not the session's current
// host token. An empty token is accepted: a host started before tokens existed
// has none, and the session's other callers (tests, tools) send none.
func (m *Manager) CheckHost(ctx context.Context, sessionID, token string) error {
	if token == "" {
		return nil
	}
	cur, err := m.st.AgentHostToken(ctx, sessionID)
	if err != nil {
		return err
	}
	if cur != token {
		return ErrHostReplaced
	}
	return nil
}

func (m *Manager) hostInfo(ctx context.Context, sessionID string) (*model.AgentHostInfo, error) {
	m.mu.Lock()
	_, pending := m.rewinds[sessionID]
	m.mu.Unlock()
	if !pending {
		// Before AgentHostInfo: the host numbers its events after last_seq.
		m.callOffRewind(ctx, sessionID, true)
	}
	info, err := m.st.AgentHostInfo(ctx, sessionID)
	if err != nil {
		return info, err
	}
	if info.Resume {
		if r, ok := m.takeRewind(sessionID); ok {
			info.Rewind = &r
		}
		m.mu.Lock()
		info.ResumeNote = m.resumeNotes[sessionID]
		delete(m.resumeNotes, sessionID)
		m.mu.Unlock()
	}
	if info.Kind != model.AgentKindChat {
		info.AppendSystemPrompt = AskInstruction
		info.InjectPlugin = true
		info.DisallowedTools = taskDisallowedTools()
		if info.Backend == model.AgentBackendCodex {
			// Codex loads no plugin, so the skill and the SessionStart context
			// that Claude Code gets from it travel in the instructions.
			p, err := m.st.AgentSessionProject(ctx, sessionID)
			if err != nil {
				return nil, err
			}
			info.AppendSystemPrompt = CodexTaskInstructions(p, m.cfg.DefaultLanguage)
		}
		return info, nil
	}
	if info.Help {
		a, err := m.st.GetAgentSession(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		// A host on another machine makes its own empty directory.
		if a.RunnerID == model.LocalRunnerID {
			if info.Worktree, err = m.helpDir(); err != nil {
				return nil, err
			}
		}
		info.AppendSystemPrompt = strings.TrimRight(HelpSystemPrompt(m.cfg.DefaultLanguage), "\n") + "\n\n" + AskInstruction
		info.DisallowedTools = helpDisallowedTools()
		info.AllowedTools = helpAllowedTools()
		info.MilepostTools = slices.Clone(host.HelpMilepostTools)
		// The embedded plugin gives the chat the milepost MCP server under a name
		// known here, so the allow and deny lists above match it. Claude Code
		// loads it for the documentation tool only; the rest are denied.
		info.InjectPlugin = true
		info.ReadOnly = true
		return info, nil
	}
	p, err := m.st.AgentChatProject(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	// An empty worktree would make the host run claude in its own working
	// directory, outside anything the chat is confined to: a project without
	// a repository gets its empty chat directory instead. A host on another
	// machine makes its own.
	noRepo := info.Worktree == ""
	if noRepo && a.RunnerID == model.LocalRunnerID {
		dir, err := m.chatDir(p.ID)
		if err != nil {
			return nil, err
		}
		info.Worktree = dir
	}
	// Read on every start and resume, so a renamed task shows its new title.
	subject, err := m.st.AgentChatSubject(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	taskMap := ""
	if subject != nil {
		id, err := model.ParseDisplayID(subject.DisplayID)
		if err != nil {
			return nil, err
		}
		desc, err := m.st.Descendants(ctx, id)
		if err != nil {
			return nil, err
		}
		taskMap = RenderTaskMap(*subject, desc)
		info.AddDirs = m.mapRepoDirs(ctx, a.RunnerID, p.Prefix, append([]model.Task{*subject}, desc...))
	}
	prompt := ChatSystemPromptWithMap
	if noRepo {
		prompt = RepolessChatSystemPrompt
	}
	rules := strings.TrimRight(prompt(p, m.cfg.DefaultLanguage, subject, taskMap), "\n")
	// Set here, not only in the row: a chat started while chats ran in
	// manual must not stop on approval cards again when it resumes.
	if info.Backend != model.AgentBackendCodex {
		info.PermissionMode = model.ChatPermissionMode
		rules += "\n\n" + ChatCommandInstruction
	}
	info.AppendSystemPrompt = rules + "\n\n" + AskInstruction
	info.DisallowedTools = slices.Clone(ChatDisallowedTools)
	info.AllowedTools = ChatAllowedTools()
	info.ReadOnly = true
	return info, nil
}

// AppendEvents stores events uploaded by the session's host.
func (m *Manager) AppendEvents(ctx context.Context, sessionID string, evs []model.AgentEvent) (int, error) {
	n, err := m.st.AppendAgentEvents(ctx, sessionID, evs)
	if err != nil {
		return 0, err
	}
	exited := slices.ContainsFunc(evs, func(ev model.AgentEvent) bool { return ev.Source == "host" && ev.Type == "host/exit" })
	if exited {
		m.callOffRewind(ctx, sessionID, false)
		m.autoMergeAfterExit(sessionID)
	}
	m.Notify(sessionID)
	// Before the pending restart is taken, so the close sees it.
	if exited || slices.ContainsFunc(evs, endsTurn) {
		m.autoCloseAfterTurn(sessionID)
	}
	m.runPendingRestart(sessionID)
	return n, nil
}

// PollCommands records that the host is alive and returns its pending
// commands, waiting up to wait for one. A finished session returns
// ErrSessionFinished.
func (m *Manager) PollCommands(ctx context.Context, sessionID string, wait time.Duration) ([]Command, error) {
	// Read before the store calls: a new host may start while they wait.
	epoch := m.queue.pollEpoch(sessionID)
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if a.State == model.AgentFinished {
		return nil, ErrSessionFinished
	}
	now := time.Now()
	if err := m.st.UpdateAgentSession(ctx, sessionID, model.AgentSessionUpdate{HostSeenAt: &now}); err != nil {
		return nil, err
	}
	m.mu.Lock()
	// A poll of the previous host says nothing about the one that starts.
	if m.queue.pollEpoch(sessionID) == epoch {
		delete(m.awaitingPoll, sessionID)
	}
	m.mu.Unlock()
	cmds := m.queue.pollFrom(ctx, sessionID, wait, epoch)
	// The next poll may be late on a loaded machine: measure the host's
	// silence from the end of this one, not its start.
	// A poll cut off by ctx may mean the host just died: say nothing then.
	if ctx.Err() == nil {
		end := time.Now()
		_ = m.st.UpdateAgentSession(ctx, sessionID, model.AgentSessionUpdate{HostSeenAt: &end})
	}
	return cmds, nil
}

// AckCommand confirms that the host wrote a command to claude. A command that
// is no longer queued is store.ErrNotFound.
func (m *Manager) AckCommand(ctx context.Context, sessionID, commandID string) error {
	if !m.queue.Ack(sessionID, commandID) {
		// A stored message can be taken long after its sender stopped waiting.
		if late, err := m.st.CloseAgentMessage(ctx, sessionID, commandID, model.MessageDelivered, ""); err != nil {
			return err
		} else if late {
			m.Notify(sessionID)
			return nil
		}
		return fmt.Errorf("%w: command %s", store.ErrNotFound, commandID)
	}
	return nil
}

// FailCommand reports that the host could not carry out a command, so the
// sender gets reason instead of a timeout.
func (m *Manager) FailCommand(sessionID, commandID, reason string) error {
	if !m.queue.Fail(sessionID, commandID, reason) {
		return fmt.Errorf("%w: command %s", store.ErrNotFound, commandID)
	}
	return nil
}

// newConversationID is the ID a new session starts its conversation with.
// Claude Code takes the ID from milepost; Codex chooses its thread ID itself, and
// the first init event reports it.
func newConversationID(backend string) string {
	if strings.TrimSpace(backend) == model.AgentBackendCodex {
		return ""
	}
	return newRandomUUID()
}

func newRandomUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func orDefault(s string) string {
	if s == "" {
		return "default"
	}
	return s
}

// Events returns a session's events with seq greater than after.
func (m *Manager) Events(ctx context.Context, sessionID string, after int64, limit int) ([]model.AgentEvent, error) {
	if _, err := m.st.GetAgentSession(ctx, sessionID); err != nil {
		return nil, err
	}
	return m.st.AgentEvents(ctx, sessionID, after, limit)
}

// EventsRange returns the session's events selected by r.
func (m *Manager) EventsRange(ctx context.Context, sessionID string, r model.AgentEventRange) ([]model.AgentEvent, error) {
	if _, err := m.st.GetAgentSession(ctx, sessionID); err != nil {
		return nil, err
	}
	return m.st.AgentEventsRange(ctx, sessionID, r)
}

// Session returns one session.
func (m *Manager) Session(ctx context.Context, sessionID string) (*model.AgentSession, error) {
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if a.RunnerID == model.LocalRunnerID {
		a.Runner = model.LocalRunnerID
		// A chat has no worktree, and an empty path must not match a preview.
		if a.Kind != model.AgentKindChat {
			a.PreviewURL = m.PreviewURL(a.WorktreePath)
		}
		return a, nil
	}
	if a.RunnerID == "" {
		a.RunnerWait, err = m.startWait(ctx, a)
		return a, err
	}
	r, err := m.st.RunnerByID(ctx, a.RunnerID)
	if err != nil {
		return nil, err
	}
	a.Runner = r.Name
	if !r.Online {
		// A revoked runner has ended the session, which says so itself.
		if a.State != model.AgentFinished && r.RevokedAt == nil {
			a.RunnerWait = &model.RunnerWait{Runner: r.Name, Status: r.Status, Reason: "Runner " + r.Name + " is offline", Since: r.LastSeenAt}
		}
		return a, nil
	}
	for _, p := range r.Previews {
		if a.WorktreePath != "" && p.Worktree == a.WorktreePath {
			a.PreviewURL = &p.URL
		}
	}
	return a, nil
}

// startWait says what a start waits for that no runner has taken yet, or nil
// when one is about to.
func (m *Manager) startWait(ctx context.Context, a *model.AgentSession) (*model.RunnerWait, error) {
	if a.State != model.AgentStarting {
		return nil, nil
	}
	m.mu.Lock()
	pl := m.provisioning[a.ID]
	m.mu.Unlock()
	chosen := ""
	if pl != nil && pl.remote() {
		chosen = pl.q.runner()
	}
	return m.st.RunnerWait(ctx, a.ProjectID, chosen, a.Backend, model.RunnerJobWorktreeCreate)
}
