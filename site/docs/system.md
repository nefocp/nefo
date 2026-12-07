---
title: System tools
description: The dashboard, cron jobs, services, background programs, processes and ports, SSH sign-ins, the web terminal, logs, and restarting the panel or the server.
---

# System tools

The **Dashboard** shows the server's live CPU, memory, disk and load with up to 90 days of history, and lists what needs attention. Nefo's server tools also manage cron jobs, systemd services, background programs that must keep running, processes and listening ports, SSH sign-ins and a root terminal in the browser, and restart the panel or reboot the server.

This page covers each of these tools, and where to find the logs. Most of them are in the **Server** group of the left menu. Operating system updates, swap, the time zone and host name, TCP BBR and disk cleanup are on the [System](./os) page.

## Dashboard {#dashboard}

The **Dashboard** opens after you sign in.

- The top of the page shows the server's name, operating system, uptime, CPU count and memory. On a VPS that is a container (LXC), the memory is the container's limit, marked "container limit" (see [A VPS that is a container](./first-steps#a-vps-that-is-a-container)). Buttons there let you **Check for updates**, open the **Terminal**, and use the **Power** menu.
- Four gauges show the live **System load**, CPU, **Memory** and **Disk /**. They refresh every 5 seconds. System load is the 1-minute load average divided by the number of CPUs.
- Tiles count websites, databases, SFTP accounts, cron jobs, backups and security risks. Select a tile to open its page. When no serious problem is open, the **Security risks** tile shows when the [security check](./security-check) last ran.
- **Resource history** draws a chart of CPU, RAM, Disk, Load, Network, **Disk I/O** or **Swap**, over 1 hour, 24 hours, 7 days, 30 days or 90 days. The longer ranges appear when the history is kept that long (see [How long the history is kept](#history-retention)). Under the chart are the **Now**, **Average** and **Highest** values. For the network, it shows the **In** and **Out** rates and the totals for the time range.
- **Needs attention** lists problems that need you, worst first.
- **Installed software** shows the main components and their state.

The panel records the load every minute. The CPU in the chart is the average of each minute. After a fresh install, the charts appear after a few minutes. The bottom of the left menu also shows the current CPU and RAM use.

### Disk I/O and swap {#disk-io-and-swap}

- **Disk I/O** draws the bytes read and written per second, with **Read** and **Write** above the chart, and **IOPS**: read and write requests per second. **I/O wait** is the share of CPU time spent waiting for the disks. A high I/O wait while the CPU is otherwise idle means the disk is what slows the server down.
- The figures come from the kernel's `/proc/diskstats`, for the server's disks only: `sda`, `vda`, `xvda`, `nvme0n1`, `mmcblk0` and the like. Partitions, loop devices, RAM disks, `zram`, LVM (`dm-*`) and software RAID (`md*`) are left out, so the same write isn't counted twice. In a container (LXC), what the container sees depends on the host: the tab can stay empty.
- **Swap** draws the swap in use, with its size above the chart. On a server without swap, the tab says so and links to the [System](./os) page, where you can add a swap file.
- Samples taken before the update to this version have no disk I/O or swap. Those tabs fill from the update on.

### How long the history is kept {#history-retention}

Under the chart, **Keep history for** sets how long the panel keeps the history: **7 days** (the default), **30 days** or **90 days**.

- The last 7 days keep one point a minute.
- From 7 to 30 days old, the points are averaged over 5 minutes.
- Older than 30 days, they are averaged over an hour.

Averages lose the short peaks: a CPU spike of one minute shows lower in a 5-minute or hourly average. The history is in the panel's own database. It takes about 1.2 MB for 7 days, 2 MB for 30 days and 2.1 MB for 90 days. A 90-day chart loads in about a tenth of a second.

A shorter choice deletes the older history, so the panel asks first. The averaging and deleting run in the background, right after you change the setting and then once an hour; if the panel stops in the middle, the next run finishes the work.

### What "Needs attention" checks

- Two-factor sign-in is off.
- Root can sign in over SSH with a password.
- The firewall is off.
- A website's certificate couldn't be renewed, has expired, or expires within 14 days.
- A website expires within 7 days.
- A scheduled backup failed.
- The disk is 90% full or more.
- Security updates of the operating system are waiting (see [Updates](./os#updates)).
- The server needs a restart to finish installing updates.
- The last [security check](./security-check) found critical problems or warnings.
- A monitored website is down (see [Monitoring](./websites#monitoring)).

The bell at the top right (**Notifications**) shows the same list. Both are only visible while you're signed in. To get a message by Telegram, e-mail, Discord, Slack or a webhook instead, set up [alerts](./mail-alerts).

## Cron jobs

Cron jobs run commands on a schedule. Go to **Cron jobs** in the left menu.

### Add a cron job

1. Select **Add cron job**.
2. Enter a **Name**, up to 100 characters.
3. Choose who to **Run as**: root, or a website's user (shown with its domain). Run a website's tasks as its own user, and use root only for server tasks.
4. Set the **Schedule**: a **Cron schedule** or **Every few seconds**.
   - For a **Cron schedule**, pick a common one (**Every 5 minutes**, **Every hour**, **Every day at 03:00**, **Every Sunday at 04:00**, **When the server starts**) or type your own. Under the field, the panel describes the schedule in words.
   - For **Every few seconds**, pick **5 seconds**, **10 seconds**, **15 seconds**, **20 seconds** or **30 seconds**. See [Every few seconds](#every-few-seconds).
5. Enter the **Command**: a shell command on one line, up to 2000 characters, run with `/bin/sh`.
6. Leave **Enabled** on, and select **Save**.

For a website's user with PHP, the link **Use the WordPress cron command** fills in WordPress's cron, such as `php8.3 /var/www/example.com/public/wp-cron.php`, every 5 minutes.

### Schedule syntax

A schedule has five fields, in server time:

| Field | Values |
|---|---|
| minute | 0–59 |
| hour | 0–23 |
| day of month | 1–31 |
| month | 1–12 |
| day of week | 0–7 (0 and 7 are Sunday) |

In each field, use `*` for every value, a list such as `1,15`, a range such as `1-5`, or a step such as `*/10`. You can also use one of these instead of five fields: `@hourly`, `@daily` (or `@midnight`), `@weekly`, `@monthly`, `@yearly` (or `@annually`) and `@reboot`. The panel refuses numbers out of range, such as minute 60.

| Schedule | Runs |
|---|---|
| `*/5 * * * *` | every 5 minutes |
| `0 3 * * *` | every day at 03:00 |
| `30 2 * * 1` | every Monday at 02:30 |
| `0 0 1 * *` | at midnight on the 1st of every month |

### How cron jobs run

- The panel writes the jobs to `/etc/cron.d/panel`, so the system's cron runs them even when the panel is stopped. Only root can read that file. Don't edit it: the panel rewrites it. Jobs that run every few seconds aren't in it: see below.
- The command's output and errors are added to the job's log, `/var/log/panel-cron/<id>.log`, which belongs to the job's user.
- A `%` in the command works as typed: the panel escapes it for cron. Cron itself still reads a `\` followed by `\` or `%`, so such a command may behave differently in a minute job than with **Run now** or in a job [every few seconds](#every-few-seconds).
- A job stops running when its user no longer exists, for example after you delete the website.
- A job of a website's user may not listen on a port (it can still connect anywhere): see the [bind filter](./security-check#bind-filter). Jobs that run as root are not filtered. A program that must keep listening belongs in [Background programs](#background-programs), with its ports.

### Every few seconds {#every-few-seconds}

Cron runs a job at most once a minute. A job set to **Every few seconds** runs every 5, 10, 15, 20 or 30 seconds instead. In the list, its schedule reads `@every 10s`.

- systemd runs it, with a timer of its own: `panel-cron-<id>.timer` starts `panel-cron-<id>.service`. Like the other jobs, it runs while the panel is stopped and after a reboot.
- It runs on the same seconds of every minute: every 10 seconds means at :00, :10, :20, :30, :40 and :50. The interval doesn't drift, whatever a run takes.
- Two runs of a job never overlap. When a run takes longer than the interval, the next one starts as soon as it ends.
- It runs like the other jobs: as its user, with `/bin/sh`, in the user's home folder, with the same `PATH`, and its output goes to the same log. A website's job gets the bind filter too.
- The command is kept as typed in `/usr/local/lib/panel-cron/<id>.sh`, which only root and the job's user can read. A `%` needs no escaping.
- Programs that the command leaves running in the background are stopped when the run ends.
- **Run now** starts the job's service: if a run is in progress, it waits for that run and shows its output, so two runs still never overlap.
- A job that is off has no timer. When you delete a website, its jobs, timers included, are deleted too.
- Between two runs, the job takes nothing. Each run costs systemd some 10 to 25 milliseconds of CPU time to start it (a job every 5 seconds: well under 1% of one core), and writes no line to the system journal.

A program that must run all the time, or more often than every 5 seconds, belongs in [Background programs](#background-programs).

### Run, check and change a job

- The switch in the **On** column turns a job on or off. A job that is off stays in the list.
- **Run now** runs the job at once, as its user, and shows the output live. It stops after one hour.
- **Logs**, in the ⋯ menu of the row, shows the end of the job's log. Logs over 5 MB are cut to their last 1 MB.
- **Edit** and **Delete** are in the same menu. Deleting a job also deletes its log.

Above the list, show **All** jobs or only those **On** or **Off**, and search by name, command or user.

## Services

**Services** lists the system services that Nefo manages, if they are installed:

| Service | systemd unit |
|---|---|
| Nefo | `nefo` |
| Nginx, Apache or OpenLiteSpeed | `nginx`, `apache2`, `lshttpd` |
| PHP-FPM, one per installed version | such as `php8.3-fpm` |
| MariaDB or MySQL | `mariadb` or `mysql` |
| PostgreSQL | such as `postgresql@16-main` |
| Redis | `redis-server` |
| Memcached | `memcached` |
| fail2ban | `fail2ban` |
| SSH | `ssh` |
| Cron | `cron` |
| Firewall (ufw) | `ufw` |

Other services, such as Docker or Postfix, are not listed. Each row shows the state (**Running**, **Stopped**, **Failed**…), how long the service has been running, "does not start at boot" when that applies, and its memory use.

The actions depend on the service:

| Service | Actions |
|---|---|
| Web server, PHP-FPM | **Start**, **Stop**, **Restart**, **Reload** |
| Nefo | **Restart** |
| SSH | **Restart**, **Reload** |
| The others | **Start**, **Stop**, **Restart** |

- **Stop** asks you to confirm, because websites that need the service stop working.
- Before it restarts or reloads the web server, the panel tests its configuration. If the test fails, nothing is restarted and the error is shown.
- SSH can't be stopped from the panel, so you can't lock yourself out.
- Restarting Nefo reloads the page after a few seconds.
- **Logs** shows the last 150 lines of the service's journal.

The panel doesn't change whether a service starts at boot.

## Background programs

Background programs are commands that must keep running, such as a queue worker. The panel runs each one as a systemd service, as a website's Linux user, and starts it again when it stops. You need at least one website first.

### Add a program

1. Go to **Background programs** and select **Add program**.
2. Enter a **Name**, up to 60 characters.
3. Choose the **Website**. The program runs as this website's Linux user, never as root.
4. Optionally, set the **Working folder**: a folder inside the website's folder, such as `app`. Leave it empty for the website's folder itself.
5. Enter the **Command**: one program with its arguments, on one line, up to 1000 characters.
6. Optionally, add **Environment variables**: one `NAME=value` per line, up to 20. On the server, only root can read them.
7. If the program listens on ports, such as a websocket server, enter them in **Ports it listens on**: TCP ports from 1024, separated by commas, at most 8. Leave it empty for a queue worker.
8. Leave **Start now and when the server starts** on, and select **Create**.

For a PHP website, the link **Use the Laravel queue worker** fills in `php8.3 artisan queue:work --sleep=3 --tries=3 --max-time=3600`, with the website's PHP version.

### How background programs run

- Each program is a systemd service named `panel-daemon-<id>.service`.
- When it exits, for any reason, systemd starts it again after 3 seconds.
- At boot, it starts after MariaDB and Redis.
- It runs with systemd's protections: `/usr`, `/boot` and `/etc` are read-only, `/home` and `/root` are hidden, and it has its own `/tmp`.
- The working folder must exist and stay inside the website's folder, also through symbolic links.
- It may listen on its **Ports it listens on** only, through the [bind filter](./security-check#bind-filter). Nefo refuses a port that the panel, MariaDB, PostgreSQL, Redis, Memcached, an app website or another program has.
- A program made before Nefo 0.27.0 has no ports yet. The list shows "may listen on any port until the panel has seen it run". While it runs, the panel checks it every hour and keeps the ports it listens on then. Saving the program with ports gives it the filter at once.
- Its output goes to the system journal.

### Control a program

Each row shows the state (running, restarting, failed, stopping or stopped), how many times it restarted, and its memory use.

- The row shows **Start** (when the program is stopped) or **Restart** (when it runs) as a button. The other actions, **Stop** included, are in the row's ⋯ menu. **Stop** keeps the program stopped, also after a reboot, until you start it again.
- **Logs** shows the last 200 lines the program wrote.
- **Edit** changes the program. **Save** restarts it with the new settings.
- **Delete** stops and removes it.

When you delete a website, its background programs are stopped and removed too.

## Processes and ports

**Processes** shows what runs on the server, in three tabs: **Processes**, **Ports** and **SSH sign-ins**.

### Processes

The list shows the busiest processes, up to 300. Sort by PID, CPU % or memory with the column headings, and filter by name, user or PID. **Refresh every 5 seconds** keeps the list up to date.

CPU % is measured over the last few seconds: 100% is one CPU core working all the time.

To stop a process, select the stop button at the end of its row, then:

- **Stop** asks the program to finish and exit (signal TERM). Well-made programs save their data first.
- **Force stop** ends it at once (signal KILL). Use it only when **Stop** doesn't work: unsaved data is lost.

A service run by systemd may be started again by systemd. The panel can't stop the system's init process (PID 1), the panel itself, the process that started the panel, or kernel threads. Every stop is recorded in the activity log.

### Ports

**Ports** lists the TCP and UDP ports that programs listen on, with the **Address**, the **Program** and where it is **Reachable from**: **this server only**, or **the network**.

A port open to the network can still be closed to the outside by the firewall. See [Firewall](./security#firewall-ufw).

## SSH sign-ins {#ssh-sign-ins}

**Processes** → **SSH sign-ins** lists the SSH sign-ins and failed attempts of the past 30 days, newest first, up to 200. Each row shows the time, the result (**signed in**, **wrong password** or **unknown user**), the user, the IP address and the method, such as `publickey` or `password`.

Show **All**, **Successful only** or **Failed only**. The list is read from the SSH service's journal.

Many failed attempts usually mean someone is guessing passwords. Turn off password sign-in, or install fail2ban to block those addresses. See [Security](./security#brute-force-protection-fail2ban).

## Terminal

**Terminal** opens a root shell (bash) on the server, in your browser.

::: warning
The terminal is like an SSH session as root: every command runs with full rights, and a wrong command can delete data or stop the server. The panel can't undo what you run there.
:::

- The session ends when you leave the page, or after 30 minutes without input. Select **Reconnect** to open a new one.
- Up to 4 terminals can be open at once, container terminals included.
- The activity log records when a terminal was opened and closed, and for how long. It doesn't record the commands.

## Logs

Nefo has no single log page. Each log is shown next to what it belongs to:

| Log | Where |
|---|---|
| A website's access log, error log, PHP errors and app logs | **Websites** → (site) → **Logs** |
| A website's firewall events | **Websites** → (site) → **Web firewall (WAF)** |
| A cron job's output | **Cron jobs** → **Logs** |
| A service's journal | **Services** → **Logs** |
| A background program's output | **Background programs** → **Logs** |
| Containers and Compose projects | **Docker** |
| What was done in the panel | **Account** → **Recent activity** |
| The panel's own service log | `journalctl -u nefo` on the server |

A website's access, error and PHP logs show their last 300 lines. Select **Refresh** in the log window to load new lines.

## Restart the panel or reboot the server

Go to **Settings** → **Panel** → **Power**. The **Dashboard** has the same actions in its **Power** menu.

- **Restart the panel** restarts only the panel. Websites, databases and other services keep running, and the panel is back in a few seconds.
- **Reboot the server** restarts the whole server. Websites and databases are down until it is back, usually one to two minutes. Type the server's name to confirm.

In both cases the page reloads by itself when the panel answers again. Both are refused while a background task runs, such as an install or a backup: wait until it has finished. Both are recorded in the activity log.

On the server, you can also restart the panel with:

```sh
systemctl restart nefo
```
