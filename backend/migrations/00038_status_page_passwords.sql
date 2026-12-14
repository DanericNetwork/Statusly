-- +goose Up
-- A password-protected page shows visitors only a password prompt until
-- they give one of its passwords, typed in or in a shared link
-- (?password=). Protection is its own switch, so deleting a page's last
-- password locks the page rather than making it public.
ALTER TABLE status_pages
    ADD COLUMN password_protected boolean NOT NULL DEFAULT false;

-- A page's passwords, each with a label. The editor shows them again, to
-- copy a share link, so they are kept encrypted (crypt.Box) rather than
-- hashed. Deleting one ends every visit it unlocked. last_used_at is when it
-- last unlocked the page, NULL before that.
CREATE TABLE status_page_passwords (
    id             bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    status_page_id bigint      NOT NULL REFERENCES status_pages (id) ON DELETE CASCADE,
    label          text        NOT NULL CHECK (label <> '' AND char_length(label) <= 100),
    password       text        NOT NULL CHECK (password <> ''),
    created_at     timestamptz NOT NULL,
    last_used_at   timestamptz
);
CREATE INDEX status_page_passwords_page ON status_page_passwords (status_page_id);

-- +goose Down
DROP TABLE status_page_passwords;
ALTER TABLE status_pages DROP COLUMN password_protected;
