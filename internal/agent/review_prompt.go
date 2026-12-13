package agent

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"text/template"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

//go:embed review_prompt.tmpl
var reviewPromptText string

var reviewPromptTemplate = template.Must(template.New("review").Parse(reviewPromptText))

// ReviewPrompt prepares the editable first message for an independent review.
func ReviewPrompt(project *model.Project, defaultLanguage string, task *model.Task, session *model.AgentSession) string {
	language := defaultLanguage
	if project.RefineLanguage != nil && *project.RefineLanguage != "" {
		language = *project.RefineLanguage
	}
	if language == "" {
		language = "the language the owner writes in"
	}
	var out bytes.Buffer
	_ = reviewPromptTemplate.Execute(&out, struct {
		Language string
		Task     *model.Task
		Session  *model.AgentSession
	}{language, task, session})
	return out.String()
}

// ReviewPromptForSession renders a prompt for a task's own unfinished session.
func (m *Manager) ReviewPromptForSession(ctx context.Context, id model.DisplayID, sid string) (string, error) {
	task, err := m.st.GetTask(ctx, id)
	if err != nil {
		return "", err
	}
	session, err := m.st.GetAgentSession(ctx, sid)
	if err != nil {
		return "", err
	}
	if session.TaskID == nil || *session.TaskID != task.ID || session.Kind != model.AgentKindTask || session.State == model.AgentFinished {
		return "", fmt.Errorf("%w: session is not an unfinished session of this task", store.ErrInvalid)
	}
	project, err := m.st.GetProject(ctx, task.Prefix)
	if err != nil {
		return "", err
	}
	return ReviewPrompt(project, m.cfg.DefaultLanguage, &task.Task, session), nil
}
