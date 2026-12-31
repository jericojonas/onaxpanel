#!/usr/bin/env bash
# OnaxPanel installer for a fresh Ubuntu 24.04 server.
#
#   sudo bash install.sh [install] --domain panel.example.com --email admin@example.com
#   sudo bash install.sh update        # rebuild and redeploy code, keep data/config
#   sudo bash install.sh ssl           # (re)issue the panel Let's Encrypt certificate
#   sudo bash install.sh backup        # configure restic offsite backup
#   sudo bash install.sh lock-ssh      # allow SSH only through WireGuard
#
# Run "bash install.sh --help" for every option.
set -Eeuo pipefail
umask 022
export LC_ALL=C DEBIAN_FRONTEND=noninteractive
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

REPO_URL=${NUSA_REPO_URL:-https://github.com/jericojonas/onaxpanel.git}
REPO_BRANCH=${NUSA_REPO_BRANCH:-main}
SRC_DIR=/opt/nusapanel/src
SUMMARY=/root/nusapanel-install.txt
STATE=/etc/nusapanel/install.env

COMMAND=install
DOMAIN=""
EMAIL=""
WG_MODE=""
WG_SUBNET=10.88.0
WG_PORT=51820
WG_ADDRESS=""
WG_PEER_PUBKEY=""
WG_ENDPOINT=""
WG_PEER_ALLOWED=""
ADMIN_IPS=""
PUBLIC_IP=""
SITES_GB=""
ASSUME_YES=0

c_ok=$'\e[32m'; c_warn=$'\e[33m'; c_err=$'\e[31m'; c_b=$'\e[1m'; c_0=$'\e[0m'
[ -t 1 ] || { c_ok=""; c_warn=""; c_err=""; c_b=""; c_0=""; }
step() { printf '\n%s==> %s%s\n' "$c_b" "$*" "$c_0"; }
ok() { printf '%s  ✓ %s%s\n' "$c_ok" "$*" "$c_0"; }
warn() { printf '%s  ! %s%s\n' "$c_warn" "$*" "$c_0" >&2; }
die() { printf '%sERROR: %s%s\n' "$c_err" "$*" "$c_0" >&2; exit 1; }
trap 'die "command failed at line $LINENO: $BASH_COMMAND"' ERR

usage() {
  cat <<'EOF'
OnaxPanel installer (Ubuntu 24.04, run as root)

Commands:
  install (default)  Full installation; safe to re-run (keeps data and config)
  update             Pull latest source, rebuild, redeploy binaries/UI/scripts
  ssl                Issue or renew the panel Let's Encrypt certificate
  backup             Configure restic offsite backup (S3 / DigitalOcean Spaces)
  lock-ssh           Remove public SSH access; keep SSH only via WireGuard admin IPs

Install options:
  --domain NAME          Panel domain, e.g. hosting.example.com (required)
  --email ADDRESS        Let's Encrypt account e-mail (recommended)
  --wg-mode MODE         server (default): this server becomes a WireGuard server
                         join: connect to an existing WireGuard hub
                         none: no WireGuard (panel limited to --admin-ip)
  --wg-subnet A.B.C      server mode subnet prefix (default 10.88.0 -> server .1, admin .2)
  --wg-port PORT         server mode UDP port (default 51820)
  --wg-address CIDR      join mode: this server's address, e.g. 10.77.0.10/32
  --wg-peer-pubkey KEY   join mode: hub public key
  --wg-endpoint H:P      join mode: hub endpoint, e.g. 203.0.113.5:51820
  --wg-allowed-ips LIST  join mode: hub-side IPs routed via the tunnel (comma separated)
  --admin-ip LIST        WireGuard/private IPs allowed to use SSH and the panel (comma separated)
  --public-ip IP         Override detected public IPv4
  --sites-gb N           Size of the XFS website storage (default: up to 64 GiB)
  -y, --yes              Do not ask questions; fail if required values are missing

Environment variables:
  GITHUB_TOKEN           Optional read-only token for private forks or mirrored repositories
  NUSA_BACKUP_REPO, NUSA_BACKUP_KEY_ID, NUSA_BACKUP_SECRET   restic S3 backup (optional)
  NUSA_TELEGRAM_TOKEN, NUSA_TELEGRAM_CHAT                    failure alerts (optional)
  NUSA_PHP_VERSIONS      Extra PHP versions for websites, e.g. "8.1 8.2 8.4" (optional;
                         installed from the ondrej/php PPA, also honoured by "update")
EOF
}

ask() { # ask VAR "prompt" [default]
  local __var=$1 __prompt=$2 __def=${3:-} __ans=""
  if [ -n "${!__var}" ]; then return; fi
  if [ "$ASSUME_YES" = 1 ] || [ ! -r /dev/tty ]; then
    [ -n "$__def" ] || die "missing required value: $__prompt (see --help)"
    printf -v "$__var" '%s' "$__def"; return
  fi
  if [ -n "$__def" ]; then
    read -r -p "$__prompt [$__def]: " __ans </dev/tty || true
  else
    read -r -p "$__prompt: " __ans </dev/tty || true
  fi
  printf -v "$__var" '%s' "${__ans:-$__def}"
}

parse_args() {
  if [ $# -gt 0 ]; then
    case "$1" in
      install|update|ssl|backup|lock-ssh) COMMAND=$1; shift ;;
    esac
  fi
  while [ $# -gt 0 ]; do
    case "$1" in
      --domain|--email|--wg-mode|--wg-subnet|--wg-port|--wg-address|--wg-peer-pubkey|--wg-endpoint|--wg-allowed-ips|--admin-ip|--public-ip|--sites-gb)
        [ $# -ge 2 ] && [[ $2 != --* ]] || die "missing value for $1" ;;
    esac
    case "$1" in
      --domain) DOMAIN=${2:-}; shift 2 ;;
      --email) EMAIL=${2:-}; shift 2 ;;
      --wg-mode) WG_MODE=${2:-}; shift 2 ;;
      --wg-subnet) WG_SUBNET=${2:-}; shift 2 ;;
      --wg-port) WG_PORT=${2:-}; shift 2 ;;
      --wg-address) WG_ADDRESS=${2:-}; shift 2 ;;
      --wg-peer-pubkey) WG_PEER_PUBKEY=${2:-}; shift 2 ;;
      --wg-endpoint) WG_ENDPOINT=${2:-}; shift 2 ;;
      --wg-allowed-ips) WG_PEER_ALLOWED=${2:-}; shift 2 ;;
      --admin-ip) ADMIN_IPS=${2:-}; shift 2 ;;
      --public-ip) PUBLIC_IP=${2:-}; shift 2 ;;
      --sites-gb) SITES_GB=${2:-}; shift 2 ;;
      -y|--yes) ASSUME_YES=1; shift ;;
      -h|--help) usage; exit 0 ;;
      *) die "unknown option: $1 (see --help)" ;;
    esac
  done
}

