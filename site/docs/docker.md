---
title: Docker
description: Run containers and Compose projects, open a terminal in a container, manage images, networks and volumes, pull private images, and put a container on a website behind a reverse proxy.
---

# Docker

Nefo installs Docker from your distribution and manages containers, Compose projects, images, networks and volumes on the **Docker** page, with a terminal in each container, and pulls private images with the credentials you save. It publishes container ports on 127.0.0.1 only, so you reach them through a website, and refuses Compose projects that would weaken the server, such as privileged containers or ports open to the internet.

This page covers each tab, the safety checks the panel runs on Compose projects, how the App store's Docker apps fit in, and how to make a container public through a website.

## Install Docker

Go to **Software** → **Docker** and select **Install**. The panel installs `docker.io` from your distribution, with its Compose plugin when one is available. The **Docker** menu item appears once Docker is installed.

If the Compose plugin is missing later, the panel installs it the first time you start a Compose project.

Debian 12 has no Compose v2 of its own. There the panel takes the Compose plugin, and only that package, from Docker's repository (`download.docker.com`). It checks the repository's signing key against the one built into Nefo, and pins apt so that Docker itself (`docker.io`) still comes from Debian, with Debian's security updates. The plugin gets its updates with your other packages. Removing Docker removes the repository too. The **Compose** tab shows the plugin's version and where it comes from.

On Debian 13 the `docker` command comes in a package of its own, `docker-cli`, and Compose v2 is Debian's `docker-compose` package. The panel installs both with Docker, from Debian.

