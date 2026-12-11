-- +goose Up
-- An incident tells visitors what's going on during an outage. People write
-- incidents by hand; Statusly never opens one on its own, so a monitor that
-- goes down stays a monitor event until someone opens an incident.
-- status and resolved_at follow the newest update: posting an update with
-- status 'resolved' resolves the incident, a later update reopens it.
CREATE TABLE incidents (
    id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title       text        NOT NULL CHECK (title <> ''),
    impact      text        NOT NULL CHECK (impact IN ('none', 'minor', 'major', 'critical')),
    status      text        NOT NULL CHECK (status IN ('investigating', 'identified', 'monitoring', 'resolved')),
    started_at  timestamptz NOT NULL,
    resolved_at timestamptz,
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    CHECK ((status = 'resolved') = (resolved_at IS NOT NULL))
);
-- The incidents list: open ones first, then the most recent.
CREATE INDEX incidents_started_at ON incidents (started_at DESC);

-- The timeline of an incident. message is Markdown, shown without raw
-- HTML. author_id is who wrote it; users are disabled rather than deleted,
-- but should one go, the update stays without an author.
CREATE TABLE incident_updates (
    id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    incident_id bigint      NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    status      text        NOT NULL CHECK (status IN ('investigating', 'identified', 'monitoring', 'resolved')),
    message     text        NOT NULL CHECK (message <> ''),
    author_id   bigint      REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL
);
CREATE INDEX incident_updates_incident ON incident_updates (incident_id, created_at, id);
CREATE INDEX incident_updates_author ON incident_updates (author_id);

-- The monitors an incident affects. Deleting a monitor removes it here and
-- keeps the incident.
CREATE TABLE incident_monitors (
    incident_id bigint NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    monitor_id  bigint NOT NULL REFERENCES monitors (id) ON DELETE CASCADE,
    PRIMARY KEY (incident_id, monitor_id)
);
CREATE INDEX incident_monitors_monitor ON incident_monitors (monitor_id);

-- The status pages that show an incident. Deleting a page removes it here
-- and keeps the incident.
CREATE TABLE incident_status_pages (
    incident_id    bigint NOT NULL REFERENCES incidents (id) ON DELETE CASCADE,
    status_page_id bigint NOT NULL REFERENCES status_pages (id) ON DELETE CASCADE,
    PRIMARY KEY (incident_id, status_page_id)
);
CREATE INDEX incident_status_pages_status_page ON incident_status_pages (status_page_id);

-- +goose Down
DROP TABLE incident_status_pages;
DROP TABLE incident_monitors;
DROP TABLE incident_updates;
DROP TABLE incidents;
