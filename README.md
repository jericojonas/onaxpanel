<img src="logo.png" alt="Logo OnaxPanel" width="96">

# OnaxPanel

Bahasa: **Indonesia** | [English](README.en.md)

OnaxPanel adalah proyek panel hosting dan engine HTTP buatan sendiri untuk Ubuntu 24.04. Engine Go merutekan host virtual, menyajikan file statis, dan meneruskan file PHP ke PHP-FPM. Panel memiliki login administrator, sesi cookie aman, pembatasan percobaan login, penggantian kata sandi, dashboard live, kontrol layanan terbatas, dan integrasi DNS DigitalOcean opsional. MariaDB digunakan sebagai layanan database. OpenLiteSpeed/Nginx/Apache tidak digunakan.

> **Status proyek: alpha open source.** Kode dapat digunakan untuk pengujian dan staging, tetapi belum dianggap siap untuk hosting pelanggan produksi. Sebelum penggunaan produksi, lakukan security review independen, uji pemulihan, hardening OS, serta pengujian end-to-end di Ubuntu 24.04.

## Latar belakang

OnaxPanel berawal dari pengalaman saya mencoba berbagai panel hosting dan web server. Biaya lisensi atau langganan, batasan paket, dan pengaturan keamanan yang rumit atau terbatas membuat pengelolaan server terasa mahal dan tidak selalu mudah dikendalikan. Di beberapa solusi yang pernah saya gunakan, autentikasi dua faktor (2FA) untuk login panel juga tidak tersedia atau sulit diaktifkan.

Saya juga pernah mengalami situs atau server dikompromikan pada lingkungan yang menjalankan PHP, MySQL, dan WordPress. Pengalaman tersebut mendorong saya lebih memperhatikan risiko dari aplikasi dan plug-in yang rentan, konfigurasi yang lemah, serta isolasi antarsitus yang tidak memadai. Ini bukan berarti teknologi tersebut selalu tidak aman; keamanan bergantung pada pemeliharaan, konfigurasi, dan cara tiap komponen dijalankan.

## Masalah yang ingin diatasi

- Biaya lisensi panel dapat menjadi hambatan, sementara fitur dan kapasitas kadang bergantung pada tingkatan paket vendor.
- Kontrol keamanan penting bisa sulit ditemukan, diaktifkan, atau dipahami, termasuk 2FA untuk login panel.
- Fitur yang berlebihan dan isolasi yang lemah dapat memperbesar permukaan serangan atau dampak ketika sebuah situs dikompromikan.
- Antarmuka yang padat atau rumit dapat menyulitkan pengguna yang baru belajar mengelola hosting.

## Tujuan dan solusi yang diharapkan

OnaxPanel dikembangkan sebagai panel hosting open source yang dapat dipasang dan dikelola sendiri. Tujuannya adalah mengurangi biaya lisensi panel dan ketergantungan pada batas paket vendor, menyediakan kontrol keamanan yang lebih jelas, membatasi fitur yang tidak diperlukan, serta menghadirkan antarmuka yang bersih dan ramah bagi pemula.

Tujuan ini menjadi poros pengembangan: setiap fitur baru perlu dinilai dari manfaatnya bagi pengguna, kompleksitas dan permukaan serangan yang ditambahkan, serta beban operasional dan sumber daya. Fitur yang tidak mendukung tujuan tersebut dengan manfaat yang jelas sebaiknya tidak ditambahkan.

Beberapa prinsip desainnya:

- **Self-hosted dan open source:** kode panel menggunakan lisensi AGPL-3.0-only, sehingga tidak memerlukan langganan lisensi panel. Infrastruktur tetap memiliki biaya: VPS, domain, penyimpanan backup, dan layanan pihak ketiga mungkin berbayar.
- **Batas yang lebih transparan:** OnaxPanel berupaya mengurangi batasan berbasis lisensi vendor, bukan menghapus semua batas. Kapasitas tetap bergantung pada sumber daya server; kuota per situs sengaja diterapkan sebagai batas keamanan dan kestabilan.
- **Mengurangi risiko, bukan menjanjikan keamanan mutlak:** panel menyediakan 2FA TOTP yang dapat diaktifkan dan menerapkan pembatasan akses serta isolasi per situs. Langkah-langkah ini dirancang untuk memperkecil permukaan serangan dan dampak kompromi, tetapi tidak menghilangkan risiko.
- **Fokus dan mudah digunakan:** fitur diupayakan tetap relevan untuk pengelolaan hosting, dengan tampilan yang ringkas agar alur utama mudah dipahami.

