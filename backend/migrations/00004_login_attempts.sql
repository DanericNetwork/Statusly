-- +goose Up
-- Sign-in attempts, for throttling per email and per client IP. A row is
-- written before the password is checked and removed again when the
-- sign-in succeeds or is refused for being over the limit, so what stays
-- are the failures. The limits count the rows in a sliding window; the
-- prune_login_attempts housekeeping job deletes rows older than that.
-- email is the address as typed, lowercased and trimmed, known or not.
CREATE TABLE login_attempts (
    id           bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    email        text        NOT NULL,
    ip           inet,
    attempted_at timestamptz NOT NULL
);
CREATE INDEX login_attempts_email ON login_attempts (email, attempted_at);
CREATE INDEX login_attempts_ip ON login_attempts (ip, attempted_at) WHERE ip IS NOT NULL;
CREATE INDEX login_attempts_attempted_at ON login_attempts (attempted_at);

-- +goose Down
DROP TABLE login_attempts;
