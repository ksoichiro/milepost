package refine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// The codex schemas are strict: OpenAI structured outputs reject an object that
// leaves a property out of "required" or allows extra ones. So the objection and label are
// required but nullable, where the claude schema leaves it optional.
const (
	codexOutputJSON = `{"type":"object","properties":{"title":{"type":"string"},"body":{"type":"string"},"objection":{"type":["object","null"],"properties":{"kind":{"type":"string"},"reason":{"type":"string"}},"required":["kind","reason"],"additionalProperties":false},"label":{"type":["string","null"]}},"required":["title","body","objection","label"],"additionalProperties":false}`
	codexCheckJSON  = `{"type":"object","properties":{"rewrites":{"type":"array","items":{"type":"object","properties":{"index":{"type":"integer"},"label":{"type":"string"}},"required":["index","label"],"additionalProperties":false}}},"required":["rewrites"],"additionalProperties":false}`
)

const reasonCodexAuth = "Codex is not signed in. Run `codex login` on the server machine and sign in with ChatGPT."

// CodexRunner runs the codex binary at Path. It is the Codex counterpart of
// ClaudeRunner and is chosen with refine.backend.
type CodexRunner struct {
	Path    string
	Timeout time.Duration
	// ProbeTimeout bounds CheckModel. Zero means defaultProbeTimeout.
	ProbeTimeout time.Duration
}

// argv is pinned by a test. --ignore-user-config and --ignore-rules keep the
// owner's config.toml (MCP servers, profiles) out while auth still comes from
// CODEX_HOME, and the read-only sandbox stops the run from writing. Unlike
// claude's --restricted, the sandbox does not confine reads to workDir. An empty
// model leaves the choice to Codex and an empty schemaPath drops the schema.
// The prompt arrives on stdin ("-"), never in argv.
func (r CodexRunner) argv(model, workDir, schemaPath, outPath string) []string {
	args := []string{
		"exec", "--ephemeral", "--skip-git-repo-check",
		"--ignore-user-config", "--ignore-rules",
		"-s", "read-only", "--json",
		"-C", workDir,
	}
	if schemaPath != "" {
		args = append(args, "--output-schema", schemaPath)
	}
	args = append(args, "-o", outPath)
	if model != "" {
		args = append(args, "-m", model)
	}
	return append(args, "-")
}

// Run executes codex in workDir with the prompt on stdin.
func (r CodexRunner) Run(ctx context.Context, in Input, workDir string) (Output, error) {
	text, err := Prompt(in)
	if err != nil {
		return Output{}, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	msg, err := r.exec(ctx, in.Model, workDir, codexOutputJSON, text, r.Timeout, cancelledRefine, codexModelReason(in.Model))
	if err != nil {
		return Output{}, err
	}
	return parseProposal(msg)
}

// CheckModel runs a minimal prompt with the model in an empty temporary
// directory. The returned error is always an *Error.
func (r CodexRunner) CheckModel(ctx context.Context, name string) error {
	dir, err := os.MkdirTemp("", "milepost-probe-")
	if err != nil {
		return &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	timeout := r.ProbeTimeout
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}
	unknown := "Codex cannot use model " + strconv.Quote(name) + ". Check the name against the models your ChatGPT plan offers."
	_, err = r.exec(ctx, name, dir, "", probePrompt, timeout, cancelledProbe, unknown)
	return err
}

// CheckBlanks asks codex, in an empty temporary directory, to rewrite the
// labels that cannot stand alone. The returned error is always an *Error.
func (r CodexRunner) CheckBlanks(ctx context.Context, in CheckInput) (map[int]string, error) {
	text, err := checkPrompt(in)
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	dir, err := os.MkdirTemp("", "milepost-check-")
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	msg, err := r.exec(ctx, in.Model, dir, codexCheckJSON, text, checkTimeout, cancelledRefine, codexModelReason(in.Model))
	if err != nil {
		return nil, err
	}
	return parseRewrites(msg)
}

// exec runs codex and returns its last message. The schema and the message file
// live in their own temporary directory, not in workDir, so a refine run never
// leaves files in the repository it reads.
func (r CodexRunner) exec(ctx context.Context, name, workDir, schema, stdin string, timeout time.Duration, cancelReason, unknownModelReason string) (json.RawMessage, error) {
	return r.execOpt(ctx, false, name, workDir, schema, stdin, timeout, cancelReason, unknownModelReason)
}

// readArgv is argv with the owner's config.toml applied (no
// --ignore-user-config), for the read step of an inbox sort, which needs the
// owner's MCP servers and network settings. The read-only sandbox stays.
func (r CodexRunner) readArgv(model, workDir, schemaPath, outPath string) []string {
	return slices.DeleteFunc(r.argv(model, workDir, schemaPath, outPath), func(a string) bool { return a == "--ignore-user-config" })
}

// execOpt is exec, with userConfig choosing readArgv over argv.
func (r CodexRunner) execOpt(ctx context.Context, userConfig bool, name, workDir, schema, stdin string, timeout time.Duration, cancelReason, unknownModelReason string) (json.RawMessage, error) {
	tmp, err := os.MkdirTemp("", "milepost-codex-")
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	schemaPath := ""
	if schema != "" {
		schemaPath = filepath.Join(tmp, "schema.json")
		if err := os.WriteFile(schemaPath, []byte(schema), 0o600); err != nil {
			return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
		}
	}
	outPath := filepath.Join(tmp, "last-message.txt")
	argv := r.argv(name, workDir, schemaPath, outPath)
	if userConfig {
		argv = r.readArgv(name, workDir, schemaPath, outPath)
	}
	p, err := execBinary(ctx, r.Path, "codex", argv, stdin, workDir, timeout, cancelReason, &capBuffer{})
	if err != nil {
		return nil, err
	}
	if e := classifyCodex(p.exit, p.stdout, p.stderr, p.timedOut, timeout, unknownModelReason); e != nil {
		return nil, e
	}
	msg, err := os.ReadFile(outPath) //nolint:gosec // path is inside our own temporary directory
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonCodexInvalidOutput}
	}
	if schema == "" {
		return nil, nil
	}
	return json.RawMessage(bytes.TrimSpace(msg)), nil
}

