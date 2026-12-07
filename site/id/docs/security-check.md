---
title: Pemeriksaan keamanan
description: Pemeriksaan keamanan Nefo menemukan pengaturan yang membuat server terbuka (SSH, firewall, pembaruan, basis data yang terbuka, port Docker, file yang terekspos, sertifikat, PHP) dan menautkan setiap temuan ke perbaikannya, saat diminta atau setiap hari.
---

# Pemeriksaan keamanan

Pemeriksaan keamanan, baru di v0.24.0, menjalankan 28 pemeriksaan cepat pada server: SSH yang menerima kata sandi, firewall yang nonaktif, pembaruan keamanan yang menunggu, basis data atau Redis yang terbuka ke internet, port Docker yang melewati ufw, file situs web yang bisa diunduh siapa saja, sertifikat yang akan kedaluwarsa, dan pengaturan PHP. Setiap temuan punya tingkat keparahan dan tombol ke halaman yang memperbaikinya.

Pemeriksaan berjalan saat Anda memulainya, dan secara bawaan sekali sehari. Pemeriksaan ini tidak mengirim apa pun ke luar server Anda. Buka **Pemeriksaan keamanan** di kelompok **Keamanan** pada menu kiri.

## Menjalankan pemeriksaan {#run-the-check}

1. Klik **Jalankan pemeriksaan**. Pemeriksaan butuh beberapa detik.
2. Baca temuan di tab **Belum ditangani**. Setiap temuan punya tingkat keparahan:
   - **Kritis**: perbaiki sekarang. Misalnya, root bisa masuk lewat SSH dengan kata sandi, atau sebuah situs web menyajikan dump basis data.
   - **Peringatan**: segera perbaiki. Misalnya, firewall nonaktif atau ada pembaruan keamanan yang menunggu.
   - **Catatan**: patut diketahui, sering kali tidak masalah dibiarkan. Misalnya, SSH mendengarkan di port 22.
3. Klik tombol pada sebuah temuan, seperti **Buka Firewall & SSH**, untuk membuka tempat memperbaikinya. Lalu jalankan pemeriksaan lagi.

Penghitung di bagian atas menampilkan masalah **Kritis**, **Peringatan**, dan **Catatan** yang masih terbuka, serta berapa pemeriksaan yang **Lolos**. Klik **Lolos** di bagian bawah halaman untuk melihat setiap pemeriksaan yang tidak menemukan apa pun untuk diperbaiki. Pemeriksaan yang tidak berlaku untuk server (tidak ada Redis, tidak ada situs web, tidak ada Docker…) dicantumkan di bawah "Tidak berlaku di server ini".

## Apa saja yang diperiksa pemeriksaan keamanan? {#what-is-checked}