require_platform() {
  [ "$(id -u)" -eq 0 ] || die "run as root (sudo bash install.sh ...)"
  [ -r /etc/os-release ] || die "cannot detect operating system"
  # shellcheck disable=SC1091
  . /etc/os-release
  [ "${ID:-}" = ubuntu ] && [ "${VERSION_ID:-}" = 24.04 ] ||
    die "OnaxPanel requires Ubuntu 24.04 LTS (found ${PRETTY_NAME:-unknown})"
  case "$(uname -m)" in x86_64|aarch64) ;; *) die "unsupported CPU architecture $(uname -m)" ;; esac
  [ -d /run/systemd/system ] || die "systemd is required"
}

valid_domain() { [[ $1 =~ ^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$ ]]; }
valid_ipv4() { [[ $1 =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]]; }
valid_cidr() { [[ $1 =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}(/[0-9]{1,2})?$ ]]; }

load_state() {
  if [ -f "$STATE" ]; then
    # shellcheck disable=SC1090
    . "$STATE"
    DOMAIN=${DOMAIN:-${NUSA_DOMAIN:-}}
    EMAIL=${EMAIL:-${NUSA_EMAIL:-}}
    WG_MODE=${WG_MODE:-${NUSA_WG_MODE:-}}
    ADMIN_IPS=${ADMIN_IPS:-${NUSA_ADMIN_IPS:-}}
  fi
  if [ -z "$DOMAIN" ] && [ -f /etc/nusapanel/web.json ] && command -v jq >/dev/null; then
    DOMAIN=$(jq -r '.panel.host // empty' /etc/nusapanel/web.json)
  fi
}

save_state() {
  install -d -o root -g nusaweb -m 0750 /etc/nusapanel
  cat > "$STATE" <<EOF
NUSA_DOMAIN=$DOMAIN
NUSA_EMAIL=$EMAIL
NUSA_WG_MODE=$WG_MODE
NUSA_ADMIN_IPS=$ADMIN_IPS
EOF
  chmod 0600 "$STATE"
}

detect_public_ip() {
  if [ -z "$PUBLIC_IP" ]; then
    PUBLIC_IP=$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<NF;i++) if($i=="src"){print $(i+1); exit}}')
  fi
  valid_ipv4 "${PUBLIC_IP:-}" || die "cannot detect public IPv4; pass --public-ip"
  case "$PUBLIC_IP" in
    10.*|192.168.*|172.1[6-9].*|172.2[0-9].*|172.3[01].*)
      warn "detected IP $PUBLIC_IP looks private; pass --public-ip if the server is behind NAT" ;;
  esac
}

collect_install_options() {
  ask DOMAIN "Domain panel (contoh: hosting.domainanda.com)"
  DOMAIN=$(printf '%s' "$DOMAIN" | tr 'A-Z' 'a-z')
  valid_domain "$DOMAIN" || die "invalid panel domain: $DOMAIN"
  ask EMAIL "E-mail untuk Let's Encrypt (kosongkan jika tidak ada)" "-"
  [ "$EMAIL" = "-" ] && EMAIL=""
  if [ -f /etc/wireguard/wg0.conf ] && [ -z "$WG_MODE" ]; then
    WG_MODE=existing
  fi
  ask WG_MODE "Mode WireGuard (server/join/none)" server
  case "$WG_MODE" in
    server)
      [[ $WG_SUBNET =~ ^([0-9]{1,3}\.){2}[0-9]{1,3}$ ]] || die "--wg-subnet must look like 10.88.0"
      ADMIN_IPS=${ADMIN_IPS:-$WG_SUBNET.2}
      ;;
    join)
      ask WG_ADDRESS "Alamat WireGuard server ini (contoh 10.77.0.10/32)"
      ask WG_PEER_PUBKEY "Public key hub WireGuard"
      ask WG_ENDPOINT "Endpoint hub (IP:port)"
      ask WG_PEER_ALLOWED "IP di sisi hub yang dirutekan lewat tunnel (pisahkan koma)"
      ask ADMIN_IPS "IP WireGuard admin yang boleh SSH dan membuka panel (pisahkan koma)"
      valid_cidr "$WG_ADDRESS" || die "invalid --wg-address"
      [[ $WG_PEER_PUBKEY =~ ^[A-Za-z0-9+/]{42,43}=$ ]] || die "invalid --wg-peer-pubkey"
      [[ $WG_ENDPOINT =~ ^[A-Za-z0-9.-]+:[0-9]+$ ]] || die "invalid --wg-endpoint"
      ;;
    none)
      ask ADMIN_IPS "IP yang boleh membuka panel (pisahkan koma)"
      ;;
    existing) [ -n "$ADMIN_IPS" ] || ask ADMIN_IPS "IP WireGuard admin (pisahkan koma)" ;;
    *) die "--wg-mode must be server, join or none" ;;
  esac
  local ip
  IFS=, read -r -a _ips <<<"$ADMIN_IPS"
  [ "${#_ips[@]}" -gt 0 ] || die "at least one admin IP is required"
  for ip in "${_ips[@]}"; do valid_cidr "$ip" || die "invalid admin IP: $ip"; done
  detect_public_ip
}