const reasonCodexInvalidOutput = "Codex returned output milepost could not read."

// codexModelReason is the reason for a model that codex rejects while refining.
// An empty name means codex rejected its own default.
func codexModelReason(name string) string {
	if name == "" {
		return "Codex cannot use its default model. Set Refine model in Preferences, or refine.model in config.toml."
	}
	return "Codex cannot use model " + strconv.Quote(name) + ". Change Refine model in Preferences, or refine.model in config.toml."
}

// classifyCodex maps a finished codex process to a failure kind, or nil when
// the run succeeded. codex --json reports a failed turn as a turn.failed event
// on stdout; the patterns come from the samples in testdata.
func classifyCodex(exitCode int, stdout, stderr []byte, timedOut bool, timeout time.Duration, unknownModelReason string) *Error {
	if timedOut {
		return &Error{Kind: model.RefineErrorTimeout, Reason: "Took longer than " + formatDuration(timeout) + ".", Detail: timeoutDetail(stdout, stderr)}
	}
	if msg := codexFailure(stdout); msg != "" {
		lower := strings.ToLower(msg)
		switch {
		case strings.Contains(lower, "401") || strings.Contains(lower, "unauthorized") || strings.Contains(lower, "not logged in"):
			return &Error{Kind: model.RefineErrorAuth, Reason: reasonCodexAuth}
		case strings.Contains(lower, "model") && (strings.Contains(lower, "not supported") || strings.Contains(lower, "not found") || strings.Contains(lower, "does not exist")):
			return &Error{Kind: model.RefineErrorAPI, Reason: unknownModelReason}
		case usageLimitText.MatchString(msg):
			return &Error{Kind: model.RefineErrorUsageLimit, Reason: "Codex usage limit reached. (" + msg + ")"}
		default:
			return &Error{Kind: model.RefineErrorAPI, Reason: msg}
		}
	}
	if exitCode == 0 {
		return nil
	}
	detail := string(stderr)
	if detail == "" {
		detail = string(stdout)
	}
	return &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: detail}
}

// codexFailure returns the message of the last turn.failed event, or "".
func codexFailure(stdout []byte) string {
	msg := ""
	sc := bufio.NewScanner(bytes.NewReader(stdout))
	sc.Buffer(nil, maxCapture)
	for sc.Scan() {
		var ev struct {
			Type  string `json:"type"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) == nil && ev.Type == "turn.failed" {
			msg = ev.Error.Message
		}
	}
	return msg
}
