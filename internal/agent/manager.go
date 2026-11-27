package agent

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ksoichiro/fuda/internal/agent/host"
	"github.com/ksoichiro/fuda/internal/agent/images"
	"github.com/ksoichiro/fuda/internal/agent/stream"
	"github.com/ksoichiro/fuda/internal/gitstate"
	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/preview"
	"github.com/ksoichiro/fuda/internal/signin"
	"github.com/ksoichiro/fuda/internal/store"
)

// DefaultStartWait is how long Start waits for claude's system/init event.
const DefaultStartWait = 30 * time.Second

// logTailBytes is how much of a host's log goes into a start failure reason.
const logTailBytes = 2048

// ErrStartFailed means the host did not get claude running. The message is
// the reason; the session is already marked failed and the worktree removed.
var ErrStartFailed = errors.New("the agent session did not start")

// HostProcess is a started host. Done is closed once the process has exited
// and been reaped; a nil Done means the spawner cannot tell.
type HostProcess struct {
	PID  int
	Done <-chan struct{}
	// Signal sends a signal to the process. os.Process.Signal refuses once the
	// process was waited for, so a pid that was freed and reused before Done
	// closed is never signalled. Nil means ManagerConfig.Kill by pid.
	Signal func(syscall.Signal) error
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
	Worktrees          Worktrees
	Spawn              Spawner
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
	// MergeCheck runs the auto-merge checks; a zero Dir means .checks under
	// the worktree root.
	MergeCheck MergeCheck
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
	subs     map[string]map[chan struct{}]struct{}
	// procs are the hosts this server started, by session. A host started
	// before a restart is not here; the sweep then relies on host_seen_at.
	procs        map[string]HostProcess
	awaitingPoll map[string]struct{}
	started      time.Time
	// provisioning holds the sessions a background start is still bringing up.
	// The sweep leaves them alone: they have no host for as long as the
	// worktree is being made, which can outlast hostStaleAfter. A server restart
	// drops it, so a start that died with the server is swept as usual.
	provisioning map[string]struct{}
	// resuming holds a channel per session whose host is being resumed; it is
	// closed when that is done.
	resuming map[string]chan struct{}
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
	am autoMergeState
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
	return &Manager{st: st, queue: q, cfg: cfg, starting: map[string]struct{}{}, subs: map[string]map[chan struct{}]struct{}{},
		started: cfg.StartedAt, resuming: map[string]chan struct{}{}, procs: map[string]HostProcess{}, awaitingPoll: map[string]struct{}{}, provisioning: map[string]struct{}{}, answering: map[string]int64{},
		restartAfter: map[string]struct{}{}, rewinds: map[string]model.AgentRewind{},
		resumeNotes: map[string]string{}}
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
		dir, err := m.helpDir()
		if err != nil {
			return nil, err
		}
		info.Worktree = dir
		info.AppendSystemPrompt = strings.TrimRight(HelpSystemPrompt(m.cfg.DefaultLanguage), "\n") + "\n\n" + AskInstruction
		info.DisallowedTools = helpDisallowedTools()
		info.AllowedTools = helpAllowedTools()
		info.FudaTools = slices.Clone(host.HelpFudaTools)
		// The embedded plugin gives the chat the fuda MCP server under a name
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
	// An empty worktree would make the host run claude in its own working
	// directory, outside anything the chat is confined to: a project without
	// a repository gets its empty chat directory instead.
	noRepo := info.Worktree == ""
	if noRepo {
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
		info.AddDirs = m.mapRepoDirs(ctx, p.Prefix, append([]model.Task{*subject}, desc...))
	}
	prompt := ChatSystemPromptWithMap
	if noRepo {
		prompt = RepolessChatSystemPrompt
	}
	info.AppendSystemPrompt = strings.TrimRight(prompt(p, m.cfg.DefaultLanguage, subject, taskMap), "\n") + "\n\n" + AskInstruction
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
	for _, ev := range evs {
		if ev.Source == "host" && ev.Type == "host/exit" {
			m.callOffRewind(ctx, sessionID, false)
			m.autoMergeAfterExit(sessionID)
			break
		}
	}
	m.Notify(sessionID)
	m.runPendingRestart(sessionID)
	return n, nil
}

// PollCommands records that the host is alive and returns its pending
// commands, waiting up to wait for one. A finished session returns
// ErrSessionFinished.
func (m *Manager) PollCommands(ctx context.Context, sessionID string, wait time.Duration) ([]Command, error) {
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
	delete(m.awaitingPoll, sessionID)
	m.mu.Unlock()
	return m.queue.Poll(ctx, sessionID, wait), nil
}

// AckCommand confirms that the host wrote a command to claude. A command that
// is no longer queued is store.ErrNotFound.
func (m *Manager) AckCommand(sessionID, commandID string) error {
	if !m.queue.Ack(sessionID, commandID) {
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
// Claude Code takes the ID from fuda; Codex chooses its thread ID itself, and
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

// lockStart marks a start on taskID as in flight, so a double click or two
// devices cannot start two sessions at once.
func (m *Manager) lockStart(taskID string) (unlock func(), ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, busy := m.starting[taskID]; busy {
		return nil, false
	}
	m.starting[taskID] = struct{}{}
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.starting, taskID)
	}, true
}

// checkBackendChoices checks the backend and, for Codex, its Model, Effort and
// Mode. Claude's Model and Effort are passed through to claude as before, only
// its permission mode is checked.
func checkBackendChoices(in StartInput) error {
	backend, err := model.NormalizeAgentBackend(in.Backend)
	if err != nil {
		return err
	}
	if backend != model.AgentBackendCodex {
		if in.PermissionMode != "" && !slices.Contains(PermissionModes, in.PermissionMode) {
			return fmt.Errorf("permission_mode must be one of %s", strings.Join(PermissionModes, ", "))
		}
		return nil
	}
	c := model.AgentChoicesFor(backend)
	for _, f := range []struct {
		name, v string
		choices []string
	}{{"model", in.Model, c.Models}, {"effort", in.Effort, c.Efforts}, {"permission_mode", in.PermissionMode, c.Modes}} {
		if f.v != "" && !slices.Contains(f.choices, f.v) {
			return fmt.Errorf("%s must be one of %s for codex", f.name, strings.Join(f.choices, ", "))
		}
	}
	return nil
}

// prepareStart is the checking part of Start: everything that is rejected
// before any side effect. On success the caller holds the task lock and must
// call unlock.
func (m *Manager) prepareStart(ctx context.Context, id model.DisplayID, in StartInput) (d *model.TaskDetail, p *model.Project, repo string, base *startBase, unlock func(), err error) {
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, nil, "", nil, nil, fmt.Errorf("%w: prompt must not be blank", store.ErrInvalid)
	}
	if err := checkBackendChoices(in); err != nil {
		return nil, nil, "", nil, nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	d, p, err = m.st.AgentStartableTask(ctx, id)
	if err != nil {
		return nil, nil, "", nil, nil, err
	}
	if _, err = m.checkPendingImages(d.ProjectID, in.ImageIDs); err != nil {
		return nil, nil, "", nil, nil, err
	}
	if err = m.ensureCheckout(ctx, p); err != nil {
		return nil, nil, "", nil, nil, err
	}
	repo = *p.RepoPath
	if err = m.checkRepoPath(repo); err != nil {
		return nil, nil, "", nil, nil, err
	}
	if base, err = m.resolveBase(ctx, d, in); err != nil {
		return nil, nil, "", nil, nil, err
	}
	// The path was checked when it was saved, but the directory may have
	// moved since. This is a filesystem fact, not a store rule.
	if fi, err := os.Stat(repo); err != nil || !fi.IsDir() {
		return nil, nil, "", nil, nil, fmt.Errorf("%w: repository path %s is not a directory on the server", store.ErrInvalid, repo)
	}
	unlock, ok := m.lockStart(d.ID)
	if !ok {
		return nil, nil, "", nil, nil, fmt.Errorf("%w: an agent session is already being started on %s", store.ErrConflict, d.DisplayID)
	}
	// CreateAgentSession enforces this too, but only after a worktree exists.
	for _, other := range d.AgentSessions {
		switch other.State {
		case model.AgentStarting, model.AgentRunning, model.AgentRequiresAction, model.AgentIdle:
			unlock()
			return nil, nil, "", nil, nil, fmt.Errorf("%w: task %s already has a live agent session", store.ErrConflict, d.DisplayID)
		}
	}
	if m.cfg.Spawn == nil {
		unlock()
		return nil, nil, "", nil, nil, errors.New("agent sessions have no host spawner")
	}
	return d, p, repo, base, unlock, nil
}