OnaxPanel masih berstatus **alpha**. Keamanan operasional tetap memerlukan pembaruan rutin, konfigurasi server yang benar, backup yang sudah diuji pemulihannya, dan validasi di lingkungan Linux yang sesuai. Lihat [Batasan saat ini](#batasan-saat-ini) sebelum menggunakannya.

## Instalasi otomatis di server baru

Kebutuhan: VPS **Ubuntu 24.04 LTS** baru (x86_64/arm64), minimal 2 GB RAM dan 50 GB disk, akses root, dan kunci SSH sudah terpasang di `/root/.ssh/authorized_keys`.

Installer ini mengubah firewall, SSH, layanan sistem, dan penyimpanan host. Jangan jalankan pada server bersama atau container Docker biasa; gunakan VM atau server Ubuntu baru yang terisolasi. Cloudflare Tunnel tidak otomatis menggantikan kebutuhan akses admin, DNS, dan SSL pada konfigurasi bawaan.

Untuk instalasi rilis publik, cukup jalankan installer langsung dari repository GitHub:

```sh
curl -fsSL https://raw.githubusercontent.com/jericojonas/onaxpanel/main/install.sh -o install.sh
sudo -E bash install.sh --domain hosting.domainanda.com --email anda@domainanda.com
```

Tanpa opsi, installer menanyakan nilai yang dibutuhkan. Installer akan:

1. memasang paket (MariaDB, PHP 8.3-FPM, certbot, restic, WireGuard, UFW, fail2ban, Go), lalu meng-clone repo ke `/opt/nusapanel/src` dan mem-build `nusaweb` dan `nusapanel-agent`;
2. membuat akun `nusaweb`, grup `nusa-sftp`, penyimpanan website XFS dengan kuota (`--sites-gb`, bawaan hingga 64 GiB), layanan systemd, hook SSL, SFTP chroot, health check, dan konfigurasi PHP;
3. membuat `web.json`, kata sandi admin awal acak, dan sertifikat sementara;
4. menyiapkan WireGuard:
   - `--wg-mode server` (bawaan): server menjadi server WireGuard `10.88.0.1`, dan konfigurasi untuk admin `10.88.0.2` disimpan di `/root/nusapanel-admin-wireguard.conf` (juga ditampilkan sebagai QR);
   - `--wg-mode join`: server bergabung ke hub yang sudah ada (`--wg-address`, `--wg-peer-pubkey`, `--wg-endpoint`, `--wg-allowed-ips`, `--admin-ip`), seperti VPS pertama;
5. mengaktifkan UFW: 80/443 terbuka untuk publik, sedangkan panel dan SSH hanya untuk IP admin lewat WireGuard. SSH publik tetap terbuka sampai Anda menjalankan `lock-ssh`;
6. menerbitkan SSL Let's Encrypt untuk panel jika DNS domain sudah mengarah ke server;
7. menulis ringkasan (URL, password awal, langkah berikutnya) ke `/root/nusapanel-install.txt`.

Perintah lanjutan (dijalankan dari `/opt/nusapanel/src`):

| Perintah | Fungsi |
|---|---|
| `sudo bash install.sh ssl` | Terbitkan SSL panel setelah DNS mengarah ke server |
| `sudo NUSA_BACKUP_REPO=s3:https://sgp1.digitaloceanspaces.com/bucket/nusapanel bash install.sh backup` | Atur backup restic offsite (access key dan secret ditanyakan) |
| `sudo bash install.sh lock-ssh` | Tutup SSH publik; jalankan dari sesi SSH lewat WireGuard |
| `sudo bash install.sh update` | Ambil versi terbaru, build ulang, dan pasang ulang program/UI tanpa mengubah data |

Notifikasi Telegram opsional: set `NUSA_TELEGRAM_TOKEN` dan `NUSA_TELEGRAM_CHAT` saat instalasi. Jika memakai firewall cloud (misalnya DigitalOcean Cloud Firewall), buka 80/443 TCP, dan juga 51820 UDP pada mode WireGuard server.

## Pratinjau panel

Antarmuka meminta backend HTTPS; origin harus cocok dengan host dan port permintaan, termasuk saat memakai tunnel SSH pada port nonstandar. Buka `index.html` hanya untuk memeriksa layout, bukan untuk login:

```sh
python3 -m http.server 8000
```

Lalu buka `http://localhost:8000`.

Struktur menu panel (menu datar dengan halaman ubin sub-menu, mirip CyberPanel):

| Menu | Sub-menu |
| --- | --- |
| Dashboard | — |
| Websites | Daftar website, Buat website, Tangguhkan / aktifkan, Zona DNS, Manajer file, Kelola SSL |
| Database & SFTP | Daftar database, Buat database, Akun SFTP |
| Backup (pemilik) | Buat backup, Jadwal backup, Pulihkan backup, Snapshot & pemulihan |
| Pengguna & Paket | Profil & 2FA, Daftar/Buat pengguna, Daftar/Buat paket |
| Server (pemilik) | Status layanan, Proses (top), Versi PHP |
| Keamanan & SSL | Kelola SSL, SSL hostname panel, IP akses panel, Log audit |

Status PHP-FPM di dashboard memeriksa koneksi socket pool website terkelola yang tidak ditangguhkan dan socket lama jika dikonfigurasi. Status ini bukan pengujian eksekusi PHP; jika sebagian pool tidak terjangkau, dashboard menampilkan jumlah pool yang aktif. Tombol mulai ulang PHP-FPM umum tidak ditampilkan saat pool website terkelola digunakan karena tidak memulai ulang pool tersebut.

## Engine web Go

Jalankan tes:

```sh
go test ./...
node --test app.test.js
```

Contoh konfigurasi server ada di `deploy/web.json`. Server membaca daftar host, root website, socket PHP-FPM per website, pengaturan panel, serta konfigurasi TLS dari konfigurasi tersebut. Ganti semua contoh `panel.example.com` dan alamat jaringan dengan nilai milik instalasi Anda. Jika `php_fpm_socket` tidak diisi, file PHP akan ditolak dengan status 503; jangan gunakan satu pool bersama untuk beberapa website. `panel.admin_allowed_ips` wajib berisi CIDR yang dapat membuka seluruh host panel; tantangan ACME HTTP tetap dikecualikan agar pembaruan sertifikat berfungsi. Daftar ini adalah daftar dasar yang tidak dapat dihapus dari panel; IP tambahan dikelola owner di menu **Keamanan & SSL → IP akses panel** (wajib 2FA), disimpan di `/var/lib/nusapanel/admin-ips.json`, dan langsung berlaku tanpa restart. Perubahan yang akan memblokir IP owner sendiri ditolak. Rentang lebih luas dari /16 (IPv4) atau /48 (IPv6) ditolak. Unit systemd berjalan sebagai `nusaweb` tanpa keanggotaan grup `www-data`; direktori `/etc/nusapanel` dan `web.json` harus dapat diakses oleh grup `nusaweb` (mode `0750` dan `0640`). Kredensial disimpan sebagai hash bcrypt dalam file mode `0600` yang hanya dapat dibaca akun service `nusaweb`. Hook pembaruan Certbot dapat memakai `deploy/nusapanel-cert-deploy.sh` untuk menyalin sertifikat dan kunci dengan izin terbatas, lalu memulai ulang engine.

Opsi `confined_files: true` pada suatu website menggunakan `openat2` dan `/proc/self/fd` di Linux untuk menolak symlink dan mount di bawah root website. File dengan ekstensi PHP alternatif, `.inc`, atau ekstensi PHP yang diikuti akhiran lain seperti `.php.bak` juga ditolak; nama lain yang berisi kode sumber tetap harus dilindungi oleh pengelola. Direktori induk root website harus dilindungi agar tidak dapat diganti oleh pemilik konten. PHP dalam mode ini memerlukan `php_fpm_peer_uid` dan `php_fpm_root`, yaitu path absolut root website yang terlihat dari PHP-FPM. Pengelola wajib memastikan PHP-FPM benar-benar berjalan dalam isolasi per website: pemeriksaan file dan UID saja bukan isolasi kontainer. Website terkelola memakai mode ini secara otomatis (lihat bagian Hosting terkelola).

Pada Linux, `php_fpm_peer_uid` dapat diisi dengan UID host non-root yang diharapkan untuk peer socket PHP-FPM. Server memeriksa `SO_PEERCRED` sebelum mengirim data permintaan dan menolak peer yang UID-nya berbeda. Ini adalah pemeriksaan identitas socket, bukan pengganti isolasi PHP atau batas akses direktori.

Template Podman `deploy/nusapanel-php@.service` adalah prototipe lama dan **tidak dipakai**; website terkelola memakai `deploy/nusapanel-fpm@.service` (lihat bagian Hosting terkelola). Template menjalankan PHP-FPM dengan Podman rootless di akun OS terpisah, tanpa jaringan, tanpa kapabilitas, dengan root filesystem read-only, dan batas sumber daya pada unit systemd. Startup menjalankan `podman system migrate`, sehingga akun tersebut harus khusus untuk satu website dan tidak boleh dipakai untuk kontainer lain. Helper `deploy/nusapanel-php-prepare.sh` hanya menerima akun `nusa-s-...` yang terdaftar oleh root dan memeriksa kepemilikan direktori sebelum menyiapkan ACL socket. `deploy/nusapanel-php.Containerfile` membangun image dengan driver MySQL dari image PHP resmi yang dipin ke digest; file `/usr/local/share/nusapanel/sites/<akun>`, yang hanya boleh ditulis root, berisi ID image hasil build. Pembaruan keamanan image harus dibangun dan diuji secara berkala.

Persiapan PHP juga memerlukan `deploy/nusapanel-quota-check.sh` terpasang sebagai `/usr/local/libexec/nusapanel-quota-check`. Helper menolak startup kecuali UID situs unik dan filesystem XFS memiliki akuntansi dan penegakan kuota user, dengan hard limit ukuran dan inode nonzero untuk UID tersebut. Pengujian sementara menunjukkan pemilik direktori dapat mengubah project ID dan menghapus project inheritance; karena itu project quota saja tidak cukup sebagai batas keamanan. Kuota user dan inode diuji tetap berlaku setelah perubahan tersebut, sementara UID lain tetap dapat menulis. Di VPS, image XFS 64 GiB yang dialokasikan penuh berada di `/var/lib/nusapanel-sites.img` dan ter-mount di `/srv/nusapanel/sites/managed`; agent menerapkan kuota setiap website saat dibuat. `deploy/nusapanel-site-storage-setup.sh` membuat volume tersebut dan menolak konfigurasi yang sudah ada atau parsial. Setelah registrasi root dan direktori situs dibuat, `deploy/nusapanel-site-quota-set.sh <akun-situs>` menerapkan hard limit 512 MiB dan 50.000 inode berdasarkan UID situs. Backup harus mencakup file situs melalui mount ini serta metadata akun/registrasi. Kuota file ini tidak membatasi pemakaian disk MariaDB bersama.

Tes integrasi `sudo -A sh deploy/nusapanel-quota-check-test.sh` membutuhkan Linux, XFS, `xfs_quota`, `losetup`, satu loop device yang tersedia, serta akun `nobody`. Tes membuat filesystem XFS sementara dalam image sparse 512 MiB di `/var/tmp`, memeriksa penolakan filesystem read-only dan kuota hard ukuran/inode, lalu menghapus artefak sementara; tes tidak mengubah filesystem situs.

Persiapan situs statis manual (prototipe lama; gunakan menu Website untuk situs baru): pasang `deploy/nusapanel-site-prepare-static.sh` sebagai `/usr/local/libexec/nusapanel-site-prepare-static` (root:root, `0750`), lalu jalankan `sudo -A /usr/local/libexec/nusapanel-site-prepare-static nusa-s-contoh`. Helper membuat akun sistem tanpa login, direktori `public` kosong dengan ACL baca untuk `nusaweb`, registrasi statis, dan kuota UID. Jika salah satu langkah gagal, helper membatalkan perubahan yang berhasil dibuat; jika rollback tidak tuntas atau proses terputus paksa, periksa akun, registrasi, direktori, dan kuota sebelum mencoba lagi. Helper tidak menerbitkan hostname, mengubah konfigurasi web server, atau menjalankan PHP. Publikasi manual memerlukan entri `confined_files: true` tanpa socket PHP dan file yang dimiliki UID situs serta dapat dibaca `nusaweb`. Jangan memberikan akses login atau upload umum ke akun sistem tersebut.

Tes `sudo -A sh deploy/nusapanel-site-prepare-static-test.sh` dijalankan pada Linux yang sudah mempunyai struktur direktori OnaxPanel dan volume XFS terkelola. Tes menggunakan mount namespace privat, overlay sementara untuk akun sistem, dan filesystem XFS terpisah untuk memeriksa kuota, rollback setelah kegagalan, penolakan duplikat, serta penolakan PHP untuk registrasi statis.

Prototipe `deploy/nusapanel-database-create.sh` membuat database dan akun lokal untuk satu akun situs yang telah didaftarkan root. Akun MariaDB menggunakan plugin `unix_socket`, hanya memperoleh hak pada database tersebut, dan dibatasi delapan koneksi. Nama database dikodekan tanpa karakter wildcard SQL. Setelah berhasil, helper membuat penanda yang memungkinkan template PHP memasang socket MariaDB saja; jaringan kontainer tetap dinonaktifkan. Dua runtime PHP sementara telah diuji memakai mysqli dan PDO: akses database dan socket lintas situs ditolak. MariaDB tetap merupakan proses bersama, sehingga tes ini bukan jaminan isolasi menyeluruh atau perlindungan dari kehabisan sumber daya. Jika proses pembuatan gagal di tengah, objek MariaDB dapat tertinggal dan harus diperiksa oleh root sebelum mencoba lagi. Helper ini dipanggil oleh agent saat pemilik atau anggota tim menekan “Buat database”.

Fondasi penulisan file `internal/sitefiles` membatasi ukuran setiap file, menolak path tersembunyi, symlink, dan mount di bawah root, serta mengganti file secara atomik. Manajer file panel tidak memakai paket ini; operasi file website terkelola dijalankan agent sebagai UID situs (lihat Hosting terkelola).

Untuk beberapa hostname TLS, sertifikat tambahan dapat dicantumkan dalam `tls.additional_certificates` sebagai daftar objek `cert_file` dan `key_file` berisi path absolut. Engine memilih sertifikat berdasarkan SNI; sertifikat utama tetap dipakai sebagai fallback. Hook deploy sertifikat harus diperbarui setiap kali menambah hostname dan engine perlu dimulai ulang setelah pembaruan sertifikat.

Website uji `panel.example.test` menggunakan pool PHP-FPM `deploy/uji-hosting-pool.conf`, akun OS `nusa-uji`, dan database `nusa_uji_test` dengan autentikasi socket dan izin SELECT. File website dimiliki root dan tidak dapat diubah oleh akun PHP. Pool terpisah dan `open_basedir` bukan batas isolasi yang cukup untuk menjalankan kode pelanggan yang tidak dipercaya.

Perintah `nusaweb hash-password` membaca kata sandi dari stdin dan mencetak hash bcrypt. Jangan kirim kata sandi sebagai argumen command-line. Kata sandi awal yang dibuat saat provisioning tersedia hanya pada file private `/var/lib/nusapanel/initial-password`; panel menghapusnya otomatis setelah kata sandi administrator diganti.

Autentikasi dua faktor TOTP tersedia jika `panel.mfa_state_file` menunjuk file status yang dimiliki akun `nusaweb` dan hanya dapat dibaca/ditulis olehnya. Inisialisasi file baru menggunakan `deploy/mfa-initial.json` dengan mode `0600`; jangan pernah menimpa file status yang sudah ada saat deploy. File yang hilang atau tidak valid menyebabkan server gagal dimulai, bukan menonaktifkan 2FA secara diam-diam. Setelah mengganti kata sandi awal, administrator mengaktifkan autentikator dari Pengaturan dengan memindai QR yang dibuat lokal atau memasukkan kunci manual, lalu mengonfirmasi kodenya. Semua sesi keluar saat aktivasi; kode yang sudah digunakan tidak dapat dipakai kembali.

Perubahan kata sandi administrator diproses satu per satu: permintaan yang bersamaan tidak dapat menggunakan kata sandi lama setelah perubahan lain berhasil. Penggantian kata sandi membatalkan semua sesi yang ada.

Kontrol mulai ulang PHP-FPM/MariaDB dan permintaan pemeriksaan perpanjangan Certbot hanya tersedia jika `panel.service_management` diaktifkan, 2FA aktif, dan aturan polkit `deploy/50-nusapanel-service-control.rules` dipasang sebagai root pada `/etc/polkit-1/rules.d/`. Aturan ini hanya mengizinkan akun service `nusaweb` memulai ulang kedua unit tersebut atau menjalankan `certbot.service`. Tindakan dapat memutus layanan sementara dan dicatat di journal; akun `nusaweb` yang diretas juga dapat melakukan tindakan yang sama.

Menu SSL/TLS menampilkan tanggal sertifikat dari file yang dikonfigurasi dan dapat meminta Certbot memeriksa serta memperpanjang sertifikat yang jatuh tempo. Penerimaan permintaan bukan bukti perpanjangan berhasil: periksa hasil `certbot.service` dan `journalctl -u certbot.service`. Sertifikat baru untuk website terkelola diterbitkan dari menu Website/SSL.

Integrasi DNS DigitalOcean opsional diaktifkan dengan `panel.dns_credentials_dir` yang menunjuk direktori privat absolut, misalnya `/var/lib/nusapanel/dns-credentials`. Setelah masuk dengan 2FA, pemilik memasukkan token khusus dan kata sandi panel melalui menu **Websites → Zona DNS**. Token harus memiliki scope `domain:read`, `domain:create`, `domain:update`, dan `domain:delete`; gunakan masa berlaku terbatas dan jangan kirim token ke chat. Scope tersebut dapat memengaruhi **semua** zona pada akun DigitalOcean, termasuk menghapus zona jika token dicuri. Panel dapat menghapus zona (pemilik, 2FA, wajib mengetik ulang nama domain, tercatat di audit `dns.zone.delete`); zona yang memuat host panel ditolak. Token disimpan dengan mode `0600`, tidak ditampilkan kembali, dan dikecualikan dari backup; buat ulang jika VPS perlu dipulihkan.

Panel dapat membuat zona dan melihat semua record DigitalOcean, serta membuat, mengubah, dan menghapus record A, AAAA, CNAME, MX, dan TXT. Record NS, SOA, CAA, dan SRV hanya ditampilkan. Penambahan zona tidak mengubah nameserver registrar atau konfigurasi website, dan perubahan DNS bisa membutuhkan waktu propagasi. Domain yang tetap memakai Cloudflare atau penyedia DNS lain dikelola di penyedia tersebut, bukan otomatis melalui integrasi ini.

Jika perangkat autentikator hilang, pemilik yang sudah terverifikasi dapat menonaktifkan 2FA melalui SSH WireGuard sebagai root: hentikan `nusaweb`, pasang ulang `/etc/nusapanel/mfa-disabled.json` ke `/var/lib/nusapanel/mfa.json` dengan pemilik `nusaweb:nusaweb` dan mode `0600`, lalu mulai kembali `nusaweb` dan segera daftarkan autentikator baru. Tindakan ini menonaktifkan perlindungan 2FA sampai pendaftaran ulang berhasil.

## Hosting terkelola (v0.3)

Website baru dibuat dari menu **Websites → Buat website** oleh pemilik (2FA wajib). Panel tidak menjalankan perintah root sendiri; ia memanggil daemon `nusapanel-agent` (root) melalui socket `/run/nusapanel-agent/agent.sock` yang hanya dapat dibuka akun `nusaweb` (diperiksa dengan `SO_PEERCRED`). Agent menerima operasi tertentu saja dan mencatat setiap operasi di journal.

- **Provisioning:** setiap website mendapat akun Linux `nusa-s-…` tanpa login, home `/srv/nusapanel/sites/managed/<akun>` (`public`, `private`, `tmp`), ACL baca untuk `nusaweb`, kuota XFS 512 MiB/50.000 file, registrasi di `/etc/nusapanel/sites.json`, dan (jika PHP) pool `nusapanel-fpm@<akun>.service`. Langkah yang gagal dibatalkan (rollback). Engine memuat ulang website tanpa restart (`systemctl reload nusaweb`).
- **Isolasi PHP:** pool berjalan sebagai UID situs dengan `MemoryMax=512M`, `CPUQuota=100%`, `TasksMax=64`, hanya melihat folder situsnya sendiri, tidak dapat membuka localhost/jaringan privat/metadata cloud, dan fungsi `exec` dinonaktifkan. Koneksi PHP ke MariaDB memakai socket lokal.
- **File:** manajer file selalu terikat pada satu website: nama domain tampil besar di kepala panel, dan tombol **Ganti website** membuka pilihan kartu website (dibuka dari menu tanpa website terpilih → pilihan website tampil lebih dulu). Menu File menjalankan operasi sebagai UID situs (kuota ditegakkan kernel), menolak symlink dan path keluar folder. Tata letak seperti CyberPanel: toolbar (Unggah, File baru, Folder baru, Hapus, Salin, Pindah, Ganti nama, Edit, Kompres, Ekstrak, Unduh, Impor DB, Perbaiki izin), panel kiri berisi path saat ini dan pohon folder, tabel dengan pilihan banyak item, kolom izin, dan unggah seret-lepas. Upload hingga 256 MB; editor teks untuk file UTF-8 hingga 1 MB; salin dan kompres (.zip) dibatasi 20.000 file / 1 GB, melewati symlink, dan tidak pernah menimpa tujuan yang sudah ada. Agent memulihkan izin baca grup di `public` setiap menit karena klien SFTP dapat mengunggah file `0600`.
- **SFTP:** kunci SSH per website (`/etc/ssh/nusapanel-sftp/<akun>`), chroot ke home situs, tanpa shell/forwarding. Port 22 hanya terbuka lewat WireGuard.
- **Database:** satu database per website (`n` + hex nama akun), akun MariaDB `unix_socket` dengan hak terbatas pada database itu; impor/ekspor `.sql` lewat folder `private`. Kuota disk MariaDB tidak dibatasi per website.
- **SSL:** Let's Encrypt HTTP-01 melalui webroot `/var/lib/nusapanel-acme`; domain harus sudah mengarah ke VPS. Hook `deploy/nusapanel-cert-deploy.sh` menyalin sertifikat ke `/etc/nusapanel/tls/managed/<akun>` lalu memuat ulang engine saat perpanjangan otomatis.
- **Restore per website:** menu **Backup → Snapshot & pemulihan** (pemilik) memulihkan file `public`/`private` dan/atau dump database situs dari snapshot restic. Kondisi sebelum restore diarsipkan di `/var/backups/nusapanel/pre-restore` (30 hari). Snapshot sebelum v0.3 tidak memiliki dump per database.
- **Hapus website:** memerlukan ketik ulang domain; file dan database diarsipkan ke `/var/backups/nusapanel/deleted` (30 hari).
- **Akun tim:** pemilik membuat anggota di menu **Pengguna & Paket → Buat pengguna** (2FA pemilik wajib). Anggota wajib TOTP, hanya melihat website yang ditugaskan, dan tidak dapat membuka Zona DNS, Server, Backup, Akun tim, Paket, IP akses panel, Log audit, atau membuat/menghapus website. Semua tindakan tercatat di menu **Keamanan & SSL → Log audit** (`/var/lib/nusapanel/audit.log`). Anggota tim juga memerlukan peer WireGuard; IP-nya (atau IP keluar hub WireGuard bila lalu lintas diarahkan lewat hub) harus ada di daftar IP panel.

File deploy terkait: `deploy/nusapanel-agent.service`, `deploy/nusapanel-fpm@.service`, `deploy/sshd-nusapanel-sftp.conf` (ke `/etc/ssh/sshd_config.d/`), `deploy/nusapanel-tmpfiles.conf` (ke `/etc/tmpfiles.d/nusapanel.conf`), dan bagian `managed` pada `deploy/web.json`.

## Menu & fitur hosting (v0.6, tata letak mirip CyberPanel)

Menu samping datar, setiap menu membuka halaman berisi ubin sub-menu (seperti CyberPanel):

- **HOSTING**: Dashboard (IP server, uptime, jumlah website/database/pengguna/paket, tombol cepat) · **Websites** (daftar, buat, tangguhkan, Zona DNS, Manajer file, SSL) · **Database & SFTP** (daftar database, buat database, akun SFTP) · **Backup** (backup per website: backup sekarang, jadwal & pulihkan; backup VPS) — Backup hanya pemilik.
- **AKUN**: **Pengguna & Paket** (akun tim, paket, profil & 2FA).
- **ADMINISTRASI**: **Server** (status layanan, proses, versi PHP — pemilik) · **Keamanan & SSL** (IP akses panel, sertifikat, log audit).

Kartu server di sidebar menampilkan hostname, uptime, dan IP publik (klik untuk menyalin). Kotak pencarian (Ctrl/⌘ K) mencari menu, sub-menu, dan website; tombol ◐ mengganti mode gelap/terang. Tombol ☰ di topbar menciutkan sidebar menjadi deretan ikon (pilihan diingat browser). **Daftar website** berupa kartu seperti CyberPanel: nama domain dapat diklik untuk membuka detail, badge SSL (Aman / habis N hari lagi / kedaluwarsa / belum ada) dan status (Aktif / Ditangguhkan), info PHP, paket, akun, serta tombol Kelola, Manajer file, SSL, Tangguhkan/Aktifkan, Hapus (pemilik), dan Kunjungi. **Buat website** adalah halaman tersendiri berisi formulir saja; setelah dibuat, detail website langsung terbuka. **Tangguhkan / aktifkan** adalah halaman tersendiri: pilih website, lihat statusnya, lalu tekan tombol merah Tangguhkan atau hijau Aktifkan (dengan konfirmasi).

Halaman **Kelola** website memiliki tab:

| Tab | Isi | Siapa |
|---|---|---|
| Ringkasan | Pintasan ke semua fitur, tangguhkan/aktifkan website (HTTP 503, PHP dan cron dihentikan, data utuh) | Tangguhkan: pemilik |
| Domain | Alias dan subdomain (subdomain → `public/<folder>`) | Pemilik |
| Konfigurasi | Versi PHP dan paket (pemilik); redirect 301/302/307/308 dan *front controller* `/index.php` | Pemilik / anggota |
| Log | Log akses, error (≥500), PHP, cron & Git (200 baris terakhir) | Pemilik / anggota |
| Cron | Hingga 10 job (format cron 5 kolom, zona waktu server — UTC pada droplet bawaan), dijalankan agent per menit di sandbox UID situs | Pemilik / anggota |
| Git | Repositori HTTPS/SSH, *deploy key* per situs, tombol deploy (`git` di sandbox UID situs) | Pemilik / anggota |
| Backup | Backup lokal per situs (`/var/backups/nusapanel/sites/<akun>`), unduh, pulihkan, hapus, jadwal harian/mingguan pukul 03:15 waktu server (simpan 1–7) | Pulihkan/hapus/jadwal: pemilik |

- **Paket** (pemilik): batas disk, inode, memori PHP, worker, dan unggah per website. Paket `default` bawaan tidak dapat diubah; mengubah paket yang dipakai langsung menerapkan batas baru.
- **Server → Proses / Status layanan / Versi PHP** (pemilik): daftar proses (refresh 5 detik), start/stop/restart untuk layanan dalam daftar aman (nusaweb, agent, dan WireGuard hanya baca), dan jumlah website per versi PHP.
- **Versi PHP tambahan** opsional: `sudo NUSA_PHP_VERSIONS="8.2 8.4" bash install.sh update` memasang PHP dari PPA `ondrej/php` (pihak ketiga). Pool global `phpX.Y-fpm` dimatikan; setiap website tetap memakai pool terisolasinya sendiri.
- Cron dan Git berjalan sebagai unit `systemd-run` sementara dengan UID situs, hanya dapat menulis folder situs, tanpa akses localhost/jaringan privat.
- Log akses engine ditulis ke `/var/log/nusaweb/<akun>.access.log` dan `.error.log` (rotasi 20 MB).

## Backup VPS

Unit `deploy/nusapanel-backup.service` dan timer-nya menggunakan restic untuk menyimpan backup terenkripsi di DigitalOcean Spaces setiap hari. Backup mencakup file situs dan panel, konfigurasi layanan dan WireGuard, sertifikat, binary server, dump seluruh database MariaDB, metadata akun OS (`/etc/passwd`, `/etc/group`, `/etc/subuid`, `/etc/subgid`), `/etc/fstab`, serta helper dan registrasi situs jika tersedia. Metadata akun adalah bahan rekonstruksi, bukan file yang aman untuk ditimpa langsung pada mesin pemulihan; UID dan konfigurasi kuota harus dipulihkan secara terencana. Berkas kredensial Spaces dan kata sandi repository di `/etc/nusapanel/backup` tidak disertakan. Dump database adalah snapshot transaksional untuk tabel yang menggunakan engine transaksional. Jika konfigurasi sumber backup berubah, verifikasi status dan log `nusapanel-backup.service`; keberhasilan proses lama tidak membuktikan bahwa jalur metadata baru sudah tercakup.

Kredensial Spaces dan kata sandi repository harus disimpan terpisah dari backup dan dapat dipulihkan jika VPS hilang. Tanpa kata sandi repository, backup tidak dapat dibuka. Setelah backup berhasil, restic mempertahankan setidaknya satu snapshot terakhir serta 7 harian, 4 mingguan, dan 6 bulanan; snapshot lain dihapus. Pantau kapasitas dan biaya Spaces. Kunci Spaces yang memiliki izin hapus juga dapat menghapus backup jika VPS diretas.

Periksa status dengan `systemctl status nusapanel-backup.timer` dan `systemctl status nusapanel-backup.service`; jalankan backup manual dengan `systemctl start nusapanel-backup.service`. Menu Layanan juga dapat meminta backup manual jika kontrol layanan dan 2FA diaktifkan serta aturan polkit terbaru dipasang. Permintaan diterima bukan bukti backup berhasil; perbarui status layanan setelah selesai. Tombol tersebut menjalankan layanan dan kebijakan retensi yang sama dengan backup terjadwal; akun `nusaweb` yang diretas juga dapat memintanya. Keberhasilan backup tidak menggantikan pengujian restore database dan file secara berkala.

Kegagalan unit backup memicu `nusapanel-backup-alert.service`, yang mengirim pesan generik melalui Telegram. Simpan `TELEGRAM_BOT_TOKEN` dan `TELEGRAM_CHAT_ID` dalam `/etc/nusapanel/backup/telegram.env` yang hanya dapat dibaca root. Jika pengiriman gagal, status unit alert mencatat kesalahan; tidak ada kanal notifikasi cadangan.

Timer `nusapanel-health.timer` memeriksa layanan, situs HTTPS uji, sinkronisasi jam, pemakaian disk root (peringatan mulai 85%), sertifikat (21 hari sebelum kedaluwarsa), dan usia backup terakhir (lebih dari 48 jam) setiap 15 menit. Jika gagal, `nusapanel-health-alert.service` mengirim peringatan Telegram setiap pemeriksaan selama masalah berlanjut. Periksa rincian dengan `journalctl -u nusapanel-health.service`. Pemantauan yang berjalan di VPS tidak dapat memberi tahu jika VPS mati total atau tidak memiliki koneksi keluar.

Pada mesin pemulihan yang telah dipasang restic, tempatkan kredensial Spaces dan kata sandi repository di direktori khusus root seperti pada VPS. Untuk memulihkan ke direktori terpisah tanpa menimpa sistem yang berjalan, gunakan:

```sh
systemd-run --wait --pipe --collect \
  -p EnvironmentFile=/etc/nusapanel/backup/spaces.env \
  -p Environment=RESTIC_REPOSITORY=s3:https://sgp1.digitaloceanspaces.com/nusapanel-backup-633388766/nusapanel \
  -p Environment=RESTIC_PASSWORD_FILE=/etc/nusapanel/backup/repository-password \
  /usr/bin/restic restore latest --target /root/nusapanel-restore
```

Dump `var/lib/nusapanel-backup/databases.sql` memuat seluruh database, termasuk akun database. Uji pemulihannya pada instance MariaDB terisolasi, bukan dengan mengimpornya langsung ke database produksi. Backup bukan image VPS lengkap: paket OS dan akun/grup sistem perlu disiapkan kembali.

Untuk menguji impor satu database, pasang `deploy/nusapanel-restore-test.sh` dan `deploy/nusapanel-restore-test-worker.sh` dalam direktori yang sama dengan pemilik root dan mode `0755`, misalnya di `/usr/local/libexec`. Pulihkan dump ke file absolut milik root dengan mode `0600` di direktori privat seperti `/root`, lalu jalankan `sudo -A /usr/local/libexec/nusapanel-restore-test.sh /root/databases.sql nama_database`. Semua direktori induk dump dan worker harus dimiliki root dan tidak dapat ditulis pengguna lain. Tes menggunakan MariaDB sementara tanpa jaringan dengan direktori data dan socket sendiri, dan memeriksa bahwa database hasil impor memiliki setidaknya satu tabel. Batas tes adalah 384 MiB memori, 50% satu CPU, dan 180 detik; database besar mungkin memerlukan lingkungan pengujian terpisah. Jika gagal, periksa journal unit yang dicetak oleh `systemd-run`. Tes ini tidak membuktikan pemulihan penuh akun sistem, seluruh database, aplikasi, atau konsistensi seluruh isi backup.

Tes integrasi helper tersebut dapat dijalankan pada VPS Linux dengan `sudo -A sh deploy/nusapanel-restore-test-integration.sh`; tes menggunakan database dan dump sementara, bukan MariaDB produksi.

## Batasan saat ini

- Panel dan SFTP hanya dapat diakses dari WireGuard; menambah anggota tim di perangkat lain membutuhkan peer WireGuard baru.
- Restart `nusaweb` mengeluarkan semua sesi panel (reload untuk website/sertifikat tidak).
- MariaDB adalah proses bersama tanpa kuota disk per website.
- Isolasi memakai akun Linux + sandbox systemd, bukan VM/kontainer penuh. Tetap perbarui WordPress/plugin dan paket OS secara rutin.

## Lisensi

Copyright (c) 2026 OnaxPanel contributors.

OnaxPanel dilisensikan di bawah GNU Affero General Public License versi 3 saja (AGPL-3.0-only). Lihat [LICENSE](LICENSE). Versi sebelumnya yang diterbitkan di bawah lisensi MIT atau GPL-3.0-only tetap tersedia berdasarkan ketentuan lisensi masing-masing.

Untuk berkontribusi, ikuti [CONTRIBUTING.md](CONTRIBUTING.md). Untuk melaporkan kerentanan, ikuti [SECURITY.md](SECURITY.md).
