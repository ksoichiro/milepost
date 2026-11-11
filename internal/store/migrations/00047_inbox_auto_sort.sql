-- +goose Up
-- inbox_auto_sort: whether the server sorts the inbox's tasks on its own once
-- they have not been edited for [sort] delay (inbox design 5.4).
ALTER TABLE projects ADD COLUMN inbox_auto_sort INTEGER NOT NULL DEFAULT 1;

-- Sign-in retry of an automatic sort, as on refinements: the retry time, and
-- when the sign-in failures began (empty until the first one).
ALTER TABLE inbox_sorts ADD COLUMN sign_in_retry_at TEXT;
ALTER TABLE inbox_sorts ADD COLUMN sign_in_since TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE inbox_sorts DROP COLUMN sign_in_since;
ALTER TABLE inbox_sorts DROP COLUMN sign_in_retry_at;
ALTER TABLE projects DROP COLUMN inbox_auto_sort;