// resolveBase decides where the session's branch is cut from (design 2.2 to
// 2.4 of task dependencies). nil means origin/HEAD.
func (m *Manager) resolveBase(ctx context.Context, d *model.TaskDetail, in StartInput) (*startBase, error) {
	id, err := model.ParseDisplayID(d.DisplayID)
	if err != nil {
		return nil, err
	}
	pres, err := m.st.Prerequisites(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.BaseBranch != "" {
		for _, pre := range pres {
			pd, err := m.st.GetTask(ctx, mustParse(pre.DisplayID))
			if err != nil {
				return nil, err
			}
			for _, b := range pd.Branches {
				if b.Branch == in.BaseBranch {
					return &startBase{Base{Branch: b.Branch, SHA: b.HeadSHA}, pre.DisplayID}, nil
				}
			}
		}
		return nil, fmt.Errorf("%w: base_branch %q is not a recorded branch of a prerequisite of %s", store.ErrInvalid, in.BaseBranch, d.DisplayID)
	}
	if in.Trigger != model.AgentTriggerSchedule {
		return nil, nil
	}
	var open []model.Prerequisite
	for _, pre := range pres {
		if pre.Open() {
			open = append(open, pre)
		}
	}
	switch {
	case len(open) == 0:
		return nil, nil
	case len(open) > 1 || open[0].Branch == "":
		// The candidate list leaves such a task out; a prerequisite changed
		// between listing and starting.
		return nil, fmt.Errorf("%w: a prerequisite of %s has no branch to start from yet", store.ErrConflict, d.DisplayID)
	}
	return &startBase{Base{Branch: open[0].Branch, SHA: open[0].HeadSHA}, open[0].DisplayID}, nil
}

func mustParse(s string) model.DisplayID {
	id, _ := model.ParseDisplayID(s)
	return id
}

// Start makes a worktree for the task, records a session, starts its host and
// waits for claude's system/init (design 4.7). A host that does not get there
// leaves a failed session, no worktree, and ErrStartFailed with the reason.
// The auto start scheduler uses it because it needs the outcome; the API uses
// StartAsync.
func (m *Manager) Start(ctx context.Context, actor string, id model.DisplayID, in StartInput) (*model.AgentSession, error) {
	d, p, repo, base, unlock, err := m.prepareStart(ctx, id, in)
	if err != nil {
		return nil, err
	}
	defer unlock()

	wt, err := m.createWorktree(ctx, repo, d.DisplayID, base)
	if err != nil {
		return nil, fmt.Errorf("%w: create worktree: %v", ErrStartFailed, err)
	}
	// From here on a client disconnect must not leave a half-started session.
	bg := context.WithoutCancel(ctx)
	warnings := m.cfg.Worktrees.CopyLocalFiles(bg, repo, wt.Path, p.AgentLocalFiles)
	a, err := m.st.CreateAgentSession(ctx, actor, id, model.NewAgentSession{
		Backend: in.Backend, ConversationID: newConversationID(in.Backend), WorktreePath: wt.Path, Branch: wt.Branch, BaseCommit: wt.BaseCommit,
		Model: in.Model, Effort: in.Effort, PermissionMode: in.PermissionMode, Prompt: in.Prompt,
		PromptImages: uniqueIDs(in.ImageIDs), Trigger: in.Trigger})
	if err != nil {
		m.removeWorktree(bg, repo, wt)
		return nil, err
	}
	if err := m.adoptPendingImages(p.ID, a.ID, in.ImageIDs); err != nil {
		m.failBeforeWorktree(bg, a.ID, err.Error())
		m.removeWorktree(bg, repo, wt)
		return nil, err
	}
	if err := m.bringUp(ctx, actor, id, d.DisplayID, in, base, a, repo, wt, warnings); err != nil {
		return nil, err
	}
	return m.Session(bg, a.ID)
}

func (m *Manager) createWorktree(ctx context.Context, repo, task string, base *startBase) (Worktree, error) {
	if base == nil {
		return m.cfg.Worktrees.Create(ctx, repo, task)
	}
	return m.cfg.Worktrees.CreateFrom(ctx, repo, task, base.Base)
}

// bringUp is what Start and the background start share once the session row
// and its worktree exist: store the copy warnings, start the host and wait for
// claude, and comment on the task.
func (m *Manager) bringUp(ctx context.Context, actor string, id model.DisplayID, display string, in StartInput, base *startBase, a *model.AgentSession, repo string, wt Worktree, warnings []string) error {
	bg := context.WithoutCancel(ctx)
	// Stored before the host exists, which is the only time AppendHostEvent is safe.
	m.appendWarnings(bg, a.ID, warnings)
	if err := m.launch(ctx, a.ID, repo, &wt); err != nil {
		return err
	}
	// The tip is unknown yet, so it is recorded at finish. A failure only
	// costs the branch row: the session runs and the owner can add it by hand.
	if _, err := m.st.RecordBranch(bg, actor, id, model.RecordBranchInput{Branch: wt.Branch, AgentID: a.ID}); err != nil {
		slog.Warn("record branch of agent session", "task", display, "session", a.ID, "branch", wt.Branch, "err", err)
	}
	verb := "Started"
	if in.Trigger == model.AgentTriggerSchedule {
		verb = "Auto-started"
	}
	comment := fmt.Sprintf("%s agent session `%s` (%s / %s / %s), worktree `%s`, branch `%s`.",
		verb, a.ID, orDefault(in.Model), orDefault(in.Effort), orDefault(in.PermissionMode), wt.Path, wt.Branch)
	if base != nil {
		comment += fmt.Sprintf(" Branched from `%s` (%s).", base.Branch, base.Task)
	}
	if _, err := m.st.RecordAgentStart(bg, actor, id, comment); err != nil {
		// The session is running; only the bookkeeping failed.
		slog.Error("record agent start", "task", display, "session", a.ID, "err", err)
		return err
	}
	return nil
}

// StartAccepted is what StartAsync answers: the session being brought up and
// the job that tracks it.
type StartAccepted struct {
	Session *model.AgentSession `json:"session"`
	Job     *model.AgentJob     `json:"job"`
}

// StartAsync checks the request like Start, takes the task lock, records the
// session in state starting with no worktree yet and a running start job, and
// brings the session up in a goroutine (the worktree, the host and the wait
// for claude). It returns the session and the job. The errors before the rows
// exist are those of Start except ErrStartFailed. A failure afterwards fails
// the session and the job and is commented on the task.
func (m *Manager) StartAsync(ctx context.Context, actor string, id model.DisplayID, in StartInput) (*StartAccepted, error) {
	d, p, repo, base, unlock, err := m.prepareStart(ctx, id, in)
	if err != nil {
		return nil, err
	}
	// The request may end any moment after this returns.
	bg := context.WithoutCancel(ctx)
	a, err := m.st.CreateAgentSession(bg, actor, id, model.NewAgentSession{
		Backend: in.Backend, ConversationID: newConversationID(in.Backend),
		Model: in.Model, Effort: in.Effort, PermissionMode: in.PermissionMode, Prompt: in.Prompt,
		PromptImages: uniqueIDs(in.ImageIDs), Trigger: in.Trigger})
	if err != nil {
		unlock()
		return nil, err
	}
	if err := m.adoptPendingImages(p.ID, a.ID, in.ImageIDs); err != nil {
		m.failBeforeWorktree(bg, a.ID, err.Error())
		unlock()
		return nil, err
	}
	job, err := m.st.CreateStartJob(bg, actor, id, a.ID)
	if err != nil {
		m.failBeforeWorktree(bg, a.ID, err.Error())
		unlock()
		return nil, err
	}
	m.setProvisioning(a.ID, true)
	go func() {
		defer unlock()
		defer m.setProvisioning(a.ID, false)
		m.runStartJob(bg, actor, id, d.DisplayID, in, base, p, repo, a, job)
	}()
	return &StartAccepted{Session: a, Job: job}, nil
}

func (m *Manager) setProvisioning(sessionID string, on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if on {
		m.provisioning[sessionID] = struct{}{}
	} else {
		delete(m.provisioning, sessionID)
	}
}

func (m *Manager) isProvisioning(sessionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.provisioning[sessionID]
	return ok
}

func (m *Manager) failBeforeWorktree(ctx context.Context, sessionID, reason string) {
	failed := model.AgentFailed
	if err := m.st.UpdateAgentSession(ctx, sessionID, model.AgentSessionUpdate{State: &failed, StateDetail: &reason}); err != nil {
		slog.Error("mark agent session failed", "session", sessionID, "err", err)
	}
	// An Agent tab opened right after the 202 streams this session.
	m.Notify(sessionID)
}

// runStartJob is the running part of StartAsync. The session fails with the
// reason, the task gets a comment and the job ends, whichever step failed.
func (m *Manager) runStartJob(ctx context.Context, actor string, id model.DisplayID, display string, in StartInput, base *startBase, p *model.Project, repo string, a *model.AgentSession, job *model.AgentJob) {
	err := m.provisionAndBringUp(ctx, actor, id, display, in, base, p, repo, a)
	var reason string
	if err != nil {
		reason = strings.TrimPrefix(err.Error(), ErrStartFailed.Error()+": ")
		if _, cerr := m.st.AddComment(ctx, actor, id, model.CreateCommentInput{Body: "Start failed: " + reason}); cerr != nil {
			slog.Error("record start failure", "task", display, "err", cerr)
		}
	}
	if _, cerr := m.st.CompleteAgentJob(ctx, job.ID, nil, nil, reason); cerr != nil {
		slog.Error("complete agent job", "job", job.ID, "task", display, "err", cerr)
	}
}

func (m *Manager) provisionAndBringUp(ctx context.Context, actor string, id model.DisplayID, display string, in StartInput, base *startBase, p *model.Project, repo string, a *model.AgentSession) error {
	wt, err := m.createWorktree(ctx, repo, display, base)
	if err != nil {
		reason := fmt.Sprintf("create worktree: %v", err)
		m.failBeforeWorktree(ctx, a.ID, reason)
		return errors.New(reason)
	}
	upd := model.AgentSessionUpdate{WorktreePath: &wt.Path, Branch: &wt.Branch, BaseCommit: &wt.BaseCommit}
	if err := m.st.UpdateAgentSession(ctx, a.ID, upd); err != nil {
		m.removeWorktree(ctx, repo, wt)
		m.failBeforeWorktree(ctx, a.ID, err.Error())
		return err
	}
	warnings := m.cfg.Worktrees.CopyLocalFiles(ctx, repo, wt.Path, p.AgentLocalFiles)
	return m.bringUp(ctx, actor, id, display, in, base, a, repo, wt, warnings)
}

// launch starts the host of a session that was just recorded and waits for
// claude's system/init. A failure goes through failStart, with wt the
// session's worktree in repo or nil for a chat, and is ErrStartFailed.
func (m *Manager) launch(ctx context.Context, sessionID, repo string, wt *Worktree) error {
	bg := context.WithoutCancel(ctx)
	// Subscribe before the host exists so its first events cannot be missed.
	wake, unsub := m.Subscribe(sessionID)
	defer unsub()
	proc, err := m.spawnHost(sessionID)
	if err != nil {
		return m.failStart(bg, repo, wt, sessionID, HostProcess{}, fmt.Sprintf("start host: %v", err))
	}
	if err := m.st.UpdateAgentSession(bg, sessionID, model.AgentSessionUpdate{HostPID: &proc.PID}); err != nil {
		return m.failStart(bg, repo, wt, sessionID, proc, err.Error())
	}
	if reason := m.waitForInit(ctx, sessionID, wake); reason != "" {
		return m.failStart(bg, repo, wt, sessionID, proc, reason)
	}
	return nil
}

// appendWarnings stores one host/warning event per message. Call it only while
// no host runs for the session. The events are numbered after the spool too,
// see AppendHostEvent.
func (m *Manager) appendWarnings(ctx context.Context, sessionID string, warnings []string) {
	for _, w := range warnings {
		payload, _ := json.Marshal(map[string]string{"message": w})
		if err := m.st.AppendHostEvent(ctx, sessionID, "host/warning", payload, m.spoolMaxSeq(sessionID)); err != nil {
			slog.Error("record local files warning", "session", sessionID, "err", err)
		}
	}
}

// spoolMaxSeq is the largest seq in the session's host spool, or 0 when there
// is no spool or it cannot be read. A previous host may have left events there
// that the server does not have yet, and server-side host events must be
// numbered after them. An unreadable spool only costs that safety, so it is
// logged and the caller numbers after the stored events as before.
func (m *Manager) spoolMaxSeq(sessionID string) int64 {
	if m.cfg.LogDir == "" || sessionID != filepath.Base(sessionID) {
		return 0
	}
	f, err := os.Open(filepath.Join(m.cfg.LogDir, sessionID+".jsonl"))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("read host spool", "session", sessionID, "err", err)
		}
		return 0
	}
	defer func() { _ = f.Close() }()
	var max int64
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		// A cut or garbled line is skipped, as the host does.
		var ev struct {
			Seq int64 `json:"seq"`
		}
		if len(line) > 0 && json.Unmarshal(line, &ev) == nil && ev.Seq > max {
			max = ev.Seq
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				slog.Warn("read host spool", "session", sessionID, "err", err)
			}
			return max
		}
	}
}

// waitForInit returns "" once claude's system/init event is stored, or the
// reason why it will not come: the host exited, the wait ran out, or ctx ended.
func (m *Manager) waitForInit(ctx context.Context, sessionID string, wake <-chan struct{}) string {
	timer := time.NewTimer(m.cfg.StartWait)
	defer timer.Stop()
	var after int64
	for {
		evs, err := m.st.AgentEvents(ctx, sessionID, after, 0)
		if err != nil {
			return err.Error()
		}
		for _, ev := range evs {
			after = ev.Seq
			switch {
			case ev.Source == "claude" && ev.Type == "system/init":
				return ""
			case ev.Source == "host" && ev.Type == "host/exit":
				var x struct {
					Message string `json:"message"`
				}
				_ = json.Unmarshal(ev.Payload, &x)
				if x.Message == "" {
					x.Message = "the host exited before claude started"
				}
				return x.Message
			}
		}
		select {
		case <-wake:
		case <-timer.C:
			return fmt.Sprintf("claude did not start within %s", m.cfg.StartWait)
		case <-ctx.Done():
			return "start was canceled"
		}
	}
}

