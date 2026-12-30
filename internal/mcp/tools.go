package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ksoichiro/milepost"
	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
)

// Guidance shared by the tool descriptions that agents read.
const (
	idNote    = "Task IDs look like MOD-42 (project prefix, dash, number). "
	nameNote  = "`status`, `type` and `milestone` are names resolved within the task's project. "
	labelNote = "Labels are names of labels that already exist in the task's project (list_labels shows them); " +
		"an unknown name is an error, and labels are not created here. Filter by label with `label:` in list_tasks. "
	queryNote = "In `query`, `status:` matches a status name while `category:` matches the fixed category " +
		"(backlog, todo, in_progress, waiting, done, canceled). `open:true` hides done and canceled, `open:false` shows only " +
		"those, and `open:all` shows both. `open:true` is the default, and any `status:`, `category:` or `open:` " +
		"term disables it. `blocked:true` keeps tasks that wait for an unfinished prerequisite (a blocks link) and " +
		"`blocked:false` the others. "
	finishNote = "When finishing work, record commit SHAs as a comment on the task. Record a pull request with link_pull_request, " +
		"or, when pull requests are not used (the project merges locally, or there is no PR), the branch with record_branch. " +
		"Never write milepost IDs into the tracked repository (code, docs, commit messages, branch names, PR titles or bodies). "
)

// explainCloseConflict rewords the 409 that closing a task with a running agent
// turn returns. The server tells callers to repeat with stop_sessions, but MCP
// has no such flag on purpose (close cleanup design 2.2), so an agent that read
// the original text would have no way to act on it. Other errors pass through.
func explainCloseConflict(err error) error {
	var ae *client.APIError
	if errors.As(err, &ae) && ae.Status == 409 && strings.Contains(ae.Detail, "agent turn in progress") {
		return errors.New("409 Conflict: this task has a running agent session (possibly yours), and closing it " +
			"(done or canceled) would stop that session. An agent cannot close its own task and must not retry. " +
			"Record the PR or branch and a final comment, then tell the owner the work is finished so they can " +
			"close it from the Agent tab (Merge and finish) or by changing the status")
	}
	return err
}

// explainUnknownLabel adds to the 422 for an unknown label name where to find
// the names, since an agent cannot create labels with these tools.
func explainUnknownLabel(err error) error {
	var ae *client.APIError
	if errors.As(err, &ae) && ae.Status == 422 && strings.Contains(ae.Detail, "unknown label") {
		return fmt.Errorf("%d: %s; call list_labels for the project's label names (agents cannot create labels)", ae.Status, ae.Detail)
	}
	return err
}

// result is what a tool handler produces: the API value and its Markdown rendering.
type result struct {
	data any
	text string
}

// add registers a tool. Handler errors become tool errors (IsError), never transport errors.
func add[In any](s *mcp.Server, c *client.Client, name, desc string, fn func(context.Context, *client.Client, In) (result, error)) {
	addRich(s, c, name, desc, func(ctx context.Context, c *client.Client, in In) (result, []mcp.Content, error) {
		r, err := fn(ctx, c, in)
		return r, nil, err
	})
}

// addRich is add for a tool whose result carries more content after the text,
// such as images.
func addRich[In any](s *mcp.Server, c *client.Client, name, desc string, fn func(context.Context, *client.Client, In) (result, []mcp.Content, error)) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: desc},
		func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			r, extra, err := fn(ctx, c, in)
			if err != nil {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: errorText(err)}}}, nil, nil
			}
			return &mcp.CallToolResult{StructuredContent: r.data, Content: append([]mcp.Content{&mcp.TextContent{Text: r.text}}, extra...)}, nil, nil
		})
}

func errorText(err error) string {
	var ae *client.APIError
	if errors.As(err, &ae) {
		if ae.Detail != "" {
			return fmt.Sprintf("%d: %s", ae.Status, ae.Detail)
		}
		return fmt.Sprintf("%d: %s", ae.Status, ae.Title)
	}
	return err.Error()
}

