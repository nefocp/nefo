---
title: Security
description: How Nefo protects its own sign-in, and how to use the security check, the firewall, fail2ban and its website jails, SSH settings, country blocking for the whole server, port forwarding, the web application firewall, the file lock and the malware scanner.
---

# Security

Nefo runs as root, so it protects its own sign-in first: a secret address on a random port, HTTPS from the first start, two-factor authentication, sign-in limits and an activity log. It also manages the server's firewall (ufw), fail2ban, SSH settings, country blocking for the whole server and port forwarding with lock-out guards, and protects websites with fail2ban jails, a web application firewall, rate limits, blocked addresses and a malware scanner that can run on a schedule.

This page covers:

- the panel's own protection: the hidden address, HTTPS, sign-in limits, two-factor authentication, sessions and the activity log;
- the [security check](./security-check), which lists the settings that leave the server open and where to fix each one;
- the server's firewall (ufw), fail2ban with its website jails, SSH settings, country blocking for the whole server and port forwarding, on the **Firewall & SSH** page;
- website security: the web application firewall, rate limits, blocked addresses, country blocking, the file lock and the malware scanner, by hand or on a schedule.

To report a vulnerability, see the [security policy](../security-policy).

## Security check

**Security check**, in the **Security** group of the left menu, runs 28 quick checks of the server, such as SSH password sign-in, the firewall, waiting security updates, databases open to the internet, Docker ports, files a website serves by mistake and certificates. Each finding links to the page that fixes it. It runs on demand and once a day. See [Security check](./security-check).

## The panel's own protection

### Hidden entrance path

The installer picks a random port between 20000 and 49999 and a secret path of 12 lowercase letters and digits. The panel only answers under that path, for example `https://203.0.113.10:28443/k3x9p2qa7m1z/`. Every other URL on that port returns `404`, so a scanner can't tell that a panel runs there.

If you lose the address, run this on the server:

```sh
nefo info
```

It prints the URL with the server's first IP address, and also with the panel's domain once it has one (see below). If the server sits behind a separate public address, run `nefo info --host 203.0.113.10` to print the URL with it.

The port and the path are stored as `listen` and `entrance` in `/etc/nefo/config.json`. The panel has no setting to change them. To change the path by hand, set `entrance` to 8 to 32 lowercase letters and digits, then run `systemctl restart nefo`.

### The panel's ports stay taken {#socket-activation}

