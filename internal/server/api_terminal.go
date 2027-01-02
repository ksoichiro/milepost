package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/terminal"
)

const (
	terminalsPath = "/api/v1/terminals"
	// terminalHostPrefix holds the endpoints that the token of a terminal opens.
	terminalHostPrefix = "/api/v1/terminal-host/"

	terminalTokenReason  = "Terminals require a server token"
	terminalUnconfigured = "Terminals are not available on this server"
	terminalForPersons   = "Only a person can use a terminal"
	terminalUnauthorized = "missing or invalid terminal token"

	terminalBodyLimit = 1 << 20
	// terminalInputLimit is the most that one request types, enough for a paste.
	terminalInputLimit = 256 << 10
	maxTerminalWait    = time.Minute
	// terminalCheck is how often a stream looks whether the host still answers.
	// It also keeps proxies from closing a quiet stream.
	terminalCheck = 10 * time.Second
)

type terminalIDKey struct{}

// terminalAuth is the authentication of the hosts of terminals. Like
// runnerAuth it takes one kind of token only. 410 is how a host learns that its
// terminal is over, also when it ended while the host was unreachable.
func terminalAuth(st *store.Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !model.IsTerminalToken(token) {
				writeProblem(w, http.StatusUnauthorized, "Unauthorized", terminalUnauthorized)
				return
			}
			id, err := st.TerminalByToken(r.Context(), token)
			switch {
			case errors.Is(err, store.ErrTerminalEnded):
				writeProblem(w, http.StatusGone, "Gone", err.Error())
				return
			case errors.Is(err, store.ErrNotFound):
				writeProblem(w, http.StatusUnauthorized, "Unauthorized", terminalUnauthorized)
				return
			case err != nil:
				slog.Error("check terminal token", "err", err)
				writeProblem(w, http.StatusInternalServerError, "Internal Server Error", "internal server error")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), terminalIDKey{}, id)))
		})
	}
}

// terminalFrom returns the terminal the request was authenticated as. The MCP
// tools call the API behind the authentication, so it is checked here again.
func (s *server) terminalFrom(ctx context.Context) (string, *terminal.Hub, error) {
	id, _ := ctx.Value(terminalIDKey{}).(string)
	if id == "" {
		return "", nil, huma.Error401Unauthorized(terminalUnauthorized)
	}
	if s.agent == nil || s.agent.Terminals() == nil {
		return "", nil, huma.Error503ServiceUnavailable(terminalUnconfigured)
	}
	return id, s.agent.Terminals(), nil
}

// terminalGate returns the manager, or why terminals cannot be used. A terminal
// runs any command, so there is no exception for stub agents as in agentGate.
func (s *server) terminalGate() (*agent.Manager, error) {
	if !s.hasToken {
		return nil, huma.Error403Forbidden(terminalTokenReason)
	}
	if s.agent == nil || s.agent.Terminals() == nil {
		return nil, huma.Error503ServiceUnavailable(terminalUnconfigured)
	}
	return s.agent, nil
}

// terminalWriteGate is terminalGate for what starts, types into or ends one.
func (s *server) terminalWriteGate(actor, agentHeader string) (*agent.Manager, error) {
	m, err := s.terminalGate()
	if err == nil && !isHumanActor(actor, agentHeader) {
		err = huma.Error403Forbidden(terminalForPersons)
	}
	return m, err
}

type terminalList struct {
	Available bool             `json:"available"`
	Reason    string           `json:"reason,omitempty" doc:"Why terminals are not available"`
	Terminals []model.Terminal `json:"terminals" doc:"The open ones"`
}

type terminalInput struct {
	Data []byte `json:"data,omitempty" maxLength:"349528" doc:"What is typed, in base64"`
	Cols int    `json:"cols,omitempty" minimum:"0" maximum:"1000"`
	Rows int    `json:"rows,omitempty" minimum:"0" maximum:"1000"`
}