// opt returns a pointer to s, or nil when s is empty (field not set).
func opt(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type projectArg struct {
	Project string `json:"project" jsonschema:"project prefix, e.g. MOD"`
}

type idArg struct {
	ID string `json:"id" jsonschema:"task ID such as MOD-42"`
}

type listTasksIn struct {
	Query  string `json:"query,omitempty" jsonschema:"search query, e.g. 'project:MOD category:in_progress'"`
	Sort   string `json:"sort,omitempty" jsonschema:"sort key"`
	Limit  int    `json:"limit,omitempty" jsonschema:"page size"`
	Cursor string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous page"`
}

type searchIn struct {
	Query string `json:"query" jsonschema:"full-text search text"`
	Limit int    `json:"limit,omitempty" jsonschema:"maximum hits"`
}

type createTaskIn struct {
	Project   string `json:"project" jsonschema:"project prefix, e.g. MOD"`
	Title     string `json:"title"`
	Body      string `json:"body,omitempty" jsonschema:"Markdown description"`
	Type      string `json:"type,omitempty" jsonschema:"task type name"`
	Status    string `json:"status,omitempty" jsonschema:"status name"`
	Priority  string `json:"priority,omitempty" jsonschema:"P0 (highest) to P3"`
	Parent    string `json:"parent,omitempty" jsonschema:"parent task ID, in any project"`
	Milestone string `json:"milestone,omitempty" jsonschema:"milestone name"`
	Summary   string `json:"summary,omitempty" jsonschema:"one line shown on the task map: who was asked what while waiting, or what was decided and why"`
	Position  string `json:"position,omitempty" jsonschema:"top or bottom (default)"`
	// RelatedTo links the new task as related to these tasks (any project) in
	// the same call, so no separate link_tasks is needed.
	RelatedTo []string `json:"related_to,omitempty" jsonschema:"IDs of tasks to link as related, e.g. the task this one came out of"`
	Labels    []string `json:"labels,omitempty" jsonschema:"names of existing labels of the project to put on the task"`
}

type updateTaskIn struct {
	ID                string   `json:"id" jsonschema:"task ID such as MOD-42"`
	Title             string   `json:"title,omitempty"`
	Body              string   `json:"body,omitempty"`
	Type              string   `json:"type,omitempty"`
	Status            string   `json:"status,omitempty"`
	Priority          string   `json:"priority,omitempty"`
	Parent            string   `json:"parent,omitempty"`
	Milestone         string   `json:"milestone,omitempty"`
	Summary           string   `json:"summary,omitempty" jsonschema:"one line shown on the task map: who was asked what while waiting, or what was decided and why"`
	ClearSummary      bool     `json:"clear_summary,omitempty" jsonschema:"remove the summary"`
	ClearBody         bool     `json:"clear_body,omitempty"`
	ClearPriority     bool     `json:"clear_priority,omitempty"`
	ClearParent       bool     `json:"clear_parent,omitempty"`
	ClearMilestone    bool     `json:"clear_milestone,omitempty"`
	AddLabels         []string `json:"add_labels,omitempty" jsonschema:"names of existing labels to add; the task keeps its other labels"`
	RemoveLabels      []string `json:"remove_labels,omitempty" jsonschema:"names of labels to remove; one the task does not carry is ignored"`
	Labels            []string `json:"labels,omitempty" jsonschema:"replace all of the task's labels with these names; cannot be combined with add_labels or remove_labels"`
	ClearLabels       bool     `json:"clear_labels,omitempty" jsonschema:"remove all of the task's labels"`
	ExpectedUpdatedAt string   `json:"expected_updated_at,omitempty" jsonschema:"RFC 3339 updated_at the caller last saw, to reject stale edits"`
	Images            []string `json:"images,omitempty" jsonschema:"paths of local image files (PNG, JPEG, GIF or WebP) to add to the description's images"`
}

type moveIn struct {
	ID       string `json:"id" jsonschema:"task ID such as MOD-42"`
	After    string `json:"after,omitempty" jsonschema:"place after this task ID"`
	Before   string `json:"before,omitempty" jsonschema:"place before this task ID"`
	Position string `json:"position,omitempty" jsonschema:"top or bottom"`
}

type moveProjectIn struct {
	ID      string `json:"id" jsonschema:"task ID such as MOD-42"`
	Project string `json:"project" jsonschema:"prefix of the target project"`
}

type commentIn struct {
	ID     string   `json:"id" jsonschema:"task ID such as MOD-42"`
	Body   string   `json:"body,omitempty" jsonschema:"Markdown comment; may be empty when images is set"`
	Images []string `json:"images,omitempty" jsonschema:"paths of local image files (PNG, JPEG, GIF or WebP) to attach to the comment"`
}

type updateCommentIn struct {
	CommentID string   `json:"comment_id" jsonschema:"comment ID, shown in get_task output"`
	Body      string   `json:"body,omitempty" jsonschema:"new Markdown body, replaces the old one; with images, empty keeps the current body"`
	TaskID    string   `json:"task_id,omitempty" jsonschema:"task ID such as MOD-42 the comment is on; required when images is set"`
	Images    []string `json:"images,omitempty" jsonschema:"paths of local image files (PNG, JPEG, GIF or WebP) to add to the comment's images"`
}

type commentIDIn struct {
	CommentID string `json:"comment_id" jsonschema:"comment ID, shown in get_task output"`
}

type linkIn struct {
	A    string `json:"a" jsonschema:"first task ID"`
	B    string `json:"b" jsonschema:"second task ID"`
	Kind string `json:"kind,omitempty" jsonschema:"related (default), blocks (a must be done before b), blocked_by (b must be done before a), duplicates (a repeats b, the original) or duplicated_by (b repeats a)"`
}

type linkPullRequestIn struct {
	ID     string `json:"id" jsonschema:"task ID such as MOD-42"`
	URL    string `json:"url" jsonschema:"pull request URL"`
	Branch string `json:"branch,omitempty" jsonschema:"head branch; defaults to the current git branch"`
}

type recordBranchIn struct {
	ID      string `json:"id" jsonschema:"task ID such as MOD-42"`
	Branch  string `json:"branch,omitempty" jsonschema:"branch name; defaults to the current git branch"`
	HeadSHA string `json:"head_sha,omitempty" jsonschema:"tip commit of the branch; defaults to HEAD when the branch is the current one"`
}

type createProjectIn struct {
	Prefix         string `json:"prefix" jsonschema:"project key, 2 to 10 characters: an uppercase letter, then uppercase letters or digits"`
	Name           string `json:"name"`
	Description    string `json:"description,omitempty"`
	RefineLanguage string `json:"refine_language,omitempty" jsonschema:"language to write the project's tasks in; empty means the server default"`
}

type createMilestoneIn struct {
	Project     string `json:"project" jsonschema:"project prefix, e.g. MOD"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	TargetDate  string `json:"target_date,omitempty" jsonschema:"YYYY-MM-DD"`
}

type updateMilestoneIn struct {
	ID          string `json:"id" jsonschema:"milestone ID from list_milestones"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	TargetDate  string `json:"target_date,omitempty" jsonschema:"YYYY-MM-DD"`
	Completed   *bool  `json:"completed,omitempty" jsonschema:"true marks the milestone complete, false reopens it"`
}

type none struct{}

type usageDocsIn struct {
	Name string `json:"name,omitempty" jsonschema:"document to return (readme, deploy, webui or skill); omit to list them"`
}

// projectItem is a project as list_projects returns it: without the counts of
// model.ProjectSummary, which are badges for the web UI.
type projectItem struct {
	model.Project
	RepoURL string `json:"repo_url"`
}

func registerTools(s *mcp.Server, c *client.Client, local client.LocalPRContext) {
	add(s, c, "get_usage_docs", "Return milepost's own user documentation, the version embedded in this binary: how to install, "+
		"configure (config.toml keys and environment variables), deploy and use milepost, including how each Web UI screen works (the webui document). Call it when the user asks how to use "+
		"or set up milepost itself. Without `name` it lists the documents. It needs no server access.",
		func(_ context.Context, _ *client.Client, in usageDocsIn) (result, error) {
			if strings.TrimSpace(in.Name) == "" {
				return result{data: map[string]any{"docs": milepost.Names()}, text: milepost.Index()}, nil
			}
			d, ok := milepost.Get(in.Name)
			if !ok {
				return result{}, fmt.Errorf("unknown document %q, want one of %s", in.Name, strings.Join(milepost.Names(), ", "))
			}
			return result{data: map[string]any{"name": d.Name, "content": d.Content}, text: d.Content}, nil
		})
	add(s, c, "list_projects", "List all projects with their prefixes, the language to write in, and which one is the inbox. "+
		"repo_url is the project's GitHub repository (empty when unknown): use it when you cannot reach repo_path, a path on the milepost server's machine. "+idNote,
		func(ctx context.Context, c *client.Client, _ none) (result, error) {
			ps, err := c.ListProjectSummaries(ctx, false)
			if err != nil {
				return result{}, err
			}
			// Clients without the SessionStart hook (Codex, plain HTTP) learn the
			// language to write in from here. The server default is best effort:
			// refine status answers 503 when refine is not configured.
			defaultLang := ""
			if st, err := c.RefineStatus(ctx); err == nil {
				defaultLang = st.DefaultLanguage
			}
			out := make([]projectItem, 0, len(ps))
			var b strings.Builder
			for _, p := range ps {
				out = append(out, projectItem{Project: p.Project, RepoURL: p.RepoURL})
				fmt.Fprintf(&b, "- %s: %s", p.Prefix, p.Name)
				if p.RepoPath != nil && *p.RepoPath != "" {
					fmt.Fprintf(&b, " (%s)", *p.RepoPath)
				}
				if p.RepoURL != "" {
					fmt.Fprintf(&b, " [repo: %s]", p.RepoURL)
				}
				if p.Inbox {
					b.WriteString(" [inbox]")
				}
				lang := defaultLang
				if p.RefineLanguage != nil && *p.RefineLanguage != "" {
					lang = *p.RefineLanguage
				}
				if lang != "" {
					fmt.Fprintf(&b, " [language: %s]", lang)
				}
				b.WriteString("\n")
			}
			return result{items(out), orNone(b.String())}, nil
		})

	add(s, c, "list_tasks", "List tasks matching a query, paginated by cursor. "+idNote+queryNote,
		func(ctx context.Context, c *client.Client, in listTasksIn) (result, error) {
			p, err := c.ListTasks(ctx, model.ListOptions{Query: in.Query, Sort: in.Sort, Cursor: in.Cursor, Limit: in.Limit})
			if err != nil {
				return result{}, err
			}
			text := taskLines(p.Items)
			if p.NextCursor != "" {
				text += fmt.Sprintf("\nMore results: pass cursor %q.\n", p.NextCursor)
			}
			return result{p, text}, nil
		})

	add(s, c, "search_tasks", "Full-text search over task titles, bodies and comments. "+idNote,
		func(ctx context.Context, c *client.Client, in searchIn) (result, error) {
			raw, err := c.Search(ctx, in.Query, in.Limit)
			if err != nil {
				return result{}, err
			}
			hits := model.PlainSearchHits(raw)
			var b strings.Builder
			for _, h := range hits {
				fmt.Fprintf(&b, "- %s\n", taskLine(h.Task))
				if h.Snippet != "" {
					fmt.Fprintf(&b, "  %s\n", strings.ReplaceAll(h.Snippet, "\n", " "))
				}
			}
			return result{map[string]any{"hits": hits}, orNone(b.String())}, nil
		})

	addRich(s, c, "get_task", "Get one task with its fields, body, children, related tasks, pull requests, comments and activity. "+
		"Images attached to the description or comments follow the text as image content. "+idNote,
		func(ctx context.Context, c *client.Client, in idArg) (result, []mcp.Content, error) {
			d, err := c.GetTask(ctx, in.ID)
			if err != nil {
				return result{}, nil, err
			}
			imgs, note := taskImages(ctx, c, d)
			return result{withoutBodyActivityValues(d), renderTask(d) + note}, imgs, nil
		})

	add(s, c, "create_task", "Create a task in a project. When the task came out of another task, pass that task in `related_to` "+
		"to link them. Inside a milepost agent session the session's task is linked when `related_to` is empty. "+
		"`status` defaults to Backlog (refine runs and the owner reviews it); pass a status of category todo only for clear work that needs no owner decision. "+idNote+nameNote+labelNote+finishNote,
		func(ctx context.Context, c *client.Client, in createTaskIn) (result, error) {
			t, err := c.CreateTask(ctx, in.Project, local.FillTask(model.CreateTaskInput{
				Title: in.Title, Body: opt(in.Body), Type: opt(in.Type), Status: opt(in.Status),
				Priority: opt(in.Priority), Parent: opt(in.Parent), Milestone: opt(in.Milestone), Summary: opt(in.Summary), Position: in.Position,
				RelatedTo: in.RelatedTo, Labels: in.Labels,
			}))
			if err != nil {
				return result{}, explainUnknownLabel(err)
			}
			return result{t, "Created " + taskLine(*t)}, nil
		})

	add(s, c, "update_task", "Update fields of a task; omitted fields are unchanged and the clear_* flags unset a field. "+
		"Local image files named in images are added to the description's images, after the ones it has. "+
		"add_labels and remove_labels change some labels and keep the rest; labels replaces them all. "+
		idNote+nameNote+labelNote+finishNote,
		func(ctx context.Context, c *client.Client, in updateTaskIn) (result, error) {
			u := model.UpdateTaskInput{
				Title: opt(in.Title), Body: opt(in.Body), Type: opt(in.Type), Status: opt(in.Status),
				Priority: opt(in.Priority), Parent: opt(in.Parent), Milestone: opt(in.Milestone),
				ClearBody: in.ClearBody, ClearPriority: in.ClearPriority,
				ClearParent: in.ClearParent, ClearMilestone: in.ClearMilestone,
				Summary: opt(in.Summary),
			}
			if in.ClearSummary {
				// The server reads an empty summary as "clear it".
				u.Summary = new(string)
			}
			switch {
			case in.ClearLabels && len(in.Labels) > 0:
				return result{}, errors.New("labels and clear_labels cannot be combined")
			case in.ClearLabels:
				u.Labels = &[]string{}
			case len(in.Labels) > 0:
				u.Labels = &in.Labels
			}
			u.AddLabels, u.RemoveLabels = in.AddLabels, in.RemoveLabels
			if in.ExpectedUpdatedAt != "" {
				ts, err := time.Parse(time.RFC3339Nano, in.ExpectedUpdatedAt)
				if err != nil {
					return result{}, fmt.Errorf("expected_updated_at: %w", err)
				}
				u.ExpectedUpdatedAt = &ts
			}
			t, err := c.UpdateTaskAppendingImages(ctx, in.ID, u, in.Images)
			if err != nil {
				return result{}, explainUnknownLabel(explainCloseConflict(err))
			}
			text := "Updated " + taskLine(*t)
			if len(t.Labels) > 0 {
				text += "\nLabels: " + labelList(t.Labels)
			}
			return result{t, text}, nil
		})

	add(s, c, "move_task", "Reorder a task: place it after or before another task, or at the top or bottom. "+idNote,
		func(ctx context.Context, c *client.Client, in moveIn) (result, error) {
			t, err := c.MoveTask(ctx, in.ID, model.MoveInput{After: opt(in.After), Before: opt(in.Before), Position: opt(in.Position)})
			if err != nil {
				return result{}, err
			}
			return result{t, "Moved " + taskLine(*t)}, nil
		})

	add(s, c, "move_task_to_project", "Move a task to another project, where it gets the next number and a new ID. "+
		"The old ID keeps resolving. Type, status and labels are matched by name, the milestone is cleared, "+
		"and changes lists what the move changed. Its parent, children and links are kept. A task with agent sessions, "+
		"branches or pull requests cannot be moved. "+idNote,
		func(ctx context.Context, c *client.Client, in moveProjectIn) (result, error) {
			res, err := c.MoveTaskToProject(ctx, in.ID, in.Project)
			if err != nil {
				return result{}, err
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Moved %s to %s", res.OldDisplayID, taskLine(res.Task))
			for _, ch := range res.Changes {
				fmt.Fprintf(&b, "\n- %s: %s -> %s", ch.Field, noneIfNil(ch.Old), noneIfNil(ch.New))
			}
			return result{res, b.String()}, nil
		})

	add(s, c, "delete_task", "Permanently delete a task. Its agent sessions are stopped and their worktrees removed first. "+
		"Worktrees left on disk (uncommitted changes, or the agent did not stop) are listed in kept_worktrees. "+
		"A task with an agent turn in progress is not deleted. "+idNote,
		func(ctx context.Context, c *client.Client, in idArg) (result, error) {
			res, err := c.DeleteTask(ctx, in.ID)
			if err != nil {
				return result{}, err
			}
			text := "Deleted " + in.ID
			if len(res.KeptWorktrees) > 0 {
				text += ". Worktrees kept: " + strings.Join(res.KeptWorktrees, ", ")
			}
			return result{map[string]any{"deleted": in.ID, "kept_worktrees": res.KeptWorktrees}, text}, nil
		})

	add(s, c, "add_comment", "Add a Markdown comment to a task. To attach images, pass the paths of local image files "+
		"in images (the body may then be empty); they show under the comment, not inline in the Markdown. "+idNote+finishNote,
		func(ctx context.Context, c *client.Client, in commentIn) (result, error) {
			cm, err := c.AddCommentWithImages(ctx, in.ID, in.Body, in.Images)
			if err != nil {
				return result{}, err
			}
			return result{cm, fmt.Sprintf("Commented on %s as %s", in.ID, cm.Actor)}, nil
		})

	add(s, c, "update_comment", "Rewrite the body of a comment in place, for example to fix a wrong commit SHA. "+
		"Only the actor that wrote the comment may do it, and refine proposal comments cannot be changed. "+
		"Prefer this over adding a correcting comment. To add images, pass task_id and the paths of local image files in images; "+
		"they are added after the images the comment has, and an empty body keeps the current one.",
		func(ctx context.Context, c *client.Client, in updateCommentIn) (result, error) {
			var cm *model.Comment
			var err error
			if len(in.Images) == 0 {
				cm, err = c.UpdateComment(ctx, in.CommentID, in.Body)
			} else if in.TaskID == "" {
				err = fmt.Errorf("task_id is required to add images to a comment")
			} else {
				cm, err = c.EditCommentAppendingImages(ctx, in.TaskID, in.CommentID, opt(in.Body), in.Images)
			}
			if err != nil {
				return result{}, err
			}
			return result{cm, "Updated comment " + cm.ID}, nil
		})

	add(s, c, "delete_comment", "Permanently delete a comment. Only the actor that wrote it may do it, and refine proposal comments cannot be deleted.",
		func(ctx context.Context, c *client.Client, in commentIDIn) (result, error) {
			if err := c.DeleteComment(ctx, in.CommentID); err != nil {
				return result{}, err
			}
			return result{map[string]any{"deleted": in.CommentID}, "Deleted comment " + in.CommentID}, nil
		})

	add(s, c, "link_tasks", "Link two tasks as related, or with kind blocks or blocked_by to say which one must be done first (auto start waits for the earlier one, and in the same project starts the later one from its branch), or with kind duplicates to say a task repeats another (its status is not changed). "+idNote,
		func(ctx context.Context, c *client.Client, in linkIn) (result, error) {
			if err := c.LinkTasks(ctx, in.A, in.B, in.Kind); err != nil {
				return result{}, err
			}
			return result{map[string]any{"a": in.A, "b": in.B, "linked": true}, fmt.Sprintf("Linked %s and %s", in.A, in.B)}, nil
		})

	add(s, c, "unlink_tasks", "Remove the link between two tasks (give the same kind it was linked with). "+idNote,
		func(ctx context.Context, c *client.Client, in linkIn) (result, error) {
			if err := c.UnlinkTasks(ctx, in.A, in.B, in.Kind); err != nil {
				return result{}, err
			}
			return result{map[string]any{"a": in.A, "b": in.B, "linked": false}, fmt.Sprintf("Unlinked %s and %s", in.A, in.B)}, nil
		})

	add(s, c, "link_pull_request", "Record a pull request opened for a task. Call it right after creating the PR; the URL is enough. "+idNote,
		func(ctx context.Context, c *client.Client, in linkPullRequestIn) (result, error) {
			d, err := c.LinkPullRequest(ctx, in.ID, local.Fill(model.LinkPullRequestInput{URL: in.URL, Branch: in.Branch}))
			if err != nil {
				return result{}, err
			}
			return result{d.PullRequests, "Recorded pull request on " + in.ID + "\n" + renderPullRequests(d.PullRequests)}, nil
		})

	add(s, c, "record_branch", "Record a branch worked on for a task when pull requests are not used (the project merges locally, or there is no PR). "+
		"Call it once the work is committed; the branch and tip default to the current git branch. milepost shows whether the branch is merged. "+idNote,
		func(ctx context.Context, c *client.Client, in recordBranchIn) (result, error) {
			filled := local.FillBranch(model.RecordBranchInput{Branch: in.Branch, HeadSHA: in.HeadSHA})
			if filled.Branch == "" {
				return result{}, fmt.Errorf("no branch to record: pass branch (the current git branch is main, master or detached)")
			}
			d, err := c.RecordBranch(ctx, in.ID, filled)
			if err != nil {
				return result{}, err
			}
			return result{d.Branches, "Recorded branch on " + in.ID + "\n" + renderBranches(d.Branches)}, nil
		})

	// Only the stdio server has the caller's environment; on the HTTP endpoint
	// MILEPOST_AGENT_ID would describe the server process, not the caller.
	if local.Getenv != nil {
		add(s, c, "restart_agent_session",
			"Restart your own milepost agent session so that MCP servers, CLAUDE.md, plugins and hooks changed since it started are read again. "+
				"The conversation is kept. The restart happens after your current turn ends, so finish your reply promptly. "+
				"Works only inside a session started from milepost.",
			func(ctx context.Context, c *client.Client, _ none) (result, error) {
				id := local.Getenv("MILEPOST_AGENT_ID")
				if id == "" {
					return result{}, errors.New("MILEPOST_AGENT_ID is not set: this tool works only inside an agent session started from milepost")
				}
				if err := c.RestartAgentSession(ctx, id, true); err != nil {
					return result{}, err
				}
				msg := "Restart scheduled. It happens when this turn ends: end your turn now. The conversation continues in the new process."
				return result{map[string]any{"scheduled": true}, msg}, nil
			})
	}

	add(s, c, "list_milestones", "List a project's milestones (names are used in task `milestone` fields).",
		func(ctx context.Context, c *client.Client, in projectArg) (result, error) {
			ms, err := c.ListMilestones(ctx, in.Project)
			if err != nil {
				return result{}, err
			}
			var b strings.Builder
			for _, m := range ms {
				fmt.Fprintf(&b, "- %s (id %s)%s\n", m.Name, m.ID, milestoneSuffix(m))
			}
			return result{items(ms), orNone(b.String())}, nil
		})

	// The launch flow of an Ask chat (project launch design 4): the three calls
	// are not one transaction, and a project left without a repository is
	// reported, not deleted, because deleting is the owner's call.
	add(s, c, "create_project", "Create a project with a new local git repository (git init, no remote, local merge) "+
		"and turn on Refine auto start and Agent auto start. The repository is made on the server's machine, or, when Default runners "+
		"names other machines, on the first of those that is online; the result says where. With none online the project is created, "+
		"its repository waits for the runner and the auto starts stay off. "+
		"Call it only when the owner asked for a new project, and confirm the prefix and name with them first.",
		func(ctx context.Context, c *client.Client, in createProjectIn) (result, error) {
			p, err := c.CreateProject(ctx, model.CreateProjectInput{
				Prefix: in.Prefix, Name: in.Name, Description: in.Description, RefineLanguage: opt(in.RefineLanguage),
			})
			if err != nil {
				return result{}, err
			}
			prefix := p.Prefix
			made, err := c.CreateProjectRepository(ctx, prefix, model.CreateRepositoryInput{})
			if err != nil {
				// Not wrapped: errorText would print the API error alone and drop
				// that the project exists.
				return result{}, fmt.Errorf("project %s was created without a repository (%s). "+
					"The owner can create it in the project's Settings with Create repository, then turn on Refine and Agent auto start there", prefix, errorText(err))
			}
			if made.RepoCreation != nil {
				return result{made, fmt.Sprintf("Created project %s: %s. Its repository is not there yet: %s. "+
					"Do not create it again. It is added to the project on its own when the runner has made it. "+
					"Refine auto start and Agent auto start are off, because they need the repository: "+
					"the owner can turn them on in the project's Settings then.",
					prefix, made.Name, repoCreationText(made.RepoCreation))}, nil
			}
			on := true
			if p, err = c.UpdateProject(ctx, prefix, model.UpdateProjectInput{RefineAutoStart: &on, AgentAutoStart: &on}); err != nil {
				return result{}, fmt.Errorf("project %s and its repository were created, but turning on the auto starts failed (%s)", prefix, errorText(err))
			}
			repo := ""
			if p.RepoPath != nil {
				repo = *p.RepoPath
			} else if len(made.RunnerPaths) > 0 {
				p.RunnerPaths = made.RunnerPaths
				repo = made.RunnerPaths[0].RepoPath + " on the runner " + made.RunnerPaths[0].Runner
			}
			return result{p, fmt.Sprintf("Created project %s: %s with a local repository at %s. Refine auto start and Agent auto start are on.",
				p.Prefix, p.Name, repo)}, nil
		})

	add(s, c, "create_milestone", "Create a milestone in a project.",
		func(ctx context.Context, c *client.Client, in createMilestoneIn) (result, error) {
			m, err := c.CreateMilestone(ctx, in.Project, model.CreateMilestoneInput{
				Name: in.Name, Description: in.Description, TargetDate: opt(in.TargetDate),
			})
			if err != nil {
				return result{}, err
			}
			return result{m, fmt.Sprintf("Created milestone %s (id %s)", m.Name, m.ID)}, nil
		})

	add(s, c, "update_milestone", "Update a milestone, or mark it completed.",
		func(ctx context.Context, c *client.Client, in updateMilestoneIn) (result, error) {
			m, err := c.UpdateMilestone(ctx, in.ID, model.UpdateMilestoneInput{
				Name: opt(in.Name), Description: opt(in.Description), TargetDate: opt(in.TargetDate), Completed: in.Completed,
			})
			if err != nil {
				return result{}, err
			}
			return result{m, fmt.Sprintf("Updated milestone %s%s", m.Name, milestoneSuffix(*m))}, nil
		})

	add(s, c, "delete_milestone", "Delete a milestone. Tasks are kept and only their milestone assignment is removed.",
		func(ctx context.Context, c *client.Client, in idArg) (result, error) {
			if err := c.DeleteMilestone(ctx, in.ID); err != nil {
				return result{}, err
			}
			return result{map[string]any{"deleted": in.ID}, "Deleted " + in.ID}, nil
		})

	add(s, c, "list_labels", "List a project's labels with their descriptions and task counts. "+
		"Task label fields (labels, add_labels, remove_labels) take these names, and `label:` in list_tasks filters by them. "+
		"Labels are created and edited by the owner in the web UI, not here.",
		func(ctx context.Context, c *client.Client, in projectArg) (result, error) {
			ls, err := c.ListLabels(ctx, in.Project)
			if err != nil {
				return result{}, err
			}
			var b strings.Builder
			for _, l := range ls {
				fmt.Fprintf(&b, "- %s", l.Name)
				if l.Description != "" {
					fmt.Fprintf(&b, ": %s", l.Description)
				}
				fmt.Fprintf(&b, " (%d open, %d done)\n", l.OpenTaskCount, l.DoneTaskCount)
			}
			return result{items(ls), orNone(b.String())}, nil
		})

	add(s, c, "list_statuses", "List a project's workflow statuses with their fixed categories "+
		"(backlog, todo, in_progress, waiting, done, canceled). `waiting` is open work blocked on someone outside, "+
		"such as an answer to a question. Task `status` fields take the status name.",
		func(ctx context.Context, c *client.Client, in projectArg) (result, error) {
			ss, err := c.ListStatuses(ctx, in.Project)
			if err != nil {
				return result{}, err
			}
			var b strings.Builder
			for _, st := range ss {
				fmt.Fprintf(&b, "- %s (%s)\n", st.Name, st.Category)
			}
			return result{items(ss), orNone(b.String())}, nil
		})

	add(s, c, "list_task_types", "List a project's task types. Task `type` fields take the type name.",
		func(ctx context.Context, c *client.Client, in projectArg) (result, error) {
			ts, err := c.ListTaskTypes(ctx, in.Project)
			if err != nil {
				return result{}, err
			}
			var b strings.Builder
			for _, t := range ts {
				fmt.Fprintf(&b, "- %s\n", t.Name)
			}
			return result{items(ts), orNone(b.String())}, nil
		})
}

// items wraps a list so structured content is a JSON object, as MCP requires.
func items[T any](v []T) map[string]any {
	if v == nil {
		v = []T{}
	}
	return map[string]any{"items": v}
}

func orNone(s string) string {
	if s == "" {
		return "(none)\n"
	}
	return s
}

// noneIfNil prints an unset value as "none".
func noneIfNil(s *string) string {
	if s == nil || *s == "" {
		return "none"
	}
	return *s
}

// withoutBodyActivityValues returns d for the structured output with the values of
// the body activity rows cleared. Each row holds the whole description before and
// after, which repeats body in a result the agent keeps rereading. The Markdown
// text already shows only "changed description", and the HTTP API stays as it is
// because the web UI draws its body diff from these values. d is not modified.
func withoutBodyActivityValues(d *model.TaskDetail) *model.TaskDetail {
	out := *d
	out.Activity = make([]model.Activity, len(d.Activity))
	for i, a := range d.Activity {
		if a.Field == "body" {
			a.OldValue, a.NewValue = nil, nil
		}
		out.Activity[i] = a
	}
	return &out
}

// repoCreationText says what the repository of a new project waits for.
func repoCreationText(c *model.RepoCreation) string {
	switch {
	case c.State == model.RunnerJobRunning:
		return "the runner " + c.Runner + " is still making it"
	case c.Runner == "":
		return "it waits for a runner"
	case c.Wait == nil || c.Wait.Reason == "":
		return "it waits for the runner " + c.Runner
	}
	return "it waits for the runner " + c.Runner + " (" + c.Wait.Reason + ")"
}
