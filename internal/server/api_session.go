package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

const (
	hostTokenHeader = "X-Milepost-Host-Token"
	agentHeader     = "X-Milepost-Agent"

	sessionUnauthorized = "missing or invalid session token"
	sessionClosed       = "This is not open to an agent session on a runner"
)

// sessionScope says what a session token may do with a route.
type sessionScope int

const (
	// scopeRead opens the route for every project.
	scopeRead sessionScope = iota + 1
	// scopeOwn opens it for the token's own session.
	scopeOwn
	// scopeHost is scopeOwn for a request that has to carry the host token too.
	scopeHost
	// The next ones open it when the project of what the path names lists the
	// runner. A task may be created in the Inbox as well.
	scopeProject
	scopeNewTask
	scopeTask
	scopeComment
	scopeMilestone
	// scopeChatTask is scopeTask, and open for the task an Ask chat is about
	// wherever that is: an idea is worked out in the Inbox, which lists no
	// runner, and leaves it from there.
	scopeChatTask
	// scopeProjectChat opens the route for an Ask chat of a project.
	scopeProjectChat
	// scopeRefused is a route an MCP tool calls, refused with its own reason.
	scopeRefused
)

type sessionRoute struct {
	method, pattern string
	scope           sessionScope
	// reason is the answer of scopeRefused and of scopeProjectChat to others.
	reason string
}

// sessionRoutes is what a session token opens, by method and path. Everything
// else is closed: project settings hold a command that a shell runs, and an
// agent on a runner must not start work on the server's own machine. A new
// endpoint stays closed until it is added here on purpose.
var sessionRoutes = []sessionRoute{
	{"GET", "/api/v1/agent-sessions/{sid}/host", scopeOwn, ""},
	{"POST", "/api/v1/agent-sessions/{sid}/events", scopeHost, ""},
	{"GET", "/api/v1/agent-sessions/{sid}/commands", scopeHost, ""},
	{"POST", "/api/v1/agent-sessions/{sid}/commands/{cid}/ack", scopeHost, ""},
	{"POST", "/api/v1/agent-sessions/{sid}/commands/{cid}/fail", scopeHost, ""},
	{"POST", "/api/v1/agent-sessions/{sid}/images", scopeHost, ""},
	{"GET", "/api/v1/agent-sessions/{sid}/images/{id}", scopeOwn, ""},
	{"POST", "/api/v1/agent-sessions/{sid}/restart", scopeOwn, ""},

	{"GET", "/api/v1/projects", scopeRead, ""},
	{"GET", "/api/v1/projects/{prefix}", scopeRead, ""},
	{"GET", "/api/v1/projects/{prefix}/labels", scopeRead, ""},
	{"GET", "/api/v1/projects/{prefix}/milestones", scopeRead, ""},
	{"GET", "/api/v1/projects/{prefix}/moved-out", scopeRead, ""},
	{"GET", "/api/v1/projects/{prefix}/statuses", scopeRead, ""},
	{"GET", "/api/v1/projects/{prefix}/task-types", scopeRead, ""},
	{"GET", "/api/v1/milestones/{id}", scopeRead, ""},
	{"GET", "/api/v1/tasks", scopeRead, ""},
	{"GET", "/api/v1/tasks/{id}", scopeRead, ""},
	{"GET", "/api/v1/tasks/{id}/comments", scopeRead, ""},
	{"GET", "/api/v1/tasks/{id}/descendants", scopeRead, ""},
	{"GET", "/api/v1/tasks/{id}/images/{image}", scopeRead, ""},
	{"GET", "/api/v1/search", scopeRead, ""},
	{"GET", "/api/v1/work-kinds", scopeRead, ""},
	// The MCP server reads the default language from it.
	{"GET", "/api/v1/refine/status", scopeRead, ""},

	{"POST", "/api/v1/projects/{prefix}/tasks", scopeNewTask, ""},
	{"POST", "/api/v1/projects/{prefix}/milestones", scopeProject, ""},
	{"PATCH", "/api/v1/milestones/{id}", scopeMilestone, ""},
	{"DELETE", "/api/v1/milestones/{id}", scopeMilestone, ""},
	{"POST", "/api/v1/milestones/{id}/move", scopeMilestone, ""},
	{"PATCH", "/api/v1/tasks/{id}", scopeChatTask, ""},
	{"POST", "/api/v1/tasks/{id}/move", scopeTask, ""},
	// The handler checks the target project, which is in the body.
	{"POST", "/api/v1/tasks/{id}/project", scopeChatTask, ""},
	{"POST", "/api/v1/tasks/{id}/comments", scopeChatTask, ""},
	{"PATCH", "/api/v1/comments/{id}", scopeComment, ""},
	{"DELETE", "/api/v1/comments/{id}", scopeComment, ""},
	// An image shows only once an update or a comment names it.
	{"POST", "/api/v1/tasks/{id}/images", scopeChatTask, ""},
	{"POST", "/api/v1/tasks/{id}/relations", scopeTask, ""},
	{"DELETE", "/api/v1/tasks/{id}/relations/{other}", scopeTask, ""},
	{"POST", "/api/v1/tasks/{id}/pull-requests", scopeTask, ""},
	{"DELETE", "/api/v1/tasks/{id}/pull-requests/{pr_id}", scopeTask, ""},
	{"POST", "/api/v1/tasks/{id}/branches", scopeTask, ""},
	{"DELETE", "/api/v1/tasks/{id}/branches/{branch_id}", scopeTask, ""},

	// Only what it takes to turn an idea into a project, on this runner. The
	// general ones below stay refused for every session.
	{"POST", "/api/v1/project-launches", scopeProjectChat, "On a runner only an Ask chat can do this, other agent sessions cannot create projects. Ask the owner to do it."},

	{"POST", "/api/v1/projects", scopeRefused, "An agent session on a runner cannot create projects. Ask the owner to do it."},
	{"PATCH", "/api/v1/projects/{prefix}", scopeRefused, "An agent session on a runner cannot change project settings. Ask the owner to do it."},
	{"POST", "/api/v1/projects/{prefix}/repository", scopeRefused, "An agent session on a runner cannot create repositories. Ask the owner to do it."},
	{"DELETE", "/api/v1/tasks/{id}", scopeRefused, "An agent session on a runner cannot delete tasks. Ask the owner to do it."},
}

