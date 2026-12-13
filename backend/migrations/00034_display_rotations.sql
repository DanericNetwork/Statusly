-- +goose Up
-- A rotation: one screen that shows several displays in turn, each for its
-- own number of seconds. It has its own address and access, by the same
-- rules as a display's: a public rotation shows only public displays.
-- stop_on_problem keeps the screen on a display that shows a problem
-- until it is resolved. Its slugs are apart from the displays'.
CREATE TABLE display_rotations (
    id              bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    slug            text        NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$'),
    name            text        NOT NULL CHECK (name <> '' AND char_length(name) <= 100),
    access          text        NOT NULL CHECK (access IN ('public', 'token')),
    stop_on_problem boolean     NOT NULL,
    created_at      timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL
);

-- The displays of a rotation, in order, each shown for seconds. The items
-- are replaced as a whole, so positions are 0, 1, 2, ... A display is in a
-- rotation at most once; deleting it takes it out of every rotation.
CREATE TABLE display_rotation_items (
    rotation_id bigint  NOT NULL REFERENCES display_rotations (id) ON DELETE CASCADE,
    position    integer NOT NULL CHECK (position >= 0),
    display_id  bigint  NOT NULL REFERENCES displays (id) ON DELETE CASCADE,
    seconds     integer NOT NULL CHECK (seconds BETWEEN 5 AND 3600),
    PRIMARY KEY (rotation_id, position),
    UNIQUE (rotation_id, display_id)
);
CREATE INDEX display_rotation_items_display ON display_rotation_items (display_id);

-- The tokens that open a rotation whose access is 'token', as
-- display_tokens do for a display: only the SHA-256 is kept, and revoking
-- one deletes its row.
CREATE TABLE display_rotation_tokens (
    id           bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    rotation_id  bigint      NOT NULL REFERENCES display_rotations (id) ON DELETE CASCADE,
    label        text        NOT NULL CHECK (label <> '' AND char_length(label) <= 100),
    token_hash   bytea       NOT NULL UNIQUE CHECK (length(token_hash) = 32),
    created_at   timestamptz NOT NULL,
    last_used_at timestamptz
);
CREATE INDEX display_rotation_tokens_rotation ON display_rotation_tokens (rotation_id);

-- +goose Down
DROP TABLE display_rotation_tokens;
DROP TABLE display_rotation_items;
DROP TABLE display_rotations;
