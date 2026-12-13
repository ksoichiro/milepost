package refine

import (
	"bytes"
	_ "embed"
	"fmt"
	"strings"
	"text/template"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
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
	ids    []string
	// ImageNote says what the run can see of the comment's images ("" for none).
	ImageNote string
}

// promptData shadows Input.Comments with the comments that fit the budget.
type promptData struct {
	Input
	Comments []promptComment
	Omitted  int
	// Related has the titles cut to model.RefineMaxRelatedTitle.
	Related []model.RefineRelated
	// BodyImageNote is promptComment.ImageNote for the body.
	BodyImageNote string
	// WorkKindRules are the work kinds that have refine instructions.
	WorkKindRules []model.RefineWorkKind
	// Policy is askPolicy, shown to every project.
	Policy string
}

// Prompt renders the instructions and the task text for a runner that cannot
// send images, so every image is reported as not visible.
func Prompt(in Input) (string, error) {
	text, _, err := render(in, false)
	return text, err
}

// promptImages renders the prompt for a runner that sends the loaded images
// along with the text. ids are those images in the order the prompt numbers
// them: the body's, then the shown comments'.
func promptImages(in Input) (string, []string, error) {
	return render(in, true)
}

func render(in Input, attach bool) (string, []string, error) {
	in.Body = stripOriginalFold(in.Body)
	d := promptData{Input: in, Policy: askPolicy}
	d.Comments, d.Omitted = newestComments(in)
	var ids []string
	note := func(subject string, total int, want []string) string {
		var shown []string
		if attach {
			for _, id := range want {
				if _, ok := in.Attached[id]; ok {
					shown = append(shown, id)
				}
			}
		}
		from := len(ids) + 1
		ids = append(ids, shown...)
		return imageNote(subject, len(shown), total-len(shown), from)
	}
	d.BodyImageNote = note("The body", in.Images, in.ImageIDs)
	for i := range d.Comments {
		d.Comments[i].ImageNote = note("This comment", d.Comments[i].Images, d.Comments[i].ids)
	}
	for _, k := range in.WorkKinds {
		if k.Instructions != "" {
			d.WorkKindRules = append(d.WorkKindRules, k)
		}
	}
	d.Related = make([]model.RefineRelated, len(in.Related))
	for i, r := range in.Related {
		r.Title = truncateUTF8(r.Title, model.RefineMaxRelatedTitle)
		d.Related[i] = r
	}
	var buf bytes.Buffer
	if err := prompt.Execute(&buf, d); err != nil {
		return "", nil, err
	}
	return buf.String(), ids, nil
}

// imageNote says how many of a part's images the run can see. shown images
// travel with the message as images from, from+1, ...; hidden ones cannot be
// seen. It returns "" for a part without images.
func imageNote(subject string, shown, hidden, from int) string {
	switch {
	case shown == 0 && hidden == 0:
		return ""
	case shown == 0:
		return fmt.Sprintf("%s has %d attached image(s) that you cannot see. Do not guess what they show.", subject, hidden)
	}
	r := fmt.Sprintf("image %d", from)
	if shown > 1 {
		r = fmt.Sprintf("images %d to %d", from, from+shown-1)
	}
	if hidden == 0 {
		return fmt.Sprintf("%s has %d attached image(s), sent with this message as %s, in order.", subject, shown, r)
	}
	return fmt.Sprintf("%s has %d attached image(s). Sent with this message: %s. The other %d cannot be seen. Do not guess what they show.", subject, shown+hidden, r, hidden)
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
		out = append(out, promptComment{Actor: c.Actor, At: c.CreatedAt.UTC().Format(time.RFC3339), Body: c.Body, Images: c.Images, ids: c.ImageIDs})
		i--
	}
	for _, c := range kept {
		out = append(out, promptComment{Actor: c.Actor, At: c.CreatedAt.UTC().Format(time.RFC3339), Body: c.Body, Images: c.Images, ids: c.ImageIDs})
	}
	return out, i
}

// originalFoldStart opens the fold that applying a proposal appends (see
// appliedBody in the store).
const originalFoldStart = "<details>\n<summary>Original text</summary>"

// stripOriginalFold drops the trailing Original text fold from a body. The
// fold holds the text of an earlier round, so the model would mix stale text
// into the new proposal and copy the fold's blanks along. Nothing is lost:
// applying the new proposal keeps the whole current body in a new fold. Folds
// nest after repeated Refine runs, and the outermost one holds the rest, so
// cutting at the first start removes them all.
func stripOriginalFold(body string) string {
	i := strings.Index(body, originalFoldStart)
	if i < 0 || !strings.HasSuffix(strings.TrimSpace(body), "</details>") {
		return body
	}
	return strings.TrimRight(body[:i], " \t\r\n")
}
