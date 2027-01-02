package client

import (
	"context"
	"net/http"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// Terminal is the API of the host of a terminal. Its token opens nothing else.
type Terminal struct{ c *Client }

// NewTerminal returns the API at baseURL for the terminal the token belongs to.
func NewTerminal(baseURL, token string) *Terminal { return &Terminal{New(baseURL, "", token)} }

// WithHTTPClient returns a copy that sends its requests through hc.
func (t *Terminal) WithHTTPClient(hc *http.Client) *Terminal {
	return &Terminal{t.c.WithHTTPClient(hc)}
}

// terminalTimeout bounds one call, a poll has its wait on top.
const terminalTimeout = 15 * time.Second

func (t *Terminal) post(ctx context.Context, timeout time.Duration, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return t.c.do(ctx, http.MethodPost, "/api/v1/terminal-host/"+path, nil, in, out)
}

// Poll waits for what was typed.
func (t *Terminal) Poll(ctx context.Context, in model.TerminalPoll) (*model.TerminalPollReply, error) {
	var out model.TerminalPollReply
	if err := t.post(ctx, terminalTimeout+time.Duration(in.Wait)*time.Second, "poll", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Output hands over what was printed.
func (t *Terminal) Output(ctx context.Context, in model.TerminalOutput) (*model.TerminalOutputReply, error) {
	var out model.TerminalOutputReply
	if err := t.post(ctx, terminalTimeout, "output", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Exit says that the shell is over.
func (t *Terminal) Exit(ctx context.Context, in model.TerminalExit) error {
	return t.post(ctx, terminalTimeout, "exit", in, nil)
}
