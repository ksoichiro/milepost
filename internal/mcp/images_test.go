package mcp_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/client"
	milepostmcp "github.com/ksoichiro/milepost/internal/mcp"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

func newImageSession(t *testing.T) (*mcp.ClientSession, *client.Client) {
	t.Helper()
	ctx := context.Background()
	st, err := storetest.Open(ctx, filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	c := client.NewInProcess(server.New(st, server.Options{Version: "test", TaskImages: images.NewTaskStore(t.TempDir())}), "tester")
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Module"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateTask(ctx, "MOD", model.CreateTaskInput{Title: "x"}); err != nil {
		t.Fatal(err)
	}
	t1, t2 := mcp.NewInMemoryTransports()
	ss, err := milepostmcp.NewServer(c, "test").Connect(ctx, t1, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, c
}

// upload stores n distinct PNG-like images on MOD-1 and returns their ids.
func upload(t *testing.T, c *client.Client, n int) []string {
	t.Helper()
	var ids []string
	for i := 0; i < n; i++ {
		data := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), byte(i))
		info, err := c.UploadTaskImage(context.Background(), "MOD-1", data)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, info.ID)
	}
	return ids
}

func TestGetTaskReturnsImagesAsContent(t *testing.T) {
	cs, c := newImageSession(t)
	ctx := context.Background()
	ids := upload(t, c, 2)
	desc := ids[:1]
	if _, err := c.UpdateTask(ctx, "MOD-1", model.UpdateTaskInput{ImageIDs: &desc}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddComment(ctx, "MOD-1", model.CreateCommentInput{Body: "look", ImageIDs: ids[1:]}); err != nil {
		t.Fatal(err)
	}
	res := call(t, cs, "get_task", map[string]any{"id": "MOD-1"})
	if len(res.Content) != 3 {
		t.Fatalf("content = %d blocks, want text and 2 images", len(res.Content))
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(tc.Text, ids[0]) || !strings.Contains(tc.Text, ids[1]) {
		t.Fatalf("text does not list the image ids: %+v", res.Content[0])
	}
	for i, c := range res.Content[1:] {
		im, ok := c.(*mcp.ImageContent)
		if !ok || im.MIMEType != "image/png" || len(im.Data) == 0 {
			t.Errorf("block %d = %+v", i+1, c)
		}
	}
}

func TestGetTaskCapsImages(t *testing.T) {
	cs, c := newImageSession(t)
	ids := upload(t, c, 9)
	for i := 0; i < 2; i++ {
		part := ids[i*5 : min(len(ids), i*5+5)]
		if i == 0 {
			if _, err := c.UpdateTask(context.Background(), "MOD-1", model.UpdateTaskInput{ImageIDs: &part}); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if _, err := c.AddComment(context.Background(), "MOD-1", model.CreateCommentInput{Body: "more", ImageIDs: part}); err != nil {
			t.Fatal(err)
		}
	}
	res := call(t, cs, "get_task", map[string]any{"id": "MOD-1"})
	if len(res.Content) != 1+8 {
		t.Fatalf("content = %d blocks, want text and 8 images", len(res.Content))
	}
	if tc := res.Content[0].(*mcp.TextContent); !strings.Contains(tc.Text, "1 attached image(s) are not shown") {
		t.Errorf("text lacks the omitted note:\n%s", tc.Text)
	}
}

// writeImages writes n distinct PNG-like files and returns their paths.
func writeImages(t *testing.T, n int, salt byte) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i := 0; i < n; i++ {
		p := filepath.Join(dir, "img"+string(rune('a'+i))+".png")
		data := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), salt, byte(i))
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

func TestAddCommentWithImages(t *testing.T) {
	cs, c := newImageSession(t)
	ctx := context.Background()
	// Images alone, with no body, make a comment.
	call(t, cs, "add_comment", map[string]any{"id": "MOD-1", "images": writeImages(t, 2, 1)})
	d, err := c.GetTask(ctx, "MOD-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Comments) != 1 || len(d.Comments[0].Images) != 2 {
		t.Fatalf("comments = %+v", d.Comments)
	}
	// A body-only comment works as before.
	call(t, cs, "add_comment", map[string]any{"id": "MOD-1", "body": "plain"})
	if cms, _ := c.ListComments(ctx, "MOD-1"); len(cms) != 2 || len(cms[1].Images) != 0 {
		t.Fatalf("comments = %+v", cms)
	}
}

func TestUpdateCommentAppendsImages(t *testing.T) {
	cs, c := newImageSession(t)
	ctx := context.Background()
	first := writeImages(t, 1, 1)
	cm, err := c.AddCommentWithImages(ctx, "MOD-1", "text", first)
	if err != nil {
		t.Fatal(err)
	}
	call(t, cs, "update_comment", map[string]any{"comment_id": cm.ID, "task_id": "MOD-1", "images": writeImages(t, 1, 2)})
	cms, _ := c.ListComments(ctx, "MOD-1")
	if len(cms[0].Images) != 2 || cms[0].Body != "text" || cms[0].Images[0].ID != cm.Images[0].ID {
		t.Fatalf("comment = %+v", cms[0])
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "update_comment", Arguments: map[string]any{
		"comment_id": cm.ID, "images": writeImages(t, 1, 3)}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Error("images without task_id should be an error")
	}
}

func TestUpdateTaskAppendsImages(t *testing.T) {
	cs, c := newImageSession(t)
	ctx := context.Background()
	call(t, cs, "update_task", map[string]any{"id": "MOD-1", "images": writeImages(t, 1, 1)})
	call(t, cs, "update_task", map[string]any{"id": "MOD-1", "body": "desc", "images": writeImages(t, 1, 2)})
	d, err := c.GetTask(ctx, "MOD-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Images) != 2 || d.Body == nil || *d.Body != "desc" {
		t.Fatalf("task = %+v", d)
	}
}
