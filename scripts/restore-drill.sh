#!/bin/sh
# Proves that a dump restores into a working Statusly. Run it on the server,
# from the checkout, with the production stack up: before going live and
# after any change to backups.
#
#   scripts/restore-drill.sh            drill the newest dump
#   scripts/restore-drill.sh <name>     drill that dump, such as
#                                       statusly-20261212T030000Z.dump
#
# It restores the dump into a scratch database next to the live one, runs
# "statusly check-db" against it with the APP_SECRET_KEY from .env, compares
# its row counts with the live database, and drops the scratch copy. It
# exits 0 when the drill passes and 1 when it fails. The live database is
# only read. To see it fail, give it another key:
#   APP_SECRET_KEY=$(openssl rand -base64 32) scripts/restore-drill.sh
set -eu

cd "$(dirname "$0")/.."

SCRATCH=statusly_drill_$(date -u +%Y%m%d%H%M%S)
TMP=$(mktemp -d)
created=

log() {
	echo "restore-drill: $*"
}

die() {
	log "FAILED: $*" >&2
	exit 1
}

usage() {
	sed -n '2,15s/^# \{0,1\}//p' "$0"
}

# backup runs a command in the backup service, which has the Postgres tools,
# the dumps in /backups and the connection to the live database (PGHOST,
# PGUSER, PGPASSWORD).
backup() {
	docker compose exec -T backup "$@"
}

cleanup() {
	status=$?
	if [ -n "$created" ]; then
		if backup dropdb --force --if-exists "$SCRATCH"; then
			log "dropped $SCRATCH"
		else
			log "could not drop $SCRATCH: drop it by hand" >&2
			status=1
		fi
	fi
	rm -rf "$TMP"
	exit "$status"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

case ${1:-} in
-h | --help | help)
	usage
	exit 0
	;;
esac
[ $# -le 1 ] || {
	usage >&2
	exit 2
}

# Fail early with a clear message when the stack isn't up.
backup true 2>/dev/null || die "the backup service isn't running: start the stack with docker compose up -d"

if [ $# -eq 1 ]; then
	case $1 in
	*/* | '') die "give only the dump's file name, such as statusly-20261212T030000Z.dump" ;;
	esac
	dump=$1
	backup test -f "/backups/$dump" || die "no dump /backups/$dump in the backup service"
else
	dump=$(backup sh -c 'ls /backups/statusly-*.dump 2>/dev/null | sort | tail -n 1')
	dump=${dump##*/}
	[ -n "$dump" ] || die "no dumps in the backup directory yet: run docker compose restart backup"
fi
log "dump: $dump"

backup createdb "$SCRATCH" || die "could not create the scratch database $SCRATCH"
created=1
log "restoring into $SCRATCH"
backup pg_restore --exit-on-error --no-owner --dbname="$SCRATCH" "/backups/$dump" ||
	die "pg_restore failed on $dump"

# check-db runs in the backend image, with the backend's settings from .env
# and only the database swapped for the scratch copy.
log "running statusly check-db"
if ! docker compose run --rm --no-deps -T \
	-e "DATABASE_URL=postgres://statusly@postgres:5432/$SCRATCH?sslmode=disable" \
	backend check-db; then
	die "check-db found problems in the restored dump (see above). A wrong APP_SECRET_KEY fails the key check: compare .env with the copy in the password manager"
fi

# counts prints "table|rows" for every table in a database.
counts() {
	backup psql -X -q -A -t -v ON_ERROR_STOP=1 --dbname="$1" <<'SQL'
SELECT string_agg(format('SELECT %L, count(*) FROM %I.%I', tablename, schemaname, tablename),
                  ' UNION ALL ' ORDER BY tablename)
FROM pg_tables WHERE schemaname = 'public'
\gexec
SQL
}

counts "$SCRATCH" | sort >"$TMP/restored" || die "could not count rows in $SCRATCH"
counts statusly | sort >"$TMP/live" || die "could not count rows in the live database"

# The live database keeps changing after the dump, so the counts may differ.
# The drill fails only when a live table is missing from the restore, or is
# empty there while live has rows.
log "row counts (restored, live):"
awk -F'|' '
	NR == FNR { restored[$1] = $2; next }
	{
		r = ($1 in restored) ? restored[$1] : "missing"
		printf "  %-32s %10s %10s", $1, r, $2
		if (r == "missing" || (r == 0 && $2 > 0)) { printf "  <- FAIL"; bad++ }
		printf "\n"
	}
	END { exit bad > 0 }
' "$TMP/restored" "$TMP/live" || die "the restore lacks rows the live database has (see above)"

log "passed: $dump restores, check-db passes and every table has its rows"