install_packages() {
  step "Memasang paket sistem"
  apt-get update -q
  apt-get install -y -q --no-install-recommends \
    acl ca-certificates certbot curl fail2ban git golang-go jq mariadb-server openssh-server openssl \
    php8.3-cli php8.3-curl php8.3-fpm php8.3-gd php8.3-intl php8.3-mbstring php8.3-mysql \
    php8.3-opcache php8.3-xml php8.3-zip polkitd qrencode restic ufw unattended-upgrades \
    util-linux wireguard-tools xfsprogs
  ok "paket terpasang"
}

install_extra_php() {
  local versions=${NUSA_PHP_VERSIONS:-}
  [ -n "$versions" ] || return 0
  step "Memasang versi PHP tambahan: $versions"
  local v pkgs=()
  for v in $versions; do
    [[ "$v" =~ ^[78]\.[0-9]$ ]] || die "invalid PHP version in NUSA_PHP_VERSIONS: $v"
    [ "$v" = 8.3 ] && continue
    pkgs+=("php$v-cli" "php$v-curl" "php$v-fpm" "php$v-gd" "php$v-intl" "php$v-mbstring"
      "php$v-mysql" "php$v-opcache" "php$v-xml" "php$v-zip")
  done
  [ "${#pkgs[@]}" -gt 0 ] || return 0
  if ! grep -rqs 'ppa.launchpadcontent.net/ondrej/php' /etc/apt/sources.list.d/; then
    apt-get install -y -q --no-install-recommends software-properties-common
    add-apt-repository -y ppa:ondrej/php
  fi
  apt-get update -q
  apt-get install -y -q --no-install-recommends "${pkgs[@]}"
  # Newer packages grab /usr/bin/php; keep the default CLI on 8.3.
  update-alternatives --set php /usr/bin/php8.3 >/dev/null 2>&1 || true
  # Websites run their own nusapanel-fpm@ pools; the distro-wide pools stay off.
  for v in $versions; do
    [ "$v" = 8.3 ] && continue
    systemctl disable --now "php$v-fpm" >/dev/null 2>&1 || true
  done
  ok "PHP tambahan siap: $versions"
}

fetch_source() {
  step "Menyiapkan source code"
  local here
  here=$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" 2>/dev/null && pwd || true)
  if [ -n "$here" ] && [ -f "$here/go.mod" ] && [ -d "$here/cmd/nusaweb" ] && [ "$here" != "$SRC_DIR" ]; then
    SRC=$here
    ok "memakai source lokal $SRC"
    return
  fi
  SRC=$SRC_DIR
  if [ -n "${GITHUB_TOKEN:-}" ]; then
    # Passed through the environment so the token never lands in .git/config or ps output.
    export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=http.https://github.com/.extraheader
    GIT_CONFIG_VALUE_0="Authorization: Basic $(printf 'x-access-token:%s' "$GITHUB_TOKEN" | base64 -w0)"
    export GIT_CONFIG_VALUE_0
  fi
  if [ -d "$SRC/.git" ]; then
    git -C "$SRC" fetch --quiet origin "$REPO_BRANCH"
    git -C "$SRC" checkout --quiet "$REPO_BRANCH"
    git -C "$SRC" reset --quiet --hard "origin/$REPO_BRANCH"
  else
    install -d -m 0755 /opt/nusapanel
    GIT_TERMINAL_PROMPT=0 git clone --quiet --branch "$REPO_BRANCH" "$REPO_URL" "$SRC" ||
      die "cannot clone $REPO_URL (set GITHUB_TOKEN for private forks or mirrored repositories)"
  fi
  unset GIT_CONFIG_COUNT GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0
  chmod -R go-w "$SRC"
  ok "source $(git -C "$SRC" rev-parse --short HEAD) di $SRC"
}

build() {
  step "Mem-build nusaweb dan nusapanel-agent"
  local minor
  minor=$(go env GOVERSION | sed -E 's/^go1\.([0-9]+).*/\1/')
  [ "${minor:-0}" -ge 22 ] || die "Go 1.22+ is required (found $(go env GOVERSION))"
  BUILD_DIR=$(mktemp -d /tmp/nusapanel-build.XXXXXX)
  install -d -m 0700 /var/cache/nusapanel-build
  (
    cd "$SRC"
    export HOME=/var/cache/nusapanel-build GOPATH=/var/cache/nusapanel-build/go \
      GOCACHE=/var/cache/nusapanel-build/cache GOTOOLCHAIN=local CGO_ENABLED=0 GOFLAGS=-mod=readonly
    go build -trimpath -ldflags='-s -w' -o "$BUILD_DIR/nusaweb" ./cmd/nusaweb
    go build -trimpath -ldflags='-s -w' -o "$BUILD_DIR/nusapanel-agent" ./cmd/nusapanel-agent
  )
  ok "build selesai"
}