systemd holds the panel's port and the [database tools' port](./databases#tools-port) with two socket units, `nefo.socket` and `nefo-tools.socket`, and hands them to the panel each time it starts. While the panel restarts (an update, **Restart the panel**, `systemctl restart nefo`), the ports stay taken, so no other program on the server, such as a website's code, can listen on them and show a sign-in page of its own.

The panel writes both units from `/etc/nefo/config.json` at each start. A panel updated from 0.25.0 or older writes them at its first start and moves onto them a few seconds later by itself, without freeing its port. To stop the panel, stop the three units: `systemctl stop nefo.socket nefo-tools.socket nefo`. With `systemctl stop nefo` alone, the next connection to the port starts the panel again. To turn the units off for good, run `systemctl disable --now nefo.socket nefo-tools.socket`: the panel then listens on its ports itself, as before, and they are free for a moment each time it restarts. To turn them on again, run `systemctl enable nefo.socket nefo-tools.socket` and then `nefo sockets switch`, which moves the panel onto them without freeing its ports.

### HTTPS from the first start

The panel serves HTTPS from its first start, with TLS 1.2 or newer. It creates a self-signed certificate in `/var/lib/nefo/tls/`, so your browser warns you the first time. To get rid of the warning, get a free Let's Encrypt certificate for a domain that points to this server:

1. Install the web server from **Websites** if you haven't yet. Let's Encrypt checks the domain on port 80, and the web server answers it.
2. Point the domain's A record to the server, without a proxy or CDN.
3. Go to **Settings** → **Certificate**.
4. Enter the **Domain of the panel**, for example `panel.example.com`, and select **Get certificate**.
5. Open the panel at `https://panel.example.com:28443/k3x9p2qa7m1z/`, with your own port and path.

The certificate renews on its own, like the websites' certificates; a failed renewal is retried every 12 hours. To remove it, select **Delete**: the panel goes back to its self-signed certificate. See [SSL certificates](./ssl) for certificates in general.

### Sign-in limits

- 5 failed attempts within 15 minutes lock the address out for 15 minutes. The sign-in page then says "Too many failed attempts. Try again in … seconds."
- A wrong password and a wrong two-factor code both count. So does a wrong current password in the password and 2FA forms of the **Account** page, and in the **New key** form for API keys.
- Attempts sent at the same time count before they are answered: once an address's failures and its checks still running add up to 5, its next attempts get "Too many sign-in attempts at the same time. Wait a few seconds and try again." So a script that sends many passwords at once still gets only 5 tries.
- The panel checks at most two passwords at a time (one on a server with fewer than four CPUs), whoever sends them, so a flood of sign-ins can't take the processor. An attempt that has waited 2 seconds for its turn gets the same message.
- IPv6 addresses are counted per /64 network, because one user usually controls a whole /64.
- A successful sign-in clears the count.
- A wrong username and a wrong password give the same message and take the same time, so the sign-in page doesn't reveal which usernames exist.
- The panel counts the address that connects to it and ignores `X-Forwarded-For`. If you put a proxy in front of the panel, all visitors share one count.

Passwords are stored as bcrypt hashes, never in plain text.

::: tip
If you lock yourself out, wait 15 minutes. The count is kept in memory, so restarting the panel on the server (`systemctl restart nefo`) also clears it.
:::

### Sessions and signing out

- A sign-in lasts 12 hours. After that you sign in again, even if you were active.
- To sign out, open the account menu at the top right and select **Sign out**.
- Changing your password signs you out on every device. So does `nefo reset-password` on the server. Both also revoke your API keys, unless you keep them (see [Change the panel password](#change-the-panel-password)).
- When a session ends by signing out or a password change, the web terminals and container terminals opened with it close too: at once, or within 30 seconds after `nefo reset-password`.
- The session cookie can't be read by scripts, is only sent over HTTPS and only to the panel's own path.

### Security headers

Every page is sent with a strict Content Security Policy that allows scripts only from the panel itself. The panel also sends `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer` (which keeps the secret path out of other websites' logs) and a `Permissions-Policy` that turns off the camera, microphone and location. Every change needs a request header that other websites can't send, which blocks cross-site request forgery.

## Two-factor authentication

Two-factor authentication (2FA) asks for a 6-digit code from an authenticator app at every sign-in, so a stolen password isn't enough. Any app that supports standard time-based codes works, such as Google Authenticator, Authy or 2FAS. While 2FA is off, the panel lists "Two-factor sign-in is off" as a serious problem.

### Turn on 2FA

1. Go to **Account** in the left menu. You can also open the account menu and select **Password and 2FA**.
2. Under **Two-factor authentication**, select **Set up**.
3. Scan the QR code with your app, or type the **Setup key** into it. The app lists the account as Nefo.
4. Enter the 6-digit code that the app shows and select **Turn on**.

From now on, the sign-in page asks for a **Two-factor code** after your password.

Codes change every 30 seconds. The panel also accepts the previous and the next code, in case the clocks differ a little. Each code works only once: if a code is refused, wait for the next one.

### Turn off 2FA

On **Account**, under **Two-factor authentication**, enter your **Password** and a current **Code**, then select **Turn off**.

### If you lose your phone

Nefo has no backup codes. You recover through the server: sign in over SSH as root and run:

```sh
nefo reset-password --disable-2fa
```

This sets a new random password for the `admin` account, turns off 2FA, signs out all sessions and prints the new password. Sign in with it, change the password and set up 2FA again. See [Command line](./cli).

::: warning
Without your phone, root access to the server is the only way back into the panel. Keep your SSH key or root password, or your provider's web console, safe.
:::

## Change the panel password

1. Go to **Account** → **Change password**.
2. Enter your **Current password**, then the **New password** twice (**Repeat new password**). It must be 12 to 72 characters long.
3. Leave **Also revoke my API keys** on, unless you are sure no one else knew the old password. Whoever knew it could have made API keys of their own. Scripts that use your keys stop working until you give them new ones (see [API keys](./api)).
4. Select **Change password**.

You are signed out on every device, and the terminals opened in those sessions close. Sign in again with the new password: the sign-in page says how many API keys were revoked.

## Activity log

**Account** → **Recent activity** shows the 100 newest entries, with the time, action, user, IP address and detail. Show **All** entries or only **Failures**, and type in the filter box to search. The top of the page shows your last sign-in and how many failed sign-ins the log holds.

The log records:

- sign-ins, sign-outs and failed sign-ins, with the reason (wrong username or password, or wrong 2FA code);
- password changes, password resets from the command line, and 2FA turned on or off;
- changes made in the panel: websites, certificates, databases, files, backups, cron jobs, services, firewall rules, SSH settings and keys, software and Docker;
- opening and closing the terminal, with how long it was open;
- panel restarts and server reboots.

Automatic certificate renewals are recorded with the user `system`. Entries are kept for 90 days. Each entry is also written to the panel's service log, which you can read with `journalctl -u nefo`. fail2ban reads failed sign-ins from there.

## Firewall (ufw) {#firewall-ufw}

Nefo manages the server's firewall with ufw. Go to **Firewall & SSH** → **Firewall (ufw)**.

If the page says ufw is not installed, install it on the server. The panel doesn't install it:

```sh
apt install ufw
```

### Turn on the firewall

1. Select **Turn on the firewall** and confirm.
2. The panel first allows the SSH port (comment `SSH`) and the panel's port (comment `Nefo`). When a web server is installed, it also allows ports 80 and 443 for websites (comment `Websites`), and 443/UDP when OpenLiteSpeed answers HTTP/3. The [database tools' port](./databases#tools-port) gets the panel port's rules (comment `Nefo DB tools`). Then it turns ufw on. It adds these rules even if you added a rule for one of these ports while the firewall was off, for example one limited to your address, so turning the firewall on never locks you out. To keep only your rule, delete the one for everyone afterwards (see the end of [What the firewall refuses](#what-the-firewall-refuses)).

You can [add rules](#add-a-rule) before you turn the firewall on, for example for a port that another program on the server needs. While the firewall is off, the page shows them below **Turn on the firewall** as ufw commands, such as `ufw allow 8080/tcp`, in the **Rule (ufw command)** column, with each IPv4 and IPv6 pair shown once. They take effect when you turn the firewall on. ufw numbers its rules only while it is on, so to delete one of them, turn the firewall on first.

All other incoming ports are closed unless a rule allows them. When you install the web server later, with the firewall on, Nefo opens ports 80 and 443 at that time.

If your provider has a cloud firewall (security group), open the same ports there too. Nefo can't change it.

### Add a rule

1. Select **Add rule**.
2. Choose **Allow** or **Deny**.
3. In **Port, e.g. 8080**, enter one port, or a range such as `6000:6010`.
4. Choose the **Protocol**: TCP, UDP, or TCP + UDP. A range needs one protocol: with TCP + UDP it becomes TCP.
5. In **From**, enter an IP address or a network such as `198.51.100.0/24`. Leave it empty to allow or deny everyone.
6. Optionally, add a **Comment** of up to 60 characters, without quotes.
7. Select **Add**.

The page shows your own IP address above the list, which helps when you allow a port only for yourself.

ufw checks the rules from top to bottom and uses the first one that matches. A **Deny** rule with an address in **From** is put at the top of the list, so it takes effect even on a port that a later rule allows for everyone. Other rules are added at the end.

::: tip
To keep an address away from one website only, use the website's **Block access** settings instead (see below).
:::

The list also shows rules you added with ufw on the command line. **Limit** allows a port but refuses, for a while, an address that opens 6 connections within 30 seconds (`ufw limit`). **Reject** refuses like **Deny**, but tells the other side at once.

### Delete a rule

Select the bin icon at the end of the rule's row and confirm. If the rules changed since you opened the page, the panel refuses and asks you to reload, so it never deletes the wrong rule.

### What the firewall refuses

These guards stop you from locking yourself out:

- A rule that allows the SSH port or the panel's port shows **protected** when it is your last way in from the address you use now (shown above the list). It can't be deleted here. When another rule also lets your address in, the rule can be deleted.
- A **Deny** rule for the SSH port or the panel's port with an empty **From** is refused. A **Deny** rule for one address or network is allowed.
- The rules for the database tools' port marked `Nefo DB tools` follow the panel port's rules: when you add or delete a rule for the panel's port, the panel does the same for the database tools' port. They show **phpMyAdmin · Adminer** and **protected**, and can't be deleted on their own.

To let only your own address reach the panel: add an **Allow** rule for the panel's port with your address in **From**, then delete the rule that allows the port from anywhere (and its IPv6 copy). If your address changes later, use your provider's web console to run `ufw allow <port>/tcp`.

Rules for remote database access (port 3306 for MariaDB and MySQL, the cluster's port, 5432 by default, for PostgreSQL) are added and removed from the **Databases** page. Change them there. See [Databases](./databases#allow-remote-access) and [PostgreSQL](./postgresql#postgresql-remote-access).

## Brute-force protection (fail2ban) {#brute-force-protection-fail2ban}

fail2ban blocks addresses that keep failing to sign in, to SSH and to the panel. Its [website jails](#website-jails) can also block addresses that attack your websites.

### Install fail2ban

1. Go to **Firewall & SSH** → **Brute-force protection (fail2ban)**.
2. Select **Install fail2ban**. The install runs in the background with a live log.

Nefo sets up two jails in `/etc/fail2ban/jail.d/panel.conf`:

| Jail | Watches | Blocks after | Block time |
|---|---|---|---|
| `sshd` | SSH sign-ins, SFTP included | 5 failures within 10 minutes | 1 hour |
| `panel` | sign-ins to the panel that fail, or that the sign-in limit refuses | 10 within 10 minutes | 1 hour |

A blocked address can't reach the port that the jail protects. The panel's own sign-in limit (5 failures in 15 minutes) acts first. An address that keeps trying while it is locked out is then blocked by the `panel` jail in the firewall, on the panel's port and the database tools' port.

The panel rewrites this file, and its filter in `/etc/fail2ban/filter.d/panel.conf`, so don't edit them by hand. When you change the SSH port, the `sshd` jail follows it.

On a server without the `iptables` command, such as Debian 12 without ufw, fail2ban's default way of blocking would fail without a word. Nefo then makes the jails block with nftables (`banaction = nftables-multiport` in this file), and leaves the system's choice alone where `iptables` exists. It checks this each time it writes the file: when the panel starts (also after an update), every hour, and when you change the SSH port or the website jails.

### See and unblock addresses

The table lists each **Protected service**, its **Recent failures** and the addresses **Blocked now**, with the number of blocks in total. To unblock an address, select **Unblock** next to it.

If fail2ban is installed but stopped, start it on the **Services** page.

::: tip
If you blocked yourself from SSH, sign in to the panel from your current network and select **Unblock**. You can also run `fail2ban-client set sshd unbanip 203.0.113.10` from the panel's **Terminal**.
:::

### Website jails {#website-jails}

The **Website jails** card, below the table, adds three jails that read your websites' access logs and block the addresses that attack them, on ports 80 and 443 only, over TCP and UDP (HTTP/3). A blocked address can still reach SSH and the panel. Every jail is off until you turn it on.

| Jail | What it counts | Default |
|---|---|---|
| **WordPress sign-in** (`nefo-wordpress`) | POST requests to `wp-login.php` and `xmlrpc.php` answered with 200. WordPress shows the form again (200) after a wrong password and redirects (302) after a right one, which isn't counted. One `xmlrpc.php` request can try hundreds of passwords. | 10 attempts within 10 minutes, blocked for 60 minutes |
| **Vulnerability scanners** (`nefo-scan`) | Requests for files only an attacker looks for, whatever the answer: `.env`, `.git/`, `.svn/`, `.hg/`, `.DS_Store`, `.aws/`, `.ssh/`, `.htpasswd`, copies of `wp-config.php`, backup archives such as `backup.zip` or `database.sql`, `eval-stdin.php` and `phpunit/`. Also requests for PHP files that don't exist (404). Other 404s, such as a missing image, aren't counted. | 8 within 10 minutes, 60 minutes |
| **Password protection** (`nefo-auth`) | Wrong user names or passwords on a website with [password protection](./websites#suspend-redirect-or-password-protect-a-website), or on a folder that an `.htaccess` file protects (HTTP 401 with a user name). The browser's first request carries no user name and isn't counted. | 10 within 10 minutes, 60 minutes |

To turn them on:

1. Go to **Firewall & SSH** → **Brute-force protection (fail2ban)**. fail2ban must be installed.
2. In **Website jails**, turn on the jails you want.
3. For each one, set **Attempts**, **Within (minutes)** and **Block for (minutes)**, or select **Default values**. Attempts go from 1 to 1000, the time window from 1 to 1440 minutes, and the block time from 1 to 43200 minutes (30 days).
4. For **WordPress sign-in**, **Count requests to xmlrpc.php** is ticked. Untick it if you use Jetpack or the WordPress mobile app: they sign in through `xmlrpc.php`. The jail then counts only `wp-login.php`.
5. Optionally, list addresses in **Never block** (see below).
6. Select **Save**.

The jails read the access log of every website, such as `example.com.access.log`, on Nginx, Apache and OpenLiteSpeed alike. When you add or delete a website, the jails follow within a minute. When a jail blocks an address, it appears in the table above under the jail's name, and **Unblock** works as for the other jails.

If fail2ban came from an older version of the panel without the `nft` command, the panel installs nftables when you save, with a live log, since fail2ban needs it to block on current Debian and Ubuntu releases.

Nefo writes the jails in `/etc/fail2ban/jail.d/nefo-web.conf` and their filters in `/etc/fail2ban/filter.d/nefo-wordpress.conf`, `nefo-scan.conf` and `nefo-auth.conf`, and removes them when every jail is off. Don't edit them by hand.

#### Never block {#never-block}

**Never block** takes up to 50 addresses or networks, one per line, such as `203.0.113.7` or `198.51.100.0/24`, none wider than a /8 for IPv4 or a /16 for IPv6. No jail blocks them, `sshd` and `panel` included: the panel writes them as fail2ban's `ignoreip` in both files. The server's own addresses, loopback and Cloudflare's addresses are never blocked either.

The card shows your own address. When it is not on the list, it says so: select **Add my address (…)** to add it. Do this if you test your websites with a scanner, or if other people share your network: a jail never blocks the address you list, so your own tests can't lock you out of your websites.

#### Websites behind Cloudflare {#website-jails-behind-cloudflare}

When a website's visitors come through Cloudflare's proxy, the requests reach the server from Cloudflare's addresses, which are never blocked, so the server's firewall can't stop those visitors. The card lists these websites: the ones with **Visitors come through Cloudflare's proxy** turned on, and the ones whose access log ends with requests from Cloudflare's addresses. Use Cloudflare's own firewall rules for them.

#### What the website jails cost {#website-jails-cost}

No extra program runs: the jails run inside fail2ban, which is already running. fail2ban checks each access log once a second and reads only the new lines. In a test with 61 access logs and quiet websites, fail2ban as a whole used about 1.2% of one CPU core (0.8% with one log), and its memory grew by less than 1 MB. A busy website makes fail2ban read more lines.

## SSH settings

Go to **Firewall & SSH** → **SSH**.

| Setting | Choices |
|---|---|
| **Port** | 1 to 65535 |
| **root sign-in** | **With an SSH key only (recommended)**, **With a key or a password**, **Not allowed** |
| **Allow sign-in with a password** | On or off, for every account |

Select **Save**. The panel writes its settings to `/etc/ssh/sshd_config.d/00-panel.conf`, which takes precedence over the other SSH settings files. It also turns off keyboard-interactive sign-in. Before it restarts SSH, it tests the new settings with `sshd -t`. If the test fails, the old file comes back and nothing changes.

::: warning
Keep your current SSH session open after you save. Open a new connection and check that you can sign in before you close the old one.
:::

### What the SSH settings refuse

- Settings with which nobody could sign in over SSH any more. For example: turning off password sign-in while no account has an SSH key; root sign-in **With an SSH key only** while root has no key; or root **Not allowed** while no other account can sign in.
- A port that is already taken: the panel's own port, 80, 443, or any port another program listens on.
- A new port when SSH is started by systemd socket activation. The page then shows **socket activated** and the port field is locked. Change the port on the command line.

To decide whether someone could still sign in, the panel looks at root and at the people's accounts (UID 1000 and up) with a login shell: their keys in `~/.ssh/authorized_keys` (or the files set by `AuthorizedKeysFile`), their passwords, and `AllowUsers`, `DenyUsers`, `AllowGroups` and `DenyGroups`. It doesn't read `Match` blocks. The page lists who can sign in now, and how (key or password). When root has no key, it also shows a warning with an **Add key** button (see [SSH keys](#ssh-keys)).

SSH can't be stopped from the **Services** page, only restarted or reloaded.

::: warning
With root sign-in **Not allowed**, you need another account that can use `sudo`, or you can sign in but not manage the server over SSH. Nefo doesn't create that account, and doesn't check that it can use `sudo`.
:::

### Change the SSH port

1. Enter the new **Port**, select **Save** and confirm.
2. If the firewall is on, the panel opens the new port (comment `SSH`) before SSH moves to it. If fail2ban is installed, its `sshd` jail moves to the new port too.
3. If your provider has a cloud firewall, open the new port there too.
4. Test a new connection, for example `ssh -p 2222 root@203.0.113.10`.
5. The firewall rule for the old port stays, and is no longer protected. Delete it under **Firewall (ufw)** once the new port works.

The SFTP accounts of your websites connect on the same port.

### SSH keys

**SSH keys**, below the SSH settings, lists the public keys of root and of the people's accounts (UID 1000 and up, with a login shell), grouped by account. Nefo reads them from `~/.ssh/authorized_keys`, or from the files set by `AuthorizedKeysFile`. Each key shows its type and size (such as `ed25519` or `rsa 4096`), its comment, its SHA256 fingerprint, and its options if it has any, such as `from="…"` or `command="…"`. A DSA key, or an RSA key under 2048 bits, is marked **weak**: current OpenSSH refuses them. Add a new key, then remove the weak one.

The SFTP accounts of your websites are not listed: their keys are in each website's SFTP settings.

#### Add a key

1. On your computer, make a key pair if you don't have one yet. This works the same in PowerShell on Windows 10 and later:
   ```sh
   ssh-keygen -t ed25519
   ```
   The private key goes to `~/.ssh/id_ed25519` and stays on your computer. The public key goes to `~/.ssh/id_ed25519.pub`.
2. Print the public key and copy the whole line, which starts with `ssh-ed25519`:
   ```sh
   cat ~/.ssh/id_ed25519.pub
   ```
3. In the panel, under **SSH keys**, select **Add key**.
4. Choose the **Account**, paste the line into **Public key** and select **Add key**.
5. Test it from a new terminal, for example `ssh root@203.0.113.10`.

Nefo adds the key at the end of the account's `~/.ssh/authorized_keys`. When the folder or the file is missing, it creates them, owned by the account, with modes 700 and 600. It refuses:

- a private key, such as one that starts with `-----BEGIN OPENSSH PRIVATE KEY-----`. If you pasted a private key somewhere by mistake, make a new key pair;
- more than one line. In PuTTYgen, copy the box **Public key for pasting into OpenSSH authorized_keys file**;
- DSA keys, and RSA keys under 2048 bits;
- a key the account already has;
- an `authorized_keys` file or `.ssh` folder that is a symbolic link, or not a regular file or folder. An account could point it at another file of the server, so Nefo neither reads nor changes it.

#### Remove a key

Select the bin icon next to the key and confirm. The confirmation names the key by its type, fingerprint and comment. If nobody could sign in over SSH without this key, with the current settings, the panel refuses: add another key first, or allow sign-in with a password.

Added and removed keys are recorded in the activity log, with the account and the key's fingerprint.

### Turn off password sign-in

1. Under [SSH keys](#ssh-keys), add your public key for root, or for the account you sign in with.
2. Open a new terminal and sign in with the key. If SSH asks for a password, the key isn't used: check that you added it to the account you sign in as.
3. Turn off **Allow sign-in with a password** and select **Save**. If nobody has a key, the panel refuses (see [What the SSH settings refuse](#what-the-ssh-settings-refuse)).
4. Keep your current session open, and check a new connection once more before you close it.

The SFTP accounts of your websites keep their own sign-in method, password or key, even with password sign-in off for SSH.

While root can sign in with a password, the panel lists "Root can sign in over SSH with a password" as a serious problem.

## Country blocking for the whole server {#server-country-blocking}

Country blocking on the **Firewall & SSH** page refuses new connections from the countries you choose, on all ports or on the ones you choose, for the whole server. The kernel's firewall (nftables) drops them before they reach any program: SSH, the panel, mail, Docker's published ports, a game server. To block countries on one website only, use that website's own [country blocking](./website-protection) instead.

1. Go to **Firewall & SSH** → **Country blocking**.
2. Choose **Block the countries below** or **Let in only the countries below**.
3. Add the countries: type a country's name or its two-letter code, and click it. You can choose up to 100.
4. Choose the **Ports**: **All ports**, or any of **SSH (port …)**, **The panel and the database tools (ports …)**, **Websites (ports 80 and 443)** and **Other ports**, such as `8080, 3000-3010, 51820/udp` (TCP unless you add `/udp`).
5. Optionally, list addresses in **Never blocked**, one per line, such as your office's network.
6. Select **Check**. The first time, the panel downloads the country database (about 5 MB) from db-ip.com. The result shows how many address ranges the rules hold and how much of the kernel's memory they take, your address and its country, and who is connected now (see below).
7. Select **Save** and confirm.

**All ports** covers every TCP port and the UDP ports below the server's ephemeral range (usually below 32768): the higher UDP ports carry the answers to the server's own requests, such as DNS. **Websites (ports 80 and 443)** covers TCP and UDP (HTTP/3). A [port forward](#port-forwarding) to a port you chose is covered on its outside port too.

To turn it off, choose **Off** and select **Save**.

### What country blocking refuses {#what-country-blocking-refuses}

- Settings that would refuse your own address on SSH, the panel or the database tools are refused, so you can't lock yourself out. Add your address under **Never blocked** first (**Add my address (…)**), or leave those ports out.
- Before you save, **Check** lists, under **Connected now**, every address connected to SSH, the panel or the database tools, with its country and whether its next connection would be **refused** or **let in**. Connections that are open stay open.
- At most 200,000 address ranges. Blocking many large countries can go over: choose fewer, or let in only the countries you need.

### What is never blocked {#server-country-never-blocked}

- Connections that are already open: only new ones are refused (a TCP connection's first packet, and UDP to ports below the ephemeral range).
- The server's own connections to these countries, such as updates, webhooks and backups, and their answers.
- Loopback, private and other reserved addresses (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10` and so on).
- The addresses and networks under **Never blocked**.

Visitors who come through Cloudflare or another proxy connect from the proxy's addresses. For those websites, block countries in Cloudflare or in the website's own country blocking.

### How it works and what it costs {#server-country-cost}

The rules are an nftables table of their own, `inet nefo_country`, with the countries' address ranges in sets for IPv4 and IPv6, checked before Docker and ufw. They take about 150 bytes of the kernel's memory per address range: under 1 MB for most countries, about 15 MB for the United States, which has the most ranges. Checking a connection against the sets takes no noticeable CPU, and no program runs at rest.

Nefo keeps the rules in `/var/lib/nefo/firewall/country-block.nft`. A small systemd unit, `nefo-country-block.service`, loads them at each boot before the network starts, and exits. ufw reloads don't touch them. The country data comes from the same DB-IP database as the websites' country blocking, refreshed every month: the panel loads the rules again when a new edition arrives, and when you change the SSH port. The tab shows **On** and how many connections it refused since the rules were loaded.

## Port forwarding {#port-forwarding}

Port forwarding passes the connections to a port of this server on to another port of this server (for example 2222 to 22), or to a port of another host (for example 8443 to 10.0.0.5:443). It needs ufw.

1. Go to **Firewall & SSH** → **Port forwarding**.
2. Select **Add forward**.
3. Choose the **Protocol**: TCP or UDP.
4. In **Port on this server**, enter the port that receives the connections.
5. In **Goes to**, choose **A port of this server**, or **Another host** and enter the **Host's IPv4 address**.
6. In **Its port**, enter the target port.
7. Optionally, add a **Comment** of up to 60 characters, without quotes.
8. Select **Add**. If the panel shows warnings, read them and select **Add anyway** to go ahead.

The forwards take effect while the firewall is on. If it is off, the page says so: they start when you turn it on.

The target port stays closed to direct connections: only the connections that come through the forward are let in. Forwards to this server work over IPv4 and IPv6, forwards to another host over IPv4. To remove a forward, select the bin icon on its row and confirm.

### What port forwarding refuses {#what-port-forwarding-refuses}

- SSH's, the panel's and the database tools' own ports can't be forwarded, and the panel's and the database tools' ports can't be a target: only the firewall decides who reaches them.
- A port that a program on the server already uses, or one that is already forwarded.
- A program that listens on `127.0.0.1` only: a forward can't reach it. Make it listen on all addresses (`0.0.0.0`) instead.
- Another host by an IPv6 address, or by a loopback, link-local or multicast address.
- More than 50 forwards.

The panel warns, and asks you to confirm with **Add anyway**, when:

- the firewall doesn't let everyone reach the target port, but through the forward everyone can;
- the target is a service that should rarely face the internet, such as MySQL/MariaDB (3306), PostgreSQL (5432), Redis (6379), Memcached (11211), MongoDB (27017), Elasticsearch (9200) or PHP-FPM (9000);
- the target is SSH, which opens SSH on one more port (fail2ban and country blocking still apply to it);
- no program listens on the target port now;
- the target is another host: IPv4 forwarding is turned on, and the host sees every connection coming from this server's address.

### How it works {#how-port-forwarding-works}

The rules live in ufw. Nefo adds a marked block to `/etc/ufw/after.init`, which ufw runs each time it starts or stops. The block runs `/etc/ufw/nefo-forward.init`, which loads the rules from `/etc/ufw/nefo-forward.rules` and `/etc/ufw/nefo-forward6.rules`. So the forwards stay through `ufw reload` and reboots, and go away while ufw is off. Don't edit these files by hand.

For a forward to another host, Nefo turns on IPv4 forwarding in `/etc/sysctl.d/60-nefo-forward.conf`. When the last such forward goes, it turns it off again if it was off before and Docker, which needs it too, isn't running. When the last forward goes, `after.init` is left exactly as it was.

fail2ban's bans and country blocking still apply to forwarded connections. Port forwarding costs nothing at rest: the rules are part of the firewall.

## Website security

Each website has its own security settings. Go to **Websites**, open the website by selecting its name or **Settings**, and use the tabs under **Security**.

### Ports a website can't take {#bind-filter}

Each website's code runs as its own Linux user, but any program may listen on a free port from 1024 up. Since 0.27.0, Nefo's bind filter keeps website code off the ports of Redis, the databases and the other websites' apps, which a hacked website could otherwise take while they restart. PHP, cron jobs, `at` jobs and the commands Nefo runs as a website's user may not listen on any port; an app website may listen on its own port, and a background program on the ports it was given. Outgoing connections are not affected, and root is never filtered. The [security check](./security-check#bind-filter) tells when the filter doesn't work on the server.

### Web application firewall

The web application firewall (WAF) is ModSecurity with the OWASP Core Rule Set, both free and open source. It checks every request and stops SQL injection, cross-site scripting (XSS), file inclusion, known scanners and other common attacks. It works with Nginx, Apache and OpenLiteSpeed.

1. Install it once: **Software** → **Web firewall (ModSecurity)** → **Install**. Websites keep the firewall off until you turn it on. Where the distribution has no ModSecurity module for the web server, the card says so and offers no install: Ubuntu 22.04 has none for Nginx, while Apache and OpenLiteSpeed work there, and Nginx works from Ubuntu 24.04 on.
2. Go to **Websites** → (site) → **Web firewall (WAF)**.
3. Choose a mode:
   - **Off**
   - **Detect only: log attacks, block nothing**
   - **Block attacks**: the visitor gets HTTP 403.
4. Select **Save**.

Start with detect only for a few days, and check the events for false alarms before you block. Websites that run WordPress or use the WordPress or Drupal rewrite preset get the rule set's exceptions for those applications automatically.

**Recent firewall events** lists the 50 newest requests that the rules flagged on this website: the time, the IP address, the request, the rules that matched, and whether it was **blocked** or only **logged**. The events come from `/var/log/panel-waf/audit.log`, which is rotated daily and kept for 7 days.

Only the first 13 MB of a request are inspected, so large uploads still work. If you remove the WAF on the **Software** page, each website keeps its mode, which applies again when you reinstall.

### Rate limit and blocked addresses

Go to **Websites** → (site) → **Block access**.

- **Rate limit (requests per second per visitor, 0 = off)**: counts PHP and app requests only, not images, CSS or scripts. Bursts of up to five times the limit are allowed; above that, visitors get HTTP 429. 10 suits most websites, and the highest value is 1000. Only Nginx has this setting: on Apache and OpenLiteSpeed it isn't shown.
- **Blocked IP addresses**: one IPv4 or IPv6 address or range per line, such as `203.0.113.7` or `198.51.100.0/24`, up to 200 per website. Blocked visitors get HTTP 403.

Select **Save**. Both work on their own, without the web application firewall, and on every website type, reverse proxy websites included. The same tab has **Password protection**, described in [Websites](./websites#suspend-redirect-or-password-protect-a-website).

Behind Cloudflare's proxy, every request comes from Cloudflare's addresses, so a blocked visitor's address never matches and the rate limit counts all visitors together. Turn on **Visitors come through Cloudflare's proxy** on the same tab: see [Behind Cloudflare's proxy](./websites#behind-cloudflare-s-proxy).

### Malware scan

The scanner looks for web shells, backdoors, hidden code and injected scripts in a website's files. It changes nothing until you quarantine a file.

1. Go to **Websites** → (site) → **Malware scan**.
2. Select **Scan now**. The scan runs in the background with a live log.

The scanner reads the website's folder, such as `/var/www/example.com`. It skips `.git` folders and files over 5 MB, and doesn't follow symbolic links. It checks PHP files (also PHP code in files with other names), JavaScript and HTML files, and images.

| Finding | Severity |
|---|---|
| Known web shell | critical |
| Runs code sent by the visitor | critical |
| Calls a function named by the visitor | critical |
| Runs shell commands sent by the visitor | critical |
| Runs hidden (encoded) code | high |
| Decodes hidden data sent by the visitor | high |
| Builds a function from the visitor's input | high |
| Uploader that lets the visitor choose where files go | high |
| Obfuscated script injection | high |
| PHP code hidden in an image | high |
| Code execution through preg_replace /e | check |
| Long encoded data next to code that decodes it | check |
| Heavily obfuscated text next to code that runs it | check |
| PHP file in an uploads folder | check |

Each finding shows the file, the line and a short excerpt. A PHP file in an uploads folder that holds only a comment, like WordPress's "Silence is golden" `index.php`, is not reported.

The panel keeps the latest scan of each website. To scan every website on a schedule, see [Scheduled scan of every website](#scheduled-malware-scan).

### Quarantine and restore

Select **Quarantine** next to a finding to move the file out of the website, into `/var/lib/panel-quarantine`, which only root can read. The panel records the file's owner and permissions.

Under **Quarantined files**:

- **Restore** puts the file back where it was, with its owner and permissions. It is refused if a file now exists at that path, or if the folder no longer exists.
- **Delete** removes the file for good, after you confirm.

When you delete a website, its quarantined files are deleted too.

::: warning
Quarantining a file that the website needs, such as a plugin file, can break the website. Check the excerpt first, and restore the file if it was a false alarm.
:::

### Scan with ClamAV

ClamAV is an optional, extra scan engine.

1. Install **ClamAV antivirus** on the **Software** page. Its virus databases download in the background for a few minutes after the install.
2. On **Malware scan**, tick **Also scan with ClamAV (slower, needs about 1.4 GB of free memory)** and select **Scan now**.

ClamAV needs about 1.4 GB of free memory while it scans, so it suits servers with 2 GB or more. If less memory is free, the panel skips ClamAV and says so in the report. ClamAV runs at the lowest CPU priority and skips files over 25 MB. Its findings are marked high.

### Scheduled scan of every website {#scheduled-malware-scan}

The panel can scan all websites on a schedule and send an alert when it finds new suspicious files. It is off until you turn it on.

1. Go to **Websites** → (any site) → **Malware scan**. The **Scheduled scan of every website** card is the same on every website.
2. Turn on **Scan every website on a schedule**.
3. Choose **How often**: **Every day** or **Every week**, the **Day** for a weekly scan, and the **Time (server time)**. The default is every week, on Sunday at 03:00.
4. Leave **Send an alert when new suspicious files are found (through the channels of Settings → Alerts)** ticked to get an alert. Set up the channels in [Alerts](./mail-alerts).
5. If ClamAV is installed, you can tick **Also scan with ClamAV (it needs about 1.4 GB of free memory)**.
6. Select **Save**.

A new schedule starts at its next time, not at the one just past. **Scan every website now** starts a round at once.

How a round runs:

- It scans the websites one after the other, at the lowest CPU and disk priority (like `nice -n 19 ionice -c 3`), and updates each website's scan report.
- Before each website, it checks whether the server is busy: a load average over the last minute of at least one per CPU, or less than 150 MB of memory available. It then waits, checking every minute. After 15 minutes it pauses, and tries again every hour, on the same day, with the websites it hasn't scanned yet. If the server is still busy when the day ends, the round stops: the alert lists what it found so far, and the next round starts at the next scheduled time.
- A round that a panel restart cuts goes on shortly after, on the same day.
- New findings are the ones the website's previous scan didn't report: a new file, or a file changed since. At the end of the round, one alert lists them (up to 30 files). Nothing is quarantined on its own: review the findings on each website's **Malware scan** tab and decide.

The card shows the next scan, the progress of a round that is running, a pause and why, and the result of the last round with its new findings. Each round is also recorded in the [activity log](#activity-log).

The scan costs disk reads and CPU time while it runs, at the lowest priority, and nothing at rest. With ClamAV, it also needs about 1.4 GB of free memory while ClamAV scans.

### Country blocking and file lock

Each website also has **Country blocking**, which refuses visitors from the countries you list or lets in only those, and a **File lock**, which makes the website's code read-only for its PHP and its SFTP account except the folders it must write to. See [Country blocking and file lock](./website-protection).

## SSH sign-in history

The list of SSH sign-ins and failed attempts is on the **Processes** page. See [SSH sign-ins](./system#ssh-sign-ins). To get a message when someone signs in over SSH or to the panel, or when SSH sign-ins keep failing, see [Sign-in alerts](./mail-alerts#sign-in-alerts).
