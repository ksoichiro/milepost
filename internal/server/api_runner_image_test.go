package server_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// A runner reads only the images its job shows, and only while it holds it.
func TestRunnerJobImage(t *testing.T) {
	t.Parallel()
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "milepost.db"))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", Token: "secret", TaskImages: images.NewTaskStore(t.TempDir())}))
	t.Cleanup(func() { ts.Close(); _ = st.Close() })
	c := client.New(ts.URL, "tester", "secret").WithHTTPClient(testHTTPClient(t))
	ctx := t.Context()
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Module"}); err != nil {
		t.Fatal(err)
	}
	task, err := c.CreateTask(ctx, "MOD", model.CreateTaskInput{Title: "x"})
	if err != nil {
		t.Fatal(err)
	}
	img, err := c.UploadTaskImage(ctx, "MOD-1", testPNG)
	if err != nil {
		t.Fatal(err)
	}
	r := connectRunner(t, ts.URL, c, "studio")
	if _, err := c.SetDefaultRunners(ctx, []string{"studio"}); err != nil {
		t.Fatal(err)
	}
	const other = "0000000000000000000000000000000000000000000000000000000000000000.png"
	rc := model.PackRefineContext(model.RefineContext{TaskID: task.ID, ImageIDs: []string{img.ID, other}, Attached: map[string]model.RefineImage{img.ID: {}}})
	if _, _, err := st.EnqueueRunnerJob(ctx, model.RunnerJobSpec{Key: "k/1", Kind: model.RunnerJobAISort, Tool: "codex",
		Payload: model.RunnerAIPayload{Backend: "codex", Context: &rc}}); err != nil {
		t.Fatal(err)
	}
	out, err := r.Claim(ctx, model.RunnerClaimRequest{InstanceID: "i1", Class: model.RunnerClassAI, Slots: 1}, 0)
	if err != nil || len(out.Jobs) != 1 {
		t.Fatalf("claim = %+v, %v", out, err)
	}
	j := out.Jobs[0]
	data, mt, err := r.Image(ctx, j.ID, j.ClaimToken, img.ID)
	if err != nil || mt != "image/png" || !bytes.Equal(data, testPNG) {
		t.Errorf("image: %d bytes, %q, %v", len(data), mt, err)
	}
	_, _, err = r.Image(ctx, j.ID, j.ClaimToken, other)
	wantStatus(t, "an image the job does not show", err, http.StatusNotFound)
	if err := r.Report(ctx, j.ID, model.RunnerJobReport{ClaimToken: j.ClaimToken, Outcome: model.RunnerOutcomeFailure, Error: "x"}); err != nil {
		t.Fatal(err)
	}
	_, _, err = r.Image(ctx, j.ID, j.ClaimToken, img.ID)
	wantStatus(t, "an image after the claim", err, http.StatusConflict)
}
