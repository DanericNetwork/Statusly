#!/bin/sh
# Turns a fresh Debian or Ubuntu LTS server into a Statusly host. Run it once
# as root; it is safe to run again, and a second run changes nothing:
#
#   scp scripts/bootstrap-server.sh root@server: && ssh root@server sh bootstrap-server.sh
#
# It
#   - installs Docker Engine and the compose plugin from Docker's apt
#     repository, with container logs rotated at 5 x 10 MB;
#   - creates the deploy user in the docker group, with root's SSH keys;
#   - allows SSH with keys only (root too);
#   - enables ufw with only 22, 80 and 443 open (TCP, and UDP 443 for HTTP/3);
#   - turns on unattended security upgrades.
#
# Docker bypasses ufw for published ports: only Caddy publishes any. See
# Install in README.md for what comes next.
set -eu

PATH=$PATH:/usr/local/sbin:/usr/sbin:/sbin
export PATH
DEBIAN_FRONTEND=noninteractive
export DEBIAN_FRONTEND

DEPLOY_USER=deploy
KEYRING=/etc/apt/keyrings/docker.asc
DOCKER_SOURCES=/etc/apt/sources.list.d/docker.sources
DAEMON_JSON=/etc/docker/daemon.json
SSHD_DROPIN=/etc/ssh/sshd_config.d/00-statusly.conf
AUTO_UPGRADES=/etc/apt/apt.conf.d/20auto-upgrades

# Set to 1 by anything that changes the server.
changed=0
# Set to 1 once apt-get update ran in this run.
apt_updated=0

log() {
	printf '==> %s\n' "$*"
}

change() {
	changed=1
	printf '    %s\n' "$*"
}

die() {
	printf 'bootstrap-server: %s\n' "$*" >&2
	exit 1
}

# write_file <path> <mode> <content>: writes the file only when its content
# or mode differs. Returns 0 when it wrote, 1 when the file was already right.
write_file() {
	path=$1 mode=$2 content=$3
	if [ -f "$path" ] && [ "$(cat "$path")" = "$content" ] &&
		[ "$(stat -c %a "$path")" = "$mode" ]; then
		return 1
	fi
	mkdir -p "$(dirname "$path")"
	tmp=$(mktemp "$path.XXXXXX")
	printf '%s\n' "$content" >"$tmp"
	chmod "$mode" "$tmp"
	mv "$tmp" "$path"
	change "wrote $path"
	return 0
}

installed() {
	dpkg-query -W -f '${Status}' "$1" 2>/dev/null | grep -q 'install ok installed'
}

apt_update() {
	if [ "$apt_updated" = 0 ]; then
		apt-get update -q </dev/null
		apt_updated=1
	fi
}

# apt_install <package>...: installs the packages that aren't installed yet.
apt_install() {
	missing=
	for p in "$@"; do
		installed "$p" || missing="$missing $p"
	done
	[ -n "$missing" ] || return 0
	apt_update
	# shellcheck disable=SC2086 # one word per package
	apt-get install -y -q --no-install-recommends $missing </dev/null
	change "installed$missing"
}

# --- Checks ------------------------------------------------------------------

[ "$(id -u)" = 0 ] || die "run this as root"
[ -r /etc/os-release ] || die "no /etc/os-release: this needs Debian or Ubuntu"
# shellcheck disable=SC1091 # the server's own file
. /etc/os-release
case ${ID:-} in
debian | ubuntu) ;;
*) die "this needs Debian or Ubuntu, not '${ID:-unknown}'" ;;
esac
[ -n "${VERSION_CODENAME:-}" ] || die "no VERSION_CODENAME in /etc/os-release"
command -v systemctl >/dev/null || die "this needs systemd"

# SSH goes key-only below: without a key for root, that locks everyone out.
ROOT_KEYS=/root/.ssh/authorized_keys
grep -qs '^[^#[:space:]]' "$ROOT_KEYS" ||
	die "$ROOT_KEYS has no keys: add yours first, or this locks you out"

# --- Base packages -----------------------------------------------------------

log "Packages"
apt_install ca-certificates curl ufw unattended-upgrades openssh-server

# --- Docker ------------------------------------------------------------------

log "Docker"
# Docker's own repository, for the current Engine and compose plugin.
install -d -m 0755 /etc/apt/keyrings
if [ ! -s "$KEYRING" ]; then
	curl -fsSL "https://download.docker.com/linux/$ID/gpg" -o "$KEYRING.tmp"
	chmod 0644 "$KEYRING.tmp"
	mv "$KEYRING.tmp" "$KEYRING"
	change "added Docker's signing key"
fi
if write_file "$DOCKER_SOURCES" 644 "Types: deb
URIs: https://download.docker.com/linux/$ID
Suites: $VERSION_CODENAME
Components: stable
Architectures: $(dpkg --print-architecture)
Signed-By: $KEYRING"; then
	apt_updated=0
fi
# Debian's and Ubuntu's own packages clash with Docker's.
for p in docker.io docker-doc docker-compose podman-docker containerd runc; do
	if installed "$p"; then
		apt-get remove -y -q "$p" </dev/null
		change "removed $p"
	fi
