package refine

import (
	"bytes"
	_ "embed"
	"text/template"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
)

//go:embed prompt.tmpl
var promptTmpl string

// The task text reaches the template as data, never as template source, so a
// body containing "{{" is printed as is.
var prompt = template.Must(template.New("prompt").Parse(promptTmpl))

// maxCommentBytes bounds the comment text in one prompt. A task can collect
// many comments, and each run pays for every byte of them.
const maxCommentBytes = 64 << 10

type promptComment struct {
	Actor  string
	At     string
	Body   string
	Images int
}

// promptData shadows Input.Comments with the comments that fit the budget.
type promptData struct {
	Input
	Comments []promptComment
	Omitted  int
	// Related has the titles cut to model.RefineMaxRelatedTitle.
	Related []model.RefineRelated
}

// Prompt renders the instructions and the task text that go to claude on stdin.
func Prompt(in Input) (string, error) {
	d := promptData{Input: in}
	d.Comments, d.Omitted = newestComments(in)
	d.Related = make([]model.RefineRelated, len(in.Related))
	for i, r := range in.Related {
		r.Title = truncateUTF8(r.Title, model.RefineMaxRelatedTitle)
		d.Related[i] = r
	}
	var buf bytes.Buffer
	if err := prompt.Execute(&buf, d); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// newestComments keeps the newest comments that fit maxCommentBytes, oldest
// first, and returns how many older ones were left out. The newest comment is
// the latest direction, so it is kept truncated rather than dropped.
func newestComments(in Input) ([]promptComment, int) {
	used, i := 0, len(in.Comments)
	for i > 0 && used+len(in.Comments[i-1].Body) <= maxCommentBytes {
		i--
		used += len(in.Comments[i].Body)
	}
	kept := in.Comments[i:]
	out := make([]promptComment, 0, len(kept)+1)
	if len(kept) == 0 && i > 0 {
		c := in.Comments[i-1]
		c.Body = truncateUTF8(c.Body, maxCommentBytes)
		out = append(out, promptComment{Actor: c.Actor, At: c.CreatedAt.UTC().Format(time.RFC3339), Body: c.Body, Images: c.Images})
		i--
	}
	for _, c := range kept {
		out = append(out, promptComment{Actor: c.Actor, At: c.CreatedAt.UTC().Format(time.RFC3339), Body: c.Body, Images: c.Images})
	}
	return out, i
}
