-- +goose Up
-- One row per scheduled export this server tried: when it ran, the file it
-- wrote or why it failed. The schedule works out the next run from it, and
-- the admin's transfer page shows the last outcome. The files themselves
-- live in the export directory, not here.
CREATE TABLE scheduled_exports (
    id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    started_at  timestamptz NOT NULL,
    finished_at timestamptz,
    -- The file's name in the export directory, once it is complete.
    file_name   text        CHECK (file_name <> ''),
    size_bytes  bigint      CHECK (size_bytes >= 0),
    error       text,
    CHECK (finished_at IS NOT NULL OR (file_name IS NULL AND error IS NULL)),
    CHECK (file_name IS NULL OR error IS NULL)
);
CREATE INDEX scheduled_exports_started_at ON scheduled_exports (started_at);

-- +goose Down
DROP TABLE scheduled_exports;
