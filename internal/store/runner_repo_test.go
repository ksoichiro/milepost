package store

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// newRepoEnv has a project without a repository.
func newRepoEnv(t *testing.T) *runnerEnv {
	t.Helper()
	e := newRunnerEnv(t)
	e.noPath()
	return e
}

func (e *runnerEnv) defaults(names ...string) {
	e.Helper()
	_, err := e.s.SetDefaultRunners(e.ctx, "test", names)
	e.must(err)
}

func (e *runnerEnv) startRepo(cloneURL string) *model.RunnerJob {
	e.Helper()
	j, err := e.s.StartRunnerRepository(e.ctx, "alice", "RUN", cloneURL)
	e.must(err)
	return j
}

func (e *runnerEnv) reportPath(id string, j *model.RunnerClaimedJob, path string) {
	e.Helper()
	raw, err := json.Marshal(map[string]string{"output": path})
	e.must(err)
	e.must(e.s.ReportRunnerJob(e.ctx, id, j.ID, model.RunnerJobReport{ClaimToken: j.ClaimToken, Outcome: model.RunnerOutcomeSuccess, Result: raw}))
}

func (e *runnerEnv) project() *model.Project {
	e.Helper()
	p, err := e.s.GetProject(e.ctx, "RUN")
	e.must(err)
	return p
}

func (e *runnerEnv) creation() *model.RepoCreation {
	e.Helper()
	all, err := e.s.RepoCreations(e.ctx)
	e.must(err)
	return all["RUN"]
}

// wantNoRepository checks that a try left the project's settings alone.
func (e *runnerEnv) wantNoRepository() {
	e.Helper()
	p := e.project()
	list, err := e.s.ProjectRunners(e.ctx, "RUN")
	e.must(err)
	if p.RepoPath != nil || p.Integration != model.IntegrationPR || len(list) != 0 {
		e.Fatalf("project changed: %+v, runners %+v", p, list)
	}
}

func TestStartRunnerRepositoryOnThisServer(t *testing.T) {
	e := newRepoEnv(t)
	if j := e.startRepo(""); j != nil {
		t.Fatalf("no default runners: job %+v", j)
	}
	e.online("studio")
	e.defaults("local", "studio")
	if j := e.startRepo(""); j != nil {
		t.Fatalf("local comes first: job %+v", j)
	}
	e.t = e.t.Add(time.Hour)
	e.defaults("studio", "local")
	if j := e.startRepo(""); j != nil {
		t.Fatalf("studio is offline: job %+v", j)
	}
	e.defaults("studio")
	e.list("local")
	if j := e.startRepo(""); j != nil {
		t.Fatalf("the project lists local: job %+v", j)
	}
}

func TestStartRunnerRepositoryRefusals(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.online("studio")
	e.defaults("studio")
	_, err := e.s.StartRunnerRepository(e.ctx, "alice", "NOPE", "")
	e.wantErr(err, ErrNotFound, "")
	_, err = e.s.StartRunnerRepository(e.ctx, "alice", "RUN", "")
	e.wantErr(err, ErrConflict, "already has a repository at "+e.repo)

	e.noPath()
	e.list("studio=/work/run")
	_, err = e.s.StartRunnerRepository(e.ctx, "alice", "RUN", "")
	e.wantErr(err, ErrConflict, "already has a repository at studio: /work/run")
	_, err = e.s.SetProjectRepository(e.ctx, "alice", "RUN", t.TempDir(), "")
	e.wantErr(err, ErrConflict, "already has a repository at studio: /work/run")

	e.list()
	e.dropJobs()
	poor := e.add("poor")
	e.beatWith(poor, model.RunnerHeartbeat{Capabilities: model.RunnerCapabilities{Tools: map[string]model.RunnerTool{"claude": {Found: true}}}})
	e.defaults("poor")
	_, err = e.s.StartRunnerRepository(e.ctx, "alice", "RUN", "")
	e.wantErr(err, ErrInvalid, "No runner of the default list has git")
	e.defaults("studio")
	e.startRepo("")
	_, err = e.s.StartRunnerRepository(e.ctx, "alice", "RUN", "")
	e.wantErr(err, ErrConflict, "already being created")
	e.mustClaim(id)
	_, err = e.s.StartRunnerRepository(e.ctx, "alice", "RUN", "")
	e.wantErr(err, ErrConflict, "already being created")

	yes := true
	_, err = e.s.CreateProject(e.ctx, "test", model.CreateProjectInput{Prefix: "BOX", Name: "Inbox"})
	e.must(err)
	_, err = e.s.UpdateProject(e.ctx, "test", "BOX", model.UpdateProjectInput{Inbox: &yes})
	e.must(err)
	_, err = e.s.StartRunnerRepository(e.ctx, "alice", "BOX", "")
	e.wantErr(err, ErrInvalid, "inbox")
}

