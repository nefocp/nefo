# Releasing

Releases are built by GitHub Actions when a tag such as `v1.2.0` is pushed (see `.github/workflows/release.yml`). Each release contains:

- `nefo-linux-amd64` and `nefo-linux-arm64`
- `install.sh`
- `VERSION`
- `checksums.txt` (SHA-256 of the two programs, `install.sh` and `VERSION`)
- `checksums.txt.sig` (Ed25519 signature of `checksums.txt`)
- `appstore-catalog.json` and `appstore-catalog.json.sig`: the App store catalog (`internal/appstore/catalog.json`), signed on its own. Panels fetch it once a day from the latest release and use it only when its `catalog_version` is higher than the one built into them, so a catalog fix can ship without a new binary: raise `catalog_version`, then run `make release` and replace these two files on the latest release.

`install.sh` and `nefo update` refuse a download whose checksum does not match, and refuse a `checksums.txt` that is not signed by the project's key. Because `VERSION` is in `checksums.txt` (in every release after 0.24.1), the signature also covers the version: `nefo update` and the panel's update refuse a release that is not newer than the installed version (an older signed release served again by whoever can change the download), unless the administrator runs `nefo update --downgrade`, and they refuse a release whose `checksums.txt` has no `VERSION` line. Keep `VERSION` in the `sha256sum` line of the Makefile. So an attacker who can change the release files on GitHub, or in transit, cannot get their own binary installed by an update: `nefo update` checks with the key built into the installed binary. A first install is different: `install.sh` itself comes from nefo.io (or GitHub) and carries the key it checks with, so a changed `install.sh` can carry another key: whoever can change nefo.io's files or the release files can change what a new server installs. And the signing key is the GitHub Actions secret `RELEASE_SIGNING_KEY`, so whoever controls the repository can sign a release.

## The installer on nefo.io

The install command in the README and on the website uses `https://nefo.io/install.sh`. The website build writes that file the way the release build writes its `install.sh` (the public key put in before the line `NEFO_SIGNING_KEY`; `writeInstaller` in `site/.vitepress/config.mts`), so a site built from a release's commit serves the same file as that release. Deploy the website from the release's commit after every release, and before you deploy, check that the two files match:

```sh
curl -fsSL https://github.com/nefocp/nefo/releases/download/v1.2.0/checksums.txt | grep ' install.sh$'
sha256sum site/.vitepress/dist/install.sh
```

Keep `scripts/install.sh` unchanged between a release and the website deploy that follows it.

## The public demo

The live demo is the panel's own interface running in the visitor's browser on sample data, with no server behind it. `web/src/demo/` answers the interface's API calls: GET from fixtures recorded from a seeded test panel (`web/src/demo/data/`), actions with a made-up success that changes the data until the page is reloaded, and "Not available in the demo" for whatever needs a real server (terminals, file editing and uploads, imports, the database tools, updates, reboots, two-factor setup). `npm run build` never includes it: only `npm run build:demo` (vite `--mode demo`) starts the interface from `web/src/demo/main.js`.

Re-record the fixtures at each release, so the demo shows that release's pages:

1. Start a throwaway Ubuntu 24.04 container with systemd and at least 1 GB of memory, running the release's binary the way the project's test sandbox does: unit `paneltest`, `nefo init --dev` (127.0.0.1:8080, entrance `dev`), data and the admin password in `/root/paneltest`, host name `sandbox`. The seed installs software, Docker apps and a fake DNS provider in a network namespace, so the container must allow that (the sandbox's privileged container does).
2. Seed it (about 6 minutes; it ends with `ALL PASSED`):

   ```sh
   docker cp web/scripts/demo/fakedns.py CONTAINER:/root/fakedns.py
   docker exec -i CONTAINER bash -s < web/scripts/demo/seed.sh
   ```

3. Make the panel reachable from the machine with the repository (an SSH tunnel to the container's port 8080, say) and record:

   ```sh
   node web/scripts/demo/record.mjs --url http://127.0.0.1:PORT/dev/ --password-file PASSWORD_FILE
   ```

   It writes the raw recording outside the repository (`../demo-raw.json`; it holds the test panel's secrets: delete it afterwards), then `web/src/demo/data/` (fixtures, App store logos, file previews, the route table read from `internal/api`). It stops with an error when `check.mjs` finds a private or server address, `sandbox`, a PEM block, a password hash or a long random token in the fixtures. `--from-raw FILE` cleans an earlier raw recording again.

   The Docker page's networks keep addresses of Docker's own pool (172.16.0.0/12), numbered again as on a fresh Docker host; `check.mjs` allows them in those fields only.

   Two environment variables keep machine-specific values out of the repository: `DEMO_HOST_ADDRESSES` (comma-separated public addresses of the machine that ran the test panel, replaced by the sample server's address) and `DEMO_FORBIDDEN` (comma-separated strings the fixtures must never contain, such as a real panel's address and port). Set them in your shell when recording; never write their values into this file or the scripts.
4. Build and look at it:

   ```sh
   cd web && npm run build:demo && npx vite preview --mode demo
   ```

5. Copy the contents of `web/dist-demo/` to the demo's website, demo.nefo.io (`/var/www/demo.nefo.io/public` on the server that hosts nefo.io, owned by `demo_nefo_io`, folders 0750 and files 0640), replacing the old files, the way the website is deployed. They are static files only; the page has `noindex`, and it requests nothing outside its own folder.
6. Delete the container and the raw recording.

The README's screenshots and GIF (`.github/readme/`) are taken from this build.

## One-time setup: the signing key

1. On an offline or otherwise trusted machine, create the key pair:

   ```sh
   openssl genpkey -algorithm ed25519 -out release.key
   openssl pkey -in release.key -pubout -out internal/update/release.pub
   ```

2. Commit `internal/update/release.pub`. It is built into the nefo binary, and the release build copies it into `install.sh`.
3. Add the content of `release.key` as the repository secret `RELEASE_SIGNING_KEY` (*Settings → Secrets and variables → Actions*).
4. Keep an offline backup of `release.key`, and never commit it.

While `internal/update/release.pub` is empty, builds are development builds: they do not check signatures, and the release workflow warns that the release is unsigned.

## Making a release

```sh
git tag -a v1.2.0 -m "Nefo 1.2.0"
git push origin v1.2.0
```

Tags are annotated, not signed: the release workflow signs the release files instead.

To build a release locally: `make release VERSION=v1.2.0 SIGNING_KEY=/path/to/release.key`.

`install.sh` passes its setup options (after `--`, or in `NEFO_SETUP`) to the `nefo setup` of the binary it downloads, after checking them with `nefo setup --check`. Releases before `nefo setup` existed refuse every option, so an installer run with options and an older `NEFO_VERSION` stops before configuring anything. When you change the installer, test it in fresh containers both without options (it must behave as before) and with them.

## If the key is lost or leaked

Create a new key pair, commit the new `release.pub`, and publish a release signed with the **old** key (if you still have it) that contains the new public key. Servers that install that release then trust the new key. If the old key leaked, announce it in a security advisory: installations must then be updated by hand (`install.sh` from a trusted copy).
