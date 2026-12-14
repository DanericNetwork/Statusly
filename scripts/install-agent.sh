#!/bin/sh
# Installs, updates or removes a Statusly agent as a systemd service on Linux
# (amd64 or arm64). Install and enroll, as /admin/agents shows it:
#
#   curl -fsSL https://github.com/DanericNetwork/Statusly/releases/latest/download/install-agent.sh \
#     | sh -s -- --master https://status.example.com --token <token>
#
# It downloads the static binary for this machine from the release with its
# SHA256SUMS, checks it, installs it as /usr/local/bin/statusly, creates the
# statusly-agent system user, lets its group ping, writes the
# statusly-agent.service unit, enrolls and starts the agent. Run it again
# without --master and --token to update, or with --uninstall to remove the
# agent. It runs as root, or calls sudo for the steps that need root. Safe to
# run again.
set -eu

PATH=$PATH:/usr/local/sbin:/usr/sbin:/sbin
export PATH

REPO_URL=https://github.com/DanericNetwork/Statusly
BIN=/usr/local/bin/statusly
SERVICE=statusly-agent
AGENT_USER=statusly-agent
STATE_DIR=/var/lib/statusly-agent
UNIT=/etc/systemd/system/$SERVICE.service
ENV_FILE=/etc/statusly-agent.env
SYSCTL_FILE=/etc/sysctl.d/60-statusly-agent.conf
PING_RANGE=/proc/sys/net/ipv4/ping_group_range

usage() {
	cat <<'EOF'
Usage: install-agent.sh [options]

Install and enroll:  --master <url> --token <token>
Update:              no options (or --version <tag>)
Remove:              --uninstall [--purge]

Options:
  --master <url>         the master's URL, as /admin/agents shows it
  --token <token>        the one-time enrollment token from /admin/agents;
                         enrolling again replaces the agent's credential
  --version <tag>        the release to install, such as v1.2.3 (default latest)
  --download-url <url>   download the binary and SHA256SUMS from here instead
                         of the GitHub release, such as a mirror
  --docker               add the agent's user to the docker group, for docker
                         monitors. That group is root on this server: anyone
                         who can use the Docker socket can start a privileged
                         container
  --uninstall            stop and remove the service and the binary; keeps
                         the state directory and the user
  --purge                with --uninstall, also delete the state directory
                         (credential and result buffer), the settings file,
                         the ping sysctl file and the user
  -h, --help             show this help
EOF
}

say() { printf '==> %s\n' "$*"; }
die() {
	printf 'install-agent: %s\n' "$*" >&2
	exit 1
}

master=
token=
version=latest
download_url=
docker=no
uninstall=no
purge=no

# value <option> <args...>: fails unless the option has a non-empty value.
value() {
	[ $# -ge 2 ] && [ -n "$2" ] || die "$1 needs a value"
}

while [ $# -gt 0 ]; do
	case $1 in
	--master) value "$@"; master=$2; shift 2 ;;
	--master=*) master=${1#*=}; shift ;;
	--token) value "$@"; token=$2; shift 2 ;;
	--token=*) token=${1#*=}; shift ;;
	--version) value "$@"; version=$2; shift 2 ;;
	--version=*) version=${1#*=}; shift ;;
	--download-url) value "$@"; download_url=$2; shift 2 ;;
	--download-url=*) download_url=${1#*=}; shift ;;
	--docker) docker=yes; shift ;;
	--uninstall) uninstall=yes; shift ;;
	--purge) purge=yes; shift ;;
	-h | --help) usage; exit 0 ;;
	*) die "unknown option $1 (see --help)" ;;
	esac
done

if [ "$(id -u)" -eq 0 ]; then
	as_root() { "$@"; }
elif command -v sudo >/dev/null 2>&1; then
	as_root() { sudo "$@"; }
else
	die "run this as root, or install sudo"
fi

[ "$(uname -s)" = Linux ] || die "the agent service needs Linux; run the agent with Docker elsewhere"
command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ] ||
	die "this server doesn't run systemd; run the agent with Docker instead (deploy/agent/compose.yml)"