// failStart marks the session failed with the reason (the host log's tail
// when there is one), stops the host and removes the worktree. A chat has no
// worktree (wt nil): its host is only stopped.
func (m *Manager) failStart(ctx context.Context, repo string, wt *Worktree, sessionID string, proc HostProcess, reason string) error {
	if tail := m.logTail(sessionID); tail != "" {
		reason = reason + "\n" + tail
	}
	failed := model.AgentFailed
	// A start that failed on the sign-in has no conversation to resume, so the
	// resumer starts a new session once the retry time has come. A chat (wt
	// nil) has no auto resume; the store checks the task and the setting too.
	signedOut := wt != nil && signin.Failure(reason)
	if err := m.st.UpdateAgentSession(ctx, sessionID, model.AgentSessionUpdate{State: &failed, StateDetail: &reason, RetrySignIn: signedOut}); err != nil {
		slog.Error("mark agent session failed", "session", sessionID, "err", err)
	}
	m.Notify(sessionID)
	// The host (and a claude it has not yet stopped) may still write into the
	// tree, so it has to be gone before the tree is removed.
	stopped := m.stopHost(proc)
	if wt == nil {
		return fmt.Errorf("%w: %s", ErrStartFailed, reason)
	}
	if !stopped {
		// A live writer may still be in the tree: keep it for the owner.
		reason += "\nThe host did not exit, so the worktree was kept: " + wt.Path
		if err := m.st.UpdateAgentSession(ctx, sessionID, model.AgentSessionUpdate{StateDetail: &reason}); err != nil {
			slog.Error("update agent session detail", "session", sessionID, "err", err)
		}
		return fmt.Errorf("%w: %s", ErrStartFailed, reason)
	}
	m.removeWorktree(ctx, repo, *wt)
	return fmt.Errorf("%w: %s", ErrStartFailed, reason)
}

// removeWorktree forces the removal: a session that never started holds no
// owner work, and a claude that is still dying may have left files behind.
func (m *Manager) removeWorktree(ctx context.Context, repo string, wt Worktree) {
	if err := m.checkRepoPath(repo); err != nil {
		slog.Warn("refuse worktree removal", "path", wt.Path, "err", err)
		return
	}
	if err := m.cfg.Worktrees.RemoveForce(ctx, repo, wt.Path, wt.Branch); err != nil {
		slog.Warn("remove worktree of a failed start", "path", wt.Path, "err", err)
	}
}

// logTail returns the end of the session's host log, or "".
func (m *Manager) logTail(sessionID string) string {
	if m.cfg.LogDir == "" {
		return ""
	}
	f, err := os.Open(filepath.Join(m.cfg.LogDir, sessionID+".log"))
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	off := max(fi.Size()-logTailBytes, 0)
	buf := make([]byte, fi.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil {
		return ""
	}
	return strings.TrimSpace(string(buf))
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
	// A chat has no worktree, and an empty path must not match a preview.
	if a.Kind != model.AgentKindChat {
		a.PreviewURL = m.PreviewURL(a.WorktreePath)
	}
	return a, nil
}

// stopHost ends a host that failed to start and waits until it has exited:
// SIGTERM, then SIGKILL after StopGrace. A host that already exited is left
// alone, since its pid may be reused. It reports false when the host is
// known to still be running afterwards.
func (m *Manager) stopHost(proc HostProcess) bool {
	if proc.PID <= 0 {
		return true
	}
	exited := func(wait time.Duration) bool {
		if proc.Done == nil {
			return false
		}
		// Check first: with wait 0 the timer and Done would race in select.
		select {
		case <-proc.Done:
			return true
		default:
		}
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-proc.Done:
			return true
		case <-t.C:
			return false
		}
	}
	send := func(sig syscall.Signal) {
		if proc.Signal != nil {
			_ = proc.Signal(sig)
			return
		}
		m.cfg.Kill(proc.PID, sig)
	}
	if exited(0) {
		return true
	}
	send(syscall.SIGTERM)
	if exited(m.cfg.StopGrace) {
		return true
	}
	send(syscall.SIGKILL)
	if exited(m.cfg.StopGrace) {
		return true
	}
	slog.Warn("agent host did not exit", "pid", proc.PID)
	// Without a Done channel the exit cannot be observed; carry on.
	return proc.Done == nil
}

func (m *Manager) spawnHost(sessionID string) (HostProcess, error) {
	m.mu.Lock()
	// A host can poll before Spawn returns, so mark it before starting it.
	m.awaitingPoll[sessionID] = struct{}{}
	delete(m.procs, sessionID)
	m.mu.Unlock()
	p, err := m.cfg.Spawn(sessionID)
	m.mu.Lock()
	if err != nil {
		delete(m.awaitingPoll, sessionID)
	} else {
		m.procs[sessionID] = p
	}
	m.mu.Unlock()
	return p, err
}

func (m *Manager) hostAwaitingPoll(sessionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, waiting := m.awaitingPoll[sessionID]
	if p, ok := m.procs[sessionID]; ok && p.Done != nil {
		select {
		case <-p.Done:
			delete(m.awaitingPoll, sessionID)
			return false
		default:
		}
	}
	return waiting
}

// hostAlive reports whether this server started the session's host and it has
// not exited.
func (m *Manager) hostAlive(sessionID string) bool {
	m.mu.Lock()
	p, ok := m.procs[sessionID]
	m.mu.Unlock()
	if !ok || p.Done == nil {
		return false
	}
	select {
	case <-p.Done:
		return false
	default:
		return true
	}
}

// hostStaleAfter is how long a host may stay silent before it counts as gone
// (design 4.3). Hosts poll every 25 seconds.
const hostStaleAfter = 60 * time.Second

// hostGone reports whether the session has no host: it ended, or nothing was
// heard from it for hostStaleAfter. A session that never heard from its host
// is measured from its creation (or the last resume, which sets host_seen_at).
func (m *Manager) hostGone(a *model.AgentSession, now time.Time) bool {
	switch a.State {
	case model.AgentStopped, model.AgentFailed, model.AgentFinished:
		return true
	}
	seen := a.CreatedAt
	if a.HostSeenAt != nil {
		seen = *a.HostSeenAt
	}
	// A host cannot poll a server that was down, so for the first
	// hostStaleAfter after a start every host counts as seen at the start.
	if seen.Before(m.started) {
		seen = m.started
	}
	return now.Sub(seen) > hostStaleAfter
}

// Send delivers an owner message. A session without a host first gets one
// that resumes the conversation (design 4.7); the message then waits for the
// new host to take it.
func (m *Manager) Send(ctx context.Context, sessionID, text string, imageIDs []string) error {
	return m.send(ctx, sessionID, text, imageIDs, false)
}

// SendAutoResume is Send for the auto resumer. It differs only for a finished
// session: the owner may message one on purpose to continue it, but an
// automatic resume claimed before the owner finished the session must not
// bring it back, so it returns ErrFinishedNotResumed instead.
func (m *Manager) SendAutoResume(ctx context.Context, sessionID, text string, imageIDs []string) error {
	return m.send(ctx, sessionID, text, imageIDs, true)
}

func (m *Manager) send(ctx context.Context, sessionID, text string, imageIDs []string, autoResume bool) error {
	if strings.TrimSpace(text) == "" && len(imageIDs) == 0 {
		return fmt.Errorf("%w: text must not be blank", store.ErrInvalid)
	}
	// The same image listed twice would reach the agent twice; once is enough.
	imageIDs = uniqueIDs(imageIDs)
	if len(imageIDs) > MaxMessageImages {
		return fmt.Errorf("%w: at most %d images per message", store.ErrInvalid, MaxMessageImages)
	}
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	refs, err := m.imageRefs(sessionID, imageIDs)
	if err != nil {
		return err
	}
	// Decided before resume: a request that waited for another one's resume
	// also sends to a host that is still starting.
	hostStarting := m.hostGone(a, time.Now()) && !m.hostAlive(sessionID)
	if hostStarting {
		if err := m.resume(ctx, a, autoResume); err != nil {
			return err
		}
	}
	line := stream.UserMessage(text)
	if len(refs) > 0 {
		line = stream.UserMessageWithImages(text, refs)
	}
	if err := m.pushCommand(ctx, sessionID, Command{Kind: "message", Line: line}, hostStarting); err != nil {
		return err
	}
	// A message to a done chat reopens it, whether or not it needed a new
	// host. Cleared once the message is taken, so a failed send leaves it done.
	if a.Done {
		return m.st.SetAgentChatDone(ctx, sessionID, false)
	}
	return nil
}

// pushCommand queues c for the session's host and waits for its ack.
func (m *Manager) pushCommand(ctx context.Context, sessionID string, c Command, hostStarting bool) error {
	push := m.queue.Push
	if hostStarting || m.hostAwaitingPoll(sessionID) {
		// The wait starts when the host is spawned, so it must cover the
		// host's startup too (design 4.3).
		push = func(id string, c Command) func(context.Context) error {
			return m.queue.PushAfterStart(id, c, m.cfg.StartWait)
		}
	}
	return push(sessionID, c)(ctx)
}

// MaxShellCommand is the longest shell command the message box may send.
const MaxShellCommand = 4000

// Shell has the session's host run a shell command in the worktree (message
// box "!", see 2026-11-19-fuda-message-box-commands-design.md). Like Send it
// first gives a session without a host one that resumes the conversation. It
// returns when the host took the command, not when the command ended: the
// result arrives as a host/shell event.
func (m *Manager) Shell(ctx context.Context, sessionID, command string) error {
	if strings.TrimSpace(command) == "" {
		return fmt.Errorf("%w: command must not be blank", store.ErrInvalid)
	}
	if len(command) > MaxShellCommand {
		return fmt.Errorf("%w: command is longer than %d bytes", store.ErrInvalid, MaxShellCommand)
	}
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	hostStarting := m.hostGone(a, time.Now()) && !m.hostAlive(sessionID)
	if hostStarting {
		if err := m.resume(ctx, a, false); err != nil {
			return err
		}
	}
	line, err := json.Marshal(map[string]string{"command": command})
	if err != nil {
		return err
	}
	return m.pushCommand(ctx, sessionID, Command{Kind: "shell", Line: line}, hostStarting)
}

// checkPendingImages validates the ids of images attached to a first prompt
// against the project's pending directory and returns them without repeats.
func (m *Manager) checkPendingImages(projectID string, ids []string) ([]string, error) {
	ids = uniqueIDs(ids)
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > MaxMessageImages {
		return nil, fmt.Errorf("%w: at most %d images per message", store.ErrInvalid, MaxMessageImages)
	}
	for _, id := range ids {
		if images.MediaType(id) == "" || m.cfg.PendingImages == nil || !m.cfg.PendingImages.Has(projectID, id) {
			return nil, fmt.Errorf("%w: unknown image %q", store.ErrInvalid, id)
		}
	}
	return ids, nil
}

// adoptPendingImages moves the images of a first prompt into the new session's
// directory, where the host fetches them. It runs before the host starts.
func (m *Manager) adoptPendingImages(projectID, sessionID string, ids []string) error {
	for _, id := range uniqueIDs(ids) {
		if err := m.cfg.Images.Adopt(m.cfg.PendingImages, projectID, sessionID, id); err != nil {
			return fmt.Errorf("attach image %s to the first message: %w", id, err)
		}
	}
	return nil
}

