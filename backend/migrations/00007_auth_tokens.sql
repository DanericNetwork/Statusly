-- +goose Up
-- One-use tokens from sign-in links (purpose 'login') and password resets
-- ('reset'). Like sessions, only the token's SHA-256 is kept, so a leaked
-- table can't be used to sign in. Using a token deletes its row, so it works
-- once; a password change or a disabled account deletes the user's rows.
-- The prune_auth_tokens housekeeping job deletes expired rows.
CREATE TABLE auth_tokens (
    token_hash bytea       PRIMARY KEY CHECK (length(token_hash) = 32),
    user_id    bigint      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    purpose    text        NOT NULL CHECK (purpose IN ('login', 'reset')),
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL
);
CREATE INDEX auth_tokens_user_id ON auth_tokens (user_id, purpose);
CREATE INDEX auth_tokens_expires_at ON auth_tokens (expires_at);

-- +goose Down
DROP TABLE auth_tokens;
