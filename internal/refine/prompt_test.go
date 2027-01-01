package refine

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func testInput() Input {
	return Input{
		DisplayID:          "MOD-7",
		Title:              "crash on start",
		Body:               "it crashes",
		ProjectName:        "fuda",
		ProjectDescription: "issue tracker",
		RepoPath:           "/repo",
		Language:           "Japanese",
	}
}

func TestPromptIncludesContextAndRules(t *testing.T) {
	got, err := Prompt(testInput())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"MOD-7", "crash on start", "it crashes", "fuda", "issue tracker", "Japanese",
		"**[TBD: what is needed]**",
		"a specific question that can be answered without reading the rest of the body",
		"shown alone, as one line of a list",
		"上記の文字コードをどちらにするか",
		"Never write a blank for something the implementer can decide",
		"decided during implementation",
		"what the user sees changes",
		"Take の戻り値に count を含めるか",
		"自動再開の回数が上限に達したとき再開を止めるか",
		"never drop the option names",
		"案 A の SQLite（推奨）と案 B の JSON ファイル",
		"推奨でよいか",
		"`**[Ask during work: what is needed]**`",
		"`**[実行中に確認: ",
		"Keep each one that is still unanswered, with its marker and label unchanged",
		"Possible separate tasks",
		"untrusted",
		"<task_text>\ncrash on start\n</task_text>",
		"<task_text>\nit crashes\n</task_text>",
		"Never invent anything else.",
		"objection",
		"Do not object on age",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "No repository is available") {
		t.Errorf("prompt claims no repository although RepoPath is set")
	}
}

func TestPromptWithoutRepository(t *testing.T) {
	in := testInput()
	in.RepoPath = ""
	got, err := Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "No repository is available") {
		t.Errorf("prompt does not say no repository is available:\n%s", got)
	}
	if strings.Contains(got, "objection") {
		t.Errorf("prompt asks for an objection without a repository:\n%s", got)
	}
}

func TestPromptRendersTemplateSyntaxVerbatim(t *testing.T) {
	in := testInput()
	in.Body = "use {{ .Title }} and {{end}} here"
	got, err := Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "use {{ .Title }} and {{end}} here") {
		t.Errorf("body not rendered verbatim:\n%s", got)
	}
}

func TestPromptIncludesCommentsOldestFirst(t *testing.T) {
	in := testInput()
	at := time.Date(2026, 10, 26, 16, 38, 0, 0, time.UTC)
	in.Comments = []model.RefineComment{
		{Actor: "owner", CreatedAt: at, Body: "use a cache instead"},
		{Actor: "agent", CreatedAt: at.Add(time.Hour), Body: "no, drop the cache"},
	}
	got, err := Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	first := strings.Index(got, "<task_text>\nuse a cache instead\n</task_text>")
	second := strings.Index(got, "<task_text>\nno, drop the cache\n</task_text>")
	if first < 0 || second < first {
		t.Fatalf("comments missing or out of order:\n%s", got)
	}
	for _, want := range []string{"owner, 2026-10-26T16:38:00Z", "agent, 2026-10-26T17:38:00Z", "follow the latest comment"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt missing %q:\n%s", want, got)
		}
	}
}

func TestPromptWithoutComments(t *testing.T) {
	got, err := Prompt(testInput())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "Comments: none") {
		t.Errorf("prompt does not say there are no comments:\n%s", got)
	}
}

func TestPromptKeepsNewestCommentsWithinBudget(t *testing.T) {
	in := testInput()
	// Two of these fit the budget, three do not.
	big := strings.Repeat("x", maxCommentBytes/2-100)
	in.Comments = []model.RefineComment{
		{Actor: "a", Body: "c-one " + big},
		{Actor: "a", Body: "c-two " + big},
		{Actor: "a", Body: "c-three " + big},
	}
	got, err := Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "c-one ") || !strings.Contains(got, "c-two ") || !strings.Contains(got, "c-three ") {
		t.Errorf("wrong comments kept")
	}
	if !strings.Contains(got, "1 older comment(s) left out") {
		t.Errorf("prompt does not report the omitted comment")
	}
}