create_accounts_and_dirs() {
  step "Membuat akun layanan dan direktori"
  getent group nusaweb >/dev/null || groupadd --system nusaweb
  getent passwd nusaweb >/dev/null ||
    useradd --system --gid nusaweb --home-dir /nonexistent --no-create-home --shell /usr/sbin/nologin nusaweb
  getent group nusa-sftp >/dev/null || groupadd --system nusa-sftp

  install -d -o root -g nusaweb -m 0750 /etc/nusapanel /etc/nusapanel/tls /etc/nusapanel/tls/managed
  install -d -o root -g root -m 0700 /etc/nusapanel/backup /var/lib/nusapanel-backup
  install -d -o nusaweb -g nusaweb -m 0700 /var/lib/nusapanel /var/lib/nusapanel/dns-credentials
  install -d -o root -g root -m 0755 /srv/nusapanel /srv/nusapanel/sites /srv/nusapanel/panel \
    /srv/nusapanel/panel/public /srv/nusapanel/sites/default /srv/nusapanel/sites/default/public \
    /usr/local/share/nusapanel /usr/local/share/nusapanel/sites /usr/local/share/nusapanel/site-databases \
    /usr/local/libexec /etc/nusapanel-fpm /etc/ssh/nusapanel-sftp /etc/letsencrypt/renewal-hooks/deploy
  ok "akun nusaweb dan grup nusa-sftp siap"
}

setup_site_storage() {
  step "Menyiapkan penyimpanan website XFS dengan kuota"
  local mp=/srv/nusapanel/sites/managed
  if [ "$(findmnt -rn -M "$mp" -o FSTYPE 2>/dev/null || true)" = xfs ]; then
    ok "sudah ter-mount ($(df -h --output=size "$mp" | tail -1 | tr -d ' '))"
    return
  fi
  if grep -Fq /var/lib/nusapanel-sites.img /etc/fstab; then
    mount "$mp" || die "site storage is in /etc/fstab but cannot be mounted; inspect it manually"
    ok "di-mount ulang"
    return
  fi
  local avail
  avail=$(( $(df -B1 --output=avail /var/lib | tail -1) / 1073741824 ))
  if [ -z "$SITES_GB" ]; then
    SITES_GB=$(( avail - 20 ))
    [ "$SITES_GB" -gt 64 ] && SITES_GB=64
  fi
  [ "$SITES_GB" -ge 5 ] 2>/dev/null ||
    die "not enough free disk for website storage (${avail} GiB free; need at least 25 GiB)"
  NUSAPANEL_SITES_GB=$SITES_GB sh "$SRC/deploy/nusapanel-site-storage-setup.sh"
  ok "${SITES_GB} GiB XFS dengan kuota per website"
}

install_panel_assets() {
  local f
  for f in index.html logo.svg logo.png favicon.png apple-touch-icon.png boot.js i18n.js app.js hosting.js features.js extras.js styles.css; do
    install -m 0644 "$SRC/$f" "$1/$f"
  done
}

install_files() {
  step "Memasang program, skrip, dan layanan"
  local d=$SRC/deploy
  install -o root -g root -m 0755 "$BUILD_DIR/nusaweb" /usr/local/bin/nusaweb
  install -o root -g root -m 0755 "$BUILD_DIR/nusapanel-agent" /usr/local/sbin/nusapanel-agent
  rm -rf "$BUILD_DIR"

  install -m 0755 "$d/nusapanel-backup.sh" /usr/local/sbin/nusapanel-backup
  install -m 0755 "$d/nusapanel-backup-alert.sh" /usr/local/sbin/nusapanel-backup-alert
  install -m 0755 "$d/nusapanel-health.sh" /usr/local/sbin/nusapanel-health
  install -m 0750 "$d/nusapanel-database-create.sh" /usr/local/libexec/nusapanel-database-create
  install -m 0750 "$d/nusapanel-site-quota-set.sh" /usr/local/libexec/nusapanel-site-quota-set
  install -m 0755 "$d/nusapanel-quota-check.sh" /usr/local/libexec/nusapanel-quota-check
  install -m 0755 "$d/nusapanel-cert-deploy.sh" /etc/letsencrypt/renewal-hooks/deploy/nusapanel

  local unit
  for unit in nusaweb.service nusapanel-agent.service nusapanel-fpm@.service \
    nusapanel-backup.service nusapanel-backup.timer nusapanel-backup-alert.service \
    nusapanel-health.service nusapanel-health.timer nusapanel-health-alert.service; do
    install -m 0644 "$d/$unit" "/etc/systemd/system/$unit"
  done
  install -m 0644 "$d/nusapanel-tmpfiles.conf" /etc/tmpfiles.d/nusapanel.conf
  install -d -m 0755 /etc/polkit-1/rules.d
  install -m 0644 "$d/50-nusapanel-service-control.rules" /etc/polkit-1/rules.d/50-nusapanel-service-control.rules
  install -m 0644 "$d/php-nusapanel.ini" /etc/php/8.3/fpm/conf.d/99-nusapanel.ini
  install -m 0644 "$d/fail2ban-sshd.local" /etc/fail2ban/jail.d/sshd.local

  install_panel_assets /srv/nusapanel/panel/public
  [ -f /srv/nusapanel/sites/default/public/index.html ] ||
    install -m 0644 "$d/default-site/index.html" /srv/nusapanel/sites/default/public/index.html

  systemd-tmpfiles --create /etc/tmpfiles.d/nusapanel.conf
  systemctl daemon-reload
  ok "file terpasang"
}

