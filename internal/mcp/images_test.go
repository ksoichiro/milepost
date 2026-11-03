package mcp_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ksoichiro/fuda/internal/agent/images"
	"github.com/ksoichiro/fuda/internal/client"
	fudamcp "github.com/ksoichiro/fuda/internal/mcp"
	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/server"
	"github.com/ksoichiro/fuda/internal/store"
)

func newImageSession(t *testing.T) (*mcp.ClientSession, *client.Client) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "fuda.db"))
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
	ss, err := fudamcp.NewServer(c, "test").Connect(ctx, t1, nil)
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
