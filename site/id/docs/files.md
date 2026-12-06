---
title: File
description: Jelajahi, edit, unggah, unduh, cari, salin, pindahkan, kompres, dan ekstrak file di browser, pratinjau gambar dan media, ukur folder, ubah pemilik, perbaiki izin situs web, serta pulihkan item yang terhapus dari tempat sampah.
---

# File

Halaman **File** di Nefo adalah pengelola file di browser: menjelajah, mengedit file teks hingga 2 MB, mempratinjau gambar, video, dan audio, mengunggah hingga 4 GB sekaligus, mengunduh, mengambil file dari URL, mencari berdasarkan nama atau isi, menyalin dan memindahkan banyak item sekaligus, mengompres dan mengekstrak, mengukur folder, mengubah pemilik dan memperbaiki pemilik serta izin situs web, serta memulihkan item yang terhapus dari tempat sampah 30 hari. Di dalam folder situs web, pengelola file bekerja sebagai pengguna situs web itu dan tidak bisa keluar dari foldernya.

Halaman ini membahas semua hal tersebut. Panel berjalan sebagai root, jadi halaman ini juga menjelaskan ke mana saja Anda bisa pergi dan apa yang ditolak panel untuk diubah.

## Menemukan jalan {#find-your-way}

Pengelola file terbuka di `/var/www`, tempat setiap situs web punya foldernya, `/var/www/example.com`.

- Pilih nama folder untuk membukanya. **Naik** menuju folder induk dan **Muat ulang** membaca folder lagi.
- Setiap bagian path di bagian atas bisa diklik. Tombol rumah (**Situs web**) membawa Anda kembali ke `/var/www`.
- Untuk melompat ke folder mana pun, pilih tombol pensil (**Ketik path**), ketik path absolut seperti `/etc/nginx`, lalu pilih **Buka**.
- Tabel menampilkan **Nama**, **Ukuran**, **Izin**, **Pemilik**, dan **Diubah**. Folder dengan lebih dari 5.000 item hanya menampilkan 5.000 item pertama.

## Apa yang bisa Anda jangkau {#what-you-can-reach}

Di luar folder situs web, Anda bekerja sebagai root di seluruh sistem file.

Di dalam folder situs web, `/var/www/example.com`, setiap operasi dibatasi pada folder itu, dan lencana berisi domain muncul di sebelah path:

