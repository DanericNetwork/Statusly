-- +goose Up
-- public_url is the address a status page shows for a monitor, set by hand:
-- a tcp, ping or other monitor checks no web address, and an http monitor
-- may check one visitors shouldn't open, such as a health endpoint. NULL
-- shows the address an http monitor checks, and nothing for other types.
ALTER TABLE monitors ADD COLUMN public_url text CHECK (public_url <> '');

-- +goose Down
ALTER TABLE monitors DROP COLUMN public_url;
