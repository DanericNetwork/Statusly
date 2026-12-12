-- +goose Up
-- One row with this instance's id, made once by this migration. An export
-- names the instance it came from, so a later move or transfer can tell
-- instances apart. The id never leaves with an export's data: a restored
-- server keeps its own.
CREATE TABLE instance (
    singleton  boolean     PRIMARY KEY DEFAULT true CHECK (singleton),
    id         uuid        NOT NULL DEFAULT gen_random_uuid(),
    created_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO instance DEFAULT VALUES;

-- +goose Down
DROP TABLE instance;
