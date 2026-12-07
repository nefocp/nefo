---
title: Restore on a new server
description: Find the backups on your S3, SFTP or Google Drive storage from a new Nefo server, restore websites that aren't there yet with their databases, move a whole server with its panel settings, and decrypt a backup copy by hand.
---

# Restore on a new server

If a server is lost, a new server with Nefo can find the backups on your remote storage (S3-compatible, SFTP or Google Drive) with **Find backups**, and restore them. A website that doesn't exist on the new server is created again from its backup, with its domain, aliases, PHP version, files and databases. This works from v0.24.0.

With a backup of the **Panel settings** next to the websites' backups, the new server also takes over the websites' settings and certificates, cron jobs, background programs, SFTP keys, firewall rules and the rest, in one task: see [Move a whole server](#move-a-whole-server).

This page covers finding the backups, moving a whole server, what a restore creates and what it doesn't, other kinds of backups, and decrypting a copy by hand. For backups in general, see [Backups](./backups).

## What you need

- the access details of the storage: the bucket and its keys, the SFTP account, or a Google OAuth client of the same Google Cloud project;
- the passphrase, if the copies are encrypted;
- a server with Nefo, a web server, the PHP versions your websites use, and MariaDB or MySQL (see [First steps](./first-steps#set-up-the-server)).

## How do I restore a website on a new server? {#restore-on-another-server}

1. Install Nefo on the new server, then the web server, PHP and MariaDB (see [First steps](./first-steps)).
2. Go to **Backups** → **Remote storage** and set up the same storage: the same bucket and folder, SFTP server and folder, or Google Drive folder. For Google Drive, use the same Google Cloud project (see [Google Drive](./backups#google-drive)). Ticking **Encrypt backups before upload** with the old passphrase is optional: you can also enter the passphrase in step 4.
3. Select **Find backups** on the storage's row. The panel lists the backup files on the storage that are not in its backup list, and reads the start of each one (its `manifest.json`): what it backs up, when it was made, its size, the PHP version and the databases, and for a website its reverse proxy address, its app's start command and its own web server directives. It doesn't download the rest.
4. If some encrypted backups don't open with the storage's passphrase, enter the passphrase they were uploaded with and select **Read them**.
5. Select **Add to the list** for a backup, or **Add all to the list (…)**, with the number of backups the panel could read. Nothing changes on the server: the backups are now on the **Backups** list, kept only on the storage. On a storage that encrypts, a backup that isn't encrypted is marked **Not encrypted**, and adding it asks you to confirm (see [Backups found on a storage](#found-backups)).
6. Restore each one with **Restore**, as in [Restore a backup](./backups#restore-a-backup). **Restore** in the found list does steps 5 and 6 in one go.

A backup that the panel can't read stays in the list with the reason, such as a wrong passphrase, a damaged file, or a manifest that names another website than the folder it's in. **Look again** reads the storage again.

Backups found on a storage have no checksum recorded in the list, and never get one: each restore reads the whole archive once before it changes anything, so a damaged file is refused. The panel can't tell who made them, so it restores them with fewer rights than its own backups: see [Backups found on a storage](#found-backups).

## Move a whole server

A website's backup brings back the website, its files and its databases. A backup of the **Panel settings** (see [Panel settings](./backups#panel-settings)) brings back what the panel set up around them: the software, the websites' settings and certificates, SFTP keys, Git deploy, cron jobs, background programs, firewall rules, alerts, storages and backup schedules. With both on the same storage, a new server takes over from the old one in one task, from v0.27.0.

### On the old server

1. Set up a remote storage, with **Encrypt backups before upload** (see [Remote storage](./backups#remote-storage)).
2. Add a schedule for **All websites** with **Also upload to remote storage**, and one for **Panel settings**, uploaded too (see [Automatic backups](./backups#automatic-backups)). Databases linked to a website are in its backup; add **All databases** for the ones that belong to no website.
3. Right before a planned move, select **Back up now** for **Panel settings** and the websites that changed since their last backup, with **Also upload to remote storage**.

### On the new server

1. Install Nefo (see [Install](./install)). The web server, PHP and the other software can come from the backup.
2. Go to **Backups** → **Remote storage** and set up the same storage, with the old passphrase if the copies are encrypted.
3. Select **Find backups** on its row. The panel settings backup is listed under the old server's host name, with **The panel settings of that server: restore them to move that server here.** The websites' backups are listed too; you don't need to add them.
4. Select **Restore** on the panel settings backup. The dialog **Move (old server) to this server** reads it and lists what it would set up here, group by group, in the order the restore applies them.
5. Check the ticks (see [What the dialog lists](#what-the-dialog-lists)). Items marked **Check this** run commands, change the firewall or decide where data and alerts go: read them before you tick them.
6. Type the old server's host name and select **Move here**.

The move runs as one task, with its progress in the log. It installs the ticked software first, then restores each ticked website from its newest backup on the storage, then applies the websites' settings, the cron jobs, the background programs, the firewall, the panel's services and the schedules. An item that fails is written in the log and the others go on; the last line says how many items were applied and which failed. Installing software and restoring large websites takes as long as doing it by hand.

Restoring the panel settings backup again later is safe: what was applied shows **Already here**, and you can tick what you left out the first time.

The administrator account isn't in the backup: the new server keeps its own administrator, password, two-factor key, API keys, port and entrance.

### What the dialog lists

Each item has a status. Only items with **New** can be ticked:

| Status | Meaning |
|---|---|
| **New** | Not on this server yet. Ticked in advance, except the items marked **Check this** in a backup found on a storage, and the settings of a website that exists here |
| **Already here** | This server has it, so the move skips it |
| **Website not here** | It belongs to a website that isn't on this server and isn't restored by this move |
| **No backup found** | There is no backup of the website on the storage. Select **Find backups** on the storage, then open the dialog again |
| **Refused** | The move never applies it; the line below says why |
| **By hand** | The panel can't set it up from the backup; the line below says what to do |
| **Not available here** | This server can't have it, such as software its system doesn't offer |

What each group does on the new server:

| Group | What the move does |
|---|---|
| **Software** | Installs the web server, PHP versions, databases, Redis, Node.js versions and Docker as on the **Software** page. A server with another web server keeps it, and its websites are set up for that web server |
| **Websites** | Restores each website from its newest backup on the storage that holds the panel settings backup, as described in [Restoring a website that doesn't exist here](#restoring-a-website-that-doesn-t-exist-here). A website that exists here is skipped. The website of a Docker app is **By hand**: install the app from the App store, then restore its app backup |
| **Certificates** | Installs each certificate with its private key, before the settings that need it (the redirect to HTTPS and HSTS). This server renews a Let's Encrypt certificate from 30 days before it expires, once the website's DNS points here. An expired certificate is **Refused** |
| **Website settings** | PHP limits, the PHP slow log and time limit, password protection, redirects, HTTPS, page cache, protection, blocked addresses, and the domain expiry check when it left the website out. For a website that exists here, they start unticked, so its current settings stay unless you tick them |
| **SFTP accounts** | Turns SFTP on with the same keys, so the same private keys sign in. Passwords aren't moved: an account that signed in with a password only is **Refused**, set a new password on the website's **SFTP** tab |
| **Git deploy** | The same repository, branch, folder, script and webhook secret, so the repository's webhook keeps working. The deploy key is new: the log shows it, add it to the repository |
| **Uptime monitoring** | As on the old server |
| **Redis accesses** | The same user name, password and database, so the website's configuration keeps working. When that isn't possible here, a new access with a new password, and a warning in the log. Redis must be installed |
| **Cron jobs** | As the website's user, or as root. Jobs that exist here with the same schedule and command are skipped |
| **Background programs** | Started as the website's user, with the same command, folder and environment |
| **Firewall** | Adds the rules the panel can add (allow or deny a port, from anywhere or from one address) to ufw. **Turn the firewall on** keeps SSH, the panel and the websites' ports open. The rules of the old panel's port aren't in the backup: this server opens its own. If this server has no ufw (Debian has none by default), **Install ufw** comes first: it stays off until the firewall is turned on. Port forwards are checked on this server as the **Firewall & SSH** page checks them, before they are added: one it refuses fails, with the reason in the log. |
| **Security** | Installs fail2ban, then the website jails with the addresses they never ban. Country blocking is first checked by this server's lock-out guard, with your address and the open sessions, and refused if it would cut you off. The schedule of the scan of every website |
| **Alerts** | The alert channels, with their addresses and tokens, the alerts that are on, and the daily report |
| **Remote storage** | The storages, saved only after their connection test passes. An SFTP server must show the host key the old server trusted |
| **DNS** | The DNS provider accounts, with their credentials. Each one is checked with its provider before it is saved, as when you add it in **Settings** → **DNS providers**. An account with the same credentials here is **Already here** |
| **Mail** | The mail relay |
| **Other settings** | How long the monitoring history and deleted databases are kept, when the old server didn't keep the default. A server that made its own choice keeps it unless you tick the item |
| **Docker** | The Docker networks made on the **Networks** tab, with their subnet, gateway and **Internal** setting, and the private registries with their credentials. Docker must be installed, by this move or before. A network made with settings the panel doesn't set is **By hand**, one whose subnet overlaps a network here is **Refused**. Containers, Compose projects, images and volumes aren't moved: see [Docker](./docker#moving-to-a-new-server) |
| **Automatic backups** | The schedules, with their hours, number of backups to keep, files to leave out and skipped targets |

### What the move never does

- A firewall rule that denies SSH, the panel's port or a range of ports is **Refused**: a move never locks you out. Rules in a form the panel doesn't add (application profiles, limits, outgoing rules) are **By hand**.
- A cron job of a Linux user that is neither root nor a website's user is **Refused**.
- It doesn't overwrite what this server has: a website, cron job, program, rule or schedule that exists here is skipped, and the settings of a website that exists here are applied only if you tick them.
- It applies only what the dialog showed. Each item carries a checksum of what it does; the move reads the backup again and skips an item whose content changed since the dialog showed it, with "the backup says something else now" in the log.

### A panel settings backup found on a storage {#found-panel-backup}

Anyone who can write to the storage could put a panel settings backup there, or change one. A backup that **Find backups** found has no checksum recorded, so the panel can't tell who made it (see [Backups found on a storage](#found-backups)). The dialog then warns about it, and every item marked **Check this** starts unticked and shows exactly what it would set up:

- root cron jobs, with their schedule and command;
- cron jobs and background programs of a website that exists here already;
- background programs, with their command, folder and environment;
- Git deploy scripts;
- each firewall rule, and turning the firewall on;
- the alert channels, the remote storages and the mail relay, which decide where alerts, backups and the server's mail go;
- a website's own web server directives and a reverse proxy to an address on this server, from the website's backup, as **Own web server directives of (site)** and **Reverse proxy of (site) to this server**. Without the tick, the website is restored without its directives, and a website whose proxy isn't approved isn't created.

Tick only what you recognise. The websites themselves are restored with the rules of [Backups found on a storage](#found-backups): their files never bring symbolic links, and their databases must be their own.

## Backups found on a storage {#found-backups}

Anyone who can write to the storage can put a file there, or replace one: the storage account's other users, the provider, or someone who got its keys. So the panel restores a backup it found on a storage (and that you added to the list) with fewer rights than the backups it made itself, which have a checksum recorded since they were made:

- **Databases.** Only the databases the backup's manifest lists are restored. A website backup restores only the website's own databases and ones that don't exist on this server yet: a dump of a database that belongs to another website, or to no website, stops the restore before anything changes, with the database's name and owner in the log. If the backup's copy should replace it, delete that database on the **Databases** page first. A database backup restores only its own database.
- **The website's own web server directives** (custom Nginx, Apache or OpenLiteSpeed directives, from the website's web server settings) go into the web server's configuration as they are: they can run a program as root (an Apache `CustomLog` to a program) or read another website's files (an Nginx `alias`). The restore dialog shows them, and they are used only if you tick **Use these directives**. Otherwise the website is created without them, and the log shows them so you can add the ones you need.
- **Reverse proxy websites** that forward to a link-local address or a cloud metadata address aren't created: create such a website by hand, then restore. One that forwards to this server itself (`localhost` or one of its addresses), such as a proxy in front of an app that runs here, is created only if you tick **Recreate this proxy to an address on this server** in the restore dialog, which approves that very address. Without the tick, the restore stops before anything changes and says why.
- **Folders.** Files owned by root get the folder's owner, setuid and setgid bits are dropped, and symbolic links that point out of the folder are left out; the log lists them.
- **Apps.** Only the app's data comes back, as for every app backup: see [App backups](./backups#app-backups).
- **Encryption.** A file whose name ends in `.enc` must be encrypted: a plain archive under that name is refused, since the panel never uploads one. On a storage that encrypts, a backup that isn't encrypted is marked **Not encrypted** in **Find backups**: it was uploaded before encryption was turned on, or by someone else. Adding it asks you to confirm.

For a backup found on a storage, the restore dialog shows what its manifest sets up before you confirm: its databases and, for a website that doesn't exist here, its aliases, reverse proxy address, start command, runtime, port and rewrite rules. If the copy is encrypted with another passphrase than the storage's, enter it and select **Read the backup** first.

## Restoring a website that doesn't exist here

When the website of a backup doesn't exist on this server, the restore dialog says so, and the restore creates it:

- with the same domain and aliases. If an alias is taken by another website, the website is created without its aliases;
- with the same PHP version, or the newest one installed here, with a warning in the log;
- marked as WordPress (or the other application) with its rewrite rules and its own web server directives, when the backup has them. For a backup found on a storage, the directives are used only if you approve them in the restore dialog (see [Backups found on a storage](#found-backups));
- with its files, owned by the new website's user;
- with its databases and their users. Backups made by v0.24.0 and later keep each database user's password, so the website's own configuration (`wp-config.php` and the like) keeps working. With an older backup, the user gets a new password: WordPress gets it in `wp-config.php` automatically; for other software, copy it from **Databases**.

Not in a website's backup, so not created again: the SSL certificate (get a new one on the website's **SSL / HTTPS** tab once its DNS points to the new server), cron jobs, SFTP accounts, background programs, the redirect of the whole website and the website's other settings (backups made by Nefo 0.28 or later bring back its password-protected folders and redirect rules). A backup of the **Panel settings** has them: see [Move a whole server](#move-a-whole-server).

Backups made by Nefo 0.24.1 or later record each website's type: an app website (Node.js, Python, Java) is created again with its runtime, start command, port and memory limit, and a reverse proxy website with its address and options. Install the app's runtime on the **Software** page first; the restore stops and says so if it's missing. Backups made by older versions record only the PHP version, and such a website is created again as a static website: create it first with the same domain and type (see [Websites](./websites#create-a-website)), then restore, and the restore only replaces its files and databases.

A restore never replaces a website without the confirmation: you type its domain in the dialog, whether it exists or not. Restoring over a website that exists replaces its files and databases, as always.

::: tip
A website backup holds the passwords of its databases' users, next to the files and the dumps. Treat backups as sensitive as the website itself. Encrypting the remote copies keeps them unreadable on the storage.
:::

## Other kinds of backups

| Kind | On a new server |
|---|---|
| **Database** | Created again if missing, with its user's password from the backup when the backup has it |
| **Folder** | Created again if missing |
| **App** | Install the app from the App store first (its images are downloaded again), then restore |
| **Panel settings** | Lists what it would set up here and applies what you tick: see [Move a whole server](#move-a-whole-server) |

## Decrypt a copy by hand

You can also download a backup file from the storage yourself: from the S3 console, with an SFTP client, or from Google Drive in a browser. An encrypted copy (`.tar.gz.enc`) needs only its passphrase. Decrypt it with the `nefo` program, on any Linux server where it is installed:

```sh
nefo decrypt-backup example.com_20261126-030000.tar.gz.enc
```

It asks for the passphrase and writes `example.com_20261126-030000.tar.gz` next to it. See [Command line](./cli#nefo-decrypt-backup).

The archive has the website's files under `files/` and the database dumps under `databases/`. Unpack it with `tar xzf`.

## Format of encrypted copies

For reference, and to decrypt a copy without Nefo. All numbers are big-endian.

| Offset | Size | Content |
|---|---|---|
| 0 | 7 | `NEFOENC` (ASCII) |
| 7 | 1 | Format version: 1 |
| 8 | 1 | Key derivation: 1 = scrypt |
| 9 | 1 | scrypt cost, log2(N): 16 |
| 10 | 1 | scrypt r: 8 |
| 11 | 1 | scrypt p: 1 |
| 12 | 1 | Cipher: 1 = AES-256-GCM |
| 13 | 1 | log2(chunk size): 16, for 64 KiB |
| 14 | 2 | Zero |
| 16 | 32 | Salt, random for each file |
| 48 | 12 | Key check |
| 60 | 4 | CRC-32 (IEEE) of bytes 0 to 59 |

- scrypt(passphrase, salt, N, r, p) gives 44 bytes. Bytes 0–31 are the AES-256 key; bytes 32–43 must equal the key check, or the passphrase is wrong.
- After the 64-byte header come the chunks. The archive is cut into pieces of the chunk size. The last piece is shorter, possibly empty, so there are always size ÷ chunk + 1 pieces (rounded down, plus one).
- Each piece is sealed with AES-256-GCM, with the 64-byte header as additional data, and the nonce: the piece's number from 0 (8 bytes), 3 zero bytes, then `01` for the last piece and `00` for the others. It is stored as the ciphertext followed by the 16-byte tag.
- The file's size is 64 + size + 16 × (size ÷ 65536 + 1).
