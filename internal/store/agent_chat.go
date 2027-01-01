package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

const (
	chatTitleMax = 80
	// chatTitleWordWindow is how far back from the cut a space may be found
	// to end the title on a whole word.
	chatTitleWordWindow = 20
)

// chatTitle derives a chat's title from its first prompt: the first
// non-empty line, trimmed, at most chatTitleMax runes. A long line is cut on a
// word boundary when there is a space (any Unicode white space, such as a
// full-width space or a tab) in its last chatTitleWordWindow runes.
// It counts runes, not bytes, so Japanese text is not cut inside a character.
func chatTitle(prompt string) string {
	line := ""
	for _, l := range strings.Split(prompt, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			line = l
			break
		}
	}
	if utf8.RuneCountInString(line) <= chatTitleMax {
		return line
	}
	r := []rune(line)[:chatTitleMax]
	for i := len(r) - 1; i >= chatTitleMax-chatTitleWordWindow; i-- {
		if unicode.IsSpace(r[i]) {
			r = r[:i]
			break
		}
	}
	return strings.TrimSpace(string(r))
}

// CreateAgentChat adds a chat of the project in the starting state. A chat has
// no task, worktree or branch and is never finished. A Claude Code chat runs in
// model.ChatPermissionMode. A Codex chat keeps manual, which its read-only
// sandbox ignores. Its working directory is the project's repo_path, or an empty
// directory the manager provides when the project has none.
func (s *Store) CreateAgentChat(ctx context.Context, actor, prefix string, in model.NewAgentChat) (*model.AgentSession, error) {
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, fmt.Errorf("%w: a chat needs a first message", ErrInvalid)
	}
	var out *model.AgentSession
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		var subject *string
		if in.Task != "" {
			id, err := model.ParseDisplayID(in.Task)
			if err != nil {
				return fmt.Errorf("%w: %v", ErrInvalid, err)
			}
			t, err := taskByDisplayID(tx, id)
			if errors.Is(err, ErrNotFound) || (err == nil && t.ProjectID != p.ID) {
				return fmt.Errorf("%w: task %s is not a task of project %s", ErrInvalid, in.Task, prefix)
			}
			if err != nil {
				return err
			}
			subject = &t.ID
		}
		sid := ulid.Make().String()
		now := nowString()
		mode := "manual"
		if backendOrClaude(in.Backend) == model.AgentBackendClaude {
			mode = model.ChatPermissionMode
		}
		if _, err := tx.Exec(
			`INSERT INTO agent_sessions (id, task_id, project_id, kind, title, conversation_id, model, effort,
			   permission_mode, state, actor, prompt, start_trigger, created_at, updated_at, subject_task_id, backend, prompt_images)
			 VALUES (?, NULL, ?, 'chat', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sid, p.ID, chatTitle(in.Prompt), in.ConversationID, in.Model, in.Effort, mode,
			string(model.AgentStarting), actor, in.Prompt, model.AgentTriggerManual, now, now, subject, backendOrClaude(in.Backend),
			strings.Join(in.PromptImages, ",")); err != nil {
			return fmt.Errorf("insert agent chat: %w", err)
		}
		// Activity rows belong to tasks, so a chat only writes the event.
		if err := appendEvent(tx, actor, "agent_session.started", p.ID, nil,
			map[string]any{"session_id": sid, "kind": string(model.AgentKindChat)}); err != nil {
			return err
		}
		out, err = agentSessionByID(tx, sid)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CreateHelpChat adds a help chat in the starting state: a question about milepost
// itself, with no project, task, worktree or branch. It writes no event row
// because events belong to a project.
func (s *Store) CreateHelpChat(ctx context.Context, actor string, in model.NewAgentChat) (*model.AgentSession, error) {
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, fmt.Errorf("%w: a chat needs a first message", ErrInvalid)
	}
	var out *model.AgentSession
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		sid := ulid.Make().String()
		now := nowString()
		if _, err := tx.Exec(
			`INSERT INTO agent_sessions (id, task_id, project_id, kind, title, conversation_id, model, effort,
			   permission_mode, state, actor, prompt, start_trigger, created_at, updated_at, subject_task_id, backend, prompt_images)
			 VALUES (?, NULL, NULL, 'chat', ?, ?, ?, ?, 'manual', ?, ?, ?, ?, ?, ?, NULL, ?, '')`,
			sid, chatTitle(in.Prompt), in.ConversationID, in.Model, in.Effort,
			string(model.AgentStarting), actor, in.Prompt, model.AgentTriggerManual, now, now, backendOrClaude(in.Backend)); err != nil {
			return fmt.Errorf("insert help chat: %w", err)
		}
		var err error
		out, err = agentSessionByID(tx, sid)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ListAgentChats returns the chats of a project, the most recently active
// first. Activity is the newest event, not the row's updated_at: the host's
// heartbeat bumps updated_at every few seconds for as long as an idle chat
// keeps its host. A non-empty task (a display ID) keeps only the chats about
// that task, and an unknown task has none.
func (s *Store) ListAgentChats(ctx context.Context, prefix, task string) ([]model.AgentChat, error) {
	return s.listAgentChats(ctx, prefix, task, "")
}

// SearchAgentChats is ListAgentChats for the chats whose title, task ID or
// conversation text contains q (see chatMatch). A blank q lists every chat.
func (s *Store) SearchAgentChats(ctx context.Context, prefix, q string) ([]model.AgentChat, error) {
	return s.listAgentChats(ctx, prefix, "", q)
}

func (s *Store) listAgentChats(ctx context.Context, prefix, task, q string) ([]model.AgentChat, error) {
	out := []model.AgentChat{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		// A stopped chat that is not done still has its answer to read, so it
		// reads "your turn" like a stopped task session (design 4.6).
		where, args := "", []any{p.ID}
		if task != "" {
			id, err := model.ParseDisplayID(task)
			if err != nil {
				return nil
			}
			t, err := taskByDisplayID(tx, id)
			if errors.Is(err, ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			where, args = " AND a.subject_task_id = ?", append(args, t.ID)
		}
		out, err = listChats(tx, q, "a.project_id = ?"+where, args...)
		return err
	})
	return out, err
}

// ListHelpChats returns the help chats (questions about milepost itself, which
// belong to no project), the most recently active first.
func (s *Store) ListHelpChats(ctx context.Context) ([]model.AgentChat, error) {
	return s.SearchHelpChats(ctx, "")
}

// SearchHelpChats is ListHelpChats for the chats that match q like
// SearchAgentChats.
func (s *Store) SearchHelpChats(ctx context.Context, q string) ([]model.AgentChat, error) {
	out := []model.AgentChat{}
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = listChats(tx, q, "a.project_id IS NULL")
		return err
	})
	return out, err
}

// chatMatch keeps the rows of the chat list query whose title, task ID or
// conversation text contains the lowercased term (bound three times). Only the
// text blocks of user and assistant messages count, not tool input or output.
// instr, not LIKE, so "%" and "_" are plain characters. json_each on a string
// content yields the string itself, hence the type check before json_extract.
const chatMatch = ` WHERE instr(lower(chats.title), ?) > 0 OR instr(lower(chats.task), ?) > 0 OR EXISTS (
	SELECT 1 FROM agent_events e WHERE e.session_id = chats.id AND e.type IN ('user', 'assistant')
	AND (CASE WHEN json_type(e.payload, '$.message.content') = 'text'
		THEN instr(lower(json_extract(e.payload, '$.message.content')), ?) > 0
		ELSE EXISTS (SELECT 1 FROM json_each(e.payload, '$.message.content') c
			WHERE c.type = 'object' AND json_extract(c.value, '$.type') = 'text'
			AND instr(lower(json_extract(c.value, '$.text')), ?) > 0) END))`

// chatActiveAt is the time of a chat's last event. created_at is stored after
// the payload, so without idx_agent_events_session_created every event of the
// session would be read with its payload.
const chatActiveAt = `(SELECT MAX(e.created_at) FROM agent_events e WHERE e.session_id = a.id)`

// listChats runs the chat list query; where selects the chats and is joined to
// "kind = 'chat'" with AND. A non-blank q keeps only the chats that match it.
func listChats(tx *sql.Tx, q, where string, args ...any) ([]model.AgentChat, error) {
	out := []model.AgentChat{}
	match := ""
	if q = strings.ToLower(strings.TrimSpace(q)); q != "" {
		match = chatMatch
		args = append(args, q, q, q, q)
	}
	// A done chat has no "Your turn", but keeps the badges of something
	// happening now (project chat design 4.1). A stopped chat that is not done
	// still has its answer to read, so it keeps "Your turn".
	rows, err := tx.Query(`SELECT id, title, task, state, badge, done, created_at, active_at FROM (
		SELECT a.id, a.title, a.state,
			COALESCE((SELECT sp.prefix || '-' || st.number FROM tasks st JOIN projects sp ON sp.id = st.project_id
			  WHERE st.id = a.subject_task_id), '') AS task,
			CASE WHEN a.done_at <> '' AND `+agentBadge+` = 'your_turn' THEN ''
				ELSE `+agentBadge+` END AS badge,
			a.done_at <> '' AS done,
			a.created_at,
			COALESCE(`+chatActiveAt+`, a.created_at) AS active_at
		FROM agent_sessions a WHERE a.kind = 'chat' AND `+where+`) AS chats`+match+`
		ORDER BY active_at DESC, id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var c model.AgentChat
		var state, created, updated string
		if err := rows.Scan(&c.ID, &c.Title, &c.Task, &state, &c.Badge, &c.Done, &created, &updated); err != nil {
			return nil, err
		}
		c.State = model.AgentState(state)
		if c.CreatedAt, c.UpdatedAt, err = parseTimes(created, updated); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// chatByID returns the session when it is a chat. A task session is
// ErrInvalid: these operations are not for it.
func chatByID(tx *sql.Tx, sessionID string) (*model.AgentSession, error) {
	a, err := agentSessionByID(tx, sessionID)
	if err != nil {
		return nil, err
	}
	if a.Kind != model.AgentKindChat {
		return nil, fmt.Errorf("%w: agent session %s is not a chat", ErrInvalid, sessionID)
	}
	return a, nil
}

// AgentChatProject returns the project of a chat, which its instructions are
// built from.
func (s *Store) AgentChatProject(ctx context.Context, sessionID string) (*model.Project, error) {
	var out *model.Project
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		a, err := chatByID(tx, sessionID)
		if err != nil {
			return err
		}
		if a.ProjectID == "" {
			return fmt.Errorf("%w: agent session %s belongs to no project", ErrNotFound, sessionID)
		}
		out, err = scanProject(tx.QueryRow(`SELECT `+projectCols+` FROM projects WHERE id = ?`, a.ProjectID))
		return notFoundIfNoRows(err, "project of agent session "+sessionID)
	})
	return out, err
}

