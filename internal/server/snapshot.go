package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/snapshot"
)

// maxImportBytes is far beyond Huma's 1 MiB default: a snapshot holds every
// task, comment and activity row, and the task images as base64.
const maxImportBytes = 2 << 30

// maxImportErrors ends the check of a snapshot that is wrong everywhere.
const maxImportErrors = 100

// importInput has no Body, because Huma would read that into memory as a whole.
type importInput struct{ ctx huma.Context }

// Resolve implements huma.Resolver.
func (in *importInput) Resolve(ctx huma.Context) []error {
	in.ctx = ctx
	return nil
}

// imageSource adds the image files to the tasks of a source.
type imageSource struct {
	snapshot.Source
	s *server
}

func (i imageSource) EachTask(fn func(int, *model.TaskSnapshot) error) error {
	return i.Source.EachTask(func(p int, t *model.TaskSnapshot) error {
		i.s.attachImageData(t)
		return fn(p, t)
	})
}

// exportSnapshot answers with the snapshot. It is written to a file first: the
// database is then read at its own speed and not at that of the client, and an
// error still gets a status.
func (s *server) exportSnapshot(ctx context.Context) (*huma.StreamResponse, error) {
	f, err := spoolFile(s.spoolDir)
	if err != nil {
		return nil, mapErr(err)
	}
	err = s.st.ExportStream(ctx, func(src snapshot.Source) error {
		return snapshot.Write(f, imageSource{src, s})
	})
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = f.Close()
		return nil, mapErr(err)
	}
	return &huma.StreamResponse{Body: func(ctx huma.Context) {
		defer func() { _ = f.Close() }()
		ctx.SetHeader("Content-Type", "application/json")
		if _, err := io.Copy(ctx.BodyWriter(), f); err != nil {
			slog.Warn("send snapshot", "err", err)
			// The status is out already. Cutting the connection is what tells the
			// client that the document is incomplete.
			panic(http.ErrAbortHandler)
		}
	}}, nil
}

// importSnapshot reads the request body into a file, checks all of it, and then
// imports it from there.
func (s *server) importSnapshot(ctx context.Context, registry huma.Registry, req huma.Context) error {
	ct, _, _ := strings.Cut(req.Header("Content-Type"), ";")
	if ct = strings.TrimSpace(ct); ct != "" && !strings.EqualFold(ct, "application/json") {
		return huma.Error415UnsupportedMediaType("the snapshot must be sent as application/json")
	}
	f, n, err := spool(s.spoolDir, req.BodyReader(), maxImportBytes)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return huma.NewError(http.StatusRequestEntityTooLarge, fmt.Sprintf("request body is too large limit=%d bytes", tooLarge.Limit))
		}
		return mapErr(fmt.Errorf("read snapshot: %w", err))
	}
	defer func() { _ = f.Close() }()
	if n == 0 {
		return huma.Error400BadRequest("request body is required")
	}
	if err := checkSnapshot(registry, f); err != nil {
		return err
	}
	src, err := snapshot.Open(f)
	if err != nil {
		return mapErr(fmt.Errorf("read snapshot: %w", err))
	}
	if err := s.st.ImportSource(ctx, src); err != nil {
		return mapErr(err)
	}
	return mapErr(s.writeImageData(src))
}

// errTooManyErrors stops the scan of a snapshot.
var errTooManyErrors = errors.New("too many errors")

// checkSnapshot validates the document in f against the schema of a snapshot,
// and the data of its images against their ids.
func checkSnapshot(registry huma.Registry, f *os.File) error {
	res := &huma.ValidateResult{}
	validate := func(v any, raw json.RawMessage, path string) error {
		var parsed any
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return err
		}
		pb := huma.NewPathBuffer([]byte(path), len(path))
		huma.Validate(registry, registry.Schema(reflect.TypeOf(v), true, ""), pb, huma.ModeWriteToServer, parsed, res)
		return nil
	}
	head, err := snapshot.Scan(f, func(p, i int, raw json.RawMessage) error {
		n := len(res.Errors)
		if err := validate(model.TaskSnapshot{}, raw, fmt.Sprintf("body.projects[%d].tasks[%d]", p, i)); err != nil {
			return err
		}
		if len(res.Errors) >= maxImportErrors {
			return errTooManyErrors
		}
		if len(res.Errors) > n {
			return nil
		}
		var t model.TaskSnapshot
		if err := json.Unmarshal(raw, &t); err != nil {
			// The schema accepts a little more than the decoder, such as a number
			// that does not fit.
			res.Errors = append(res.Errors, &huma.ErrorDetail{Location: fmt.Sprintf("body.projects[%d].tasks[%d]", p, i), Message: err.Error()})
			return nil
		}
		return checkImageData(&t)
	})
	var status huma.StatusError
	switch {
	case errors.Is(err, errTooManyErrors):
	case errors.As(err, &status):
		return err
	case err != nil:
		var read *os.PathError
		if errors.As(err, &read) {
			return mapErr(fmt.Errorf("read snapshot: %w", err))
		}
		return huma.Error400BadRequest("validation failed", &huma.ErrorDetail{Location: "body", Message: err.Error()})
	default:
		if err := validate(model.Snapshot{}, head, "body"); err != nil {
			return mapErr(err)
		}
		if len(res.Errors) == 0 {
			var s model.Snapshot
			if err := json.Unmarshal(head, &s); err != nil {
				res.Errors = append(res.Errors, &huma.ErrorDetail{Location: "body", Message: err.Error()})
			}
		}
	}
	if len(res.Errors) > 0 {
		return huma.Error422UnprocessableEntity("validation failed", res.Errors...)
	}
	return nil
}
