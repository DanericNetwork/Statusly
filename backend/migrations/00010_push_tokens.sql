-- +goose Up
-- A push monitor doesn't check anything itself: a cron job or a service
-- calls /api/push/{token}, and the monitor goes down when the calls stop.
-- Its token is the only key to that URL. The editor shows it, so it is kept
-- encrypted (push_token, crypt.Box) rather than only hashed; its SHA-256
-- (push_token_hash) finds the monitor for a push. Other types have neither.
ALTER TABLE monitors
    ADD COLUMN push_token      text,
    ADD COLUMN push_token_hash bytea UNIQUE CHECK (length(push_token_hash) = 32),
    ADD CONSTRAINT monitors_push_token_pair CHECK ((push_token IS NULL) = (push_token_hash IS NULL));

-- +goose Down
ALTER TABLE monitors
    DROP CONSTRAINT monitors_push_token_pair,
    DROP COLUMN push_token_hash,
    DROP COLUMN push_token;