func TestRunnerRepositoryIsRecorded(t *testing.T) {
	for _, tc := range []struct{ name, cloneURL, integration string }{
		{"git init", "", model.IntegrationLocalMerge},
		{"clone", "git@example.com:a/b.git", model.IntegrationPR},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newRepoEnv(t)
			e.add("away")
			id := e.online("studio")
			e.defaults("away", "studio")

			j := e.startRepo(tc.cloneURL)
			if j == nil || j.Wait == nil || j.Wait.Reason != "" {
				t.Fatalf("job = %+v, want one that studio can take", j)
			}
			if c := e.creation(); c == nil || c.State != model.RunnerJobWaiting || c.JobID != j.ID {
				t.Fatalf("creation = %+v", c)
			}
			got := e.mustClaim(id)
			var in model.RepoCreate
			e.must(json.Unmarshal(got.Payload, &in))
			if in.Prefix != "RUN" || in.Name != "Runners" || in.CloneURL != tc.cloneURL || in.Owner == "" {
				t.Fatalf("payload = %+v", in)
			}
			if c := e.creation(); c == nil || c.State != model.RunnerJobRunning || c.Runner != "studio" {
				t.Fatalf("creation = %+v", c)
			}
			e.wantNoRepository()

			e.reportPath(id, got, "/work/run")
			e.wantState(j.ID, model.RunnerJobSucceeded, "")
			list, err := e.s.ProjectRunners(e.ctx, "RUN")
			e.must(err)
			if len(list) != 1 || list[0].Name != "studio" || list[0].RepoPath != "/work/run" {
				t.Fatalf("runners = %+v", list)
			}
			p := e.project()
			if p.RepoPath != nil || p.RepoManaged || p.RepoCloneURL != "" || p.Integration != tc.integration {
				t.Fatalf("project = %+v", p)
			}
			if c := e.creation(); c != nil {
				t.Fatalf("creation = %+v after the end", c)
			}
			// The settings screen shows "Repository found" from this check.
			if check := e.mustClaim(id); check.Kind != model.RunnerJobRepoCheck {
				t.Fatalf("next job = %s, want the path check", check.Kind)
			}
		})
	}
}

func TestRunnerRepositoryWaitsForARunner(t *testing.T) {
	e := newRepoEnv(t)
	id := e.online("studio")
	e.defaults("studio")
	e.t = e.t.Add(time.Hour)

	j := e.startRepo("")
	if j == nil || j.Wait == nil || j.Wait.Runner != "studio" || j.Wait.Reason == "" {
		t.Fatalf("job = %+v, want one that waits for studio", j)
	}
	if c := e.creation(); c == nil || c.Runner != "studio" || c.Wait == nil {
		t.Fatalf("creation = %+v", c)
	}
	e.beat(id)
	e.reportPath(id, e.mustClaim(id), "/work/run")
	if list, err := e.s.ProjectRunners(e.ctx, "RUN"); err != nil || len(list) != 1 {
		t.Fatalf("runners = %+v, %v", list, err)
	}
}

// The first default runner to come online takes the job, and never local.
func TestRunnerRepositoryFollowsTheDefaultList(t *testing.T) {
	e := newRepoEnv(t)
	e.online("studio")
	other := e.online("mini")
	e.defaults("studio")
	e.t = e.t.Add(time.Hour)
	e.startRepo("")
	e.beat(other)
	if j := e.claim(other); j != nil {
		t.Fatalf("mini is not a default runner and got %+v", j)
	}
	e.defaults("local")
	if c := e.creation(); c == nil || c.Wait == nil || !strings.Contains(c.Wait.Reason, "default list") {
		t.Fatalf("creation = %+v", c)
	}
	e.defaults("studio", "mini")
	if e.mustClaim(other).Kind != model.RunnerJobRepoCreate {
		t.Fatal("mini did not get the repository job")
	}
}