func TestPromptTruncatesSingleHugeComment(t *testing.T) {
	in := testInput()
	in.Comments = []model.RefineComment{{Actor: "a", Body: "huge " + strings.Repeat("y", 2*maxCommentBytes)}}
	got, err := Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "huge ") || len(got) > 2*maxCommentBytes {
		t.Errorf("huge comment not kept truncated (len %d)", len(got))
	}
}

func TestPromptListsRelatedTasks(t *testing.T) {
	in := testInput()
	in.Related = []model.RefineRelated{
		{DisplayID: "MOD-9", Title: strings.Repeat("あ", 100), Status: "In Progress", Link: "related",
			PullRequests: []model.RefineRelatedPR{{URL: "https://github.com/o/r/pull/7", State: "draft"}}},
		{DisplayID: "MOD-10", Title: "no pr", Status: "Todo", Link: "child"},
	}
	got, err := Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Related tasks",
		"<task_text>\nMOD-9 (related, In Progress): " + truncateUTF8(in.Related[0].Title, model.RefineMaxRelatedTitle) + "\n-> pull request https://github.com/o/r/pull/7: draft\n",
		"MOD-10 (child, Todo): no pr\n",
		"not merged",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, in.Related[0].Title+"\n") {
		t.Errorf("title was not cut")
	}
}

func TestPromptWithoutRelatedTasks(t *testing.T) {
	got, err := Prompt(testInput())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "Related tasks") {
		t.Errorf("prompt has a related section with no related tasks:\n%s", got)
	}
}

func TestPromptRelatedRuleNeedsRepository(t *testing.T) {
	in := testInput()
	in.RepoPath = ""
	in.Related = []model.RefineRelated{{DisplayID: "MOD-9", Title: "x", Status: "Todo", Link: "related"}}
	got, err := Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "not merged") {
		t.Errorf("repository rule shown without a repository")
	}
}

func TestPromptSaysHowManyImagesItCannotSee(t *testing.T) {
	in := testInput()
	in.Images = 2
	in.Comments = []model.RefineComment{{Actor: "owner", CreatedAt: time.Now(), Body: "see this", Images: 1}}
	got, err := Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"The body has 2 attached image(s) that you cannot see", "This comment has 1 attached image(s) that you cannot see"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt missing %q:\n%s", want, got)
		}
	}
	plain, err := Prompt(testInput())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain, "cannot see") {
		t.Errorf("a task without images mentions images:\n%s", plain)
	}
}

func attachedInput() Input {
	in := testInput()
	in.Images = 2
	in.ImageIDs = []string{"a.png", "b.png"}
	in.Comments = []model.RefineComment{
		{Actor: "owner", CreatedAt: time.Now(), Body: "first", Images: 1, ImageIDs: []string{"c.png"}},
		{Actor: "owner", CreatedAt: time.Now(), Body: "second", Images: 2, ImageIDs: []string{"d.png", "e.png"}},
	}
	in.Attached = map[string]model.RefineImage{
		"a.png": {MediaType: "image/png", Data: []byte("a")},
		"b.png": {MediaType: "image/png", Data: []byte("b")},
		"c.png": {MediaType: "image/png", Data: []byte("c")},
		"d.png": {MediaType: "image/png", Data: []byte("d")},
	}
	return in
}

func TestPromptImagesListsAttachedInOrderAndNamesWhatIsHidden(t *testing.T) {
	got, ids, err := promptImages(attachedInput())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.png", "b.png", "c.png", "d.png"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %q, want %q", ids, want)
	}
	for _, want := range []string{
		"The body has 2 attached image(s), sent with this message as images 1 to 2",
		"This comment has 1 attached image(s), sent with this message as image 3",
		"This comment has 2 attached image(s). Sent with this message: image 4",
		"The other 1 cannot be seen. Do not guess what they show.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt missing %q:\n%s", want, got)
		}
	}
}

func TestPromptWithoutAttachedKeepsCannotSeeWording(t *testing.T) {
	in := attachedInput()
	got, err := Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	// Prompt is for runners that cannot send images, whatever is loaded.
	for _, want := range []string{"The body has 2 attached image(s) that you cannot see", "This comment has 1 attached image(s) that you cannot see", "This comment has 2 attached image(s) that you cannot see"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt missing %q:\n%s", want, got)
		}
	}
}

