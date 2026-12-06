---
title: Files
description: Browse, edit, upload, download, search, copy, move, compress and extract files in the browser, preview images and media, measure folder sizes, change owners, fix a website's permissions, and restore deleted items from the trash.
---

# Files

Nefo's **Files** page is a file manager in the browser: browse, edit text files of up to 2 MB, preview images, video and audio, upload up to 4 GB at a time, download, fetch a file from a URL, search by name or content, copy and move several items at once, compress and extract, measure folder sizes, change owners and fix a website's ownership and permissions, and restore deleted items from a 30-day trash. Inside a website's folder it works as the website's user and can't leave the folder.

This page covers each of these. The panel runs as root, so it also explains where you can go and what it refuses to change.

## Find your way

The file manager opens at `/var/www`, where each website has its folder, `/var/www/example.com`.

- Select a folder's name to open it. **Up** goes to the parent folder and **Refresh** reads the folder again.
- Each part of the path at the top is clickable. The house button (**Websites**) takes you back to `/var/www`.
- To jump to any folder, select the pencil button (**Type a path**), type an absolute path such as `/etc/nginx`, and select **Go**.
- The table shows **Name**, **Size**, **Permissions**, **Owner** and **Modified**. A folder with more than 5,000 items shows only the first 5,000.

## What you can reach

Outside website folders you work as root on the whole file system.

Inside a website's folder, `/var/www/example.com`, every operation is confined to that folder, and a badge with the domain appears next to the path:

- Paths can't climb out with `..`, and symbolic links can't point outside the folder. A hacked site that plants a link to `/etc` can't trick the panel into touching system files.
- New files and folders belong to the website's user, so its PHP can use them.
- Copying, moving, compressing or extracting between a website's folder and any other folder is refused. Download the file and upload it where you need it instead.
- While the website's [files are locked](./website-protection#lock-a-website-s-files), you can change only its writable folders and its `tmp` and `logs` folders. Elsewhere in the website's folder, the file manager refuses with a message that the files are locked. In such a website, it also changes nothing through a symbolic link: the website's user could put a link in a writable folder that points into a locked one.

These folders can't be deleted, renamed or have their permissions changed:

- `/`, `/bin`, `/boot`, `/dev`, `/etc`, `/home`, `/lib`, `/lib64`, `/opt`, `/proc`, `/root`, `/run`, `/sbin`, `/srv`, `/sys`, `/tmp`, `/usr`, `/var`;
- `/var/www`, `/var/lib`, `/var/log`, `/var/lib/nefo` and `/etc/nefo`;
- each website's own folder, such as `/var/www/example.com` (the files inside it can be changed);
- the trash folder, `/var/lib/panel-trash`, and the folders that hold it.

## Edit a file

1. Select the file's name. It opens in the editor.
2. Make your changes. Ctrl+S saves, and the Tab key inserts a tab.
3. Select **Save**, then **Close**.

The editor opens text files of up to 2 MB. Binary files and larger files are refused: download them instead. FIFOs and other special files are refused too, also when a file is swapped for one while it opens. A saved file keeps its permissions and owner. If you close the editor with unsaved changes, the panel asks first.

To create a file, select **New file**, enter a name in **Name of the new file** and select **OK**. To create a folder, select **New folder**. New files get permissions `0644` and new folders `0755`.

## Preview images, video and audio

Select the name of an image, a video or an audio file, or open its menu and select **Preview**. The preview opens in a window with a **Download** button.

| Kind | Extensions | Largest file |
|---|---|---|
| Images | `.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.avif`, `.bmp`, `.ico` | 20 MB |
| SVG drawings | `.svg` | 2 MB |
| Video | `.mp4`, `.m4v`, `.webm`, `.ogv` | 4 GB |
| Audio | `.mp3`, `.m4a`, `.ogg`, `.oga`, `.opus`, `.wav`, `.flac` | 4 GB |

- Video and audio play in the browser, which fetches only the parts it needs, so you can jump around in a large file.
- An SVG file can hold scripts. The panel shows it only as a picture, the way a web page shows an image, where nothing in it runs. Opened on its own, it is downloaded, never shown as a page of the panel. To edit an SVG file, open its menu and select **Edit**.
- Each extension has a fixed content type, and the panel tells the browser not to guess another one, so a web page renamed to `.png` is never run.
- PDF files and other documents aren't previewed: download them.

## Upload files

1. Open the folder you want to upload into.
2. Select **Upload** and choose one or more files.
3. If a file with the same name exists, the panel asks before it replaces it.

