-- +goose Up
-- The tokens that open a display whose access is 'token', one per screen
-- or as an admin likes, each with a label. Like sessions, only the token's
-- SHA-256 is kept: the link is shown once, when the token is made.
-- Revoking a token deletes its row. last_used_at is when a screen last read
-- the display or kept its stream open with the token, to the minute or so,
-- and NULL before the first use.
CREATE TABLE display_tokens (
    id           bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    display_id   bigint      NOT NULL REFERENCES displays (id) ON DELETE CASCADE,
    label        text        NOT NULL CHECK (label <> '' AND char_length(label) <= 100),
    token_hash   bytea       NOT NULL UNIQUE CHECK (length(token_hash) = 32),
    created_at   timestamptz NOT NULL,
    last_used_at timestamptz
);
CREATE INDEX display_tokens_display ON display_tokens (display_id);

-- +goose Down
DROP TABLE display_tokens;