| Pemeriksaan | Tingkat keparahan | Tempat memperbaikinya |
|---|---|---|
| root bisa masuk lewat SSH dengan kata sandi | Kritis | **Firewall & SSH** → SSH |
| SSH menerima kata sandi untuk akun lain | Peringatan | **Firewall & SSH** → SSH |
| SSH mendengarkan di port 22 | Catatan | **Firewall & SSH** → SSH |
| Firewall (ufw) tidak terinstal, atau nonaktif | Peringatan | **Firewall & SSH** |
| fail2ban tidak terinstal, tidak berjalan, atau tidak mengawasi SSH (tidak ada jail `sshd`) | Peringatan | **Firewall & SSH** → fail2ban, atau **Layanan** |
| Pemblokiran negara aktif, tetapi aturannya tidak dimuat ke kernel | Peringatan | **Firewall & SSH** → Pemblokiran negara: simpan lagi pengaturannya |
| Penerusan port mengarah ke basis data, cache, atau layanan serupa, seperti MySQL/MariaDB, PostgreSQL, Redis, Memcached, MongoDB, Elasticsearch, atau PHP-FPM | Peringatan | **Firewall & SSH** → Penerusan port |
| Panel diakses tanpa HTTPS | Kritis | `/etc/nefo/config.json` (lihat di bawah) |
| Panel memakai sertifikatnya yang ditandatangani sendiri | Catatan | **Pengaturan** |
| Sebuah akun panel tidak memakai masuk dua faktor | Kritis | **Akun** |
| Pembaruan keamanan menunggu | Peringatan | **Sistem** |
| Pemeriksaan pembaruan terakhir sudah lebih dari seminggu, atau belum pernah berjalan | Catatan | **Sistem** |
| Pembaruan keamanan otomatis nonaktif | Peringatan | **Sistem** |
| Server perlu dimulai ulang untuk menyelesaikan pembaruan | Catatan | **Pengaturan** |
| Akun selain root punya user ID 0 | Kritis | **Terminal** |
| Sebuah akun punya kata sandi kosong | Kritis | **Terminal** (`passwd -l <account>`) |
| MariaDB, MySQL, PostgreSQL, Redis, Valkey, Memcached, atau MongoDB mendengarkan di alamat selain 127.0.0.1 | Kritis jika firewall membiarkan semua orang menjangkau port-nya, selain itu Catatan | **Basis data** |
| Redis tidak punya kata sandi | Kritis di alamat publik yang dilewatkan firewall, Peringatan di alamat publik lain atau jika dua situs web atau lebih menjalankan kode di server ini, selain itu Catatan | **Basis data** → Redis |
| Memcached berjalan sementara dua situs web atau lebih menjalankan kode | Peringatan | **Basis data** → Memcached |
| Sebuah kontainer Docker memublikasikan port di semua alamat | Peringatan | **Docker** |
| Kode situs web bisa mendengarkan di port program lain: [filter port](#bind-filter) tidak berfungsi di server ini | Peringatan | Lihat [di bawah](#bind-filter) |
| Sebuah layanan yang menjalankan kode situs web (PHP-FPM, cron, at, aplikasi) berjalan tanpa filter port | Peringatan | **Layanan**: mulai ulang layanan itu |
| Sebuah program latar belakang yang dibuat sebelum ada filter port masih boleh mendengarkan di port apa pun | Catatan | **Program latar belakang** |
| Program yang tidak berjalan sebagai root boleh mendengarkan di port di bawah 1024 (`net.ipv4.ip_unprivileged_port_start`) | Peringatan, atau Catatan jika filter port menjauhkan situs web dari port itu | **Terminal** (lihat [di bawah](#unprivileged-ports)) |
| Program tersimpan atau view sebuah basis data berjalan sebagai akun lain, misalnya `root@localhost` ([selengkapnya](#db-definers)) | Peringatan | **Basis data** |
| Sebuah situs web tidak punya HTTPS | Peringatan | **Situs web** → (situs) → **SSL / HTTPS** |
| Sebuah situs web punya sertifikat tetapi tidak mengalihkan ke HTTPS | Catatan | **Situs web** → (situs) → **SSL / HTTPS** |
| Sebuah sertifikat sudah kedaluwarsa | Kritis | **Situs web** → (situs) → **SSL / HTTPS** |
| Sebuah sertifikat kedaluwarsa dalam 14 hari atau kurang | Peringatan | **Situs web** → (situs) → **SSL / HTTPS** |
| Sebuah situs web menyajikan file yang seharusnya privat | Kritis untuk rahasia, Peringatan untuk salinan dan arsip | **File** |
| Sebuah situs web punya file atau folder yang bisa ditulis siapa saja | Peringatan | **File** |
| PHP menampilkan kesalahan ke pengunjung (`display_errors`) | Peringatan | **Perangkat lunak** → PHP → **Kelola** |
| PHP mengumumkan versinya (`expose_php`) | Catatan | **Perangkat lunak** → PHP → **Kelola** |
| Pembaruan inti, plugin, atau tema WordPress menunggu | Peringatan | **Situs web** → (situs) → **WordPress** |
| Mode debug WordPress (`WP_DEBUG`) aktif | Peringatan | **Situs web** → (situs) → **WordPress** |

Beberapa detail:

- **Basis data di jaringan**: pemeriksaan membaca alamat mana saja yang didengarkan setiap program. Untuk alamat publik, pemeriksaan melihat firewall: tanpa firewall, atau dengan aturan yang membiarkan semua orang menjangkau port-nya, temuan ini kritis. Port yang oleh firewall hanya dibuka untuk alamat tertentu (seperti **Akses jarak jauh** sebuah basis data), atau tidak dibuka sama sekali, menjadi catatan. Alamat jaringan privat (10.x, 172.16–31.x, 192.168.x) menjadi catatan.
- **Cache yang dipakai bersama oleh situs web**: kode setiap situs web berjalan sebagai pengguna Linux-nya sendiri, tetapi Redis tanpa kata sandi, dan Memcached selalu, membiarkan situs web mana pun membaca dan mengubah apa yang disimpan situs lain di sana (opsi WordPress, sesi). Situs web PHP dan situs web aplikasi dihitung; situs statis, pengalihan, dan proxy ke server lain tidak. Perbaikannya adalah Redis dengan akses per situs web: lihat [Siapa yang bisa memakai Redis](./databases#redis-access).
- **Docker** menulis aturan firewall-nya sendiri di depan aturan ufw, jadi ufw tidak memblokir port yang dipublikasikan sebuah kontainer. Publikasikan port di `127.0.0.1` (misalnya `127.0.0.1:8080:80`) jika hanya situs web di server ini yang memakainya.
- **File yang disajikan situs web**: pemeriksaan mendaftar isi tingkat teratas folder `public` setiap situs web dan meminta ke server web file-file yang tidak boleh publik: file `.env`, folder `.git`, `.svn`, dan `.hg`, `.htpasswd`, dump basis data (`.sql`, `.sql.gz`, `.dump`, `.sqlite`…), salinan `wp-config.php`, salinan cadangan (`.bak`, `.old`, `.orig`, `.save`, `.swp`, nama yang berakhiran `~`), `phpinfo.php` dan `info.php`, serta arsip yang namanya tampak seperti salinan situs (mengandung "backup", "www", "site", "wordpress", atau nama domainnya). Temuan berarti server web menjawab dengan file tersebut. Konfigurasi Nginx milik Nefo menyembunyikan file titik (dot file), jadi di Nginx file `.env` ditemukan tetapi tidak dilaporkan. Situs web yang ditangguhkan, dialihkan ke tempat lain, meminta kata sandi, atau berupa aplikasi di balik proxy tidak ditanyakan.
- **File yang bisa ditulis siapa saja**: pemeriksaan menelusuri folder situs web (`/var/www/<domain>`) tanpa mengikuti tautan simbolik. Folder dengan sticky bit, seperti `tmp` bersama, tidak masalah. Gunakan 644 untuk file dan 755 untuk folder.
- **PHP**: pemeriksaan membaca file `php.ini` dan `conf.d` setiap versi PHP, serta pool PHP-FPM yang mengaktifkan `display_errors` untuk satu situs web.
- **WordPress**: pembaruan diambil dari pemeriksaan terakhir di halaman **WordPress** (atau tab **WordPress** sebuah situs web). Pemeriksaan keamanan tidak pernah menjalankan wp-cli sendiri. Setelah Anda memperbarui sebuah situs, pemeriksaan berikutnya di sana menunjukkan apa yang tersisa.
- **Panel tanpa HTTPS**: Nefo mengaktifkan HTTPS saat diinstal. Jika HTTPS nonaktif, atur `"enabled": true` di bagian `"tls"` pada `/etc/nefo/config.json` lalu jalankan `systemctl restart nefo`. Panel yang hanya mendengarkan di 127.0.0.1 tidak dilaporkan.

## Kode situs web dan port program lain {#bind-filter}

Program apa pun di server Linux boleh mendengarkan di port kosong mulai 1024 ke atas. Redis, MariaDB, PostgreSQL, Memcached, dan situs web aplikasi mendengarkan di port seperti itu di 127.0.0.1. Saat salah satunya dimulai ulang, kode sebuah situs web (misalnya plugin yang diretas) bisa mengambil port-nya dan menerima apa yang ditujukan untuknya: kata sandi, sesi, kueri basis data.

Sejak 0.27.0, filter port Nefo menjauhkan kode situs web dari port-port itu. Filter ini adalah program kecil yang dijalankan kernel saat sebuah proses meminta port:

- PHP-FPM (setiap versi PHP, juga yang diinstal kemudian), cron, dan at (tugas cron situs web, dan apa yang diserahkan pengguna situs web ke `at`) tidak boleh mendengarkan di port mana pun.
- Situs web aplikasi hanya boleh mendengarkan di port-nya sendiri, dan program latar belakang di port yang tercantum di **Port yang didengarkan**.
- Perintah yang dijalankan Nefo sebagai pengguna situs web, seperti **Jalankan sekarang** pada tugas cron, wp-cli, Composer, npm, dan skrip deploy Git, juga mendapat filter ini.
- Root tidak pernah difilter: proses utama PHP-FPM membuka socket pool sebagai root, tugas cron milik root boleh menjalankan server, dan panel, terminalnya, serta shell root sendiri bekerja seperti sebelumnya.
- Klien tidak terpengaruh: koneksi keluar (ke basis data, Redis, API, email), DNS, dan ping bekerja seperti sebelumnya.

Unit-unit itu mendapat drop-in, `/etc/systemd/system/<unit>.d/nefo-bind.conf` (situs web aplikasi dan program latar belakang punya baris yang sama langsung di unitnya sendiri), yang memasang filter saat unit dijalankan. Saat panel dijalankan, panel memasang filter ke unit yang sudah berjalan, tanpa memulai ulang unit itu. Panel memeriksa lagi setiap jam, misalnya untuk `at` yang diinstal dengan apt. Tugas cron yang berjalan [setiap beberapa detik](./system#every-few-seconds) berjalan di slice tersendiri, `system-panelcron.slice`, yang dipasangi filter sekali oleh `panel-cron-filter.service`. Jika slice itu berjalan tanpa filter, pemeriksaan mencantumkannya bersama unit lain yang tanpa filter, dan memulai ulang panel memasang filternya lagi. Filter ini tidak memakan sumber daya selama tidak ada proses yang meminta port, dan tidak ada program yang berjalan untuknya.

**Jika filter tidak berfungsi di server ini**, pemeriksaan menampilkan peringatan beserta alasannya:

| Alasan | Yang harus dilakukan |
|---|---|
| Filter port membutuhkan systemd 249 atau yang lebih baru | Nefo mendukung systemd 249 dan yang lebih baru (Ubuntu 22.04, Debian 12, dan yang lebih baru). Tingkatkan versi distribusinya |
| Filter port membutuhkan hierarki control group terpadu (cgroup v2) | Hapus `systemd.unified_cgroup_hierarchy=0` dari baris perintah kernel (`GRUB_CMDLINE_LINUX` di `/etc/default/grub`), jalankan `update-grub`, lalu reboot |
| Kernel menolak program filter port | Kernel lama, atau kontainer (LXC, OpenVZ, Docker) yang tidak mengizinkan program BPF. Gunakan mesin virtual, atau tanyakan ke penyedia hosting |
| Filter port memerlukan sistem file BPF di `/sys/fs/bpf`, yang tidak di-mount | systemd me-mount-nya saat server mulai, jadi biasanya ini kontainer (LXC, OpenVZ, Docker) yang tidak memilikinya. Gunakan mesin virtual, atau minta penyedia hosting untuk me-mount-nya |
| Kernel menerima filter port, tetapi program uji masih bisa mendengarkan di sebuah port | Laporkan masalah ini beserta detail yang ditampilkan temuan |
| Uji filter port oleh panel gagal | Mulai ulang panel dengan `systemctl restart nefo`. Jika temuan tetap ada, laporkan beserta detailnya |

Tanpa filter, semuanya bekerja seperti sebelumnya, dan Nefo tetap menolak memberikan kepada situs web aplikasi atau program latar belakang port milik situs web aplikasi atau program lain, milik panel, atau milik MariaDB, PostgreSQL, Redis, atau Memcached.

**Layanan tanpa filter** dijalankan sebelum mendapat filter (diinstal di luar panel, yang mencari layanan seperti itu setiap jam), atau filternya tidak bisa dipasang. Mulai ulang layanan itu di halaman **Layanan**.

**Program latar belakang yang dibuat sebelum 0.27.0** masih boleh mendengarkan di port apa pun: Nefo tidak tahu port mana yang dibutuhkannya. Selama program itu berjalan, panel memeriksanya setiap jam dan memasang filter dengan port yang didengarkannya saat itu (queue worker tidak mendapat port sama sekali). Atau buka program itu di halaman **Program latar belakang**, isi **Port yang didengarkan**, lalu klik **Simpan**.

## Port di bawah 1024 {#unprivileged-ports}

Port di bawah 1024, seperti 80, 443, dan 25, biasanya hanya milik root. Jika pengaturan kernel `net.ipv4.ip_unprivileged_port_start` lebih kecil dari 1024, program apa pun boleh mendengarkan di port itu: saat server web atau server email dimulai ulang, program seperti itu bisa mengambil port 80 atau 443 dan menerima permintaan pengunjung, atau mendapatkan sertifikat untuk domain Anda. Filter port menjauhkan kode situs web dari port-port itu, jadi pemeriksaan lalu menampilkan catatan, bukan peringatan.

Beberapa program membutuhkan nilai yang lebih kecil, misalnya Docker rootless. Jika tidak, kembalikan nilainya di terminal sebagai root:

```sh
grep -r ip_unprivileged_port_start /etc/sysctl.conf /etc/sysctl.d/
sysctl -w net.ipv4.ip_unprivileged_port_start=1024
```

Lalu hapus atau ubah baris yang ditemukan perintah pertama, agar pengaturan itu tetap berlaku setelah reboot.

## Program tersimpan yang berjalan sebagai akun lain {#db-definers}

MariaDB dan MySQL menjalankan stored procedure, function, trigger, event, atau view dengan hak akses definer-nya, yaitu akun di klausa `DEFINER`. Procedure, function, atau view yang dideklarasikan `SQL SECURITY INVOKER` berjalan sebagai pemanggilnya, dan tidak dilaporkan. Impor yang dibuat dengan Nefo 0.24.1 atau sebelumnya mempertahankan definer dari dump, sering kali `root@localhost`: pengguna basis data situs web bisa memanggil objek seperti itu dan, melaluinya, membaca atau mengubah semua basis data lain di server. Sejak 0.25.0, impor membuat objek-objek ini berjalan sebagai akun impor basis data, `nefo-import-<database>`, yang hanya boleh memakai basis datanya sendiri.

Pemeriksaan ini mencantumkan, untuk setiap basis data, objek yang definer-nya bukan pengguna basis data itu dan bukan akun impornya. Klik tombol temuan untuk membuka daftar di halaman **Basis data**, lalu klik **Ubah N objek**. Nefo:

1. menyimpan pernyataan aslinya di `/var/backups/panel/db-server/definers-<date>.sql`, yang hanya bisa dibaca root;
2. membuat setiap objek berjalan sebagai `nefo-import-<database>@localhost`, akun terkunci yang hanya boleh memakai basis data itu, dan membiarkan sisanya seperti semula: isi, mode SQL, set karakter, serta jadwal dan status event. Di MySQL, procedure, function, atau trigger dihapus lalu dibuat lagi; jika server menolak yang baru, yang asli dibuat lagi;
3. menjalankan pemeriksaan keamanan lagi.

Objek yang memakai basis data lain berhenti bekerja setelahnya, sama seperti setelah dump-nya diimpor lagi. Berikan apa yang dibutuhkannya di dalam basis datanya sendiri.

Ada dua kasus yang Nefo serahkan kepada Anda. Daftar menandainya dengan **Manual**:

- **Trigger yang berbagi tabel, waktu, dan event yang sama**, misalnya dua trigger `AFTER INSERT` pada satu tabel: membuat ulang salah satunya akan mengubah urutan jalannya.
- **Function yang tidak dideklarasikan `DETERMINISTIC`, `NO SQL`, atau `READS SQL DATA` saat binary log aktif** (MySQL mengaktifkannya secara bawaan): server akan menolak membuatnya lagi.

Untuk mengubahnya sendiri, buka terminal sebagai root dan jalankan klien pada basis data itu: `mariadb shop`, atau `mysql shop` dengan MySQL. Tampilkan setiap pernyataan dengan `SHOW CREATE TRIGGER t_first;` (atau `SHOW CREATE FUNCTION lucky;`), lalu hapus objek-objeknya dan buat lagi sesuai urutannya, dengan pengguna basis data sebagai definer:

```sql
DROP TRIGGER t_second;
DROP TRIGGER t_first;
CREATE DEFINER=`shop`@`localhost` TRIGGER t_first AFTER INSERT ON items FOR EACH ROW INSERT INTO log (msg) VALUES ('first');
CREATE DEFINER=`shop`@`localhost` TRIGGER t_second AFTER INSERT ON items FOR EACH ROW FOLLOWS t_first INSERT INTO log (msg) VALUES ('second');
```

Untuk function seperti itu, tambahkan `DETERMINISTIC` atau `READS SQL DATA` jika memang benar demikian. Jika tidak, izinkan hanya selama Anda membuatnya lagi:

```sql
SET GLOBAL log_bin_trust_function_creators = 1;
DROP FUNCTION lucky;
CREATE DEFINER=`shop`@`localhost` FUNCTION lucky() RETURNS INT NOT DETERMINISTIC CONTAINS SQL RETURN FLOOR(RAND() * 100);
SET GLOBAL log_bin_trust_function_creators = 0;
```

## Berapa lama pemeriksaannya? {#limits}

Pemeriksaan membaca data milik panel sendiri dan beberapa file, dan hanya meminta ke server web milik server ini sendiri (127.0.0.1) file yang ada di folder situs web. Setiap pemeriksaan punya batas, jadi satu kali jalan tetap singkat di server dengan banyak situs web:

| Batas | Nilai |
|---|---|
| Satu kali jalan yang Anda mulai | Paling lama 25 detik. Pemeriksaan yang belum selesai saat itu dicantumkan sebagai dihentikan di batasnya, dan hasilnya disebut sebagian |
| Setiap program yang ditanya pemeriksaan (fail2ban, Docker, apt…) | Paling lama 5 detik; program yang tidak menjawab tepat waktu dilewati |
| File dan folder yang ditelusuri di folder satu situs web | 20.000 (100.000 untuk semua situs web bersama-sama) |
| Entri yang dibaca di folder `public` satu situs web | 5.000 |
| Permintaan ke server web milik server ini | Total 200, 4 sekaligus, masing-masing paling lama 3 detik |

## Menerima temuan {#accept-a-finding}

Beberapa temuan tidak masalah di server Anda: SSH di port 22 yang dijaga fail2ban, atau port basis data yang sengaja Anda buka untuk satu alamat. Klik **Terima** pada temuan seperti itu. Temuan pindah ke tab **Diterima** dan tidak lagi dihitung.

Temuan yang diterima muncul kembali saat faktanya berubah, misalnya saat akun lain mendapat user ID 0, atau sebuah basis data mulai mendengarkan di alamat lain. Temuan itu juga muncul kembali jika sudah diperbaiki lalu muncul lagi. Untuk memunculkannya sendiri, buka tab **Diterima** dan klik **Tampilkan lagi**. Menerima dan menampilkan lagi dicatat di log aktivitas.

## Pemeriksaan harian dan peringatan {#daily-check-and-alerts}

Dengan **Jalankan setiap hari** aktif (bawaan), panel menjalankan pemeriksaan sekali sehari di latar belakang, saat pemeliharaan per jamnya, tetapi tidak pernah dalam 10 menit pertama setelah panel dijalankan. Dengan begitu, dasbor selalu menampilkan hasil terbaru.

Aktifkan **Beri tahu saya saat pemeriksaan harian menemukan masalah baru** (bawaannya nonaktif) untuk mendapat pesan di saluran peringatan Anda (**Pengaturan** → **Peringatan**) saat pemeriksaan harian menemukan masalah kritis atau peringatan yang tidak ada pada pemeriksaan sebelumnya. Catatan dan temuan yang diterima tidak pernah dikirim. Lihat [Peringatan](./mail-alerts#alerts).

## Di dasbor {#on-the-dashboard}

Jika pemeriksaan terakhir menemukan masalah kritis atau peringatan, **Perlu perhatian** di dasbor dan lonceng menampilkan "Pemeriksaan keamanan: 3 masalah perlu diperbaiki" dengan tombol **Lihat**. Jika tidak ada masalah serius yang terbuka, ubin **Risiko keamanan** menampilkan kapan pemeriksaan terakhir berjalan, dan mengkliknya membuka pemeriksaan keamanan.

Untuk diberi tahu tentang aktivitas masuk ke SSH dan panel, lihat [Peringatan masuk](./mail-alerts#sign-in-alerts).