// SavePendingImage stores an image the owner attaches to a first prompt of the
// project, before any session exists. An unsupported type or a too large image
// is store.ErrInvalid.
func (m *Manager) SavePendingImage(ctx context.Context, prefix string, data []byte) (images.Info, error) {
	p, err := m.st.GetProject(ctx, prefix)
	if err != nil {
		return images.Info{}, err
	}
	if m.cfg.PendingImages == nil {
		return images.Info{}, errImagesUnavailable
	}
	info, err := m.cfg.PendingImages.Save(p.ID, data)
	return info, mapImageErr(err)
}

// removePendingImages removes the images attached to a first prompt that was
// never sent. The grace period leaves time to type the question.
func (m *Manager) removePendingImages(maxAge time.Duration) {
	if m.cfg.PendingImages == nil {
		return
	}
	dirs, err := m.cfg.PendingImages.Sessions()
	if err != nil {
		slog.Warn("list pending agent images", "err", err)
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, dir := range dirs {
		files, err := m.cfg.PendingImages.List(dir)
		if err != nil {
			continue
		}
		left := len(files)
		for _, f := range files {
			if f.ModTime.Before(cutoff) {
				if err := m.cfg.PendingImages.Remove(dir, f.ID); err != nil {
					slog.Warn("remove pending agent image", "project", dir, "err", err)
					continue
				}
				left--
			}
		}
		if left == 0 {
			_ = m.cfg.PendingImages.RemoveSession(dir)
		}
	}
}

// pendingImageGrace is how long an image attached to a first prompt may wait
// for it to be sent.
const pendingImageGrace = time.Hour

// imageRefs checks the ids against the session's own directory, so a message
// cannot reference another session's image or a path.
func (m *Manager) imageRefs(sessionID string, imageIDs []string) ([]stream.ImageRef, error) {
	refs := make([]stream.ImageRef, len(imageIDs))
	for i, id := range imageIDs {
		mt := images.MediaType(id)
		if mt == "" || m.cfg.Images == nil || !m.cfg.Images.Has(sessionID, id) {
			return nil, fmt.Errorf("%w: unknown image %q", store.ErrInvalid, id)
		}
		refs[i] = stream.ImageRef{ID: id, MediaType: mt}
	}
	return refs, nil
}

// uniqueIDs drops repeated ids, keeping the first of each in order.
func uniqueIDs(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// MaxMessageImages is how many images one message may carry.
const MaxMessageImages = 5

// errImagesUnavailable is returned when the manager has no image store.
var errImagesUnavailable = errors.New("agent images are not configured")

// SaveImage stores an image the owner attached to a message of the session.
// An unsupported type or a too large image is store.ErrInvalid.
func (m *Manager) SaveImage(sessionID string, data []byte) (images.Info, error) {
	if _, err := m.st.GetAgentSession(context.Background(), sessionID); err != nil {
		return images.Info{}, err
	}
	if m.cfg.Images == nil {
		return images.Info{}, errImagesUnavailable
	}
	info, err := m.cfg.Images.Save(sessionID, data)
	return info, mapImageErr(err)
}

// OpenImage returns the bytes and media type of a stored image of the session.
func (m *Manager) OpenImage(sessionID, id string) ([]byte, string, error) {
	if _, err := m.st.GetAgentSession(context.Background(), sessionID); err != nil {
		return nil, "", err
	}
	if m.cfg.Images == nil {
		return nil, "", errImagesUnavailable
	}
	data, mt, err := m.cfg.Images.Open(sessionID, id)
	return data, mt, mapImageErr(err)
}

// mapImageErr turns image store errors into the store errors the API maps.
func mapImageErr(err error) error {
	switch {
	case errors.Is(err, images.ErrUnsupported), errors.Is(err, images.ErrTooLarge), errors.Is(err, images.ErrInvalidID):
		return fmt.Errorf("%w: %s", store.ErrInvalid, err)
	case errors.Is(err, images.ErrNotFound):
		return fmt.Errorf("%w: %s", store.ErrNotFound, err)
	}
	return err
}

// resume starts a host that resumes the session's conversation, recreating the
// worktree of a finished session first unless finish kept it. A chat only
// needs its project's repository to still be a directory.
//
// With refuseFinished a session that is finished once the resume claim is held
// is not resumed (ErrFinishedNotResumed). The check uses the session read under
// the claim, so it leaves no window after the caller's own read.
func (m *Manager) resume(ctx context.Context, a *model.AgentSession, refuseFinished bool) error {
	if m.cfg.Spawn == nil {
		return errors.New("agent sessions have no host spawner")
	}
	// A second message waits for the resume in flight and then goes to its host.
	release, err := m.lockResume(ctx, a.ID)
	if err != nil {
		return err
	}
	defer release()
	// Whatever happens next must not be cut off by the client leaving.
	bg := context.WithoutCancel(ctx)
	// Another request may have resumed it while this one waited for the lock.
	cur, err := m.st.GetAgentSession(bg, a.ID)
	if err != nil {
		return err
	}
	if refuseFinished && cur.State == model.AgentFinished {
		return ErrFinishedNotResumed
	}
	if !m.hostGone(cur, time.Now()) || m.hostAlive(a.ID) {
		return nil
	}
	return m.resumeLocked(bg, cur, false)
}

// lockResume waits until no resume or restart of the session is in flight and
// then claims it. The returned function releases the claim.
func (m *Manager) lockResume(ctx context.Context, sessionID string) (func(), error) {
	for {
		m.mu.Lock()
		ch, busy := m.resuming[sessionID]
		if !busy {
			ch = make(chan struct{})
			m.resuming[sessionID] = ch
		}
		m.mu.Unlock()
		if !busy {
			return func() {
				m.mu.Lock()
				delete(m.resuming, sessionID)
				m.mu.Unlock()
				close(ch)
			}, nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// resumeLocked starts the host that resumes session a. The caller holds the
// resume claim (lockResume) and has checked that the session has no host.
func (m *Manager) resumeLocked(bg context.Context, a *model.AgentSession, restart bool) error {
	upd := model.AgentSessionUpdate{}
	var recreated *Worktree
	var warnings []string
	switch {
	case a.Help:
		// A help chat has no repository, only its empty directory.
		if _, err := m.helpDir(); err != nil {
			return err
		}
	case a.Kind == model.AgentKindChat:
		// A chat is never finished and has no worktree; it runs in the
		// project's repository, which must still be there, or in the
		// project's empty chat directory when it has none.
		repo, err := m.st.AgentSessionRepo(bg, a.ID)
		if err != nil {
			return err
		}
		if err := m.checkChatDir(a.ProjectID, repo); err != nil {
			return err
		}
	case a.State == model.AgentFinished || !isDir(a.WorktreePath):
		repo, err := m.st.AgentSessionRepo(bg, a.ID)
		if err != nil {
			return err
		}
		if repo == "" {
			return fmt.Errorf("%w: the project has no repository path", store.ErrInvalid)
		}
		upd.ClearFinishedAt = a.State == model.AgentFinished
		// A checkout at the worktree path is continued as is, on its branch:
		// finish kept it (uncommitted changes), or a failed removal left it
		// unlisted by git. A missing one is made again, and so is a directory
		// without .git, which hooks of the agent wrote after the removal: an
		// agent started there finds no repository and makes a worktree of its
		// own that Merge never sees.
		if fi, err := os.Stat(a.WorktreePath); err != nil || !fi.IsDir() || !exists(filepath.Join(a.WorktreePath, ".git")) {
			if err := m.checkRepoPath(repo); err != nil {
				return err
			}
			var wt Worktree
			var moved []string
			var err error
			if a.State == model.AgentFinished {
				wt, moved, err = m.cfg.Worktrees.Recreate(bg, repo, a.WorktreePath, a.Branch)
			} else {
				// Not finished: the owner removed the directory by hand, so the
				// branch and its commits are most likely still there.
				wt, moved, err = m.cfg.Worktrees.Restore(bg, repo, a.WorktreePath, a.Branch, a.BaseCommit)
			}
			if err != nil {
				return fmt.Errorf("%w: recreate worktree: %v", store.ErrInvalid, err)
			}
			recreated = &wt
			// A kept worktree already has the files, and may have edits to them.
			// The worktree exists now, so a failure here is a warning, not a failed resume.
			if files, err := m.st.AgentSessionLocalFiles(bg, a.ID); err != nil {
				slog.Error("read local files setting", "session", a.ID, "err", err)
				warnings = []string{fmt.Sprintf("could not read local files setting: %v", err)}
			} else {
				warnings = m.cfg.Worktrees.CopyLocalFiles(bg, repo, wt.Path, files)
			}
			warnings = append(moved, warnings...)
			upd.WorktreePath, upd.Branch, upd.BaseCommit = &wt.Path, &wt.Branch, &wt.BaseCommit
		}
	default:
		if fi, err := os.Stat(a.WorktreePath); err != nil || !fi.IsDir() {
			return fmt.Errorf("%w: the worktree %s is gone", store.ErrInvalid, a.WorktreePath)
		}
	}
	starting, empty, now := model.AgentStarting, "", time.Now()
	if restart {
		empty = store.RestartStartingDetail
	}
	upd.State, upd.StateDetail, upd.HostSeenAt = &starting, &empty, &now
	if err := m.st.UpdateAgentSession(bg, a.ID, upd); err != nil {
		return err
	}
	if recreated != nil {
		payload, _ := json.Marshal(map[string]string{"worktree": recreated.Path, "branch": recreated.Branch, "base_commit": recreated.BaseCommit})
		if err := m.st.AppendHostEvent(bg, a.ID, "host/worktree", payload, m.spoolMaxSeq(a.ID)); err != nil {
			slog.Error("record recreated worktree", "session", a.ID, "err", err)
		}
		m.appendWarnings(bg, a.ID, warnings)
		// Taken by the host that starts next (hostInfo).
		m.mu.Lock()
		m.resumeNotes[a.ID] = RecreatedWorktreeNote(recreated.Path, recreated.Branch)
		m.mu.Unlock()
	}
	proc, err := m.spawnHost(a.ID)
	if err != nil {
		reason := fmt.Sprintf("start host: %v", err)
		failed := model.AgentFailed
		if uerr := m.st.UpdateAgentSession(bg, a.ID, model.AgentSessionUpdate{State: &failed, StateDetail: &reason}); uerr != nil {
			slog.Error("mark agent session failed", "session", a.ID, "err", uerr)
		}
		m.Notify(a.ID)
		return fmt.Errorf("%w: %s", ErrNotReachable, reason)
	}
	if err := m.st.UpdateAgentSession(bg, a.ID, model.AgentSessionUpdate{HostPID: &proc.PID}); err != nil {
		return err
	}
	m.Notify(a.ID)
	return nil
}

// Answer delivers the owner's reply to a permission or question request. A
// request that was answered already, or whose host is gone, is
// store.ErrConflict.
func (m *Manager) Answer(ctx context.Context, sessionID, requestID string, a stream.Answer) error {
	if requestID == "" {
		return fmt.Errorf("%w: request_id must not be empty", store.ErrInvalid)
	}
	if a.Behavior != "allow" && a.Behavior != "deny" {
		return fmt.Errorf("%w: behavior must be allow or deny", store.ErrInvalid)
	}
	sess, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if m.hostGone(sess, time.Now()) && !m.hostAlive(sessionID) {
		return fmt.Errorf("%w: the request can no longer be answered", store.ErrConflict)
	}
	reqSeq, err := m.st.AgentRequestSeq(ctx, sessionID, requestID)
	if err != nil {
		return err
	}
	key := sessionID + "/" + requestID
	m.mu.Lock()
	seq, held := m.answering[key]
	busy := held && seq >= reqSeq
	if !busy {
		m.answering[key] = reqSeq
	}
	m.mu.Unlock()
	if busy {
		return fmt.Errorf("%w: Already answered", store.ErrConflict)
	}
	release := func() {
		m.mu.Lock()
		if m.answering[key] == reqSeq {
			delete(m.answering, key)
		}
		m.mu.Unlock()
	}
	done, err := m.st.PendingAnswerExists(ctx, sessionID, requestID)
	if err != nil {
		release()
		return err
	}
	if done {
		return fmt.Errorf("%w: Already answered", store.ErrConflict)
	}
	if err := m.queue.Push(sessionID, Command{Kind: "answer", Line: stream.ControlResponse(requestID, a)})(ctx); err != nil {
		release()
		return err
	}
	return nil
}

// Interrupt stops the current turn of a session whose host is up.
func (m *Manager) Interrupt(ctx context.Context, sessionID string) error {
	sess, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if m.hostGone(sess, time.Now()) && !m.hostAlive(sessionID) {
		return ErrNotReachable
	}
	// The owner took the turn over: a pending auto resume would otherwise
	// send a message into whatever they do next.
	if err := m.st.ClearAgentResume(ctx, sessionID); err != nil {
		return err
	}
	return m.queue.Push(sessionID, Command{Kind: "interrupt", Line: stream.Interrupt(newRandomUUID())})(ctx)
}

// Stop tells the session's host to end. It does not wait: the host may be
// gone already, and the command then expires in the queue.
func (m *Manager) Stop(sessionID string) {
	m.queue.Push(sessionID, Command{Kind: "stop"})
}

// errHostWillNotStop is returned by Restart when the old host did not exit, so
// no second host was started beside it. It counts as not reachable (503).
var errHostWillNotStop = fmt.Errorf("%w: the agent host did not stop", ErrNotReachable)

// restartable reports whether a session may be restarted: its host is up and
// the agent waits for the owner (idle), so no turn is cut off.
func (m *Manager) restartable(a *model.AgentSession) error {
	if a.State != model.AgentIdle {
		return fmt.Errorf("%w: only an idle session can be restarted (it is %s)", store.ErrConflict, a.State)
	}
	if m.hostGone(a, time.Now()) && !m.hostAlive(a.ID) {
		return fmt.Errorf("%w: the session has no host to restart", store.ErrConflict)
	}
	return nil
}

// Restart stops the host of an idle session and starts a new one that resumes
// the same conversation, so settings claude reads only at startup are read
// again (restart design 3.1). It returns once the new host is spawned.
func (m *Manager) Restart(ctx context.Context, sessionID string) error {
	if m.cfg.Spawn == nil {
		return errors.New("agent sessions have no host spawner")
	}
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if err := m.restartable(a); err != nil {
		return err
	}
	// A Send or another Restart meanwhile waits here instead of starting a
	// second host.
	release, err := m.lockResume(ctx, sessionID)
	if err != nil {
		return err
	}
	defer release()
	// Whatever happens next must not be cut off by the client leaving: half a
	// restart would leave the session without a host.
	bg := context.WithoutCancel(ctx)
	cur, err := m.st.GetAgentSession(bg, sessionID)
	if err != nil {
		return err
	}
	// Another restart may have finished while this one waited for the claim.
	if err := m.restartable(cur); err != nil {
		return err
	}
	// A late host/exit after the new host/start would mark the new run failed,
	// so the old host must be gone, in the store too, before the new one starts.
	if !m.stopAndWait(bg, *cur) || !m.waitHostGone(bg, sessionID, nil) {
		slog.Warn("agent host did not stop at restart", "session", sessionID)
		return errHostWillNotStop
	}
	// The owner took the session over: a pending auto resume would otherwise
	// send a message into whatever they do next.
	if err := m.st.ClearAgentResume(bg, sessionID); err != nil {
		return err
	}
	cur, err = m.st.GetAgentSession(bg, sessionID)
	if err != nil {
		return err
	}
	return m.resumeLocked(bg, cur, true)
}

// RestartAfterTurn restarts the session once its turn is over (restart design
// 3.2): at once when it is idle, else when it next becomes idle. The request is
// kept in memory only, so a server restart drops it. A session without a host
// is store.ErrConflict.
func (m *Manager) RestartAfterTurn(ctx context.Context, sessionID string) error {
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	switch a.State {
	case model.AgentIdle:
		return m.Restart(ctx, sessionID)
	case model.AgentStopped, model.AgentFailed, model.AgentFinished:
		return fmt.Errorf("%w: the session has no host to restart (it is %s)", store.ErrConflict, a.State)
	}
	m.mu.Lock()
	m.restartAfter[sessionID] = struct{}{}
	m.mu.Unlock()
	return nil
}

// runPendingRestart carries out a restart requested with RestartAfterTurn once
// the session is idle, and drops it when the session ended without a host. It
// runs after the host's events were stored, which is where the state changes.
func (m *Manager) runPendingRestart(sessionID string) {
	m.mu.Lock()
	_, pending := m.restartAfter[sessionID]
	m.mu.Unlock()
	if !pending {
		return
	}
	a, err := m.st.GetAgentSession(context.Background(), sessionID)
	if err != nil {
		return
	}
	switch a.State {
	case model.AgentIdle, model.AgentStopped, model.AgentFailed, model.AgentFinished:
	default:
		return
	}
	// Two stored batches may both see the idle state; only one takes the request.
	m.mu.Lock()
	_, taken := m.restartAfter[sessionID]
	delete(m.restartAfter, sessionID)
	m.mu.Unlock()
	if !taken || a.State != model.AgentIdle {
		return
	}
	// Not tied to the host's upload request, which the restart ends.
	go func() {
		if err := m.Restart(context.Background(), sessionID); err != nil {
			slog.Warn("restart after turn", "session", sessionID, "err", err)
		}
	}()
}

// Sweep marks the sessions whose host vanished without a host/exit event
// (design 4.3): starting, running and requires_action become failed, idle
// becomes stopped.
func (m *Manager) Sweep(ctx context.Context) error {
	live, err := m.st.LiveAgentSessions(ctx)
	if err != nil {
		return err
	}
	m.forgetAnswersOfEnded(live)
	now := time.Now()
	for i := range live {
		a := &live[i]
		if !m.hostGone(a, now) || m.hostAlive(a.ID) || m.isProvisioning(a.ID) {
			continue
		}
		upd := model.AgentSessionUpdate{}
		if a.State == model.AgentIdle {
			stopped := model.AgentStopped
			upd.State = &stopped
		} else {
			failed, detail := model.AgentFailed, "The agent process ended unexpectedly"
			upd.State, upd.StateDetail = &failed, &detail
		}
		if err := m.st.UpdateAgentSession(ctx, a.ID, upd); err != nil {
			return err
		}
		m.callOffRewind(ctx, a.ID, false)
		m.Notify(a.ID)
	}
	return nil
}

// forgetAnswersOfEnded drops the answering entries of sessions that are not in
// live. They are kept after a delivery to block a second answer until the
// host stores its owner event, which is long over once the session ended.
func (m *Manager) forgetAnswersOfEnded(live []model.AgentSession) {
	ids := make(map[string]struct{}, len(live))
	for i := range live {
		ids[live[i].ID] = struct{}{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for key := range m.answering {
		sid, _, _ := strings.Cut(key, "/")
		if _, ok := ids[sid]; !ok {
			delete(m.answering, key)
		}
	}
}

// RunSweeper sweeps every interval until ctx ends.
func (m *Manager) RunSweeper(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := m.Sweep(ctx); err != nil && ctx.Err() == nil {
				slog.Error("sweep agent sessions", "err", err)
			}
		}
	}
}

// sessionFileSuffixes are the files a session leaves in LogDir: the host's
// spool, a spool being rewritten, and the host's log.
var sessionFileSuffixes = []string{".jsonl", ".jsonl.tmp", ".log"}

// RemoveOldFiles removes the spools and logs of sessions finished more than
// LogRetention ago, and those of sessions the store no longer has (their task
// was deleted) once the files are as old (design 4.3). A chat counts once it
// has been stopped or failed for as long. Image directories follow the same
// rule whether or not a spool is left.
func (m *Manager) RemoveOldFiles(ctx context.Context) error {
	if m.cfg.LogDir == "" || m.cfg.LogRetention <= 0 {
		return nil
	}
	entries, err := os.ReadDir(m.cfg.LogDir)
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-m.cfg.LogRetention)
	byID := map[string][]os.DirEntry{}
	for _, e := range entries {
		id, rest, ok := strings.Cut(e.Name(), ".")
		if !ok || id == "" || !e.Type().IsRegular() || !slices.Contains(sessionFileSuffixes, "."+rest) {
			continue
		}
		byID[id] = append(byID[id], e)
	}
	for id, files := range byID {
		if err := m.removeSessionFiles(ctx, id, files, cutoff); err != nil {
			return err
		}
	}
	return m.removeOldImages(ctx, cutoff)
}

func (m *Manager) removeSessionFiles(ctx context.Context, sessionID string, files []os.DirEntry, cutoff time.Time) error {
	// Held from the check to the removal: a resume registers in resuming under
	// mu before it reads the session, so it either is seen here or starts its
	// host after the files are gone.
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, busy := m.resuming[sessionID]; busy {
		return nil
	}
	orphan, expired, err := m.filesExpired(ctx, sessionID, cutoff)
	if err != nil || !expired {
		return err
	}
	removed := false
	for _, f := range files {
		if orphan {
			// No finish time to go by, so each file's own age decides.
			fi, err := f.Info()
			if err != nil || !fi.ModTime().Before(cutoff) {
				continue
			}
		}
		removed = true
		if err := os.Remove(filepath.Join(m.cfg.LogDir, f.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("remove agent session file", "session", sessionID, "file", f.Name(), "err", err)
		}
	}
	// The plugin copy written for the session holds the server token in its
	// wrapper script, so it goes with the spool.
	if removed && m.cfg.LogDir != "" {
		if err := os.RemoveAll(filepath.Join(m.cfg.LogDir, "plugin", sessionID)); err != nil {
			slog.Warn("remove agent session plugin copy", "session", sessionID, "err", err)
		}
	}
	// The attached images share the spool's lifetime: they only matter while
	// the conversation can still be shown or resumed.
	if removed && m.cfg.Images != nil {
		if err := m.cfg.Images.RemoveSession(sessionID); err != nil {
			slog.Warn("remove agent session images", "session", sessionID, "err", err)
		}
	}
	return nil
}

// filesExpired reports whether the session's files may go. orphan means the
// store no longer has the session, so only the files' own age can decide.
// The caller holds m.mu.
func (m *Manager) filesExpired(ctx context.Context, sessionID string, cutoff time.Time) (orphan, expired bool, err error) {
	a, err := m.st.GetAgentSession(ctx, sessionID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return true, true, nil
	case err != nil:
		return false, false, err
	case a.Kind == model.AgentKindChat:
		return false, chatFilesExpired(a, cutoff), nil
	}
	return false, a.State == model.AgentFinished && a.FinishedAt != nil && a.FinishedAt.Before(cutoff), nil
}

// removeOldImages removes the image directories that outlived their session's
// retention. removeSessionFiles only reaches a directory when it also removes
// a spool file, so images uploaded after the spool was gone are handled here.
func (m *Manager) removeOldImages(ctx context.Context, cutoff time.Time) error {
	if m.cfg.Images == nil {
		return nil
	}
	ids, err := m.cfg.Images.Sessions()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := m.removeSessionImages(ctx, id, cutoff); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) removeSessionImages(ctx context.Context, sessionID string, cutoff time.Time) error {
	// Same lock as removeSessionFiles, for the same resume race.
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, busy := m.resuming[sessionID]; busy {
		return nil
	}
	orphan, expired, err := m.filesExpired(ctx, sessionID, cutoff)
	if err != nil || !expired {
		return err
	}
	if orphan {
		files, err := m.cfg.Images.List(sessionID)
		if err != nil {
			return err
		}
		for _, f := range files {
			if !f.ModTime.Before(cutoff) {
				return nil
			}
		}
	}
	if err := m.cfg.Images.RemoveSession(sessionID); err != nil {
		slog.Warn("remove agent session images", "session", sessionID, "err", err)
	}
	return nil
}

// RunFileCleaner runs RemoveOldFiles once now and then every interval until
// ctx ends.
func (m *Manager) RunFileCleaner(ctx context.Context, every time.Duration) {
	clean := func() {
		if err := m.RemoveOldFiles(ctx); err != nil && ctx.Err() == nil {
			slog.Error("remove old agent session files", "err", err)
		}
		m.removePendingImages(pendingImageGrace)
	}
	clean()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			clean()
		}
	}
}

// ErrMergeFailed means gh could not merge a pull request. Pull requests
// merged before it stay merged; FinishError lists them.
var ErrMergeFailed = errors.New("merging the pull request failed")

// FinishError is a Finish that failed after merging some pull requests, so
// the caller can tell the owner which ones are already merged.
type FinishError struct {
	Err    error
	Merged []string
}

func (e *FinishError) Error() string { return e.Err.Error() }
func (e *FinishError) Unwrap() error { return e.Err }

func mergedNote(merged []string) string {
	if len(merged) == 0 {
		return ""
	}
	return " (already merged: " + strings.Join(merged, ", ") + ")"
}

// PreviewURL returns the URL of the running preview of the worktree, or nil.
func (m *Manager) PreviewURL(worktree string) *string {
	reg := m.cfg.Previews
	if reg.Root == "" {
		reg = preview.DefaultRegistry()
	}
	entries, err := reg.List()
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if e.Worktree == worktree && e.Running() {
			u := preview.PublicURL(reg, e)
			return &u
		}
	}
	return nil
}

// Changes lists the files that differ from the session's base. A session
// whose worktree is gone has none.
func (m *Manager) Changes(ctx context.Context, sessionID string) ([]Change, error) {
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if a.Kind == model.AgentKindChat {
		return nil, fmt.Errorf("%w: agent session %s is a chat, it has no worktree", store.ErrInvalid, sessionID)
	}
	if fi, err := os.Stat(a.WorktreePath); a.State == model.AgentFinished || err != nil || !fi.IsDir() {
		return []Change{}, nil
	}
	return m.cfg.Worktrees.Changes(ctx, a.WorktreePath, a.BaseCommit)
}

func (m *Manager) github() GitHub {
	if m.cfg.GitHub == nil {
		return UnavailableGitHub{Err: errors.New("gh is not available")}
	}
	return m.cfg.GitHub
}

// sessionPRs returns the task's pull requests that belong to the session:
// recorded with its ID or on its branch (design 4.10).
func sessionPRs(d *model.TaskDetail, a model.AgentSession) []model.PullRequest {
	var out []model.PullRequest
	for _, pr := range d.PullRequests {
		if belongsTo(pr, a) {
			out = append(out, pr)
		}
	}
	return out
}

func belongsTo(pr model.PullRequest, a model.AgentSession) bool {
	return pr.AgentID == a.ID || (a.Branch != "" && pr.Branch == a.Branch)
}

// FinishCandidates returns the task's pull requests that are open on GitHub
// and belong to any of its sessions, with their check state (design 4.10).
// A pull request GitHub does not know is left out; one gh could not check is
// listed as not mergeable with the error as its reason.
func (m *Manager) FinishCandidates(ctx context.Context, id model.DisplayID) ([]PRStatus, error) {
	d, err := m.st.GetTask(ctx, id)
	if err != nil {
		return nil, err
	}
	return m.candidates(ctx, d)
}

func (m *Manager) candidates(ctx context.Context, d *model.TaskDetail) ([]PRStatus, error) {
	repo, err := m.localRepo(ctx, d)
	if err != nil {
		return nil, err
	}
	proj, err := m.st.GetProject(ctx, d.Prefix)
	if err != nil {
		return nil, err
	}
	patterns := model.EffectiveInstructionPaths(proj.InstructionPaths)
	if repo != "" {
		return m.withAutoMergeFailure(ctx, d, m.branchCandidates(ctx, d, repo, proj.AutoMerge, patterns)), nil
	}
	// Only the auto-merge gates use the prerequisite here: pull requests have
	// never been held back by it.
	var first string
	if autoMergeOn(proj.AutoMerge) {
		first = m.unmergedPrerequisite(ctx, d)
	}
	out := []PRStatus{}
	// In the order the PRs were recorded, whichever session found them.
	for _, pr := range d.PullRequests {
		if !slices.ContainsFunc(d.AgentSessions, func(a model.AgentSession) bool { return belongsTo(pr, a) }) {
			continue
		}
		s, err := m.github().View(ctx, pr.URL)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			// One pull request gh cannot check must not block finishing:
			// it is listed as not mergeable and the rest stay usable.
			u := uncheckedPR(pr.URL, err)
			u.AutoMerge = evaluateAutoMerge(autoMergeInput{mode: proj.AutoMerge, filesErr: err, mergeReason: u.Reason})
			out = append(out, u)
			continue
		}
		if s.State == "OPEN" {
			s.InstructionFiles = []string{}
			mergeReason := s.Reason
			lister, canList := m.github().(PRFiles)
			var files []string
			filesErr := errFilesUnknown
			if canList && (s.Mergeable || autoMergeOn(proj.AutoMerge)) {
				files, filesErr = lister.Files(ctx, pr.URL)
			}
			if canList && s.Mergeable {
				if filesErr != nil {
					// Not knowing what the pull request changes must not let it through.
					s.Reason, s.Mergeable = "Could not check: "+firstLine(filesErr), false
				}
				s.InstructionFiles = model.MatchInstructionPaths(patterns, files)
			}
			size := s.Size
			var check *model.BranchCheck
			if b, ok := prBranch(d, pr); ok {
				check = checkFor(b, s.HeadSHA)
			}
			s.AutoMerge = evaluateAutoMerge(autoMergeInput{mode: proj.AutoMerge, files: files, filesErr: filesErr,
				patterns: patterns, prerequisite: first, mergeReason: mergeReason,
				size: func() (model.DiffSize, error) { return size, nil }, check: check,
				verdict: verdictFor(d, s.HeadSHA), checkSource: proj.AutoMergeCheckSource, ci: s.Checks,
				author: &prAuthor{login: s.Author, owner: s.Owner}})
			out = append(out, s)
		}
	}
	return m.withAutoMergeFailure(ctx, d, out), nil
}

// firstLine is the first line of err, cut to maxCheckErr runes.
func firstLine(err error) string {
	msg, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	if r := []rune(msg); len(r) > maxCheckErr {
		msg = string(r[:maxCheckErr]) + "..."
	}
	return msg
}

// MergeOption changes how a finish or merge request is checked.
type MergeOption func(*mergeOpts)

type mergeOpts struct{ confirmInstructions bool }

// ConfirmInstructionChanges says the owner saw which instruction files a
// candidate changes and accepts merging it.
func ConfirmInstructionChanges() MergeOption {
	return func(o *mergeOpts) { o.confirmInstructions = true }
}

func newMergeOpts(opts []MergeOption) mergeOpts {
	var o mergeOpts
	for _, f := range opts {
		f(&o)
	}
	return o
}

// maxCheckErr bounds the gh error quoted in a PRStatus reason.
const maxCheckErr = 200

// uncheckedPR is a pull request whose status gh could not report.
func uncheckedPR(url string, err error) PRStatus {
	msg, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	if r := []rune(msg); len(r) > maxCheckErr {
		msg = string(r[:maxCheckErr]) + "..."
	}
	s := PRStatus{URL: url, Reason: "Could not check: " + msg, InstructionFiles: []string{}}
	if i := strings.LastIndex(url, "/pull/"); i >= 0 {
		s.Number, _ = strconv.ParseInt(strings.TrimSuffix(url[i+len("/pull/"):], "/"), 10, 64)
	}
	return s
}

// FinishResult is what a finish job did.
type FinishResult struct {
	Task          *model.TaskDetail `json:"task"`
	Merged        []string          `json:"merged"`
	KeptWorktrees []string          `json:"kept_worktrees" doc:"Worktrees that were not removed, for example because they have uncommitted changes"`
}

// SetFinishHook sets the function the finish goroutine calls after its job row
// is completed, whether the job succeeded or failed.
func (m *Manager) SetFinishHook(fn func(job model.AgentJob)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.finishHook = fn
}

// StartFinish checks the request, takes the task lock, records a running job
// and runs the rest in a goroutine (design 4.10): it merges the selected pull
// requests, moves the task to the status, stops the hosts of its unfinished
// sessions, removes their worktrees and finishes them. It returns the running
// job. A pull request that is not one of the FinishCandidates, or cannot be
// merged, is store.ErrInvalid, except one that is already merged: a retry after
// a partial failure counts it as merged and skips it. The errors before the job
// exists are store.ErrNotFound, store.ErrInvalid and store.ErrConflict. A
// failure afterwards is recorded on the job and as a comment on the task.
func (m *Manager) StartFinish(ctx context.Context, actor string, id model.DisplayID, merge []string, status, method string, opts ...MergeOption) (*model.AgentJob, error) {
	d, toMerge, merged, unlock, err := m.prepareFinish(ctx, id, merge, status, opts...)
	if err != nil {
		return nil, err
	}
	// Checked before the job exists, like the merge URLs: a merge cannot be undone.
	if method, err = m.mergeMethod(ctx, d, method); err != nil {
		unlock()
		return nil, err
	}
	// The request may end any moment after this returns, and a merge cannot be
	// undone, so the job must not depend on its context.
	bg := context.WithoutCancel(ctx)
	job, err := m.st.CreateAgentJob(bg, actor, id, model.AgentJobFinish, merge, status)
	if err != nil {
		unlock()
		return nil, err
	}
	go func() {
		defer unlock()
		// runFinishRecovered covers the merge steps. This covers the rest of the
		// job (recording, notifying), where a panic would still end the server.
		defer func() {
			if r := recover(); r != nil {
				slog.Error("finish job panicked after the merge steps", "job", job.ID, "panic", r, "stack", string(debug.Stack()))
			}
		}()
		_, _ = m.runFinishJob(bg, actor, id, d, toMerge, merged, status, method, job)
	}()
	return job, nil
}

// runFinishJob runs the finish and completes job with its outcome, which it
// also returns.
func (m *Manager) runFinishJob(ctx context.Context, actor string, id model.DisplayID, d *model.TaskDetail, toMerge, merged []string, status, method string, job *model.AgentJob) (*FinishResult, error) {
	res, err := m.runFinishRecovered(ctx, actor, id, d, toMerge, merged, status, method)
	var done []string
	var kept []string
	var jobErr string
	if err != nil {
		jobErr = err.Error()
		var fe *FinishError
		if errors.As(err, &fe) {
			done = fe.Merged
		}
		if _, cerr := m.st.AddComment(ctx, actor, id, model.CreateCommentInput{Body: "Finish failed: " + jobErr}); cerr != nil {
			slog.Error("record finish failure", "task", d.DisplayID, "err", cerr)
		}
	} else {
		done, kept = res.Merged, res.KeptWorktrees
	}
	completed, cerr := m.st.CompleteAgentJob(ctx, job.ID, done, kept, jobErr)
	if cerr != nil {
		slog.Error("complete agent job", "job", job.ID, "task", d.DisplayID, "err", cerr)
		// Left running, the row would disable Merge and finish and keep the UI
		// polling until a restart. Record a failure for this job instead, with
		// what was merged, so the owner sees it and can retry.
		reason := "could not record the result: " + cerr.Error()
		if jobErr != "" {
			reason = jobErr + "; " + reason
		}
		completed, cerr = m.st.CompleteAgentJob(ctx, job.ID, done, kept, reason)
		if cerr != nil {
			slog.Error("fail agent job", "job", job.ID, "task", d.DisplayID, "err", cerr)
			return res, err
		}
	}
	// Only a failure pushes: the owner starts a finish by hand and sees it
	// succeed, but may have closed the tab by the time it fails.
	if completed.State == model.AgentJobFailed {
		m.st.NotifyAgent(model.AgentAttention{SessionID: job.ID, DisplayID: d.DisplayID, ProjectPrefix: id.Prefix, Title: d.Title, Badge: "finish_failed", Reason: completed.Error})
	}
	m.mu.Lock()
	hook := m.finishHook
	m.mu.Unlock()
	if hook != nil {
		hook(*completed)
	}
	return res, err
}

// runFinishRecovered is runFinish with a panic turned into an error. The job
// runs in its own goroutine, where net/http's recovery does not reach, so an
// unrecovered panic would take the whole server down.
func (m *Manager) runFinishRecovered(ctx context.Context, actor string, id model.DisplayID, d *model.TaskDetail, toMerge, merged []string, status, method string) (res *FinishResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("finish job panicked", "task", d.DisplayID, "panic", r, "stack", string(debug.Stack()))
			res, err = nil, fmt.Errorf("finish panicked: %v", r)
		}
	}()
	return m.runFinish(ctx, actor, id, d, toMerge, merged, status, method)
}