A progress bar shows the upload. One upload can be up to 4 GB in total. Uploaded files get permissions `0644`. Inside a website folder they belong to the website's user, elsewhere to root.

## Download a file

Open the menu of a file and select **Download**. Only files can be downloaded, not FIFOs or other special files. To download a folder, compress it first.

## Download from a URL

The server can fetch a file from the internet straight into a folder, without going through your computer.

1. Open the target folder and select **Download from URL**.
2. Enter the **File address (URL)** and select **Download**.
3. A log shows the progress. You can select **Hide (the download goes on)**.

The rules:

- Only `http` and `https` addresses, with at most 5 redirects.
- Files of up to 2 GB.
- The panel never downloads from the server's own network: loopback, private and link-local addresses (such as `127.0.0.1`, `10.x.x.x` and `169.254.169.254`), and the server's own addresses, are refused. This is checked again for every redirect.
- The file name comes from the server or from the URL. An existing file is never replaced: the panel adds ` (1)`, ` (2)` and so on.
- The file belongs to the folder's owner, with permissions `0640`.

## Search

1. Open the folder to search in.
2. Type in the search box (**Search this folder**) and press Enter.
3. In the dialog, adjust **Name contains**. To search text inside files, tick **Also search inside files** and fill in **Text in the file**.
4. Select **Search**.

Upper and lower case are treated the same. Select a result to open its folder. A text file also opens in the editor.

Limits keep one search from tying up the server:

| Limit | Value |
|---|---|
| Items looked at | 20,000 |
| Results | 200 |
| Time | 20 seconds |
| Text search | Skips binary files and files over 2 MB |
| Query length | 200 characters |

Symbolic links are listed but never followed. A search from `/` skips `/proc`, `/sys` and `/dev`. When a limit is reached, the panel says so: search a smaller folder or use more precise words.

## Compress and extract

### Compress

1. Tick the files and folders to pack.
2. Select **Compress** in the selection bar.
3. Enter the **Archive name (.zip or .tar.gz)** and select **OK**.

The archive is created in the current folder. Symbolic links and special files are left out.

### Extract

1. Open the menu of an archive and select **Extract**.
2. The field holds the current folder. Change it to extract somewhere else, then select **OK**.

The panel extracts `.zip`, `.tar.gz`, `.tgz` and `.tar` archives:

