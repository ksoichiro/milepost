package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
)

const (
	// maxToolImages and maxToolImageBytes cap what one get_task call returns, so
	// a task with many screenshots does not flood the agent's context.
	maxToolImages     = 8
	maxToolImageBytes = 8 << 20
)

// taskImages fetches the images of a task as MCP image content: the
// description's first, then each comment's in order. The second result is a
// note for the text when some images were left out.
func taskImages(ctx context.Context, c *client.Client, d *model.TaskDetail) ([]mcp.Content, string) {
	var refs []model.Image
	refs = append(refs, d.Images...)
	for _, cm := range d.Comments {
		refs = append(refs, cm.Images...)
	}
	var out []mcp.Content
	used, left := 0, 0
	for _, im := range refs {
		if len(out) >= maxToolImages {
			left++
			continue
		}
		data, mt, err := c.FetchTaskImage(ctx, d.DisplayID, im.ID)
		if err != nil || used+len(data) > maxToolImageBytes {
			left++
			continue
		}
		used += len(data)
		if mt == "" {
			mt = im.MediaType
		}
		out = append(out, &mcp.ImageContent{Data: data, MIMEType: mt})
	}
	if left == 0 {
		return out, ""
	}
	return out, fmt.Sprintf("\n%d attached image(s) are not shown here (limit of %d images or %d MiB, or the file could not be read).\n",
		left, maxToolImages, maxToolImageBytes>>20)
}

// renderImages lists image IDs under the text they belong to, in the order the
// image content follows.
func renderImages(imgs []model.Image) string {
	if len(imgs) == 0 {
		return ""
	}
	ids := make([]string, len(imgs))
	for i, im := range imgs {
		ids[i] = im.ID
	}
	return "\nAttached images (also returned as image content): " + strings.Join(ids, ", ") + "\n"
}
