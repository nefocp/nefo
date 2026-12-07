---
title: Docker
description: Jalankan kontainer dan proyek Compose, buka terminal di dalam kontainer, kelola image, jaringan, dan volume, unduh image privat, dan tempatkan kontainer di situs web di balik reverse proxy.
---

# Docker

Nefo menginstal Docker dari distribusi Anda dan mengelola kontainer, proyek Compose, image, jaringan, dan volume di halaman **Docker**, dengan terminal di setiap kontainer, serta mengunduh image privat dengan kredensial yang Anda simpan. Nefo memublikasikan port kontainer hanya di 127.0.0.1, jadi Anda menjangkaunya lewat situs web, dan menolak proyek Compose yang akan melemahkan server, seperti kontainer privileged atau port yang terbuka ke internet.

Halaman ini membahas setiap tab, pemeriksaan keamanan yang dijalankan panel pada proyek Compose, bagaimana aplikasi Docker dari Toko aplikasi masuk ke dalamnya, dan cara membuat kontainer bisa diakses publik melalui situs web.

## Menginstal Docker {#install-docker}

Buka **Perangkat lunak** → **Docker** dan pilih **Instal**. Panel menginstal `docker.io` dari distribusi Anda, beserta plugin Compose-nya jika tersedia. Item menu **Docker** muncul setelah Docker terinstal.

Jika plugin Compose hilang di kemudian hari, panel menginstalnya saat pertama kali Anda menjalankan proyek Compose.

Debian 12 tidak punya Compose v2 sendiri. Di sana panel mengambil plugin Compose, dan hanya paket itu, dari repositori Docker (`download.docker.com`). Panel mencocokkan kunci tanda tangan repositori dengan kunci yang ada di dalam Nefo, dan menyematkan apt agar Docker sendiri (`docker.io`) tetap berasal dari Debian, dengan pembaruan keamanan dari Debian. Plugin diperbarui bersama paket Anda yang lain. Menghapus Docker juga menghapus repositori itu. Tab **Compose** menampilkan versi plugin dan asalnya.

Di Debian 13, perintah `docker` ada di paketnya sendiri, `docker-cli`, dan Compose v2 adalah paket `docker-compose` milik Debian. Panel memasang keduanya bersama Docker, dari Debian.