uninstall() {
	if [ -f "$UNIT" ]; then
		say "Stopping and removing $SERVICE.service"
		as_root systemctl disable --now --quiet "$SERVICE" || true
		as_root rm -f "$UNIT"
		as_root systemctl daemon-reload
	fi
	as_root rm -f "$BIN"
	if [ "$purge" = yes ]; then
		say "Deleting $STATE_DIR, $ENV_FILE, $SYSCTL_FILE and the $AGENT_USER user"
		as_root rm -rf "$STATE_DIR"
		as_root rm -f "$ENV_FILE" "$SYSCTL_FILE"
		if id -u "$AGENT_USER" >/dev/null 2>&1; then
			as_root userdel "$AGENT_USER"
		fi
	else
		say "Kept $STATE_DIR and the $AGENT_USER user (--purge deletes them)"
	fi
	say "Removed. Revoke the agent in /admin/agents, so its monitors move to the master."
}

if [ "$uninstall" = yes ]; then
	uninstall
	exit 0
fi
[ "$purge" = no ] || die "--purge goes with --uninstall"

# Check what is needed before anything changes.
if [ -n "$token" ]; then
	[ -n "$master" ] || die "--token needs --master"
elif [ -n "$master" ]; then
	die "--master needs --token: add the agent in /admin/agents to get one"
elif ! as_root test -f "$STATE_DIR/credential.json"; then
	die "this agent isn't enrolled: run again with --master <url> --token <token> (Add agent in /admin/agents)"
fi

case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64 | armv8*) arch=arm64 ;;
*) die "there is no agent binary for $(uname -m), only for amd64 and arm64; run the agent with Docker instead" ;;
esac

if [ -z "$download_url" ]; then
	if [ "$version" = latest ]; then
		download_url=$REPO_URL/releases/latest/download
	else
		download_url=$REPO_URL/releases/download/$version
	fi
fi
download_url=${download_url%/}

# fetch <url> <file>
fetch() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 3 -o "$2" "$1" || die "can't download $1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1" || die "can't download $1"
	else
		die "needs curl or wget"
	fi
}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{ print $1 }'
	else
		shasum -a 256 "$1" | awk '{ print $1 }'
	fi
}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 130' INT TERM

name=statusly-linux-$arch
say "Downloading $name from $download_url"
fetch "$download_url/$name" "$tmp/$name"
fetch "$download_url/SHA256SUMS" "$tmp/SHA256SUMS"
want=$(awk -v f="$name" '$2 == f || $2 == "*" f { print $1 }' "$tmp/SHA256SUMS")
[ -n "$want" ] || die "SHA256SUMS has no checksum for $name"
got=$(sha256 "$tmp/$name")
[ "$got" = "$want" ] || die "$name doesn't match its checksum (got $got, want $want); nothing was installed"
chmod 0755 "$tmp/$name"
new_version=$("$tmp/$name" version) || die "$name doesn't run on this machine"

say "Installing statusly $new_version as $BIN"
as_root install -d -m 0755 "$(dirname "$BIN")"
# Install next to it, then rename: replacing a running binary in place fails.
as_root install -m 0755 "$tmp/$name" "$BIN.new"
as_root mv -f "$BIN.new" "$BIN"

if ! id -u "$AGENT_USER" >/dev/null 2>&1; then
	say "Creating the $AGENT_USER system user"
	as_root useradd --system --user-group --home-dir "$STATE_DIR" --no-create-home \
		--shell "$(command -v nologin || echo /bin/false)" "$AGENT_USER"
fi
if [ "$docker" = yes ]; then
	getent group docker >/dev/null || die "there is no docker group: is Docker installed?"
	say "Adding $AGENT_USER to the docker group"
	as_root usermod -a -G docker "$AGENT_USER"
fi
as_root install -d -m 0700 -o "$AGENT_USER" -g "$AGENT_USER" "$STATE_DIR"

