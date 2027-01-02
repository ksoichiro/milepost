package model

import (
	"encoding/json"
	"slices"
	"time"
)

// LocalRunnerID is the fixed ID and name of the runner that is the server's
// own machine.
const LocalRunnerID = "local"

// RunnerProtocol is the version of the runner API this build speaks. Raise it
// when a runner has to know something new to do its work, such as a job kind.
// 1 has the checks and probes, 2 adds the AI jobs, 3 adds the operations of
// agent sessions, 4 the files of a merge, 5 the files of a worktree, 6 terminals.
// CONTRIBUTING.md ("Compatibility with older runners") says which changes need
// it, and internal/compat finds breaks.
const RunnerProtocol = 6

// RunnerProtocolSupported reports whether the server gives jobs to a runner
// that speaks protocol p: its own number and the one before, so that the
// server can be updated first.
func RunnerProtocolSupported(p int) bool {
	return p >= 1 && (p == RunnerProtocol || p == RunnerProtocol-1)
}

// Runner job classes. Each has its own limit on a runner, so a long AI run
// does not hold up a merge.
const (
	RunnerClassAI  = "ai"
	RunnerClassOps = "ops"
)

// Default number of jobs a runner takes at a time per class.
const (
	DefaultRunnerMaxAI  = 2
	DefaultRunnerMaxOps = 4
)

// Runner job states.
const (
	RunnerJobWaiting   = "waiting"
	RunnerJobRunning   = "running"
	RunnerJobSucceeded = "succeeded"
	RunnerJobFailed    = "failed"
	RunnerJobCanceled  = "canceled"
)

// Kinds of runner jobs.
const (
	RunnerJobRepoCheck        = "repo.check"
	RunnerJobProbeVersions    = "probe.versions"
	RunnerJobProbeCodexModels = "probe.codex_models"
	RunnerJobProbeUsage       = "probe.usage"

	RunnerJobAIRefine     = "ai.refine"
	RunnerJobAIDifficulty = "ai.difficulty"
	RunnerJobAIBlanks     = "ai.blanks"
	RunnerJobAIModel      = "ai.model"
	RunnerJobAIAnalyze    = "ai.analyze"
	RunnerJobAIRelate     = "ai.relate"
	RunnerJobAITranslate  = "ai.translate"
	RunnerJobAIJudge      = "ai.judge"
	RunnerJobAISortRead   = "ai.sort_read"
	RunnerJobAISort       = "ai.sort"

	RunnerJobGitFetch          = "git.fetch"
	RunnerJobGitReadDir        = "git.read.dir"
	RunnerJobGitReadMain       = "git.read.main_branch"
	RunnerJobGitReadOrigin     = "git.read.origin"
	RunnerJobGitReadWorktree   = "git.read.worktree"
	RunnerJobGitReadWorktrees  = "git.read.worktrees"
	RunnerJobGitReadTip        = "git.read.branch_tip"
	RunnerJobGitReadChanges    = "git.read.changes"
	RunnerJobGitReadFileDiff   = "git.read.file_diff"
	RunnerJobGitReadFile       = "git.read.file"
	RunnerJobGitReadTree       = "git.read.worktree_files"
	RunnerJobGitReadReason     = "git.read.merge_reason"
	RunnerJobGitReadFiles      = "git.read.branch_files"
	RunnerJobGitReadDiffSize   = "git.read.diff_size"
	RunnerJobGitReadMergeFiles = "git.read.merged_files"
	RunnerJobGitReadMerges     = "git.read.branch_merges"
	RunnerJobGitReadStandings  = "git.read.standings"
	RunnerJobGitReadBranches   = "git.read.branches"
	RunnerJobGitReadBase       = "git.read.branch_base"
	RunnerJobGitReadGraph      = "git.read.graph"
	RunnerJobGitReadMerged     = "git.read.merged"
	RunnerJobGitReadMergedSHAs = "git.read.merged_shas"
	RunnerJobGitReadMainMerge  = "git.read.main_merge"
	RunnerJobGitReadCommit     = "git.read.merge_commit"
	RunnerJobGitReadCommitDate = "git.read.commit_date"
	RunnerJobGitMerge          = "git.merge"

	RunnerJobGHReadView        = "gh.read.view"
	RunnerJobGHReadCheck       = "gh.read.check"
	RunnerJobGHReadFiles       = "gh.read.files"
	RunnerJobGHReadMergeCommit = "gh.read.merge_commit"
	RunnerJobGHMerge           = "gh.merge"
	RunnerJobGHRerun           = "gh.rerun"

	RunnerJobCheckMerge = "check.merge"
	RunnerJobRepoCreate = "repo.create"
	RunnerJobDiskReport = "disk.report"

	RunnerJobWorktreeCreate = "worktree.create"
	RunnerJobWorktreeClean  = "worktree.clean"
	RunnerJobWorktreeRemove = "worktree.remove"

	RunnerJobSessionLaunch = "session.launch"
	RunnerJobSessionStop   = "session.stop"
	RunnerJobSessionHosts  = "session.hosts"
	// RunnerJobTerminalOpen starts the host of a terminal. It carries a directory,
	// never a command.
	RunnerJobTerminalOpen = "terminal.open"
)