- Path tidak bisa naik keluar dengan `..`, dan tautan simbolik tidak bisa mengarah ke luar folder. Situs yang diretas dan menanam tautan ke `/etc` tidak bisa menipu panel agar menyentuh file sistem.
- File dan folder baru dimiliki pengguna situs web, jadi PHP situs itu bisa memakainya.
- Menyalin, memindahkan, mengompres, atau mengekstrak antara folder situs web dan folder lain mana pun ditolak. Sebagai gantinya, unduh file tersebut dan unggah ke tempat yang Anda butuhkan.
- Selama [file situs web dikunci](./website-protection#lock-a-website-s-files), Anda hanya bisa mengubah folder yang bisa ditulis serta folder `tmp` dan `logs`-nya. Di bagian lain folder situs web, pengelola file menolak dengan pesan bahwa file sedang dikunci. Di sana pengelola file juga tidak mengubah apa pun melalui tautan simbolik, karena pengguna situs web bisa menaruh tautan di folder yang bisa ditulis yang mengarah ke folder yang dikunci.

Folder-folder berikut tidak bisa dihapus, diganti namanya, atau diubah izinnya:

- `/`, `/bin`, `/boot`, `/dev`, `/etc`, `/home`, `/lib`, `/lib64`, `/opt`, `/proc`, `/root`, `/run`, `/sbin`, `/srv`, `/sys`, `/tmp`, `/usr`, `/var`;
- `/var/www`, `/var/lib`, `/var/log`, `/var/lib/nefo`, dan `/etc/nefo`;
- folder milik setiap situs web, seperti `/var/www/example.com` (file di dalamnya bisa diubah);
- folder tempat sampah, `/var/lib/panel-trash`, dan folder-folder yang memuatnya.

## Mengedit file {#edit-a-file}

1. Pilih nama file. File terbuka di editor.
2. Lakukan perubahan. Ctrl+S menyimpan, dan tombol Tab menyisipkan tab.
3. Pilih **Simpan**, lalu **Tutup**.

Editor membuka file teks hingga 2 MB. File biner dan file yang lebih besar ditolak: unduh saja file-file itu. FIFO dan file khusus lainnya juga ditolak, termasuk saat sebuah file ditukar dengan salah satunya ketika sedang dibuka. File yang disimpan mempertahankan izin dan pemiliknya. Jika Anda menutup editor dengan perubahan yang belum disimpan, panel bertanya terlebih dahulu.

Untuk membuat file, pilih **File baru**, masukkan nama di **Nama file baru**, lalu pilih **OK**. Untuk membuat folder, pilih **Folder baru**. File baru mendapat izin `0644` dan folder baru `0755`.

## Pratinjau gambar, video, dan audio {#preview-images-video-and-audio}

Pilih nama file gambar, video, atau audio, atau buka menunya dan pilih **Pratinjau**. Pratinjau terbuka di jendela dengan tombol **Unduh**.

| Jenis | Ekstensi | File terbesar |
|---|---|---|
| Gambar | `.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.avif`, `.bmp`, `.ico` | 20 MB |
| Gambar SVG | `.svg` | 2 MB |
| Video | `.mp4`, `.m4v`, `.webm`, `.ogv` | 4 GB |
| Audio | `.mp3`, `.m4a`, `.ogg`, `.oga`, `.opus`, `.wav`, `.flac` | 4 GB |

- Video dan audio diputar di browser, yang hanya mengambil bagian yang dibutuhkan, jadi Anda bisa melompat ke bagian mana pun dari file besar.
- File SVG bisa berisi skrip. Panel hanya menampilkannya sebagai gambar, seperti halaman web menampilkan gambar, sehingga tidak ada isinya yang berjalan. Jika dibuka sendiri, file diunduh, tidak pernah ditampilkan sebagai halaman panel. Untuk mengedit file SVG, buka menunya dan pilih **Edit**.
- Setiap ekstensi punya jenis konten tetap, dan panel memberi tahu browser agar tidak menebak jenis lain, jadi halaman web yang diganti namanya menjadi `.png` tidak pernah dijalankan.
- File PDF dan dokumen lain tidak dipratinjau: unduh saja.

## Mengunggah file {#upload-files}

1. Buka folder tujuan unggahan.
2. Pilih **Unggah** dan pilih satu atau beberapa file.
3. Jika sudah ada file dengan nama yang sama, panel bertanya sebelum menggantinya.

Bilah progres menampilkan unggahan. Satu unggahan bisa berukuran total hingga 4 GB. File yang diunggah mendapat izin `0644`. Di dalam folder situs web, file dimiliki pengguna situs web; di tempat lain, dimiliki root.

## Mengunduh file {#download-a-file}

Buka menu sebuah file dan pilih **Unduh**. Hanya file yang bisa diunduh, bukan FIFO atau file khusus lainnya. Untuk mengunduh folder, kompres dulu.

## Mengunduh dari URL {#download-from-a-url}

Server bisa mengambil file dari internet langsung ke sebuah folder, tanpa melewati komputer Anda.

1. Buka folder tujuan dan pilih **Unduh dari URL**.
2. Masukkan **Alamat file (URL)** dan pilih **Unduh**.
3. Sebuah log menampilkan progresnya. Anda bisa memilih **Sembunyikan (unduhan tetap berjalan)**.

Aturannya:

- Hanya alamat `http` dan `https`, dengan paling banyak 5 pengalihan.
- File hingga 2 GB.
- Panel tidak pernah mengunduh dari jaringan milik server sendiri: alamat loopback, privat, dan link-local (seperti `127.0.0.1`, `10.x.x.x`, dan `169.254.169.254`), serta alamat milik server sendiri, ditolak. Hal ini diperiksa lagi untuk setiap pengalihan.
- Nama file berasal dari server atau dari URL. File yang sudah ada tidak pernah diganti: panel menambahkan ` (1)`, ` (2)`, dan seterusnya.
- File dimiliki pemilik folder, dengan izin `0640`.

## Pencarian {#search}

1. Buka folder tempat pencarian.
2. Ketik di kotak pencarian (**Cari di folder ini**) dan tekan Enter.
3. Di dialog, sesuaikan **Nama mengandung**. Untuk mencari teks di dalam file, centang **Cari juga di dalam file** dan isi **Teks di dalam file**.
4. Pilih **Cari**.

Huruf besar dan kecil diperlakukan sama. Pilih sebuah hasil untuk membuka foldernya. File teks juga terbuka di editor.

Batasan mencegah satu pencarian membebani server:

| Batas | Nilai |
|---|---|
| Item yang diperiksa | 20.000 |
| Hasil | 200 |
| Waktu | 20 detik |
| Pencarian teks | Melewati file biner dan file di atas 2 MB |
| Panjang kueri | 200 karakter |

Tautan simbolik dicantumkan tetapi tidak pernah diikuti. Pencarian dari `/` melewati `/proc`, `/sys`, dan `/dev`. Jika batas tercapai, panel memberi tahu Anda: cari di folder yang lebih kecil atau gunakan kata yang lebih spesifik.

## Mengompres dan mengekstrak {#compress-and-extract}

### Mengompres {#compress}

1. Centang file dan folder yang akan dikemas.
2. Pilih **Kompres** di bilah pilihan.
3. Masukkan **Nama arsip (.zip atau .tar.gz)** dan pilih **OK**.

Arsip dibuat di folder saat ini. Tautan simbolik dan file khusus tidak disertakan.

### Mengekstrak {#extract}

1. Buka menu sebuah arsip dan pilih **Ekstrak**.
2. Kolom berisi folder saat ini. Ubah untuk mengekstrak ke tempat lain, lalu pilih **OK**.

Panel mengekstrak arsip `.zip`, `.tar.gz`, `.tgz`, dan `.tar`:

- File yang sudah ada dengan nama yang sama akan ditimpa.
- Tautan simbolik dan file khusus di arsip dilewati.
- Tidak ada yang ditulis melalui tautan simbolik: jika sebuah folder di path arsip ternyata tautan simbolik di server, ekstraksi berhenti dengan pesan, dan file yang dibawa arsip menggantikan tautan simbolik bernama sama alih-alih menulis ke tempat yang ditunjuknya. Di dalam folder situs web, folder tujuan juga tidak boleh berupa tautan simbolik.
- Di situs web yang [file-nya dikunci](./website-protection#lock-a-website-s-files), setiap file dan folder yang dibuat arsip harus berada di folder yang bisa ditulis.
- File mendapat izin `0644`, atau `0755` jika sebelumnya bisa dieksekusi. File dimiliki pengguna situs web di dalam folder situs web, dan dimiliki root di tempat lain.
- Arsip dengan isi lebih dari 20 GB atau lebih dari 500.000 file ditolak.

Kompresi dan ekstraksi berjalan sebagai tugas dengan log langsung, jadi tetap berlanjut jika Anda meninggalkan halaman.

## Menyalin dan memindahkan {#copy-and-move}

1. Centang item, lalu pilih **Salin** atau **Pindahkan** di bilah pilihan. Sebuah bilah menampilkan apa yang Anda pilih, dan tetap ada saat Anda membuka folder lain.
2. Buka folder tujuan dan pilih **Salin ke sini** atau **Pindahkan ke sini**. Tombol silang membatalkan.
3. Jika sudah ada item dengan nama yang sama, panel menanyakan apa yang harus dilakukan:
   - **Lewati**: yang sudah ada tetap seperti semula, dan item-item ini tidak disertakan;
   - **Ganti**: yang sudah ada dipindahkan ke tempat sampah, dan bisa dipulihkan;
   - **Simpan keduanya**: item baru mendapat nama yang belum dipakai, misalnya `name (1)`.

Menyalin dan memindahkan berjalan sebagai tugas dengan log langsung, jadi tetap berlanjut jika Anda meninggalkan halaman. Aturannya:

- Di dalam folder situs web, salinan menjadi milik pengguna situs web dan tetap memakai izin serta waktu ubahnya. Di luar folder situs web, salinan milik root juga mempertahankan pemiliknya.
- Tautan simbolik disalin sebagai tautan dan tidak pernah diikuti. Di dalam folder situs web, tautan hanya disalin jika menunjuk ke dalam folder itu. Tautan lain dilewati dan dicantumkan di log.
- Di dalam folder situs web, panel hanya menyalin apa yang bisa dibaca sendiri oleh pengguna situs web. File yang juga merupakan hard link ke file yang bukan milik situs web, seperti `/etc/shadow`, dilewati, begitu juga FIFO dan file khusus lainnya.
- Memindahkan di disk yang sama hanya mengganti nama item. Memindahkan ke disk lain menyalin item, lalu menghapus aslinya, dan hanya jika semuanya sudah tersalin.
- Menyalin atau memindahkan antara folder situs web dan folder lain mana pun, atau folder ke dalam dirinya sendiri, ditolak, begitu juga memindahkan folder milik situs web itu sendiri. Salinan yang butuh ruang lebih besar daripada ruang kosong di disk ditolak sebelum dimulai. Satu kali salin atau pindah menerima hingga 1.000 item terpilih.

## Mengganti nama atau memindahkan {#rename-or-move}

Buka menu sebuah item dan pilih **Ganti nama**, lalu masukkan nama baru dan pilih **OK**. Nama baru dibaca relatif terhadap folder saat ini, jadi path seperti `old/index.html` atau `../index.html` memindahkan item di dalam situs web yang sama atau bagian server yang sama.

## Ukuran folder {#folder-sizes}

Pilih **Ukuran folder** di bilah alat untuk mengukur folder saat ini dan setiap folder di dalamnya. Kolom **Ukuran** lalu menampilkan ukuran setiap folder, dan satu baris di atas tabel menampilkan totalnya, beserta jumlah file dan folder. Untuk mengukur satu folder, buka menunya dan pilih **Hitung ukuran**.

- Ukuran adalah ruang disk yang dipakai file, seperti yang dihitung `du`: file dengan beberapa hard link dihitung sekali.
- Tautan simbolik tidak pernah diikuti, dan penelusuran tetap di satu disk. Titik mount di dalam folder, seperti bind mount dan disk lain, tidak dihitung dan disebutkan di baris di atas tabel, jadi tidak ada yang dihitung dua kali. Dari `/`, penelusuran juga melewati `/proc`, `/sys`, `/dev`, dan `/run`.
- Pengukuran berjalan dengan prioritas CPU terendah dan prioritas disk rendah, satu folder sekali waktu, dan berhenti setelah 1.000.000 item atau 30 detik. Ukurannya lalu diawali `≥`.

Untuk melihat apa yang memakai ruang di seluruh server, gunakan [**Pemakaian disk**](./os#disk-usage) di halaman **Sistem**.

## Mengubah izin {#change-permissions}

Pilih izin sebuah item di kolom **Izin**, atau buka menunya dan pilih **Izin**. Masukkan nilai baru dalam oktal, misalnya `0644` untuk file atau `0755` untuk folder, lalu pilih **OK**.

Nilai bisa sampai `0777`. Bit setuid, setgid, dan sticky tidak bisa diatur di sini.

Kolom **Pemilik** menampilkan pemilik dan grup.

## Mengubah pemilik {#change-the-owner}

Di dalam folder situs web, item bisa dimiliki pengguna situs web atau root:

1. Centang item dan pilih **Pemilik** di bilah pilihan, atau buka menu satu item dan pilih **Pemilik**.
2. Pilih pengguna situs web atau **root**. Untuk folder, centang **Juga semua isi di dalam folder** agar isinya ikut diubah.
3. Pilih **Ubah pemilik**.

- Dengan pengguna situs web sebagai pemilik, PHP, aplikasi situs web, dan akun SFTP-nya bisa mengubah item. Folder yang ditulisi situs web, seperti uploads dan cache, memerlukan ini.
- Dengan **root** sebagai pemilik, grup situs web tetap, jadi situs web masih bisa membaca item jika izinnya membolehkan grup membaca, tetapi tidak bisa mengubahnya.
- Tautan simbolik hanya mengubah dirinya sendiri, tidak pernah yang ditunjuknya. File yang juga merupakan hard link ke file yang bukan milik situs web dibiarkan apa adanya, begitu juga FIFO dan file khusus lainnya.

Di luar folder situs web, pengelola file tidak mengubah pemilik. Gunakan [terminal](./system#terminal) untuk itu.

## Memperbaiki pemilik dan izin {#fix-ownership-and-permissions}

Setelah file diunggah sebagai root lewat SSH, atau plugin memasang `777` pada foldernya, file situs web bisa punya pemilik atau izin yang salah. Di folder mana pun dari situs web, pilih **Perbaiki izin** di bilah alat dan konfirmasi dengan **Perbaiki**. Semua isi folder situs web mendapat pemilik dan izin yang diberikan panel untuk situs web baru:

| Apa | Izin |
|---|---|
| Folder situs web, `public`, dan `logs` | `750` |
| `tmp` | `700` |
| Folder lain | `750` |
| File | `640`, atau `750` untuk program |
| `wp-config.php`, `.env`, dan file yang hanya bisa dibaca pengguna situs web | `600` |

- Pengguna situs web memiliki semuanya, agar PHP dan akun SFTP-nya bisa memperbarui situs web. Server web membaca file melalui grup situs web. Orang lain tidak bisa membacanya.
- Izin tulis untuk grup dan pihak lain dihapus, jadi uploads `777` menjadi `750`. File yang hanya bisa dibaca pemiliknya tetap pribadi, dan file tanpa izin tulis untuk pemiliknya tetap hanya-baca, seperti `settings.php` milik Drupal.
- Tautan simbolik tidak pernah diikuti: tautan hanya mengubah pemiliknya sendiri. File yang juga merupakan hard link ke file yang bukan milik situs web, FIFO, dan file khusus lainnya dibiarkan apa adanya dan dicantumkan di log.
- Jika [file situs web dikunci](./website-protection#lock-a-website-s-files), panel membuka kuncinya selama perubahan lalu menguncinya lagi.
- Aplikasi yang diinstal oleh versi awal panel menyimpan data container-nya di folder `data` situs web. Folder itu dibiarkan apa adanya.

Perubahan berjalan sebagai tugas dengan log langsung. Pada situs web besar, prosesnya bisa memakan beberapa menit.

## Menghapus file dan tempat sampah {#delete-files-and-the-trash}

1. Centang item-itemnya, atau buka menu salah satunya, lalu pilih **Hapus**.
2. Secara bawaan, item masuk ke tempat sampah: pilih **Pindahkan ke tempat sampah**.
3. Untuk melewati tempat sampah, centang **Hapus permanen (lewati tempat sampah)** dan pilih **Hapus permanen**.

::: danger
Item yang dihapus permanen, termasuk folder beserta seluruh isinya, tidak bisa dipulihkan.
:::

### Memulihkan dari tempat sampah {#restore-from-the-trash}

1. Buka folder situs web yang file-filenya ingin Anda kembalikan, atau folder mana pun di luar situs web untuk bagian server lainnya.
2. Pilih **Tempat sampah**.
3. Pilih **Pulihkan** di sebelah item.

Setiap situs web punya tempat sampah sendiri, dan bagian server lainnya berbagi satu tempat sampah. Item kembali ke path asalnya, dengan pemilik dan izinnya. Folder induk yang hilang akan dibuat. Jika sekarang ada hal lain di path itu, pemulihan ditolak: pindahkan dulu hal tersebut.

Di tempat sampah, Anda juga bisa memakai **Hapus** untuk menghapus satu item selamanya, atau memilih **Kosongkan tempat sampah**. Daftar ini menampilkan 1.000 item yang paling baru dihapus.

### Berapa lama item disimpan {#how-long-items-stay}

Item disimpan di tempat sampah selama **30 hari**. Panel memeriksa setiap jam dan menghapus item yang lebih lama secara permanen.

- Tempat sampah disimpan di `/var/lib/panel-trash/<domain>`, atau `/var/lib/panel-trash/_server` untuk bagian server lainnya. Hanya root yang bisa membacanya, jadi pengguna situs web tidak bisa menjangkau file-filenya yang sudah dihapus.
- Item di tempat sampah tetap memakan ruang disk. Hapus file yang sangat besar secara permanen.
- Item yang lebih besar dari 1 GB yang berada di disk berbeda dari tempat sampah tidak bisa dipindahkan ke sana. Hapus permanen saja.
- Menghapus situs web juga menghapus tempat sampahnya.