// mergeMethod is the method to merge the task's pull requests with: the one
// the request names, else the project's, else the server-wide one (design:
// merge method). An unknown requested method is store.ErrInvalid.
func (m *Manager) mergeMethod(ctx context.Context, d *model.TaskDetail, requested string) (string, error) {
	if requested != "" {
		if !model.ValidMergeMethod(requested) {
			return "", fmt.Errorf("%w: merge_method %q must be merge, squash or rebase", store.ErrInvalid, requested)
		}
		return requested, nil
	}
	return m.st.EffectiveMergeMethod(ctx, d.ProjectID)
}

// prepareFinish is the checking part of Finish: everything up to and including
// validating the merge URLs. On success the caller holds the task lock and
// must call unlock.
func (m *Manager) prepareFinish(ctx context.Context, id model.DisplayID, merge []string, status string, opts ...MergeOption) (d *model.TaskDetail, toMerge, merged []string, unlock func(), err error) {
	d, err = m.st.GetTask(ctx, id)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	// Checked before any merge, which cannot be undone.
	if status != "" {
		statuses, err := m.st.ListStatuses(ctx, d.Prefix)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		if !slices.ContainsFunc(statuses, func(s model.Status) bool { return s.Name == status }) {
			return nil, nil, nil, nil, fmt.Errorf("%w: unknown status %q", store.ErrInvalid, status)
		}
	}
	unlock, ok := m.lockStart(d.ID)
	if !ok {
		return nil, nil, nil, nil, fmt.Errorf("%w: an agent session is being started or finished on %s", store.ErrConflict, d.DisplayID)
	}
	// Nothing to merge and no session to tidy up: finishing would only move the
	// task to Done and write a comment. Same rule as Merge with an empty list.
	if len(merge) == 0 && !slices.ContainsFunc(d.AgentSessions, func(a model.AgentSession) bool { return a.State != model.AgentFinished }) {
		unlock()
		return nil, nil, nil, nil, fmt.Errorf("%w: nothing to finish: no unfinished agent session on %s and nothing to merge", store.ErrInvalid, d.DisplayID)
	}
	toMerge, merged, err = m.checkMergeList(ctx, d, merge, opts...)
	if err != nil {
		unlock()
		return nil, nil, nil, nil, err
	}
	if err := m.checkNoOpenLeft(ctx, d, toMerge); err != nil {
		unlock()
		return nil, nil, nil, nil, err
	}
	return d, toMerge, merged, unlock, nil
}

