-- +goose Up
-- Settings changed through the API. A row only exists for a setting that
-- differs from its default; the catalog in internal/settings holds the rest.
-- An encrypted value is a JSON string with the base64 ciphertext.
CREATE TABLE settings (
    key        text        PRIMARY KEY,
    value      jsonb       NOT NULL,
    encrypted  boolean     NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- One row with a known text encrypted under APP_SECRET_KEY. serve decrypts it
-- at start, so a wrong key stops it even before any secret is stored.
CREATE TABLE secret_key_check (
    id         boolean     PRIMARY KEY DEFAULT true CHECK (id),
    ciphertext text        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE secret_key_check;
DROP TABLE settings;
