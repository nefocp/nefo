---
title: Security check
description: Nefo's security check finds the settings that leave a server open (SSH, firewall, updates, open databases, Docker ports, exposed files, certificates, PHP) and links each finding to its fix, on demand or daily.
---

# Security check

The security check, new in v0.24.0, runs 28 quick checks of the server: SSH that accepts passwords, a firewall that is off, waiting security updates, a database or Redis open to the internet, Docker ports that bypass ufw, website files anyone can download, expiring certificates and PHP settings. Each finding has a severity and a button to the page that fixes it.

It runs when you start it, and once a day by default. It sends nothing outside your server. Open **Security check** in the **Security** group of the left menu.

## Run the check

1. Click **Run the check**. It takes a few seconds.
2. Read the findings on the **Open** tab. Each has a severity:
   - **Critical**: fix it now. For example, root can sign in over SSH with a password, or a website serves a database dump.
   - **Warning**: fix it soon. For example, the firewall is off or security updates are waiting.
   - **Note**: worth knowing, often fine as it is. For example, SSH listens on port 22.
3. Click the button of a finding, such as **Go to Firewall & SSH**, to open the place that fixes it. Then run the check again.

The counters at the top show the **Critical** problems, **Warnings** and **Notes** still open, and how many checks **Passed**. Click **Passed** at the bottom of the page to see each check that found nothing to fix. Checks that don't apply to the server (no Redis, no websites, no Docker…) are listed under "Not applicable on this server".

## What does the security check look at? {#what-is-checked}

