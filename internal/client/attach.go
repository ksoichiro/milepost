package client

import (
	"context"
	"fmt"
	"os"

	"github.com/ksoichiro/milepost/internal/model"
)

// The helpers below serve the CLI and the MCP tools, which attach local image
// files. Images are a list on the description or comment (not inline
// Markdown), so each helper uploads the files and then names the ids in the
// write. Edits append to the images the part already has, because the API
// replaces the list and a caller adding one picture must not drop the rest.

// UploadTaskImageFiles uploads the files to the task and returns the image ids
// in the order of paths.
func (c *Client) UploadTaskImageFiles(ctx context.Context, id string, paths []string) ([]string, error) {
	ids := make([]string, 0, len(paths))
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read image: %w", err)
		}
		info, err := c.UploadTaskImage(ctx, id, data)
		if err != nil {
			return nil, fmt.Errorf("upload %s: %w", p, err)
		}
		ids = append(ids, info.ID)
	}
	return ids, nil
}

func imageIDs(imgs []model.Image) []string {
	ids := make([]string, 0, len(imgs))
	for _, im := range imgs {
		ids = append(ids, im.ID)
	}
	return ids
}

// AddCommentWithImages adds a comment and attaches the image files to it. The
// body may be empty when there are images.
func (c *Client) AddCommentWithImages(ctx context.Context, id, body string, paths []string) (*model.Comment, error) {
	ids, err := c.UploadTaskImageFiles(ctx, id, paths)
	if err != nil {
		return nil, err
	}
	return c.AddComment(ctx, id, model.CreateCommentInput{Body: body, ImageIDs: ids})
}

// EditCommentAppendingImages rewrites a comment and appends the image files to
// the ones it has. taskID is the display ID of the comment's task, which names
// where the files are uploaded. A nil body keeps the current one.
func (c *Client) EditCommentAppendingImages(ctx context.Context, taskID, commentID string, body *string, paths []string) (*model.Comment, error) {
	comments, err := c.ListComments(ctx, taskID)
	if err != nil {
		return nil, err
	}
	var cur *model.Comment
	for i := range comments {
		if comments[i].ID == commentID {
			cur = &comments[i]
			break
		}
	}
	if cur == nil {
		return nil, fmt.Errorf("comment %s is not on %s", commentID, taskID)
	}
	uploaded, err := c.UploadTaskImageFiles(ctx, taskID, paths)
	if err != nil {
		return nil, err
	}
	in := model.UpdateCommentInput{Body: cur.Body}
	if body != nil {
		in.Body = *body
	}
	ids := append(imageIDs(cur.Images), uploaded...)
	in.ImageIDs = &ids
	return c.EditComment(ctx, commentID, in)
}

// UpdateTaskAppendingImages applies in and appends the image files to the
// images of the description.
func (c *Client) UpdateTaskAppendingImages(ctx context.Context, id string, in model.UpdateTaskInput, paths []string) (*model.Task, error) {
	if len(paths) == 0 {
		return c.UpdateTask(ctx, id, in)
	}
	cur, err := c.GetTask(ctx, id)
	if err != nil {
		return nil, err
	}
	uploaded, err := c.UploadTaskImageFiles(ctx, id, paths)
	if err != nil {
		return nil, err
	}
	ids := append(imageIDs(cur.Images), uploaded...)
	in.ImageIDs = &ids
	return c.UpdateTask(ctx, id, in)
}
