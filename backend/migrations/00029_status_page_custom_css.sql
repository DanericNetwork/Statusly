-- +goose Up
-- custom_css is a page's own stylesheet, served on its own at
-- /api/public/status/{slug}/custom.css and never inlined into the page.
-- allow_external_resources lets that CSS load images and fonts from other
-- sites; without it the page's Content-Security-Policy allows only this one.
ALTER TABLE status_pages
    ADD COLUMN custom_css text NOT NULL DEFAULT '' CHECK (octet_length(custom_css) <= 65536),
    ADD COLUMN allow_external_resources boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE status_pages
    DROP COLUMN allow_external_resources,
    DROP COLUMN custom_css;