type (
	terminalListOutput  struct{ Body terminalList }
	terminalOutput      struct{ Body *model.Terminal }
	createTerminalInput struct {
		Actor string `header:"X-Milepost-Actor"`
		Agent string `header:"X-Milepost-Agent"`
		Body  model.TerminalOpen
	}
	terminalInputInput struct {
		ID    string `path:"id"`
		Actor string `header:"X-Milepost-Actor"`
		Agent string `header:"X-Milepost-Agent"`
		Body  terminalInput
	}
	endTerminalInput struct {
		ID    string `path:"id"`
		Actor string `header:"X-Milepost-Actor"`
		Agent string `header:"X-Milepost-Agent"`
	}
	terminalPollInput    struct{ Body model.TerminalPoll }
	terminalPollOutput   struct{ Body model.TerminalPollReply }
	terminalOutputInput  struct{ Body model.TerminalOutput }
	terminalOutputOutput struct{ Body model.TerminalOutputReply }
	terminalExitInput    struct{ Body model.TerminalExit }
)

func (s *server) registerTerminals(api huma.API, r chi.Router) {
	tags := []string{"terminals"}

	huma.Register(api, huma.Operation{OperationID: "list-terminals", Method: http.MethodGet,
		Path: terminalsPath, Summary: "List the open terminals, and whether terminals are available", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*terminalListOutput, error) {
			out := &terminalListOutput{Body: terminalList{Terminals: []model.Terminal{}}}
			m, err := s.terminalGate()
			if err != nil {
				_, out.Body.Reason = problemOf(err)
				return out, nil
			}
			out.Body.Available = true
			out.Body.Terminals, err = m.OpenTerminals(ctx)
			return out, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "create-terminal", Method: http.MethodPost,
		Path: terminalsPath, Summary: "Open a shell in the worktree of a session or in the repository of a project",
		Description: "503 has the reason when the machine cannot open one now.", Tags: tags, DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *createTerminalInput) (*terminalOutput, error) {
			m, err := s.terminalWriteGate(in.Actor, in.Agent)
			if err != nil {
				return nil, err
			}
			t, err := m.OpenTerminal(ctx, actorFrom(in.Actor), in.Body)
			return &terminalOutput{Body: t}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "send-terminal-input", Method: http.MethodPost,
		Path: terminalsPath + "/{id}/input", Summary: "Type into a terminal, or set its size", Tags: tags,
		MaxBodyBytes: terminalBodyLimit},
		func(ctx context.Context, in *terminalInputInput) (*struct{}, error) {
			m, err := s.terminalWriteGate(in.Actor, in.Agent)
			if err != nil {
				return nil, err
			}
			t, err := s.st.Terminal(ctx, in.ID)
			switch {
			case err != nil:
				return nil, mapErr(err)
			case t.State == model.TerminalEnded:
				return nil, huma.Error409Conflict("The terminal has ended")
			case len(in.Body.Data) > terminalInputLimit:
				return nil, huma.Error422UnprocessableEntity("Too much at once")
			case len(in.Body.Data) == 0 && (in.Body.Cols == 0 || in.Body.Rows == 0):
				return nil, huma.Error422UnprocessableEntity("Give data, or cols and rows")
			}
			err = m.Terminals().Send(in.ID, model.TerminalEvent{Data: in.Body.Data, Cols: in.Body.Cols, Rows: in.Body.Rows})
			if errors.Is(err, terminal.ErrNotListening) {
				return nil, huma.Error503ServiceUnavailable("The machine does not answer, so nothing more can be typed")
			}
			return nil, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "end-terminal", Method: http.MethodDelete,
		Path: terminalsPath + "/{id}", Summary: "End a terminal and what runs in it", Tags: tags},
		func(ctx context.Context, in *endTerminalInput) (*struct{}, error) {
			m, err := s.terminalWriteGate(in.Actor, in.Agent)
			if err != nil {
				return nil, err
			}
			return nil, mapErr(m.CloseTerminal(ctx, in.ID, "Ended by you"))
		})

	// On the router for the same reason as the stream of a session.
	r.Get(terminalsPath+"/{id}/stream", s.streamTerminal)

	s.registerTerminalHost(api)
}