// AgentSessionProject returns the project of a session of any kind, for the
// instructions a Codex task session gets in place of the plugin's context.
func (s *Store) AgentSessionProject(ctx context.Context, sessionID string) (*model.Project, error) {
	var out *model.Project
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		a, err := agentSessionByID(tx, sessionID)
		if err != nil {
			return err
		}
		if a.ProjectID == "" {
			return fmt.Errorf("%w: agent session %s belongs to no project", ErrNotFound, sessionID)
		}
		out, err = scanProject(tx.QueryRow(`SELECT `+projectCols+` FROM projects WHERE id = ?`, a.ProjectID))
		return notFoundIfNoRows(err, "project of agent session "+sessionID)
	})
	return out, err
}

// RenameAgentChat sets a chat's title.
func (s *Store) RenameAgentChat(ctx context.Context, sessionID, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return fmt.Errorf("%w: a chat title cannot be blank", ErrInvalid)
	}
	// The same limit as a generated title, counted in runes like it.
	if utf8.RuneCountInString(title) > chatTitleMax {
		return fmt.Errorf("%w: a chat title is at most %d characters", ErrInvalid, chatTitleMax)
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := chatByID(tx, sessionID); err != nil {
			return err
		}
		// updated_at is left alone: the list is ordered by activity and a
		// rename is not activity.
		_, err := tx.Exec(`UPDATE agent_sessions SET title = ? WHERE id = ?`, title, sessionID)
		return err
	})
}

