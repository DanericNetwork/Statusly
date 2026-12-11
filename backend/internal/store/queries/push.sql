-- name: UpsertPushSubscription :one
-- An endpoint that is already stored gets the new keys and moves to the
-- user who subscribed last: one browser, one row.
INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, user_agent, created_at)
VALUES (sqlc.arg(user_id), sqlc.arg(endpoint), sqlc.arg(p256dh), sqlc.arg(auth), sqlc.arg(user_agent), sqlc.arg(now))
ON CONFLICT (endpoint) DO UPDATE SET
    user_id = excluded.user_id,
    p256dh = excluded.p256dh,
    auth = excluded.auth,
    user_agent = excluded.user_agent,
    created_at = excluded.created_at
RETURNING *;

-- name: ListUserPushSubscriptions :many
SELECT * FROM push_subscriptions WHERE user_id = $1 ORDER BY created_at DESC, id DESC;

-- name: DeleteUserPushSubscription :execrows
-- Another user's subscription is left alone, and counts as not found.
DELETE FROM push_subscriptions WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: DeletePushSubscription :exec
DELETE FROM push_subscriptions WHERE id = $1;

-- name: PushSubscriptionsForUsers :many
-- The subscriptions of the active users with user_ids, or of every active
-- admin when user_ids is empty.
SELECT s.id, s.endpoint, s.p256dh, s.auth
FROM push_subscriptions s
JOIN users u ON u.id = s.user_id
WHERE u.disabled_at IS NULL
  AND CASE
      WHEN cardinality(sqlc.arg(user_ids)::bigint[]) = 0 THEN u.role = 'admin'
      ELSE u.id = ANY(sqlc.arg(user_ids)::bigint[])
  END
ORDER BY s.id;

-- name: ListPushRecipients :many
-- Every active user with how many devices have push on, for the channel
-- form.
SELECT u.id, u.email, u.role, count(s.id)::integer AS devices
FROM users u
LEFT JOIN push_subscriptions s ON s.user_id = u.id
WHERE u.disabled_at IS NULL
GROUP BY u.id
ORDER BY u.email;
