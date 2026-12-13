-- name: ListRotations :many
-- Every rotation with how many displays it shows.
SELECT sqlc.embed(display_rotations),
    (SELECT count(*) FROM display_rotation_items i WHERE i.rotation_id = display_rotations.id) AS displays
FROM display_rotations
ORDER BY lower(name), id;

-- name: GetRotation :one
SELECT * FROM display_rotations WHERE id = $1;

-- name: GetRotationForUpdate :one
-- Locks the row until the transaction ends, so two saves of one rotation
-- don't interleave.
SELECT * FROM display_rotations WHERE id = $1 FOR UPDATE;

-- name: GetRotationBySlug :one
SELECT * FROM display_rotations WHERE slug = $1;

-- name: CreateRotation :one
INSERT INTO display_rotations (slug, name, access, stop_on_problem, created_at, updated_at)
VALUES (sqlc.arg(slug), sqlc.arg(name), sqlc.arg(access), sqlc.arg(stop_on_problem), sqlc.arg(now), sqlc.arg(now))
RETURNING *;

-- name: UpdateRotation :one
UPDATE display_rotations SET
    slug = sqlc.arg(slug),
    name = sqlc.arg(name),
    access = sqlc.arg(access),
    stop_on_problem = sqlc.arg(stop_on_problem),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: DeleteRotation :execrows
-- Its items and tokens go with it.
DELETE FROM display_rotations WHERE id = $1;

-- name: ListRotationItems :many
-- A rotation's displays in order, with how long each shows.
SELECT i.seconds, sqlc.embed(displays)
FROM display_rotation_items i
JOIN displays ON displays.id = i.display_id
WHERE i.rotation_id = $1
ORDER BY i.position;

-- name: DeleteRotationItems :exec
DELETE FROM display_rotation_items WHERE rotation_id = $1;

-- name: AddRotationItems :exec
-- Adds a rotation's displays in one statement, in the order of the arrays,
-- which have the same length.
INSERT INTO display_rotation_items (rotation_id, position, display_id, seconds)
SELECT sqlc.arg(rotation_id), i - 1,
    (sqlc.arg(display_ids)::bigint[])[i],
    (sqlc.arg(seconds)::integer[])[i]
FROM generate_subscripts(sqlc.arg(display_ids)::bigint[], 1) AS i;

-- name: LockDisplays :many
-- Returns which of ids exist with their access, and keeps them from
-- changing until the transaction ends, so a rotation can't take in a
-- display that turns private meanwhile.
SELECT id, access FROM displays
WHERE id = ANY(sqlc.arg(ids)::bigint[])
ORDER BY id
FOR SHARE;

-- name: PublicRotationsWithDisplay :many
-- The names of the public rotations that show a display.
SELECT r.name FROM display_rotations r
JOIN display_rotation_items i ON i.rotation_id = r.id
WHERE i.display_id = $1 AND r.access = 'public'
ORDER BY lower(r.name), r.id;

-- name: ListRotationTokens :many
SELECT id, rotation_id, label, created_at, last_used_at
FROM display_rotation_tokens
WHERE rotation_id = $1
ORDER BY created_at, id;

-- name: CountRotationTokens :one
SELECT count(*) FROM display_rotation_tokens WHERE rotation_id = $1;

-- name: CreateRotationToken :one
INSERT INTO display_rotation_tokens (rotation_id, label, token_hash, created_at)
VALUES (sqlc.arg(rotation_id), sqlc.arg(label), sqlc.arg(token_hash), sqlc.arg(now))
RETURNING id, rotation_id, label, created_at, last_used_at;

-- name: DeleteRotationToken :execrows
DELETE FROM display_rotation_tokens WHERE id = sqlc.arg(id) AND rotation_id = sqlc.arg(rotation_id);

-- name: GetRotationByToken :one
-- The rotation a token opens, with the token's id.
SELECT sqlc.embed(display_rotations), t.id AS token_id
FROM display_rotation_tokens t
JOIN display_rotations ON display_rotations.id = t.rotation_id
WHERE t.token_hash = $1;

-- name: TouchRotationToken :exec
-- Records a use of a token, at most once a minute or so (since).
UPDATE display_rotation_tokens SET last_used_at = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(id) AND (last_used_at IS NULL OR last_used_at < sqlc.arg(since)::timestamptz);