tune_php_pool() {
  local pool=/etc/php/8.3/fpm/pool.d/www.conf
  grep -q '^; NusaPanel single-owner pool tuning' "$pool" && return
  cp -p "$pool" "$pool.before-nusapanel"
  sed -i -E 's/^pm = .*/pm = ondemand/; s/^pm.max_children = .*/pm.max_children = 4/;
    s/^(pm.(start_servers|min_spare_servers|max_spare_servers) = .*)/; \1/' "$pool"
  printf '\n; NusaPanel single-owner pool tuning\npm.process_idle_timeout = 10s\npm.max_requests = 500\nrequest_terminate_timeout = 60s\nsecurity.limit_extensions = .php\n' >> "$pool"
}

write_panel_config() {
  step "Menulis konfigurasi panel"
  local ips_json
  ips_json=$(printf '%s' "$ADMIN_IPS" | jq -R 'split(",") | map(gsub("\\s"; "")) | map(select(length > 0)) |
    map(if test("/") then . else . + "/32" end)')
  if [ ! -f /etc/nusapanel/web.json ]; then
    jq -n --arg host "$DOMAIN" --argjson ips "$ips_json" '{
      listen: "0.0.0.0:80",
      max_request_body_bytes: 67108864,
      tls: {listen: "0.0.0.0:443", cert_file: "/etc/nusapanel/tls/fullchain.pem", key_file: "/etc/nusapanel/tls/privkey.pem"},
      sites: [
        {hosts: [$host], root: "/srv/nusapanel/panel/public", https_redirect: true},
        {hosts: ["*"], root: "/srv/nusapanel/sites/default/public"}
      ],
      panel: {
        host: $host, username: "admin",
        password_hash_file: "/var/lib/nusapanel/admin.bcrypt",
        initial_password_file: "/var/lib/nusapanel/initial-password",
        mfa_state_file: "/var/lib/nusapanel/mfa.json",
        admin_allowed_ips: $ips, data_root: "/srv/nusapanel",
        service_management: true,
        dns_credentials_dir: "/var/lib/nusapanel/dns-credentials"
      },
      managed: {registry: "/etc/nusapanel/sites.json", acme_webroot: "/var/lib/nusapanel-acme",
        agent_socket: "/run/nusapanel-agent/agent.sock"}
    }' > /etc/nusapanel/web.json
    ok "web.json dibuat"
  else
    local tmp
    tmp=$(mktemp /etc/nusapanel/.web.json.XXXXXX)
    jq --argjson ips "$ips_json" '.panel.admin_allowed_ips = ((.panel.admin_allowed_ips // []) + $ips | unique)' \
      /etc/nusapanel/web.json > "$tmp"
    mv -f "$tmp" /etc/nusapanel/web.json
    ok "web.json sudah ada; IP admin digabungkan, konfigurasi lain dipertahankan"
  fi
  chown root:nusaweb /etc/nusapanel/web.json
  chmod 0640 /etc/nusapanel/web.json
  if [ ! -f /etc/nusapanel/sites.json ]; then
    printf '{\n  "version": 1,\n  "sites": []\n}\n' > /etc/nusapanel/sites.json
  fi
  chown root:nusaweb /etc/nusapanel/sites.json
  chmod 0640 /etc/nusapanel/sites.json

  [ -f /var/lib/nusapanel/mfa.json ] ||
    install -o nusaweb -g nusaweb -m 0600 "$SRC/deploy/mfa-initial.json" /var/lib/nusapanel/mfa.json

  ADMIN_PASSWORD=""
  if [ ! -f /var/lib/nusapanel/admin.bcrypt ]; then
    ADMIN_PASSWORD=$(openssl rand -base64 30 | tr -d '/+=\n' | cut -c1-24)
    printf '%s' "$ADMIN_PASSWORD" | /usr/local/bin/nusaweb hash-password > /var/lib/nusapanel/admin.bcrypt.new
    printf '%s\n' "$ADMIN_PASSWORD" > /var/lib/nusapanel/initial-password.new
    chown nusaweb:nusaweb /var/lib/nusapanel/admin.bcrypt.new /var/lib/nusapanel/initial-password.new
    chmod 0600 /var/lib/nusapanel/admin.bcrypt.new /var/lib/nusapanel/initial-password.new
    mv -f /var/lib/nusapanel/initial-password.new /var/lib/nusapanel/initial-password
    mv -f /var/lib/nusapanel/admin.bcrypt.new /var/lib/nusapanel/admin.bcrypt
    ok "kata sandi admin awal dibuat"
  fi

  if [ ! -f /etc/nusapanel/tls/fullchain.pem ]; then
    # Temporary self-signed certificate until Let's Encrypt succeeds.
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 30 \
      -subj "/CN=$DOMAIN" -addext "subjectAltName=DNS:$DOMAIN" \
      -keyout /etc/nusapanel/tls/privkey.pem -out /etc/nusapanel/tls/fullchain.pem 2>/dev/null
    chown root:nusaweb /etc/nusapanel/tls/privkey.pem /etc/nusapanel/tls/fullchain.pem
    chmod 0640 /etc/nusapanel/tls/privkey.pem /etc/nusapanel/tls/fullchain.pem
    ok "sertifikat sementara (self-signed) dibuat"
  fi
}

