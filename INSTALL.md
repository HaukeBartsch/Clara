# Installing CLARA on Red Hat Enterprise Linux

This guide installs CLARA for production on a single Red Hat Enterprise Linux (RHEL) host: the Go API, the PHP web application behind nginx and PHP-FPM, and MariaDB, all on one machine. Rebuilds such as AlmaLinux and Rocky Linux work the same way.

The deployment rules come from [Design/Technology_Stack_Design.md](Design/Technology_Stack_Design.md) §5 (build, reverse proxy, placement) and [Design/System_Configuration_Design.md](Design/System_Configuration_Design.md) (every configuration variable). When this guide and a design document disagree, the design document wins. Please report the mismatch so this guide can be fixed.

> **Tested:** the package, configuration, database, PHP-FPM, nginx and backup steps were run end to end on AlmaLinux 9.8 (PHP 8.3.33, nginx 1.20.1, MariaDB 11.4.13). The Playwright browser suite then passed against the installed system over HTTPS. The SELinux and systemd steps use standard RHEL tooling but were not part of that container run.

---

## Contents

1. [How the pieces fit together](#1-how-the-pieces-fit-together)
2. [Requirements](#2-requirements)
3. [Build a release (on a build machine)](#3-build-a-release-on-a-build-machine)
4. [Prepare the server](#4-prepare-the-server)
5. [Service account and files](#5-service-account-and-files)
6. [Configuration: `/opt/clara/.env`](#6-configuration-optclaraenv)
7. [SELinux](#7-selinux)
8. [MariaDB](#8-mariadb)
9. [The API service and database privileges](#9-the-api-service-and-database-privileges)
10. [PHP-FPM](#10-php-fpm)
11. [Reverse proxy and TLS](#11-reverse-proxy-and-tls)
12. [Firewall](#12-firewall)
13. [First login and verification](#13-first-login-and-verification)
14. [Optional: sign-in sources, email, two-factor](#14-optional-sign-in-sources-email-two-factor)
15. [Operations: logs, backups, restore, upgrades](#15-operations-logs-backups-restore-upgrades)
16. [Troubleshooting](#16-troubleshooting)
17. [Security checklist](#17-security-checklist)

---

## 1. How the pieces fit together

```
              users and REDCap-API clients (e.g. Fiona)
                              │ HTTPS :4444
                       ┌──────▼──────┐
                       │    nginx    │  TLS, routing rules, /assets/
                       └──┬───────┬──┘
          POST /api/ ─────┘       └───── every other path
       (REDCap data API)                  │ FastCGI, unix socket
              │                    ┌──────▼──────┐
              │                    │  PHP-FPM    │  web interface (pool "clara")
              │                    └──────┬──────┘
              │                           │ HTTP + X-Internal-Service-Token
              ▼                           ▼
        ┌────────────────────────────────────────┐
        │  Go API   127.0.0.1:8080  (clara-api)  │
        └───────────────────┬────────────────────┘
                            │ TCP 127.0.0.1:3306
                     ┌──────▼──────┐
                     │  MariaDB    │  11.4 LTS
                     └─────────────┘
```

- Only nginx is reachable from the network. The API, PHP-FPM and MariaDB listen on loopback or a local socket only.
- The **data API** (`POST /api/`, the REDCap-compatible endpoint) is public. The **administration API** (`/api/v1/*`) and the API documentation (`/docs`, `/openapi.json`, `/healthz`) are never routed by nginx. Only PHP calls them, over loopback, with the shared `INTERNAL_SERVICE_TOKEN` (REQ-TECH-018, REQ-AUTH-014). Administrators read the API documentation in the Control Panel (**API documentation**), which PHP fills from `/openapi.json`.
- PHP holds the user session and renders pages. It contains no SQL: all data goes through the API (REQ-TECH-006).
- The API applies database migrations itself every time it starts (REQ-DB-003). There is no separate migration tool.

### Files on the server

| Path | Purpose | Owner, mode |
|---|---|---|
| `/opt/clara/bin/api-server` | API binary (static, no runtime dependencies) | `root`, `0755` |
| `/opt/clara/web/` | PHP application, templates, vendored CSS/JS/fonts | `root`, `0755`/`0644` |
| `/opt/clara/stress/stress_api.py` | Python client the Monitoring page's **Stress Test** starts (REQ-UI-068); never served | `root`, `0644` |
| `/opt/clara/.env` | the single configuration file, including secrets | `root:clara`, `0640` |
| `/var/lib/clara/sessions/` | PHP session files | `clara:clara`, `0700` |
| `/etc/systemd/system/clara-api.service` | API service | `root`, `0644` |
| `/etc/php-fpm.d/clara.conf` | PHP-FPM pool | `root`, `0644` |
| `/etc/nginx/conf.d/clara.conf` — or `/etc/httpd/conf.d/clara.conf` for the Apache alternative (§11.3) | reverse proxy | `root`, `0644` |
| `/etc/my.cnf.d/clara.cnf` | MariaDB settings | `root`, `0644` |
| `/usr/local/sbin/clara-db-grants` | switches database privileges for upgrades | `root`, `0750` |
| `/usr/local/sbin/clara-backup` | database + configuration backup | `root`, `0750` |

**Keep `bin/`, `web/`, `stress/` and `.env` together under `/opt/clara`.** The API reads `.env` from its working directory (`/opt/clara`), and the web layer reads `.env` from the directory above `web/`. Both components must see the same file (ASM-CFG-1). The Monitoring page looks for its stress-test client in `stress/` beside `web/`.

---

## 2. Requirements

| | |
|---|---|
| Operating system | **RHEL 9.6 or later** (PHP 8.3 is available as a module stream) or **RHEL 10** (PHP 8.3 is the default). x86_64 or aarch64. SELinux in enforcing mode is supported. |
| Repositories | RHEL BaseOS and AppStream, plus the upstream MariaDB repository `rpm.mariadb.org` (or a local mirror of it). RHEL itself ships only MariaDB 10.x. |
| Hardware | Reference host: 4 vCPU, 8 GB RAM, SSD ([Technology_Stack_Design.md](Design/Technology_Stack_Design.md) §7). |
| Network | A DNS name (examples here use `clara.example.org`) and a TLS certificate for it. CLARA answers on **port 4444, HTTPS only** (`https://clara.example.org:4444`); ports 80 and 443 stay free for other sites on the host. CLARA needs **no internet access at runtime**, because every browser asset is vendored. |
| Build machine | Any OS with `git` and the Go version declared in [`api/go.mod`](api/go.mod) (currently Go 1.27.1). The server itself needs no Go toolchain. |
| Optional | An OAuth2/OIDC identity provider, LDAP directories, an SMTP relay (for emailed login codes, invitations and password resets). |

Component versions ([Technology_Stack_Design.md](Design/Technology_Stack_Design.md) §2):

| Component | Version | Source on RHEL |
|---|---|---|
| PHP | 8.3 or 8.4 | AppStream (`php:8.3` module on RHEL 9, default on RHEL 10) |
| nginx | any supported (RHEL 9: 1.20+, RHEL 10: 1.26) | AppStream |
| MariaDB | 11.x LTS, ≥ 11.4 | `rpm.mariadb.org` |
| Go API | built from this repository | static binary from the build machine |

SQLite (`DB_CONNECTION=sqlite`) is for development and tests only. Production uses MariaDB.

---

## 3. Build a release (on a build machine)

The API compiles to one static binary (`CGO_ENABLED=0`, pure-Go SQLite driver; REQ-TECH-013). The binary already contains the database migrations, the OpenAPI document and the Swagger UI. The web application needs no build step.

For an x86_64 RHEL 9 server, `tools/build_release.sh` does all of the steps below from the committed `HEAD`. It writes `dist/clara-<rev>-rhel-amd64-kit.tar.gz`, which holds the release tarball `clara-<rev>-rhel-amd64.tar.gz` (the `clara-<rev>.tar.gz` of sections 4 and 15.4), `deploy/`, this guide, the Norwegian draft translations `i18n/nb.json` and `i18n/nn.json` (import them on the Control Panel's Translations page) and a `SHA256SUMS` file. Copy the kit to the server, unpack it and run `sha256sum -c SHA256SUMS` inside it, then continue with section 4. The manual steps are:

```bash
git clone https://github.com/HaukeBartsch/Clara.git clara-src
cd clara-src
git checkout <release tag or commit>

# optional but recommended: the API test suite
(cd api && go vet ./... && go test ./...)

# the API binary — GOARCH=amd64 for x86_64 servers, arm64 for aarch64
mkdir -p dist/clara/bin
(cd api && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -trimpath -ldflags="-s -w" -o ../dist/clara/bin/api-server ./cmd/server)

# the web application, the configuration reference and the Monitoring page's stress-test
# client (the rest of stress/ is for development), exactly as committed
git archive --format=tar HEAD web .env.example stress/stress_api.py | tar -x -C dist/clara

# one tarball to copy to the server
tar -C dist -czf clara-$(git rev-parse --short HEAD).tar.gz clara
```

On a **macOS** build machine, create the tarball with `COPYFILE_DISABLE=1 tar --no-xattrs --no-mac-metadata -C dist -czf …`. Without these options, macOS adds `._*` metadata files and extended attributes to the archive.

Check the binary (`file dist/clara/bin/api-server` should report *statically linked*), then copy the tarball to the server, e.g. `scp clara-*.tar.gz admin@clara.example.org:/tmp/`.

---

## 4. Prepare the server

All server commands below run as **root** (`sudo -i`).

### 4.1 Base packages and time

```bash
dnf -y update
dnf -y install tar openssl policycoreutils-python-utils chrony python3
systemctl enable --now chronyd
```

An accurate clock matters for CLARA: TOTP login codes and audit timestamps depend on it. `python3` (3.9 or later, standard library only) is used by the Monitoring page's **Stress Test** alone; everything else works without it.

### 4.2 PHP 8.3, PHP-FPM and nginx

On **RHEL 9** (9.6 or later), switch the PHP module stream to 8.3 first:

```bash
dnf -y module reset php
dnf -y module enable php:8.3
```

On **RHEL 10** PHP 8.3 is the default, so skip that step. Then, on both:

```bash
dnf -y install nginx php-fpm php-cli php-mbstring php-ldap php-opcache php-pdo php-mysqlnd
php -v        # must report 8.3.x (or 8.4.x)
php -m | grep -E '^(curl|json|ldap|mbstring|openssl|session)$'
```

Why each package is needed:

- **`php-cli`**: required even though the site runs under PHP-FPM. An LDAP login tries every directory in parallel, one child process per directory, and those children run with the PHP command-line interpreter (`/usr/bin/php`).
- **`php-mbstring`, `php-ldap`**: used by the web layer. `curl`, `json`, `openssl` and `session` are part of `php-common`.
- **`php-opcache`**: performance.
- **`php-pdo`, `php-mysqlnd`**: listed in the design's extension set. The web layer itself never opens a database connection.

If `dnf module list php` shows no `8.3` stream, the host is older than RHEL 9.6. Update the host, or use the Remi repository's `php:remi-8.3` stream.

As defense in depth, disable PHP's shell-execution functions that CLARA does not use. Add the
following to `/etc/php.ini` (merge with any existing `disable_functions` setting rather than
creating a second directive), then restart PHP-FPM:

```ini
disable_functions = exec,passthru,system,popen,shell_exec
```

**Keep `proc_open` enabled.** CLARA uses it to start parallel LDAP login attempts and the
Monitoring page's stress test, so including it in `disable_functions` breaks both. This setting is defense in depth, not a
replacement for the service-account and SELinux restrictions below. If CLARA or a later dependency
needs one of the disabled functions, remove only that function from the list when required, after
reviewing the need and testing the changed configuration. Confirm the effective setting for both
the CLI and PHP-FPM SAPIs with `php --ri "Core"` and `php-fpm -i`.

### 4.3 MariaDB 11.4 LTS

Add the upstream repository as `/etc/yum.repos.d/mariadb.repo`:

```ini
# MariaDB 11.4 LTS — upstream repository (RHEL ships only 10.x)
[mariadb]
name = MariaDB 11.4
baseurl = https://rpm.mariadb.org/11.4/rhel/$releasever/$basearch
gpgkey = https://rpm.mariadb.org/RPM-GPG-KEY-MariaDB
gpgcheck = 1
module_hotfixes = 1
```

```bash
dnf -y remove mariadb-server     # only if the RHEL package was installed earlier
dnf -y install MariaDB-server MariaDB-client
mariadb --version                # 11.4.x
```

At the first install, `dnf` asks you to accept the signing key. Its fingerprint is `177F 4010 FE56 CA33 3630 0305 F165 6F24 C74C D1D8` ("MariaDB Signing Key").

---

## 5. Service account and files

```bash
# one unprivileged account runs both the API and the PHP-FPM pool
useradd --system --home-dir /var/lib/clara --shell /sbin/nologin clara
install -d -o clara -g clara -m 0750 /var/lib/clara
install -d -o clara -g clara -m 0700 /var/lib/clara/sessions

# unpack the release from section 3
tar -xzf /tmp/clara-<rev>.tar.gz -C /opt --no-same-owner
chown -R root:root /opt/clara
chmod -R u=rwX,go=rX /opt/clara/web /opt/clara/stress
chmod 0755 /opt/clara/bin/api-server
ls -lA /opt/clara       # bin/  stress/  web/  .env.example
```

The code is owned by `root` and only readable by `clara`, so a compromised PHP or API process cannot modify the application.

---

## 6. Configuration: `/opt/clara/.env`

A single file configures both components ([System_Configuration_Design.md](Design/System_Configuration_Design.md) §3). Create `/opt/clara/.env` with the following content:

```dotenv
# /opt/clara/.env — CLARA production configuration.
# Read by the API (from its working directory) and by the web layer (from the
# directory above web/). One KEY=VALUE per line; no comments after a value.

# --- core
APP_ENV=production
API_ADDR=127.0.0.1:8080
# Keep the loopback bind: whoever reaches this port holding INTERNAL_SERVICE_TOKEN may act as any
# account, because the actor arrives in a header next to that token (§2.3 of the authentication
# design). Production refuses a non-loopback API_ADDR unless API_ALLOW_REMOTE=1 names that
# exception — set it only behind mTLS or on a network you control end to end (REQ-CFG-033).
#API_ALLOW_REMOTE=0
WEB_PUBLIC_URL=https://clara.example.org:4444
LOG_LEVEL_API=info
LOG_LEVEL_WEB=info

# --- database
DB_CONNECTION=mariadb
DB_HOST=127.0.0.1
DB_PORT=3306
DB_DATABASE=clara
DB_USERNAME=clara
DB_PASSWORD=CHANGE_ME

# --- shared secrets (no production defaults exist)
INTERNAL_SERVICE_TOKEN=CHANGE_ME
ANON_SALT=CHANGE_ME
ANON_DATE_SHIFT_MIN=0
ANON_DATE_SHIFT_MAX=364

# --- first administrator (local account, created on first start)
ADMIN_BOOTSTRAP_EMAIL=admin@example.org
ADMIN_BOOTSTRAP_PASSWORD=CHANGE_ME

# --- sessions (web layer)
SESSION_DIR=/var/lib/clara/sessions
SESSION_COOKIE_NAME=csms_session
SESSION_LIFETIME=28800
SESSION_IDLE_TIMEOUT=1800
SESSION_ROTATE_INTERVAL=900
SESSION_COOKIE_SECURE=1

# --- rate limiting: whose forwarded X-Real-IP may name the caller (both components read this)
# one host, as this guide installs it: nginx and PHP reach the API over loopback
# split hosts: list nginx (PHP's peer) and the PHP host (the API's peer), or the address
#             of every caller behind an unlisted proxy collapses into one rate-limit bucket
TRUSTED_PROXY_CIDRS=127.0.0.0/8,::1

# --- account policy, time zone, appearance, monitoring, two-factor
AUTH_INACTIVITY_LIMIT_DAYS=180
AUTH_PASSWORD_TOKEN_TTL_DAYS=7
APP_TIMEZONE=UTC
UI_THEME=bootstrap
MONITORING_PERIOD_MINUTES=10
AUTH_REQUIRE_2FA=0
TOTP_ISSUER=CLARA
TFA_EMAIL_CODE_TTL=600
```

Restrict the file, then fill in the four secrets with random values:

```bash
chown root:clara /opt/clara/.env
chmod 0640 /opt/clara/.env

sed -i \
  -e "s|^DB_PASSWORD=.*|DB_PASSWORD=$(openssl rand -hex 24)|" \
  -e "s|^INTERNAL_SERVICE_TOKEN=.*|INTERNAL_SERVICE_TOKEN=$(openssl rand -hex 32)|" \
  -e "s|^ANON_SALT=.*|ANON_SALT=$(openssl rand -hex 32)|" \
  -e "s|^ADMIN_BOOTSTRAP_PASSWORD=.*|ADMIN_BOOTSTRAP_PASSWORD=$(openssl rand -hex 12)|" \
  /opt/clara/.env

grep -c CHANGE_ME /opt/clara/.env     # must print 0
```

Then edit by hand:

- **`WEB_PUBLIC_URL`**: the public `https://` address. OAuth2 redirect URIs and survey links are built from it, so it must match what users type.
- **`ADMIN_BOOTSTRAP_EMAIL`**: the first administrator's email address. Optionally, `ADMIN_BOOTSTRAP_EMAIL_2` names a second one (see the table below). The login page also takes just the part before the `@` (REQ-AUTH-087), but that is short for an account that exists — on a first installation there is none yet, so the first sign-in uses the full address.
- **`APP_TIMEZONE`**: the collection time zone (an IANA name such as `Europe/Oslo`). It applies to date/time values imported without an explicit zone (REQ-CFG-026).

Things to know about the values:

| Variable | Notes |
|---|---|
| `APP_ENV=production` | Selects production defaults, and makes both components **refuse to start** if `INTERNAL_SERVICE_TOKEN`, `ANON_SALT` or `WEB_PUBLIC_URL` is missing or still a development default (REQ-CFG-004/005). |
| `INTERNAL_SERVICE_TOKEN` | Shared secret between PHP and the API. Both read it from this file. |
| `ANON_SALT` | Determines the date shift in anonymized exports. **Never change it after go-live, and back it up.** A different salt produces different shifts, so new exports no longer line up with earlier ones. |
| `ADMIN_BOOTSTRAP_PASSWORD` | Must be at least 12 characters. It is used **only to create** the account on the first start and is stored as an argon2id hash. Changing it later in `.env` does not change the password. The value stays required at startup while no OAuth2 provider and no LDAP server are configured. |
| `ADMIN_BOOTSTRAP_EMAIL` | While `ADMIN_BOOTSTRAP_PASSWORD` is set, every API start re-enables this account and makes it an administrator again, so disabling it in the interface does not last. With OAuth2/LDAP configured, the account with this email becomes administrator at its first login through any source. |
| `ADMIN_BOOTSTRAP_EMAIL_2` | Optional second administrator. Its first sign-in through any source creates it as an administrator. It has no password from `.env` and is not re-enabled at start, so it signs in through OAuth2 or LDAP (or with a password the first administrator sets). If that person already has an account from an earlier OAuth2/LDAP sign-in, make it an administrator in Control Panel → Users instead: a provider sign-in does not promote an existing account while another administrator exists. |
| `SESSION_COOKIE_SECURE=1` | Session cookies are sent over HTTPS only. That is why nginx must terminate TLS. With `APP_ENV=production` the web layer refuses to start with `0`. The cookie is then named `__Host-csms_session`: a browser accepts it only from this exact host over HTTPS. |
| `SESSION_IDLE_TIMEOUT`, `SESSION_LIFETIME` | A session ends after 30 minutes without a request, and 8 hours after sign-in however active it was. Users who fill in long forms may need a longer idle timeout; `0` turns it off. |
| `SESSION_ROTATE_INTERVAL` | Every 15 minutes a signed-in session gets a new id. If an old id is used again more than 60 seconds later, the session was copied: every session of that account ends, and the audit log records `session_replay_detected`. |
| `DB_HOST=127.0.0.1` | Must match the database account's host part `'clara'@'127.0.0.1'` (section 8). If MariaDB runs on another server, see section 8.3. |

The format is plain `KEY=VALUE`: no `export`, no comment after a value, and quotes are optional. Variables set in the process environment override the file (REQ-CFG-002). The complete variable list, with every optional key, is in `/opt/clara/.env.example` and [System_Configuration_Design.md](Design/System_Configuration_Design.md) §3.

The API reads configuration once at startup. After any change to `.env`, run `systemctl restart clara-api && systemctl reload php-fpm`.

---

## 7. SELinux

Leave SELinux enforcing. nginx (or Apache httpd) and PHP-FPM all run in the `httpd_t` domain. They need read access to the code, write access to the session directory, permission to listen on CLARA's port 4444, and permission to open network connections: the web server and PHP connect to the API on `127.0.0.1:8080`, and PHP connects to OAuth2/LDAP servers.

```bash
semanage fcontext -a -t bin_t                  '/opt/clara/bin(/.*)?'
semanage fcontext -a -t httpd_sys_content_t    '/opt/clara/web(/.*)?'
semanage fcontext -a -t httpd_sys_content_t    '/opt/clara/stress(/.*)?'
semanage fcontext -a -t httpd_sys_content_t    '/opt/clara/\.env'
semanage fcontext -a -t httpd_sys_rw_content_t '/var/lib/clara/sessions(/.*)?'
restorecon -Rv /opt/clara /var/lib/clara

# the web server listens on 4444; RHEL's policy already gives that port to kerberos_port_t,
# so -m reassigns it (-a is the fallback for a policy that leaves 4444 untyped)
semanage port -m -t http_port_t -p tcp 4444 || semanage port -a -t http_port_t -p tcp 4444
semanage port -l | grep -w 4444                 # http_port_t  tcp  4444, …

setsebool -P httpd_can_network_connect on
```

Run `restorecon -R /opt/clara` again after every upgrade (section 15.4). To find a denial, use `ausearch -m AVC -ts recent`.

---

## 8. MariaDB

### 8.1 Server settings

Create `/etc/my.cnf.d/clara.cnf`:

```ini
# /etc/my.cnf.d/clara.cnf — server settings CLARA relies on
[mariadb]
# API and database share the host; never listen on the network
bind-address           = 127.0.0.1
# the schema and the API connection use utf8mb4 / utf8mb4_unicode_ci
character-set-server   = utf8mb4
collation-server       = utf8mb4_unicode_ci
# CLARA stores UTC timestamps; keep the server in UTC as well
default-time-zone      = '+00:00'
# room for single values from a 32 MiB REDCap import
max_allowed_packet     = 64M
# size to roughly 25-50 % of RAM on a dedicated host (reference host: 8 GB)
innodb_buffer_pool_size = 2G
```

```bash
systemctl enable --now mariadb
mariadb-secure-installation
```

In `mariadb-secure-installation`, keep root on unix-socket authentication, remove anonymous users, disallow remote root login, and remove the test database. Afterwards `root` connects only through the local socket (`mariadb` run as root). The commands below rely on that.

Check the settings:

```bash
mariadb -N -e "SELECT VERSION(), @@character_set_server, @@collation_server, @@time_zone, @@bind_address"
# 11.4.x-MariaDB  utf8mb4  utf8mb4_unicode_ci  +00:00  127.0.0.1
```

### 8.2 Database and account

The password comes from `.env`, so there is only one place to change it:

```bash
DB_PASSWORD=$(grep '^DB_PASSWORD=' /opt/clara/.env | cut -d= -f2-)
mariadb <<SQL
CREATE DATABASE clara CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE USER 'clara'@'127.0.0.1' IDENTIFIED BY '${DB_PASSWORD}';
GRANT ALL PRIVILEGES ON clara.* TO 'clara'@'127.0.0.1';
SQL
unset DB_PASSWORD
```

The full grant exists only for the first start, which creates the schema. Section 9 narrows it.

### 8.3 MariaDB on a separate host

Sections 8.1, 8.2 and 9.2 assume that the API and MariaDB share one host, as in section 1. If MariaDB runs on its own server, those settings make it unreachable: with `bind-address = 127.0.0.1` MariaDB accepts TCP connections only from the database server itself, and the API stops at startup with

```
ping database (mariadb): dial tcp 10.0.0.20:3306: connect: connection refused
```

The examples below use `10.0.0.20` for the database server and `10.0.0.10` for the CLARA server. Replace both with your addresses.

1. **Listen address** (database server). In `/etc/my.cnf.d/clara.cnf`, set `bind-address = 10.0.0.20`, the server's own address on the network CLARA uses. Do not use `0.0.0.0`. Then run `systemctl restart mariadb`. Afterwards, `ss -ltn | grep 3306` shows `10.0.0.20:3306`. Root still connects through the local socket, so `clara-db-grants` and `clara-backup` keep working.
2. **Firewall** (database server). Open port 3306 to the CLARA server only, not to everyone (`--add-port`):

   ```bash
   firewall-cmd --permanent --add-rich-rule='rule family="ipv4" source address="10.0.0.10/32" port port="3306" protocol="tcp" accept'
   firewall-cmd --reload
   ```

3. **Database account** (database server). The account's host part is the CLARA server's address. Run section 8.2 on the database server with `10.0.0.10` in place of `127.0.0.1`. That server has no `/opt/clara/.env`, so enter the password with `read -rs DB_PASSWORD` instead of the `grep` line. In `/usr/local/sbin/clara-db-grants` (section 9.2), set `host=10.0.0.10`. Install the helper on the database server, because it connects through the root socket. Steps 1 and 4 of every upgrade (section 15.4) therefore run there, and the rest run on the CLARA server.
4. **`.env`** (CLARA server). Set `DB_HOST=10.0.0.20`.
5. **Backups** (both servers). Install `clara-backup` (section 15.2) on the database server, without its `cp` line. Back up `/opt/clara/.env` on the CLARA server. A restore (section 15.3) stops and starts `clara-api` on the CLARA server and runs the database commands on the database server.

The API connects to MariaDB without TLS, so passwords and study data cross the network unencrypted. Keep both servers on a private network segment.

Check from the CLARA server (the `mariadb` command needs the `MariaDB-client` package):

```bash
nc -zv 10.0.0.20 3306                                          # … succeeded
mariadb -h 10.0.0.20 -u clara -p -e "SELECT CURRENT_USER()"    # clara@10.0.0.10
```

In Control Panel → Configuration Check, **Database listen address** reports the non-loopback address. On a separate database server this is expected. What matters is that only the CLARA server can reach port 3306 (step 2).

---

## 9. The API service and database privileges

### 9.1 The systemd unit

Create `/etc/systemd/system/clara-api.service`:

```ini
# /etc/systemd/system/clara-api.service
[Unit]
Description=CLARA API (Go)
After=network-online.target mariadb.service
Wants=network-online.target mariadb.service

[Service]
Type=simple
User=clara
Group=clara
# the API reads .env from its working directory
WorkingDirectory=/opt/clara
ExecStart=/opt/clara/bin/api-server
Restart=on-failure
RestartSec=5s
TimeoutStopSec=30s

# hardening — the API only needs the network and (with SQLite) /var/lib/clara
NoNewPrivileges=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectSystem=strict
ProtectHome=yes
ReadWritePaths=/var/lib/clara
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
RestrictNamespaces=yes
RestrictRealtime=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native
UMask=0077

[Install]
WantedBy=multi-user.target
```

```bash
systemctl daemon-reload
```

### 9.2 The privilege helper

Audit tables must not be open to `UPDATE` or `DELETE` by the application's database account. MariaDB enforces this at the privilege level (REQ-DB-024, REQ-AUD-002). The API still needs broad rights while it applies migrations. This helper switches between the two states. Save it as `/usr/local/sbin/clara-db-grants`:

```bash
#!/usr/bin/env bash
# /usr/local/sbin/clara-db-grants — switch the CLARA database account between
#   install   full rights on the schema: first start and upgrades run migrations
#   runtime   audit tables append-only for the application (REQ-DB-024)
# Run as root (connects through the MariaDB root socket). Restart clara-api
# afterwards: open connections keep schema-level rights until they reconnect.
set -euo pipefail
db=clara user=clara host=127.0.0.1

case "${1:-}" in
  install)
    mariadb -e "GRANT ALL PRIVILEGES ON \`$db\`.* TO '$user'@'$host'"
    ;;
  runtime)
    mariadb -e "REVOKE ALL PRIVILEGES ON \`$db\`.* FROM '$user'@'$host';
                GRANT SELECT, INSERT, CREATE, ALTER ON \`$db\`.* TO '$user'@'$host'"
    # UPDATE/DELETE on every table except the two audit tables
    mariadb -N -e "
      SELECT CONCAT('GRANT UPDATE, DELETE ON \`$db\`.\`', TABLE_NAME, '\` TO ''$user''@''$host'';')
      FROM information_schema.TABLES
      WHERE TABLE_SCHEMA = '$db' AND TABLE_TYPE = 'BASE TABLE'
        AND TABLE_NAME NOT IN ('audit_events', 'audit_record_views')" | mariadb
    ;;
  *)
    echo "usage: $0 install|runtime" >&2
    exit 2
    ;;
esac
mariadb -e "SHOW GRANTS FOR '$user'@'$host'"
```

```bash
chmod 0750 /usr/local/sbin/clara-db-grants
```

In the `runtime` state, the account keeps:

- `SELECT, INSERT`: everything.
- `UPDATE, DELETE`: every table except `audit_events` and `audit_record_views`.
- `CREATE, ALTER`: needed at runtime. Every start checks the migration table, and once a year the API adds the next audit partition itself (`ALTER TABLE … ADD PARTITION`, [Audit_Logging_Design.md](Design/Audit_Logging_Design.md) §6.1).

`DROP` is not granted, so audit rows cannot be removed with `TRUNCATE`, `DROP PARTITION` or `DROP TABLE` either.

### 9.3 First start, then lock down

```bash
# 1. first start: creates the schema, partitions the audit tables,
#    creates the bootstrap administrator
systemctl start clara-api
journalctl -u clara-api -n 20 --no-pager
```

Expect, at the end of the log (secrets in the config dump above it are shown as `***`):

```
level=INFO msg="bootstrap admin ready" email=admin@example.org user_id=1
level=INFO msg=listening addr=127.0.0.1:8080 env=production db=mariadb schema_version=11
```

```bash
curl -s http://127.0.0.1:8080/healthz      # {"db":"ok","status":"ok"}

# 2. switch to runtime privileges, and restart so every connection picks them up
systemctl stop clara-api
clara-db-grants runtime
systemctl enable --now clara-api
curl -s http://127.0.0.1:8080/healthz
```

If the API refuses to start, its log names every missing or invalid variable after `configuration invalid:`.

---

## 10. PHP-FPM

Create the pool `/etc/php-fpm.d/clara.conf`:

```ini
; /etc/php-fpm.d/clara.conf — PHP-FPM pool for the CLARA web layer
[clara]
user  = clara
group = clara

listen       = /var/run/php-fpm/clara.sock
; the web server's user: nginx (§11.2), or apache with Apache httpd (§11.3)
listen.owner = nginx
listen.group = nginx
listen.mode  = 0660

pm                   = dynamic
pm.max_children      = 16
pm.start_servers     = 4
pm.min_spare_servers = 2
pm.max_spare_servers = 6
pm.max_requests      = 500

; CLARA logs one JSON object per line on stderr — keep it
catch_workers_output    = yes
decorate_workers_output = no

; all settings come from /opt/clara/.env; do not leak the FPM environment
clear_env = yes
security.limit_extensions = .php

php_admin_flag[display_errors]       = off
php_admin_flag[log_errors]           = on
php_admin_value[error_log]           = /var/log/php-fpm/clara-error.log
php_admin_value[memory_limit]        = 256M
php_admin_value[post_max_size]       = 32M
php_admin_value[upload_max_filesize] = 32M
```

```bash
php-fpm -t
systemctl enable --now php-fpm
ls -l /var/run/php-fpm/clara.sock    # srw-rw---- nginx nginx  (apache apache with httpd)
```

Notes:

- **The socket belongs to the web server's user.** The pool above is written for nginx. With Apache httpd (§11.3) set `listen.owner = apache` and `listen.group = apache` instead. With the wrong owner every page answers Apache's or nginx's own *503 Service Unavailable* (or *502 Bad Gateway*), and the web server's error log shows `Permission denied` on `clara.sock`.
- **Keep `proc_open` enabled** (including in `disable_functions`, if configured). LDAP logins start their parallel directory attempts with it; see §4.2 for the recommended hardening list.
- The RHEL default pool `www` (in `www.conf`) stays installed but CLARA does not use it. You may disable it if nothing else on the host needs PHP.
- Size `pm.max_children` to the host. Each worker needs roughly 30–60 MB.

---

## 11. Reverse proxy and TLS

One reverse proxy stands in front of CLARA: it terminates TLS and owns the routing rules of
[`Technology_Stack_Design.md`](Design/Technology_Stack_Design.md) §5. nginx is the reference server
(§11.2), and Apache httpd 2.4 is an approved alternative (§11.3). Both configurations ship with the
repository — `deploy/nginx/clara.conf` and `deploy/apache2/clara.conf` — and hold to the same rules, so
a deployment answers identically either way, including every check in §13.1. Use one of them per host;
never chain the application between both.

CLARA listens on **port 4444, HTTPS only**, in both configurations. There is no plain-HTTP listener and
no redirect from port 80, so ports 80 and 443 stay free for other sites on the host (FIONA, for
example). Every address of CLARA — `WEB_PUBLIC_URL`, provider redirect URIs, client applications —
therefore carries `:4444`. HSTS applies to a host name on every port: once a browser has seen CLARA,
it opens any `http://` address of that name over HTTPS. Another site on the same name has to offer
HTTPS too, or CLARA needs a DNS name of its own.

### 11.1 Certificate

Place the certificate (with the intermediate chain) and its key here:

```bash
install -m 0644 clara.crt /etc/pki/tls/certs/clara.crt
install -m 0600 clara.key /etc/pki/tls/private/clara.key
```

For a test system only, create a self-signed certificate:

```bash
openssl req -x509 -newkey rsa:2048 -nodes -days 365 -subj "/CN=clara.example.org" \
  -keyout /etc/pki/tls/private/clara.key -out /etc/pki/tls/certs/clara.crt
chmod 0600 /etc/pki/tls/private/clara.key
```

**Certificate algorithms.** As of **15 March 2027**, Chrome stops trusting CA keys that use ECDSA
P-256 (secp256r1). It shows a full-page warning for any site whose certificate chains to such a CA
([announcement](https://blog.google/security/keeping-https-connections-safe-in-chrome/)). The
announcement does not exempt internal or locally installed CAs, so check every deployment, whether
its certificate comes from a public CA or from the institution's own. List the key of each
certificate the server sends:

```bash
openssl s_client -connect clara.example.org:4444 -showcerts </dev/null 2>/dev/null \
  | awk '/BEGIN CERT/,/END CERT/' > /tmp/clara-chain.pem
openssl crl2pkcs7 -nocrl -certfile /tmp/clara-chain.pem | openssl pkcs7 -print_certs -text -noout \
  | grep -E "Subject:|Public Key Algorithm|NIST CURVE|ASN1 OID"
```

The first certificate is CLARA's own; the rest are the CA chain. If any CA certificate shows
`prime256v1` / `P-256`, obtain a replacement from an RSA or P-384 chain before the deadline
(preferably from a CA that meets CNSA 1.0), and replace an institutional CA's P-256 root or
intermediate the same way. Do not use P-256 for CLARA's own key either: RSA (as in the test
command above) or P-384 are fine.

The same announcement recommends the hybrid post-quantum key exchange `X25519MLKEM768`. The
shipped configurations leave key-exchange groups to the system OpenSSL and its crypto policy.
RHEL 9.8 and later and RHEL 10 ship OpenSSL 3.5, which supports the group; RHEL 10.2 and later
offer it by default. On RHEL 9.8 and later, switch it on system-wide and restart the web server:

```bash
update-crypto-policies --set DEFAULT:PQ
systemctl restart nginx        # or: systemctl restart httpd
```

The `PQ` subpolicy only adds algorithms; clients without ML-KEM fall back to X25519. Older RHEL 9
minor releases (OpenSSL 3.0–3.2) lack the group: update to 9.8 or later with `dnf update`; no
major OS upgrade is needed. Check what the host offers with
`openssl s_client -connect clara.example.org:4444 -groups X25519MLKEM768 </dev/null`. To prefer it
explicitly in the server configuration as well, add one line inside the TLS server block. This is
optional, and nginx refuses to start if OpenSSL does not know a named group:

```text
nginx  (server block):     ssl_ecdh_curve X25519MLKEM768:X25519:prime256v1;
Apache (VirtualHost):      SSLOpenSSLConfCmd Groups X25519MLKEM768:X25519:prime256v1
```

`prime256v1` in that list is the *key-exchange* curve, which the CA-key change does not touch; it
stays for older clients.

### 11.2 Site configuration

The configuration below ships as [`deploy/nginx/clara.conf`](deploy/nginx/clara.conf). Copy it to
`/etc/nginx/conf.d/clara.conf`, replacing `clara.example.org` with the real name:

```nginx
# /etc/nginx/conf.d/clara.conf — CLARA reverse proxy (Technology_Stack_Design.md §5)

log_format clara_safe '$remote_addr - $remote_user [$time_local] "$request_method $uri $server_protocol" $status $body_bytes_sent "$http_user_agent"';

upstream clara_api {
    server 127.0.0.1:8080;        # API_ADDR
    keepalive 8;
}

# HTTPS on port 4444 is CLARA's only listener: no plain-HTTP server block, and ports 80 and 443
# stay free for other sites on the host (Technology_Stack_Design.md §5).
server {
    listen 4444 ssl;
    listen [::]:4444 ssl;
    # HTTP/2: nginx >= 1.25.1 (RHEL 10): add "http2 on;"
    #         older nginx (RHEL 9):       use "listen 4444 ssl http2;" instead
    server_name clara.example.org;

    ssl_certificate     /etc/pki/tls/certs/clara.crt;
    ssl_certificate_key /etc/pki/tls/private/clara.key;
    ssl_protocols       TLSv1.2 TLSv1.3;
    ssl_session_cache   shared:clara_tls:10m;
    ssl_session_timeout 1d;

    add_header Strict-Transport-Security "max-age=31536000" always;
    fastcgi_hide_header X-Powered-By;

    # $uri excludes query parameters; OAuth callback codes must not enter access logs.
    access_log /var/log/nginx/clara.access.log clara_safe;
    error_log  /var/log/nginx/clara.error.log;

    root /opt/clara/web/public;

    # REDCap-style record imports may be up to 32 MiB
    client_max_body_size 32m;

    # --- data API (REDCap-compatible): POST /api/ is the only public API route
    location = /api/ {
        limit_except POST { deny all; }

        proxy_pass         http://clara_api;
        proxy_http_version 1.1;
        proxy_set_header   Connection "";
        proxy_set_header   Host $host;
        # the API rate-limits by this address; never trust a client-supplied value
        proxy_set_header   X-Real-IP $remote_addr;
        proxy_set_header   X-Forwarded-For "";
        # internal-only headers are stripped from every external request
        proxy_set_header   X-Internal-Service-Token "";
        proxy_set_header   X-Internal-User-Id "";
        proxy_set_header   X-Internal-Session-Epoch "";

        # nosniff: the answers are JSON, CSV, XML or plain text with an explicit Content-Type,
        # and a browser must not read them as anything else (Apache sets it on every response).
        # A location's add_header replaces the server-level ones instead of adding to them, so
        # HSTS is repeated here, as in the asset locations below.
        add_header Strict-Transport-Security "max-age=31536000" always;
        add_header X-Content-Type-Options "nosniff" always;

        # exports stream and can take minutes
        proxy_buffering    off;
        proxy_read_timeout 600s;
        proxy_send_timeout 600s;
    }

    # --- administration API (/api/v1/*) and everything else under /api/: never public
    location /api/ {
        return 404;
    }

    # --- static CSS/JS/fonts (outside the document root)
    # Third-party libraries change only on an upgrade and may be cached for a day.
    location /assets/vendor/ {
        alias /opt/clara/web/assets/vendor/;
        expires 1d;
        add_header Strict-Transport-Security "max-age=31536000" always;
        add_header X-Content-Type-Options "nosniff" always;

        # ES modules (the assistant's web-llm.mjs): the mime.types of older nginx (1.20 on
        # RHEL 9) has no .mjs, the file would go out as text/plain or octet-stream, and under
        # nosniff the browser refuses to run it as a module. Inherits alias, expires and headers.
        location ~ \.mjs$ {
            types { }
            default_type "text/javascript; charset=utf-8";
        }
    }
    # CLARA's own scripts and styles change with every deployment, while pages are
    # never cached: browsers must revalidate them (a cheap 304 via ETag) or a
    # day-old script runs under a new page and its controls stay dead.
    location /assets/ {
        alias /opt/clara/web/assets/;
        add_header Cache-Control "no-cache" always;
        add_header Strict-Transport-Security "max-age=31536000" always;
        add_header X-Content-Type-Options "nosniff" always;
    }

    # --- every page goes through the front controller
    location / {
        try_files $uri /index.php$is_args$args;
    }

    # --- the identity provider's back-channel logout (single sign-out, REQ-CFG-036): a page
    # route like any other, but only for the provider's own servers. Shipped closed: every
    # caller gets 403 here until you add one "allow" line per provider network above
    # "deny all;". An installation without OIDC_SINGLE_SIGN_OUT=1 leaves it closed.
    location ^~ /auth/backchannel-logout/ {
        # allow <provider-cidr>;
        deny all;
        try_files $uri /index.php$is_args$args;
    }

    location = /index.php {
        include       fastcgi_params;
        fastcgi_param SCRIPT_FILENAME $document_root/index.php;
        # PHP's caller address is REMOTE_ADDR, which fastcgi_params above already sets from
        # $remote_addr; this header matters only where PHP's own peer is a listed proxy. Either
        # way it is overwritten, never appended to whatever the client sent.
        fastcgi_param HTTP_X_REAL_IP $remote_addr;
        fastcgi_param HTTP_X_INTERNAL_SERVICE_TOKEN "";
        fastcgi_param HTTP_X_INTERNAL_USER_ID "";
        fastcgi_param HTTP_X_INTERNAL_SESSION_EPOCH "";
        fastcgi_pass  unix:/var/run/php-fpm/clara.sock;
        fastcgi_read_timeout 600s;
    }

    # no other PHP file is ever executed
    location ~ \.php$ {
        return 404;
    }
}
```

```bash
nginx -t
systemctl enable --now nginx
```

What the configuration enforces ([Technology_Stack_Design.md](Design/Technology_Stack_Design.md) §5):

| Rule | Where |
|---|---|
| TLS termination; HTTPS on port 4444 only, no plain-HTTP listener | `listen 4444 ssl` |
| Only `POST /api/` reaches the API from outside; `GET /api/` is refused | `location = /api/` |
| `/api/v1/*` (administration) is never routable | `location /api/` → 404 |
| `/docs`, `/openapi.json`, `/healthz` never reach the API | not proxied; PHP answers 404 |
| `X-Internal-Service-Token`, `X-Internal-User-Id` and `X-Internal-Session-Epoch` are stripped from every external request | `proxy_set_header … ""` / `fastcgi_param … ""` |
| `X-Real-IP` is always nginx's own `$remote_addr`, for both the API and PHP — and neither believes it from an unlisted peer | `proxy_set_header` / `fastcgi_param HTTP_X_REAL_IP`; `dataapi.SourceIP`, `Request::clientIp` |
| Access logs omit query strings and referrers, so OAuth callback codes are not logged | `log_format clara_safe` (`$uri`, not `$request`) |
| Exports stream instead of buffering | `proxy_buffering off`; PHP sends `X-Accel-Buffering: no` |
| `/auth/backchannel-logout/` answers only the identity provider's servers, and is closed (403 to everyone) until you name them | `location ^~ /auth/backchannel-logout/`: one `allow <provider-cidr>;` line per provider network above `deny all;` (§14.3) |

The stock `/etc/nginx/nginx.conf` still contains a default `server` on port 80. It does not interfere, and you can remove it.

### 11.3 Apache httpd instead of nginx

Apache httpd 2.4 implements the same routing rules and is an approved alternative to nginx. The
certificate paths (§11.1), the SELinux labels, port type and booleans (§7) and the firewall (§12) are
identical, because httpd runs in the same `httpd_t` domain that §7 already provisions for nginx. One
setting differs: the PHP-FPM socket (§10) must belong to httpd's user, `apache`. Set it before
starting httpd:

```bash
sed -i -e 's/^listen.owner = nginx/listen.owner = apache/' \
       -e 's/^listen.group = nginx/listen.group = apache/' /etc/php-fpm.d/clara.conf
systemctl restart php-fpm
ls -l /var/run/php-fpm/clara.sock    # srw-rw---- apache apache
```

With the nginx owner left in place, every page answers Apache's own *503 Service Unavailable* ("The
server is temporarily unable to service your request…"), and `/var/log/httpd/clara_error.log` shows
`Permission denied` for `clara.sock`.

Its `clara_safe` access-log format uses `%U` (path only) and omits referrers; do not replace it with
`combined`, whose request line includes query parameters such as OAuth callback codes.

```bash
# RHEL: a drop-in in conf.d/. Debian/Ubuntu: copy to /etc/apache2/sites-available/ and a2ensite instead.
install -m 0644 deploy/apache2/clara.conf /etc/httpd/conf.d/clara.conf
apachectl -t && apachectl graceful
```

Four host-level differences from the nginx setup, each noted in the file's header:

| | nginx (§11.2) | Apache httpd (§11.3) |
|---|---|---|
| PHP-FPM socket owner (§10) | `nginx` | `apache` (`www-data` on Debian/Ubuntu) |
| Modules | `http_ssl_module` | `mod_rewrite`, `mod_headers`, `mod_alias`, `mod_authz_core`, `mod_dir`, `mod_ssl`, `mod_proxy`, `mod_proxy_http`, `mod_proxy_fcgi` (unix-socket support needs httpd ≥ 2.4.7) |
| Port 4444 | `listen 4444 ssl` in the `server` block | the file declares `Listen 4444 https` itself; keep CLARA the only vhost on `*:4444`, so a request with no SNI, or any other name, cannot answer something that is not CLARA |
| The distribution's own default host | a harmless `server` on port 80 | RHEL's `conf.d/ssl.conf` ships its own `*:443` vhost with the welcome page; it does not share CLARA's port. `ServerTokens Prod` belongs in the main configuration |
| Output compression | not enabled here | keep `mod_deflate` away from this vhost — a streamed export must not buffer (the file sets `no-gzip` for `/api/`) |

The rule-for-rule mapping is short enough to keep in mind: `client_max_body_size` ↔ `LimitRequestBody`,
`proxy_set_header X-Internal-* ""` ↔ `RequestHeader unset X-Internal-*`, `alias /assets/` ↔
`Alias /assets/`, `location = /api/ { proxy_pass … }` ↔ a `RewriteRule [P]` matching exactly `/api/` — and
deliberately no `ProxyPass` prefix, because mod_proxy answers before mod_rewrite could refuse
`/api/v1/*` — `fastcgi_pass unix:…` ↔ `SetHandler proxy:unix:…|fcgi://localhost` on `index.php` alone,
`location ^~ /auth/backchannel-logout/ { allow <provider-cidr>; deny all; }` ↔ `<Location
"/auth/backchannel-logout/">` with `Require ip <provider-cidr>` in place of `Require all denied`,
and `try_files $uri /index.php` ↔ a `RewriteCond !-f`/`!-d` pair that must live inside `<Directory>`: at
vhost level mod_rewrite runs before the URL is mapped to a file, where `-f` always matches and every real
asset would be routed to PHP.

Check either server with §13.1. `e2e/tests/deployment.spec.ts` automates those checks plus a parity check
of the two files against this guide (`Design/Technology_Stack_Design.md` §6); point it at a deployed front door
with `CLARA_DEPLOY_URL` and name the server with `CLARA_PROXY_KIND=nginx|apache`.

---

## 12. Firewall

Open only CLARA's HTTPS port, 4444. Ports 8080 (API) and 3306 (MariaDB) stay closed. A separate database server opens 3306 to the CLARA server only (section 8.3). Ports 80 and 443
are not CLARA's; open them only for other sites on the host.

```bash
firewall-cmd --permanent --add-port=4444/tcp
firewall-cmd --reload
firewall-cmd --list-ports                    # 4444/tcp
```

---

## 13. First login and verification

### 13.1 Smoke checks

Run these from another machine (drop `-k` once a trusted certificate is installed). They hold for either
reverse proxy — nginx (§11.2) or Apache (§11.3) — and `e2e/tests/deployment.spec.ts` automates them:

```bash
H=https://clara.example.org:4444
curl -sk -o /dev/null -w '%{http_code}\n' $H/login                          # 200
curl -sk -o /dev/null -w '%{http_code}\n' $H/                               # 302 → /login
curl -sk -o /dev/null -w '%{http_code} %{content_type}\n' \
     $H/assets/vendor/bootstrap/bootstrap.min.css                           # 200 text/css
curl -sk -o /dev/null -D - $H/assets/app.js | grep -i '^cache-control'     # Cache-Control: no-cache
curl -sk -o /dev/null -w '%{http_code} %{content_type}\n' \
     $H/assets/vendor/webllm/web-llm.mjs                                    # 200 text/javascript (not text/plain)
curl -sk -w ' [%{http_code}]\n' -X POST -d token=0000 -d content=version $H/api/   # Invalid token [401] (from the API)
curl -sk -o /dev/null -w '%{http_code}\n' $H/api/                           # 403 (GET refused)
curl -sk -o /dev/null -w '%{http_code}\n' $H/api/v1/health                  # 404 (admin API hidden)
curl -sk -o /dev/null -w '%{http_code}\n' $H/docs                           # 404
curl -sk -o /dev/null -w '%{http_code}\n' --path-as-is $H/assets/../.env    # 404
curl -sk -o /dev/null -w '%{http_code}\n' -X POST $H/auth/backchannel-logout/x  # 403 (provider only)
```

On the server:

```bash
systemctl is-active mariadb clara-api php-fpm nginx     # active ×4
curl -s http://127.0.0.1:8080/healthz                   # {"db":"ok","status":"ok"}
```

### 13.2 First login

1. Open `https://clara.example.org:4444/`. You are sent to `/login`.
2. Sign in with `ADMIN_BOOTSTRAP_EMAIL` and the `ADMIN_BOOTSTRAP_PASSWORD` generated in section 6 (`grep ^ADMIN_BOOTSTRAP_PASSWORD= /opt/clara/.env`).
3. Change that password right away at `/account/password`. Consider enrolling two-factor authentication at `/account/two-factor`.
4. Create users and projects from the Control Panel. REDCap-API clients then call `POST https://clara.example.org:4444/api/` with their project token.
5. Open **Control Panel → Configuration Check**. It checks most of this guide from inside the running installation (PHP, `.env`, the API service, MariaDB settings and privileges, and the web server's routing as your browser sees it) and names the section of this guide for every finding.

---

## 14. Optional: sign-in sources, email, two-factor

All of these are `.env` settings. Restart afterwards (`systemctl restart clara-api && systemctl reload php-fpm`). The commented examples are in `/opt/clara/.env.example`.

| Feature | Variables | Notes |
|---|---|---|
| OAuth2 / OpenID Connect (up to 3) | `OAUTH2_n_ISSUER`, `OAUTH2_n_CLIENT_ID`, `OAUTH2_n_CLIENT_SECRET`, `OAUTH2_n_EMAIL_ATTR`, `OAUTH2_n_USERNAME_ATTR`, `OAUTH2_n_NAMES`, `OAUTH2_n_ROLES_ATTR`, `OAUTH2_n_ADMIN_ATTR`, `OAUTH2_n_ADMIN_VALUE` | Register the redirect URI `https://clara.example.org:4444/auth/callback` with the provider. It defaults to `WEB_PUBLIC_URL` + `/auth/callback`; Control Panel → **Authentication Test** lists it with the other addresses to register (§14.3). If the provider must post the sign-in back instead of redirecting (some PingFederate policies), set `OAUTH2_n_RESPONSE_MODE=form_post`; the same address is used, and the Authentication Test says so when the provider does not offer it. A person's first sign-in through the provider creates their CLARA account (not an administrator, in no project), named from the `name` claim or `given_name` and `family_name`. Anyone the provider lets in therefore gets an account: find them in Control Panel → Users with the source filter and **In no project**, and disable the ones that should not be there. |
| LDAP (up to 3) | `LDAP_SERVER_n_URL`, `LDAP_SERVER_n_SEARCH_BASE`, `LDAP_SERVER_n_BIND_DN`, `LDAP_SERVER_n_BIND_PASSWORD`, `…_UID_ATTR`, `…_EMAIL_ATTR`, `…_NAME_ATTR`, `…_NAMES` | Prefer `ldaps://`. Trust the directory's CA by copying it to `/etc/pki/ca-trust/source/anchors/` and running `update-ca-trust`. All directories under one login name are tried in parallel. The `UID_ATTR` value is the account's username; the address is optional. A person's first directory sign-in creates their CLARA account (not an administrator, in no project); they see the "No projects yet" page until an administrator adds them to a project. A local account whose username equals the directory username *is* that person's account: create local accounts with the person's directory username, or the directory sign-in lands in someone else's account. |
| Login-page names | `LOCAL_LOGIN_NAMES`, `OAUTH2_n_NAMES`, `LDAP_SERVER_n_NAMES` | Comma-separated names users pick on the login page (REQ-CFG-032). Leave them all unset for one implicit default. |
| Email (login codes, invitations, password resets) | `SMTP_HOST`, `SMTP_PORT`, `SMTP_SECURITY` (`starttls`/`tls`/`none`), `SMTP_USERNAME`, `SMTP_PASSWORD`, `OTP_MAIL_FROM` | Without `SMTP_HOST` the email methods are unavailable. `OTP_MAIL_FROM` is required once `SMTP_HOST` is set. |
| Mandatory two-factor | `AUTH_REQUIRE_2FA=1` | Local and LDAP accounts must enroll (TOTP or email code) after their password step. |
| Default theme | `UI_THEME=bootstrap\|darkly\|yeti\|slate\|united\|materia` | Users can override it personally. |
| Provider scopes and discovery address | `OAUTH2_n_SCOPES`, `OAUTH2_n_DISCOVERY_URL` | `OAUTH2_n_SCOPES` is the whole space-separated scope list (default `openid email profile`; it must keep `openid`). `OAUTH2_n_DISCOVERY_URL` names the provider's metadata document when it is not at `<issuer>/.well-known/openid-configuration`; the document must still name `OAUTH2_n_ISSUER` as its issuer. The Authentication Test shows both values in effect. |
| Page after sign-out | `LOGOUT_LANDING_URL` | An `https` address or a path on this site to send people to after they sign out, instead of the login page. A registered client's sign-out address still takes precedence. |
| Monitoring chart span | `MONITORING_PERIOD_MINUTES=10` | How far back the Control Panel's Monitoring charts reach, in minutes (1–1440). The page samples once a second while it is open and drops every older timepoint, so a tab left open all day keeps ten minutes and not the day. Set `60` for the old hour. |
| Rate limiting | *(no variable)* | Enable it and set the thresholds in the administration interface (system settings). It is off by default. |

`ADMIN_BOOTSTRAP_PASSWORD` may be left empty once at least one OAuth2 provider or LDAP server is configured.

**Usernames and addresses.** Every account has a username; the e-mail address is optional. People sign in with either one. Invitations, password resets and e-mail login codes need an address, so an account without one gets its password from an administrator and uses an authenticator app for two-factor. Change a username or address in Control Panel → Users → **Manage**; nothing a provider or directory sends later changes them.

**A provider that releases no e-mail address.** By default an OAuth2 sign-in needs a verified address, and the username is the part before the `@`. If the provider releases only the login name, set `OAUTH2_n_USERNAME_ATTR` to the claim that carries it — for a PingFederate that puts the login name in `sub`, that is `sub`. Accounts are then created without an address unless the provider releases a verified one. `OAUTH2_n_LINK_BY_USERNAME=1` additionally lets a first provider sign-in take an existing account with the same username, such as a local account created before the provider was configured. The Configuration Check reports it as a hardening finding: it trusts the provider to name the same person as that account. Use **Authentication Test** to see which claim carries the login name before you set either variable.

**Administrators from a provider claim (optional).** A provider can decide who is a CLARA administrator. Set `OAUTH2_n_ADMIN_ATTR` to the claim and `OAUTH2_n_ADMIN_VALUE` to the value that grants it — for a PingFederate that releases `sectrarolle` with `FionaAdmin` for administrators, `OAUTH2_n_ADMIN_ATTR=sectrarolle` and `OAUTH2_n_ADMIN_VALUE=FionaAdmin`. Restart the API. From then on every sign-in through that provider makes the account an administrator when the claim carries the value, and removes administration when it does not — a change made in Control Panel → Users lasts only until that person's next sign-in. The last enabled administrator is never removed this way. Each change is in the audit log as `user_updated` with `automatic: true`. CLARA's own second factor does not apply to provider sign-ins, so the provider's sign-in policy protects these administrators; `OAUTH2_n_MIN_ACR` makes CLARA require a multi-factor login from the provider. Run **Authentication Test** first: its administrator preview shows whether the claim arrives and what a sign-in would decide.

**Preferred region from provider roles (optional).** Each user has a preferred region, and the project overview lists that region's projects first. Users can choose it on their account page. Without a choice, it comes from the provider's roles at sign-in:

1. Set `OAUTH2_n_ROLES_ATTR` to the claim that carries the role or group values, for example `memberOf`. The claim can be in the ID token or in the userinfo response; in PingFederate, add it to the OIDC policy's attribute contract. Restart the API.
2. In the Control Panel, run **Authentication Test** for the provider. Its region preview lists the values that were released and what the mapping says about each.
3. In **Regions**, map each value to a region, or to *No region*. Values seen at sign-in arrive as *new* and are counted beside **Regions** in the left panel. You can also add a value before anyone signs in with it.
4. A mapping applies to each account at its next sign-in. It never overrides a region the user chose themselves, and it grants no access.

When an administrator adds a member who has no region yet, the administrator's own region becomes that member's first value. A later sign-in with mapped roles replaces it.

### 14.1 The in-browser assistant (optional)

The assistant runs a model in the browser with WebGPU, so it needs no external API — but it does need
the model files, which are not in git. `tools/fetch_assistant_model.sh` pulls them into
`web/assets/models/` on a network-connected machine; copy that directory to
`/opt/clara/web/assets/models/` afterwards. Without the files the assistant is simply unavailable, and
everything else works (`Design/AI_Assistant_Design.md` §5).

When the server is set up remotely, or the copy has to pass a channel with a file-size limit, let the
script build a transfer package instead. Every compressed part is at most 1 GB (`PACKAGE_MAX_BYTES`
changes the limit) and unpacks on its own:

```console
tools/fetch_assistant_model.sh --package              # fetch, verify, then package into dist/
tools/fetch_assistant_model.sh --verify --package     # package an existing install, no network
```

Copy the whole `dist/clara-assistant-<MODEL_ID>/` directory to the server and follow its
`README.txt`: `sha256sum -c SHA256SUMS`, unpack every part with
`tar -xzf <part> -C /opt/clara/web/assets --no-same-owner`, fix ownership, mode and SELinux labels
as in section 7, then check the unpacked files against `MODEL_SHA256SUMS`, the pinned hashes. Part 1
carries `app-config.json`, which selects the packaged model.

The script installs nothing it cannot match against `tools/assistant_model_hashes.txt`, one SHA-256 per
artifact:

```console
# once, on a machine you trust, then review the diff and commit the file
tools/fetch_assistant_model.sh --pin                       # downloads, records hashes
git diff tools/assistant_model_hashes.txt                  # this review is the control
# every later run, air-gapped included — it verifies and writes nothing
tools/fetch_assistant_model.sh                             # fetches what is missing, checking hashes
tools/fetch_assistant_model.sh --verify                    # checks an existing install, no network
```

A byte count is not integrity here. The compiled `.wasm` runs as browser code under this application's
own origin, with the assistant's access to its API, so trusting transport security alone would mean
trusting whatever `huggingface.co` answers on the day the script happens to run — hence a manifest that
is produced once, reviewed like any other pinned dependency (REQ-TECH-021), and demanded afterwards.
The same hashes are written into `app-config.json` as the engine's own `integrity` record, so the check
repeats in the browser on every load: a model directory modified after install fails with an
`IntegrityError` instead of executing.

The assistant starts read-only in every session, and an administrator can switch their own session
to read-write with **Enable changes**. To keep it read-only for everyone, set this in
`/opt/clara/.env` and run `systemctl reload php-fpm`. Only the web layer reads it, so the API needs no restart:

```bash
ASSISTANT_ALLOW_WRITE=0     # default 1; anything but 0 or 1 refuses startup
```

With `0` the Assistant page offers no **Enable changes** button, the model is offered only the read
tools, and the server refuses every change tool, including in a session that was switched to
read-write before the setting changed (REQ-CFG-046, REQ-AI-017).

### 14.2 Signing in to other applications with CLARA (optional)

Another application on the same site (FIONA is the first) can use CLARA's sign-in instead of its own password list. CLARA then shows its own login page, with the user's usual sources and second factor, and sends the user back signed in. The application keeps its own roles; CLARA tells it only whether the user is a CLARA administrator (`is_admin`) and which projects they are a member of (`projects`). FIONA gives or takes its own `admin` role to match, and gives the user, for each project, a role of that name with the permission `Project<name>` (plus the permissions of a FIONA role of the same name, if one exists), held in FIONA's session only. It also keeps its own sign-in, so it works the same way where there is no CLARA (`Design/Authentication_Authorization_Design.md` §2.13).

1. Make a secret for the application: `openssl rand -hex 32`. In production it must be at least 32 bytes.
2. Register the application in `/opt/clara/.env`:

   ```dotenv
   SSO_CLIENT_1_ID=fiona
   SSO_CLIENT_1_NAME=FIONA
   SSO_CLIENT_1_SECRET=<the secret>
   SSO_CLIENT_1_REDIRECT_URI=https://fiona.example.org/applications/User/login.php
   SSO_CLIENT_1_LOGOUT_URI=https://fiona.example.org/index.php
   ```

   `REDIRECT_URI` is the application page CLARA sends the browser back to. It must match the application's request exactly, character for character. `LOGOUT_URI` is optional: where the browser goes after signing out of CLARA from the application. Production requires `https` for both. Up to three applications (`SSO_CLIENT_1_*` … `SSO_CLIENT_3_*`).
3. Restart both: `systemctl restart clara-api && systemctl reload php-fpm`. The API refuses to start with a missing secret or an address it cannot use, and names the setting.
4. Give the application the same id and secret, and CLARA's address, `WEB_PUBLIC_URL`. The application uses:

   | Step | Request |
   |---|---|
   | sign in | browser → `GET https://clara.example.org:4444/sso/authorize?response_type=code&client_id=fiona&redirect_uri=…&code_challenge=…&code_challenge_method=S256&state=…` (add `prompt=none` to check without showing CLARA's login) |
   | redeem the code | server → `POST https://clara.example.org:4444/sso/token` (form fields `grant_type=authorization_code`, `client_id`, `client_secret`, `code`, `code_verifier`, `redirect_uri`) → `{grant, expires_in, user: {id, username, email, display_name, is_admin, projects}}` (`email` `null` without an address, `projects` the member projects' names) |
   | still signed in? | server → `POST https://clara.example.org:4444/sso/check` (`client_id`, `client_secret`, `grant`) every few minutes → `{active, reason}`; a 503 means "ask again later", not "signed out" |
   | sign out | browser → `GET https://clara.example.org:4444/sso/logout?client_id=fiona` (CLARA asks before signing out) |

Signing out of CLARA signs the user out of every application they entered through it, at that application's next check. So do disabling the account, setting its password and resetting its two-factor authentication. The application's own sign-in stays valid at most as long as the CLARA sign-in it came from (`SESSION_LIFETIME`).

The server-to-server calls go to CLARA's public address like a browser's. If the application runs on the CLARA host, `https://clara.example.org:4444` must resolve and its certificate must be trusted there.

### 14.3 Single sign-out with the identity provider (optional)

Without it, signing out of CLARA leaves the person signed in at the provider: the next **Sign in with
…** click passes straight through, and a sign-out at the provider leaves CLARA sessions running until
they time out. The Configuration Check says so. With `OIDC_SINGLE_SIGN_OUT=1`:

* signing out of CLARA also signs the person out at the provider, which returns the browser to
  `GET /auth/logged-out`; and
* a sign-out at the provider (or a revocation there) ends every CLARA session and every client
  sign-in (§14.2) of that person's account, through a server-to-server *back-channel logout*.

Steps, for every configured provider `n`:

1. Set `OAUTH2_n_POST_LOGOUT_REDIRECT_URI=https://clara.example.org:4444/auth/logged-out` and
   `OAUTH2_n_BACKCHANNEL_LOGOUT_PATH=/auth/backchannel-logout/<name>` (one segment of letters, digits,
   `-` or `_`, different per provider). `OAUTH2_n_SUBJECT_ATTR` must stay `sub`. The API and PHP refuse
   to start with the switch on and any of this missing.
2. At the provider, register the post-logout redirect URI and the back-channel logout URL
   (`WEB_PUBLIC_URL` + the path). **Control Panel → Authentication Test** lists all three addresses to
   register, with suggested values while they are not configured. In PingFederate (12.0 or newer) both
   are fields of the OIDC client.
3. Open the back-channel path to the provider's servers in the reverse proxy — nginx: replace
   `# allow <provider-cidr>;` with one `allow` line per provider network; Apache: replace
   `Require all denied` with `Require ip …` (§11.2, §11.3). Everyone else keeps getting 403.
4. Restart (`systemctl restart clara-api && systemctl reload php-fpm`), reload the proxy, and sign in and
   out once: the login page should say you are signed out of CLARA **and** of your identity provider.

A provider that cannot reach the back-channel address retries on its own schedule; until it gets through,
each CLARA session of the person still ends at its next request once the logout is delivered. Every
accepted and refused logout is in the audit log (`provider_logout`, `provider_logout_rejected`).

---

## 15. Operations: logs, backups, restore, upgrades

### 15.1 Services and logs

| Component | Service | Logs |
|---|---|---|
| API | `clara-api` | `journalctl -u clara-api` (structured `key=value` lines; secrets masked) |
| Web layer | `php-fpm` | `/var/log/php-fpm/error.log` (one JSON object per line, `"component":"web"`), PHP errors in `/var/log/php-fpm/clara-error.log` |
| nginx | `nginx` | `/var/log/nginx/clara.access.log`, `clara.error.log` |
| MariaDB | `mariadb` | `journalctl -u mariadb` |

The RHEL packages already rotate the nginx and PHP-FPM logs. For monitoring, poll `http://127.0.0.1:8080/healthz` on the host. It returns HTTP 503 with `"db":"error"` when the database is unreachable.

### 15.2 Backups

Back up two things: the **database** and **`/opt/clara/.env`**. The `.env` file holds `ANON_SALT` and the service token; without the same `ANON_SALT`, anonymized exports change. Save this as `/usr/local/sbin/clara-backup`:

```bash
#!/usr/bin/env bash
# /usr/local/sbin/clara-backup — logical backup of the CLARA database and its .env
set -euo pipefail
umask 077
dir=/var/backups/clara
stamp=$(date +%Y%m%d-%H%M%S)
mkdir -p "$dir"
mariadb-dump --single-transaction --routines --triggers --databases clara \
  | gzip > "$dir/clara-$stamp.sql.gz"
cp /opt/clara/.env "$dir/env-$stamp"
# keep 14 days locally; ship copies off the host according to your backup policy
find "$dir" -type f -mtime +14 -delete
```

```bash
chmod 0750 /usr/local/sbin/clara-backup
echo '30 2 * * * root /usr/local/sbin/clara-backup' > /etc/cron.d/clara-backup
```

`--single-transaction` gives a consistent dump without stopping CLARA. The dump includes the yearly audit partitions. The backups contain study data and secrets: encrypt them and copy them off the host as your data-protection rules require.

### 15.3 Restore

```bash
systemctl stop clara-api
mariadb -e "DROP DATABASE clara"
zcat /var/backups/clara/clara-<stamp>.sql.gz | mariadb     # recreates the database
clara-db-grants runtime                                    # re-applies table grants
systemctl start clara-api
```

If you restore onto a new host, restore the matching `env-<stamp>` file as `/opt/clara/.env` too, and create the database account first (section 8.2, without `CREATE DATABASE`).

### 15.4 Upgrades

Database migrations run only forward, so always take a backup first.

```bash
# 0. build the new release as in section 3; on the build machine, check for new
#    configuration keys:  git diff <old>..<new> -- .env.example
clara-backup

# 1. let the API run migrations
clara-db-grants install

# 2. swap the code (keep the previous version for a rollback)
systemctl stop clara-api
cd /opt/clara && mv bin bin.previous && mv web web.previous
[ ! -d stress ] || mv stress stress.previous     # releases before 2026-12 have no stress/
tar -xzf /tmp/clara-<new>.tar.gz -C /opt --no-same-owner
chown -R root:root /opt/clara/bin /opt/clara/web /opt/clara/stress
chmod -R u=rwX,go=rX /opt/clara/web /opt/clara/stress
restorecon -R /opt/clara

# 3. migrate and check
systemctl start clara-api
journalctl -u clara-api -n 20 --no-pager       # "listening … schema_version=<new>"

# 4. back to runtime privileges; restart so every connection picks them up
systemctl stop clara-api
clara-db-grants runtime
systemctl start clara-api
systemctl reload php-fpm

# 5. verify (section 13.1 and Control Panel → Configuration Check),
#    then remove the previous version
rm -rf /opt/clara/bin.previous /opt/clara/web.previous /opt/clara/stress.previous
```

**Rollback:** stop `clara-api`, move `bin.previous`, `web.previous` and (where present) `stress.previous` back, restore the backup from step 0 (section 15.3), then start again.

**Upgrading to a release with usernames (schema version 26).** The migration gives every account a username: the part of its address before the `@`, lower-cased. When several addresses share that part, the oldest account keeps it and the others get `-2`, `-3`, … in creation order — tell those people their new username, or rename them in Control Panel → Users. Addresses are kept. The migration stops if a generated name such as `kari-2` is already another account's local part (on a development SQLite database, also when two addresses differ only in capitals). `journalctl -u clara-api` then shows `apply migration 0026_username.sql` with the duplicate value. Change one of the two addresses in the database (`UPDATE users SET email = '…' WHERE id = …;` as the `clara` account), then start `clara-api` again; the migration recomputes every username on that run. Afterwards, sign-in accepts the username or the full address.

If you skip step 1, a migration that needs more than the runtime rights stops the API at startup with `apply migration …: … command denied`. Run `clara-db-grants install` and continue with step 3. Always run step 4, even when startup succeeded: only step 4 gives tables created by new migrations their `UPDATE`/`DELETE` grants.

### 15.5 Audit tables

Each audit table has one partition per year (`p2026`, `p2027`, …). The API creates the current and the next year's partition at startup and on the first audit write of a new year. Nothing needs scheduling. Removing old years is a deliberate retention decision. Only an administrator can do it, as MariaDB `root` (`ALTER TABLE audit_events DROP PARTITION p<year>`); the application account cannot.

---

## 16. Troubleshooting

| Symptom | Likely cause and fix |
|---|---|
| `clara-api` exits right after start | `journalctl -u clara-api`: after `configuration invalid:` every bad variable is listed, e.g. a development default for `INTERNAL_SERVICE_TOKEN`/`ANON_SALT` with `APP_ENV=production`, or a bootstrap password under 12 characters. |
| `ping database (mariadb): … connection refused` | Nothing accepts connections at `DB_HOST:DB_PORT`. Either MariaDB is down (`systemctl status mariadb`), or it listens on another address. A remote database server with `bind-address = 127.0.0.1` is the usual cause (section 8.3). Run `nc -zv <DB_HOST> 3306`, first on the database server and then on the CLARA server. |
| `ping database (mariadb): … Access denied` | `DB_PASSWORD` differs from the account's password, or the account's host part does not match the address the API connects from (`'clara'@'127.0.0.1'` on one host, the CLARA server's address with a separate database server, section 8.3). |
| `apply migration …: … command denied` | Upgrade without `clara-db-grants install` (section 15.4). |
| Browser shows "The web application is misconfigured" | The web layer refused its configuration. The reason is in `/var/log/php-fpm/error.log` (`"configuration refused startup"`). Common causes: `.env` not readable by `clara` (mode/owner or SELinux label), or `SESSION_DIR` not writable. |
| `502 Bad Gateway` on pages | PHP-FPM is not running, or the socket is not `/var/run/php-fpm/clara.sock`. Check `systemctl status php-fpm`. |
| `502 Bad Gateway` on `POST /api/`, or pages report the service unavailable | API down (`systemctl status clara-api`), or SELinux blocks the connection (`getsebool httpd_can_network_connect` must be `on`). |
| Login seems to work but you land on the login page again | The session cookie is HTTPS-only (`SESSION_COOKIE_SECURE=1`, named `__Host-csms_session`). Use `https://` and the exact host name in `WEB_PUBLIC_URL` — the `__Host-` cookie is not shared with any other host or subdomain. |
| Users report "signed out everywhere" | A session id was used again after it had been replaced: either a copied cookie, or a response that never reached the browser followed by more than a minute without a request. Each case is in the audit log as `session_replay_detected` with the address. Repeated cases from one address warrant a closer look. |
| `413 Request Entity Too Large` on an import | Body over `client_max_body_size` (32 MiB, the API's own limit). |
| LDAP login always says the sign-in service cannot be reached | Network/firewall towards the directory, untrusted `ldaps` CA, `php-cli` missing, or `proc_open` disabled in `php.ini`. |
| An OIDC provider test stops at Discovery | Control Panel → Authentication Test shows the status the discovery request got. `404` means `OAUTH2_n_ISSUER` names a place with no `.well-known/openid-configuration`: copy the `issuer` value out of the provider's own document instead of typing a server root (PingFederate serves it under its IdP root, not `/`). `0` means nothing answered — DNS, TLS, firewall; the API log names the discovery URL tried and the cause (`oauth provider unreachable`), as it does when a sign-in from the login page fails the same way. A mismatch between configured and published issuer is reported as its own reason, with both values in the API log (`oauth discovery issuer mismatch`). |
| Monitoring → Stress Test reports "The stress test script is missing." or "Python 3 is unavailable" | `/opt/clara/stress/stress_api.py` is absent or not readable by `clara` (section 5, or the labels of section 7), or the `python3` package is not installed (section 4.1). |
| Anything works with `setenforce 0` but not with SELinux on | `ausearch -m AVC -ts recent`; re-run the labels and booleans of section 7. |

---

## 17. Security checklist

Control Panel → **Configuration Check** verifies most of these items automatically; the firewall, the certificate's trust and the backups remain yours to check.

- [ ] `APP_ENV=production`; all four secrets are random and unique to this installation.
- [ ] `/opt/clara/.env` is `root:clara 0640`; the code under `/opt/clara` is owned by root.
- [ ] `clara-db-grants runtime` has been applied, and `clara-api` restarted after it.
- [ ] MariaDB listens on `127.0.0.1` only. A separate database server listens on its own address and opens port 3306 to the CLARA server only (section 8.3). `mariadb-secure-installation` has been run.
- [ ] Only port 4444 is open for CLARA; `/api/v1/*`, `/docs`, `/healthz` return 404 from outside (section 13.1).
- [ ] A trusted TLS certificate is installed; CLARA answers HTTPS on port 4444 and nothing else.
- [ ] SELinux is enforcing.
- [ ] `chronyd` is running.
- [ ] Nightly backups run, are copied off the host, and a restore has been tried once.
- [ ] The bootstrap administrator's password has been changed after the first login.