done

# Logs rotate at 5 x 10 MB per container. This applies to containers created
# after it changes: recreate older ones (docker compose up -d --force-recreate).
daemon_changed=0
write_file "$DAEMON_JSON" 644 '{
  "log-driver": "json-file",
  "log-opts": {
    "max-size": "10m",
    "max-file": "5"
  }
}' && daemon_changed=1

docker_new=0
installed docker-ce || docker_new=1
apt_install docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin

if ! systemctl is-enabled --quiet docker; then
	systemctl enable docker
	change "enabled docker"
fi
if ! systemctl is-active --quiet docker; then
	systemctl start docker
	change "started docker"
elif [ "$daemon_changed" = 1 ] && [ "$docker_new" = 0 ]; then
	# A fresh install started with this daemon.json already in place.
	systemctl restart docker
	change "restarted docker for the new daemon.json"
fi

# --- The deploy user ---------------------------------------------------------

log "User $DEPLOY_USER"
if ! id "$DEPLOY_USER" >/dev/null 2>&1; then
	# No password: it signs in with a key only.
	useradd --create-home --shell /bin/bash --groups docker "$DEPLOY_USER"
	change "created $DEPLOY_USER"
fi
if ! id -nG "$DEPLOY_USER" | tr ' ' '\n' | grep -qx docker; then
	usermod -aG docker "$DEPLOY_USER"
	change "added $DEPLOY_USER to the docker group"
fi
DEPLOY_HOME=$(getent passwd "$DEPLOY_USER" | cut -d: -f6)
if [ ! -d "$DEPLOY_HOME/.ssh" ]; then
	install -d -m 0700 -o "$DEPLOY_USER" -g "$DEPLOY_USER" "$DEPLOY_HOME/.ssh"
	change "created $DEPLOY_HOME/.ssh"
fi
# The same keys as root, kept in step on every run.
if write_file "$DEPLOY_HOME/.ssh/authorized_keys" 600 "$(cat "$ROOT_KEYS")"; then
	chown "$DEPLOY_USER:$DEPLOY_USER" "$DEPLOY_HOME/.ssh/authorized_keys"
fi

# --- SSH ---------------------------------------------------------------------

log "SSH"
# sshd takes the first value it reads, and reads sshd_config.d in name order
# where sshd_config includes it, so 00- wins over a cloud image's 50-cloud-init.conf.
grep -Eqi '^[[:space:]]*Include[[:space:]]+/etc/ssh/sshd_config\.d/' /etc/ssh/sshd_config ||
	die "/etc/ssh/sshd_config doesn't include /etc/ssh/sshd_config.d/*.conf"
if write_file "$SSHD_DROPIN" 644 "# Written by scripts/bootstrap-server.sh: keys only.
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin prohibit-password
PubkeyAuthentication yes"; then
	install -d -m 0755 /run/sshd
	sshd -t || {
		rm -f "$SSHD_DROPIN"
		die "sshd rejected $SSHD_DROPIN; removed it again"
	}
	systemctl reload ssh 2>/dev/null || systemctl reload sshd
	change "reloaded sshd"
fi

# --- Firewall ----------------------------------------------------------------

log "Firewall"
# ufw prints "Skipping adding existing rule" for a rule it has: no change.
for rule in 22/tcp 80/tcp 443/tcp 443/udp; do
	if ufw allow "$rule" | grep -qv '^Skipping'; then
		change "allowed $rule"
	fi
done
# Defaults are only read when ufw starts: set them before enabling.
grep -qx 'DEFAULT_INPUT_POLICY="DROP"' /etc/default/ufw || {
	ufw default deny incoming
	change "ufw denies incoming by default"
}
grep -qx 'DEFAULT_OUTPUT_POLICY="ACCEPT"' /etc/default/ufw || {
	ufw default allow outgoing
	change "ufw allows outgoing by default"
}
if ! ufw status | grep -q '^Status: active'; then
	ufw --force enable
	change "enabled ufw"
fi
# Rules this script didn't add stay, but say so.
extra=$(ufw show added | sed -n 's/^ufw //p' |
	grep -vxE 'allow (22/tcp|80/tcp|443/tcp|443/udp)' || true)
if [ -n "$extra" ]; then
	printf '    other ufw rules, not added by this script:\n'
	printf '%s\n' "$extra" | sed 's/^/      /'
fi

# --- Unattended upgrades -----------------------------------------------------

log "Unattended upgrades"
# The distribution's own 50unattended-upgrades picks the security updates.
write_file "$AUTO_UPGRADES" 644 'APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";' || true
if ! systemctl is-enabled --quiet unattended-upgrades; then
	systemctl enable --now unattended-upgrades
	change "enabled unattended-upgrades"
fi

# --- Done --------------------------------------------------------------------

if [ "$changed" = 0 ]; then
	log "No changes: the server was already set up"
else
	log "Done. Next: sign in as $DEPLOY_USER and follow Install on a server in README.md"
fi