# Ping monitors open unprivileged ICMP sockets, which the kernel allows only
# to the groups in net.ipv4.ping_group_range: none by default on Debian. A
# range without the agent's group is widened to take it in, never narrowed,
# and kept in sysctl.d for the next boot.
gid=$(id -g "$AGENT_USER")
if [ -r "$PING_RANGE" ]; then
	# In one read: dash's read takes a byte at a time, and this file reads
	# as empty past its first byte.
	range=$(cat "$PING_RANGE")
	lo=${range%%[[:space:]]*}
	hi=${range##*[[:space:]]}
	if [ "$gid" -lt "$lo" ] || [ "$gid" -gt "$hi" ]; then
		if [ "$lo" -gt "$hi" ]; then
			lo=$gid hi=$gid
		elif [ "$gid" -lt "$lo" ]; then
			lo=$gid
		else
			hi=$gid
		fi
		say "Letting the $AGENT_USER group ping: net.ipv4.ping_group_range = $lo $hi"
		printf '# Written by install-agent.sh: lets the Statusly agent ping.\nnet.ipv4.ping_group_range = %s %s\n' "$lo" "$hi" |
			as_root tee "$SYSCTL_FILE" >/dev/null
		printf '%s %s\n' "$lo" "$hi" | as_root tee "$PING_RANGE" >/dev/null ||
			say "Couldn't set net.ipv4.ping_group_range now; it applies at the next boot"
	fi
fi

if ! as_root test -f "$ENV_FILE"; then
	as_root tee "$ENV_FILE" >/dev/null <<'EOF'
# Settings for statusly-agent.service (see "Running an agent" in docs/agents.md).
# Apply a change with: systemctl restart statusly-agent
#STATUSLY_AGENT_BUFFER_DAYS=7
#STATUSLY_AGENT_BUFFER_MB=200
#STATUSLY_AGENT_MASTER_GRACE=2m
#DOCKER_HOST=unix:///var/run/docker.sock
#LOG_LEVEL=info
EOF
fi

# Written every time, so an update brings the unit up to date too.
as_root tee "$UNIT" >/dev/null <<EOF
[Unit]
Description=Statusly agent
Documentation=$REPO_URL#agents
Wants=network-online.target
After=network-online.target

[Service]
User=$AGENT_USER
Group=$AGENT_USER
Environment=STATUSLY_AGENT_STATE_DIR=$STATE_DIR
EnvironmentFile=-$ENV_FILE
ExecStart=$BIN agent run
# Exits 1 when the master refuses its credential; a restart picks up a
# credential enrolled meanwhile.
Restart=always
RestartSec=5
TimeoutStopSec=30
StateDirectory=$SERVICE
StateDirectoryMode=0700
# The agent reads the system and writes only its state directory.
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=read-only
PrivateTmp=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
LockPersonality=yes

[Install]
WantedBy=multi-user.target
EOF
as_root systemctl daemon-reload

# Stopped while it enrolls (enrolling replaces the credential it runs with)
# and without its old heartbeat, so the wait below sees the new process.
as_root systemctl stop "$SERVICE" 2>/dev/null || true
as_root rm -f "$STATE_DIR/heartbeat"
if [ -n "$token" ]; then
	say "Enrolling with $master"
	as_root env STATUSLY_AGENT_STATE_DIR="$STATE_DIR" "$BIN" agent enroll --master "$master" --token "$token"
	as_root chown -R "$AGENT_USER:$AGENT_USER" "$STATE_DIR"
fi

say "Starting $SERVICE.service"
as_root systemctl enable --quiet "$SERVICE"
as_root systemctl start "$SERVICE"
tries=0
until as_root env STATUSLY_AGENT_STATE_DIR="$STATE_DIR" "$BIN" agent healthcheck 2>/dev/null; do
	tries=$((tries + 1))
	if [ "$tries" -ge 30 ] || as_root systemctl is-failed --quiet "$SERVICE"; then
		as_root journalctl -u "$SERVICE" -n 20 --no-pager >&2 || true
		die "the agent didn't start; see journalctl -u $SERVICE"
	fi
	sleep 1
done

say "The Statusly agent $new_version runs."
cat <<EOF
    Status:   systemctl status $SERVICE
    Logs:     journalctl -u $SERVICE -f
    Settings: $ENV_FILE
EOF