// SetAgentChatDone marks a chat done or reopens it. It is not activity, so
// updated_at is left alone. Stopping a live host is the caller's job.
func (s *Store) SetAgentChatDone(ctx context.Context, sessionID string, done bool) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := chatByID(tx, sessionID); err != nil {
			return err
		}
		doneAt := ""
		if done {
			doneAt = nowString()
		}
		_, err := tx.Exec(`UPDATE agent_sessions SET done_at = ? WHERE id = ?`, doneAt, sessionID)
		return err
	})
}

// DeleteAgentChat removes a chat and its events. Stopping a live host is the
// caller's job.
func (s *Store) DeleteAgentChat(ctx context.Context, sessionID string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := chatByID(tx, sessionID); err != nil {
			return err
		}
		// agent_events cascades.
		_, err := tx.Exec(`DELETE FROM agent_sessions WHERE id = ?`, sessionID)
		return err
	})
}

// AgentChatSubject returns the task a chat asks about, or nil when the chat is
// a plain project chat.
func (s *Store) AgentChatSubject(ctx context.Context, sid string) (*model.Task, error) {
	var out *model.Task
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		a, err := chatByID(tx, sid)
		if err != nil {
			return err
		}
		if a.SubjectTaskID == nil {
			return nil
		}
		out, err = taskByID(tx, *a.SubjectTaskID)
		return err
	})
	return out, err
}
