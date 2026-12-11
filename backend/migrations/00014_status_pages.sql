-- +goose Up
-- A public status page: its address (slug), what it says and how it looks.
-- style names a layout in Go code (statuspage.Style) and a component in the
-- web app, so it has no list here: adding a style needs no migration. The
-- other choices are fixed and checked here. A page is not public until it
-- is published.
CREATE TABLE status_pages (
    id                  bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    slug                text        NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$'),
    title               text        NOT NULL CHECK (title <> ''),
    description         text        NOT NULL DEFAULT '',
    style               text        NOT NULL CHECK (style <> ''),
    accent_color        text        CHECK (accent_color ~ '^#[0-9a-f]{6}$'),
    theme               text        NOT NULL CHECK (theme IN ('light', 'dark', 'auto')),
    show_uptime         boolean     NOT NULL,
    show_response_times boolean     NOT NULL,
    history_days        integer     NOT NULL CHECK (history_days IN (30, 60, 90)),
    footer_text         text        NOT NULL DEFAULT '',
    published           boolean     NOT NULL,
    noindex             boolean     NOT NULL,
    created_at          timestamptz NOT NULL,
    updated_at          timestamptz NOT NULL
);

-- A page's logo and favicon, uploaded as files and kept here, so Postgres
-- stays the only data store and a backup holds them. They live apart from
-- status_pages so reading a page never reads its images.
CREATE TABLE status_page_images (
    status_page_id bigint      NOT NULL REFERENCES status_pages (id) ON DELETE CASCADE,
    kind           text        NOT NULL CHECK (kind IN ('logo', 'favicon')),
    content_type   text        NOT NULL CHECK (content_type IN ('image/png', 'image/svg+xml', 'image/webp')),
    data           bytea       NOT NULL CHECK (octet_length(data) BETWEEN 1 AND 524288),
    updated_at     timestamptz NOT NULL,
    PRIMARY KEY (status_page_id, kind)
);

-- The sections of a page, in order. The layout is replaced as a whole, so
-- positions are 0, 1, 2, ... An empty name shows the monitors without a
-- heading.
CREATE TABLE status_page_groups (
    id             bigint  GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    status_page_id bigint  NOT NULL REFERENCES status_pages (id) ON DELETE CASCADE,
    name           text    NOT NULL,
    position       integer NOT NULL CHECK (position >= 0),
    UNIQUE (status_page_id, position),
    -- The target of status_page_monitors' foreign key, which keeps a
    -- monitor's row on the page of its group.
    UNIQUE (id, status_page_id)
);

-- The monitors of each group, in order. status_page_id repeats the group's
-- page, so a monitor can be on a page only once. Deleting a monitor removes
-- it from every page; display_name, when set, replaces its name there.
CREATE TABLE status_page_monitors (
    group_id       bigint  NOT NULL,
    status_page_id bigint  NOT NULL,
    monitor_id     bigint  NOT NULL REFERENCES monitors (id) ON DELETE CASCADE,
    display_name   text    CHECK (display_name <> ''),
    position       integer NOT NULL CHECK (position >= 0),
    PRIMARY KEY (group_id, position),
    UNIQUE (status_page_id, monitor_id),
    FOREIGN KEY (group_id, status_page_id) REFERENCES status_page_groups (id, status_page_id) ON DELETE CASCADE
);
CREATE INDEX status_page_monitors_monitor ON status_page_monitors (monitor_id);

-- +goose Down
DROP TABLE status_page_monitors;
DROP TABLE status_page_groups;
DROP TABLE status_page_images;
DROP TABLE status_pages;
