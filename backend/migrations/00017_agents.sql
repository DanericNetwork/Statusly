-- +goose Up
-- Agents are other servers that run checks for this master. An admin adds
-- one, which makes a 'pending' row with a one-time enrollment token; the
-- agent trades that token for a long-lived credential at
-- /api/agent/v1/enroll. Like sessions, only the SHA-256 of either is kept,
-- so a leaked table can't be used to act as an agent.
--
-- enrollment_token_hash is the open enrollment token, with its expiry.
-- Enrolling clears both in the same statement that sets the credential, so
-- a token works once. A new token replaces the open one; enrolling again
-- with it replaces the credential, so the old install stops working.
--
-- version, hostname, os, arch and last_ip are what the agent reported when
-- it enrolled or last called; they are '' (or NULL) until then.
-- allow_local_alerts and local_alert_channel_ids say whether the agent may
-- send alerts itself while it can't reach the master, and through which
-- notification channels. The ids are checked when they are written; a
-- channel deleted later is skipped where they are read.
CREATE TABLE agents (
    id                      bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name                    text        NOT NULL CHECK (name <> '' AND char_length(name) <= 100),
    status                  text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'online', 'offline')),
    credential_hash         bytea       UNIQUE CHECK (length(credential_hash) = 32),
    enrollment_token_hash   bytea       UNIQUE CHECK (length(enrollment_token_hash) = 32),
    enrollment_expires_at   timestamptz,
    enrolled_at             timestamptz,
    last_seen_at            timestamptz,
    version                 text        NOT NULL DEFAULT '',
    hostname                text        NOT NULL DEFAULT '',
    os                      text        NOT NULL DEFAULT '',
    arch                    text        NOT NULL DEFAULT '',
    last_ip                 inet,
    allow_local_alerts      boolean     NOT NULL DEFAULT false,
    local_alert_channel_ids bigint[]    NOT NULL DEFAULT '{}',
    created_at              timestamptz NOT NULL,
    updated_at              timestamptz NOT NULL,
    CONSTRAINT agents_enrollment_pair CHECK ((enrollment_token_hash IS NULL) = (enrollment_expires_at IS NULL)),
    -- An agent is pending exactly until it has a credential.
    CONSTRAINT agents_enrolled CHECK ((credential_hash IS NULL) = (status = 'pending')),
    CONSTRAINT agents_enrolled_at CHECK ((credential_hash IS NULL) = (enrolled_at IS NULL))
);
CREATE UNIQUE INDEX agents_name ON agents (lower(name));

-- +goose Down
DROP TABLE agents;