// matchSessionRoute returns the route of a request and the first parameter of
// its path, which names what the request is about.
func matchSessionRoute(method, path string) (route sessionRoute, param string, ok bool) {
	got := strings.Split(path, "/")
next:
	for _, rt := range sessionRoutes {
		want := strings.Split(rt.pattern, "/")
		if rt.method != method || len(want) != len(got) {
			continue
		}
		param = ""
		for i, w := range want {
			switch {
			case strings.HasPrefix(w, "{"):
				if got[i] == "" {
					continue next
				}
				if param == "" {
					param = got[i]
				}
			case w != got[i]:
				continue next
			}
		}
		return rt, param, true
	}
	return sessionRoute{}, "", false
}

type runnerSessionKey struct{}

// sessionAuth is the authentication of a request with a session token.
func sessionAuth(st *store.Store, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status, reason := checkSession(st, r)
		if status != 0 {
			writeProblem(w, status, http.StatusText(status), reason)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// checkSession returns the status and reason of a refusal, or 0. It puts the
// session into the context and the agent header, so that the rules for the
// session's kind apply whether or not the caller named it.
func checkSession(st *store.Store, r *http.Request) (int, string) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	sess, err := st.RunnerSessionByToken(r.Context(), token)
	ended := errors.Is(err, store.ErrSessionTokenEnded)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusUnauthorized, sessionUnauthorized
	case err != nil && !ended:
		slog.Error("check session token", "err", err)
		return http.StatusInternalServerError, "internal server error"
	}
	// An escaped path would be split here differently from the router. No route
	// above needs one.
	if r.URL.RawPath != "" {
		return http.StatusForbidden, sessionClosed
	}
	route, param, ok := matchSessionRoute(r.Method, r.URL.Path)
	own := ok && (route.scope == scopeOwn || route.scope == scopeHost)
	switch {
	case ended && own && param == sess.SessionID:
		// 410 is how a host learns that it has to stop.
		return http.StatusGone, err.Error()
	case ended:
		return http.StatusUnauthorized, err.Error()
	case !ok:
		return http.StatusForbidden, sessionClosed
	}
	if id := r.Header.Get(agentHeader); id != "" && id != sess.SessionID {
		return http.StatusForbidden, "The session token belongs to another session"
	}
	if status, reason := checkSessionScope(st, r, sess, route, param); status != 0 {
		return status, reason
	}
	r.Header.Set(agentHeader, sess.SessionID)
	*r = *r.WithContext(context.WithValue(r.Context(), runnerSessionKey{}, sess))
	return 0, ""
}

