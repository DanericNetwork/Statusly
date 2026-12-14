#!/bin/sh
# The offsite service in docker-compose.yml runs this in an rclone/rclone
# container. It copies new dumps from /backups (BACKUP_DIR on the host,
# mounted read-only), and the backend's scheduled exports from
# /backups/exports, to the bucket in OFFSITE_BUCKET, on the rclone remote
# "offsite" that the RCLONE_CONFIG_OFFSITE_* variables describe.
#
# It never deletes or overwrites: rclone copy leaves files that are gone here
# alone, and --immutable refuses to change a file that is already in the
# bucket. Old dumps expire through a lifecycle rule on the bucket, and the key
# needs no delete rights. Without OFFSITE_BUCKET it only logs a warning.
#
# Every CHECK_SECONDS it looks at the newest dump and the newest export, and
# copies when either is one it hasn't copied yet. A failed copy is tried again at the next look. The
# health check reads /tmp/offsite-status, which says "fail" after a failed copy.
set -eu

DIR=/backups
STATUS=/tmp/offsite-status
CHECK_SECONDS=300
OFFSITE_BUCKET=${OFFSITE_BUCKET:-}

log() {
	printf '%s offsite: %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*"
}

trap 'log "stopping"; exit 0' TERM INT

pause() {
	sleep "$1" &
	wait $! || true
}

# Compose passes every RCLONE_CONFIG_OFFSITE_* variable, set or not. Unset the
# empty ones, so rclone uses its defaults for them.
for v in $(env | sed -n 's/^\(RCLONE_CONFIG_OFFSITE_[A-Z0-9_]*\)=$/\1/p'); do
	unset "$v"
done

if [ -z "$OFFSITE_BUCKET" ]; then
	echo unconfigured >"$STATUS"
	while :; do
		log "WARNING: OFFSITE_BUCKET is not set, so dumps stay on this server only. See Backups in docs/server.md."
		pause 86400
	done
fi

# The newest dump and the newest scheduled export, one per line.
newest_files() {
	find "$DIR" -maxdepth 1 -type f -name 'statusly-*.dump' | sort | tail -n 1
	if [ -d "$DIR/exports" ]; then
		find "$DIR/exports" -maxdepth 1 -type f -name 'statusly-*.statusly' | sort | tail -n 1
	fi
}

echo ok >"$STATUS"
dest=offsite:$OFFSITE_BUCKET
log "copying new dumps and exports to $dest every $((CHECK_SECONDS / 60)) minutes"
copied=
while :; do
	newest=$(newest_files)
	if [ -n "$newest" ] && [ "$newest" != "$copied" ]; then
		# --immutable: a file already in the bucket is never changed.
		# --no-update-modtime: and not touched either.
		if rclone copy "$DIR" "$dest" \
			--include '/statusly-*.dump' \
			--include '/exports/statusly-*.statusly' \
			--immutable --no-update-modtime \
			--s3-no-check-bucket \
			--stats-one-line --stats 0 -v; then
			copied=$newest
			echo ok >"$STATUS"
			log "up to date: $(echo "$newest" | sed "s|$DIR/||g" | tr '\n' ' ')"
		else
			echo fail >"$STATUS"
			log "copy failed, trying again in $((CHECK_SECONDS / 60)) minutes"
		fi
	fi
	pause "$CHECK_SECONDS"
done
