---
title: Memulihkan di server baru
description: Temukan cadangan di penyimpanan S3, SFTP, atau Google Drive Anda dari server Nefo baru, pulihkan situs web yang belum ada beserta basis datanya, pindahkan seluruh server beserta pengaturan panelnya, dan dekripsi salinan cadangan secara manual.
---

# Memulihkan di server baru

Jika sebuah server hilang, server baru dengan Nefo bisa menemukan cadangan di penyimpanan jarak jauh Anda (kompatibel dengan S3, SFTP, atau Google Drive) lewat **Cari cadangan**, lalu memulihkannya. Situs web yang belum ada di server baru dibuat lagi dari cadangannya, dengan domain, alias, versi PHP, file, dan basis datanya. Ini berfungsi sejak v0.24.0.

Dengan cadangan **Pengaturan panel** di samping cadangan situs web, server baru juga mengambil alih pengaturan dan sertifikat situs web, tugas cron, program latar belakang, kunci SFTP, aturan firewall, dan lainnya, dalam satu tugas: lihat [Memindahkan seluruh server](#move-a-whole-server).

Halaman ini membahas cara menemukan cadangan, cara memindahkan seluruh server, apa yang dibuat dan tidak dibuat oleh pemulihan, jenis cadangan lainnya, dan cara mendekripsi salinan secara manual. Untuk pencadangan secara umum, lihat [Pencadangan](./backups).

## Yang Anda butuhkan {#what-you-need}

- detail akses penyimpanan: bucket dan kuncinya, akun SFTP, atau Google OAuth client dari proyek Google Cloud yang sama;
- passphrase, jika salinannya terenkripsi;
- server dengan Nefo, server web, versi PHP yang dipakai situs web Anda, dan MariaDB atau MySQL (lihat [Langkah pertama](./first-steps#set-up-the-server)).

## Bagaimana cara memulihkan situs web di server baru? {#restore-on-another-server}

1. Instal Nefo di server baru, lalu server web, PHP, dan MariaDB (lihat [Langkah pertama](./first-steps)).
2. Buka **Pencadangan** → **Penyimpanan jarak jauh** dan siapkan penyimpanan yang sama: bucket dan folder yang sama, server dan folder SFTP yang sama, atau folder Google Drive yang sama. Untuk Google Drive, gunakan proyek Google Cloud yang sama (lihat [Google Drive](./backups#google-drive)). Mencentang **Enkripsi cadangan sebelum diunggah** dengan passphrase lama bersifat opsional: Anda juga bisa memasukkan passphrase di langkah 4.
3. Pilih **Cari cadangan** di baris penyimpanan. Panel menampilkan file cadangan di penyimpanan yang belum ada di daftar cadangannya, dan membaca bagian awal masing-masing (`manifest.json`-nya): apa yang dicadangkan, kapan dibuat, ukurannya, versi PHP, dan basis datanya, serta untuk situs web alamat reverse proxy-nya, perintah mulai aplikasinya, dan direktif server web miliknya sendiri. Sisanya tidak diunduh.
4. Jika ada cadangan terenkripsi yang tidak terbuka dengan passphrase penyimpanan, masukkan passphrase yang dipakai saat cadangan itu diunggah lalu pilih **Baca**.
5. Pilih **Tambahkan ke daftar** untuk satu cadangan, atau **Tambahkan semua ke daftar (…)**, dengan jumlah cadangan yang berhasil dibaca panel. Tidak ada yang berubah di server: cadangan itu kini ada di daftar **Pencadangan**, dan hanya tersimpan di penyimpanan. Di penyimpanan yang mengenkripsi, cadangan yang tidak terenkripsi ditandai **Tidak terenkripsi**, dan menambahkannya meminta konfirmasi Anda (lihat [Cadangan yang ditemukan di penyimpanan](#found-backups)).
6. Pulihkan masing-masing dengan **Pulihkan**, seperti di [Memulihkan cadangan](./backups#restore-a-backup). **Pulihkan** di daftar hasil pencarian menjalankan langkah 5 dan 6 sekaligus.

Cadangan yang tidak bisa dibaca panel tetap ada di daftar beserta alasannya, seperti passphrase yang salah, file yang rusak, atau manifes yang menyebut situs web lain daripada folder tempatnya berada. **Cari lagi** membaca penyimpanan sekali lagi.

Cadangan yang ditemukan di penyimpanan tidak punya checksum yang tercatat di daftar, dan tidak akan pernah punya: setiap pemulihan membaca seluruh arsip sekali sebelum mengubah apa pun, jadi file yang rusak ditolak. Panel tidak bisa tahu siapa yang membuatnya, jadi memulihkannya dengan hak yang lebih sedikit daripada cadangan buatannya sendiri: lihat [Cadangan yang ditemukan di penyimpanan](#found-backups).

## Memindahkan seluruh server {#move-a-whole-server}

Cadangan situs web mengembalikan situs web, file, dan basis datanya. Cadangan **Pengaturan panel** (lihat [Pengaturan panel](./backups#panel-settings)) mengembalikan apa yang disiapkan panel di sekitarnya: perangkat lunak, pengaturan dan sertifikat situs web, kunci SFTP, deploy Git, tugas cron, program latar belakang, aturan firewall, peringatan, penyimpanan, dan jadwal pencadangan. Jika keduanya ada di penyimpanan yang sama, server baru mengambil alih peran server lama dalam satu tugas, sejak v0.27.0.

### Di server lama {#on-the-old-server}

1. Siapkan penyimpanan jarak jauh, dengan **Enkripsi cadangan sebelum diunggah** (lihat [Penyimpanan jarak jauh](./backups#remote-storage)).
2. Tambahkan jadwal untuk **Semua situs web** dengan **Unggah juga ke penyimpanan jarak jauh**, dan satu jadwal untuk **Pengaturan panel** yang juga diunggah (lihat [Pencadangan otomatis](./backups#automatic-backups)). Basis data yang tertaut ke situs web ada di cadangan situs web itu; tambahkan **Semua basis data** untuk basis data yang bukan milik situs web mana pun.
3. Tepat sebelum pemindahan yang direncanakan, pilih **Cadangkan sekarang** untuk **Pengaturan panel** dan untuk situs web yang berubah sejak cadangan terakhirnya, dengan **Unggah juga ke penyimpanan jarak jauh**.

### Di server baru {#on-the-new-server}

1. Instal Nefo (lihat [Instalasi](./install)). Server web, PHP, dan perangkat lunak lainnya bisa diambil dari cadangan.
2. Buka **Pencadangan** → **Penyimpanan jarak jauh** dan siapkan penyimpanan yang sama, dengan passphrase lama jika salinannya terenkripsi.
3. Pilih **Cari cadangan** di barisnya. Cadangan pengaturan panel tercantum dengan nama host server lama, disertai **Pengaturan panel dari server itu: pulihkan untuk memindahkan server itu ke sini.** Cadangan situs web juga tercantum; Anda tidak perlu menambahkannya ke daftar.
4. Pilih **Pulihkan** pada cadangan pengaturan panel. Dialog **Pindahkan (server lama) ke server ini** membacanya dan menampilkan apa yang akan disiapkannya di sini, per kelompok, sesuai urutan pemulihan menerapkannya.
5. Periksa centangnya (lihat [Yang ditampilkan dialog](#what-the-dialog-lists)). Item bertanda **Periksa ini** menjalankan perintah, mengubah firewall, atau menentukan ke mana data dan peringatan dikirim: baca dulu sebelum mencentangnya.
6. Ketik nama host server lama lalu pilih **Pindahkan ke sini**.

Pemindahan berjalan sebagai satu tugas, dengan progresnya di log. Pemindahan menginstal perangkat lunak yang dicentang lebih dulu, lalu memulihkan setiap situs web yang dicentang dari cadangan terbarunya di penyimpanan, kemudian menerapkan pengaturan situs web, tugas cron, program latar belakang, firewall, layanan panel, dan jadwal. Item yang gagal dicatat di log dan item lainnya tetap dilanjutkan; baris terakhir menyebutkan berapa item yang diterapkan dan mana yang gagal. Menginstal perangkat lunak dan memulihkan situs web besar memakan waktu sama lamanya dengan mengerjakannya secara manual.

Memulihkan lagi cadangan pengaturan panel di kemudian hari tetap aman: yang sudah diterapkan ditampilkan sebagai **Sudah ada**, dan Anda bisa mencentang yang terlewat pada kali pertama.

Akun administrator tidak ada di cadangan: server baru tetap memakai administrator, kata sandi, kunci dua faktor, kunci API, port, dan path masuknya sendiri.

### Yang ditampilkan dialog {#what-the-dialog-lists}

Setiap item punya status. Hanya item berstatus **Baru** yang bisa dicentang:

| Status | Arti |
|---|---|
| **Baru** | Belum ada di server ini. Sudah dicentang sejak awal, kecuali item bertanda **Periksa ini** di cadangan yang ditemukan di penyimpanan, dan pengaturan situs web yang sudah ada di sini |
| **Sudah ada** | Server ini sudah memilikinya, jadi pemindahan melewatinya |
| **Situs tidak ada** | Milik situs web yang tidak ada di server ini dan tidak dipulihkan oleh pemindahan ini |
| **Cadangan tidak ditemukan** | Tidak ada cadangan situs web itu di penyimpanan. Pilih **Cari cadangan** di penyimpanan, lalu buka dialog lagi |
| **Ditolak** | Pemindahan tidak pernah menerapkannya; baris di bawahnya menjelaskan alasannya |
| **Manual** | Panel tidak bisa menyiapkannya dari cadangan; baris di bawahnya menjelaskan apa yang perlu dilakukan |
| **Tidak tersedia di sini** | Server ini tidak bisa memilikinya, seperti perangkat lunak yang tidak ditawarkan sistemnya |

Yang dilakukan setiap kelompok di server baru:

| Kelompok | Yang dilakukan pemindahan |
|---|---|
| **Perangkat lunak** | Menginstal server web, versi PHP, basis data, Redis, versi Node.js, dan Docker seperti di halaman **Perangkat lunak**. Server yang memakai server web lain tetap memakainya, dan situs webnya disiapkan untuk server web itu |
| **Situs web** | Memulihkan setiap situs web dari cadangan terbarunya di penyimpanan yang menyimpan cadangan pengaturan panel, seperti dijelaskan di [Memulihkan situs web yang tidak ada di sini](#restoring-a-website-that-doesn-t-exist-here). Situs web yang sudah ada di sini dilewati. Situs web aplikasi Docker berstatus **Manual**: instal aplikasinya dari Toko aplikasi, lalu pulihkan cadangan aplikasinya |
| **Sertifikat** | Menginstal setiap sertifikat beserta kunci privatnya, sebelum pengaturan yang membutuhkannya (pengalihan ke HTTPS dan HSTS). Server ini memperpanjang sertifikat Let's Encrypt mulai 30 hari sebelum kedaluwarsa, setelah DNS situs web mengarah ke sini. Sertifikat yang sudah kedaluwarsa berstatus **Ditolak** |
| **Pengaturan situs** | Batas PHP, log lambat PHP dan batas waktunya, proteksi kata sandi, pengalihan, HTTPS, cache halaman, perlindungan, alamat yang diblokir, dan pemeriksaan masa berlaku domain jika pemeriksaan itu melewati situs tersebut. Untuk situs web yang sudah ada di sini, semuanya awalnya tidak dicentang, jadi pengaturannya yang sekarang tetap dipakai kecuali Anda mencentangnya |
| **Akun SFTP** | Mengaktifkan SFTP dengan kunci yang sama, jadi kunci privat yang sama tetap bisa masuk. Kata sandi tidak dipindahkan: akun yang hanya masuk dengan kata sandi berstatus **Ditolak**; atur kata sandi baru di tab **SFTP** situs web |
| **Deploy Git** | Repositori, branch, folder, skrip, dan rahasia webhook yang sama, jadi webhook repositori tetap berfungsi. Kunci deploy-nya baru: log menampilkannya, tambahkan ke repositori |
| **Pemantauan uptime** | Seperti di server lama |
| **Akses Redis** | Nama pengguna, kata sandi, dan basis data yang sama, jadi konfigurasi situs web tetap berfungsi. Jika itu tidak memungkinkan di sini, dibuat akses baru dengan kata sandi baru, dan peringatan di log. Redis harus sudah terinstal |
| **Tugas cron** | Sebagai pengguna situs web, atau sebagai root. Tugas yang sudah ada di sini dengan jadwal dan perintah yang sama dilewati |
| **Program latar belakang** | Dijalankan sebagai pengguna situs web, dengan perintah, folder, dan variabel lingkungan yang sama |
| **Firewall** | Menambahkan ke ufw aturan yang bisa ditambahkan panel (mengizinkan atau menolak sebuah port, dari mana saja atau dari satu alamat). **Nyalakan firewall** tetap membuka port SSH, panel, dan situs web. Aturan untuk port panel lama tidak ada di cadangan: server ini membuka port-nya sendiri. Jika server ini belum punya ufw (Debian tidak menyertakannya), **Pasang ufw** dijalankan lebih dulu: ufw tetap mati sampai firewall dinyalakan. Penerusan port diperiksa di server ini seperti yang dilakukan halaman **Firewall & SSH** sebelum ditambahkan: yang ditolak akan gagal, dengan alasannya di log. |
| **Keamanan** | Menginstal fail2ban, lalu jail situs web beserta alamat yang tidak pernah diblokirnya. Pemblokiran negara diperiksa dulu oleh pelindung agar tidak terkunci di server ini, dengan alamat Anda dan sesi yang terbuka, dan ditolak jika akan memutus Anda. Jadwal pemindaian semua situs web |
| **Peringatan** | Saluran peringatan, beserta alamat dan tokennya, peringatan yang aktif, dan laporan harian |
| **Penyimpanan jarak jauh** | Penyimpanan, yang baru disimpan setelah uji koneksinya lolos. Server SFTP harus menunjukkan host key yang dipercaya server lama |
| **DNS** | Akun penyedia DNS, beserta kredensialnya. Setiap akun diperiksa ke penyedianya sebelum disimpan, seperti saat Anda menambahkannya di **Pengaturan** → **Penyedia DNS**. Akun dengan kredensial yang sama di sini berstatus **Sudah ada** |
| **Email** | Relay email |
| **Pengaturan lain** | Berapa lama riwayat pemantauan dan basis data yang dihapus disimpan, jika server lama tidak memakai nilai bawaan. Server yang sudah menentukan pilihannya sendiri tetap memakainya kecuali Anda mencentang item ini |
| **Docker** | Jaringan Docker yang dibuat di tab **Jaringan**, beserta subnet, gateway, dan pengaturan **Internal**-nya, serta registry privat beserta kredensialnya. Docker harus terpasang, lewat pemindahan ini atau sebelumnya. Jaringan yang dibuat dengan pengaturan yang tidak diatur panel berstatus **Manual**, dan jaringan yang subnet-nya tumpang tindih dengan jaringan di sini berstatus **Ditolak**. Kontainer, proyek Compose, image, dan volume tidak dipindahkan: lihat [Docker](./docker#moving-to-a-new-server) |
| **Cadangan otomatis** | Jadwal, beserta jamnya, jumlah cadangan yang disimpan, file yang dikecualikan, dan target yang dilewati |

### Yang tidak pernah dilakukan pemindahan {#what-the-move-never-does}

- Aturan firewall yang menolak SSH, port panel, atau rentang port berstatus **Ditolak**: pemindahan tidak pernah membuat Anda terkunci di luar. Aturan dalam bentuk yang tidak ditambahkan panel (profil aplikasi, limit, aturan keluar) berstatus **Manual**.
- Tugas cron milik pengguna Linux yang bukan root dan bukan pengguna situs web berstatus **Ditolak**.
- Pemindahan tidak menimpa apa yang sudah dimiliki server ini: situs web, tugas cron, program, aturan, atau jadwal yang sudah ada di sini dilewati, dan pengaturan situs web yang sudah ada di sini hanya diterapkan jika Anda mencentangnya.
- Pemindahan hanya menerapkan apa yang ditampilkan dialog. Setiap item membawa checksum dari apa yang dilakukannya; pemindahan membaca cadangan lagi dan melewati item yang isinya berubah sejak ditampilkan dialog, dengan "the backup says something else now" di log.

### Cadangan pengaturan panel yang ditemukan di penyimpanan {#found-panel-backup}

Siapa pun yang bisa menulis ke penyimpanan bisa menaruh cadangan pengaturan panel di sana, atau mengubahnya. Cadangan yang ditemukan **Cari cadangan** tidak punya checksum yang tercatat, jadi panel tidak bisa tahu siapa yang membuatnya (lihat [Cadangan yang ditemukan di penyimpanan](#found-backups)). Karena itu dialog memberi peringatan, dan setiap item bertanda **Periksa ini** awalnya tidak dicentang dan menampilkan persis apa yang akan disiapkannya:

- tugas cron root, beserta jadwal dan perintahnya;
- tugas cron dan program latar belakang milik situs web yang sudah ada di sini;
- program latar belakang, beserta perintah, folder, dan variabel lingkungannya;
- skrip deploy Git;
- setiap aturan firewall, dan penyalaan firewall;
- saluran peringatan, penyimpanan jarak jauh, dan relay email, yang menentukan ke mana peringatan, cadangan, dan email server dikirim;
- direktif server web milik situs web dan reverse proxy ke alamat di server ini, dari cadangan situs web, sebagai **Direktif web server khusus milik (situs)** dan **Reverse proxy (situs) ke server ini**. Tanpa centang, situs web dipulihkan tanpa direktifnya, dan situs web yang proxy-nya tidak disetujui tidak dibuat.

Centang hanya yang Anda kenali. Situs webnya sendiri dipulihkan dengan aturan [Cadangan yang ditemukan di penyimpanan](#found-backups): file-filenya tidak pernah membawa symbolic link, dan basis datanya harus miliknya sendiri.

## Cadangan yang ditemukan di penyimpanan {#found-backups}

Siapa pun yang bisa menulis ke penyimpanan bisa menaruh file di sana, atau mengganti file: pengguna lain akun penyimpanan itu, penyedianya, atau seseorang yang mendapatkan kuncinya. Karena itu panel memulihkan cadangan yang ditemukannya di penyimpanan (dan yang Anda tambahkan ke daftar) dengan hak yang lebih sedikit daripada cadangan buatannya sendiri, yang checksum-nya tercatat sejak dibuat:

- **Basis data.** Hanya basis data yang dicantumkan manifes cadangan yang dipulihkan. Cadangan situs web hanya memulihkan basis data milik situs web itu sendiri dan yang belum ada di server ini: dump basis data milik situs web lain, atau yang bukan milik situs web mana pun, menghentikan pemulihan sebelum ada yang berubah, dengan nama basis data dan pemiliknya di log. Jika salinan dari cadangan memang harus menggantikannya, hapus dulu basis data itu di halaman **Basis data**. Cadangan basis data hanya memulihkan basis datanya sendiri.
- **Direktif server web milik situs web** (direktif Nginx, Apache, atau OpenLiteSpeed kustom, dari pengaturan server web situs web) masuk apa adanya ke konfigurasi server web: direktif ini bisa menjalankan program sebagai root (`CustomLog` Apache ke sebuah program) atau membaca file situs web lain (`alias` Nginx). Dialog pemulihan menampilkannya, dan direktif itu hanya dipakai jika Anda mencentang **Gunakan direktif ini**. Jika tidak, situs web dibuat tanpanya, dan log menampilkannya agar Anda bisa menambahkan yang diperlukan.
- **Situs web reverse proxy** yang meneruskan ke alamat link-local atau ke alamat metadata cloud tidak dibuat: buat situs web seperti itu secara manual, lalu pulihkan. Situs yang meneruskan ke server ini sendiri (`localhost` atau salah satu alamatnya), misalnya proxy di depan aplikasi yang berjalan di sini, hanya dibuat jika Anda mencentang **Buat ulang proxy ini ke alamat di server ini** di dialog pemulihan, yang menyetujui alamat itu. Tanpa centang, pemulihan berhenti sebelum ada yang berubah dan menyebutkan alasannya.
- **Folder.** File milik root diberikan ke pemilik folder, bit setuid dan setgid dihapus, dan symbolic link yang mengarah ke luar folder dilewati; log mencantumkannya.
- **Aplikasi.** Hanya data aplikasi yang kembali, seperti pada setiap cadangan aplikasi: lihat [Cadangan aplikasi](./backups#app-backups).
- **Enkripsi.** File yang namanya berakhiran `.enc` harus terenkripsi: arsip biasa dengan nama itu ditolak, karena panel tidak pernah mengunggah file seperti itu. Di penyimpanan yang mengenkripsi, cadangan yang tidak terenkripsi ditandai **Tidak terenkripsi** di **Cari cadangan**: cadangan itu diunggah sebelum enkripsi diaktifkan, atau oleh orang lain. Menambahkannya meminta konfirmasi Anda.

Untuk cadangan yang ditemukan di penyimpanan, dialog pemulihan menampilkan apa yang disiapkan manifesnya sebelum Anda mengonfirmasi: basis datanya dan, untuk situs web yang belum ada di sini, alias, alamat reverse proxy, perintah mulai, runtime, port, dan aturan rewrite-nya. Jika salinannya dienkripsi dengan passphrase yang berbeda dari passphrase penyimpanan, masukkan passphrase itu lalu pilih **Baca cadangan** terlebih dahulu.

## Memulihkan situs web yang tidak ada di sini {#restoring-a-website-that-doesn-t-exist-here}

Jika situs web dari sebuah cadangan tidak ada di server ini, dialog pemulihan memberi tahu hal itu, dan pemulihan membuatnya:

- dengan domain dan alias yang sama. Jika sebuah alias sudah dipakai situs web lain, situs web dibuat tanpa aliasnya;
- dengan versi PHP yang sama, atau versi terbaru yang terinstal di sini, dengan peringatan di log;
- ditandai sebagai WordPress (atau aplikasi lainnya) dengan aturan rewrite dan direktif server web miliknya sendiri, jika cadangan menyimpannya. Untuk cadangan yang ditemukan di penyimpanan, direktif itu hanya dipakai jika Anda menyetujuinya di dialog pemulihan (lihat [Cadangan yang ditemukan di penyimpanan](#found-backups));
- dengan file-filenya, dimiliki oleh pengguna situs web yang baru;
- dengan basis data dan penggunanya. Cadangan yang dibuat oleh v0.24.0 dan sesudahnya menyimpan kata sandi setiap pengguna basis data, jadi konfigurasi situs web itu sendiri (`wp-config.php` dan sejenisnya) tetap berfungsi. Dengan cadangan yang lebih lama, pengguna mendapat kata sandi baru: WordPress mendapatkannya di `wp-config.php` secara otomatis; untuk perangkat lunak lain, salin dari **Basis data**.

Tidak ada di cadangan situs web, jadi tidak dibuat lagi: sertifikat SSL (dapatkan yang baru di tab **SSL / HTTPS** situs web setelah DNS-nya mengarah ke server baru), tugas cron, akun SFTP, program latar belakang, pengalihan seluruh situs web, dan pengaturan situs web lainnya (cadangan yang dibuat Nefo 0.28 atau lebih baru membawa kembali folder yang dilindungi kata sandi dan aturan pengalihannya). Semua itu ada di cadangan **Pengaturan panel**: lihat [Memindahkan seluruh server](#move-a-whole-server).

Cadangan yang dibuat oleh Nefo 0.24.1 atau sesudahnya mencatat jenis setiap situs web: situs web aplikasi (Node.js, Python, Java) dibuat lagi dengan runtime, perintah mulai, port, dan batas memorinya, dan situs web reverse proxy dengan alamat dan opsinya. Instal dulu runtime aplikasinya di halaman **Perangkat lunak**; jika belum ada, pemulihan berhenti dan memberi tahu Anda. Cadangan yang dibuat oleh versi yang lebih lama hanya mencatat versi PHP, dan situs web seperti itu dibuat lagi sebagai situs web statis: buat dulu situs web itu dengan domain dan jenis yang sama (lihat [Situs web](./websites#create-a-website)), lalu pulihkan, dan pemulihan hanya mengganti file dan basis datanya.

Pemulihan tidak pernah mengganti situs web tanpa konfirmasi: Anda mengetik domainnya di dialog, baik situs web itu ada maupun tidak. Memulihkan di atas situs web yang sudah ada mengganti file dan basis datanya, seperti biasa.

::: tip
Cadangan situs web menyimpan kata sandi pengguna basis datanya, di samping file dan dump. Perlakukan cadangan sesensitif situs web itu sendiri. Mengenkripsi salinan jarak jauh membuatnya tidak terbaca di penyimpanan.
:::

## Jenis cadangan lainnya {#other-kinds-of-backups}

| Jenis | Di server baru |
|---|---|
| **Basis data** | Dibuat lagi jika belum ada, dengan kata sandi penggunanya dari cadangan jika cadangan menyimpannya |
| **Folder** | Dibuat lagi jika belum ada |
| **Aplikasi** | Instal dulu aplikasinya dari Toko aplikasi (image-nya diunduh lagi), lalu pulihkan |
| **Pengaturan panel** | Menampilkan apa yang akan disiapkannya di sini dan menerapkan yang Anda centang: lihat [Memindahkan seluruh server](#move-a-whole-server) |

## Mendekripsi salinan secara manual {#decrypt-a-copy-by-hand}

Anda juga bisa mengunduh sendiri file cadangan dari penyimpanan: dari konsol S3, dengan klien SFTP, atau dari Google Drive di browser. Salinan terenkripsi (`.tar.gz.enc`) hanya membutuhkan passphrase-nya. Dekripsi dengan program `nefo`, di server Linux mana pun yang sudah menginstalnya:

```sh
nefo decrypt-backup example.com_20261126-030000.tar.gz.enc
```

Program ini menanyakan passphrase lalu menulis `example.com_20261126-030000.tar.gz` di sebelahnya. Lihat [Baris perintah](./cli#nefo-decrypt-backup).

Arsip itu berisi file situs web di bawah `files/` dan dump basis data di bawah `databases/`. Ekstrak dengan `tar xzf`.

## Format salinan terenkripsi {#format-of-encrypted-copies}

Sebagai referensi, dan untuk mendekripsi salinan tanpa Nefo. Semua angka berformat big-endian.

| Offset | Ukuran | Isi |
|---|---|---|
| 0 | 7 | `NEFOENC` (ASCII) |
| 7 | 1 | Versi format: 1 |
| 8 | 1 | Penurunan kunci: 1 = scrypt |
| 9 | 1 | Biaya scrypt, log2(N): 16 |
| 10 | 1 | scrypt r: 8 |
| 11 | 1 | scrypt p: 1 |
| 12 | 1 | Cipher: 1 = AES-256-GCM |
| 13 | 1 | log2(ukuran potongan): 16, untuk 64 KiB |
| 14 | 2 | Nol |
| 16 | 32 | Salt, acak untuk setiap file |
| 48 | 12 | Pemeriksa kunci |
| 60 | 4 | CRC-32 (IEEE) dari byte 0 sampai 59 |

- scrypt(passphrase, salt, N, r, p) menghasilkan 44 byte. Byte 0–31 adalah kunci AES-256; byte 32–43 harus sama dengan pemeriksa kunci, jika tidak, passphrase-nya salah.
- Setelah header 64 byte datang potongan-potongannya. Arsip dipotong menjadi bagian sebesar ukuran potongan. Bagian terakhir lebih pendek, mungkin kosong, jadi selalu ada ukuran ÷ potongan + 1 bagian (dibulatkan ke bawah, ditambah satu).
- Setiap bagian disegel dengan AES-256-GCM, dengan header 64 byte sebagai data tambahan, dan nonce: nomor bagian mulai dari 0 (8 byte), 3 byte nol, lalu `01` untuk bagian terakhir dan `00` untuk yang lain. Bagian disimpan sebagai ciphertext diikuti tag 16 byte.
- Ukuran file adalah 64 + ukuran + 16 × (ukuran ÷ 65536 + 1).