To uninstall Docker, see [Software](./software#when-an-uninstall-is-refused). It is refused while containers, Compose projects or Docker apps exist.

## Why ports stay on 127.0.0.1

Ports that Docker publishes bypass the ufw firewall: a container published on all addresses is open to the internet, whatever ufw says. So the panel:

- publishes the containers it starts on `127.0.0.1` only;
- refuses Compose projects that publish a port on any other address.

To make a container public, put a website in front of it. See [Put a container on a website](#put-a-container-on-a-website).

## Containers

The **Containers** tab lists every container on the server, running or not, with its image, state, ports and networks. Containers of Compose projects and of App store apps appear here too.

Each container's row has a **Start** or **Stop** button, and the other actions are in its menu:

| Action | What it does |
|---|---|
| **Start** / **Stop** | Starts or stops the container |
| **Terminal** | Opens a shell inside the container. Only for running containers |
| **Restart** | Restarts the container |
| **Logs** | Shows the last 200 lines of its output, with timestamps |
| **Delete** | Removes the container, even while it runs |

::: warning
**Delete** loses the container's data unless it is stored in a volume.
:::

### Run a container

1. On the **Containers** tab, select **Run a container**.
2. Fill in:
   - **Image**, such as `nginx:alpine`;
   - **Container name**, such as `my-app`;
   - **Port on this server** (1024 to 65535) and **Port in the container**, if the container serves something;
   - **Environment variables (one NAME=value per line)**, such as `TZ=UTC`.
3. Select **Start**.

The panel downloads the image if needed and starts the container with the restart policy `unless-stopped`, so it comes back after a reboot. The port is published on `127.0.0.1` only.

### Terminal in a container

Select **Terminal** to open a shell inside a running container. The panel uses `bash` when the image has it, and `sh` otherwise. The session ends when you close the window or after 30 minutes without input.

## Compose projects

A Compose project is a `compose.yaml` that runs several containers together. The panel keeps each project in `/var/lib/panel-compose/<name>/compose.yaml`, readable by root only, and runs it as the Compose project `panel-<name>`.

### Create a project

1. Go to **Docker** → **Compose** and select **New project**.
2. Enter a **Project name**: lowercase letters, digits and dashes, up to 40 characters. Containers are named `panel-<name>-<service>-1`.
3. Write the file in the `compose.yaml` field. **Insert example** fills in a small working example.
4. Select **Create and start**.

The panel checks the file, saves it and starts the containers, pulling the images it needs. Relative paths in the file, such as `./data:/data`, mean the project's folder.

A minimal project:

```yaml
services:
  web:
    image: traefik/whoami
    restart: unless-stopped
    ports:
      - "127.0.0.1:8081:80"
```

`compose.yaml` can be up to 64 KB.

### Edit a project

Open the menu of a project and select **Edit**. Change the file and select **Save and apply**. The panel checks the new file, saves it, and recreates the containers whose configuration changed. Containers of services you removed from the file are removed too.

### Project actions

| Action | What it does |
|---|---|
| **Start** | Checks the file and starts the containers |
| **Stop** | Stops the containers |
| **Restart** | Restarts the containers |
| **Update images** | Checks the file, pulls newer images and recreates the containers |
| **Remove containers** | Stops and removes the containers. Volumes and `compose.yaml` are kept |
| **Logs** | The last 200 lines of each container |
| **Delete** | Removes the containers, networks and the project's folder with `compose.yaml`. Tick **Also delete its volumes (the data in them is lost)** to delete volumes too. Images are kept |

### Safety checks

Before it saves a project, and before every start and update, the panel asks Compose for the final configuration, with includes, extends and variables resolved. It refuses a project that would weaken the server:

| Refused | Why |
|---|---|
| `privileged: true` | A privileged container has full control of the server |
| `network_mode`, `pid`, `ipc`, `userns_mode` or `cgroup` set to `host`, or a network named `host` or with the `host` driver | The container would share the server's own namespace |
| `network_mode`, `pid` or `ipc` set to `container:<name>` for a container outside the project | The container would share another container's network or processes. For a service of the same project, use `service:<name>` |
| Any `cap_add` | Extra container privileges |
| Any `devices` or `device_cgroup_rules` | Host devices given to a container |
| `security_opt` other than `no-new-privileges` | Options such as `seccomp=unconfined` or `apparmor=unconfined` weaken the container's confinement |
| Any `sysctls` | Kernel settings |
| A port without `127.0.0.1` or `::1` as its host address, such as `"8080:80"`, or a port with no published number | Docker would listen on every address, past the firewall |
| A bind mount of `/etc`, `/root`, `/boot`, `/proc`, `/sys`, `/dev`, or anything inside them | System folders give a container control of the server |
| A bind mount of the Docker socket, `/var/run/docker.sock` or `/run/docker.sock`, or of a folder that contains it, such as `/`, `/var`, `/var/run` or `/run` | The socket gives a container control of Docker, and so of the server |
| A named volume whose `device` option is such a path, and secrets or configs read from such a path | The same folders, mounted another way |

Paths are checked as written and after following symbolic links. `/etc/localtime` and `/etc/timezone` may be mounted read-only (`:ro`), so a container can use the server's time zone.

When a check fails, the editor shows which service and setting were refused. Nothing is saved or started.

## Images

The **Images** tab lists the local images with their size, creation date, and the containers that use them (**Used by**).

- **Pull image** downloads an image, such as `nginx:alpine` or `ghcr.io/acme/api:1.4`, or its newer version when its tag has moved, in a task with a log. For a registry saved on the **Registries** tab, the panel signs in with its credentials (see [Private registries](#private-registries)).
- **Remove** deletes an image. If containers use it, the panel names them and asks again before it removes the image anyway.
- **Remove unused** deletes every image that no container uses. They are downloaded again when needed.

Images are also downloaded when you run a container, start a Compose project, or select **Update images**.

## Networks

Containers on the same network reach each other by name: on a network shared by containers named `api` and `db`, `api` connects to `db` at the address `db`.

The **Networks** tab lists Docker's networks: Docker's own (`bridge`, `host` and `none`), those of Compose projects and App store apps, and yours. Each shows its driver, subnet and gateway, whether it is **Internal**, the Compose project or app it belongs to, and the containers on it, running or stopped, with their address and aliases. The **Networks** column of the **Containers** tab shows the networks of each container.

### Create a network

1. Go to **Docker** → **Networks** and select **New network**.
2. Enter a **Network name**: 2 to 64 letters, digits, dots, dashes or underscores. `bridge`, `host`, `none` and names that start with `panel-` or `panelapp-` are kept for Docker and for the panel's projects and apps.
3. Optional: enter a **Subnet (optional)** from `/8` to `/29`, such as `172.30.0.0/24`, and a **Gateway (optional)** in it. Leave the subnet empty and Docker picks a free one; leave the gateway empty and it is the subnet's first address.
4. Optional: tick **Internal: its containers reach each other, but not the internet**.
5. Select **Create**.

The panel refuses a subnet that overlaps another Docker network or one of the server's own addresses, and the ranges `0.0.0.0/8`, `127.0.0.0/8`, `169.254.0.0/16` and `224.0.0.0` and above.

The panel creates bridge networks only, with IPv4 addresses. Overlay, macvlan and ipvlan networks need a swarm or kernel modules that a single server doesn't need.

### Connect a container

On a network's row, select **Connect a container**, choose the **Container** and, if you like, an **Alias (optional)**: another name by which the network's other containers reach it. The container joins the network at once, even while it runs, and keeps its other networks. The **×** next to a container on the network disconnects it.

Containers of a Compose project get the networks of their `compose.yaml` again when Compose recreates them (**Save and apply**, **Update images**): to keep a project's container on a network, write the network in its `compose.yaml` as an external network.

### Delete a network

**Delete** removes a network that no container uses, running or stopped: disconnect them first. Docker's own networks can't be deleted, and the networks of Compose projects and apps go away with their project or app.

## Volumes

A volume keeps a container's data outside the container, so it survives when the container is removed or recreated.

The **Volumes** tab lists Docker's volumes with the containers that use them, running or stopped, and the Compose project or app they belong to. A volume that Docker made for a container without a name is **Anonymous**.

### Create a volume

Select **New volume**, enter a **Volume name** (2 to 64 letters, digits, dots, dashes or underscores) and select **Create**. The volume uses Docker's `local` driver: its data is in `/var/lib/docker/volumes/<name>/_data` on this server.

A Compose project uses it as an external volume:

```yaml
services:
  cache:
    image: redis:7-alpine
    volumes:
      - cache-data:/data
volumes:
  cache-data:
    external: true
```

### Sizes

The list doesn't show sizes by itself, since measuring them reads every file of every volume. Select **Measure sizes** to measure them once: the panel walks each volume's folder at the lowest CPU and disk priority, without following symbolic links, and stops after one minute or two million files in all (a size then reads "over …"). One measurement runs at a time. Volumes of other drivers show no size.

### Delete a volume

**Delete** asks you to type the volume's name. The panel refuses while a container uses the volume, even a stopped one: remove the container first. A deleted volume's data can't be recovered.

### Remove unused volumes

**Remove unused** first lists the volumes that no container uses, running or stopped, none of them ticked. Tick the ones to remove, or select **Select all**, and confirm: the panel removes them one by one in a task with a log, and keeps a volume that a container started to use in the meantime.

The unused volumes of the panel's Compose projects and apps are never in that list, only named below it: a stopped project, or one whose containers were removed with **Remove containers**, still needs its data. Delete such a volume with **Delete** if you no longer need it, or delete the project with **Also delete its volumes (the data in them is lost)**.

## Private registries

To pull private images, such as from GitHub's `ghcr.io`, GitLab's registry or your own registry, save the registry's credentials on the **Registries** tab:

1. Select **Add registry**.
2. Enter the **Registry address**: the host name and, if needed, the port, such as `ghcr.io`, `registry.gitlab.com` or `registry.example.com:5000`. For Docker Hub, enter `docker.io`.
3. Enter the **User name** and the **Password or token**. When the registry offers tokens that can only read images, such as a GitHub token with `read:packages`, use one.
4. Select **Test**: the panel signs in with them and says whether the registry refused the password, couldn't be reached, or has a certificate that isn't trusted.
5. Select **Save**.

The panel keeps up to 20 registries, one sign-in for each address. It signs in over HTTPS only; plain HTTP is accepted only for `localhost` and `127.0.0.1`. The panel never changes Docker's settings, such as its `insecure-registries`.

**Edit** changes the user name or the password; leave **Password or token** empty to keep the saved one. A new address needs the password again: a saved password is only ever sent to the address it was saved for.

### When the panel uses them

The panel uses a registry's credentials when it downloads an image of that registry: **Pull image**, **Run a container**, when a Compose project starts, is saved, or updates its images (**Update images**), and when the [App store](./apps) installs, starts or updates an app. An image belongs to the registry at the start of its name: `ghcr.io/acme/api:1.4` to `ghcr.io`, and a name without a host, such as `nginx:alpine`, to Docker Hub (`docker.io`). The task's log names the registries whose credentials it used.

Images of other registries are pulled as before, without credentials. If you save your Docker Hub account (`docker.io`), the panel pulls Docker Hub images, the App store's too, with that account, within its pull limit rather than the anonymous one.

### How they are kept

- In the panel's database, readable by root only. The list shows only the password's last characters, and a read-only API key sees only the registries' addresses.
- For each command that needs them, the panel writes them into a temporary Docker configuration folder in `/run/nefo-docker`, readable by root only, gives it to Docker with `docker --config`, and deletes it when the command ends. The password is never on a command line or in a log, and `/root/.docker/config.json` is never written. **Test** works the same way, with `docker login` reading the password from its standard input.
- No Docker credential helper (such as `docker-credential-pass` or `docker-credential-secretservice`) is used for these commands.

Credentials that you saved yourself with `docker login` in `/root/.docker/config.json` still work for the registries the panel has no credentials for. But a command that uses the panel's credentials doesn't read that file: save every private registry a Compose project pulls from on the **Registries** tab.

## Moving to a new server

The [panel settings](./backups#panel-settings) backup holds, in the **Docker** group of [Move a whole server](./restore-new-server#move-a-whole-server):

- the networks you created, with their subnet, gateway and **Internal** setting. A network made outside the panel with settings the panel doesn't set (another driver, IPv6, driver options) is **By hand**, one whose subnet overlaps a network of the new server is **Refused**, and one with the same name there is **Already here**;
- the private registries with their credentials. One with the same address there is **Already here**.

Docker must be installed on the new server, or be in the backup's software, which the move installs first.

Containers you started, Compose projects, images and volumes aren't moved. App store apps come back with their app backups (see [App backups](./backups#app-backups)). To move a Compose project, copy its `compose.yaml` from `/var/lib/panel-compose/<name>/` and create the project again. To move a volume's data, stop the containers that write to it, back up its folder `/var/lib/docker/volumes/<name>/_data` with a **Folder** backup, create a volume with the same name on the new server, then restore the backup there.

## Docker apps from the App store

The [App store](./apps) installs Docker apps such as Ghost, Uptime Kuma, n8n and Gitea. They run as Compose projects that the panel writes from each app's recipe:

- Their files and data are in `/var/lib/panel-apps/<name>`, and the Compose project is called `panelapp-<name>`. They don't appear on the **Compose** tab, but their containers appear on the **Containers** tab.
- They go through the same safety checks as your own projects.
- Each Docker app gets its own website. Service apps such as PostgreSQL, MongoDB and Ollama have no website and listen on `127.0.0.1` only.

Manage these apps from **App store** → **Installed**, where you start, stop, update and back them up. See [App store](./apps) for removing them, and [Backups](./backups#app-backups) for their backups.

## Put a container on a website

A website can forward its visitors to a container's port on `127.0.0.1`. The web server then acts as a reverse proxy, and you can give the site an SSL certificate.

1. Publish the container's port on `127.0.0.1`, for example `127.0.0.1:8081:80` in `compose.yaml`, or **Port on this server** `8081` in **Run a container**.
2. Go to **Websites** and select **Add website**.
3. Enter the **Domain**, such as `app.example.com`.
4. In **Type**, choose **App (Node.js, Python, Java…) behind a proxy**.
5. In **Port the app listens on (127.0.0.1)**, enter the same port, `8081`.
6. Leave **Start command (optional)** empty: Docker runs the app.
7. Select **Create website**.

The port must be between 1024 and 65535, and not the panel's port, 3306 (MariaDB), 5432 (PostgreSQL), 6379 (Redis), 11211 (Memcached), 33060 (MySQL's X protocol) or 7809 (where Nefo 0.25 and older received Git webhooks). Two app websites can't use the same port, and an app website can't use the port of a [background program](./system#background-programs).

Then get a certificate for the site, see [SSL certificates](./ssl). See [Websites](./websites) for the site's other settings.

The **Reverse proxy to another address** type also works for a container: it forwards to any address, such as `http://127.0.0.1:8081`, with options for the Host header, WebSocket and a time limit. See [Reverse proxy websites](./websites#reverse-proxy-websites).