// checkNoOpenLeft rejects a finish that would leave a session pull request
// open on GitHub: its work would be orphaned once the worktree is gone. Only a
// pull request gh confirmed OPEN counts, so one gh could not check does not
// block finishing (design 4.10). It reads GitHub again instead of trusting the
// state saved on the task, which lags behind the watcher.
func (m *Manager) checkNoOpenLeft(ctx context.Context, d *model.TaskDetail, toMerge []string) error {
	cands, err := m.candidates(ctx, d)
	if err != nil {
		return err
	}
	var left []string
	for _, c := range cands {
		if c.State == "OPEN" && !slices.Contains(toMerge, c.URL) {
			left = append(left, c.URL)
		}
	}
	if len(left) > 0 {
		return fmt.Errorf("%w: merge or close the open pull request(s) first: %s", store.ErrInvalid, strings.Join(left, ", "))
	}
	return nil
}

// checkMergeList checks that every URL in merge is a mergeable finish
// candidate, or a session pull request merged already (a retry after a partial
// merge). It returns the URLs still to merge and the ones merged already,
// shared by finish and merge only.
func (m *Manager) checkMergeList(ctx context.Context, d *model.TaskDetail, merge []string, opts ...MergeOption) (toMerge, merged []string, err error) {
	if len(merge) == 0 {
		return nil, nil, nil
	}
	o := newMergeOpts(opts)
	cands, err := m.candidates(ctx, d)
	if err != nil {
		return nil, nil, err
	}
	for _, u := range merge {
		if slices.Contains(toMerge, u) || slices.Contains(merged, u) {
			continue
		}
		i := slices.IndexFunc(cands, func(c PRStatus) bool { return c.URL == u })
		if i < 0 {
			// A retry after a partial merge lists PRs that are merged now.
			if m.isMergedSessionPR(ctx, d, u) {
				merged = append(merged, u)
				continue
			}
			return nil, nil, fmt.Errorf("%w: %s is not an open pull request of this task's agent sessions", store.ErrInvalid, u)
		}
		if !cands[i].Mergeable {
			return nil, nil, fmt.Errorf("%w: %s cannot be merged: %s", store.ErrInvalid, u, cands[i].Reason)
		}
		// Checked before any merge, which cannot be undone.
		if files := cands[i].InstructionFiles; len(files) > 0 && !o.confirmInstructions {
			return nil, nil, fmt.Errorf("%w: %s changes files that alter what agents are told or allowed to do (%s); confirm_instruction_changes is required", store.ErrInvalid, u, strings.Join(files, ", "))
		}
		toMerge = append(toMerge, u)
	}
	return toMerge, merged, nil
}

