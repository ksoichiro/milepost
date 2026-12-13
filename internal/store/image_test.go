package store

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

var (
	imgA = strings.Repeat("a", 64) + ".png"
	imgB = strings.Repeat("b", 64) + ".jpg"
	imgC = strings.Repeat("c", 64) + ".webp"
)

func imageIDList(imgs []model.Image) []string {
	out := []string{}
	for _, i := range imgs {
		out = append(out, i.ID)
	}
	return out
}

func TestDescriptionImagesReplaceInOrder(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")
	ids := []string{imgB, imgA, imgB}
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{ImageIDs: &ids})
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got := imageIDList(d.Images); !reflect.DeepEqual(got, []string{imgB, imgA}) {
		t.Fatalf("images = %v, want repeats dropped and order kept", got)
	}
	if d.Images[0].MediaType != "image/jpeg" {
		t.Errorf("media type = %q", d.Images[0].MediaType)
	}
	// Absent keeps, empty removes.
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Title: ptr("y")})
	if d, _ = s.GetTask(t.Context(), id); len(d.Images) != 2 {
		t.Errorf("an update without image_ids changed the images: %v", d.Images)
	}
	none := []string{}
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{ImageIDs: &none})
	if d, _ = s.GetTask(t.Context(), id); len(d.Images) != 0 {
		t.Errorf("images = %v, want none", d.Images)
	}
	acts := activityRows(t, s, "MOD-1")
	if last := acts[len(acts)-1]; last.Field != "images" {
		t.Errorf("last activity = %+v, want an images change", last)
	}
}

func TestImageIDsAreValidated(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	bad := []string{"../etc/passwd"}
	if _, err := s.UpdateTask(t.Context(), "a", mustDisplayID(t, "MOD-1"), model.UpdateTaskInput{ImageIDs: &bad}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad id: %v", err)
	}
	many := make([]string, MaxPartImages+1)
	for i := range many {
		many[i] = strings.Repeat(string(rune('a'+i)), 64) + ".png"
	}
	if _, err := s.AddComment(t.Context(), "a", mustDisplayID(t, "MOD-1"), model.CreateCommentInput{Body: "x", ImageIDs: many}); !errors.Is(err, ErrInvalid) {
		t.Errorf("too many: %v", err)
	}
}

func TestCommentImages(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, "MOD-1")
	c, err := s.AddComment(t.Context(), "a", id, model.CreateCommentInput{Body: "", ImageIDs: []string{imgA}})
	if err != nil {
		t.Fatalf("an image-only comment: %v", err)
	}
	if got := imageIDList(c.Images); !reflect.DeepEqual(got, []string{imgA}) {
		t.Fatalf("images = %v", got)
	}
	if _, err := s.AddComment(t.Context(), "a", id, model.CreateCommentInput{Body: " "}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a blank comment without images: %v", err)
	}
	// An edit that keeps the images may blank the text, one that drops them may not.
	if _, err := s.EditComment(t.Context(), "a", c.ID, model.UpdateCommentInput{Body: ""}); err != nil {
		t.Errorf("blank text with images kept: %v", err)
	}
	none := []string{}
	if _, err := s.EditComment(t.Context(), "a", c.ID, model.UpdateCommentInput{Body: "", ImageIDs: &none}); !errors.Is(err, ErrInvalid) {
		t.Errorf("blank text and no images: %v", err)
	}
	two := []string{imgB, imgC}
	u, err := s.EditComment(t.Context(), "a", c.ID, model.UpdateCommentInput{Body: "t", ImageIDs: &two})
	if err != nil || !reflect.DeepEqual(imageIDList(u.Images), two) {
		t.Fatalf("replace: %v %v", u, err)
	}
	d, _ := s.GetTask(t.Context(), id)
	if got := imageIDList(d.Comments[0].Images); !reflect.DeepEqual(got, two) {
		t.Errorf("GetTask comment images = %v", got)
	}
	ref, err := s.ReferencedImageIDs(t.Context(), task.ID)
	if err != nil || len(ref) != 2 || !ref[imgB] || !ref[imgC] {
		t.Errorf("referenced = %v, %v", ref, err)
	}
	if err := s.DeleteComment(t.Context(), "a", c.ID); err != nil {
		t.Fatal(err)
	}
	if ref, _ = s.ReferencedImageIDs(t.Context(), task.ID); len(ref) != 0 {
		t.Errorf("a deleted comment still owns images: %v", ref)
	}
}

func TestDeleteTaskDropsImageRows(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	ids := []string{imgA}
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{ImageIDs: &ids})
	if err := s.DeleteTask(t.Context(), "a", mustDisplayID(t, "MOD-1")); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM task_images WHERE task_id = ?`, task.ID).Scan(&n); err != nil || n != 0 {
		t.Errorf("rows left = %d, %v", n, err)
	}
}

func TestSnapshotCarriesImages(t *testing.T) {
	t.Parallel()
	src := newTestStore(t)
	mustProject(t, src, "MOD")
	mustTask(t, src, "MOD", model.CreateTaskInput{Title: "x"})
	ids := []string{imgA}
	mustUpdate(t, src, "MOD-1", model.UpdateTaskInput{ImageIDs: &ids})
	if _, err := src.AddComment(t.Context(), "a", mustDisplayID(t, "MOD-1"), model.CreateCommentInput{Body: "c", ImageIDs: []string{imgB}}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ts := snap.Projects[0].Tasks[0]
	if imageIDList(ts.Images)[0] != imgA || imageIDList(ts.Comments[0].Images)[0] != imgB {
		t.Fatalf("snapshot images = %v / %v", ts.Images, ts.Comments[0].Images)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), snap); err != nil {
		t.Fatal(err)
	}
	d, err := dst.GetTask(t.Context(), mustDisplayID(t, "MOD-1"))
	if err != nil || imageIDList(d.Images)[0] != imgA || imageIDList(d.Comments[0].Images)[0] != imgB {
		t.Errorf("imported images = %v / %v, %v", d.Images, d.Comments, err)
	}
}

func TestRefineContextCountsImages(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	ids := []string{imgA}
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{ImageIDs: &ids})
	if _, err := s.AddComment(t.Context(), "a", mustDisplayID(t, "MOD-1"), model.CreateCommentInput{Body: "c", ImageIDs: []string{imgB, imgC}}); err != nil {
		t.Fatal(err)
	}
	_, rc, err := s.StartRefinement(t.Context(), "a", mustDisplayID(t, "MOD-1"))
	if err != nil {
		t.Fatal(err)
	}
	if rc.Images != 1 || len(rc.Comments) != 1 || rc.Comments[0].Images != 2 {
		t.Errorf("context images = %d, comments = %+v", rc.Images, rc.Comments)
	}
	// The ids and the task's internal ID let the refine manager load the files.
	if rc.TaskID == "" || len(rc.ImageIDs) != 1 || rc.ImageIDs[0] != imgA ||
		len(rc.Comments[0].ImageIDs) != 2 || rc.Comments[0].ImageIDs[0] != imgB || rc.Comments[0].ImageIDs[1] != imgC {
		t.Errorf("context image ids = %q %q, task id %q", rc.ImageIDs, rc.Comments[0].ImageIDs, rc.TaskID)
	}
}