| Check | Severity | Where you fix it |
|---|---|---|
| root can sign in over SSH with a password | Critical | **Firewall & SSH** → SSH |
| SSH accepts passwords for other accounts | Warning | **Firewall & SSH** → SSH |
| SSH listens on port 22 | Note | **Firewall & SSH** → SSH |
| The firewall (ufw) is not installed, or off | Warning | **Firewall & SSH** |
| fail2ban is not installed, not running, or doesn't watch SSH (no `sshd` jail) | Warning | **Firewall & SSH** → fail2ban, or **Services** |
| Country blocking is on, but its rules are not loaded in the kernel | Warning | **Firewall & SSH** → Country blocking: save the settings again |
| A port forward leads to a database, a cache or a similar service, such as MySQL/MariaDB, PostgreSQL, Redis, Memcached, MongoDB, Elasticsearch or PHP-FPM | Warning | **Firewall & SSH** → Port forwarding |
| The panel is reached without HTTPS | Critical | `/etc/nefo/config.json` (see below) |
| The panel uses its self-signed certificate | Note | **Settings** |
| A panel account has no two-factor sign-in | Critical | **Account** |
| Security updates are waiting | Warning | **System** |
| The update check is more than a week old, or never ran | Note | **System** |
| Automatic security updates are off | Warning | **System** |
| A restart is needed to finish updates | Note | **Settings** |
| An account other than root has user ID 0 | Critical | **Terminal** |
| An account has an empty password | Critical | **Terminal** (`passwd -l <account>`) |
| MariaDB, MySQL, PostgreSQL, Redis, Valkey, Memcached or MongoDB listens on an address other than 127.0.0.1 | Critical when the firewall lets everyone reach the port, otherwise Note | **Databases** |
| Redis has no password | Critical on a public address the firewall lets through, Warning on another public address or when two or more websites run code on this server, otherwise Note | **Databases** → Redis |
| Memcached runs while two or more websites run code | Warning | **Databases** → Memcached |
| A Docker container publishes ports on every address | Warning | **Docker** |
| Website code can listen on other programs' ports: the [bind filter](#bind-filter) doesn't work on this server | Warning | See [below](#bind-filter) |
| A service that runs website code (PHP-FPM, cron, at, an app) runs without the bind filter | Warning | **Services**: restart it |
| A background program made before the bind filter may still listen on any port | Note | **Background programs** |
| Programs that don't run as root may listen on ports below 1024 (`net.ipv4.ip_unprivileged_port_start`) | Warning, or Note when the bind filter keeps websites off them | **Terminal** (see [below](#unprivileged-ports)) |
| Stored programs or views of a database run as another account, such as `root@localhost` ([more](#db-definers)) | Warning | **Databases** |
| A website has no HTTPS | Warning | **Websites** → (site) → **SSL / HTTPS** |
| A website has a certificate but doesn't redirect to HTTPS | Note | **Websites** → (site) → **SSL / HTTPS** |
| A certificate has expired | Critical | **Websites** → (site) → **SSL / HTTPS** |
| A certificate expires in 14 days or less | Warning | **Websites** → (site) → **SSL / HTTPS** |
| A website serves files that should be private | Critical for secrets, Warning for copies and archives | **Files** |
| A website has world-writable files or folders | Warning | **Files** |
| PHP shows errors to visitors (`display_errors`) | Warning | **Software** → PHP → **Manage** |
| PHP announces its version (`expose_php`) | Note | **Software** → PHP → **Manage** |
| WordPress core, plugin or theme updates are waiting | Warning | **Websites** → (site) → **WordPress** |
| WordPress debug mode (`WP_DEBUG`) is on | Warning | **Websites** → (site) → **WordPress** |

Some details:

- **Databases on the network**: the check reads which addresses each program listens on. For a public address it looks at the firewall: no firewall, or a rule that lets everyone reach the port, is critical. A port that the firewall only opens to some addresses (such as a database's **Remote access**), or doesn't open at all, is a note. An address of a private network (10.x, 172.16–31.x, 192.168.x) is a note.
- **Caches shared by websites**: each website's code runs as its own Linux user, but Redis without a password, and Memcached always, let any website read and change what the others keep there (WordPress options, sessions). PHP websites and app websites count; static websites, redirects and proxies to other servers don't. The fix is Redis with an access per website: see [Who can use Redis](./databases#redis-access).
- **Docker** writes its own firewall rules ahead of ufw's, so ufw doesn't block a port a container publishes. Publish the port on `127.0.0.1` (for example `127.0.0.1:8080:80`) when only a website on this server uses it.
- **Files a website serves**: the check lists the top of each website's `public` folder and asks the web server for the files that should never be public: `.env` files, `.git`, `.svn` and `.hg` folders, `.htpasswd`, database dumps (`.sql`, `.sql.gz`, `.dump`, `.sqlite`…), copies of `wp-config.php`, backup copies (`.bak`, `.old`, `.orig`, `.save`, `.swp`, names ending in `~`), `phpinfo.php` and `info.php`, and archives whose name looks like a copy of the site (with "backup", "www", "site", "wordpress" or the domain's name in it). A finding means the web server answered with the file. Nefo's Nginx configuration hides dot files, so on Nginx a `.env` file is found but not reported. Websites that are suspended, redirect elsewhere, ask for a password or are apps behind a proxy are not asked.
- **World-writable files**: the check walks the website's folder (`/var/www/<domain>`) without following symbolic links. A folder with the sticky bit, such as a shared `tmp`, is fine. Use 644 for files and 755 for folders.
- **PHP**: the check reads each PHP version's `php.ini` and `conf.d` files, and the PHP-FPM pools for `display_errors` turned on for one website.
- **WordPress** updates come from the last check on the **WordPress** page (or a website's **WordPress** tab). The security check never runs wp-cli itself. After you update a site, the next check there tells what is left.
- **The panel without HTTPS**: Nefo turns HTTPS on when it is installed. If it is off, set `"enabled": true` in the `"tls"` part of `/etc/nefo/config.json` and run `systemctl restart nefo`. A panel that only listens on 127.0.0.1 is not reported.

## Website code and other programs' ports {#bind-filter}

Any program on a Linux server may listen on a free port from 1024 up. Redis, MariaDB, PostgreSQL, Memcached and the app websites listen on such ports on 127.0.0.1. While one of them restarts, a website's code (a hacked plugin, for example) could take its port and receive what was meant for it: passwords, sessions, database queries.

Since 0.27.0, Nefo's bind filter keeps website code off those ports. It is a tiny program that the kernel runs when a process asks for a port:

- PHP-FPM (every PHP version, also one installed later), cron and at (the cron jobs of websites, and what a website's user hands to `at`) may not listen on any port.
- An app website may listen on its own port only, and a background program on the ports in its **Ports it listens on**.
- The commands Nefo runs as a website's user, such as **Run now** of a cron job, wp-cli, Composer, npm and Git deploy scripts, get the filter too.
- Root is never filtered: PHP-FPM's main process opens the pools' sockets as root, root's cron jobs may start servers, and the panel, its terminal and root's own shell work as before.
- Clients are not affected: outgoing connections (a database, Redis, an API, e-mail), DNS and ping work as before.

PHP-FPM, cron and at get a drop-in, `/etc/systemd/system/<unit>.d/nefo-bind.conf`, with a line that attaches the filter as the unit starts; app websites and background programs have that line in their own unit. When the panel starts, it attaches the filter to the units that already run, without restarting them. It looks again every hour, for example for `at` installed with apt. Cron jobs that run [every few seconds](./system#every-few-seconds) run in a slice of their own, `system-panelcron.slice`, which `panel-cron-filter.service` gives the filter once. If that slice runs without the filter, the check lists it among the units without it, and restarting the panel attaches the filter again. The filter costs nothing while no process asks for a port, and no program runs for it.

**When the filter doesn't work on this server**, the check shows a warning with the reason:

| Reason | What to do |
|---|---|
| The bind filter needs systemd 249 or newer | Nefo supports systemd 249 and newer (Ubuntu 22.04, Debian 12 and later). Upgrade the distribution |
| The bind filter needs the unified control group hierarchy (cgroup v2) | Remove `systemd.unified_cgroup_hierarchy=0` from the kernel's command line (`GRUB_CMDLINE_LINUX` in `/etc/default/grub`), run `update-grub` and reboot |
| The kernel refused the bind filter's program | An old kernel, or a container (LXC, OpenVZ, Docker) that doesn't allow BPF programs. Use a virtual machine, or ask the host |
| The bind filter needs the BPF file system at `/sys/fs/bpf`, which is not mounted | systemd mounts it when the server starts, so this is usually a container (LXC, OpenVZ, Docker) without it. Use a virtual machine, or ask the host to mount it |
| The kernel accepted the bind filter, but a test program could still listen on a port | Report it with the details the finding shows |
| The panel's test of the bind filter failed | Restart the panel with `systemctl restart nefo`. If the finding stays, report it with its details |

Without the filter everything works as before, and Nefo still refuses to give an app website or a background program the port of another one, of the panel, or of MariaDB, PostgreSQL, Redis or Memcached.

**A service without the filter** started before it got the filter (installed outside the panel, which looks for such services every hour), or the filter could not be attached. Restart it on the **Services** page.

**A background program made before 0.27.0** may still listen on any port: Nefo doesn't know which ports it needs. While it runs, the panel checks it every hour and gives it the filter with the ports it listens on then (a queue worker gets none). Or open it on the **Background programs** page, fill in **Ports it listens on** and click **Save**.

## Ports below 1024 {#unprivileged-ports}

Ports below 1024, such as 80, 443 and 25, are normally root's. When the kernel setting `net.ipv4.ip_unprivileged_port_start` is lower than 1024, any program may listen on them: while the web server or the mail server restarts, such a program could take port 80 or 443 and receive the visitors' requests, or get certificates issued for your domains. The bind filter keeps the websites' code off those ports, so the check then shows a note instead of a warning.

Some programs need a lower value, such as rootless Docker. Otherwise set it back in a terminal as root:

```sh
grep -r ip_unprivileged_port_start /etc/sysctl.conf /etc/sysctl.d/
sysctl -w net.ipv4.ip_unprivileged_port_start=1024
```

Then remove or change the line the first command found, so the setting stays after a reboot.

## Stored programs that run as another account {#db-definers}

MariaDB and MySQL run a stored procedure, function, trigger, event or view with the privileges of its definer, the account in its `DEFINER` clause. A procedure, function or view declared `SQL SECURITY INVOKER` runs as whoever calls it, and is not reported. Imports made with Nefo 0.24.1 or older kept the dump's definer, often `root@localhost`: the website's database user can call such an object and, through it, read or change every other database on the server. Since 0.25.0, imports make these objects run as the database's import account, `nefo-import-<database>`, which may only use its own database.

The check lists, for each database, the objects whose definer is neither the database's user nor its import account. Click the finding's button to open the list on the **Databases** page, then click **Change N objects**. Nefo:

1. saves the original statements in `/var/backups/panel/db-server/definers-<date>.sql`, readable by root only;
2. makes each object run as `nefo-import-<database>@localhost`, a locked account that may only use that database, and keeps the rest as it was: the body, the SQL mode, the character set, and an event's schedule and status. On MySQL, a procedure, function or trigger is dropped and created again; if the server refuses the new one, the original is created again;
3. runs the security check again.

An object that uses another database stops working afterwards, as it would after importing its dump again. Give it what it needs in its own database instead.

Nefo leaves two cases to you. The list marks them **By hand**:

- **Triggers that share their table, time and event**, such as two `AFTER INSERT` triggers of one table: creating one again would change the order in which they run.
- **A function not declared `DETERMINISTIC`, `NO SQL` or `READS SQL DATA` while the binary log is on** (MySQL keeps one by default): the server would refuse to create it again.

To change them yourself, open a terminal as root and start the client on the database: `mariadb shop`, or `mysql shop` with MySQL. Show each statement with `SHOW CREATE TRIGGER t_first;` (or `SHOW CREATE FUNCTION lucky;`), then drop the objects and create them again, in their order, with the database's user as definer:

```sql
DROP TRIGGER t_second;
DROP TRIGGER t_first;
CREATE DEFINER=`shop`@`localhost` TRIGGER t_first AFTER INSERT ON items FOR EACH ROW INSERT INTO log (msg) VALUES ('first');
CREATE DEFINER=`shop`@`localhost` TRIGGER t_second AFTER INSERT ON items FOR EACH ROW FOLLOWS t_first INSERT INTO log (msg) VALUES ('second');
```

For such a function, add `DETERMINISTIC` or `READS SQL DATA` if that is true of it. Otherwise allow it only while you create it again:

```sql
SET GLOBAL log_bin_trust_function_creators = 1;
DROP FUNCTION lucky;
CREATE DEFINER=`shop`@`localhost` FUNCTION lucky() RETURNS INT NOT DETERMINISTIC CONTAINS SQL RETURN FLOOR(RAND() * 100);
SET GLOBAL log_bin_trust_function_creators = 0;
```

## How long does it take? {#limits}

The check reads the panel's own data and a few files, and asks only this server's own web server (127.0.0.1) for files that exist in a website's folder. Each check has a limit, so a run stays short on a server with many websites:

| Limit | Value |
|---|---|
| A run you start | 25 seconds at most. Checks not done by then are listed as stopped at their limit, and the result says it is partial |
| Each program the check asks (fail2ban, Docker, apt…) | 5 seconds at most; a program that doesn't answer in time is left out |
| Files and folders walked in one website's folder | 20,000 (100,000 for all websites together) |
| Entries read in one website's `public` folder | 5,000 |
| Requests to this server's web server | 200 in all, 4 at a time, 3 seconds each at most |

## Accept a finding

Some findings are fine on your server: SSH on port 22 behind fail2ban, or a database port you opened to one address on purpose. Click **Accept** on such a finding. It moves to the **Accepted** tab and no longer counts.

An accepted finding comes back when its facts change, for example when another account gets user ID 0, or a database starts listening on another address. It also comes back if it was fixed and then appears again. To bring it back yourself, open the **Accepted** tab and click **Show again**. Accepting and showing again are written to the activity log.

## Daily check and alerts

With **Run every day** on (the default), the panel runs the check once a day in the background, during its hourly maintenance, but never in the first 10 minutes after the panel starts. The dashboard then always shows a recent result.

Turn on **Alert me when the daily check finds a new problem** (off by default) to get a message on your alert channels (**Settings** → **Alerts**) when the daily check finds a critical problem or a warning that the previous check didn't have. Notes and accepted findings are never sent. See [Alerts](./mail-alerts#alerts).

## On the dashboard

When the last check found critical problems or warnings, **Needs attention** on the dashboard and the bell show "Security check: 3 problems to fix" with a **View** button. When no serious problem is open, the **Security risks** tile shows when the check last ran, and clicking it opens the security check.

To be told about sign-ins to SSH and the panel, see [Sign-in alerts](./mail-alerts#sign-in-alerts).
