<img src="logo.png" alt="OnaxPanel logo" width="96">

# OnaxPanel

Language: [Bahasa Indonesia](README.md) | **English**

OnaxPanel is a self-built hosting control panel and HTTP engine for Ubuntu 24.04. Its Go engine routes virtual hosts, serves static files, and forwards PHP files to PHP-FPM. The panel includes administrator login, secure cookie sessions, login rate limiting, password changes, a live dashboard, restricted service controls, and optional DigitalOcean DNS integration. MariaDB is used for database services. OpenLiteSpeed, Nginx, and Apache are not used.

> **Project status: open-source alpha.** The code can be used for testing and staging, but it is not considered ready for customer-facing production hosting. Before production use, conduct an independent security review, test recovery, harden the operating system, and run end-to-end tests on Ubuntu 24.04.

## Background

OnaxPanel grew out of my experience trying different hosting control panels and web servers. License or subscription fees, package restrictions, and complicated or limited security settings made server management feel expensive and not always easy to control. Some solutions I used did not offer two-factor authentication (2FA) for panel login, or made it difficult to enable.

I have also experienced sites or servers being compromised in environments running PHP, MySQL, and WordPress. Those experiences made me pay closer attention to risks from vulnerable applications and plugins, weak configuration, and inadequate isolation between sites. This does not mean those technologies are inherently insecure; security depends on maintenance, configuration, and how each component is run.

## Problems to address

- Panel licensing costs can be a barrier, while features and capacity may depend on vendor plan tiers.
- Important security controls can be difficult to find, enable, or understand, including 2FA for panel login.
- Excessive features and weak isolation can increase the attack surface or the impact of a compromised site.
- Dense or complicated interfaces can make hosting management difficult for beginners.

## Goals and intended solution

OnaxPanel is being developed as an open-source hosting panel that can be installed and managed by its users. Its goals are to reduce panel licensing costs and reliance on vendor plan limits, provide clearer security controls, limit unnecessary features, and offer a clean interface that is approachable for beginners.

These goals are the project's development compass: each new feature should be evaluated for its value to users, the complexity and attack surface it adds, and its operational and resource costs. Features that do not clearly support these goals should not be added.

Design principles:

- **Self-hosted and open source:** the panel code is licensed under AGPL-3.0-only and does not require a panel-license subscription. Infrastructure still costs money: VPS hosting, domains, backup storage, and third-party services may be paid.
- **More transparent limits:** OnaxPanel aims to reduce vendor license-based restrictions, not remove every limit. Capacity still depends on server resources; per-site quotas are deliberately used for security and stability.
- **Risk reduction, not a guarantee of security:** the panel offers configurable TOTP 2FA and applies access restrictions and per-site isolation. These measures are intended to reduce the attack surface and the impact of compromise, but they do not eliminate risk.
- **Focused and approachable:** features should remain relevant to hosting management, with a concise interface that makes the main workflows easier to understand.

