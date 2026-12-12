#!/bin/sh
# Backs up .env, which the database dumps leave out on purpose: it holds
# APP_SECRET_KEY, and without that key the secrets in a dump can't be read.
# Keep it in a password manager, apart from the dumps.
#
#   scripts/env-backup.sh          print .env to copy into the password manager,
#                                  and record its fingerprint
#   scripts/env-backup.sh check    say whether .env changed since then
#
# The fingerprint (a SHA-256 of .env) goes in .env.fingerprint, next to .env.
# check exits 0 when .env is unchanged, 1 when it changed and 2 when it was
# never backed up. ENV_FILE picks another file than the .env in the checkout.
set -eu

ENV_FILE=${ENV_FILE:-$(cd "$(dirname "$0")/.." && pwd)/.env}
FINGERPRINT=$ENV_FILE.fingerprint

usage() {
	sed -n '2,13s/^# \{0,1\}//p' "$0"
}

fingerprint() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$ENV_FILE" | cut -d' ' -f1
	else
		shasum -a 256 "$ENV_FILE" | cut -d' ' -f1
	fi
}

case ${1:-} in
'' | check)
	[ -f "$ENV_FILE" ] || {
		echo "env-backup: $ENV_FILE not found" >&2
		exit 2
	}
	;;
esac

case ${1:-} in
'')
	echo "# Copy everything between the lines into the password manager, as one entry."
	echo "# ----- $ENV_FILE ($(date -u +%Y-%m-%dT%H:%M:%SZ)) -----"
	cat "$ENV_FILE"
	echo "# ----- end -----"
	(
		umask 077
		fingerprint >"$FINGERPRINT"
	)
	echo "# Recorded the fingerprint in $FINGERPRINT." >&2
	echo "# 'scripts/env-backup.sh check' says when .env changes and needs backing up again." >&2
	;;
check)
	if [ ! -f "$FINGERPRINT" ]; then
		echo "$ENV_FILE was never backed up: run scripts/env-backup.sh"
		exit 2
	fi
	if [ "$(fingerprint)" = "$(cat "$FINGERPRINT")" ]; then
		echo "$ENV_FILE is unchanged since its last backup ($(date -r "$FINGERPRINT" '+%Y-%m-%d %H:%M'))."
	else
		echo "$ENV_FILE changed since its last backup: run scripts/env-backup.sh and update the password manager."
		exit 1
	fi
	;;
-h | --help | help)
	usage
	;;
*)
	usage >&2
	exit 64
	;;
esac
