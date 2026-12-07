---
title: Changelog
description: What changed in each Nefo release, newest first, and what to know before you update.
---

# Changelog

Every Nefo release, newest first, with what is new, what changed and what was fixed, and what to know before you update. Each one links to its page on GitHub, which has the programs for amd64 and arm64, the installer, the checksums and their signature. To update, see [Update](./docs/update).

::: warning Going back after an update
v0.21.0, v0.22.0, v0.23.0, v0.24.0, v0.25.0, v0.26.0, v0.27.0 and v0.28.0 each change the format of the panel's database the first time they start. After that, an older version refuses to start with that data. If you may want to go back, copy `/var/lib/nefo` before you update, as [Update](./docs/update#if-an-update-fails) shows.
:::

## v0.28.0

7 December 2026 · [Release on GitHub](https://github.com/nefocp/nefo/releases/tag/v0.28.0)

Password-protected folders and redirect rules for each website, Docker networks, volumes and private registries, and cron jobs that run every few seconds. The file that holds the cron jobs is now readable by root only. Read **Before you update** first.

**New**

- **Password-protected folders:** protect up to 20 folders of a website, such as `/wp-admin/`, or `/` for the whole website, each with up to 20 users, on Nginx, Apache and OpenLiteSpeed and on every kind of website, app and reverse proxy websites included. Up to 5 addresses in a folder can stay open: for `/wp-admin/`, the panel offers to leave WordPress' `admin-ajax.php` open. The password is asked before the page cache, PHP, the app or the upstream answer. See [Password-protected folders](./docs/websites#password-protected-folders).
- **Redirect rules:** up to 100 rules for each website send an address, or an address and everything under it, to a full address or to a path of the website, with a 301, 302, 307 or 308, on all of the website's domains or on one of them, with or without the query string. The web server answers them itself, before PHP, the app or the upstream, and before a folder's password. Rules that would loop, and rules for Let's Encrypt validation or the Git webhook, are refused. See [Redirect rules](./docs/websites#redirect-rules).
- Folders and rules go along when you clone a website (a rule that sent visitors to the old website's domain then sends them to the copy's), in the website's own backups from this version on, and in the **Panel settings** backup.
- **Docker networks:** create bridge networks, with your own subnet and gateway if you like, or internal ones whose containers can't reach the internet. Connect a container to a network, with an alias, while it runs, disconnect it, and delete a network that no container uses. The **Containers** tab shows each container's networks. See [Networks](./docs/docker#networks).
- **Docker volumes:** create and delete volumes, see the containers that use them, measure their sizes when you ask (at the lowest priority), and remove the unused volumes you tick, in a task. The volumes of the panel's Compose projects and apps are never in that list. See [Volumes](./docs/docker#volumes).
- **Private Docker registries:** save and test the credentials of up to 20 registries, such as `ghcr.io`, GitLab's registry, your own registry or your Docker Hub account. The panel uses them whenever it pulls an image of that registry: **Pull image**, **Run a container**, Compose projects and the **App store**. For each command, it writes them into a temporary folder that only root can read and deletes it afterwards: never into `/root/.docker/config.json`, onto a command line or into a log. See [Private registries](./docs/docker#private-registries).
- **Move a whole server** also brings the Docker networks you created and the private registries with their credentials. See [Move a whole server](./docs/restore-new-server#move-a-whole-server).
- **Cron jobs every few seconds:** a job can run every 5, 10, 15, 20 or 30 seconds, from a systemd timer of its own. Two runs never overlap. The job runs as its user and writes to the same log as the other jobs, and a website's job gets the bind filter too. Between two runs, nothing runs for it. See [Every few seconds](./docs/system#every-few-seconds).

**Security**

- `/etc/cron.d/panel` is now readable by root only. Until now, a website's user could read the command of every cron job, with any token or password written in it. At its first start, the panel changes the file's mode without rewriting it.
- **Security check:** the bind filter check also looks at the cron jobs that run every few seconds. There are still 28 checks. See [Website code and other programs' ports](./docs/security-check#bind-filter).

**Changed**

- The website password of the **Block access** tab is now the folder `/` in **Password protection**, with the same user and password.
- New passwords of protected folders, and the password that some App store apps get in front of them (such as Stirling-PDF), are hashed with bcrypt at cost 5, as `htpasswd -B` does, instead of 10. On Nginx and Apache, a request to a protected folder took about 2 ms in our tests, instead of about 45 ms.
- `PUT /api/sites/{id}/access` leaves the website's password alone when the request has no `auth_user`. Until now, a request without it, such as `{}`, removed the password. Send `"auth_user": ""` to remove it, or use `/api/sites/{id}/protect`.
- Restoring a website's backup made by this version or later brings back its password-protected folders and redirect rules. Restoring into a website that exists leaves its own folders and rules as they are.
- On phones, the **Cron jobs** page shows a card for each job instead of a table that scrolls sideways.

**Before you update**

- v0.28.0 changes the format of the panel's database (see the warning above).
- Each website's password becomes its folder `/`, with the same user and password. The update doesn't change the web server's files.
- A password set before this version keeps its old, slower hash: on Nginx and Apache, each request to its folder costs about 45 ms of CPU. Set it again, even to the same password, to make it faster.
- Scripts that remove a website's password with `PUT /api/sites/{id}/access` must now send `"auth_user": ""`.
- At the first start, `/etc/cron.d/panel` becomes readable by root only: a script of yours that reads it as another user can no longer do so.

## v0.27.0

7 December 2026 · [Release on GitHub](https://github.com/nefocp/nefo/releases/tag/v0.27.0)

DNS records at eight more providers, a whole server moved in one task, WordPress sign-in from the panel, country blocking and port forwarding for the whole server, fail2ban jails for the websites, deleted databases kept for a week, a disk usage page and up to 90 days of monitoring history. Website code can no longer listen on other programs' ports, and apps and upstreams now receive only the visitor's own address. Read **Before you update** first.

**New**

- **DNS at nine providers:** Cloudflare, DigitalOcean, Hetzner, Vultr, Akamai (Linode), Amazon Route 53, Porkbun, Namecheap and Gandi, with up to 20 accounts in **Settings** → **DNS providers**. The **DNS** page lists the zones of every account, and **Point DNS here…**, **Set up email** and wildcard certificates work through any of them. The proxy switch, the cache purge and Email Routing stay Cloudflare's. The panel calls a provider only when you use it, and shows only the last characters of the credentials. See [DNS](./docs/dns).
- **Move a whole server:** a new kind of backup, **Panel settings**, holds what the panel set up around the websites: the software, the websites' settings and certificates, SFTP keys, Git deploy, cron jobs, background programs, firewall rules and port forwards, the website jails, country blocking, alerts, storages, the backup and malware scan schedules, and DNS accounts. On a new server, it lists each item, then installs the software, restores the websites from their backups on the same storage and applies what you ticked, in one task. Country blocking and port forwards are checked again on the new server first, as the **Firewall & SSH** page checks them. It never holds the administrator account, the API keys or the panel's own configuration. See [Move a whole server](./docs/restore-new-server#move-a-whole-server).
- **Backup schedules:** every 1 to 12 hours; one schedule for all websites, all databases or all apps, with the ones to skip; and files to leave out of a website's backup, written like `.gitignore` lines. Scheduled backups run at a lower CPU and disk priority. See [Backups](./docs/backups).
- **Deleted databases are kept for 7 days:** deleting a MariaDB, MySQL or PostgreSQL database first saves a compressed copy, and **Deleted databases** restores it with its user, its password and its website. Keep the copies 1 to 90 days. Deleting a website together with its databases keeps them the same way. See [Deleted databases](./docs/databases#deleted-databases).
- **Table maintenance:** check, repair, optimize and analyze the tables of a MariaDB or MySQL database, and convert MyISAM and Aria tables to InnoDB. Vacuum a PostgreSQL database. See [Check and repair tables](./docs/databases#tables-and-repair) and [Vacuum a PostgreSQL database](./docs/postgresql#vacuum).
- **PHP slow log and time limit for each website:** PHP-FPM writes down the requests that run longer than the seconds you choose, with the code they were running, and can stop requests that run too long. The website's **Logs** tab shows the slow log. See [Slow requests](./docs/websites#php-slow-log).
- **Disk usage:** **System** → **Disk usage** scans the disk at the lowest priority and shows what takes the space, folder by folder, with the biggest files, and opens a folder in **Files**. Other tasks keep running while it scans. See [Disk usage](./docs/os#disk-usage).
- **File manager:** copy and move files and folders (when a name exists: skip, replace with the old one going to the trash, or keep both), folder sizes, change the owner, fix a website's ownership and permissions, and a preview of images, video and audio. See [Files](./docs/files).
- **Monitoring:** disk I/O and swap charts, the history kept for 7, 30 or 90 days, and charts of up to 90 days. Older points are averaged, so 90 days take about 2 MB. See [How long the history is kept](./docs/system#history-retention).
- **Alerts:** CPU and memory alerts name the 5 processes that use the most. A warning before a website's domain expires, looked up at the registries (off by default). A daily report of the last 24 hours, at the hour and through the channels you choose (off by default). See [Domain expiry alerts](./docs/mail-alerts#domain-expiry) and [Daily report](./docs/mail-alerts#daily-report).
- **WordPress:** **WP Admin** opens a site's dashboard already signed in, without its password, with a code that works once within a minute (from a panel session only, never with an API key). **Check files** compares the core and the plugins with WordPress.org's checksums, and reinstalls the core of the same version after a backup. Install, update, turn on and off, and delete plugins and themes, or upload a zip. A switch asks search engines not to index a site. See [WordPress](./docs/wordpress).
- **Website jails in fail2ban:** ban for a while the addresses that try many WordPress passwords (`wp-login.php`, and `xmlrpc.php` unless you leave it out), ask for files only attackers look for, or fail a website's password again and again, on Nginx, Apache and OpenLiteSpeed. The addresses in **Never block** and Cloudflare's addresses are never banned. See [Website jails](./docs/security#website-jails).
- **Country blocking for the whole server:** drop new connections from the countries you choose, or allow only those, on all ports or on SSH, the panel and the websites. The panel refuses settings that would cut off your own address or a session that is open now. The rules live in the kernel (nftables), and no program keeps running for them. See [Country blocking for the whole server](./docs/security#server-country-blocking).
- **Port forwarding:** pass a port of this server on to another of its ports, or to a port of another host, through ufw. See [Port forwarding](./docs/security#port-forwarding).
- **Scheduled malware scan of every website:** daily or weekly, one website at a time and only while the server isn't busy, with an alert when it finds something new. It never moves files to quarantine by itself. See [Scheduled scan of every website](./docs/security#scheduled-malware-scan).

**Security**

- **What apps and upstreams receive:** Nginx and Apache now send a reverse proxy website's upstream, an app website and a Docker app only the visitor's own address, in `X-Forwarded-For` and `X-Real-IP`, and remove the forwarding headers a visitor writes into a request (`Forwarded`, `True-Client-IP`, `X-Client-IP` and others). A visitor can no longer pose as another address to get round an app's sign-in limit or its address rules. OpenLiteSpeed removes them too, with the limits the docs list. See [What the app or upstream receives](./docs/websites#what-the-app-or-upstream-receives).
- **CF-Connecting-IP** is removed from requests when **Visitors come through Cloudflare's proxy** is off, so a visitor can't set it for an app that reads it.
- **Ports a website can't take:** website code (PHP-FPM, cron jobs, `at` jobs, app websites, background programs, and the commands the panel runs as a website's user) may now listen only on its own ports. While Redis, a database or another website's app restarts, a hacked plugin can no longer take its port and receive what was meant for it. This uses a small kernel program (BPF), needs systemd 249 or newer (Ubuntu 22.04, Debian 12 and later), and no program keeps running for it. The security check says when it can't work on a server. See [Website code and other programs' ports](./docs/security-check#bind-filter).
- **Background programs** have a **Ports it listens on** field. App websites and background programs can no longer use the ports of MariaDB, MySQL, PostgreSQL, Redis and Memcached.
- **Docker apps:** a Compose file can no longer join another container's namespaces or a host network.
- **Security check:** four more checks, 28 in all: the bind filter, ports below 1024 that any program may take (`net.ipv4.ip_unprivileged_port_start`), country blocking that is on but not loaded, and port forwards to a database, a cache or a similar service. See [What the security check looks at](./docs/security-check#what-is-checked).

**Changed**

- `DELETE /api/databases/{id}` and `DELETE /api/postgres/databases/{id}` now answer `202` with a task that keeps a copy first. Add `"skip_copy": true` to delete at once, without a copy (`200`). Deleting a website with its databases answers `202` with a task too.
- **Settings** → **Cloudflare** is now **Settings** → **DNS providers**, and the Cloudflare token you saved is its first account.
- **Needs attention** on the dashboard shows the disk from 85% full (a warning, critical from 90%), and leads to **System** → **Disk usage**.
- A click on an image, video or audio file in **Files** opens a preview instead of the editor.
- The CPU history is now the average of each minute, not one reading a minute: the charts are smoother, and short peaks look lower than before.
- Nginx and Apache set `X-Forwarded-For` to the visitor's address alone, instead of adding it to the list the request came with. If this server sits behind another proxy or a load balancer (other than Cloudflare with the setting on), apps see that proxy's address.
- Vaultwarden installed from this version reads the visitor's address from `X-Forwarded-For`, so it logs the right address on OpenLiteSpeed too. Gotify installed from this version trusts the web server's forwarding headers. Installs made before keep their setting until the app's next update.
- While a certificate is validated through DNS, other website operations no longer wait for it.
- Scheduled backups for all websites, databases or apps start a few minutes after the hour, spread over :05 to :25.
- Installing fail2ban installs nftables too: the website jails' bans and country blocking use it.

**Fixed**

- On Nginx, a website with a name longer than 46 characters, `www.` included, couldn't be created: the configuration test failed. The panel's Nginx settings now leave room for any domain name.
- Deleting a website removed the logs of other websites whose name begins with its own, such as `example.com.br` for `example.com`.
- A MariaDB or MySQL password with `#` in it broke the panel's own connection as that user, for example during an upgrade.
- Repairing a crashed table could be skipped without an error, and converting tables to InnoDB skipped crashed tables without saying so.
- Right after a task ended, starting another one could be refused as busy for a moment.
- On a server without the `iptables` command, such as Debian 12 without ufw, fail2ban's bans failed without a word: its default ban action needs that command. The panel now has fail2ban ban through nftables there.

**Before you update**

- v0.27.0 changes the format of the panel's database (see the warning above).
- Your Cloudflare token becomes the first account in **Settings** → **DNS providers**. There is nothing to do.
- Scripts that delete databases through the API get `202` and a task now, and the delete is refused when the disk has no room for the copy. Add `"skip_copy": true` to delete at once, as before.
- At its first start, v0.27.0 rewrites the websites' web server configuration for the forwarding headers, and reloads the web server once. On Nginx, `/etc/nginx/conf.d/panel.conf` gets `server_names_hash_bucket_size 512;`, unless your own `nginx.conf`, `conf.d` or `sites-enabled` files set it.
- An app behind Cloudflare that reads `CF-Connecting-IP`, such as Umami, sees visitors' addresses only with **Visitors come through Cloudflare's proxy** on.
- A website's cron jobs, and what a website's user hands to `at`, can no longer listen on a port. A job that starts a server, such as `@reboot node server.js`, fails after the update: run that program as a **Background program** with its ports, or as an app website.
- At its first start, v0.27.0 gives PHP-FPM, cron and at the bind filter (a drop-in, `/etc/systemd/system/<unit>.d/nefo-bind.conf`) and attaches it to the running services without restarting them. A background program made before v0.27.0 may still listen on any port until the panel has seen it run and learned its ports, or until you fill in **Ports it listens on** and save.

## v0.26.0

6 December 2026 · [Release on GitHub](https://github.com/nefocp/nefo/releases/tag/v0.26.0)

phpMyAdmin and Adminer on their own port, a Redis access for each website, and the second part of the security review: a website's user can no longer take a port that the panel or the web server lets go of, or reach other websites through a shared Redis. Read **Before you update** first.

**New**

- **phpMyAdmin and Adminer on their own port:** they now open on the database tools' port (the panel's port + 1, or another free port), under `/dbtools/`, and never at the panel's own address, so a page they show can't act as the panel. The panel opens them with a one-time ticket tied to your session, and signing out closes them. ufw lets into that port whoever it lets into the panel's port, and **Settings** shows it. Old bookmarks lead to **Databases**. See [The database tools' port](./docs/databases#tools-port).
- **A Redis access for each website:** **Secure Redis…** gives Redis a password and refuses its admin commands. **Give a website its own access** then creates a Redis user that reaches only its own keys, in its own database, with the lines to paste into `wp-config.php`. Redis installed from now on is secured from the start. See [Who can use Redis](./docs/databases#redis-access).
- **Security check: stored programs that run as another account.** Procedures, functions, triggers, events and views imported before v0.25.0 can still run as `root` and reach other databases. The check lists them, and the panel can give them to the database's own import account, one at a time, keeping the original when that fails. For those it can't change safely, the docs show how to do it by hand. See [Stored programs that run as another account](./docs/security-check#db-definers).
- **Security check:** a warning when Redis without a password, or Memcached, is shared by two or more websites that run code. The check now has 24 items.

**Security**

- **The panel's ports stay taken:** systemd now holds the panel's port and the database tools' port (units `nefo.socket` and `nefo-tools.socket`), so no other program on the server can take them while the panel restarts or updates. See [The panel's ports stay taken](./docs/security#socket-activation).
- **phpMyAdmin and Adminer's internal servers** listened on a random port of 127.0.0.1. When it was free, for example while the web server reloaded, a website's user could take it, receive the requests with the tools' secret token, or keep the web server from starting. They now listen on a Unix socket in a folder only root can use (Nginx), on 127.0.0.2 and 127.0.0.3 port 80 (Apache), or on a port below 1024 (OpenLiteSpeed), and the panel sends them nothing until it has checked that the web server itself listens there.
- **Git deploy webhooks:** the panel's listener moved from 127.0.0.1:7809 to a Unix socket, so a website's user can no longer receive other websites' webhooks (GitLab sends the secret itself), start their deploys or stop them. A webhook that arrives while the panel is stopped gets an error, and the website keeps running.
- **Redis:** the panel's Redis page reaches Redis only through its Unix socket, and never sends a password over TCP to a program that doesn't run as Redis.
- **Moodle and Drupal** created some of their runtime files (compiled PHP in Moodle's cache, Drupal's compiled templates) writable by every user on the server, so another website's user could change PHP that the site runs. The panel now adds a few lines to their `config.php` or `settings.php` so they no longer do, and corrects the files of existing sites.

**Fixed**

- Docker Compose couldn't be installed on Debian 12, so Docker apps failed there. The panel now takes the Compose plugin from Docker's own repository, limited to that one package and checked against Docker's signing key; Docker itself still comes from Debian. On Debian 13, the `docker` command was missing after installing Docker.
- The security check's header said "Not checked yet" next to the time of the last check.

**Before you update**

- v0.26.0 changes the format of the panel's database (see the warning above).
- The update from v0.25.0 is the last one that leaves the panel's port free while the panel restarts, for a few seconds, as every update did before: v0.25.0 can't hand it over. A few seconds after it starts, v0.26.0 restarts once by itself to move onto its socket units, and from then on systemd keeps the port taken.
- phpMyAdmin and Adminer need the new port open in your firewall. The panel opens it in ufw by itself. With firewalld or your provider's firewall, open it yourself: `nefo info` shows it on the **Tools:** line, and **Open in phpMyAdmin** names the port when your browser can't reach it.
- Redis that is already installed doesn't change: it stays without a password until you choose **Secure Redis…**. The WordPress websites that use it then need the new lines in `wp-config.php`. Add `define( 'WP_REDIS_GRACEFUL', true );` first, so that they keep running in the meantime.
- Nothing changes at GitHub, GitLab or Gitea: the websites' configuration points at the new webhook listener after v0.26.0 first starts.

## v0.25.0

5 December 2026 · [Release on GitHub](https://github.com/nefocp/nefo/releases/tag/v0.25.0)

The visitor's own address behind Cloudflare's proxy, and a security release. A review of the panel found ways for a website's user, an imported file, a backup or a read-only API key to reach further than they should. They are all fixed in this release: update soon, and read **Before you update** first.

**New**

- **Visitors come through Cloudflare's proxy:** a switch for each website, under **Block access**. When it is on, the web server takes the visitor's address from the `CF-Connecting-IP` header, but only on requests that come from Cloudflare's addresses. The access log, PHP, the blocked addresses, the rate limit, the traffic statistics and apps then see the visitor instead of Cloudflare. It works on Nginx and Apache. OpenLiteSpeed can only do this for the whole server, so it isn't offered there. While a website uses it, the panel refreshes Cloudflare's list of addresses once a month. See [Behind Cloudflare's proxy](./docs/websites#behind-cloudflare-s-proxy).

**Security**

- **SQL imports** (a database upload, a website import, a backup restore) ran the `mysql` client as root, so a dump could use the client's own commands: `\!` gave a root shell, and `LOAD DATA LOCAL INFILE` could read any file on the server. Both are now turned off, and the import stops with the line's number. The procedures, functions, triggers, events and views of an imported dump now belong to the database's own import account, not to the account the dump names (`root`, for example), so they can only reach their own database. And database users' permissions on names with `_` also reached other databases (in MySQL's permissions, `_` matches any character): the panel corrects them when it starts.
- **Backups found on a storage** are no longer trusted like the panel's own. Before a restore, you read what the backup will set up, and its own Nginx directives and a reverse proxy to an address on this server are used only if you tick them. A found website backup loads only its own databases, files that the archive gives to root or marks setuid are given to the website's user, and links that point out of the website are left out. A copy named `.enc` that isn't encrypted is refused, and an unencrypted copy on a storage that encrypts is listed only after you confirm. See [Backups found on a storage](./docs/backups#found-backups).
- **App backups:** a restore takes only the app's data from the archive and refuses links in place of the app's folders. The app's Compose file and secrets are checked before every start.
- **Links placed by a website's user:** the panel works as root in the websites' folders, and a symbolic link placed by a website's PHP or SFTP user could make the file lock, an app install (WooCommerce, Moodle and others), a WordPress staging push, a website import, an archive extraction or the file manager change files outside the website. They now refuse to go through a link. Nginx serves a file through a link only when the link and the file have the same owner, so a website can't serve another website's files. A named pipe (FIFO) no longer holds up a download, a backup or the malware scan.
- **OpenLiteSpeed** took a visitor's address from the `X-Forwarded-For`, `X-Real-IP` or `CF-Connecting-IP` header, which any visitor can send, so blocked addresses and country blocking could be got round. It now uses the address of the connection; the panel corrects the server's settings when it starts. And lines of a website's `.htaccess` with control characters, or with a `CacheKeyModify` other than the LiteSpeed Cache plugin's, could add settings of their own to the website's OpenLiteSpeed configuration: they are now left out.
- **Sign-in:** many attempts sent at the same time could all be checked before the first failure counted, past the limit of 5 failed attempts. Each attempt is now counted before it is checked, and the extra ones get "Too many sign-in attempts at the same time" without counting as failures. The same goes for the 2FA code and the forms that ask for your password again.
- **API keys:** a read-only key now reads only status and lists. It can no longer read logs, the activity log, tasks, processes, cron jobs, files or anything that holds a password. Creating a key asks for your password, and your 2FA code if it is on. Changing your password revokes your API keys too, unless you untick **Also revoke my API keys**, and so does `nefo reset-password` (`--keep-api-keys` keeps them). An open terminal closes when you sign out or change your password. See [API keys](./docs/api).
- **phpMyAdmin and Adminer:** a value in a database (an SVG image, for example) shown or downloaded through them could run a script at the panel's address. What they send that isn't one of their own pages or files is now sandboxed or sent as a download, and phpMyAdmin's transformation wrapper is refused except for images.
- **Updates:** a release now signs its version number too. `nefo update` and **Check for updates** refuse a release that isn't newer than the version you run (`nefo update --downgrade` when you mean it), so someone who can serve old release files can't take your panel back to a version with known bugs. See [How releases are verified](./docs/update#how-releases-are-verified).
- **SFTP storage:** when you save a storage whose server now shows another host key than the trusted one, the panel stops before it sends the password or key, and shows both fingerprints. Choose **Trust the new key and save** only if you expected the change.
- An encrypted copy whose header asks for extreme scrypt settings is refused, instead of making a restore take a lot of memory and time.

**Changed**

- When the file lock can't be put back after a change, the website shows **Not locked: the lock could not be put back** with a **Lock again** button, instead of looking locked, and the panel tries again every hour.

**Fixed**

- Installing Laravel or Drupal failed ("//vendor/composer does not exist"), because Composer ran in `/`.

**Before you update**

- v0.25.0 changes the format of the panel's database (see the warning above), and releases up to v0.24.1 don't sign their version, so `nefo update` refuses them. Going back means installing the older version by hand, with the copy of `/var/lib/nefo` you made before updating.
- When it first starts, v0.25.0 rewrites the websites' Nginx and OpenLiteSpeed configuration and corrects database permissions. Websites keep running.
- Websites restored from a backup found on a storage before this update were set up with everything the backup asked for, its own Nginx directives and proxy address included, and the panel now counts those backups as its own. If you restored a backup that you didn't make yourself, check those websites.
- An import of a dump with `mysql` client commands (lines that start with `\`, such as `\!` or `\.`) or with `LOAD DATA LOCAL INFILE` now stops with an error. Dumps made by `mysqldump`, phpMyAdmin and other panels don't have them. A procedure that reads another database stops working, because it now runs as its own database's import account.
- Scripts that read logs or files with a read-only API key need a full-access key now, and creating a key through the API needs `password` (and `code` with 2FA).

## v0.24.1

28 November 2026 · [Release on GitHub](https://github.com/nefocp/nefo/releases/tag/v0.24.1)

Website backups that bring app and reverse proxy websites back, a faster security check, and fixes for the seven languages.

**Changed**

- **A website backup records the website's type,** so restoring it on a server that doesn't have the website brings back an app website (Node.js, Python, Java) with its runtime, start command, port and memory limit, and a reverse proxy website with its address and options. Install the app's runtime on the **Software** page first. Backups made by older versions still come back as static websites. The backup of a Docker app website is refused, with the steps to follow: install the app from the App store first, then restore the app's backup. See [Restore on a new server](./docs/restore-new-server).
- **The security check runs its checks side by side,** with at most 5 seconds for each program it asks and 25 seconds for the whole check. A check that can't finish in time is marked **partial result** instead of holding up the others. See [Security check](./docs/security-check).

**Fixed**

- On a busy server, the security check could take a long time and end with a server error.
- In a container with a memory limit, the dashboard counted the page cache and the memory the kernel frees when programs need it as used, so memory looked almost full after a backup or a big download. The swap settings now show the container's memory too.
- On a server with the PHP repository, the repository's newest PHP (8.6 on Ubuntu 24.04) was taken for the distribution's own PHP version: the **Software** page mixed up where the two came from, and a web server installed afterwards got that version instead of the distribution's.
- Apps that a newer App store catalog adds had no logo outside the App store page.
- In the longer languages, the account menu cut off the list of languages (it now has two columns), the tabs of a website's panel cut off their names (they now take two lines), and the top bar could wrap onto a second line on a narrow screen.
- Some Chinese, Russian and Indonesian texts of the interface were corrected.

## v0.24.0

27 November 2026 · [Release on GitHub](https://github.com/nefocp/nefo/releases/tag/v0.24.0)

Seven interface languages, backups to Google Drive, restore on a new server, and a security check.

**New**

- **The interface in seven languages:** Chinese, Spanish, Portuguese, Russian and Indonesian next to English and Vietnamese, App store texts included. Each language is a separate file that the browser downloads only when it is used, and the interface's files are now sent gzip-compressed: the main script goes from 478 KB to 163 KB.
- **Backups to Google Drive,** with an OAuth client of your own, a sign-in with a device code, access only to the files the panel creates, and uploads that resume after a break. See [Google Drive](./docs/backups#google-drive).
- **Encrypted remote copies:** each storage (S3, SFTP, Google Drive) can encrypt the backups it receives with a passphrase: scrypt and AES-256-GCM in numbered chunks, so a cut or changed copy is refused. `nefo decrypt-backup` opens a copy by hand. See [Encrypt the copies](./docs/backups#encrypt-the-copies).
- **Restore on a new server:** **Find backups** lists the backups on a storage that this panel doesn't know, and a restore creates a website that isn't there yet, with its domain, aliases, PHP version, files and databases with their passwords. Restoring the backup of a deleted website creates it again the same way. See [Restore on a new server](./docs/restore-new-server).
- **Websites:** clone Node.js, Python and Docker app websites, and websites with PostgreSQL databases. Deleting a website can keep its databases, and makes a backup first by default. A new website type, the reverse proxy, forwards to any address, on Nginx, Apache and OpenLiteSpeed. See [Websites](./docs/websites#reverse-proxy-websites).
- **Security check:** 22 quick checks of the server (SSH, firewall, updates, databases or Redis open to the internet, Docker ports that bypass ufw, files reachable over HTTP, certificates, PHP settings…), each with a link to the fix, on demand or daily. See [Security check](./docs/security-check).
- **Sign-in alerts** for SSH sign-ins (every one, or only from a new address), bursts of failed SSH sign-ins, and panel sign-ins. See [Sign-in alerts](./docs/mail-alerts#sign-in-alerts).
- **Country blocking** per website, with DB-IP's free country data, downloaded only once a website uses it. It works on reverse proxy websites too. See [Country blocking and file lock](./docs/website-protection).
- **A file lock** per website: its code becomes read-only for its PHP and SFTP account except the folders it must write to, with an optional daily alert when PHP files change. `nefo unlock-files` gives the files back before you remove Nefo.
- **Databases:** MariaDB 11.4, 11.8 and 12.3 LTS from MariaDB's repository, and an in-place upgrade with a dump first and a way back if it fails; a switch between MariaDB and MySQL that carries the databases over; rotation of the slow query log. See [Databases](./docs/databases#mariadb-versions).
- **PostgreSQL:** versions 15 to 19 from the PostgreSQL project, remote access per database (TLS, scram-sha-256, a firewall rule per address), and a major upgrade with a dump first and a way back. The dumps that upgrades keep are listed, with a delete button. See [PostgreSQL](./docs/postgresql).
- **Email records on the DNS page:** MX, one merged SPF record and DMARC for Google Workspace, Microsoft 365, Zoho Mail, Cloudflare Email Routing or another provider, through Cloudflare. See [DNS (Cloudflare)](./docs/dns#set-up-email-records).
- **Software:** Java (OpenJDK 17, 21 and 25) for app websites, the ionCube Loader for each PHP version, and PHP 8.6, offered by itself once the PHP repository has it. See [Software](./docs/software).
- **App store:** 15 more apps, 42 in all: Grafana, ntfy, Gotify, Memos, linkding, Navidrome, Vikunja, Actual Budget, changedetection.io, Healthchecks, listmonk, Kanboard, FreshRSS, Jellyfin and Mealie. See [App store](./docs/apps).

**Changed**

- Memory figures follow a container's own memory limit (LXC), on the dashboard, in alerts, in the setup and in the App store's checks.
- The setup page's disk figures were corrected, and count apt's package lists on a server that never downloaded them.
- A newer App store catalog with apps that an older panel can't run leaves out just those apps. Apps that a newer catalog adds show their names everywhere.

**Fixed**

- PHP 8.5 could not be installed, because OPcache no longer has a package of its own.
- On Ubuntu 26.04, installing PostgreSQL (or another service) could fail while systemd re-executed itself after apt. The panel now retries `systemctl` while systemd can't be reached.
- The web firewall was offered where the distribution has no ModSecurity module for the web server (Ubuntu 22.04 with Nginx). It is now shown as not offered, with the reason.
- The empty WordPress page's text ended in the middle of a sentence.

## v0.23.0

26 November 2026 · [Release on GitHub](https://github.com/nefocp/nefo/releases/tag/v0.23.0)

API keys, website import, a setup page, and more database servers and PHP versions.

**New**

- **API keys** for your own scripts, on **Settings** → **API keys**: read-only or full access, an allow-list of addresses and an expiry date. A key is sent in an `Authorization: Bearer` header and stored only as a hash, and a wrong key counts as a failed sign-in. No key can open the terminal, Adminer, phpMyAdmin, the account or the keys themselves. A read-only key can't read passwords, files, exports or backup downloads. See [API keys](./docs/api).
- **Import websites** from a cPanel full backup (websites, databases with their users and passwords, certificates and cron jobs), or from a site archive and SQL dumps made by aaPanel or another server. Hostile archives are refused, MySQL 8 dumps are adapted for MariaDB, and a failed import removes everything it created. See [Import websites](./docs/import).
- **A setup page** at the first sign-in: choose the web server, PHP versions, database server and extras on one page, see roughly how much memory and disk they need, and install them as one task. `nefo setup` does the same on the command line, and the installer accepts the same options. Without options, the installer behaves as before. See [First steps](./docs/first-steps#set-up-the-server).
- **MySQL 8.4 LTS** as an alternative to MariaDB (one or the other per server), from Oracle's repository with its key pinned. It is offered on amd64 servers only.
- **phpMyAdmin**, reachable only through the panel's sign-in.
- **PostgreSQL** on the **Databases** page: databases, owners, import and export, and backups.
- **Memcached**, listening on the server itself only, without UDP.
- **PHP 5.6 to 7.3**, for websites moved from older servers. They install only after you confirm, and can never be the server's only PHP version.
- **End-of-life marks for PHP:** a version past the end of PHP's security support is marked on the **Software** page and on its websites. Your distribution's own PHP version is never marked, because the distribution keeps patching it. See [Software](./docs/software#end-of-life).
- **Composer** and **WP-CLI** on the **Software** page.

**Changed**

- On Ubuntu, the extra PHP versions now come from `packages.sury.org`, because `ppa:ondrej/php` no longer receives updates. A server that has the PPA switches once, when the panel starts: the PPA's source files are moved to `/var/lib/nefo/apt-backup`, nothing is installed or removed, and the installed PHP packages update from the new source after the next `apt-get update`.

**Fixed**

- A website created as suspended is now also saved as suspended.
- Folders that the panel creates for other programs no longer get the panel's own strict permissions (umask 077).
- The distribution's own PHP version is recognised on a fresh server, before apt has downloaded its package lists.
- A bare `@` (the domain itself) no longer breaks a message on the DNS page.
- A task that crashes now writes its stack trace to the panel's log.

## v0.22.0

26 November 2026 · [Release on GitHub](https://github.com/nefocp/nefo/releases/tag/v0.22.0)

Website monitoring, more alert channels and Cloudflare DNS.

**New**

- **Website monitoring:** each website is checked every 1 to 10 minutes (the status code, an optional keyword and the certificate's expiry). A website counts as down after two failed checks, and you get an alert when it goes down and when it is back. The panel shows uptime over 24 hours and 7 days, response times and recent failures. Monitoring requests are left out of the traffic statistics. See [Monitoring](./docs/websites#monitoring).
- **Alerts by Discord, Slack and webhook.** Webhooks are signed with HMAC-SHA256. Saved URLs are masked, and addresses on the server itself, link-local addresses and cloud metadata addresses are refused when an alert is sent. See [Mail and alerts](./docs/mail-alerts).
- **A DNS page for Cloudflare zones:** list, add, edit and delete records, turn the proxy on or off, purge the cache, and point a website's domain at this server with a preview first. See [DNS (Cloudflare)](./docs/dns).

## v0.21.0

26 November 2026 · [Release on GitHub](https://github.com/nefocp/nefo/releases/tag/v0.21.0)

System tools, SSH keys and more website options.

**New**

- **A System page:** operating system updates (security updates marked, install all or security updates only, automatic security updates, and a notice when a restart is needed), a swap file and swappiness, the time zone, clock synchronisation, the host name, TCP BBR and disk cleanup. The background check for updates waits 30 minutes after the panel starts, and reuses package lists refreshed in the last 6 hours. See [System](./docs/os).
- **SSH keys** on the **Firewall & SSH** page: list, add and remove. Private keys, weak keys and duplicates are refused, and the last way in can't be removed.
- **Websites:** turn HTTPS off and delete the certificate, on all three web servers; HSTS, with `includeSubDomains` as an option; a page cache per PHP website on Nginx, with a purge button; clone a PHP or static website with its files, settings and databases; push a WordPress staging copy back to the live website, after a backup.

**Fixed**

- The panel's own apt runs never overlap, and it waits for another program's apt lock instead of failing.
- In a container where `/etc/hosts` is bind-mounted, the host name is written in place. A host name that the system refuses gives a clear error.

## v0.20.2

26 November 2026 · [Release on GitHub](https://github.com/nefocp/nefo/releases/tag/v0.20.2)

**Changed**

- Nginx now compresses CSS, JavaScript, SVG and fonts. Debian and Ubuntu turn compression on for HTML only, so these files were sent uncompressed. Settings that `nginx.conf` already has are left as they are. Existing servers get the change when the updated panel starts.

**Fixed**

- Each release now carries the signed app store catalog. Before, panels looked for it once a day and logged an HTTP 404.

## v0.20.1

26 November 2026 · [Release on GitHub](https://github.com/nefocp/nefo/releases/tag/v0.20.1)

**Fixed**

- The installer failed on every supported system: it read the system's version from `/etc/os-release` in place of its own, and tried to download a release that doesn't exist. It was tested on fresh Ubuntu 24.04 and Debian 12 servers after the fix.

## v0.20.0

26 November 2026 · [Tag on GitHub](https://github.com/nefocp/nefo/releases/tag/v0.20.0)

The first public release. Its installer failed (fixed in v0.20.1), and GitHub has no release files for it, only the tag. Install a newer release.

It contained websites on Nginx, Apache or OpenLiteSpeed with PHP-FPM, Node.js and Python apps, Let's Encrypt certificates, deploys from Git and the WordPress toolkit; the app store with PHP and Docker apps; MariaDB, Redis, the file manager, the web terminal and backups to S3-compatible storage and SFTP; the firewall (ufw), fail2ban and SSH settings with lock-out guards, the web application firewall and the malware scanner; signed releases and `nefo update`; and the interface in English and Vietnamese.
