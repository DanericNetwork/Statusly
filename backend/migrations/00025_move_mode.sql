-- +goose Up
-- moving_since is set while the instance is in move mode: an admin froze it
-- before the final export to a new server. Writes, checks and sending stop
-- until the move is cancelled (or this server is switched off).
ALTER TABLE instance ADD COLUMN moving_since timestamptz;

-- +goose Down
ALTER TABLE instance DROP COLUMN moving_since;
