-- +goose Up
-- The first-run setup, in one row made on first start.
-- token_ciphertext is the setup token, encrypted under APP_SECRET_KEY; it is
-- deleted when setup finishes. skipped_steps lists the optional wizard steps
-- the admin skipped. The token_* columns count wrong setup tokens: past the
-- limit, every token is refused until token_locked_until.
CREATE TABLE setup_state (
    id                 boolean     PRIMARY KEY DEFAULT true CHECK (id),
    token_ciphertext   text,
    skipped_steps      text[]      NOT NULL DEFAULT '{}',
    token_failures     integer     NOT NULL DEFAULT 0,
    token_failed_at    timestamptz,
    token_locked_until timestamptz,
    setup_completed_at timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE setup_state;