func TestRunnerRepositoryFailureLeavesTheProject(t *testing.T) {
	e := newRepoEnv(t)
	id := e.online("studio")
	e.defaults("studio")
	j := e.startRepo("")
	owner := func(c *model.RunnerClaimedJob) string {
		var in model.RepoCreate
		e.must(json.Unmarshal(c.Payload, &in))
		return in.Owner
	}
	first := e.mustClaim(id)
	e.must(e.report(id, first, model.RunnerOutcomeFailure))
	e.wantState(j.ID, model.RunnerJobFailed, "it broke")
	e.wantNoRepository()
	if c := e.creation(); c == nil || c.State != model.RunnerJobFailed || c.Error != "it broke" {
		t.Fatalf("creation = %+v", c)
	}

	// A second try replaces the failure and asks for the same repository.
	e.t = e.t.Add(time.Second)
	j = e.startRepo("")
	if c := e.creation(); c == nil || c.JobID != j.ID || c.Error != "" {
		t.Fatalf("creation = %+v", c)
	}
	second := e.mustClaim(id)
	if owner(first) != owner(second) {
		t.Fatalf("owners %q and %q differ", owner(first), owner(second))
	}
	// A refusal of git is an answer of the runner, and so is one without a path.
	e.must(e.s.ReportRunnerJob(e.ctx, id, second.ID, model.RunnerJobReport{ClaimToken: second.ClaimToken, Outcome: model.RunnerOutcomeSuccess,
		Result: json.RawMessage(`{"error":{"code":"invalid","message":"` + ErrInvalid.Error() + `: /repos/run already exists"}}`)}))
	e.wantState(j.ID, model.RunnerJobFailed, "/repos/run already exists")
	e.wantNoRepository()
	e.t = e.t.Add(time.Second)
	j = e.startRepo("")
	e.must(e.report(id, e.mustClaim(id), model.RunnerOutcomeSuccess))
	e.wantState(j.ID, model.RunnerJobFailed, "The runner did not say where the repository is")
	e.wantNoRepository()
}

func TestRunnerRepositoryCanceled(t *testing.T) {
	e := newRepoEnv(t)
	e.online("studio")
	e.defaults("studio")
	j := e.startRepo("")
	_, err := e.s.CancelRunnerJob(e.ctx, j.ID)
	e.must(err)
	if c := e.creation(); c != nil {
		t.Fatalf("creation = %+v after the cancel", c)
	}
	e.wantNoRepository()
	e.startRepo("")
}

func TestRunnerRepositoryAfterTheSettingsChanged(t *testing.T) {
	e := newRepoEnv(t)
	id := e.online("studio")
	e.defaults("studio")
	j := e.startRepo("")
	got := e.mustClaim(id)
	_, err := e.s.UpdateProject(e.ctx, "test", "RUN", model.UpdateProjectInput{RepoPath: &e.repo})
	e.must(err)
	e.reportPath(id, got, "/work/run")
	done, err := e.s.GetRunnerJob(e.ctx, j.ID)
	e.must(err)
	if done.State != model.RunnerJobFailed || !strings.Contains(done.Error, "/work/run on studio") {
		t.Fatalf("job = %+v", done)
	}
	p := e.project()
	if p.RepoPath == nil || *p.RepoPath != e.repo || p.Integration != model.IntegrationPR {
		t.Fatalf("project = %+v", p)
	}
	if c := e.creation(); c != nil {
		t.Fatalf("creation = %+v for a project with a repository", c)
	}
}

// A repository for an Ask chat is made by the runner of the chat, whatever the
// default list says.
func TestStartRepositoryOnANamedRunner(t *testing.T) {
	e := newRepoEnv(t)
	first, id := e.online("first"), e.online("studio")
	e.defaults("local", "first")
	start := func() *model.RunnerJob {
		j, err := e.s.StartRepositoryOnRunner(e.ctx, "alice", "RUN", id)
		e.must(err)
		return j
	}
	j := start()
	if j == nil || j.PinnedRunner != "studio" || j.Wait == nil || j.Wait.Runner != "studio" || j.Wait.Reason != "" {
		t.Fatalf("job = %+v, want one pinned to studio", j)
	}
	e.t = e.t.Add(time.Hour)
	if c := e.creation(); c == nil || c.Runner != "studio" || c.Wait == nil || !strings.Contains(c.Wait.Reason, "studio is offline") {
		t.Fatalf("creation = %+v, want it to wait for studio", c)
	}
	e.beat(first)
	e.beat(id)
	if got := e.claim(first); got != nil {
		t.Fatalf("first took %+v", got)
	}
	e.reportPath(id, e.mustClaim(id), "/work/run")
	list, err := e.s.ProjectRunners(e.ctx, "RUN")
	e.must(err)
	if len(list) != 1 || list[0].Name != "studio" {
		t.Fatalf("runners = %+v, want studio alone", list)
	}

	poor := e.add("poor")
	e.beatWith(poor, model.RunnerHeartbeat{Capabilities: model.RunnerCapabilities{Tools: map[string]model.RunnerTool{"claude": {Found: true}}}})
	_, err = e.s.CreateProject(e.ctx, "test", model.CreateProjectInput{Prefix: "NEW", Name: "New"})
	e.must(err)
	_, err = e.s.StartRepositoryOnRunner(e.ctx, "alice", "NEW", poor)
	e.wantErr(err, ErrInvalid, "has git")
}