// mergeLoop merges toMerge in order after the already merged ones, then
// restarts the sibling watches. stopped starts the comment that names the pull
// requests merged before a failure. It returns a non-nil slice, and a
// *FinishError carrying the merged URLs when a merge fails.
func (m *Manager) mergeLoop(bg context.Context, actor string, id model.DisplayID, d *model.TaskDetail, toMerge, merged []string, stopped, method string) ([]string, error) {
	mergedNow := 0
	for _, u := range toMerge {
		var err error
		if strings.HasPrefix(u, BranchURLPrefix) {
			err = m.mergeBranch(bg, d, u)
		} else {
			err = m.mergePR(bg, u, method)
		}
		if err != nil {
			if mergedNow > 0 {
				note := fmt.Sprintf("%s: merged %s, then merging %s failed.", stopped, strings.Join(merged, ", "), u)
				if _, cerr := m.st.AddComment(bg, actor, id, model.CreateCommentInput{Body: note}); cerr != nil {
					slog.Error("record partial merge", "task", d.DisplayID, "merged", merged, "err", cerr)
				}
			}
			m.restartSiblingWatches(bg, d, merged)
			// An empty list, not nil, so the API never answers "merged": null.
			if merged == nil {
				merged = []string{}
			}
			return nil, &FinishError{Err: fmt.Errorf("%w: %s: %v%s", ErrMergeFailed, u, err, mergedNote(merged)), Merged: merged}
		}
		merged = append(merged, u)
		mergedNow++
	}
	m.restartSiblingWatches(bg, d, merged)
	if merged == nil {
		merged = []string{}
	}
	return merged, nil
}

// runFinish is the running part of Finish: merges, status, hosts and
// worktrees, and the comment.
func (m *Manager) runFinish(ctx context.Context, actor string, id model.DisplayID, d *model.TaskDetail, toMerge, merged []string, status, method string) (*FinishResult, error) {
	// From the first merge on, a client leaving must not stop the cleanup.
	bg := context.WithoutCancel(ctx)
	merged, err := m.mergeLoop(bg, actor, id, d, toMerge, merged, "Finishing with agent sessions stopped", method)
	if err != nil {
		return nil, err
	}

	kept := []string{}
	for _, a := range d.AgentSessions {
		if a.State == model.AgentFinished {
			continue
		}
		if m.finishSession(bg, id, d, a, merged) {
			continue
		}
		if a.WorktreePath != "" {
			kept = append(kept, a.WorktreePath)
		}
	}

	comment := "Finished with agent sessions without merging."
	if len(merged) > 0 {
		comment = "Finished with agent sessions: merged " + strings.Join(merged, ", ") + "."
	}
	// Same wording as close cleanup: the Job history popover is the only other
	// place that lists these, and it is easy to miss.
	if len(kept) > 0 {
		comment += " Worktrees kept (uncommitted changes, or the agent did not stop): `" + strings.Join(kept, "`, `") + "`."
	}
	t, err := m.st.RecordAgentFinish(bg, actor, id, comment, status)
	if err != nil {
		slog.Error("record agent finish", "task", d.DisplayID, "merged", merged, "err", err)
		if len(merged) > 0 {
			return nil, &FinishError{Err: fmt.Errorf("%w%s", err, mergedNote(merged)), Merged: merged}
		}
		return nil, err
	}
	for _, a := range d.AgentSessions {
		m.Notify(a.ID)
	}
	if len(kept) > 0 {
		// An exception to "a finish that succeeds does not push": the owner sees
		// the toast only if the tab is still open, and a kept worktree needs
		// cleaning up by hand.
		m.st.NotifyAgent(model.AgentAttention{
			SessionID: d.AgentSessions[len(d.AgentSessions)-1].ID, DisplayID: d.DisplayID, ProjectPrefix: id.Prefix,
			Title: d.Title, Badge: "worktree_kept", Reason: strings.Join(kept, ", "),
		})
	}
	return &FinishResult{Task: t, Merged: merged, KeptWorktrees: kept}, nil
}

