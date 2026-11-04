-- +goose Up
-- Images attached to a task description or to one of its comments. The files
-- live outside the database (<data dir>/task-images/<task id>/<image id>); this
-- table says which part owns which image. comment_id is '' for the description.
CREATE TABLE task_images (
    task_id    TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    comment_id TEXT NOT NULL DEFAULT '',
    image_id   TEXT NOT NULL,
    position   INTEGER NOT NULL,
    PRIMARY KEY (task_id, comment_id, image_id)
);

-- +goose Down
DROP TABLE task_images;