Untuk mencopot Docker, lihat [Perangkat lunak](./software#when-an-uninstall-is-refused). Pencopotan ditolak selama masih ada kontainer, proyek Compose, atau aplikasi Docker.

## Mengapa port tetap di 127.0.0.1 {#why-ports-stay-on-127-0-0-1}

Port yang dipublikasikan Docker melewati firewall ufw: kontainer yang dipublikasikan di semua alamat terbuka ke internet, apa pun aturan ufw-nya. Jadi panel:

- memublikasikan kontainer yang dijalankannya hanya di `127.0.0.1`;
- menolak proyek Compose yang memublikasikan port di alamat lain.

Untuk membuat kontainer bisa diakses publik, letakkan situs web di depannya. Lihat [Menempatkan kontainer di situs web](#put-a-container-on-a-website).

## Kontainer {#containers}

Tab **Kontainer** menampilkan setiap kontainer di server, berjalan atau tidak, beserta image, status, port, dan jaringannya. Kontainer dari proyek Compose dan dari aplikasi Toko aplikasi juga muncul di sini.

Baris setiap kontainer punya tombol **Jalankan** atau **Hentikan**, dan tindakan lain ada di menunya:

| Tindakan | Fungsinya |
|---|---|
| **Jalankan** / **Hentikan** | Menjalankan atau menghentikan kontainer |
| **Terminal** | Membuka shell di dalam kontainer. Hanya untuk kontainer yang sedang berjalan |
| **Mulai ulang** | Memulai ulang kontainer |
| **Log** | Menampilkan 200 baris terakhir keluarannya, dengan stempel waktu |
| **Hapus** | Menghapus kontainer, bahkan saat sedang berjalan |

::: warning
**Hapus** menghilangkan data kontainer kecuali data itu disimpan di volume.
:::

### Menjalankan kontainer {#run-a-container}

1. Di tab **Kontainer**, pilih **Jalankan kontainer**.
2. Isi:
   - **Image**, seperti `nginx:alpine`;
   - **Nama kontainer**, seperti `my-app`;
   - **Port di server ini** (1024 sampai 65535) dan **Port di kontainer**, jika kontainer menyajikan sesuatu;
   - **Variabel lingkungan (satu NAME=value per baris)**, seperti `TZ=UTC`.
3. Pilih **Jalankan**.

Panel mengunduh image jika diperlukan dan menjalankan kontainer dengan kebijakan restart `unless-stopped`, jadi kontainer kembali berjalan setelah reboot. Port hanya dipublikasikan di `127.0.0.1`.

### Terminal di dalam kontainer {#terminal-in-a-container}

Pilih **Terminal** untuk membuka shell di dalam kontainer yang sedang berjalan. Panel memakai `bash` jika image memilikinya, dan `sh` jika tidak. Sesi berakhir saat Anda menutup jendela atau setelah 30 menit tanpa masukan.

## Proyek Compose {#compose-projects}

Proyek Compose adalah `compose.yaml` yang menjalankan beberapa kontainer bersama-sama. Panel menyimpan setiap proyek di `/var/lib/panel-compose/<name>/compose.yaml`, yang hanya bisa dibaca root, dan menjalankannya sebagai proyek Compose `panel-<name>`.

### Membuat proyek {#create-a-project}

1. Buka **Docker** → **Compose** dan pilih **Proyek baru**.
2. Masukkan **Nama proyek**: huruf kecil, angka, dan tanda hubung, paling banyak 40 karakter. Kontainer diberi nama `panel-<name>-<service>-1`.
3. Tulis file di kolom `compose.yaml`. **Sisipkan contoh** mengisi contoh kecil yang berfungsi.
4. Pilih **Buat dan jalankan**.

Panel memeriksa file, menyimpannya, dan menjalankan kontainer, sambil menarik image yang dibutuhkan. Path relatif di file, seperti `./data:/data`, berarti folder proyek.

Proyek minimal:

```yaml
services:
  web:
    image: traefik/whoami
    restart: unless-stopped
    ports:
      - "127.0.0.1:8081:80"
```

`compose.yaml` bisa berukuran hingga 64 KB.

### Mengedit proyek {#edit-a-project}

Buka menu sebuah proyek dan pilih **Edit**. Ubah file dan pilih **Simpan dan terapkan**. Panel memeriksa file baru, menyimpannya, dan membuat ulang kontainer yang konfigurasinya berubah. Kontainer dari layanan yang Anda hapus dari file juga dihapus.

### Tindakan proyek {#project-actions}

| Tindakan | Fungsinya |
|---|---|
| **Jalankan** | Memeriksa file dan menjalankan kontainer |
| **Hentikan** | Menghentikan kontainer |
| **Mulai ulang** | Memulai ulang kontainer |
| **Perbarui image** | Memeriksa file, menarik image yang lebih baru, dan membuat ulang kontainer |
| **Hapus kontainer** | Menghentikan dan menghapus kontainer. Volume dan `compose.yaml` dipertahankan |
| **Log** | 200 baris terakhir dari setiap kontainer |
| **Hapus** | Menghapus kontainer, jaringan, dan folder proyek beserta `compose.yaml`. Centang **Hapus juga volume-nya (datanya akan hilang)** untuk ikut menghapus volume. Image dipertahankan |

### Pemeriksaan keamanan {#safety-checks}

Sebelum menyimpan proyek, dan sebelum setiap kali proyek dijalankan dan diperbarui, panel meminta konfigurasi akhir dari Compose, dengan include, extends, dan variabel yang sudah di-resolve. Panel menolak proyek yang akan melemahkan server:

| Ditolak | Alasan |
|---|---|
| `privileged: true` | Kontainer privileged punya kendali penuh atas server |
| `network_mode`, `pid`, `ipc`, `userns_mode`, atau `cgroup` diatur ke `host`, atau jaringan bernama `host` atau dengan driver `host` | Kontainer akan berbagi namespace milik server itu sendiri |
| `network_mode`, `pid`, atau `ipc` diatur ke `container:<name>` untuk kontainer di luar proyek | Kontainer akan berbagi jaringan atau proses kontainer lain. Untuk layanan dari proyek yang sama, gunakan `service:<name>` |
| `cap_add` apa pun | Hak istimewa kontainer tambahan |
| `devices` atau `device_cgroup_rules` apa pun | Perangkat host diberikan ke kontainer |
| `security_opt` selain `no-new-privileges` | Opsi seperti `seccomp=unconfined` atau `apparmor=unconfined` melemahkan isolasi kontainer |
| `sysctls` apa pun | Pengaturan kernel |
| Port tanpa `127.0.0.1` atau `::1` sebagai alamat host-nya, seperti `"8080:80"`, atau port tanpa nomor yang dipublikasikan | Docker akan mendengarkan di semua alamat, melewati firewall |
| Bind mount `/etc`, `/root`, `/boot`, `/proc`, `/sys`, `/dev`, atau apa pun di dalamnya | Folder sistem memberi kontainer kendali atas server |
| Bind mount socket Docker, `/var/run/docker.sock` atau `/run/docker.sock`, atau folder yang memuatnya, seperti `/`, `/var`, `/var/run`, atau `/run` | Socket memberi kontainer kendali atas Docker, dan dengan demikian atas server |
| Named volume yang opsi `device`-nya berupa path seperti itu, serta secret atau config yang dibaca dari path seperti itu | Folder yang sama, di-mount dengan cara lain |

Path diperiksa sebagaimana ditulis dan setelah mengikuti tautan simbolik. `/etc/localtime` dan `/etc/timezone` boleh di-mount hanya-baca (`:ro`), agar kontainer bisa memakai zona waktu server.

Jika pemeriksaan gagal, editor menunjukkan layanan dan pengaturan mana yang ditolak. Tidak ada yang disimpan atau dijalankan.

## Image {#images}

Tab **Image** menampilkan image lokal beserta ukuran, tanggal pembuatan, dan kontainer yang memakainya (**Dipakai oleh**).

- **Unduh image** mengunduh sebuah image, seperti `nginx:alpine` atau `ghcr.io/acme/api:1.4`, atau versi barunya bila tag-nya sudah berpindah, dalam tugas dengan log. Untuk registry yang disimpan di tab **Registry**, panel masuk dengan kredensialnya (lihat [Registry privat](#private-registries)).
- **Hapus** menghapus image. Jika ada kontainer yang memakainya, panel menyebutkan kontainer-kontainer itu dan bertanya lagi sebelum tetap menghapus image tersebut.
- **Hapus yang tidak terpakai** menghapus setiap image yang tidak dipakai kontainer mana pun. Image itu diunduh lagi saat dibutuhkan.

Image juga diunduh saat Anda menjalankan kontainer, menjalankan proyek Compose, atau memilih **Perbarui image**.

## Jaringan {#networks}

Kontainer di jaringan yang sama saling menjangkau lewat nama: di jaringan dengan dua kontainer bernama `api` dan `db`, `api` terhubung ke `db` di alamat `db`.

Tab **Jaringan** menampilkan jaringan Docker: jaringan bawaan Docker (`bridge`, `host`, dan `none`), jaringan proyek Compose dan aplikasi Toko aplikasi, serta jaringan Anda. Setiap jaringan menunjukkan driver, subnet, dan gateway-nya, apakah jaringan itu **Internal**, proyek Compose atau aplikasi pemiliknya, dan kontainer yang terhubung, berjalan atau berhenti, beserta alamat dan aliasnya. Kolom **Jaringan** di tab **Kontainer** menunjukkan jaringan setiap kontainer.

### Membuat jaringan {#create-a-network}

1. Buka **Docker** → **Jaringan** dan pilih **Jaringan baru**.
2. Masukkan **Nama jaringan**: 2 sampai 64 huruf, angka, titik, tanda hubung, atau garis bawah. `bridge`, `host`, `none`, dan nama yang diawali `panel-` atau `panelapp-` disediakan untuk Docker serta proyek dan aplikasi panel.
3. Opsional: masukkan **Subnet (opsional)** dari `/8` sampai `/29`, misalnya `172.30.0.0/24`, dan **Gateway (opsional)** di dalamnya. Biarkan subnet kosong agar Docker memilih yang masih bebas; biarkan gateway kosong agar gateway-nya alamat pertama subnet.
4. Opsional: centang **Internal: kontainernya saling terhubung, tetapi tidak bisa ke internet**.
5. Pilih **Buat**.

Panel menolak subnet yang tumpang tindih dengan jaringan Docker lain atau dengan salah satu alamat server ini sendiri, serta rentang `0.0.0.0/8`, `127.0.0.0/8`, `169.254.0.0/16`, dan `224.0.0.0` ke atas.

Panel hanya membuat jaringan bridge, dengan alamat IPv4. Jaringan overlay, macvlan, dan ipvlan butuh swarm atau modul kernel yang tidak diperlukan satu server.

### Menghubungkan kontainer {#connect-a-container}

Di baris sebuah jaringan, pilih **Hubungkan kontainer**, pilih **Kontainer** dan, jika mau, **Alias (opsional)**: nama lain yang dipakai kontainer lain di jaringan itu untuk menjangkaunya. Kontainer langsung masuk ke jaringan, meski sedang berjalan, dan tetap berada di jaringan lainnya. Tanda **×** di samping kontainer di jaringan itu memutuskannya.

Kontainer proyek Compose kembali ke jaringan yang tertulis di `compose.yaml`-nya setiap kali Compose membuatnya ulang (**Simpan dan terapkan**, **Perbarui image**): agar kontainer sebuah proyek tetap di suatu jaringan, tulis jaringan itu di `compose.yaml` proyek sebagai jaringan eksternal.

### Menghapus jaringan {#delete-a-network}

**Hapus** menghapus jaringan yang tidak dipakai kontainer mana pun, berjalan atau berhenti: putuskan dulu kontainernya. Jaringan bawaan Docker tidak bisa dihapus, dan jaringan proyek Compose serta aplikasi dihapus bersama proyek atau aplikasinya.

## Volume {#volumes}

Volume menyimpan data kontainer di luar kontainer, jadi datanya tetap ada saat kontainer dihapus atau dibuat ulang.

Tab **Volume** menampilkan volume Docker beserta kontainer yang memakainya, berjalan atau berhenti, dan proyek Compose atau aplikasi pemiliknya. Volume yang dibuat Docker untuk kontainer tanpa nama ditandai **Anonim**.

### Membuat volume {#create-a-volume}

Pilih **Volume baru**, masukkan **Nama volume** (2 sampai 64 huruf, angka, titik, tanda hubung, atau garis bawah), lalu pilih **Buat**. Volume memakai driver `local` Docker: datanya ada di `/var/lib/docker/volumes/<name>/_data` di server ini.

Proyek Compose memakainya sebagai volume eksternal:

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

### Ukuran {#sizes}

Daftar tidak menampilkan ukuran dengan sendirinya, karena mengukurnya berarti membaca setiap berkas di setiap volume. Pilih **Ukur ukuran** untuk mengukurnya sekali: panel menelusuri folder setiap volume dengan prioritas CPU dan disk terendah, tanpa mengikuti tautan simbolik, dan berhenti setelah satu menit atau dua juta berkas secara total (ukurannya lalu tertulis "lebih dari …"). Hanya satu pengukuran berjalan dalam satu waktu. Volume dari driver lain tidak menampilkan ukuran.

### Menghapus volume {#delete-a-volume}

**Hapus** meminta Anda mengetik nama volume. Panel menolak selama ada kontainer yang memakai volume itu, meski kontainernya berhenti: hapus kontainernya dulu. Data volume yang sudah dihapus tidak bisa dipulihkan.

### Menghapus volume yang tidak terpakai {#remove-unused-volumes}

**Hapus yang tidak terpakai** lebih dulu menampilkan volume yang tidak dipakai kontainer mana pun, berjalan atau berhenti, belum ada yang dicentang. Centang yang ingin dihapus, atau pilih **Pilih semua**, lalu konfirmasi: panel menghapusnya satu per satu dalam tugas dengan log, dan menyimpan volume yang mulai dipakai sebuah kontainer di sela-sela itu.

Volume yang tidak terpakai milik proyek Compose dan aplikasi panel tidak pernah masuk ke daftar itu, hanya disebutkan di bawahnya: proyek yang dihentikan, atau yang kontainernya dihapus dengan **Hapus kontainer**, masih membutuhkan datanya. Jika tidak diperlukan lagi, hapus volume itu dengan **Hapus**, atau hapus proyeknya dengan **Hapus juga volume-nya (datanya akan hilang)**.

## Registry privat {#private-registries}

Untuk mengunduh image privat, misalnya dari `ghcr.io` milik GitHub, registry GitLab, atau registry Anda sendiri, simpan kredensial registry itu di tab **Registry**:

1. Pilih **Tambah registry**.
2. Masukkan **Alamat registry**: nama host dan, jika perlu, port-nya, misalnya `ghcr.io`, `registry.gitlab.com`, atau `registry.example.com:5000`. Untuk Docker Hub, masukkan `docker.io`.
3. Masukkan **Nama pengguna** dan **Kata sandi atau token**. Jika registry menyediakan token yang hanya bisa membaca image, seperti token GitHub dengan `read:packages`, pakailah token itu.
4. Pilih **Uji**: panel masuk dengan kredensial itu dan memberi tahu apakah registry menolak kata sandinya, tidak bisa dijangkau, atau sertifikatnya tidak dipercaya.
5. Pilih **Simpan**.

Panel menyimpan paling banyak 20 registry, satu kredensial untuk setiap alamat. Panel hanya masuk lewat HTTPS; HTTP biasa hanya diterima untuk `localhost` dan `127.0.0.1`. Panel tidak pernah mengubah pengaturan Docker, seperti `insecure-registries`-nya.

**Ubah** mengganti nama pengguna atau kata sandi; biarkan **Kata sandi atau token** kosong untuk tetap memakai yang tersimpan. Alamat baru memerlukan kata sandi lagi: kata sandi yang tersimpan hanya dikirim ke alamat tempat ia disimpan.

### Kapan panel memakainya {#when-the-panel-uses-them}

Panel memakai kredensial sebuah registry saat mengunduh image dari registry itu: **Unduh image**, **Jalankan kontainer**, saat proyek Compose dijalankan, disimpan, atau memperbarui image-nya (**Perbarui image**), dan saat [Toko aplikasi](./apps) memasang, menjalankan, atau memperbarui aplikasi. Sebuah image milik registry yang ada di awal namanya: `ghcr.io/acme/api:1.4` milik `ghcr.io`, dan nama tanpa host, seperti `nginx:alpine`, milik Docker Hub (`docker.io`). Log tugas menyebutkan registry yang kredensialnya dipakai.

Image dari registry lain diunduh seperti sebelumnya, tanpa kredensial. Jika Anda menyimpan akun Docker Hub (`docker.io`), panel mengunduh image Docker Hub, termasuk image Toko aplikasi, dengan akun itu, dalam batas unduhan akun tersebut, bukan batas anonim.

### Cara penyimpanannya {#how-they-are-kept}

- Di basis data panel, yang hanya bisa dibaca root. Daftar hanya menampilkan beberapa karakter terakhir kata sandi, dan kunci API hanya-baca hanya melihat alamat registry.
- Untuk setiap perintah yang memerlukannya, panel menuliskannya ke folder konfigurasi Docker sementara di `/run/nefo-docker` yang hanya bisa dibaca root, memberikannya ke Docker dengan `docker --config`, lalu menghapusnya saat perintah selesai. Kata sandi tidak pernah ada di baris perintah atau di log, dan `/root/.docker/config.json` tidak pernah ditulis. **Uji** bekerja dengan cara yang sama, dengan `docker login` membaca kata sandi dari input standarnya.
- Perintah-perintah ini tidak memakai credential helper Docker apa pun (seperti `docker-credential-pass` atau `docker-credential-secretservice`).

Kredensial yang Anda simpan sendiri dengan `docker login` di `/root/.docker/config.json` tetap berlaku untuk registry yang kredensialnya tidak dimiliki panel. Namun perintah yang memakai kredensial panel tidak membaca berkas itu: simpan di tab **Registry** setiap registry privat tempat sebuah proyek Compose mengunduh image.

## Pindah ke server baru {#moving-to-a-new-server}

Cadangan [pengaturan panel](./backups#panel-settings) memuat, di grup **Docker** pada [Memindahkan seluruh server](./restore-new-server#move-a-whole-server):

- jaringan yang Anda buat, beserta subnet, gateway, dan pengaturan **Internal**-nya. Jaringan yang dibuat di luar panel dengan pengaturan yang tidak diatur panel (driver lain, IPv6, opsi driver) berstatus **Manual**, jaringan yang subnet-nya tumpang tindih dengan jaringan di server baru berstatus **Ditolak**, dan jaringan dengan nama yang sama di sana berstatus **Sudah ada**;
- registry privat beserta kredensialnya. Registry dengan alamat yang sama di sana berstatus **Sudah ada**.

Docker harus sudah terpasang di server baru, atau ada di perangkat lunak dalam cadangan, yang dipasang lebih dulu oleh proses pemindahan.

Kontainer yang Anda jalankan, proyek Compose, image, dan volume tidak ikut dipindahkan. Aplikasi Toko aplikasi kembali bersama cadangan aplikasinya (lihat [Cadangan aplikasi](./backups#app-backups)). Untuk memindahkan proyek Compose, salin `compose.yaml`-nya dari `/var/lib/panel-compose/<name>/` lalu buat proyeknya lagi. Untuk memindahkan data sebuah volume, hentikan kontainer yang menulis ke volume itu, cadangkan foldernya `/var/lib/docker/volumes/<name>/_data` dengan cadangan **Folder**, buat volume dengan nama yang sama di server baru, lalu pulihkan cadangan itu ke sana.

## Aplikasi Docker dari Toko aplikasi {#docker-apps-from-the-app-store}

[Toko aplikasi](./apps) menginstal aplikasi Docker seperti Ghost, Uptime Kuma, n8n, dan Gitea. Aplikasi ini berjalan sebagai proyek Compose yang ditulis panel dari resep setiap aplikasi:

- File dan datanya ada di `/var/lib/panel-apps/<name>`, dan proyek Compose-nya bernama `panelapp-<name>`. Aplikasi ini tidak muncul di tab **Compose**, tetapi kontainernya muncul di tab **Kontainer**.
- Aplikasi ini melewati pemeriksaan keamanan yang sama seperti proyek Anda sendiri.
- Setiap aplikasi Docker mendapat situs webnya sendiri. Aplikasi layanan seperti PostgreSQL, MongoDB, dan Ollama tidak punya situs web dan hanya mendengarkan di `127.0.0.1`.

Kelola aplikasi ini dari **Toko aplikasi** → **Terinstal**, tempat Anda menjalankan, menghentikan, memperbarui, dan mencadangkannya. Lihat [Toko aplikasi](./apps) untuk menghapusnya, dan [Pencadangan](./backups#app-backups) untuk cadangannya.

## Menempatkan kontainer di situs web {#put-a-container-on-a-website}

Situs web bisa meneruskan pengunjungnya ke port kontainer di `127.0.0.1`. Server web lalu bertindak sebagai reverse proxy, dan Anda bisa memberi situs sertifikat SSL.

1. Publikasikan port kontainer di `127.0.0.1`, misalnya `127.0.0.1:8081:80` di `compose.yaml`, atau **Port di server ini** `8081` di **Jalankan kontainer**.
2. Buka **Situs web** dan pilih **Tambah situs web**.
3. Masukkan **Domain**, seperti `app.example.com`.
4. Di **Jenis**, pilih **Aplikasi (Node.js, Python, Java…) di balik proxy**.
5. Di **Port yang didengarkan aplikasi (127.0.0.1)**, masukkan port yang sama, `8081`.
6. Biarkan **Perintah mulai (opsional)** kosong: Docker yang menjalankan aplikasinya.
7. Pilih **Buat situs web**.

Port harus antara 1024 dan 65535, dan bukan port panel, 3306 (MariaDB), 5432 (PostgreSQL), 6379 (Redis), 11211 (Memcached), 33060 (X Protocol MySQL), atau 7809 (tempat Nefo 0.25 dan sebelumnya menerima webhook Git). Dua situs web aplikasi tidak bisa memakai port yang sama, dan situs web aplikasi tidak bisa memakai port milik [program latar belakang](./system#background-programs).

Lalu dapatkan sertifikat untuk situs itu, lihat [Sertifikat SSL](./ssl). Lihat [Situs web](./websites) untuk pengaturan lain situs tersebut.

Jenis **Reverse proxy ke alamat lain** juga bisa dipakai untuk kontainer: jenis ini meneruskan ke alamat mana pun, seperti `http://127.0.0.1:8081`, dengan opsi untuk header Host, WebSocket, dan batas waktu. Lihat [Situs web reverse proxy](./websites#reverse-proxy-websites).