// MergeResult is what Merge did.
type MergeResult struct {
	Task   *model.TaskDetail `json:"task"`
	Merged []string          `json:"merged"`
}

// Merge merges the selected pull requests of the task's agent sessions and
// nothing else: sessions, worktrees and the task status stay as they are, so
// the owner can deploy and check before finishing (design: merge only). The
// rules for the URLs and for failures are Finish's, and an empty list is
// store.ErrInvalid because there is nothing else to do.
func (m *Manager) Merge(ctx context.Context, actor string, id model.DisplayID, merge []string, method string, opts ...MergeOption) (*MergeResult, error) {
	if len(merge) == 0 {
		return nil, fmt.Errorf("%w: merge must list at least one pull request", store.ErrInvalid)
	}
	d, err := m.st.GetTask(ctx, id)
	if err != nil {
		return nil, err
	}
	unlock, ok := m.lockStart(d.ID)
	if !ok {
		return nil, fmt.Errorf("%w: an agent session is being started or finished on %s", store.ErrConflict, d.DisplayID)
	}
	defer unlock()

	toMerge, merged, err := m.checkMergeList(ctx, d, merge, opts...)
	if err != nil {
		return nil, err
	}
	if method, err = m.mergeMethod(ctx, d, method); err != nil {
		return nil, err
	}
	bg := context.WithoutCancel(ctx)
	merged, err = m.mergeLoop(bg, actor, id, d, toMerge, merged, "Merging pull requests from agent sessions stopped", method)
	if err != nil {
		return nil, err
	}
	// A retry whose pull requests were all merged already merged nothing now,
	// and the earlier call commented on them.
	if len(toMerge) > 0 {
		comment := "Merged " + strings.Join(merged, ", ") + " from agent sessions."
		if _, err := m.st.AddComment(bg, actor, id, model.CreateCommentInput{Body: comment}); err != nil {
			slog.Error("record merge", "task", d.DisplayID, "merged", merged, "err", err)
			return nil, &FinishError{Err: fmt.Errorf("%w%s", err, mergedNote(merged)), Merged: merged}
		}
	}
	t, err := m.st.GetTask(bg, id)
	if err != nil {
		return nil, &FinishError{Err: fmt.Errorf("%w%s", err, mergedNote(merged)), Merged: merged}
	}
	return &MergeResult{Task: t, Merged: merged}, nil
}

// restartSiblingWatches restarts the watch of the other agent pull requests
// in the project after merges: the base branch moved, and GitHub recomputes
// their mergeability only some time later.
func (m *Manager) restartSiblingWatches(ctx context.Context, d *model.TaskDetail, merged []string) {
	for _, u := range merged {
		i := slices.IndexFunc(d.PullRequests, func(p model.PullRequest) bool { return p.URL == u })
		if i < 0 {
			continue
		}
		if err := m.st.RestartSiblingPullRequestWatches(ctx, d.ID, d.PullRequests[i].ID); err != nil {
			slog.Error("restart sibling pull request watches", "task", d.DisplayID, "url", u, "err", err)
		}
	}
}

// isMergedSessionPR reports whether u is a PR of one of the task's sessions
// that GitHub says is merged.
func (m *Manager) isMergedSessionPR(ctx context.Context, d *model.TaskDetail, u string) bool {
	if repo, err := m.localRepo(ctx, d); err == nil && repo != "" {
		b, ok := sessionBranch(d, strings.TrimPrefix(u, BranchURLPrefix))
		return ok && strings.HasPrefix(u, BranchURLPrefix) && branchIsMerged(b)
	}
	for _, pr := range d.PullRequests {
		if pr.URL != u || !slices.ContainsFunc(d.AgentSessions, func(a model.AgentSession) bool { return belongsTo(pr, a) }) {
			continue
		}
		s, err := m.github().View(ctx, u)
		return err == nil && s.State == "MERGED"
	}
	return false
}

// finishSession stops the session's host and removes its worktree. It reports
// false when the worktree stays.
func (m *Manager) finishSession(ctx context.Context, id model.DisplayID, d *model.TaskDetail, a model.AgentSession, mergedNow []string) bool {
	if !m.stopAndWait(ctx, a) {
		// A live writer may still be in the tree.
		slog.Warn("agent host did not exit at finish", "session", a.ID)
		return false
	}
	repo, err := m.st.AgentSessionRepo(ctx, a.ID)
	if err != nil || repo == "" {
		slog.Warn("find repository of agent session", "session", a.ID, "err", err)
		return false
	}
	if err := m.checkRepoPath(repo); err != nil {
		slog.Warn("refuse worktree removal", "session", a.ID, "err", err)
		return false
	}
	m.recordBranchTip(ctx, id, a)
	if m.branchMergedLocally(d, a, mergedNow) {
		// Commits made after the merge must survive the removal.
		var main string
		if main, err = (gitstate.Git{}).MainBranch(ctx, repo); err == nil {
			err = m.cfg.Worktrees.RemoveMerged(ctx, repo, a.WorktreePath, a.Branch, main)
		}
	} else {
		if head, merged := m.prMerged(ctx, d, a, mergedNow); merged {
			// Commits that never reached the pull request must survive.
			err = m.cfg.Worktrees.RemovePRMerged(ctx, repo, a.WorktreePath, a.Branch, head)
		} else {
			err = m.cfg.Worktrees.Remove(ctx, repo, a.WorktreePath, a.Branch, false)
		}
	}
	switch {
	case err == nil:
		return true
	case errors.Is(err, ErrWorktreeDirty):
		slog.Warn("worktree of agent session kept", "session", a.ID, "path", a.WorktreePath, "err", err)
	default:
		slog.Warn("remove worktree of agent session", "session", a.ID, "path", a.WorktreePath, "err", err)
	}
	return false
}

// recordBranchTip records the session's branch with its current tip. Removing
// the worktree may delete the branch, and the tip is then the only way to tell
// later whether it was merged. A failure only logs: finishing goes on.
func (m *Manager) recordBranchTip(ctx context.Context, id model.DisplayID, a model.AgentSession) {
	if a.Branch == "" {
		return
	}
	// The worktree is gone for a session whose directory was removed by hand.
	if !exists(a.WorktreePath) {
		return
	}
	out, err := m.cfg.Worktrees.git(ctx, a.WorktreePath, "rev-parse", "refs/heads/"+a.Branch)
	if err != nil {
		slog.Warn("read tip of agent session branch", "session", a.ID, "branch", a.Branch, "err", err)
		return
	}
	in := model.RecordBranchInput{Branch: a.Branch, HeadSHA: strings.TrimSpace(out), AgentID: a.ID}
	if _, err := m.st.RecordBranch(ctx, a.Actor, id, in); err != nil {
		slog.Warn("record branch tip of agent session", "session", a.ID, "branch", a.Branch, "err", err)
	}
}

// stopAndWait tells the host of a live session to stop and waits up to
// StopGrace for it to exit. It reports false when the host may still run.
func (m *Manager) stopAndWait(ctx context.Context, a model.AgentSession) bool {
	live := false
	switch a.State {
	case model.AgentStarting, model.AgentRunning, model.AgentRequiresAction, model.AgentIdle:
		live = true
	}
	var wake <-chan struct{}
	if live {
		// Subscribed before the stop, so the host's exit cannot slip by.
		ch, unsub := m.Subscribe(a.ID)
		defer unsub()
		wake = ch
		m.Stop(a.ID)
	}
	m.mu.Lock()
	p, ok := m.procs[a.ID]
	m.mu.Unlock()
	switch {
	case ok && p.Done != nil:
		t := time.NewTimer(m.cfg.StopGrace)
		defer t.Stop()
		select {
		case <-p.Done:
		case <-t.C:
			return false
		}
	case live:
		// A host this server did not start (it ran before a restart) can only
		// be seen through the store: its host/exit event, or its silence.
		return m.waitHostGone(ctx, a.ID, wake)
	}
	return true
}

// hostPollEvery is how often waitHostGone looks at the session besides the
// wake-ups from stored events; staleness has no event of its own.
const hostPollEvery = 250 * time.Millisecond

// waitHostGone waits up to StopGrace for the session's host to count as gone
// (hostGone): its host/exit event was stored, or it fell silent past
// hostStaleAfter. It reports whether that happened.
func (m *Manager) waitHostGone(ctx context.Context, sessionID string, wake <-chan struct{}) bool {
	deadline := time.NewTimer(m.cfg.StopGrace)
	defer deadline.Stop()
	tick := time.NewTicker(hostPollEvery)
	defer tick.Stop()
	for {
		cur, err := m.st.GetAgentSession(ctx, sessionID)
		if err != nil {
			slog.Warn("read agent session at finish", "session", sessionID, "err", err)
			return false
		}
		if m.hostGone(cur, time.Now()) {
			return true
		}
		select {
		case <-wake:
		case <-tick.C:
		case <-deadline.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// branchMergedLocally reports whether the session's branch was merged by a
// local merge (recorded as merged, or merged by this finish).
func (m *Manager) branchMergedLocally(d *model.TaskDetail, a model.AgentSession, mergedNow []string) bool {
	for _, b := range d.Branches {
		if branchBelongs(b, a) && (branchIsMerged(b) || slices.Contains(mergedNow, BranchURLPrefix+b.Branch)) {
			return true
		}
	}
	return false
}

// prMerged reports whether one of the session's pull requests was merged now
// or already is on GitHub, which is the only time the local branch may go.
// A pull request GitHub cannot report counts as not merged. head is the merged
// pull request's head commit, empty when GitHub could not tell.
func (m *Manager) prMerged(ctx context.Context, d *model.TaskDetail, a model.AgentSession, mergedNow []string) (head string, merged bool) {
	for _, b := range d.Branches {
		if branchBelongs(b, a) && (branchIsMerged(b) || slices.Contains(mergedNow, BranchURLPrefix+b.Branch)) {
			return "", true
		}
	}
	for _, pr := range sessionPRs(d, a) {
		s, err := m.github().View(ctx, pr.URL)
		if err == nil && s.State == "MERGED" {
			return s.HeadSHA, true
		}
		if slices.Contains(mergedNow, pr.URL) {
			return "", true
		}
	}
	return "", false
}

// mapRepoDirs returns the repository directories of the projects that have a
// task in the map, other than the chat's own project, so the host can let the
// chat read them. Directories are not fetched or checked out, and a project
// whose repository is not a directory on the server is skipped without an
// error. The result is sorted so the argv is stable across resumes.
func (m *Manager) mapRepoDirs(ctx context.Context, own string, tasks []model.Task) []string {
	seen := map[string]bool{own: true}
	var dirs []string
	for _, t := range tasks {
		if seen[t.Prefix] {
			continue
		}
		seen[t.Prefix] = true
		p, err := m.st.GetProject(ctx, t.Prefix)
		if err != nil || p.RepoPath == nil {
			continue
		}
		if fi, err := os.Stat(*p.RepoPath); err == nil && fi.IsDir() && !slices.Contains(dirs, *p.RepoPath) {
			dirs = append(dirs, *p.RepoPath)
		}
	}
	slices.Sort(dirs)
	return dirs
}