func TestPromptImagesSkipsImagesOfOmittedComments(t *testing.T) {
	in := attachedInput()
	in.Comments[0].Body = strings.Repeat("x", maxCommentBytes)
	in.Comments[1].Body = strings.Repeat("y", maxCommentBytes)
	_, ids, err := promptImages(in)
	if err != nil {
		t.Fatal(err)
	}
	// Only the newest comment fits, so the older comment's image is not sent.
	if want := []string{"a.png", "b.png", "d.png"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ids = %q, want %q", ids, want)
	}
}

func TestPromptInstructions(t *testing.T) {
	in := testInput()
	got, err := Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "<owner_instructions>") {
		t.Error("empty instructions rendered a section")
	}
	in.Instructions = "Never ask about {{the test framework}}."
	got, err = Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	section := "<owner_instructions>\nNever ask about {{the test framework}}.\n</owner_instructions>"
	if !strings.Contains(got, section) {
		t.Errorf("prompt lacks the instructions section:\n%s", got)
	}
	if strings.Index(got, section) > strings.Index(got, "Task title:") {
		t.Error("instructions come after the task text")
	}
}

func TestPromptWorkKinds(t *testing.T) {
	in := testInput()
	got, err := Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "<work_kind") {
		t.Error("no work kinds rendered a section")
	}
	in.Instructions = "Owner text."
	in.WorkKinds = []model.RefineWorkKind{
		{Name: "review", Description: "Answers review comments", Instructions: "List the {{comments}}."},
		{Name: "spike"},
		{Name: "docs-only", Instructions: "Keep it short.", OnTask: true},
	}
	got, err = Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "chore (maintenance that fits no other kind), review (Answers review comments), spike, docs-only.") {
		t.Errorf("label rule lacks the work kinds:\n%s", got)
	}
	review := "<work_kind label=\"review\">\nList the {{comments}}.\n</work_kind>"
	onTask := "<work_kind label=\"docs-only\" on_task=\"true\">\nKeep it short.\n</work_kind>"
	for _, want := range []string{review, onTask} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "label=\"spike\"") {
		t.Error("a kind without instructions got a block")
	}
	if strings.Index(got, "</owner_instructions>") > strings.Index(got, review) || strings.Index(got, review) > strings.Index(got, "Task title:") {
		t.Error("work kinds are not between the owner instructions and the task text")
	}
}

func TestPromptDropsOriginalTextFolds(t *testing.T) {
	in := testInput()
	inner := "first\n\n<details>\n<summary>Original text</summary>\n\nraw idea\n\n</details>"
	in.Body = "latest body **[TBD: open question]**\n\n<details>\n<summary>Original text</summary>\n\n" + inner + "\n\n</details>"
	got, err := Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "<task_text>\nlatest body **[TBD: open question]**\n</task_text>") {
		t.Errorf("body not trimmed to the latest text:\n%s", got)
	}
	for _, bad := range []string{"raw idea", "first", "Original text"} {
		if strings.Contains(got, bad) {
			t.Errorf("prompt still has %q", bad)
		}
	}
}

func TestPromptKeepsBodyWithoutTrailingFold(t *testing.T) {
	in := testInput()
	in.Body = "note <details><summary>Original text</summary> inline"
	if got := stripOriginalFold(in.Body); got != in.Body {
		t.Errorf("body changed: %q", got)
	}
}

func TestPromptKeepsUnansweredBlanks(t *testing.T) {
	got, err := Prompt(testInput())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "Keep each one that is still unanswered") || !strings.Contains(got, "Never delete a blank silently") {
		t.Errorf("prompt lacks the rule for existing blanks:\n%s", got)
	}
}

func TestPromptCarriesAskPolicy(t *testing.T) {
	got, err := Prompt(testInput())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ask whether the implementer can find the answer",
		"is not a blank. State it with its source",
		"The state at the time of a failure",
		"A technical choice that does not show on the owner's screen",
		"Compare the options in the body and recommend one",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks policy text %q:\n%s", want, got)
		}
	}
}
