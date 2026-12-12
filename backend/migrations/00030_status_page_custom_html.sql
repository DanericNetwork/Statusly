-- +goose Up
-- header_html and footer_html are HTML above and below a page, sanitized
-- by the backend on save and again when the page is served. They replace
-- footer_text: its plain text becomes footer_html, escaped the way the
-- sanitizer writes text and with its line breaks as <br/>, so it shows as
-- it did.
ALTER TABLE status_pages
    ADD COLUMN header_html text NOT NULL DEFAULT '' CHECK (octet_length(header_html) <= 16384),
    ADD COLUMN footer_html text NOT NULL DEFAULT '' CHECK (octet_length(footer_html) <= 16384);

UPDATE status_pages SET footer_html =
    replace(replace(replace(replace(replace(replace(replace(replace(
        footer_text,
        '&', '&amp;'), '<', '&lt;'), '>', '&gt;'), '"', '&#34;'), '''', '&#39;'),
        E'\r\n', E'\n'), E'\r', E'\n'), E'\n', E'<br/>\n')
WHERE footer_text <> '';

ALTER TABLE status_pages DROP COLUMN footer_text;

-- +goose Down
-- footer_text gets back the footer's text, without its markup. A header
-- is lost.
ALTER TABLE status_pages
    ADD COLUMN footer_text text NOT NULL DEFAULT '';

UPDATE status_pages SET footer_text = left(
    replace(replace(replace(replace(replace(
        regexp_replace(regexp_replace(footer_html, E'<br/?>\n?', E'\n', 'g'), '<[^>]*>', '', 'g'),
        '&lt;', '<'), '&gt;', '>'), '&#34;', '"'), '&#39;', ''''), '&amp;', '&'),
    500)
WHERE footer_html <> '';

ALTER TABLE status_pages
    DROP COLUMN footer_html,
    DROP COLUMN header_html;