// RunnerJobKind describes how the queue treats a kind of job.
type RunnerJobKind struct {
	Class string
	// Repeatable kinds only read, so a lost run is started again. The others
	// change something and are never run a second time on their own.
	Repeatable bool
	// Tool is the program the runner must have, empty for none beyond milepost.
	Tool string
	// NeedsPath means the job works in the project's checkout.
	NeedsPath bool
	// MinProtocol is the first protocol that has the kind, 0 for all.
	MinProtocol int
}

// RunnerJobKinds is the closed list of what a runner can be asked to do.
var RunnerJobKinds = map[string]RunnerJobKind{
	// repo.check carries the path to check and must run where git is missing,
	// to say so, hence no tool and no needed path.
	RunnerJobRepoCheck:        {Class: RunnerClassOps, Repeatable: true},
	RunnerJobProbeVersions:    {Class: RunnerClassOps, Repeatable: true},
	RunnerJobProbeCodexModels: {Class: RunnerClassOps, Repeatable: true, Tool: "codex"},
	// The tool of probe.usage is the backend it asks about.
	RunnerJobProbeUsage: {Class: RunnerClassOps, Repeatable: true},
	// The tool of an AI job is its backend. Refine reads the project's checkout.
	RunnerJobAIRefine:     {Class: RunnerClassAI, Repeatable: true, NeedsPath: true, MinProtocol: 2},
	RunnerJobAIDifficulty: {Class: RunnerClassAI, Repeatable: true, MinProtocol: 2},
	RunnerJobAIBlanks:     {Class: RunnerClassAI, Repeatable: true, MinProtocol: 2},
	RunnerJobAIModel:      {Class: RunnerClassAI, Repeatable: true, MinProtocol: 2},
	RunnerJobAIAnalyze:    {Class: RunnerClassAI, Repeatable: true, MinProtocol: 2},
	RunnerJobAIRelate:     {Class: RunnerClassAI, Repeatable: true, MinProtocol: 2},
	RunnerJobAITranslate:  {Class: RunnerClassAI, Repeatable: true, MinProtocol: 2},
	RunnerJobAIJudge:      {Class: RunnerClassAI, Repeatable: true, MinProtocol: 2},
	RunnerJobAISortRead:   {Class: RunnerClassAI, Repeatable: true, MinProtocol: 2},
	RunnerJobAISort:       {Class: RunnerClassAI, Repeatable: true, MinProtocol: 2},
	// The operations of agent sessions. They name their paths themselves, since
	// a session stays at the path it began with when the list changes. Only
	// worktree.create can take the path of the runner that claims it, for a
	// start that any runner of the project may take.
	RunnerJobGitFetch:          {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadDir:        {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadMain:       {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadOrigin:     {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadWorktree:   {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadWorktrees:  {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadTip:        {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadChanges:    {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadFileDiff:   {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadFile:       {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadTree:       {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 5},
	RunnerJobGitReadReason:     {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadFiles:      {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadDiffSize:   {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadMergeFiles: {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 4},
	RunnerJobGitReadMerges:     {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadStandings:  {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadBranches:   {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadBase:       {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadGraph:      {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadMerged:     {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadMergedSHAs: {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadMainMerge:  {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadCommit:     {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitReadCommitDate: {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobCheckMerge:        {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobDiskReport:        {Class: RunnerClassOps, Repeatable: true, Tool: "git", MinProtocol: 3},
	RunnerJobGitMerge:          {Class: RunnerClassOps, Tool: "git", MinProtocol: 3},
	RunnerJobRepoCreate:        {Class: RunnerClassOps, Tool: "git", MinProtocol: 3},
	RunnerJobWorktreeCreate:    {Class: RunnerClassOps, Tool: "git", NeedsPath: true, MinProtocol: 3},
	RunnerJobWorktreeClean:     {Class: RunnerClassOps, Tool: "git", MinProtocol: 3},
	RunnerJobWorktreeRemove:    {Class: RunnerClassOps, Tool: "git", MinProtocol: 3},
	RunnerJobGHReadView:        {Class: RunnerClassOps, Repeatable: true, Tool: "gh", MinProtocol: 3},
	RunnerJobGHReadCheck:       {Class: RunnerClassOps, Repeatable: true, Tool: "gh", MinProtocol: 3},
	RunnerJobGHReadFiles:       {Class: RunnerClassOps, Repeatable: true, Tool: "gh", MinProtocol: 3},
	RunnerJobGHReadMergeCommit: {Class: RunnerClassOps, Repeatable: true, Tool: "gh", MinProtocol: 3},
	RunnerJobGHMerge:           {Class: RunnerClassOps, Tool: "gh", MinProtocol: 3},
	RunnerJobGHRerun:           {Class: RunnerClassOps, Tool: "gh", MinProtocol: 3},
	// The tool of session.launch is the backend of the session.
	RunnerJobSessionLaunch: {Class: RunnerClassOps, MinProtocol: 3},
	RunnerJobSessionStop:   {Class: RunnerClassOps, MinProtocol: 3},
	RunnerJobSessionHosts:  {Class: RunnerClassOps, Repeatable: true, MinProtocol: 3},
	RunnerJobTerminalOpen:  {Class: RunnerClassOps, Repeatable: true, MinProtocol: 6},
}

// RunnerProbeKinds are the kinds the owner can start on a runner.
var RunnerProbeKinds = []string{RunnerJobProbeVersions, RunnerJobProbeCodexModels, RunnerJobProbeUsage}

// RunnerTool is what a runner says about one program. It never holds paths,
// environment variables, tokens or configuration.
type RunnerTool struct {
	Found   bool   `json:"found"`
	Version string `json:"version,omitempty" required:"false"`
	// SignedIn is nil when it does not apply (git) or could not be told.
	SignedIn *bool `json:"signed_in,omitempty" required:"false"`
}

// RunnerCapabilities is what a runner found on its machine, by tool name
// (claude, codex, git, gh).
type RunnerCapabilities struct {
	Tools map[string]RunnerTool `json:"tools,omitempty" required:"false"`
}

// Has reports whether the runner has the tool. An empty name is no demand.
func (c RunnerCapabilities) Has(tool string) bool { return tool == "" || c.Tools[tool].Found }

// RunnerPreview is a preview server on the runner's machine.
type RunnerPreview struct {
	Worktree string `json:"worktree"`
	URL      string `json:"url"`
}

// Runner statuses, computed when a runner is read.
const (
	RunnerNotConnected = "not_connected"
	RunnerOnline       = "online"
	RunnerOffline      = "offline"
	RunnerDisabled     = "disabled"
	RunnerRevoked      = "revoked"
	// RunnerNeedsUpdate speaks a protocol older than the server supports.
	RunnerNeedsUpdate = "needs_update"
	// RunnerServerOlder speaks a protocol newer than the server's.
	RunnerServerOlder = "server_older"
)

// Runner is a machine that runs work for the server.
type Runner struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	Status       string             `json:"status" enum:"not_connected,online,offline,disabled,revoked,needs_update,server_older"`
	Online       bool               `json:"online" doc:"Whether the last heartbeat is recent, whatever the status"`
	Enabled      bool               `json:"enabled"`
	Protocol     int                `json:"protocol"`
	Version      string             `json:"version"`
	OS           string             `json:"os"`
	Arch         string             `json:"arch"`
	Capabilities RunnerCapabilities `json:"capabilities"`
	Previews     []RunnerPreview    `json:"previews"`
	LastSeenAt   *time.Time         `json:"last_seen_at,omitempty" required:"false"`
	CreatedAt    time.Time          `json:"created_at"`
	RevokedAt    *time.Time         `json:"revoked_at,omitempty" required:"false"`
	// MaxSessions limits automatic starts only, the owner may go over it.
	MaxSessions     int           `json:"max_sessions" doc:"How many task sessions may work on it at once; 0 means no limit"`
	WorkingSessions int           `json:"working_sessions" doc:"Task sessions that are starting or running on it"`
	Load            *RunnerLoad   `json:"load,omitempty" required:"false" doc:"CPU and memory of the last heartbeat, while it is online"`
	Update          *RunnerUpdate `json:"update,omitempty" required:"false" doc:"The last report of a runner that can follow the server's version"`
	// Sessions are its live agent sessions. Only the list of runners has them.
	Sessions []RunnerSession `json:"sessions,omitempty" required:"false" doc:"Live agent sessions on it, in the list of runners only"`
}

// RunnerLoad is how busy a runner's machine is. What could not be read is left
// out.
type RunnerLoad struct {
	CPUPercent  *int  `json:"cpu_percent,omitempty" required:"false" minimum:"0" maximum:"100" doc:"Of all cores together"`
	MemoryUsed  int64 `json:"memory_used,omitempty" required:"false" minimum:"0" doc:"Bytes"`
	MemoryTotal int64 `json:"memory_total,omitempty" required:"false" minimum:"0" doc:"Bytes; 0 when the memory could not be read"`
}

// MaxRunnerSessions is the highest limit a runner can be given.
const MaxRunnerSessions = 100

// RunnerSlots is how many task sessions work on a runner and how many may.
type RunnerSlots struct {
	Name         string
	Working, Max int
}

// Full reports whether an automatic start has to wait.
func (r RunnerSlots) Full() bool { return r.Max > 0 && r.Working >= r.Max }

// RunnerSession is a live agent session on a runner.
type RunnerSession struct {
	SessionID     string     `json:"session_id"`
	Kind          AgentKind  `json:"kind" enum:"task,chat"`
	DisplayID     string     `json:"display_id" doc:"The task it works on or asks about; empty for a chat about no task"`
	ProjectPrefix string     `json:"project_prefix" doc:"Empty for a help chat"`
	Title         string     `json:"title"`
	State         AgentState `json:"state"`
}

// RunnerWait says what something waits for that a runner has to do.
type RunnerWait struct {
	Runner string `json:"runner" doc:"Name of the runner it waits for; empty when no runner could do it"`
	// Status is that runner's, online when it is only busy.
	Status string     `json:"status" enum:"not_connected,online,offline,disabled,revoked,needs_update,server_older,"`
	Reason string     `json:"reason" doc:"Why it cannot be done now, without a period; empty when the runner is online and takes it when it has room"`
	Since  *time.Time `json:"since,omitempty" required:"false" doc:"When the runner was last seen, while it is offline"`
}

// RunnerEnrollment is the one-time code that registers a runner. The code is
// shown once and stored only as a hash.
type RunnerEnrollment struct {
	Runner    Runner    `json:"runner"`
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
}

// CreateRunnerInput adds a runner.
type CreateRunnerInput struct {
	Name string `json:"name" doc:"Letters, digits, dot, dash and underscore, at most 40"`
}

// UpdateRunnerInput renames, enables, disables or limits a runner.
type UpdateRunnerInput struct {
	Name        *string `json:"name,omitempty" required:"false"`
	Enabled     *bool   `json:"enabled,omitempty" required:"false" doc:"False stops new work and keeps the registration"`
	MaxSessions *int    `json:"max_sessions,omitempty" required:"false" minimum:"0" maximum:"100" doc:"How many task sessions may work on it at once; 0 removes the limit"`
}

// RunnerProbeInput starts a probe on a runner.
type RunnerProbeInput struct {
	Kind    string `json:"kind" enum:"probe.versions,probe.codex_models,probe.usage"`
	Backend string `json:"backend,omitempty" required:"false" enum:"claude,codex" doc:"Whose usage probe.usage reads; claude when empty"`
}

// RunnerPathCheck is the result of repo.check.
type RunnerPathCheck struct {
	// Path is the checked path. The result says nothing about another one.
	Path       string    `json:"path"`
	OK         bool      `json:"ok"`
	Error      string    `json:"error,omitempty" required:"false"`
	OriginURL  string    `json:"origin_url,omitempty" required:"false"`
	MainBranch string    `json:"main_branch,omitempty" required:"false"`
	CheckedAt  time.Time `json:"checked_at"`
}

// ProjectRunner is an entry of a project's runner list.
type ProjectRunner struct {
	RunnerID string `json:"runner_id"`
	Name     string `json:"name"`
	Status   string `json:"status" enum:"not_connected,online,offline,disabled,revoked,needs_update,server_older"`
	// LastSeenAt is nil for a runner that has not connected yet.
	LastSeenAt *time.Time `json:"last_seen_at,omitempty" required:"false"`
	RepoPath   string     `json:"repo_path" doc:"The project's main checkout on that machine"`
	// Check is nil until the runner has checked the present path.
	Check *RunnerPathCheck `json:"check,omitempty" required:"false"`
}

// ProjectRunnerInput names a runner and the project's path on it.
type ProjectRunnerInput struct {
	Runner   string `json:"runner" doc:"Runner name"`
	RepoPath string `json:"repo_path,omitempty" required:"false" doc:"Absolute path on that machine; leave it out for local, which uses the project's repo_path"`
}

// RunnerRepoCheckPayload is the payload of repo.check.
type RunnerRepoCheckPayload struct {
	Path string `json:"path"`
}

// RunnerProbeUsagePayload is the payload of probe.usage.
type RunnerProbeUsagePayload struct {
	Backend string `json:"backend"`
}

// RunnerCodexModel is an entry of the probe.codex_models result.
type RunnerCodexModel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// RunnerCodexModels is the result of probe.codex_models.
type RunnerCodexModels struct {
	Models []RunnerCodexModel `json:"models"`
}

// RunnerJob is a row of the queue as the owner sees it.
type RunnerJob struct {
	ID              string     `json:"id"`
	Key             string     `json:"key"`
	Kind            string     `json:"kind"`
	Class           string     `json:"class" enum:"ai,ops"`
	Repeatable      bool       `json:"repeatable"`
	ProjectPrefix   string     `json:"project_prefix,omitempty" required:"false"`
	PinnedRunner    string     `json:"pinned_runner,omitempty" required:"false" doc:"Name of the only runner that may run it"`
	Runner          string     `json:"runner,omitempty" required:"false" doc:"Name of the runner that claimed it last"`
	RunnerID        string     `json:"-"`
	State           string     `json:"state" enum:"waiting,running,succeeded,failed,canceled"`
	Claims          int        `json:"claims"`
	Error           string     `json:"error,omitempty" required:"false"`
	CancelRequested bool       `json:"cancel_requested"`
	CreatedAt       time.Time  `json:"created_at"`
	ClaimedAt       *time.Time `json:"claimed_at,omitempty" required:"false"`
	FinishedAt      *time.Time `json:"finished_at,omitempty" required:"false"`
	// Lost is set while the job failed only because its runner went away: it
	// may have finished, and the runner can still say so.
	Lost bool `json:"-"`
	// DisplayID and SessionID are set in the list of jobs and for a single job.
	DisplayID string      `json:"display_id,omitempty" required:"false" doc:"The task the job is for, when it is for one"`
	SessionID string      `json:"session_id,omitempty" required:"false" doc:"The agent session the job is for, when it is for one"`
	Wait      *RunnerWait `json:"wait,omitempty" required:"false" doc:"What a waiting job waits for"`
	// Result is set only when a single job is read.
	Result json.RawMessage `json:"result,omitempty" required:"false"`
}

// Final reports whether the job has ended.
func (j RunnerJob) Final() bool { return j.State != RunnerJobWaiting && j.State != RunnerJobRunning }

// RunnerJobSpec is a job to put in the queue.
type RunnerJobSpec struct {
	// Key is the owner of the work and the step. Enqueueing a key that exists
	// returns the existing job.
	Key  string
	Kind string
	// Tool replaces the tool of the kind when set.
	Tool string
	// ProjectID is empty for work that belongs to no project, which uses the
	// default runner list.
	ProjectID string
	// PinnedRunnerID names the only runner that may run the job.
	PinnedRunnerID string
	Payload        any
}

// RunnerRegisterInput exchanges a one-time code for a runner token.
type RunnerRegisterInput struct {
	Code string `json:"code" minLength:"1" maxLength:"200"`
}

// RunnerRegistration is the answer to a registration. The token is shown once.
type RunnerRegistration struct {
	RunnerID string `json:"runner_id"`
	Name     string `json:"name"`
	Token    string `json:"token"`
}

// RunnerHeldJob is a job a runner holds, with the token of its claim.
type RunnerHeldJob struct {
	ID         string `json:"id"`
	ClaimToken string `json:"claim_token"`
}

// RunnerHeartbeat is what a runner reports at a fixed interval.
type RunnerHeartbeat struct {
	InstanceID string `json:"instance_id" minLength:"1" maxLength:"100"`
	// Starting is set on the first heartbeat of a process. It replaces the
	// instance before it, whose jobs are then lost at once.
	Starting     bool               `json:"starting,omitempty" required:"false"`
	Protocol     int                `json:"protocol"`
	Version      string             `json:"version" maxLength:"200"`
	OS           string             `json:"os" maxLength:"100"`
	Arch         string             `json:"arch" maxLength:"100"`
	Capabilities RunnerCapabilities `json:"capabilities"`
	Previews     []RunnerPreview    `json:"previews,omitempty" required:"false" maxItems:"200"`
	Jobs         []RunnerHeldJob    `json:"jobs,omitempty" required:"false" maxItems:"200"`
	// Sessions are the agent sessions whose host runs on the machine. Without
	// it the runner does not know, and no session is judged by the heartbeat.
	Sessions *[]string `json:"sessions,omitempty" required:"false" maxItems:"1000"`
	// Load may only be sent to a server whose reply had AcceptsLoad: an older
	// one refuses the whole heartbeat because of a field it does not know.
	Load *RunnerLoad `json:"load,omitempty" required:"false"`
	// Update may only be sent to a server whose reply had AcceptsUpdate, for the
	// same reason.
	Update *RunnerUpdate `json:"update,omitempty" required:"false"`
}

// States of a runner that follows the version of the server.
const (
	RunnerUpdateCurrent     = "current"
	RunnerUpdateDownloading = "downloading"
	RunnerUpdateWaiting     = "waiting_for_build"
	RunnerUpdateDraining    = "draining"
	RunnerUpdateRestarting  = "restarting"
	RunnerUpdateFailed      = "failed"
	RunnerUpdateOff         = "off"
)

// RunnerUpdate is what a runner says about following the server's version.
type RunnerUpdate struct {
	// State is not limited in the schema: a runner can be newer than the server,
	// and a refused heartbeat would make it look broken.
	State   string `json:"state" doc:"current, downloading, waiting_for_build, draining, restarting, failed or off"`
	Commit  string `json:"commit,omitempty" required:"false" doc:"The full commit the runner runs"`
	Message string `json:"message,omitempty" required:"false" doc:"Why the update failed, or why the runner does not follow the server"`
}

// TakesNoJobs reports whether the runner finishes its jobs and gets no new ones.
func (u *RunnerUpdate) TakesNoJobs() bool {
	return u != nil && (u.State == RunnerUpdateDraining || u.State == RunnerUpdateRestarting)
}

// RunnerHeartbeatReply tells a runner which of its jobs are no longer its own
// and the times it has to keep.
type RunnerHeartbeatReply struct {
	Lost     []string `json:"lost" doc:"Jobs of the request the runner does not hold any more"`
	Canceled []string `json:"canceled" doc:"Jobs of the request to stop"`
	// Supported is false when the server gives this runner no jobs because of
	// its protocol.
	Supported      bool  `json:"supported"`
	ServerProtocol int   `json:"server_protocol"`
	LeaseMS        int64 `json:"lease_ms" doc:"How long a job is held after a claim or heartbeat"`
	HeartbeatMS    int64 `json:"heartbeat_ms" doc:"How often to send a heartbeat"`
	// SessionFilesMS is 0 when the server does not say, and then no file is
	// removed.
	SessionFilesMS int64 `json:"session_files_ms,omitempty" required:"false" doc:"How long the files of an agent session that no longer runs stay on the runner"`
	AcceptsLoad    bool  `json:"accepts_load,omitempty" required:"false" doc:"Whether a heartbeat may carry load"`
	// ServerCommit is all a runner is told about an update. Where the build
	// comes from and which key signs it are in the runner's own binary, so a
	// server can at most move it to another signed build. Its name and meaning
	// must not change: a runner that is behind learns about its update here.
	ServerCommit  string `json:"server_commit,omitempty" required:"false" doc:"The full commit the server runs, empty when it is a local build"`
	AcceptsUpdate bool   `json:"accepts_update,omitempty" required:"false" doc:"Whether a heartbeat may carry update"`
	Retry         int    `json:"retry,omitempty" required:"false" doc:"Goes up each time the owner asks to try a failed update again"`
}

// RunnerClaimRequest asks for jobs of one class.
type RunnerClaimRequest struct {
	InstanceID string `json:"instance_id" minLength:"1" maxLength:"100"`
	Class      string `json:"class" enum:"ai,ops"`
	Slots      int    `json:"slots" minimum:"0" maximum:"100" doc:"Free slots; 0 only waits for cancellations"`
	// KnownCanceled keeps a canceled job that is still being stopped from
	// answering every request at once.
	KnownCanceled []string `json:"known_canceled,omitempty" required:"false" maxItems:"200"`
}

// RunnerClaimedJob is a job handed to a runner.
type RunnerClaimedJob struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Class      string `json:"class"`
	Repeatable bool   `json:"repeatable"`
	ClaimToken string `json:"claim_token"`
	// RepoPath is the project's checkout on this runner, empty without one.
	RepoPath string          `json:"repo_path,omitempty" required:"false"`
	Payload  json.RawMessage `json:"payload,omitempty" required:"false"`
}

// RunnerClaimReply is the answer to a claim.
type RunnerClaimReply struct {
	Jobs     []RunnerClaimedJob `json:"jobs"`
	Canceled []string           `json:"canceled" doc:"Jobs this runner holds that have to stop"`
}

// Outcomes a runner reports for a job.
const (
	RunnerOutcomeSuccess  = "success"
	RunnerOutcomeFailure  = "failure"
	RunnerOutcomeCanceled = "canceled"
	// RunnerOutcomeHandedBack means the job did not run to its end and changed
	// nothing, so another runner may take it.
	RunnerOutcomeHandedBack = "handed_back"
)

// RunnerJobReport is how a job ended on the runner.
type RunnerJobReport struct {
	ClaimToken string          `json:"claim_token" minLength:"1" maxLength:"200"`
	Outcome    string          `json:"outcome" enum:"success,failure,canceled,handed_back"`
	Result     json.RawMessage `json:"result,omitempty" required:"false"`
	Error      string          `json:"error,omitempty" required:"false"`
}

// RunnerJobLog is a piece of a job's run log.
type RunnerJobLog struct {
	ClaimToken string `json:"claim_token" minLength:"1" maxLength:"200"`
	Offset     int64  `json:"offset" minimum:"0" doc:"Where the data starts in the log, in bytes"`
	Data       []byte `json:"data" doc:"Base64"`
}

// RunnerJobLogSize is the size of a job's run log after an append.
type RunnerJobLogSize struct {
	Size int64 `json:"size"`
}

// RunnerJobStates lists the states a job filter accepts.
var RunnerJobStates = []string{RunnerJobWaiting, RunnerJobRunning, RunnerJobSucceeded, RunnerJobFailed, RunnerJobCanceled}

// ValidRunnerProbeKind reports whether kind can be started by the owner.
func ValidRunnerProbeKind(kind string) bool { return slices.Contains(RunnerProbeKinds, kind) }

// Steps of a RunnerCleanup: under which condition the worktree is removed.
const (
	// CleanupMerged removes the worktree and the branch, which was merged into
	// Target.
	CleanupMerged = "merged"
	// CleanupPRMerged removes the worktree and the branch, whose pull request
	// was merged at the commit Target.
	CleanupPRMerged = "pr_merged"
	// CleanupKeepBranch removes the worktree and leaves the branch.
	CleanupKeepBranch = "keep_branch"
	// CleanupForce removes the worktree and the branch, whatever they contain.
	CleanupForce = "force"
)

// RunnerCleanup is a worktree on a Remote Runner that is no longer needed and
// waits for its runner to be removed.
type RunnerCleanup struct {
	ID           string
	RunnerID     string
	ProjectID    string
	SessionID    string
	RepoPath     string
	WorktreePath string
	Branch       string
	Step         string
	Target       string
	Reason       string
}
