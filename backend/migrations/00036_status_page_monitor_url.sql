-- +goose Up
-- show_url puts the address a monitor checks under its name on the page,
-- for visitors who know a service by its address. It is off unless a page
-- turns it on: an address can be something the owner keeps private.
ALTER TABLE status_page_monitors ADD COLUMN show_url boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE status_page_monitors DROP COLUMN show_url;
