#!/bin/sh
# The backup service in docker-compose.yml runs this in a postgres:16
# container. It dumps the database with pg_dump -Fc when it starts and every
# day at BACKUP_TIME in TIME_ZONE, into /backups (BACKUP_DIR on the host), and
# removes dumps older than BACKUP_KEEP_DAYS. It also makes /backups/exports
# for the backend's scheduled exports. After each good dump it touches
# /backups/.last-good; the health check turns unhealthy when that file is
# more than 25 hours old.
#
# Dumps are named statusly-<UTC time>.dump. A dump is written to a .partial
# file and renamed only once pg_restore can read it back, so a file with the
# .dump name is always complete. No cron daemon: a loop sleeps until the next
# run, and works the time out again in TIME_ZONE each day, so daylight saving
# time doesn't move it.
#
# Connection: PGHOST, PGUSER, PGDATABASE and PGPASSWORD, set by compose.
set -eu

DIR=/backups
MARKER=$DIR/.last-good
BACKUP_TIME=${BACKUP_TIME:-03:00}
BACKUP_KEEP_DAYS=${BACKUP_KEEP_DAYS:-14}
TIME_ZONE=${TIME_ZONE:-Europe/Amsterdam}
# After a failed dump, try again this many seconds later, unless the next
# daily run comes first.
RETRY_SECONDS=900

log() {
	printf '%s backup: %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*"
}

die() {
	log "$*"
	exit 1
}

case $BACKUP_TIME in
[01][0-9]:[0-5][0-9] | 2[0-3]:[0-5][0-9]) ;;
*) die "BACKUP_TIME must be HH:MM (24-hour), got '$BACKUP_TIME'" ;;
esac
case $BACKUP_KEEP_DAYS in
'' | *[!0-9]*) die "BACKUP_KEEP_DAYS must be a whole number of days, got '$BACKUP_KEEP_DAYS'" ;;
esac
[ "$BACKUP_KEEP_DAYS" -ge 1 ] || die "BACKUP_KEEP_DAYS must be at least 1"
[ -f "/usr/share/zoneinfo/$TIME_ZONE" ] || die "TIME_ZONE '$TIME_ZONE' is not a known time zone"
[ -d "$DIR" ] || die "$DIR is not mounted"

# Dumps hold every secret in the database, encrypted or not: only root reads them.
umask 077

# The backend (the distroless nonroot user, 65532) writes its scheduled
# exports into exports/, and nowhere else here. Compose makes the folder as
# root when it mounts it before this runs, so hand it over every start.
mkdir -p "$DIR/exports"
chown 65532:65532 "$DIR/exports"
chmod 700 "$DIR/exports"

# Stop at once on docker stop, also while sleeping.
trap 'log "stopping"; exit 0' TERM INT

# The next BACKUP_TIME in TIME_ZONE after now, as epoch seconds.
next_run() {
	t=$(TZ=$TIME_ZONE date -d "today $BACKUP_TIME" +%s)
	if [ "$t" -le "$(date +%s)" ]; then
		t=$(TZ=$TIME_ZONE date -d "tomorrow $BACKUP_TIME" +%s)
	fi
	echo "$t"
}

# Sleeps until the given epoch second, in short steps, so a suspended host or
# a changed clock can't make it oversleep by much.
sleep_until() {
	while :; do
		left=$(($1 - $(date +%s)))
		[ "$left" -gt 0 ] || return 0
		[ "$left" -le 60 ] || left=60
		sleep "$left" &
		wait $! || true
	done
}

dump() {
	name=statusly-$(date -u +%Y%m%dT%H%M%SZ).dump
	tmp=$DIR/$name.partial
	log "dumping to $name"
	if ! pg_dump -Fc --no-password -f "$tmp"; then
		rm -f "$tmp"
		log "pg_dump failed"
		return 1
	fi
	if ! pg_restore --list "$tmp" >/dev/null; then
		rm -f "$tmp"
		log "the dump can't be read back"
		return 1
	fi
	mv "$tmp" "$DIR/$name"
	touch "$MARKER"
	log "done: $name ($(du -h "$DIR/$name" | cut -f1))"
	prune
}

# Removes dumps older than BACKUP_KEEP_DAYS, and partial files left by a
# dump that was cut off.
prune() {
	find "$DIR" -maxdepth 1 -type f -name 'statusly-*.dump' \
		-mmin +$((BACKUP_KEEP_DAYS * 1440)) -print -delete |
		while read -r f; do log "removed ${f#"$DIR"/}"; done
	find "$DIR" -maxdepth 1 -type f -name 'statusly-*.dump.partial' \
		-mmin +60 -delete
}

log "dumping now, then daily at $BACKUP_TIME $TIME_ZONE, keeping $BACKUP_KEEP_DAYS days"
while :; do
	if dump; then
		at=$(next_run)
	else
		at=$(($(date +%s) + RETRY_SECONDS))
		next=$(next_run)
		[ "$next" -ge "$at" ] || at=$next
	fi
	log "next dump at $(TZ=$TIME_ZONE date -d "@$at" '+%Y-%m-%d %H:%M %Z')"
	sleep_until "$at"
done
