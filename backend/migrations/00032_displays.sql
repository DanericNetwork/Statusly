-- +goose Up
-- A wall display: a page that runs full screen on an office TV or monitor.
-- template names a layout in Go code (display.Template) and a component in
-- the web app, so it has no list here: adding a template needs no
-- migration. access says how a screen gets in: by its public link, or with
-- a display token. The dim schedule is off, or a start and end time of day
-- ("HH:MM") in a time zone; an end before the start runs past midnight.
CREATE TABLE displays (
    id            bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    slug          text        NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$'),
    name          text        NOT NULL CHECK (name <> '' AND char_length(name) <= 100),
    template      text        NOT NULL CHECK (template <> ''),
    access        text        NOT NULL CHECK (access IN ('public', 'token')),
    theme         text        NOT NULL CHECK (theme IN ('dark', 'light')),
    low_power     boolean     NOT NULL,
    pixel_shift   boolean     NOT NULL,
    dim_start     text        CHECK (dim_start ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
    dim_end       text        CHECK (dim_end ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
    dim_time_zone text        CHECK (dim_time_zone <> ''),
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL,
    -- The schedule is set as a whole or not at all, and never starts and
    -- ends at the same minute.
    CONSTRAINT displays_dim_schedule CHECK (
        (dim_start IS NULL AND dim_end IS NULL AND dim_time_zone IS NULL)
        OR (dim_start IS NOT NULL AND dim_end IS NOT NULL AND dim_time_zone IS NOT NULL AND dim_start <> dim_end)
    )
);

-- The monitor groups of a display, in order. The contents are replaced as
-- a whole, so positions are 0, 1, 2, ... An empty name shows the monitors
-- without a heading.
CREATE TABLE display_groups (
    id         bigint  GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    display_id bigint  NOT NULL REFERENCES displays (id) ON DELETE CASCADE,
    name       text    NOT NULL,
    position   integer NOT NULL CHECK (position >= 0),
    UNIQUE (display_id, position),
    -- The target of display_monitors' foreign key, which keeps a monitor's
    -- row on the display of its group.
    UNIQUE (id, display_id)
);

-- The monitors of each group, in order. display_id repeats the group's
-- display, so a monitor can be on a display only once. Deleting a monitor
-- removes it from every display; display_name, when set, replaces its name
-- there.
CREATE TABLE display_monitors (
    group_id     bigint  NOT NULL,
    display_id   bigint  NOT NULL,
    monitor_id   bigint  NOT NULL REFERENCES monitors (id) ON DELETE CASCADE,
    display_name text    CHECK (display_name <> ''),
    position     integer NOT NULL CHECK (position >= 0),
    PRIMARY KEY (group_id, position),
    UNIQUE (display_id, monitor_id),
    FOREIGN KEY (group_id, display_id) REFERENCES display_groups (id, display_id) ON DELETE CASCADE
);
CREATE INDEX display_monitors_monitor ON display_monitors (monitor_id);

-- The servers (agents) of a display, in order, for the templates that show
-- servers. Deleting an agent removes it from every display.
CREATE TABLE display_servers (
    display_id bigint  NOT NULL REFERENCES displays (id) ON DELETE CASCADE,
    agent_id   bigint  NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    position   integer NOT NULL CHECK (position >= 0),
    PRIMARY KEY (display_id, position),
    UNIQUE (display_id, agent_id)
);
CREATE INDEX display_servers_agent ON display_servers (agent_id);

-- +goose Down
DROP TABLE display_servers;
DROP TABLE display_monitors;
DROP TABLE display_groups;
DROP TABLE displays;
