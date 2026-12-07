---
title: Catatan perubahan
description: Apa yang berubah di setiap rilis Nefo, yang terbaru lebih dulu, dan apa yang perlu diketahui sebelum Anda memperbarui.
---

# Catatan perubahan

Setiap rilis Nefo, yang terbaru lebih dulu, dengan apa yang baru, apa yang berubah, dan apa yang diperbaiki, serta apa yang perlu diketahui sebelum Anda memperbarui. Setiap rilis menautkan ke halamannya di GitHub, yang berisi program untuk amd64 dan arm64, penginstal, checksum, dan tanda tangannya. Untuk memperbarui, lihat [Pembaruan](./docs/update).

::: warning Kembali setelah pembaruan
v0.21.0, v0.22.0, v0.23.0, v0.24.0, v0.25.0, v0.26.0, v0.27.0, dan v0.28.0 masing-masing mengubah format basis data panel saat pertama kali dijalankan. Setelah itu, versi yang lebih lama menolak berjalan dengan data tersebut. Jika Anda mungkin ingin kembali, salin `/var/lib/nefo` sebelum memperbarui, seperti yang ditunjukkan di [Pembaruan](./docs/update#if-an-update-fails).
:::

## v0.28.0 {#v0-28-0}

7 Desember 2026 · [Rilis di GitHub](https://github.com/nefocp/nefo/releases/tag/v0.28.0)

Folder yang dilindungi kata sandi dan aturan pengalihan untuk setiap situs web, jaringan, volume, dan registry privat Docker, serta tugas cron yang berjalan setiap beberapa detik. File yang menyimpan tugas cron kini hanya bisa dibaca oleh root. Baca **Sebelum memperbarui** terlebih dahulu.

**Baru**

- **Folder yang dilindungi kata sandi:** lindungi hingga 20 folder sebuah situs web, seperti `/wp-admin/`, atau `/` untuk seluruh situs web, masing-masing dengan hingga 20 pengguna, di Nginx, Apache, dan OpenLiteSpeed dan di semua jenis situs web, termasuk situs web aplikasi dan situs web reverse proxy. Hingga 5 alamat di dalam folder bisa dibiarkan terbuka: untuk `/wp-admin/`, panel menawarkan untuk membiarkan `admin-ajax.php` WordPress terbuka. Kata sandi diminta sebelum cache halaman, PHP, aplikasi, atau upstream menjawab. Lihat [Folder yang dilindungi kata sandi](./docs/websites#password-protected-folders).
- **Aturan pengalihan:** hingga 100 aturan per situs web mengirim sebuah alamat, atau sebuah alamat beserta semua yang ada di bawahnya, ke alamat lengkap atau ke path situs web, dengan 301, 302, 307, atau 308, di semua domain situs web atau di salah satunya, dengan atau tanpa query string. Server web menjawabnya sendiri, sebelum PHP, aplikasi, atau upstream, dan sebelum kata sandi folder. Aturan yang akan membuat loop, serta aturan untuk validasi Let's Encrypt atau webhook Git, ditolak. Lihat [Aturan pengalihan](./docs/websites#redirect-rules).
- Folder dan aturan ikut tersalin saat Anda mengkloning situs web (aturan yang mengirim pengunjung ke domain situs web lama akan mengirim mereka ke domain salinannya), ada di cadangan situs web itu sendiri mulai versi ini, dan di cadangan **Pengaturan panel**.
- **Jaringan Docker:** buat jaringan bridge, dengan subnet dan gateway Anda sendiri jika mau, atau jaringan internal yang kontainernya tidak bisa menjangkau internet. Hubungkan kontainer ke jaringan, dengan alias, saat kontainer berjalan, lepaskan, dan hapus jaringan yang tidak dipakai kontainer mana pun. Tab **Kontainer** menampilkan jaringan setiap kontainer. Lihat [Jaringan](./docs/docker#networks).
- **Volume Docker:** buat dan hapus volume, lihat kontainer yang memakainya, ukur ukurannya saat Anda minta (dengan prioritas terendah), dan hapus volume tak terpakai yang Anda centang, dalam satu tugas. Volume proyek Compose dan aplikasi milik panel tidak pernah ada di daftar itu. Lihat [Volume](./docs/docker#volumes).
- **Registry privat Docker:** simpan dan uji kredensial hingga 20 registry, seperti `ghcr.io`, registry GitLab, registry Anda sendiri, atau akun Docker Hub Anda. Panel memakainya setiap kali mengunduh image dari registry itu: **Unduh image**, **Jalankan kontainer**, proyek Compose, dan **Toko aplikasi**. Untuk setiap perintah, panel menuliskannya ke folder sementara yang hanya bisa dibaca root lalu menghapusnya: tidak pernah ke `/root/.docker/config.json`, ke baris perintah, atau ke log. Lihat [Registry privat](./docs/docker#private-registries).
- **Memindahkan seluruh server** kini juga membawa jaringan Docker yang Anda buat dan registry privat beserta kredensialnya. Lihat [Memindahkan seluruh server](./docs/restore-new-server#move-a-whole-server).
- **Tugas cron setiap beberapa detik:** sebuah tugas bisa berjalan setiap 5, 10, 15, 20, atau 30 detik, dari timer systemd miliknya sendiri. Dua kali jalan tidak pernah tumpang tindih. Tugas berjalan sebagai penggunanya dan menulis ke log yang sama dengan tugas lain, dan tugas situs web juga mendapat filter port. Di antara dua kali jalan, tidak ada yang berjalan untuknya. Lihat [Setiap beberapa detik](./docs/system#every-few-seconds).

**Keamanan**

- `/etc/cron.d/panel` kini hanya bisa dibaca oleh root. Sampai sekarang, pengguna sebuah situs web bisa membaca perintah semua tugas cron, termasuk token atau kata sandi yang tertulis di dalamnya. Saat pertama kali berjalan, panel mengubah izin file itu tanpa menulis ulang isinya.
- **Pemeriksaan keamanan:** pemeriksaan filter port kini juga melihat tugas cron yang berjalan setiap beberapa detik. Jumlah pemeriksaan tetap 28. Lihat [Kode situs web dan port program lain](./docs/security-check#bind-filter).

**Diubah**

- Kata sandi situs web di tab **Blokir akses** kini menjadi folder `/` di **Perlindungan kata sandi**, dengan pengguna dan kata sandi yang sama.
- Kata sandi baru folder yang dilindungi, dan kata sandi yang dipasang panel di depan beberapa aplikasi Toko aplikasi (seperti Stirling-PDF), kini disimpan sebagai hash bcrypt dengan cost 5, seperti `htpasswd -B`, bukan 10. Di Nginx dan Apache, sebuah request ke folder yang dilindungi memakan sekitar 2 ms dalam pengujian kami, bukan sekitar 45 ms.
- `PUT /api/sites/{id}/access` membiarkan kata sandi situs web apa adanya jika request tidak berisi `auth_user`. Sampai sekarang, request tanpanya, seperti `{}`, menghapus kata sandi. Kirim `"auth_user": ""` untuk menghapusnya, atau gunakan `/api/sites/{id}/protect`.
- Memulihkan cadangan situs web yang dibuat oleh versi ini atau yang lebih baru mengembalikan folder yang dilindungi kata sandi dan aturan pengalihannya. Memulihkan ke situs web yang sudah ada membiarkan folder dan aturan milik situs itu apa adanya.
- Di ponsel, halaman **Tugas cron** menampilkan satu kartu untuk setiap tugas, bukan tabel yang harus digulir ke samping.

**Sebelum memperbarui**

- v0.28.0 mengubah format basis data panel (lihat peringatan di atas).
- Kata sandi setiap situs web menjadi folder `/` miliknya, dengan pengguna dan kata sandi yang sama. Pembaruan ini tidak mengubah file server web.
- Kata sandi yang diatur sebelum versi ini tetap memakai hash lama yang lebih lambat: di Nginx dan Apache, setiap request ke foldernya memakan sekitar 45 ms CPU. Atur ulang kata sandinya, meski dengan kata sandi yang sama, agar lebih cepat.
- Skrip yang menghapus kata sandi situs web dengan `PUT /api/sites/{id}/access` kini harus mengirim `"auth_user": ""`.
- Saat pertama kali berjalan, `/etc/cron.d/panel` menjadi hanya bisa dibaca oleh root: skrip Anda yang membacanya sebagai pengguna lain tidak bisa lagi membacanya.

## v0.27.0 {#v0-27-0}

7 Desember 2026 · [Rilis di GitHub](https://github.com/nefocp/nefo/releases/tag/v0.27.0)

Record DNS di delapan penyedia lagi, seluruh server dipindahkan dalam satu tugas, masuk ke WordPress dari panel, pemblokiran negara dan penerusan port untuk seluruh server, jail fail2ban untuk situs web, basis data yang dihapus disimpan selama seminggu, halaman pemakaian disk, serta riwayat pemantauan hingga 90 hari. Kode situs web tidak bisa lagi mendengarkan di port program lain, dan aplikasi serta upstream kini hanya menerima alamat pengunjung itu sendiri. Baca **Sebelum memperbarui** terlebih dahulu.

**Baru**

- **DNS di sembilan penyedia:** Cloudflare, DigitalOcean, Hetzner, Vultr, Akamai (Linode), Amazon Route 53, Porkbun, Namecheap, dan Gandi, dengan hingga 20 akun di **Pengaturan** → **Penyedia DNS**. Halaman **DNS** menampilkan zona dari setiap akun, dan **Arahkan DNS ke sini…**, **Siapkan email**, serta sertifikat wildcard bekerja lewat akun mana pun. Sakelar proxy, pengosongan cache, dan Email Routing tetap khusus Cloudflare. Panel hanya menghubungi penyedia saat Anda memakainya, dan hanya menampilkan beberapa karakter terakhir dari kredensial. Lihat [DNS](./docs/dns).
- **Memindahkan seluruh server:** jenis cadangan baru, **Pengaturan panel**, menyimpan apa yang disiapkan panel di sekitar situs web: perangkat lunak, pengaturan dan sertifikat situs web, kunci SFTP, deploy Git, tugas cron, program latar belakang, aturan firewall dan penerusan port, jail situs web, pemblokiran negara, peringatan, penyimpanan, jadwal pencadangan dan pemindaian malware, serta akun DNS. Di server baru, cadangan ini mencantumkan setiap item, lalu dalam satu tugas menginstal perangkat lunak, memulihkan situs web dari cadangannya di penyimpanan yang sama, dan menerapkan apa yang Anda centang. Pemblokiran negara dan penerusan port lebih dulu diperiksa ulang di server baru, seperti yang dilakukan halaman **Firewall & SSH**. Cadangan ini tidak pernah berisi akun administrator, kunci API, atau konfigurasi panel itu sendiri. Lihat [Memindahkan seluruh server](./docs/restore-new-server#move-a-whole-server).
- **Jadwal pencadangan:** setiap 1 sampai 12 jam; satu jadwal untuk semua situs web, semua basis data, atau semua aplikasi, dengan yang perlu dilewati; dan file yang tidak disertakan dalam cadangan situs web, ditulis seperti baris `.gitignore`. Pencadangan terjadwal berjalan dengan prioritas CPU dan disk yang lebih rendah. Lihat [Pencadangan](./docs/backups).
- **Basis data yang dihapus disimpan selama 7 hari:** menghapus basis data MariaDB, MySQL, atau PostgreSQL lebih dulu menyimpan salinan terkompresi, dan **Basis data yang dihapus** memulihkannya beserta pengguna, kata sandi, dan situs webnya. Simpan salinan selama 1 sampai 90 hari. Menghapus situs web beserta basis datanya juga menyimpan basis data itu dengan cara yang sama. Lihat [Basis data yang dihapus](./docs/databases#deleted-databases).
- **Pemeliharaan tabel:** periksa, perbaiki, optimalkan, dan analisis tabel basis data MariaDB atau MySQL, serta konversi tabel MyISAM dan Aria ke InnoDB. Jalankan VACUUM pada basis data PostgreSQL. Lihat [Memeriksa dan memperbaiki tabel](./docs/databases#tables-and-repair) dan [Menjalankan VACUUM pada basis data PostgreSQL](./docs/postgresql#vacuum).
- **Log lambat PHP dan batas waktu untuk setiap situs web:** PHP-FPM mencatat permintaan yang berjalan lebih lama dari jumlah detik yang Anda pilih, beserta kode yang sedang dijalankannya, dan bisa menghentikan permintaan yang berjalan terlalu lama. Tab **Log** situs web menampilkan log lambat itu. Lihat [Permintaan lambat](./docs/websites#php-slow-log).
- **Pemakaian disk:** **Sistem** → **Pemakaian disk** memindai disk dengan prioritas terendah dan menampilkan apa yang memakai ruang, folder demi folder, beserta file terbesar, dan membuka folder di **File**. Tugas lain tetap berjalan selama pemindaian. Lihat [Pemakaian disk](./docs/os#disk-usage).
- **Pengelola file:** salin dan pindahkan file dan folder (jika nama sudah ada: lewati, ganti dengan yang lama dipindahkan ke tempat sampah, atau simpan keduanya), ukuran folder, ubah pemilik, perbaiki pemilik dan izin situs web, serta pratinjau gambar, video, dan audio. Lihat [File](./docs/files).
- **Pemantauan:** grafik I/O disk dan swap, riwayat yang disimpan selama 7, 30, atau 90 hari, dan grafik hingga 90 hari. Titik yang lebih lama dirata-ratakan, sehingga 90 hari memakan sekitar 2 MB. Lihat [Berapa lama riwayat disimpan](./docs/system#history-retention).
- **Peringatan:** peringatan CPU dan memori menyebutkan 5 proses yang paling banyak memakainya. Peringatan sebelum domain situs web berakhir, yang dicek di registry (nonaktif secara bawaan). Laporan harian 24 jam terakhir, pada jam dan lewat saluran yang Anda pilih (nonaktif secara bawaan). Lihat [Peringatan masa berlaku domain](./docs/mail-alerts#domain-expiry) dan [Laporan harian](./docs/mail-alerts#daily-report).
- **WordPress:** **WP Admin** membuka dasbor situs dalam keadaan sudah masuk, tanpa kata sandinya, dengan kode yang hanya berlaku sekali dan dalam satu menit (hanya dari sesi panel, tidak pernah dengan kunci API). **Periksa file** membandingkan inti dan plugin dengan checksum WordPress.org, dan menginstal ulang inti versi yang sama setelah pencadangan. Instal, perbarui, aktifkan dan nonaktifkan, serta hapus plugin dan tema, atau unggah file zip. Sebuah sakelar meminta mesin pencari tidak mengindeks situs. Lihat [WordPress](./docs/wordpress).
- **Jail situs web di fail2ban:** blokir sementara alamat yang mencoba banyak kata sandi WordPress (`wp-login.php`, dan `xmlrpc.php` kecuali Anda mengecualikannya), meminta file yang hanya dicari penyerang, atau berulang kali salah memasukkan kata sandi situs web, di Nginx, Apache, dan OpenLiteSpeed. Alamat di **Jangan pernah diblokir** dan alamat Cloudflare tidak pernah diblokir. Lihat [Jail situs web](./docs/security#website-jails).
- **Pemblokiran negara untuk seluruh server:** buang koneksi baru dari negara yang Anda pilih, atau hanya izinkan negara itu, di semua port atau di SSH, panel, dan situs web. Panel menolak pengaturan yang akan memutus alamat Anda sendiri atau sesi yang sedang terbuka. Aturannya berada di kernel (nftables), dan tidak ada program yang terus berjalan untuknya. Lihat [Pemblokiran negara untuk seluruh server](./docs/security#server-country-blocking).
- **Penerusan port:** teruskan sebuah port server ini ke port lain di server ini, atau ke port host lain, lewat ufw. Lihat [Penerusan port](./docs/security#port-forwarding).
- **Pemindaian malware terjadwal untuk semua situs web:** harian atau mingguan, satu per satu situs web dan hanya saat server tidak sibuk, dengan peringatan saat menemukan sesuatu yang baru. Pemindaian ini tidak pernah memindahkan file ke karantina dengan sendirinya. Lihat [Pemindaian terjadwal semua situs web](./docs/security#scheduled-malware-scan).

**Keamanan**

- **Apa yang diterima aplikasi dan upstream:** Nginx dan Apache kini hanya mengirim alamat pengunjung itu sendiri ke upstream situs web reverse proxy, situs web aplikasi, dan aplikasi Docker, di `X-Forwarded-For` dan `X-Real-IP`, serta menghapus header penerusan yang ditulis pengunjung ke dalam permintaan (`Forwarded`, `True-Client-IP`, `X-Client-IP`, dan lainnya). Pengunjung tidak bisa lagi menyamar sebagai alamat lain untuk mengakali batas login aplikasi atau aturan alamatnya. OpenLiteSpeed juga menghapusnya, dengan batasan yang dicantumkan di dokumentasi. Lihat [Apa yang diterima aplikasi atau upstream](./docs/websites#what-the-app-or-upstream-receives).
- **CF-Connecting-IP** dihapus dari permintaan saat **Pengunjung datang lewat proxy Cloudflare** nonaktif, sehingga pengunjung tidak bisa mengaturnya untuk aplikasi yang membacanya.
- **Port yang tidak bisa diambil situs web:** kode situs web (PHP-FPM, tugas cron, tugas `at`, situs web aplikasi, program latar belakang, dan perintah yang dijalankan panel sebagai pengguna situs web) kini hanya boleh mendengarkan di port-nya sendiri. Saat Redis, basis data, atau aplikasi situs web lain dimulai ulang, plugin yang diretas tidak bisa lagi mengambil port-nya dan menerima apa yang ditujukan untuknya. Fitur ini memakai program kecil yang dijalankan kernel (BPF), membutuhkan systemd 249 atau yang lebih baru (Ubuntu 22.04, Debian 12, dan yang lebih baru), dan tidak ada program yang terus berjalan untuknya. Pemeriksaan keamanan memberi tahu jika fitur ini tidak bisa bekerja di sebuah server. Lihat [Kode situs web dan port program lain](./docs/security-check#bind-filter).
- **Program latar belakang** kini punya kolom **Port yang didengarkan**. Situs web aplikasi dan program latar belakang tidak bisa lagi memakai port MariaDB, MySQL, PostgreSQL, Redis, dan Memcached.
- **Aplikasi Docker:** file Compose tidak bisa lagi bergabung ke namespace kontainer lain atau ke jaringan host.
- **Pemeriksaan keamanan:** empat pemeriksaan baru, total 28: filter port, port di bawah 1024 yang bisa diambil program apa pun (`net.ipv4.ip_unprivileged_port_start`), pemblokiran negara yang aktif tetapi tidak dimuat, dan penerusan port ke basis data, cache, atau layanan serupa. Lihat [Apa saja yang diperiksa pemeriksaan keamanan](./docs/security-check#what-is-checked).

**Diubah**

- `DELETE /api/databases/{id}` dan `DELETE /api/postgres/databases/{id}` kini menjawab `202` dengan tugas yang lebih dulu menyimpan salinan. Tambahkan `"skip_copy": true` untuk langsung menghapus, tanpa salinan (`200`). Menghapus situs web beserta basis datanya juga menjawab `202` dengan sebuah tugas.
- **Pengaturan** → **Cloudflare** kini menjadi **Pengaturan** → **Penyedia DNS**, dan token Cloudflare yang Anda simpan menjadi akun pertamanya.
- **Perlu perhatian** di dasbor menampilkan disk mulai terisi 85% (peringatan, kritis mulai 90%), dan mengarah ke **Sistem** → **Pemakaian disk**.
- Mengklik file gambar, video, atau audio di **File** membuka pratinjau, bukan editor.
- Riwayat CPU kini berupa rata-rata setiap menit, bukan satu pembacaan per menit: grafik lebih halus, dan lonjakan singkat tampak lebih rendah daripada sebelumnya.
- Nginx dan Apache mengisi `X-Forwarded-For` hanya dengan alamat pengunjung, alih-alih menambahkannya ke daftar yang dibawa permintaan. Jika server ini berada di balik proxy lain atau load balancer (selain Cloudflare dengan pengaturan itu aktif), aplikasi melihat alamat proxy tersebut.
- Vaultwarden yang diinstal mulai versi ini membaca alamat pengunjung dari `X-Forwarded-For`, sehingga mencatat alamat yang benar di OpenLiteSpeed juga. Gotify yang diinstal mulai versi ini memercayai header penerusan dari server web. Instalasi yang dibuat sebelumnya tetap memakai pengaturannya sampai pembaruan aplikasi berikutnya.
- Selama sertifikat divalidasi lewat DNS, operasi situs web lainnya tidak lagi menunggunya.
- Pencadangan terjadwal untuk semua situs web, basis data, atau aplikasi dimulai beberapa menit setelah pergantian jam, tersebar antara :05 dan :25.
- Menginstal fail2ban kini juga menginstal nftables: pemblokiran oleh jail situs web dan pemblokiran negara memakainya.

**Diperbaiki**

- Di Nginx, situs web dengan nama lebih dari 46 karakter, termasuk `www.`, tidak bisa dibuat: uji konfigurasi gagal. Pengaturan Nginx milik panel kini menyisakan ruang untuk nama domain apa pun.
- Menghapus situs web juga menghapus log situs web lain yang namanya diawali nama situs itu, misalnya `example.com.br` untuk `example.com`.
- Kata sandi MariaDB atau MySQL yang mengandung `#` merusak koneksi panel sendiri sebagai pengguna itu, misalnya saat upgrade.
- Perbaikan tabel yang rusak bisa terlewati tanpa galat, dan konversi tabel ke InnoDB melewati tabel yang rusak tanpa pemberitahuan.
- Tepat setelah sebuah tugas selesai, memulai tugas lain bisa ditolak sesaat karena dianggap sibuk.
- Di server tanpa perintah `iptables`, seperti Debian 12 tanpa ufw, pemblokiran oleh fail2ban gagal tanpa pemberitahuan: aksi blokir bawaannya membutuhkan perintah itu. Kini di server seperti itu panel membuat fail2ban memblokir lewat nftables.

**Sebelum memperbarui**

- v0.27.0 mengubah format basis data panel (lihat peringatan di atas).
- Token Cloudflare Anda menjadi akun pertama di **Pengaturan** → **Penyedia DNS**. Tidak ada yang perlu dilakukan.
- Skrip yang menghapus basis data lewat API kini mendapat `202` dan sebuah tugas, dan penghapusan ditolak jika disk tidak punya ruang untuk salinannya. Tambahkan `"skip_copy": true` untuk langsung menghapus, seperti sebelumnya.
- Saat pertama kali berjalan, v0.27.0 menulis ulang konfigurasi server web untuk situs-situs web demi header penerusan, dan memuat ulang server web satu kali. Di Nginx, `/etc/nginx/conf.d/panel.conf` mendapat `server_names_hash_bucket_size 512;`, kecuali file `nginx.conf`, `conf.d`, atau `sites-enabled` milik Anda sendiri sudah mengaturnya.
- Aplikasi di balik Cloudflare yang membaca `CF-Connecting-IP`, seperti Umami, hanya melihat alamat pengunjung jika **Pengunjung datang lewat proxy Cloudflare** aktif.
- Tugas cron situs web, dan apa yang diserahkan pengguna situs web ke `at`, tidak bisa lagi mendengarkan di port. Tugas yang menjalankan server, seperti `@reboot node server.js`, gagal setelah pembaruan: jalankan program itu sebagai **Program latar belakang** dengan port-nya, atau sebagai situs web aplikasi.
- Saat pertama kali berjalan, v0.27.0 memasang filter port pada PHP-FPM, cron, dan at (sebuah drop-in, `/etc/systemd/system/<unit>.d/nefo-bind.conf`) dan menerapkannya ke layanan yang sedang berjalan tanpa memulai ulang layanan itu. Program latar belakang yang dibuat sebelum v0.27.0 masih boleh mendengarkan di port apa pun sampai panel melihatnya berjalan dan mengetahui port-nya, atau sampai Anda mengisi **Port yang didengarkan** lalu menyimpan.

## v0.26.0 {#v0-26-0}

6 Desember 2026 · [Rilis di GitHub](https://github.com/nefocp/nefo/releases/tag/v0.26.0)

phpMyAdmin dan Adminer di port tersendiri, akses Redis untuk setiap situs web, dan bagian kedua dari tinjauan keamanan panel: pengguna situs web tidak bisa lagi mengambil port yang dilepas panel atau server web, atau menjangkau situs web lain lewat Redis yang dipakai bersama. Baca **Sebelum memperbarui** terlebih dahulu.

**Baru**

- **phpMyAdmin dan Adminer di port tersendiri:** kini keduanya terbuka di port alat basis data (port panel + 1, atau port bebas lain), di bawah `/dbtools/`, dan tidak pernah di alamat panel itu sendiri, sehingga halaman yang mereka tampilkan tidak bisa bertindak sebagai panel. Panel membukanya dengan tiket sekali pakai yang terikat pada sesi Anda, dan keduanya tertutup saat Anda keluar. ufw mengizinkan masuk ke port itu siapa pun yang diizinkannya masuk ke port panel, dan **Pengaturan** menampilkan port tersebut. Bookmark lama mengarah ke **Basis data**. Lihat [Port alat basis data](./docs/databases#tools-port).
- **Akses Redis untuk setiap situs web:** **Amankan Redis…** memberi Redis kata sandi dan menolak perintah administrasinya. Lalu **Beri situs web akses sendiri** membuat pengguna Redis yang hanya menjangkau kuncinya sendiri, di basis datanya sendiri, beserta baris yang perlu ditempel ke `wp-config.php`. Redis yang diinstal mulai sekarang sudah diamankan sejak awal. Lihat [Siapa yang bisa memakai Redis](./docs/databases#redis-access).
- **Pemeriksaan keamanan: program tersimpan yang berjalan sebagai akun lain.** Prosedur, fungsi, trigger, event, dan view yang diimpor sebelum v0.25.0 masih bisa berjalan sebagai `root` dan menjangkau basis data lain. Pemeriksaan ini mencantumkannya, dan panel bisa menyerahkannya ke akun impor milik basis data itu sendiri, satu per satu, dengan mempertahankan yang asli jika gagal. Untuk yang tidak bisa diubah dengan aman, dokumentasi menunjukkan cara melakukannya secara manual. Lihat [Program tersimpan yang berjalan sebagai akun lain](./docs/security-check#db-definers).
- **Pemeriksaan keamanan:** peringatan saat Redis tanpa kata sandi, atau Memcached, dipakai bersama oleh dua situs web atau lebih yang menjalankan kode. Pemeriksaan kini berisi 24 item.

**Keamanan**

- **Port panel tetap terpakai:** kini systemd memegang port panel dan port alat basis data (unit `nefo.socket` dan `nefo-tools.socket`), sehingga tidak ada program lain di server yang bisa mengambilnya saat panel dimulai ulang atau diperbarui. Lihat [Port panel tetap terpakai](./docs/security#socket-activation).
- **Server internal phpMyAdmin dan Adminer** dulu mendengarkan di port acak pada 127.0.0.1. Saat port itu kosong, misalnya ketika server web memuat ulang konfigurasinya, pengguna situs web bisa mengambilnya, menerima permintaan yang membawa token rahasia alat-alat itu, atau membuat server web gagal berjalan. Kini keduanya mendengarkan di Unix socket dalam folder yang hanya bisa dipakai root (Nginx), di port 80 pada 127.0.0.2 dan 127.0.0.3 (Apache), atau di port di bawah 1024 (OpenLiteSpeed), dan panel tidak mengirim apa pun ke sana sebelum memastikan bahwa yang mendengarkan di sana memang server web itu sendiri.
- **Webhook deploy dari Git:** pendengar milik panel pindah dari 127.0.0.1:7809 ke Unix socket, sehingga pengguna situs web tidak bisa lagi menerima webhook situs web lain (GitLab mengirim rahasianya apa adanya), memicu deploy situs-situs itu, atau menghalanginya. Webhook yang datang saat panel berhenti mendapat galat, dan situs web tetap berjalan.
- **Redis:** halaman Redis di panel menjangkau Redis hanya melalui Unix socket-nya, dan tidak pernah mengirim kata sandi lewat TCP ke program yang tidak berjalan sebagai Redis.
- **Moodle dan Drupal** membuat sebagian file yang mereka hasilkan saat berjalan (PHP terkompilasi di cache Moodle, template terkompilasi Drupal) bisa ditulis oleh semua pengguna di server, sehingga pengguna situs web lain bisa mengubah PHP yang dijalankan situs itu. Kini panel menambahkan beberapa baris ke `config.php` atau `settings.php` keduanya agar hal itu tidak terjadi lagi, dan memperbaiki file situs yang sudah ada.

**Diperbaiki**

- Docker Compose tidak bisa diinstal di Debian 12, sehingga aplikasi Docker gagal di sana. Kini panel mengambil plugin Compose dari repositori milik Docker sendiri, terbatas pada satu paket itu saja dan diperiksa dengan kunci penandatanganan Docker; Docker sendiri tetap berasal dari Debian. Di Debian 13, perintah `docker` tidak ada setelah Docker diinstal.
- Bagian atas halaman pemeriksaan keamanan menampilkan "Belum diperiksa" di samping waktu pemeriksaan terakhir.

**Sebelum memperbarui**

- v0.26.0 mengubah format basis data panel (lihat peringatan di atas).
- Pembaruan dari v0.25.0 adalah yang terakhir yang membiarkan port panel kosong selama beberapa detik saat panel dimulai ulang, seperti setiap pembaruan sebelumnya: v0.25.0 tidak bisa menyerahkannya. Beberapa detik setelah berjalan, v0.26.0 memulai ulang dirinya sendiri sekali untuk pindah ke unit socket-nya, dan sejak itu systemd terus memegang port tersebut.
- phpMyAdmin dan Adminer memerlukan port baru yang terbuka di firewall Anda. Panel membukanya sendiri di ufw. Jika Anda memakai firewalld atau firewall penyedia, bukalah sendiri: `nefo info` menampilkannya di baris **Tools:**, dan **Buka di phpMyAdmin** menyebutkan port-nya saat browser Anda tidak bisa menjangkaunya.
- Redis yang sudah terinstal tidak berubah: Redis tetap tanpa kata sandi sampai Anda memilih **Amankan Redis…**. Setelah itu, situs web WordPress yang memakainya memerlukan baris baru di `wp-config.php`. Tambahkan `define( 'WP_REDIS_GRACEFUL', true );` terlebih dahulu, agar situs-situs itu tetap berjalan selama peralihan.
- Tidak ada yang berubah di GitHub, GitLab, atau Gitea: konfigurasi situs web mengarah ke pendengar webhook yang baru setelah v0.26.0 pertama kali berjalan.

## v0.25.0 {#v0-25-0}

5 Desember 2026 · [Rilis di GitHub](https://github.com/nefocp/nefo/releases/tag/v0.25.0)

Alamat asli pengunjung di balik proxy Cloudflare, dan rilis keamanan. Sebuah tinjauan atas panel menemukan cara bagi pengguna situs web, file yang diimpor, cadangan, atau kunci API hanya-baca untuk menjangkau lebih jauh dari seharusnya. Semuanya diperbaiki di rilis ini: segera perbarui, dan baca **Sebelum memperbarui** terlebih dahulu.

**Baru**

- **Pengunjung datang lewat proxy Cloudflare:** sakelar untuk setiap situs web, di **Blokir akses**. Saat aktif, server web mengambil alamat pengunjung dari header `CF-Connecting-IP`, tetapi hanya pada permintaan yang datang dari alamat Cloudflare. Log akses, PHP, alamat yang diblokir, batas laju permintaan, statistik lalu lintas, dan aplikasi lalu melihat pengunjung, bukan Cloudflare. Berfungsi di Nginx dan Apache. OpenLiteSpeed hanya bisa melakukannya untuk seluruh server, jadi tidak ditawarkan di sana. Selama ada situs web yang memakainya, panel memperbarui daftar alamat Cloudflare sebulan sekali. Lihat [Di balik proxy Cloudflare](./docs/websites#behind-cloudflare-s-proxy).

**Keamanan**

- **Impor SQL** (unggah basis data, impor situs web, pemulihan cadangan) menjalankan klien `mysql` sebagai root, sehingga dump bisa memakai perintah milik klien itu sendiri: `\!` memberi shell root, dan `LOAD DATA LOCAL INFILE` bisa membaca file apa pun di server. Keduanya kini dimatikan, dan impor berhenti dengan menyebut nomor barisnya. Prosedur, fungsi, trigger, event, dan view dari dump yang diimpor kini dimiliki akun impor milik basis data itu sendiri, bukan akun yang disebut dalam dump (misalnya `root`), sehingga hanya bisa menjangkau basis datanya sendiri. Selain itu, izin pengguna basis data pada nama yang mengandung `_` juga menjangkau basis data lain (dalam izin MySQL, `_` cocok dengan karakter apa pun): panel memperbaikinya saat dimulai.
- **Cadangan yang ditemukan di penyimpanan** tidak lagi dipercaya seperti cadangan milik panel sendiri. Sebelum pemulihan, Anda membaca apa yang akan disiapkan cadangan itu, dan direktif Nginx miliknya serta reverse proxy ke alamat di server ini hanya dipakai jika Anda mencentangnya. Cadangan situs web yang ditemukan hanya memuat basis datanya sendiri, file yang oleh arsip diberikan kepada root atau ditandai setuid diserahkan kepada pengguna situs web, dan tautan yang mengarah ke luar situs web dilewati. Salinan bernama `.enc` yang tidak terenkripsi ditolak, dan salinan tanpa enkripsi di penyimpanan yang mengenkripsi baru dicantumkan setelah Anda mengonfirmasi. Lihat [Cadangan yang ditemukan di penyimpanan](./docs/backups#found-backups).
- **Cadangan aplikasi:** pemulihan hanya mengambil data aplikasi dari arsip dan menolak tautan di tempat folder aplikasi. File Compose dan rahasia aplikasi diperiksa sebelum setiap kali aplikasi dijalankan.
- **Tautan yang dipasang pengguna situs web:** panel bekerja sebagai root di folder situs web, dan tautan simbolik yang dipasang oleh pengguna PHP atau SFTP situs web bisa membuat kunci file, pemasangan aplikasi (WooCommerce, Moodle, dan lainnya), push staging WordPress, impor situs web, ekstraksi arsip, atau pengelola file mengubah file di luar situs web. Kini semuanya menolak melewati tautan. Nginx hanya menyajikan file melalui tautan jika tautan dan file memiliki pemilik yang sama, sehingga sebuah situs web tidak bisa menyajikan file situs web lain. Named pipe (FIFO) tidak lagi membuat unduhan, pencadangan, atau pemindaian malware macet.
- **OpenLiteSpeed** mengambil alamat pengunjung dari header `X-Forwarded-For`, `X-Real-IP`, atau `CF-Connecting-IP`, yang bisa dikirim pengunjung mana pun, sehingga alamat yang diblokir dan pemblokiran negara bisa diakali. Kini ia memakai alamat koneksi; panel memperbaiki pengaturan server saat dimulai. Selain itu, baris `.htaccess` situs web yang berisi karakter kontrol, atau `CacheKeyModify` selain milik plugin LiteSpeed Cache, bisa menambahkan pengaturannya sendiri ke konfigurasi OpenLiteSpeed situs web: kini baris itu dilewati.
- **Masuk:** banyak upaya yang dikirim bersamaan bisa diperiksa semuanya sebelum kegagalan pertama dihitung, melewati batas 5 upaya gagal. Kini setiap upaya dihitung sebelum diperiksa, dan sisanya mendapat "Terlalu banyak upaya masuk sekaligus" tanpa dihitung sebagai kegagalan. Hal yang sama berlaku untuk kode 2FA dan formulir yang meminta kata sandi Anda lagi.
- **Kunci API:** kunci hanya-baca kini hanya membaca status dan daftar. Kunci itu tidak lagi bisa membaca log, log aktivitas, tugas, proses, cron job, file, atau apa pun yang berisi kata sandi. Membuat kunci meminta kata sandi Anda, dan kode 2FA jika aktif. Mengganti kata sandi juga mencabut kunci API Anda, kecuali Anda menghapus centang **Cabut juga kunci API saya**, dan `nefo reset-password` juga mencabutnya (`--keep-api-keys` mempertahankannya). Terminal yang terbuka ditutup saat Anda keluar atau mengganti kata sandi. Lihat [Kunci API](./docs/api).
- **phpMyAdmin dan Adminer:** nilai di basis data (misalnya gambar SVG) yang ditampilkan atau diunduh lewat keduanya bisa menjalankan skrip di alamat panel. Apa pun yang mereka kirim yang bukan halaman atau file mereka sendiri kini dikirim dalam sandbox atau sebagai unduhan, dan transformation wrapper phpMyAdmin ditolak kecuali untuk gambar.
- **Pembaruan:** rilis kini juga menandatangani nomor versinya. `nefo update` dan **Periksa pembaruan** menolak rilis yang tidak lebih baru dari versi yang Anda jalankan (`nefo update --downgrade` jika memang Anda inginkan), sehingga orang yang bisa menyajikan file rilis lama tidak bisa membawa panel Anda kembali ke versi dengan bug yang sudah diketahui. Lihat [Bagaimana rilis diverifikasi](./docs/update#how-releases-are-verified).
- **Penyimpanan SFTP:** saat Anda menyimpan penyimpanan yang servernya kini menunjukkan kunci host yang berbeda dari yang dipercaya, panel berhenti sebelum mengirim kata sandi atau kunci, dan menampilkan kedua sidik jari. Pilih **Percayai kunci baru dan simpan** hanya jika Anda memang mengharapkan perubahan itu.
- Salinan terenkripsi yang header-nya meminta pengaturan scrypt ekstrem ditolak, alih-alih membuat pemulihan memakan banyak memori dan waktu.

**Diubah**

- Jika kunci file tidak bisa dipasang kembali setelah suatu perubahan, situs web menampilkan **Tidak terkunci: gagal dikunci lagi** dengan tombol **Kunci lagi**, bukannya tampak terkunci, dan panel mencoba lagi setiap jam.

**Diperbaiki**

- Pemasangan Laravel atau Drupal gagal ("//vendor/composer does not exist") karena Composer dijalankan di `/`.

**Sebelum memperbarui**

- v0.25.0 mengubah format basis data panel (lihat peringatan di atas), dan rilis hingga v0.24.1 tidak menandatangani nomor versinya, sehingga `nefo update` menolaknya. Untuk kembali, Anda harus memasang versi lama secara manual, dengan salinan `/var/lib/nefo` yang Anda buat sebelum memperbarui.
- Saat pertama kali dimulai, v0.25.0 menulis ulang konfigurasi Nginx dan OpenLiteSpeed situs web dan memperbaiki izin basis data. Situs web tetap berjalan.
- Situs web yang dipulihkan sebelum pembaruan ini dari cadangan yang ditemukan di penyimpanan disiapkan dengan semua yang diminta cadangan itu, termasuk direktif Nginx miliknya dan alamat proxy, dan panel kini menganggap cadangan tersebut miliknya sendiri. Jika Anda pernah memulihkan cadangan yang bukan buatan Anda sendiri, periksa situs web tersebut.
- Impor dump yang berisi perintah klien `mysql` (baris yang diawali `\`, seperti `\!` atau `\.`) atau `LOAD DATA LOCAL INFILE` kini berhenti dengan galat. Dump buatan `mysqldump`, phpMyAdmin, dan panel lain tidak memilikinya. Prosedur yang membaca basis data lain berhenti bekerja, karena kini berjalan sebagai akun impor basis datanya sendiri.
- Skrip yang membaca log atau file dengan kunci API hanya-baca kini memerlukan kunci akses penuh, dan membuat kunci lewat API memerlukan `password` (dan `code` dengan 2FA).

## v0.24.1 {#v0-24-1}

28 November 2026 · [Rilis di GitHub](https://github.com/nefocp/nefo/releases/tag/v0.24.1)

Cadangan situs web yang memulihkan situs aplikasi dan situs reverse proxy, pemeriksaan keamanan yang lebih cepat, dan perbaikan untuk ketujuh bahasa.

**Diubah**

- **Cadangan situs web mencatat jenis situsnya,** sehingga saat dipulihkan di server yang belum punya situs itu, situs aplikasi (Node.js, Python, Java) kembali dengan runtime, perintah mulai, port, dan batas memorinya, dan situs reverse proxy kembali dengan alamat dan opsinya. Instal dulu runtime aplikasinya di halaman **Perangkat lunak**. Cadangan yang dibuat versi lama tetap kembali sebagai situs statis. Cadangan situs aplikasi Docker ditolak, beserta langkah yang perlu dilakukan: instal dulu aplikasinya dari Toko aplikasi, lalu pulihkan cadangan aplikasinya. Lihat [Memulihkan di server baru](./docs/restore-new-server).
- **Pemeriksaan keamanan menjalankan pemeriksaannya bersamaan,** paling lama 5 detik untuk setiap program yang ditanyainya dan 25 detik untuk seluruh pemeriksaan. Pemeriksaan yang tidak selesai tepat waktu ditandai **hasil sebagian**, alih-alih menahan pemeriksaan lainnya. Lihat [Pemeriksaan keamanan](./docs/security-check).

**Diperbaiki**

- Di server yang sibuk, pemeriksaan keamanan bisa berjalan lama lalu berakhir dengan galat server.
- Di kontainer dengan batas memori, dasbor menghitung page cache dan memori yang dibebaskan kernel saat program membutuhkannya sebagai terpakai, sehingga memori tampak hampir penuh setelah pencadangan atau unduhan besar. Pengaturan swap kini juga menampilkan memori kontainer.
- Di server yang memakai repositori PHP, PHP terbaru dari repositori (8.6 di Ubuntu 24.04) dianggap sebagai versi PHP bawaan distribusi: halaman **Perangkat lunak** tertukar menampilkan asal kedua versi, dan server web yang diinstal sesudahnya mendapat versi itu, bukan versi distribusi.
- Aplikasi yang ditambahkan katalog Toko aplikasi yang lebih baru tidak punya logo di luar halaman Toko aplikasi.
- Pada bahasa dengan teks yang lebih panjang, menu akun memotong daftar bahasa (kini dua kolom), tab di panel situs web memotong namanya (kini bisa dua baris), dan bilah atas bisa turun ke baris kedua di layar sempit.
- Beberapa teks antarmuka berbahasa Tionghoa, Rusia, dan Indonesia diperbaiki.

## v0.24.0 {#v0-24-0}

27 November 2026 · [Rilis di GitHub](https://github.com/nefocp/nefo/releases/tag/v0.24.0)

Tujuh bahasa antarmuka, pencadangan ke Google Drive, pemulihan di server baru, dan pemeriksaan keamanan.

**Baru**

- **Antarmuka dalam tujuh bahasa:** Tionghoa, Spanyol, Portugis, Rusia, dan Indonesia di samping Inggris dan Vietnam, termasuk teks Toko aplikasi. Setiap bahasa adalah file terpisah yang baru diunduh browser saat bahasa itu dipakai, dan file antarmuka kini dikirim dalam bentuk terkompresi gzip: skrip utama turun dari 478 KB menjadi 163 KB.
- **Pencadangan ke Google Drive,** dengan OAuth client milik Anda sendiri, masuk dengan kode perangkat, akses hanya ke file yang dibuat panel, dan unggahan yang berlanjut setelah terputus. Lihat [Google Drive](./docs/backups#google-drive).
- **Salinan jarak jauh terenkripsi:** setiap penyimpanan (S3, SFTP, Google Drive) bisa mengenkripsi cadangan yang diterimanya dengan passphrase: scrypt dan AES-256-GCM dalam potongan bernomor, sehingga salinan yang terpotong atau diubah ditolak. `nefo decrypt-backup` membuka salinan secara manual. Lihat [Mengenkripsi salinan](./docs/backups#encrypt-the-copies).
- **Pemulihan di server baru:** **Cari cadangan** menampilkan cadangan di penyimpanan yang tidak dikenal panel ini, dan pemulihan membuat situs web yang belum ada, beserta domain, alias, versi PHP, file, dan basis data dengan kata sandinya. Memulihkan cadangan situs web yang sudah dihapus membuatnya kembali dengan cara yang sama. Lihat [Memulihkan di server baru](./docs/restore-new-server).
- **Situs web:** kloning situs web aplikasi Node.js, Python, dan Docker, serta situs web dengan basis data PostgreSQL. Menghapus situs web bisa mempertahankan basis datanya, dan secara bawaan membuat cadangan terlebih dahulu. Jenis situs web baru, reverse proxy, meneruskan ke alamat mana pun, di Nginx, Apache, dan OpenLiteSpeed. Lihat [Situs web](./docs/websites#reverse-proxy-websites).
- **Pemeriksaan keamanan:** 22 pemeriksaan cepat atas server (SSH, firewall, pembaruan, basis data atau Redis yang terbuka ke internet, port Docker yang melewati ufw, file yang bisa dijangkau lewat HTTP, sertifikat, pengaturan PHP…), masing-masing dengan tautan ke perbaikannya, sesuai permintaan atau setiap hari. Lihat [Pemeriksaan keamanan](./docs/security-check).
- **Peringatan saat masuk** untuk masuk lewat SSH (setiap kali, atau hanya dari alamat baru), rentetan upaya masuk SSH yang gagal, dan masuk ke panel. Lihat [Peringatan saat masuk](./docs/mail-alerts#sign-in-alerts).
- **Pemblokiran negara** per situs web, dengan data negara gratis dari DB-IP, yang baru diunduh setelah ada situs web yang memakainya. Fitur ini juga berfungsi di situs web reverse proxy. Lihat [Pemblokiran negara dan penguncian file](./docs/website-protection).
- **Penguncian file** per situs web: kodenya menjadi hanya-baca bagi PHP dan akun SFTP-nya, kecuali folder yang harus ditulisinya, dengan peringatan harian opsional saat file PHP berubah. `nefo unlock-files` mengembalikan file seperti semula sebelum Anda menghapus Nefo.
- **Basis data:** MariaDB 11.4, 11.8, dan 12.3 LTS dari repositori MariaDB, dan peningkatan versi di tempat dengan dump terlebih dahulu dan jalan kembali jika gagal; peralihan antara MariaDB dan MySQL yang ikut membawa basis datanya; rotasi log kueri lambat. Lihat [Basis data](./docs/databases#mariadb-versions).
- **PostgreSQL:** versi 15 sampai 19 dari proyek PostgreSQL, akses jarak jauh per basis data (TLS, scram-sha-256, aturan firewall per alamat), dan peningkatan versi mayor dengan dump terlebih dahulu dan jalan kembali. Dump yang disimpan oleh peningkatan versi ditampilkan dalam daftar, dengan tombol hapus. Lihat [PostgreSQL](./docs/postgresql).
- **Record email di halaman DNS:** MX, satu record SPF gabungan, dan DMARC untuk Google Workspace, Microsoft 365, Zoho Mail, Cloudflare Email Routing, atau penyedia lain, lewat Cloudflare. Lihat [DNS (Cloudflare)](./docs/dns#set-up-email-records).
- **Perangkat lunak:** Java (OpenJDK 17, 21, dan 25) untuk situs web aplikasi, ionCube Loader untuk setiap versi PHP, dan PHP 8.6, yang ditawarkan dengan sendirinya setelah repositori PHP menyediakannya. Lihat [Perangkat lunak](./docs/software).
- **Toko aplikasi:** 15 aplikasi baru, total 42: Grafana, ntfy, Gotify, Memos, linkding, Navidrome, Vikunja, Actual Budget, changedetection.io, Healthchecks, listmonk, Kanboard, FreshRSS, Jellyfin, dan Mealie. Lihat [Toko aplikasi](./docs/apps).

**Diubah**

- Angka memori mengikuti batas memori kontainer itu sendiri (LXC), di dasbor, di peringatan, di penyiapan, dan di pemeriksaan Toko aplikasi.
- Angka disk di halaman penyiapan diperbaiki, dan kini ikut menghitung daftar paket apt di server yang belum pernah mengunduhnya.
- Katalog Toko aplikasi yang lebih baru, yang berisi aplikasi yang tidak bisa dijalankan panel versi lama, kini hanya melewatkan aplikasi-aplikasi itu. Aplikasi yang ditambahkan katalog yang lebih baru menampilkan namanya di mana-mana.

**Diperbaiki**

- PHP 8.5 tidak bisa diinstal, karena OPcache tidak lagi punya paket sendiri.
- Di Ubuntu 26.04, menginstal PostgreSQL (atau layanan lain) bisa gagal saat systemd menjalankan ulang dirinya sendiri setelah apt. Panel kini mencoba `systemctl` lagi selama systemd belum bisa dihubungi.
- Firewall web ditawarkan di distribusi yang tidak punya modul ModSecurity untuk server webnya (Ubuntu 22.04 dengan Nginx). Kini firewall web ditampilkan sebagai tidak ditawarkan, beserta alasannya.
- Teks halaman WordPress yang masih kosong terpotong di tengah kalimat.

## v0.23.0 {#v0-23-0}

26 November 2026 · [Rilis di GitHub](https://github.com/nefocp/nefo/releases/tag/v0.23.0)

Kunci API, impor situs web, halaman penyiapan, serta lebih banyak server basis data dan versi PHP.

**Baru**

- **Kunci API** untuk skrip Anda sendiri, di **Pengaturan** → **Kunci API**: hanya-baca atau akses penuh, daftar alamat yang diizinkan, dan tanggal kedaluwarsa. Kunci dikirim di header `Authorization: Bearer` dan hanya disimpan sebagai hash, dan kunci yang salah dihitung sebagai upaya masuk yang gagal. Tidak ada kunci yang bisa membuka terminal, Adminer, phpMyAdmin, akun, atau kunci-kunci itu sendiri. Kunci hanya-baca tidak bisa membaca kata sandi, file, ekspor, atau unduhan cadangan. Lihat [Kunci API](./docs/api).
- **Impor situs web** dari cadangan lengkap cPanel (situs web, basis data beserta pengguna dan kata sandinya, sertifikat, dan tugas cron), atau dari arsip situs dan dump SQL yang dibuat oleh aaPanel atau server lain. Arsip berbahaya ditolak, dump MySQL 8 disesuaikan untuk MariaDB, dan impor yang gagal menghapus semua yang sudah dibuatnya. Lihat [Mengimpor situs web](./docs/import).
- **Halaman penyiapan** saat pertama kali masuk: pilih server web, versi PHP, server basis data, dan tambahan di satu halaman, lihat perkiraan memori dan disk yang dibutuhkan, lalu instal semuanya sebagai satu tugas. `nefo setup` melakukan hal yang sama di baris perintah, dan penginstal menerima opsi yang sama. Tanpa opsi, penginstal berperilaku seperti sebelumnya. Lihat [Langkah pertama](./docs/first-steps#set-up-the-server).
- **MySQL 8.4 LTS** sebagai alternatif MariaDB (salah satunya per server), dari repositori Oracle dengan kuncinya yang dipatok. MySQL hanya ditawarkan di server amd64.
- **phpMyAdmin**, yang hanya bisa dijangkau melalui halaman masuk panel.
- **PostgreSQL** di halaman **Basis data**: basis data, pemilik, impor dan ekspor, serta pencadangan.
- **Memcached**, yang hanya mendengarkan di server itu sendiri, tanpa UDP.
- **PHP 5.6 sampai 7.3**, untuk situs web yang dipindahkan dari server lama. Versi-versi ini hanya diinstal setelah Anda mengonfirmasi, dan tidak pernah bisa menjadi satu-satunya versi PHP di server.
- **Tanda akhir masa dukungan untuk PHP:** versi yang sudah melewati akhir dukungan keamanan PHP ditandai di halaman **Perangkat lunak** dan di situs webnya. Versi PHP milik distribusi Anda sendiri tidak pernah ditandai, karena distribusi terus menambalnya. Lihat [Perangkat lunak](./docs/software#end-of-life).
- **Composer** dan **WP-CLI** di halaman **Perangkat lunak**.

**Diubah**

- Di Ubuntu, versi PHP tambahan sekarang berasal dari `packages.sury.org`, karena `ppa:ondrej/php` tidak lagi menerima pembaruan. Server yang punya PPA itu beralih sekali, saat panel dijalankan: file sumber PPA dipindahkan ke `/var/lib/nefo/apt-backup`, tidak ada yang diinstal atau dihapus, dan paket PHP yang terinstal diperbarui dari sumber baru setelah `apt-get update` berikutnya.

**Diperbaiki**

- Situs web yang dibuat dalam keadaan ditangguhkan sekarang juga disimpan sebagai ditangguhkan.
- Folder yang dibuat panel untuk program lain tidak lagi mendapat izin ketat milik panel sendiri (umask 077).
- Versi PHP milik distribusi dikenali di server baru, sebelum apt mengunduh daftar paketnya.
- `@` saja (domain itu sendiri) tidak lagi merusak pesan di halaman DNS.
- Tugas yang crash sekarang menulis stack trace-nya ke log panel.

## v0.22.0 {#v0-22-0}

26 November 2026 · [Rilis di GitHub](https://github.com/nefocp/nefo/releases/tag/v0.22.0)

Pemantauan situs web, lebih banyak saluran peringatan, dan DNS Cloudflare.

**Baru**

- **Pemantauan situs web:** setiap situs web diperiksa setiap 1 sampai 10 menit (kode status, kata kunci opsional, dan masa berlaku sertifikat). Situs web dianggap mati setelah dua pemeriksaan gagal, dan Anda mendapat peringatan saat situs mati dan saat hidup kembali. Panel menampilkan uptime selama 24 jam dan 7 hari, waktu respons, dan kegagalan terbaru. Permintaan pemantauan tidak dihitung dalam statistik lalu lintas. Lihat [Pemantauan](./docs/websites#monitoring).
- **Peringatan lewat Discord, Slack, dan webhook.** Webhook ditandatangani dengan HMAC-SHA256. URL yang tersimpan disamarkan, dan alamat di server itu sendiri, alamat link-local, dan alamat metadata cloud ditolak saat peringatan dikirim. Lihat [Email dan peringatan](./docs/mail-alerts).
- **Halaman DNS untuk zona Cloudflare:** tampilkan, tambah, edit, dan hapus record, aktifkan atau nonaktifkan proxy, kosongkan cache, dan arahkan domain situs web ke server ini dengan pratinjau terlebih dahulu. Lihat [DNS (Cloudflare)](./docs/dns).

## v0.21.0 {#v0-21-0}

26 November 2026 · [Rilis di GitHub](https://github.com/nefocp/nefo/releases/tag/v0.21.0)

Alat sistem, kunci SSH, dan lebih banyak opsi situs web.

**Baru**

- **Halaman Sistem:** pembaruan sistem operasi (pembaruan keamanan ditandai, instal semua atau hanya pembaruan keamanan, pembaruan keamanan otomatis, dan pemberitahuan saat server perlu dimulai ulang), file swap dan swappiness, zona waktu, sinkronisasi jam, nama host, TCP BBR, dan pembersihan disk. Pemeriksaan pembaruan di latar belakang menunggu 30 menit setelah panel dijalankan, dan memakai ulang daftar paket yang disegarkan dalam 6 jam terakhir. Lihat [Sistem](./docs/os).
- **Kunci SSH** di halaman **Firewall & SSH**: tampilkan, tambah, dan hapus. Kunci privat, kunci lemah, dan duplikat ditolak, dan jalan masuk terakhir tidak bisa dihapus.
- **Situs web:** nonaktifkan HTTPS dan hapus sertifikat, di ketiga server web; HSTS, dengan `includeSubDomains` sebagai opsi; cache halaman per situs web PHP di Nginx, dengan tombol pengosongan; kloning situs web PHP atau statis beserta file, pengaturan, dan basis datanya; dorong salinan staging WordPress kembali ke situs web live, setelah pencadangan.

**Diperbaiki**

- Proses apt milik panel sendiri tidak pernah tumpang-tindih, dan panel menunggu kunci apt milik program lain alih-alih gagal.
- Di kontainer yang `/etc/hosts`-nya di-bind-mount, nama host ditulis langsung di file itu. Nama host yang ditolak sistem memberi pesan kesalahan yang jelas.

## v0.20.2 {#v0-20-2}

26 November 2026 · [Rilis di GitHub](https://github.com/nefocp/nefo/releases/tag/v0.20.2)

**Diubah**

- Nginx sekarang mengompres CSS, JavaScript, SVG, dan font. Debian dan Ubuntu hanya mengaktifkan kompresi untuk HTML, jadi file-file ini dulu dikirim tanpa kompresi. Pengaturan yang sudah ada di `nginx.conf` dibiarkan apa adanya. Server yang sudah ada mendapat perubahan ini saat panel yang diperbarui dijalankan.

**Diperbaiki**

- Setiap rilis sekarang membawa katalog toko aplikasi yang ditandatangani. Sebelumnya, panel mencarinya sekali sehari dan mencatat HTTP 404 di log.

## v0.20.1 {#v0-20-1}

26 November 2026 · [Rilis di GitHub](https://github.com/nefocp/nefo/releases/tag/v0.20.1)

**Diperbaiki**

- Penginstal gagal di setiap sistem yang didukung: penginstal membaca versi sistem dari `/etc/os-release` alih-alih versinya sendiri, dan mencoba mengunduh rilis yang tidak ada. Setelah perbaikan, penginstal diuji di server Ubuntu 24.04 dan Debian 12 yang baru diinstal.

## v0.20.0 {#v0-20-0}

26 November 2026 · [Tag di GitHub](https://github.com/nefocp/nefo/releases/tag/v0.20.0)

Rilis publik pertama. Penginstalnya gagal (diperbaiki di v0.20.1), dan GitHub tidak punya file rilis untuknya, hanya tag. Instal rilis yang lebih baru.

Rilis ini berisi situs web di Nginx, Apache, atau OpenLiteSpeed dengan PHP-FPM, aplikasi Node.js dan Python, sertifikat Let's Encrypt, deploy dari Git, dan toolkit WordPress; toko aplikasi dengan aplikasi PHP dan Docker; MariaDB, Redis, pengelola file, terminal web, dan pencadangan ke penyimpanan yang kompatibel dengan S3 dan SFTP; firewall (ufw), fail2ban, dan pengaturan SSH dengan pengaman agar tidak terkunci, firewall aplikasi web, dan pemindai malware; rilis yang ditandatangani dan `nefo update`; serta antarmuka dalam bahasa Inggris dan Vietnam.