setup_wireguard() {
  step "Menyiapkan WireGuard ($WG_MODE)"
  WG_CLIENT_FILE=""
  if [ -f /etc/wireguard/wg0.conf ]; then
    ok "wg0.conf sudah ada; tidak diubah"
  elif [ "$WG_MODE" = server ]; then
    umask 077
    local spriv spub cpriv cpub
    spriv=$(wg genkey); spub=$(printf '%s' "$spriv" | wg pubkey)
    cpriv=$(wg genkey); cpub=$(printf '%s' "$cpriv" | wg pubkey)
    local admin=${ADMIN_IPS%%,*}; admin=${admin%/*}
    cat > /etc/wireguard/wg0.conf <<EOF
[Interface]
Address = $WG_SUBNET.1/24
ListenPort = $WG_PORT
PrivateKey = $spriv

[Peer]
# NusaPanel admin
PublicKey = $cpub
AllowedIPs = $admin/32
EOF
    WG_CLIENT_FILE=/root/nusapanel-admin-wireguard.conf
    cat > "$WG_CLIENT_FILE" <<EOF
[Interface]
Address = $admin/32
PrivateKey = $cpriv

[Peer]
PublicKey = $spub
Endpoint = $PUBLIC_IP:$WG_PORT
AllowedIPs = $WG_SUBNET.1/32
PersistentKeepalive = 25
EOF
    umask 022
    ok "server WireGuard $WG_SUBNET.1, konfigurasi admin: $WG_CLIENT_FILE"
  elif [ "$WG_MODE" = join ]; then
    umask 077
    local priv
    priv=$(wg genkey)
    WG_JOIN_PUBKEY=$(printf '%s' "$priv" | wg pubkey)
    cat > /etc/wireguard/wg0.conf <<EOF
[Interface]
Address = $WG_ADDRESS
PrivateKey = $priv

[Peer]
PublicKey = $WG_PEER_PUBKEY
Endpoint = $WG_ENDPOINT
AllowedIPs = $WG_PEER_ALLOWED
PersistentKeepalive = 25
EOF
    umask 022
    ok "bergabung ke hub $WG_ENDPOINT; public key server ini: $WG_JOIN_PUBKEY"
  else
    ok "WireGuard dilewati"
    return
  fi
  systemctl enable --now wg-quick@wg0 >/dev/null 2>&1 || systemctl restart wg-quick@wg0
}

setup_firewall_and_ssh() {
  step "Mengatur firewall, SSH, dan fail2ban"
  ufw default deny incoming >/dev/null
  ufw default allow outgoing >/dev/null
  ufw allow 80/tcp >/dev/null
  ufw allow 443/tcp >/dev/null
  # Public SSH stays open until "install.sh lock-ssh" confirms WireGuard access works.
  if ! grep -q 'nusapanel-ssh-locked' <<<"$(ufw status)"; then
    ufw allow 22/tcp comment nusapanel-ssh-public >/dev/null
  fi
  [ "$WG_MODE" = server ] && ufw allow "$WG_PORT/udp" comment nusapanel-wireguard >/dev/null
  local ip
  IFS=, read -r -a _ips <<<"$ADMIN_IPS"
  for ip in "${_ips[@]}"; do
    if [ -f /etc/wireguard/wg0.conf ]; then
      ufw allow in on wg0 from "$ip" to any port 22 proto tcp >/dev/null
      ufw allow in on wg0 from "$ip" to any port 443 proto tcp >/dev/null
    fi
  done
  ufw --force enable >/dev/null
  ok "UFW aktif (80/443 publik, SSH+panel admin lewat WireGuard)"

  install -m 0644 "$SRC/deploy/sshd-nusapanel-sftp.conf" /etc/ssh/sshd_config.d/50-nusapanel-sftp.conf
  if [ -s /root/.ssh/authorized_keys ]; then
    install -m 0644 "$SRC/deploy/sshd-nusapanel-hardening.conf" /etc/ssh/sshd_config.d/60-nusapanel-hardening.conf
    ok "login SSH dengan password dimatikan (hanya kunci SSH)"
  else
    warn "/root/.ssh/authorized_keys kosong; login password SSH TIDAK dimatikan agar Anda tidak terkunci"
  fi
  install -d -o root -g root -m 0755 /run/sshd
  sshd -t || die "sshd configuration test failed"
  systemctl reload ssh 2>/dev/null || systemctl restart ssh
  systemctl enable --now fail2ban >/dev/null 2>&1
  systemctl restart fail2ban
  systemctl enable --now unattended-upgrades >/dev/null 2>&1 || true
  ok "SFTP chroot, fail2ban, dan update keamanan otomatis aktif"
}

start_services() {
  step "Menjalankan layanan"
  systemctl enable --now mariadb >/dev/null 2>&1
  tune_php_pool
  systemctl enable php8.3-fpm >/dev/null 2>&1
  systemctl restart php8.3-fpm
  systemctl enable nusapanel-agent nusaweb nusapanel-health.timer certbot.timer >/dev/null 2>&1
  systemctl restart nusapanel-agent
  systemctl restart nusaweb
  systemctl start nusapanel-health.timer certbot.timer
  if [ -f /etc/nusapanel/backup/restic.env ]; then
    systemctl enable --now nusapanel-backup.timer >/dev/null 2>&1
  fi
  sleep 2
  local unit
  for unit in mariadb php8.3-fpm nusapanel-agent nusaweb; do
    systemctl is-active --quiet "$unit" || die "$unit failed to start; see: journalctl -u $unit -n 50"
  done
  ok "nusaweb, agent, MariaDB, dan PHP-FPM aktif"
}

issue_panel_ssl() {
  step "Menerbitkan sertifikat SSL panel ($DOMAIN)"
  detect_public_ip
  local resolved status
  if resolved=$(if getent ahostsv4 "$DOMAIN"; then :; else exit "$?"; fi); then
    resolved=$(printf '%s\n' "$resolved" | awk '{print $1}' | sort -u | tr '\n' ' ')
  else
    status=$?
    [ "$status" -eq 2 ] || die "DNS lookup failed for $DOMAIN (getent exit $status)"
    resolved=""
  fi
  if [[ " $resolved " != *" $PUBLIC_IP "* ]]; then
    warn "DNS $DOMAIN belum mengarah ke $PUBLIC_IP (sekarang: ${resolved:-tidak ada})."
    warn "Buat record A $DOMAIN -> $PUBLIC_IP, lalu jalankan: sudo bash $SRC/install.sh ssl"
    SSL_STATUS="belum (DNS belum mengarah ke server)"
    return 0
  fi
  local -a account=(--register-unsafely-without-email)
  [ -n "$EMAIL" ] && account=(-m "$EMAIL")
  if certbot certonly --webroot -w /srv/nusapanel/panel/public -d "$DOMAIN" --key-type ecdsa \
      --non-interactive --agree-tos --keep-until-expiring "${account[@]}"; then
    RENEWED_LINEAGE=/etc/letsencrypt/live/$DOMAIN /etc/letsencrypt/renewal-hooks/deploy/nusapanel
    SSL_STATUS="aktif (Let's Encrypt, perpanjangan otomatis)"
    ok "sertifikat terpasang"
  else
    warn "certbot gagal; panel memakai sertifikat sementara. Coba lagi: sudo bash $SRC/install.sh ssl"
    SSL_STATUS="gagal (lihat /var/log/letsencrypt/letsencrypt.log)"
  fi
}

configure_backup() {
  local repo=${NUSA_BACKUP_REPO:-} key=${NUSA_BACKUP_KEY_ID:-} secret=${NUSA_BACKUP_SECRET:-}
  if [ "$COMMAND" = backup ]; then
    ask repo "Repositori restic (contoh s3:https://sgp1.digitaloceanspaces.com/bucket/nusapanel)"
    ask key "Access key ID"
    if [ -z "$secret" ] && [ -r /dev/tty ]; then
      read -r -s -p "Secret access key: " secret </dev/tty; echo
    fi
  fi
  if [ -z "$repo" ]; then
    BACKUP_STATUS="belum dikonfigurasi (jalankan: sudo bash $SRC/install.sh backup)"
    return 0
  fi
  [ -n "$key" ] && [ -n "$secret" ] || die "backup needs access key ID and secret"
  step "Mengatur backup offsite (restic)"
  install -d -m 0700 /etc/nusapanel/backup
  if [ ! -f /etc/nusapanel/backup/repository-password ]; then
    openssl rand -base64 48 | tr -d '\n' > /etc/nusapanel/backup/repository-password
    chmod 0600 /etc/nusapanel/backup/repository-password
  fi
  umask 077
  cat > /etc/nusapanel/backup/restic.env <<EOF
RESTIC_REPOSITORY=$repo
RESTIC_PASSWORD_FILE=/etc/nusapanel/backup/repository-password
RESTIC_CACHE_DIR=/var/cache/nusapanel-backup
AWS_ACCESS_KEY_ID=$key
AWS_SECRET_ACCESS_KEY=$secret
EOF
  umask 022
  (
    set -a
    # shellcheck disable=SC1091
    . /etc/nusapanel/backup/restic.env
    restic cat config >/dev/null 2>&1 || restic init
  ) || die "cannot open or initialize the restic repository"
  systemctl enable --now nusapanel-backup.timer >/dev/null 2>&1
  systemctl restart nusapanel-agent
  BACKUP_STATUS="aktif setiap hari 02:00 UTC ($repo)"
  ok "backup aktif. SIMPAN /etc/nusapanel/backup/repository-password di tempat aman di luar server!"
}

configure_telegram() {
  [ -n "${NUSA_TELEGRAM_TOKEN:-}" ] && [ -n "${NUSA_TELEGRAM_CHAT:-}" ] || return 0
  umask 077
  printf 'TELEGRAM_BOT_TOKEN=%s\nTELEGRAM_CHAT_ID=%s\n' "$NUSA_TELEGRAM_TOKEN" "$NUSA_TELEGRAM_CHAT" \
    > /etc/nusapanel/backup/telegram.env
  umask 022
  ok "notifikasi Telegram dikonfigurasi"
}

verify() {
  step "Verifikasi"
  local code i
  for i in $(seq 1 20); do
    ss -ltn 'sport = :443' | grep LISTEN >/dev/null && break
    sleep 1
  done
  code=$(curl -sk -o /dev/null -w '%{http_code}' --resolve "$DOMAIN:443:127.0.0.1" "https://$DOMAIN/" || true)
  [ "$code" = 403 ] && ok "panel menolak akses dari luar IP admin (HTTP 403)" ||
    warn "panel dari localhost mengembalikan HTTP $code (diharapkan 403)"
  code=$(curl -s -o /dev/null -w '%{http_code}' -H 'Host: contoh-tidak-ada.test' http://127.0.0.1/ || true)
  [ "$code" = 200 ] && ok "web server melayani situs default (HTTP 200)" || warn "situs default HTTP $code"
  if [ "$(findmnt -rn -M /srv/nusapanel/sites/managed -o FSTYPE)" = xfs ]; then
    ok "penyimpanan XFS + kuota ter-mount"
  else
    warn "penyimpanan website XFS tidak ter-mount"
  fi
}

write_summary() {
  local admin=${ADMIN_IPS%%,*}; admin=${admin%/*}
  local wg_ip=""
  [ "$WG_MODE" = server ] && wg_ip=$WG_SUBNET.1
  [ "$WG_MODE" = join ] && wg_ip=${WG_ADDRESS%/*}
  umask 077
  {
    echo "OnaxPanel — ringkasan instalasi ($(date -u '+%Y-%m-%d %H:%M UTC'))"
    echo
    echo "Panel           : https://$DOMAIN"
    echo "Username        : admin"
    if [ -n "${ADMIN_PASSWORD:-}" ]; then
      echo "Password awal   : $ADMIN_PASSWORD   (wajib diganti saat login pertama)"
    else
      echo "Password        : tidak diubah (instalasi sebelumnya)"
    fi
    echo "IP admin        : $ADMIN_IPS"
    echo "SSL panel       : ${SSL_STATUS:-tidak diubah}"
    echo "Backup          : ${BACKUP_STATUS:-tidak diubah}"
    echo "IP publik       : $PUBLIC_IP"
    echo
    echo "Langkah berikutnya:"
    echo " 1. DNS: buat record A  $DOMAIN -> $PUBLIC_IP  (lalu 'sudo bash $SRC/install.sh ssl' jika SSL belum aktif)."
    case "$WG_MODE" in
      server)
        echo " 2. WireGuard: impor /root/nusapanel-admin-wireguard.conf ke aplikasi WireGuard Anda"
        echo "    (atau pindai QR: qrencode -t ansiutf8 < /root/nusapanel-admin-wireguard.conf)." ;;
      join)
        echo " 2. WireGuard: tambahkan peer di hub Anda:"
        echo "    PublicKey = ${WG_JOIN_PUBKEY:-$(wg show wg0 public-key 2>/dev/null)}"
        echo "    AllowedIPs = $WG_ADDRESS" ;;
      *) echo " 2. Pastikan perangkat admin memakai IP $ADMIN_IPS." ;;
    esac
    if [ -n "$wg_ip" ]; then
      echo " 3. Di perangkat admin, arahkan $DOMAIN ke $wg_ip (file hosts), karena panel hanya"
      echo "    menerima koneksi dari $admin melalui WireGuard."
      echo " 4. Uji 'ssh root@$wg_ip' lewat WireGuard, lalu tutup SSH publik:"
      echo "    sudo bash $SRC/install.sh lock-ssh"
    fi
    echo " 5. Login panel, ganti password awal, lalu aktifkan 2FA di menu Keamanan."
    echo " 6. Jika memakai firewall cloud (mis. DigitalOcean), buka 80/443 TCP${WG_MODE:+ dan $WG_PORT/UDP untuk WireGuard server}."
    echo
    echo "Update ke versi terbaru : sudo GITHUB_TOKEN=... bash $SRC/install.sh update"
    echo "Hapus file ini setelah password dicatat: rm $SUMMARY"
  } > "$SUMMARY"
  umask 022
  printf '\n%s' "$c_b"; cat "$SUMMARY"; printf '%s\n' "$c_0"
  if [ "$WG_MODE" = server ] && [ -n "${WG_CLIENT_FILE:-}" ] && [ -t 1 ]; then
    echo "QR konfigurasi WireGuard admin:"
    qrencode -t ansiutf8 < "$WG_CLIENT_FILE"
  fi
}

cmd_install() {
  require_platform
  load_state
  collect_install_options
  install_packages
  install_extra_php
  fetch_source
  build
  create_accounts_and_dirs
  setup_site_storage
  install_files
  write_panel_config
  save_state
  setup_wireguard
  setup_firewall_and_ssh
  configure_telegram
  start_services
  configure_backup
  issue_panel_ssl
  verify
  write_summary
}

cmd_update() {
  require_platform
  load_state
  [ -f /etc/nusapanel/web.json ] || die "OnaxPanel is not installed; run install first"
  install_extra_php
  fetch_source
  build
  install_files
  systemctl restart nusapanel-agent
  systemctl reload-or-restart nusaweb
  sleep 2
  systemctl is-active --quiet nusapanel-agent && systemctl is-active --quiet nusaweb ||
    die "services failed after update; see journalctl -u nusaweb -u nusapanel-agent"
  ok "update selesai ($(git -C "$SRC" rev-parse --short HEAD 2>/dev/null || echo lokal))"
}

cmd_lock_ssh() {
  require_platform
  load_state
  [ -f /etc/wireguard/wg0.conf ] || die "WireGuard is not configured; refusing to close public SSH"
  local hs
  hs=$(wg show wg0 latest-handshakes 2>/dev/null | awk '$2 > 0' | wc -l)
  [ "$hs" -gt 0 ] || die "no WireGuard peer has connected yet; connect via WireGuard first"
  grep -q '22/tcp on wg0' <<<"$(ufw status)" || die "no WireGuard SSH rule found; refusing to lock SSH"
  if [ -n "${SSH_CONNECTION:-}" ]; then
    local server_ip
    server_ip=$(printf '%s' "$SSH_CONNECTION" | awk '{print $3}')
    grep -q " $server_ip/" <<<"$(ip -4 -o addr show wg0)" ||
      die "you are connected over public SSH ($server_ip); reconnect via WireGuard and run lock-ssh again"
  fi
  ufw delete allow 22/tcp >/dev/null 2>&1 || true
  grep -q nusapanel-ssh-locked <<<"$(ufw status)" || ufw deny 22/tcp comment nusapanel-ssh-locked >/dev/null
  ok "SSH publik ditutup; SSH hanya lewat WireGuard ($ADMIN_IPS)"
}

main() {
  parse_args "$@"
  case "$COMMAND" in
    install) cmd_install ;;
    update) cmd_update ;;
    ssl) require_platform; load_state; [ -n "$DOMAIN" ] || die "panel domain unknown"; SRC=$SRC_DIR; issue_panel_ssl ;;
    backup) require_platform; load_state; SRC=$SRC_DIR; configure_backup ;;
    lock-ssh) cmd_lock_ssh ;;
  esac
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
  main "$@"
fi