// registerTerminalHost mounts what the host of a terminal calls. The terminal is
// the one its token belongs to.
func (s *server) registerTerminalHost(api huma.API) {
	tags := []string{"terminal-host"}

	huma.Register(api, huma.Operation{OperationID: "poll-terminal", Method: http.MethodPost,
		Path: terminalHostPrefix + "poll", Summary: "Wait for what was typed into the terminal",
		Description: "410 means that the terminal has ended.", Tags: tags},
		func(ctx context.Context, in *terminalPollInput) (*terminalPollOutput, error) {
			id, hub, err := s.terminalFrom(ctx)
			if err != nil {
				return nil, err
			}
			if err := s.st.StartedTerminal(ctx, id); err != nil {
				return nil, mapErr(err)
			}
			wait, cancel := context.WithTimeout(ctx, min(time.Duration(in.Body.Wait)*time.Second, maxTerminalWait))
			defer cancel()
			return &terminalPollOutput{Body: hub.Poll(wait, id, in.Body)}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "send-terminal-output", Method: http.MethodPost,
		Path: terminalHostPrefix + "output", Summary: "Hand over what the terminal printed", Tags: tags,
		MaxBodyBytes: terminalBodyLimit},
		func(ctx context.Context, in *terminalOutputInput) (*terminalOutputOutput, error) {
			id, hub, err := s.terminalFrom(ctx)
			if err != nil {
				return nil, err
			}
			return &terminalOutputOutput{Body: hub.Output(id, in.Body)}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "exit-terminal", Method: http.MethodPost,
		Path: terminalHostPrefix + "exit", Summary: "Say that the shell is over", Tags: tags},
		func(ctx context.Context, in *terminalExitInput) (*struct{}, error) {
			id, _, err := s.terminalFrom(ctx)
			if err != nil {
				return nil, err
			}
			s.agent.TerminalExited(ctx, id, in.Body)
			return nil, nil
		})
}

// streamTerminal serves the output from offset on as Server-Sent Events. Each
// "output" has the offset of its first byte, so the browser sees a gap, and the
// offset to go on from as its ID. "old" marks output from before this request:
// the browser must not answer what programs asked the terminal in it, since that
// was answered then. "terminal" has the state when it changed, and
// the last one is the end.
func (s *server) streamTerminal(w http.ResponseWriter, r *http.Request) {
	m, err := s.terminalGate()
	if err != nil {
		status, reason := problemOf(err)
		writeProblem(w, status, http.StatusText(status), reason)
		return
	}
	var offset int64
	if v := r.URL.Query().Get("offset"); v != "" {
		if offset, err = strconv.ParseInt(v, 10, 64); err != nil || offset < 0 {
			writeProblem(w, http.StatusUnprocessableEntity, "Unprocessable Entity", "offset must be a non-negative integer")
			return
		}
	}
	ctx, id := r.Context(), chi.URLParam(r, "id")
	t, err := s.st.Terminal(ctx, id)
	if err != nil {
		status, reason := problemOf(mapErr(err))
		writeProblem(w, status, http.StatusText(status), reason)
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	// What a terminal prints is not kept anywhere, caches included.
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	write := func(frame string) bool {
		_, err := w.Write([]byte(frame))
		return err == nil && rc.Flush() == nil
	}
	var last model.Terminal
	state := func(t *model.Terminal) bool {
		t.Silent = t.State != model.TerminalEnded && m.TerminalSilent(id)
		if reflect.DeepEqual(*t, last) {
			return write(": ping\n\n")
		}
		last = *t
		b, err := json.Marshal(t)
		return err == nil && write("event: terminal\ndata: "+string(b)+"\n\n")
	}
	w.WriteHeader(http.StatusOK)
	hub := m.Terminals()
	if t.State != model.TerminalEnded {
		defer hub.Watch(id)()
	}
	if !state(t) || t.State == model.TerminalEnded {
		return
	}
	printed := hub.Printed(id)
	for next := time.Now().Add(terminalCheck); ctx.Err() == nil; {
		wait, cancel := context.WithDeadline(ctx, next)
		from, data, ended := hub.Next(wait, id, offset)
		cancel()
		if len(data) > 0 {
			offset = from + int64(len(data))
			b, err := json.Marshal(struct {
				Offset int64  `json:"offset"`
				Data   []byte `json:"data"`
				Old    bool   `json:"old,omitempty"`
			}{from, data, from < printed})
			if err != nil || !write(fmt.Sprintf("id: %d\nevent: output\ndata: %s\n\n", offset, b)) {
				return
			}
		}
		// The end comes after the last output.
		over := ended && len(data) == 0
		if over || !time.Now().Before(next) {
			next = time.Now().Add(terminalCheck)
			if t, err = s.st.Terminal(ctx, id); err != nil || !state(t) || over {
				return
			}
		}
	}
}