OnaxPanel is still in **alpha**. Secure operation requires regular updates, correct server configuration, backups with tested restores, and validation on the intended Linux environment. See [Current limitations](#current-limitations) before using it.

## Automatic installation on a new server

Requirements: a fresh **Ubuntu 24.04 LTS** VPS (x86_64/arm64), at least 2 GB RAM and 50 GB disk, root access, and an SSH key already installed in `/root/.ssh/authorized_keys`.

The installer modifies the host firewall, SSH, system services, and storage. Do not run it on a shared server or in an ordinary Docker container; use an isolated, fresh Ubuntu VM or server. Cloudflare Tunnel does not automatically replace the default configuration's admin access, DNS, and TLS requirements.

For a public release installation, download the installer directly from the GitHub repository:

```sh
curl -fsSL https://raw.githubusercontent.com/jericojonas/onaxpanel/main/install.sh -o install.sh
sudo -E bash install.sh --domain hosting.domainanda.com --email anda@domainanda.com
```

If no options are provided, the installer prompts for the required values. It will:

1. install packages (MariaDB, PHP 8.3-FPM, certbot, restic, WireGuard, UFW, fail2ban, and Go), clone the repository to `/opt/nusapanel/src`, and build `nusaweb` and `nusapanel-agent`;
2. create the `nusaweb` account, the `nusa-sftp` group, XFS website storage with quotas (`--sites-gb`, up to 64 GiB by default), systemd services, an SSL hook, an SFTP chroot, a health check, and PHP configuration;
3. create `web.json`, a random initial admin password, and a temporary certificate;
4. configure WireGuard:
   - `--wg-mode server` (default): the server acts as a WireGuard server at `10.88.0.1`; the admin configuration for `10.88.0.2` is saved to `/root/nusapanel-admin-wireguard.conf` and also displayed as a QR code;
   - `--wg-mode join`: the server joins an existing hub (`--wg-address`, `--wg-peer-pubkey`, `--wg-endpoint`, `--wg-allowed-ips`, `--admin-ip`), as for a first VPS;
5. enable UFW: ports 80/443 are public, while the panel and SSH are restricted to the admin IP over WireGuard. Public SSH remains open until you run `lock-ssh`;
6. issue a Let's Encrypt certificate for the panel if DNS already points to the server;
7. write a summary (URL, initial password, and next steps) to `/root/nusapanel-install.txt`.

Additional commands (run from `/opt/nusapanel/src`):

| Command | Purpose |
|---|---|
| `sudo bash install.sh ssl` | Issue the panel certificate after DNS points to the server |
| `sudo NUSA_BACKUP_REPO=s3:https://sgp1.digitaloceanspaces.com/bucket/nusapanel bash install.sh backup` | Configure offsite restic backup (you will be prompted for the access key and secret) |
| `sudo bash install.sh lock-ssh` | Close public SSH; run this from an SSH session over WireGuard |
| `sudo bash install.sh update` | Fetch the latest version, rebuild, and reinstall the programs/UI without changing data |

Optional Telegram notifications: set `NUSA_TELEGRAM_TOKEN` and `NUSA_TELEGRAM_CHAT` during installation. If using a cloud firewall (for example, DigitalOcean Cloud Firewall), allow TCP ports 80/443 and also UDP port 51820 in WireGuard server mode.

## Panel preview

The interface requires an HTTPS backend; the origin must match the request host and port, including when using an SSH tunnel on a nonstandard port. Open `index.html` only to inspect the layout, not to log in:

```sh
python3 -m http.server 8000
```

Then open `http://localhost:8000`.

Panel menu structure (a flat menu with sub-menu tile pages, similar to CyberPanel):

| Menu | Sub-menus |
|---|---|
| Dashboard | — |
| Websites | Website list, Create website, Suspend / activate, DNS zones, File manager, Manage SSL |
| Database & SFTP | Database list, Create database, SFTP accounts |
| Backup (owner) | Create backup, Backup schedule, Restore backup, Snapshot & recovery |
| Users & Packages | Profile & 2FA, List/Create users, List/Create packages |
| Server (owner) | Service status, Processes (`top`), PHP versions |
| Security & SSL | Manage SSL, Panel hostname SSL, Panel access IPs, Audit log |

The dashboard's PHP-FPM status checks socket connectivity for non-suspended managed website pools and the legacy socket when configured. It does not test PHP execution; if some pools are unreachable, the dashboard shows the number reachable. The generic PHP-FPM restart button is hidden when managed website pools are used because it does not restart them.

## Go web engine

Run tests:

```sh
go test ./...
node --test app.test.js
```

An example server configuration is in `deploy/web.json`. The server reads virtual hosts, website roots, per-site PHP-FPM sockets, panel settings, and TLS configuration from it. Replace all example `panel.example.com` values and network addresses with values for your installation. If `php_fpm_socket` is unset, PHP files are rejected with status 503; do not use one shared pool for multiple websites. `panel.admin_allowed_ips` must contain CIDRs that can access every panel host; HTTP ACME challenges remain exempt so certificate renewal can work. This is a base allowlist that cannot be removed in the panel. The owner can manage additional IPs from **Security & SSL → Panel access IPs** (2FA required); they are stored in `/var/lib/nusapanel/admin-ips.json` and take effect without a restart. Changes that would block the owner's own IP are rejected. Networks broader than /16 (IPv4) or /48 (IPv6) are rejected. The systemd unit runs as `nusaweb` without membership in the `www-data` group; `/etc/nusapanel` and `web.json` must be accessible to the `nusaweb` group (modes `0750` and `0640`). Credentials are stored as bcrypt hashes in a mode `0600` file readable only by the `nusaweb` service account. The Certbot deployment hook can use `deploy/nusapanel-cert-deploy.sh` to copy certificates and keys with restricted permissions, then restart the engine.

With `confined_files: true`, a website uses `openat2` and `/proc/self/fd` on Linux to reject symlinks and mount points beneath its root. Alternate PHP extensions, `.inc`, and PHP extensions followed by suffixes such as `.php.bak` are also rejected; operators must still protect source code stored under other names. The parent directory of the website root must be protected from replacement by the content owner. PHP in this mode requires `php_fpm_peer_uid` and `php_fpm_root`, the absolute website root as seen by PHP-FPM. Operators must ensure PHP-FPM actually runs in per-site isolation: file and UID checks alone are not container isolation. Managed websites enable this mode automatically (see [Managed hosting](#managed-hosting-v03)).

On Linux, `php_fpm_peer_uid` can be set to the expected non-root host UID of the PHP-FPM socket peer. Before sending request data, the server checks `SO_PEERCRED` and rejects a peer with a different UID. This verifies socket peer identity; it does not replace PHP isolation or directory access controls.

The Podman template `deploy/nusapanel-php@.service` is an old prototype and **is not used**; managed websites use `deploy/nusapanel-fpm@.service` (see [Managed hosting](#managed-hosting-v03)). The template runs PHP-FPM rootlessly under a separate OS account, without networking or capabilities, with a read-only root filesystem and systemd resource limits. Startup runs `podman system migrate`, so that account must be dedicated to one website and not used for other containers. `deploy/nusapanel-php-prepare.sh` only accepts `nusa-s-...` accounts registered by root and checks directory ownership before preparing socket ACLs. `deploy/nusapanel-php.Containerfile` builds an image with the MySQL driver from an official PHP image pinned by digest; `/usr/local/share/nusapanel/sites/<account>`, writable only by root, contains the built image ID. Security updates to the image must be built and tested regularly.

PHP setup also requires `deploy/nusapanel-quota-check.sh` to be installed as `/usr/local/libexec/nusapanel-quota-check`. The helper refuses startup unless the site UID is unique and the XFS filesystem has user quota accounting and enforcement, with nonzero hard byte and inode limits for that UID. Temporary testing showed that a directory owner can change project IDs and remove project inheritance; project quotas alone are therefore not a sufficient security boundary. User and inode quotas were tested to remain in force after those changes, while other UIDs could still write. On a VPS, the fully allocated 64 GiB XFS image is `/var/lib/nusapanel-sites.img`, mounted at `/srv/nusapanel/sites/managed`; the agent applies a quota when each website is created. `deploy/nusapanel-site-storage-setup.sh` creates this volume and refuses existing or partial configurations. After root registration and site directory creation, `deploy/nusapanel-site-quota-set.sh <site-account>` applies hard limits of 512 MiB and 50,000 inodes based on the site UID. Backups must include site files from this mount and account/registration metadata. These file quotas do not limit shared MariaDB disk usage.

The integration test `sudo -A sh deploy/nusapanel-quota-check-test.sh` requires Linux, XFS, `xfs_quota`, `losetup`, an available loop device, and the `nobody` account. It creates a temporary XFS filesystem in a 512 MiB sparse image under `/var/tmp`, tests rejection of a read-only filesystem and hard byte/inode quotas, then removes its temporary artifacts; it does not change the site filesystem.

Manual static-site preparation (an old prototype; use the Website menu for new sites): install `deploy/nusapanel-site-prepare-static.sh` as `/usr/local/libexec/nusapanel-site-prepare-static` (root:root, `0750`), then run `sudo -A /usr/local/libexec/nusapanel-site-prepare-static nusa-s-example`. The helper creates a non-login system account, an empty `public` directory with read ACLs for `nusaweb`, a static-site registration, and a UID quota. If a step fails, the helper rolls back changes it already made; if rollback is incomplete or the process is forcibly interrupted, inspect the account, registration, directory, and quota before retrying. The helper does not publish a hostname, change web server configuration, or run PHP. Manual publishing requires a `confined_files: true` entry with no PHP socket and files owned by the site UID and readable by `nusaweb`. Do not give the system account general login or upload access.

Run `sudo -A sh deploy/nusapanel-site-prepare-static-test.sh` on Linux that already has the OnaxPanel directory layout and managed XFS volume. The test uses a private mount namespace, a temporary overlay for system accounts, and a separate XFS filesystem to check quotas, rollback after failure, duplicate rejection, and PHP rejection for static-site registrations.

The prototype `deploy/nusapanel-database-create.sh` creates a local database and account for a site account registered by root. The MariaDB account uses the `unix_socket` plugin, receives privileges only on that database, and is limited to eight connections. Database names are encoded without SQL wildcard characters. On success, the helper creates a marker that lets the PHP template mount only the MariaDB socket; container networking remains disabled. Two temporary PHP runtimes were tested with mysqli and PDO: cross-site database and socket access were denied. MariaDB remains a shared process, so this is not a guarantee of complete isolation or protection against resource exhaustion. If creation fails partway through, MariaDB objects may remain and must be checked by root before retrying. The agent calls this helper when an owner or team member chooses **Create database**.

The `internal/sitefiles` file-writing foundation limits individual file size, rejects hidden paths, symlinks, and mounts beneath the root, and replaces files atomically. The panel file manager does not use this package; managed website file operations are run by the agent as the site's UID (see [Managed hosting](#managed-hosting-v03)).

For multiple TLS hostnames, additional certificates can be listed in `tls.additional_certificates` as objects with absolute `cert_file` and `key_file` paths. The engine selects certificates by SNI; the primary certificate remains the fallback. Update the certificate deployment hook whenever a hostname is added, and restart the engine after certificate updates.

The test website `panel.example.test` uses PHP-FPM pool `deploy/uji-hosting-pool.conf`, OS account `nusa-uji`, and database `nusa_uji_test` with socket authentication and SELECT permission. Website files are owned by root and cannot be changed by the PHP account. A separate pool and `open_basedir` are not sufficient isolation boundaries for untrusted customer code.

`nusaweb hash-password` reads a password from stdin and prints a bcrypt hash. Do not pass passwords as command-line arguments. The initial password generated during provisioning is available only in `/var/lib/nusapanel/initial-password`; the panel automatically removes it after the administrator changes the password.

TOTP two-factor authentication is available when `panel.mfa_state_file` points to a state file owned and readable/writable only by `nusaweb`. Initialize a new file using `deploy/mfa-initial.json` with mode `0600`; never overwrite an existing state file during deployment. If the file is missing or invalid, the server fails to start rather than silently disabling 2FA. After changing the initial password, the administrator can enable an authenticator in Settings by scanning a locally generated QR code or entering the key manually, then confirming a code. All sessions are logged out during activation; a code that has already been used cannot be reused.

Administrator password changes are serialized: concurrent requests cannot use the old password after another change succeeds. Changing the password invalidates all existing sessions.

PHP-FPM/MariaDB restarts and Certbot renewal-check requests are available only when `panel.service_management` is enabled, 2FA is active, and `deploy/50-nusapanel-service-control.rules` is installed as root under `/etc/polkit-1/rules.d/`. The rule only allows the `nusaweb` service account to restart those two units or run `certbot.service`. These actions can temporarily interrupt service and are recorded in the journal; a compromised `nusaweb` account can perform the same actions.

The SSL/TLS menu displays certificate dates from configured files and can ask Certbot to check and renew certificates that are due. An accepted request does not prove renewal succeeded: check `certbot.service` and `journalctl -u certbot.service`. New certificates for managed websites are issued from the Website/SSL menu.

Optional DigitalOcean DNS integration is enabled by setting `panel.dns_credentials_dir` to an absolute private directory, for example `/var/lib/nusapanel/dns-credentials`. After logging in with 2FA, the owner enters a dedicated token and the panel password from **Websites → DNS zones**. The token needs the `domain:read`, `domain:create`, `domain:update`, and `domain:delete` scopes; use a limited lifetime and never send the token in chat. These scopes can affect **all** zones in the DigitalOcean account, including deleting zones if the token is stolen. The panel can delete a zone (owner, 2FA, retype the domain name, recorded as `dns.zone.delete` in the audit log); a zone containing the panel host is rejected. The token is stored with mode `0600`, never displayed again, and excluded from backups; create a new token if the VPS must be restored.

The panel can create zones and view all DigitalOcean records, and create, update, and delete A, AAAA, CNAME, MX, and TXT records. NS, SOA, CAA, and SRV records are view-only. Adding a zone does not change registrar nameservers or website configuration, and DNS changes may take time to propagate. Domains that continue to use Cloudflare or another DNS provider must be managed there; they are not automatically managed by this integration.

If an authenticator device is lost, a verified owner can disable 2FA over WireGuard SSH as root: stop `nusaweb`, restore `/etc/nusapanel/mfa-disabled.json` to `/var/lib/nusapanel/mfa.json` with owner `nusaweb:nusaweb` and mode `0600`, restart `nusaweb`, and immediately register a new authenticator. This disables 2FA protection until re-enrollment succeeds.

## Managed hosting (v0.3)

An owner creates a new website from **Websites → Create website** (2FA required). The panel does not run root commands itself; it calls the root `nusapanel-agent` daemon through `/run/nusapanel-agent/agent.sock`, which only the `nusaweb` account can open (checked with `SO_PEERCRED`). The agent accepts only specific operations and records each operation in the journal.

- **Provisioning:** each website receives a non-login Linux account `nusa-s-...`, home `/srv/nusapanel/sites/managed/<account>` (`public`, `private`, `tmp`), read ACLs for `nusaweb`, an XFS quota of 512 MiB/50,000 files, registration in `/etc/nusapanel/sites.json`, and (for PHP) a `nusapanel-fpm@<account>.service` pool. Failed steps are rolled back. The engine reloads websites without a restart (`systemctl reload nusaweb`).
- **PHP isolation:** the pool runs as the site's UID with `MemoryMax=512M`, `CPUQuota=100%`, and `TasksMax=64`; it can see only its site directory, cannot access localhost/private networks/cloud metadata, and has `exec` disabled. PHP connects to MariaDB through a local socket.
- **Files:** the file manager is always scoped to one website: the domain is shown prominently in the header, and **Switch website** opens a card picker (opening the menu without a selected site shows the picker first). File operations run as the site's UID (quotas are enforced by the kernel) and reject symlinks and paths outside the site directory. CyberPanel-like layout: toolbar (Upload, New file, New folder, Delete, Copy, Move, Rename, Edit, Compress, Extract, Download, Import DB, Fix permissions), a left panel with the current path and folder tree, a multi-select table with permissions, and drag-and-drop upload. Uploads up to 256 MB; UTF-8 text editor up to 1 MB; copy and ZIP compression are limited to 20,000 files / 1 GB, skip symlinks, and never overwrite an existing destination. The agent restores group read permissions in `public` every minute because SFTP clients may upload files with mode `0600`.
- **SFTP:** per-website SSH keys (`/etc/ssh/nusapanel-sftp/<account>`), chrooted to the site home, with no shell or forwarding. Port 22 is only open over WireGuard.
- **Database:** one database per website (`n` + hex-encoded account name), a MariaDB `unix_socket` account with privileges limited to that database, and `.sql` import/export through the `private` directory. MariaDB disk usage is not limited per website.
- **SSL:** Let's Encrypt HTTP-01 through webroot `/var/lib/nusapanel-acme`; the domain must already point to the VPS. The `deploy/nusapanel-cert-deploy.sh` hook copies the certificate to `/etc/nusapanel/tls/managed/<account>` and reloads the engine during automatic renewal.
- **Per-website restore:** **Backup → Snapshot & recovery** (owner) restores `public`/`private` files and/or the site's database dump from a restic snapshot. The pre-restore state is archived under `/var/backups/nusapanel/pre-restore` for 30 days. Snapshots from before v0.3 do not contain per-database dumps.
- **Delete website:** requires retyping the domain; files and databases are archived under `/var/backups/nusapanel/deleted` for 30 days.
- **Team accounts:** the owner creates members from **Users & Packages → Create user** (owner 2FA required). Members must use TOTP, see only assigned websites, and cannot access DNS zones, Server, Backup, team accounts, Packages, panel access IPs, the audit log, or create/delete websites. All actions are recorded in **Security & SSL → Audit log** (`/var/lib/nusapanel/audit.log`). Team members also need a WireGuard peer; their IP (or the hub's egress IP if traffic is routed through a WireGuard hub) must be on the panel allowlist.

Related deployment files: `deploy/nusapanel-agent.service`, `deploy/nusapanel-fpm@.service`, `deploy/sshd-nusapanel-sftp.conf` (to `/etc/ssh/sshd_config.d/`), `deploy/nusapanel-tmpfiles.conf` (to `/etc/tmpfiles.d/nusapanel.conf`), and the `managed` section in `deploy/web.json`.

## Hosting menu and features (v0.6, CyberPanel-like layout)

The sidebar is flat; each menu opens a page with sub-menu tiles:

- **HOSTING**: Dashboard (server IP, uptime, website/database/user/package counts, quick actions) · **Websites** (list, create, suspend, DNS zones, File manager, SSL) · **Database & SFTP** (database list, create database, SFTP accounts) · **Backup** (per-website backup: run now, schedule & restore; VPS backup) — Backup is owner-only.
- **ACCOUNT**: **Users & Packages** (team accounts, packages, profile & 2FA).
- **ADMINISTRATION**: **Server** (service status, processes, PHP versions — owner-only) · **Security & SSL** (panel access IPs, certificates, audit log).

The sidebar server card shows hostname, uptime, and public IP (click to copy). Search (Ctrl/⌘ K) covers menus, sub-menus, and websites; the ◐ button toggles dark/light mode. The ☰ button in the top bar collapses the sidebar to icons (the preference is saved in the browser). **Website list** uses CyberPanel-like cards: click a domain to open details; SSL badges (Secure / expires in N days / expired / none) and status (Active / Suspended); PHP, package, and account information; and Manage, File manager, SSL, Suspend/Activate, Delete (owner), and Visit buttons. **Create website** is a standalone form page; after creation, the website details open automatically. **Suspend / activate** is a standalone page: choose a website, review its status, then press Suspend or Activate (with confirmation).

The website **Manage** page has tabs:

| Tab | Contents | Access |
|---|---|---|
| Overview | Shortcuts to all features; suspend/activate website (HTTP 503, PHP and cron stopped, data retained) | Suspend: owner |
| Domain | Aliases and subdomains (subdomain → `public/<folder>`) | Owner |
| Configuration | PHP version and package (owner); 301/302/307/308 redirects and `/index.php` *front controller* | Owner / member |
| Logs | Access, error (≥500), PHP, cron & Git logs (last 200 lines) | Owner / member |
| Cron | Up to 10 jobs (5-field cron format, server time zone — UTC on the default droplet), run by the agent every minute in the site UID sandbox | Owner / member |
| Git | HTTPS/SSH repository, per-site *deploy key*, deploy button (`git` in the site UID sandbox) | Owner / member |
| Backup | Per-site local backup (`/var/backups/nusapanel/sites/<account>`), download, restore, delete, daily/weekly schedule at 03:15 server time (retain 1–7) | Restore/delete/schedule: owner |

- **Packages** (owner): per-website disk, inode, PHP memory, worker, and upload limits. The built-in `default` package cannot be changed; changing an in-use package applies the new limits immediately.
- **Server → Processes / Service status / PHP versions** (owner): process list (refreshes every 5 seconds), start/stop/restart for allowlisted services (`nusaweb`, agent, and WireGuard are read-only), and website counts by PHP version.
- **Additional PHP versions** are optional: `sudo NUSA_PHP_VERSIONS="8.2 8.4" bash install.sh update` installs PHP from the third-party `ondrej/php` PPA. Global `phpX.Y-fpm` pools are disabled; each website still uses its own isolated pool.
- Cron and Git run as temporary `systemd-run` units under the site UID, can write only to the site directory, and have no access to localhost/private networks.
- Engine access logs are written to `/var/log/nusaweb/<account>.access.log` and `.error.log` (20 MB rotation).

## VPS backup

`deploy/nusapanel-backup.service` and its timer use restic to store encrypted backups in DigitalOcean Spaces every day. Backups include site and panel files, service and WireGuard configuration, certificates, server binaries, a dump of all MariaDB databases, OS account metadata (`/etc/passwd`, `/etc/group`, `/etc/subuid`, `/etc/subgid`), `/etc/fstab`, and site helpers/registrations if available. Account metadata is for reconstruction, not safe to overwrite directly on a recovery machine; restore UIDs and quota configuration deliberately. Spaces credentials and the repository password in `/etc/nusapanel/backup` are not included. The database dump is transactional for tables using transactional engines. If backup source configuration changes, verify the status and logs of `nusapanel-backup.service`; a previous successful run does not prove a newly added metadata path is included.

Keep Spaces credentials and the repository password separate from the backup and recoverable if the VPS is lost. Without the repository password, backups cannot be opened. After a successful backup, restic retains at least the latest snapshot, 7 daily, 4 weekly, and 6 monthly snapshots; other snapshots are deleted. Monitor Spaces capacity and costs. A Spaces key with delete permission can also delete backups if the VPS is compromised.

Check status with `systemctl status nusapanel-backup.timer` and `systemctl status nusapanel-backup.service`; run a manual backup with `systemctl start nusapanel-backup.service`. The Services menu can also request a manual backup if service control and 2FA are enabled and the latest polkit rule is installed. An accepted request does not prove the backup succeeded; refresh service status after it finishes. The button uses the same service and retention policy as scheduled backups; a compromised `nusaweb` account can also request one. Successful backups do not replace regular database and file restore tests.

If the backup unit fails, `nusapanel-backup-alert.service` sends a generic Telegram message. Store `TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID` in `/etc/nusapanel/backup/telegram.env`, readable only by root. If sending fails, the alert unit status records the error; there is no fallback notification channel.

Every 15 minutes, `nusapanel-health.timer` checks services, a test HTTPS site, clock synchronization, root disk usage (warning at 85%), certificates (21 days before expiry), and the age of the latest backup (over 48 hours). On failure, `nusapanel-health-alert.service` sends a Telegram warning on every check while the problem persists. Check details with `journalctl -u nusapanel-health.service`. Monitoring that runs on the VPS cannot report that the VPS is completely down or has no outbound connectivity.

On a recovery machine with restic installed, place the Spaces credentials and repository password in a root-only directory as on the VPS. To restore into a separate directory without overwriting a running system, use:

```sh
systemd-run --wait --pipe --collect \
  -p EnvironmentFile=/etc/nusapanel/backup/spaces.env \
  -p Environment=RESTIC_REPOSITORY=s3:https://sgp1.digitaloceanspaces.com/nusapanel-backup-633388766/nusapanel \
  -p Environment=RESTIC_PASSWORD_FILE=/etc/nusapanel/backup/repository-password \
  /usr/bin/restic restore latest --target /root/nusapanel-restore
```

The dump `var/lib/nusapanel-backup/databases.sql` contains all databases, including database accounts. Test restoring it on an isolated MariaDB instance; do not import it directly into production. A backup is not a full VPS image: OS packages and system accounts/groups must be prepared again.

To test importing one database, install `deploy/nusapanel-restore-test.sh` and `deploy/nusapanel-restore-test-worker.sh` in the same directory, owned by root with mode `0755`, for example under `/usr/local/libexec`. Restore the dump to an absolute path owned by root with mode `0600` in a private directory such as `/root`, then run `sudo -A /usr/local/libexec/nusapanel-restore-test.sh /root/databases.sql database_name`. All parent directories of the dump and worker must be owned by root and not writable by other users. The test uses temporary MariaDB without networking, with its own data directory and socket, and checks that the imported database has at least one table. Limits are 384 MiB memory, 50% of one CPU, and 180 seconds; large databases may need a separate test environment. If it fails, inspect the unit journal printed by `systemd-run`. This test does not prove full recovery of system accounts, all databases, applications, or the consistency of the entire backup.

Run the helper integration test on a Linux VPS with `sudo -A sh deploy/nusapanel-restore-test-integration.sh`; it uses a temporary database and dump, not production MariaDB.

## Current limitations

- The panel and SFTP are only accessible over WireGuard; adding a team member on another device requires a new WireGuard peer.
- Restarting `nusaweb` logs out all panel sessions (website/certificate reloads do not).
- MariaDB is a shared process without per-website disk quotas.
- Isolation uses Linux accounts and systemd sandboxing, not full VMs/containers. Keep WordPress/plugins and OS packages up to date.

## License

Copyright (c) 2026 OnaxPanel contributors.

OnaxPanel is licensed under the GNU Affero General Public License version 3 only (AGPL-3.0-only). See [LICENSE](LICENSE). Earlier versions published under the MIT License or GPL-3.0-only remain available under their respective terms.

To contribute, see [CONTRIBUTING.md](CONTRIBUTING.md). To report a vulnerability, follow [SECURITY.md](SECURITY.md).