- Existing files with the same name are overwritten.
- Symbolic links and special files in the archive are skipped.
- Nothing is written through a symbolic link: a folder of the archive's paths that is a symbolic link on the server stops the extraction with a message, and a file the archive brings replaces a symbolic link of the same name instead of writing where it points. Inside a website's folder, the destination folder can't be a symbolic link either.
- In a website whose [files are locked](./website-protection#lock-a-website-s-files), every file and folder the archive creates must be in a writable folder.
- Files get permissions `0644`, or `0755` when they were executable. They belong to the website's user inside a website folder, and to root elsewhere.
- Archives with more than 20 GB of content or more than 500,000 files are refused.

Compressing and extracting run as tasks with a live log, so they go on if you leave the page.

## Copy and move

1. Tick the items and select **Copy** or **Move** in the selection bar. A bar shows what you picked. It stays while you open other folders.
2. Open the target folder and select **Copy here** or **Move here**. The cross button cancels.
3. If items with the same names are already there, the panel asks what to do with them:
   - **Skip**: what is already there stays as it is, and these items are left out;
   - **Replace**: what is already there goes to the trash, where it can be restored;
   - **Keep both**: the new items get a free name, such as `name (1)`.

Copying and moving run as tasks with a live log, so they go on if you leave the page. The rules:

- Inside a website's folder, copies belong to the website's user and keep their permissions and modification times. Outside website folders, root's copies keep their owners too.
- Symbolic links are copied as links and never followed. Inside a website's folder, a link is copied only when it points inside that folder. Other links are left out and listed in the log.
- Inside a website's folder, the panel copies only what the website's user could read itself. A file that is also a hard link to a file the website doesn't own, such as `/etc/shadow`, is left out, and so are FIFOs and other special files.
- A move on the same disk only renames the items. A move to another disk copies them, then deletes the originals, and only when everything was copied.
- Copying or moving between a website's folder and any other folder, or a folder into itself, is refused, and so is moving a website's own folders. A copy that needs more space than the disk has free is refused before it starts. One copy or move takes up to 1,000 selected items.

## Rename or move

Open the menu of an item and select **Rename**, then enter the new name and select **OK**. The new name is read relative to the current folder, so a path such as `old/index.html` or `../index.html` moves the item within the same website or the same part of the server.

## Folder sizes {#folder-sizes}

Select **Folder sizes** in the toolbar to measure the current folder and each folder in it. The **Size** column then shows the size of each folder, and a line above the table shows the total, with the number of files and folders. To measure one folder, open its menu and select **Calculate size**.

- Sizes are the disk space the files take, as `du` counts it: a file with several hard links counts once.
- Symbolic links are never followed, and the walk stays on one disk. Mount points inside the folder, such as bind mounts and other disks, are left out and named in the line above the table, so nothing counts twice. From `/`, it also skips `/proc`, `/sys`, `/dev` and `/run`.
- It runs at the lowest CPU priority and a low disk priority, one folder at a time, and stops after 1,000,000 items or 30 seconds. The size then starts with `≥`.

To see what takes the space on the whole server, use [**Disk usage**](./os#disk-usage) on the **System** page.

## Change permissions

Select the permissions of an item in the **Permissions** column, or open its menu and select **Permissions**. Enter the new value in octal, for example `0644` for files or `0755` for folders, and select **OK**.

Values go up to `0777`. Setuid, setgid and sticky bits can't be set here.

The **Owner** column shows the owner and group.

## Change the owner

Inside a website's folder, items can belong to the website's user or to root:

1. Tick the items and select **Owner** in the selection bar, or open the menu of one item and select **Owner**.
2. Choose the website's user or **root**. For folders, tick **Also everything inside the folders** to change their content too.
3. Select **Change owner**.

- With the website's user as owner, PHP, the website's apps and its SFTP account can change the items. Folders the website writes to, such as uploads and caches, need this.
- With **root** as owner, the website's group stays, so the website can still read the items when their permissions let the group read, but can't change them.
- A symbolic link is changed itself, never what it points to. A file that is also a hard link to a file the website doesn't own is left as it is, and so are FIFOs and other special files.

Outside website folders, the file manager doesn't change owners. Use the [terminal](./system#terminal) for that.

## Fix ownership and permissions {#fix-ownership-and-permissions}

After files were uploaded as root over SSH, or a plugin set `777` on its folders, a website's files can have the wrong owner or permissions. In any folder of a website, select **Fix permissions** in the toolbar and confirm with **Fix**. Everything in the website's folder gets the owner and permissions the panel gives a new website:

| What | Permissions |
|---|---|
| The website's folder, `public` and `logs` | `750` |
| `tmp` | `700` |
| Other folders | `750` |
| Files | `640`, or `750` for programs |
| `wp-config.php`, `.env`, and files only the website's user could read | `600` |

- The website's user owns everything, so PHP and its SFTP account can update the website. The web server reads the files through the website's group. Nobody else can read them.
- Write permission for the group and for others is removed, so `777` uploads become `750`. A file that only its owner could read stays private, and a file without write permission for its owner stays read-only, such as Drupal's `settings.php`.
- Symbolic links are never followed: a link gets its own owner changed. Files that are also hard links to files the website doesn't own, FIFOs and other special files are left as they are and listed in the log.
- When the website's [files are locked](./website-protection#lock-a-website-s-files), the panel unlocks them for the change and locks them again.
- An app installed by the panel's first versions keeps its container's data in the website's `data` folder. That folder is left as it is.

The change runs as a task with a live log. On a large website it can take a few minutes.

## Delete files and the trash

1. Tick the items, or open the menu of one, and select **Delete**.
2. By default the items go to the trash: select **Move to trash**.
3. To skip the trash, tick **Delete permanently (skip the trash)** and select **Delete permanently**.

::: danger
Permanently deleted items, including folders with all their content, can't be recovered.
:::

### Restore from the trash

1. Open a folder of the website whose files you want back, or any folder outside the websites for the rest of the server.
2. Select **Trash**.
3. Select **Restore** next to the item.

Each website has its own trash, and the rest of the server shares one. The item goes back to the path it came from, with its owner and permissions. Missing parent folders are created. If something else is at that path now, restore is refused: move it away first.

In the trash you can also **Delete** one item for good, or select **Empty trash**. The list shows the 1,000 most recently deleted items.

### How long items stay

Items stay in the trash for **30 days**. The panel checks every hour and removes older items for good.

- The trash is kept in `/var/lib/panel-trash/<domain>`, or `/var/lib/panel-trash/_server` for the rest of the server. Only root can read it, so a website's user can't reach its deleted files.
- Items in the trash still take disk space. Delete very large files permanently.
- An item larger than 1 GB that sits on another disk than the trash can't be moved there. Delete it permanently instead.
- Deleting a website also deletes its trash.