func checkSessionScope(st *store.Store, r *http.Request, sess store.RunnerSession, route sessionRoute, param string) (int, string) {
	var err error
	switch route.scope {
	case scopeRead:
	case scopeOwn, scopeHost:
		if param != sess.SessionID {
			return http.StatusForbidden, "The session token belongs to another session"
		}
		if route.scope == scopeHost && r.Header.Get(hostTokenHeader) == "" {
			return http.StatusForbidden, "A host on a runner has to send " + hostTokenHeader
		}
	case scopeProject:
		err = st.CheckRunnerWrite(r.Context(), sess.RunnerID, store.TargetProject, param)
	case scopeNewTask:
		err = checkNewTaskProject(r.Context(), st, sess, param)
	case scopeTask:
		err = st.CheckRunnerWrite(r.Context(), sess.RunnerID, store.TargetTask, param)
	case scopeComment:
		err = st.CheckRunnerWrite(r.Context(), sess.RunnerID, store.TargetComment, param)
	case scopeMilestone:
		err = st.CheckRunnerWrite(r.Context(), sess.RunnerID, store.TargetMilestone, param)
	case scopeChatTask:
		err = st.CheckRunnerWrite(r.Context(), sess.RunnerID, store.TargetTask, param)
		if errors.Is(err, store.ErrForbidden) {
			if own, aerr := st.IsChatAbout(r.Context(), sess.SessionID, param); aerr != nil || own {
				err = aerr
			}
		}
	case scopeProjectChat:
		var is bool
		if is, err = st.IsProjectChat(r.Context(), sess.SessionID); err == nil && !is {
			return http.StatusForbidden, route.reason
		}
	case scopeRefused:
		return http.StatusForbidden, route.reason
	default:
		return http.StatusForbidden, sessionClosed
	}
	if err != nil {
		return problemOf(mapErr(err))
	}
	return 0, ""
}

// checkNewTaskProject allows a task to get into a project that lists the
// session's runner, and into the Inbox.
func checkNewTaskProject(ctx context.Context, st *store.Store, sess store.RunnerSession, prefix string) error {
	err := st.CheckRunnerWrite(ctx, sess.RunnerID, store.TargetProject, prefix)
	if !errors.Is(err, store.ErrForbidden) {
		return err
	}
	p, perr := st.GetProject(ctx, prefix)
	if perr != nil {
		return perr
	}
	if p.Inbox {
		return nil
	}
	return err
}

// allowTargetProject checks the project a request names in its body. It allows
// everything for a request without a session token.
func (s *server) allowTargetProject(ctx context.Context, prefix string) error {
	sess, ok := ctx.Value(runnerSessionKey{}).(store.RunnerSession)
	if !ok {
		return nil
	}
	return checkNewTaskProject(ctx, s.st, sess, prefix)
}

// useRunnerPath puts the path on the session's runner into repo_path, for a
// request with a session token. Agents find the project of their checkout by
// it, and the path on the server's machine means nothing to them.
func useRunnerPath(ctx context.Context, p *model.Project, paths map[string]store.ProjectRunnerPaths) {
	sess, ok := ctx.Value(runnerSessionKey{}).(store.RunnerSession)
	if !ok {
		return
	}
	p.RepoPath = nil
	for _, rp := range paths[p.Prefix] {
		if rp.RunnerID == sess.RunnerID {
			path := rp.Path
			p.RepoPath = &path
		}
	}
}
