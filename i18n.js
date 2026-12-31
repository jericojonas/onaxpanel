'use strict';

// Interface language toggle. Source text in the markup and scripts is Indonesian;
// in English mode every text node and UI attribute is translated through the
// dictionary below, including content rendered later by the other scripts.
(function () {
  const STORAGE_KEY = 'nusa-lang';
  let saved = null;
  try { saved = localStorage.getItem(STORAGE_KEY); } catch (_) { /* storage blocked */ }
  const lang = saved === 'id' ? 'id' : 'en';
  window.NUSA_LANG = lang;
  window.NUSA_LOCALE = lang === 'en' ? 'en-GB' : 'id-ID';
  document.documentElement.lang = lang;

  window.setNusaLang = (next) => {
    try { localStorage.setItem(STORAGE_KEY, next === 'id' ? 'id' : 'en'); } catch (_) { /* ignore */ }
    window.location.reload();
  };

  function bindToggles() {
    document.querySelectorAll('[data-lang-set]').forEach((button) => {
      const active = button.dataset.langSet === lang;
      button.classList.toggle('active', active);
      button.setAttribute('aria-pressed', String(active));
      button.addEventListener('click', () => { if (!active) window.setNusaLang(button.dataset.langSet); });
    });
  }

  if (lang === 'id') {
    window.t = (text) => text;
    bindToggles();
    return;
  }

  const EXACT = {
    // Navigation, hubs and headings
    'HOSTING': 'HOSTING', 'AKUN': 'ACCOUNT', 'ADMINISTRASI': 'ADMINISTRATION',
    'Dashboard': 'Dashboard', 'Websites': 'Websites', 'Website': 'Website', 'Backup': 'Backup',
    'Database & SFTP': 'Databases & SFTP', 'DATABASE & SFTP': 'DATABASES & SFTP',
    'Pengguna & Paket': 'Users & Packages', 'Server': 'Server', 'Keamanan & SSL': 'Security & SSL',
    'HOSTING CONTROL': 'HOSTING CONTROL', 'Keluar': 'Log out', 'VPS TERHUBUNG': 'VPS CONNECTED',
    'Panel terhubung.': 'Panel connected.',
    'Data dan aksi dijalankan langsung di VPS. Setiap perubahan tercatat di log audit.': 'Data and actions run directly on the VPS. Every change is recorded in the audit log.',
    'Ciutkan sidebar': 'Collapse sidebar', 'Tampilkan sidebar': 'Show sidebar', 'Ciutkan / tampilkan sidebar': 'Collapse / show sidebar',
    'Cari menu atau website': 'Search menus or websites', 'Cari menu atau website… Ctrl K': 'Search menus or websites…  Ctrl K',
    'Ganti mode gelap/terang': 'Toggle dark/light mode', 'Mode gelap/terang': 'Dark/light mode',
    'Menu utama': 'Main menu', 'Navigasi utama': 'Main navigation', 'OnaxPanel beranda': 'OnaxPanel home',
    'Salin IP server': 'Copy server IP', 'Tidak ada hasil.': 'No results.', 'Tutup': 'Close',
    'Selamat datang, Administrator': 'Welcome, Administrator',
    'Ringkasan aktual server dan layanan hosting Anda.': 'Live overview of your server and hosting services.',
    'Buat website': 'Create website', '+ Buat website': '+ Create website', 'Lihat website': 'View websites',
    'Total website': 'Total websites', 'Dibaca dari konfigurasi server': 'Read from server configuration',
    'Penggunaan CPU': 'CPU usage', 'Penggunaan CPU saat ini': 'Current CPU usage',
    'Penggunaan memori': 'Memory usage', 'Penyimpanan': 'Storage',
    'Kelola website pada server Anda': 'Manage websites on your server', 'Lihat semua': 'View all',
    'Status server': 'Server status', 'Komponen utama': 'Core components', 'ONLINE': 'ONLINE',
    'OnaxPanel Engine (Go)': 'OnaxPanel Engine (Go)', 'Kelola layanan': 'Manage services',
    'Aktivitas terbaru': 'Recent activity', 'Peristiwa pada panel': 'Panel events', '7 hari terakhir': 'Last 7 days',
    'Riwayat tindakan': 'Action history',
    '1 website': '1 website', '1 website terdaftar pada server': '1 website registered on the server',
    'Kosongkan centang untuk website HTML biasa.': 'Leave unchecked for a plain HTML website.',
    'Paket menentukan kuota disk, memori PHP, worker, dan batas unggah.': 'The package sets the disk quota, PHP memory, workers and upload limit.',
    'contoh.com': 'example.com', 'www.contoh.com': 'www.example.com',
    'Pilih paket': 'Choose a package', 'Pilih versi PHP': 'Choose a PHP version',
    'Setiap perubahan di panel tercatat di log audit.': 'Every change in the panel is recorded in the audit log.',
    'Buka log audit →': 'Open audit log →',
    'Semua tindakan pengguna dicatat. Buka Keamanan & SSL → Log audit untuk melihat riwayat.': 'All user actions are recorded. Open Security & SSL → Audit log to view the history.',
    'Pengguna tim': 'Team users', 'Paket': 'Packages',
    'Menunggu data VPS': 'Waiting for VPS data', 'Memuat data VPS…': 'Loading VPS data…', 'Memuat…': 'Loading…',
    'Buat, kelola, dan tangguhkan website beserta domain, file, dan SSL-nya.': 'Create, manage and suspend websites along with their domains, files and SSL.',
    'KELOLA WEBSITE': 'MANAGE WEBSITES', 'DOMAIN, FILE & SSL': 'DOMAINS, FILES & SSL',
    'Daftar website': 'List websites', 'Kelola, kunjungi, hapus': 'Manage, visit, delete',
    'Domain, PHP, paket': 'Domain, PHP, package', 'Tangguhkan / aktifkan': 'Suspend / activate',
    'Matikan sementara website': 'Temporarily disable a website', 'Zona DNS': 'DNS zones', 'Record DigitalOcean': 'DigitalOcean records',
    'Manajer file': 'File manager', 'Unggah, ekstrak, ubah': 'Upload, extract, edit', 'Kelola SSL': 'Manage SSL',
    "Let's Encrypt": "Let's Encrypt",
    'Database MariaDB dan akses SFTP tiap website.': 'MariaDB databases and SFTP access for each website.',
    'DATABASE': 'DATABASES', 'Daftar database': 'List databases', 'Ekspor dan impor': 'Export and import',
    'Buat database': 'Create database', 'Satu per website': 'One per website',
    'Akses SFTP': 'SFTP access', 'Pengguna dan kunci SSH': 'Users and SSH keys',
    'Backup per website (buat, jadwal, pulihkan) dan snapshot server.': 'Per-website backups (create, schedule, restore) and server snapshots.',
    'BACKUP WEBSITE': 'WEBSITE BACKUPS', 'BACKUP SERVER': 'SERVER BACKUPS', 'Backup website': 'Website backups',
    'Buat backup': 'Create backup', 'Jadwal backup': 'Backup schedule', 'Harian / mingguan': 'Daily / weekly',
    'Pulihkan backup': 'Restore backup', 'Dari tab Backup website': 'From the website Backup tab',
    'Backup terenkripsi': 'Encrypted backup', 'Restic terenkripsi': 'Encrypted restic', 'Snapshot & pemulihan': 'Snapshots & restore',
    'Profil Anda, akun tim, dan paket hosting.': 'Your profile, team accounts and hosting packages.',
    'PROFIL': 'PROFILE', 'Profil & 2FA': 'Profile & 2FA', 'Kata sandi, autentikator': 'Password, authenticator',
    'Daftar pengguna': 'List users', 'Ubah akses, nonaktifkan': 'Change access, disable',
    'Buat pengguna': 'Create user', 'Akun tim + TOTP': 'Team account + TOTP', 'PAKET': 'PACKAGES',
    'Daftar paket': 'List packages', 'Ubah dan hapus': 'Edit and delete', 'Buat paket': 'Create package',
    'Kuota dan batas PHP': 'Quotas and PHP limits',
    'Layanan, proses, dan versi PHP di VPS.': 'Services, processes and PHP versions on the VPS.',
    'SERVER': 'SERVER', 'Informasi server': 'Server information', 'Ubuntu 24.04 · SGP': 'Ubuntu 24.04 · SGP',
    'Status layanan': 'Service status', 'Mulai, hentikan, restart': 'Start, stop, restart',
    'Proses (top)': 'Processes (top)', 'CPU dan memori': 'CPU and memory', 'Versi PHP': 'PHP versions',
    'Terpasang dan dipakai': 'Installed and in use',
    'Sertifikat SSL, IP akses panel, dan log audit.': 'SSL certificates, panel access IPs and the audit log.',
    'KEAMANAN': 'SECURITY', 'SSL / TLS': 'SSL / TLS', 'Sertifikat website': 'Website certificates',
    'IP akses panel': 'Panel access IPs', 'Whitelist IP': 'IP whitelist', 'Log audit': 'Audit log',
    '200 tindakan terakhir': 'Last 200 actions',

    // Login
    'AKSES ADMINISTRATOR': 'ADMINISTRATOR ACCESS', 'Language': 'Language',
    'Masuk ke OnaxPanel': 'Sign in to OnaxPanel', 'Gunakan akun administrator VPS Anda.': 'Use your VPS administrator account.',
    'Nama pengguna': 'Username', 'Kata sandi': 'Password', 'Kode autentikator': 'Authenticator code',
    'Kode enam digit': 'Six-digit code', 'Isi hanya jika autentikasi dua faktor sudah aktif.': 'Fill in only if two-factor authentication is enabled.',
    'Masuk dengan HTTPS': 'Sign in with HTTPS', 'Sesi aman · HTTPS wajib': 'Secure session · HTTPS required',
    'Sesi berakhir. Silakan masuk kembali.': 'Session expired. Please sign in again.', 'Anda sudah keluar.': 'You have signed out.',
    'Panel tidak dapat terhubung ke VPS. Pastikan Anda membuka alamat HTTPS panel.': 'The panel cannot reach the VPS. Make sure you opened the panel HTTPS address.',
    'Permintaan ke VPS gagal.': 'The request to the VPS failed.', 'Balasan dari VPS tidak valid.': 'Invalid response from the VPS.',

    // Website list, cards, create, suspend
    'Cari domain…': 'Search domains…', 'Cari website': 'Search websites', 'Cari website...': 'Search websites...',
    'Website sistem': 'System websites',
    'Panel dan website yang diatur langsung di konfigurasi server (bukan dari menu ini).': 'Panel and websites configured directly in the server configuration (not from this menu).',
    'NAMA WEBSITE': 'WEBSITE NAME', 'STATUS': 'STATUS', 'Kelola': 'Manage', 'Hapus': 'Delete', 'Aman': 'Secure',
    'Aktif': 'Active', '● Aktif': '● Active', 'Ditangguhkan': 'Suspended', 'Belum ada SSL': 'No SSL yet',
    'SSL kedaluwarsa': 'SSL expired', 'HTML statis': 'Static HTML',
    'Belum ada website terkelola.': 'No managed websites yet.', 'Belum ada website.': 'No websites yet.',
    'Belum ada website. Klik': 'No websites yet. Click', 'untuk memulai.': 'to get started.',
    'Belum ada website yang dapat Anda kelola.': 'There are no websites you can manage yet.',
    'Belum ada website yang ditugaskan kepada Anda.': 'No websites have been assigned to you yet.',
    'Belum ada website yang terdaftar pada VPS ini.': 'No websites are registered on this VPS yet.',
    'Tidak ada website yang cocok dengan pencarian.': 'No websites match your search.',
    'Buat website terlebih dahulu.': 'Create a website first.',
    'Website baru mendapat akun Linux, folder public/private, dan pool PHP sendiri.': 'A new website gets its own Linux account, public/private folders and PHP pool.',
    'Website memakai PHP (WordPress, Laravel, dll.)': 'Website uses PHP (WordPress, Laravel, etc.)',
    'Kosongkan centang untuk website HTML biasa. Paket menentukan kuota disk, memori PHP, worker, dan batas unggah.': 'Leave unchecked for a plain HTML website. The package sets the disk quota, PHP memory, workers and upload limit.',
    'Tangguhkan / aktifkan website': 'Suspend / activate website',
    'Matikan sementara sebuah website tanpa menghapus file atau database-nya.': 'Temporarily disable a website without deleting its files or database.',
    'Pilih website': 'Select website', '— Pilih website —': '— Select website —',
    'Tangguhkan website': 'Suspend website', 'Aktifkan website': 'Activate website', 'Aktifkan kembali website': 'Reactivate website',
    'Apa yang terjadi saat ditangguhkan?': 'What happens when suspended?',
    'Pengunjung melihat halaman “Website sedang ditangguhkan”, PHP dan cron website itu dihentikan. File, database, SSL, dan pengaturan tetap tersimpan. Aktifkan kembali kapan saja.': 'Visitors see a “Website suspended” page, and the website’s PHP and cron are stopped. Files, database, SSL and settings are kept. Reactivate any time.',
    'Website ini aktif dan dapat diakses pengunjung. Klik Tangguhkan untuk mematikannya sementara.': 'This website is active and reachable by visitors. Click Suspend to disable it temporarily.',
    'Website ini sedang ditangguhkan: pengunjung melihat halaman pemberitahuan, PHP dan cron berhenti. Klik Aktifkan untuk menyalakannya kembali.': 'This website is suspended: visitors see a notice page and PHP and cron are stopped. Click Activate to turn it back on.',
    'Website yang ditangguhkan menampilkan halaman “ditangguhkan” (HTTP 503), PHP dan cron dihentikan. File dan database tetap utuh.': 'A suspended website shows a “suspended” page (HTTP 503) and PHP and cron are stopped. Files and database stay intact.',
    'Website dihapus dan diarsipkan.': 'Website deleted and archived.',

    // Website detail
    '← Semua website': '← All websites', 'WEBSITE': 'WEBSITE', 'Buka File': 'Open Files', 'Detail website': 'Website details',
    'Ringkasan': 'Overview', 'Domain': 'Domain', 'Konfigurasi': 'Configuration', 'Rewrite': 'Rewrite', 'SSL': 'SSL',
    'Database': 'Database', 'SFTP': 'SFTP', 'Log': 'Logs', 'Cron': 'Cron', 'Git': 'Git',
    'Ringkasan website': 'Website overview', 'Status': 'Status', 'Akun Linux / SFTP': 'Linux / SFTP account',
    'Dibuat': 'Created', 'Alamat': 'Address', 'Disk': 'Disk', 'File': 'Files', 'PHP': 'PHP', 'Berjalan': 'Running',
    'Tidak dipakai': 'Not used', 'Tidak aktif': 'Inactive', 'Belum ada': 'None yet', 'Kunci aktif': 'Key active',
    'Belum ada kunci': 'No key yet', 'Akses, error, PHP, cron': 'Access, error, PHP, cron', 'Belum terhubung': 'Not connected',
    'Manual': 'Manual', 'Harian': 'Daily', 'Mingguan': 'Weekly', 'public/ dan private/': 'public/ and private/',
    'Domain tambahan (alias)': 'Additional domains (aliases)', 'Domain tambahan': 'Additional domains',
    'Alias menampilkan isi yang sama dengan domain utama, mis.': 'Aliases serve the same content as the main domain, e.g.',
    'Alias, pisahkan dengan spasi': 'Aliases, separated by spaces', 'Subdomain': 'Subdomains',
    'Subdomain menyajikan subfolder di dalam': 'A subdomain serves a subfolder inside', ', mis.': ', e.g.',
    '. Folder dibuat otomatis.': '. The folder is created automatically.',
    'SUBDOMAIN': 'SUBDOMAIN', 'FOLDER DI public/': 'FOLDER IN public/', '+ Tambah': '+ Add',
    'Arahkan DNS domain/subdomain ke IP VPS, lalu terbitkan ulang SSL agar sertifikat mencakup nama baru.': 'Point the domain/subdomain DNS to the VPS IP, then reissue SSL so the certificate covers the new names.',
    'Simpan domain': 'Save domains', 'Belum ada subdomain.': 'No subdomains yet.',
    'Domain disimpan. Terbitkan ulang SSL untuk nama baru.': 'Domains saved. Reissue SSL for the new names.',
    'Versi PHP & paket': 'PHP version & package', 'Terapkan versi PHP': 'Apply PHP version', 'Terapkan paket': 'Apply package',
    'Rewrite & redirect': 'Rewrite & redirect',
    'Aturan rewrite website ini: front controller untuk aplikasi PHP dan pengalihan URL (301/302/307/308).': 'Rewrite rules for this website: a front controller for PHP applications and URL redirects (301/302/307/308).',
    'Front controller: URL yang tidak ada diteruskan ke': 'Front controller: URLs that do not exist are passed to',
    '(WordPress permalink, Laravel, dll.)': '(WordPress permalinks, Laravel, etc.)',
    'DARI PATH': 'FROM PATH', 'KE URL / PATH': 'TO URL / PATH', 'KODE': 'CODE', 'AWALAN': 'PREFIX', 'awalan': 'prefix',
    '301 permanen': '301 permanent', '302 sementara': '302 temporary',
    '“Awalan” mengalihkan semua path di bawahnya dan menambahkan sisa path ke tujuan.': '“Prefix” redirects every path below it and appends the remaining path to the target.',
    'Simpan aturan': 'Save rules', 'Belum ada aturan redirect.': 'No redirect rules yet.', 'Aturan redirect disimpan.': 'Redirect rules saved.',
    '/baru atau https://…': '/new or https://…', '/lama': '/old',
    'Log website': 'Website logs', '200 baris terakhir.': 'Last 200 lines.', 'Akses': 'Access', 'Error server': 'Server errors',
    'Error PHP': 'PHP errors', 'Cron & Git': 'Cron & Git', 'Muat': 'Load', 'Pilih jenis log lalu klik Muat.': 'Choose a log type, then click Load.',
    'Log kosong.': 'Log is empty.',
    'Cron job': 'Cron jobs',
    'Dijalankan sebagai akun website di sandbox terisolasi (maks 10 job, waktu server — UTC). Contoh perintah:': 'Runs as the website account in an isolated sandbox (max 10 jobs, server time — UTC). Example commands:',
    'atau': 'or', 'JADWAL': 'SCHEDULE', 'PERINTAH': 'COMMAND', 'Simpan cron': 'Save cron', 'Belum ada cron job.': 'No cron jobs yet.',
    'Format: menit jam tanggal bulan hari-minggu, atau @hourly / @daily / @weekly / @monthly. Keluaran tercatat di tab Log → Cron.': 'Format: minute hour day month weekday, or @hourly / @daily / @weekly / @monthly. Output is logged in the Logs → Cron tab.',
    'Cron disimpan.': 'Cron saved.',
    'Deploy dari Git': 'Deploy from Git', 'Repositori': 'Repository', 'Branch': 'Branch', 'Folder tujuan': 'Target folder',
    '(opsional)': '(optional)',
    'Isi folder tujuan ditimpa dengan isi branch (file yang tidak dilacak Git tetap ada). Folder': 'The target folder is overwritten with the branch contents (files not tracked by Git remain). The',
    'tidak disajikan ke web.': 'folder is not served to the web.',
    'Repositori privat lewat SSH: tambahkan deploy key (read-only) di pengaturan repositori GitHub/GitLab.': 'Private repository over SSH: add the deploy key (read-only) in the GitHub/GitLab repository settings.',
    'Tampilkan deploy key': 'Show deploy key', 'Deploy sekarang': 'Deploy now', 'Lepas repositori': 'Detach repository',
    'Menarik isi repositori…': 'Pulling repository contents…', 'Deploy selesai.': 'Deploy finished.',
    'Deploy gagal — lihat pesan kesalahan di atas.': 'Deploy failed — see the error message above.',
    'Repositori dilepas.': 'Repository detached.', 'Repositori disimpan. Klik “Deploy sekarang” untuk menarik isinya.': 'Repository saved. Click “Deploy now” to pull its contents.',
    'Isi alamat repositori, atau gunakan “Lepas repositori”.': 'Enter the repository address, or use “Detach repository”.',
    'Lepas repositori dari website ini? File yang sudah ada tidak dihapus.': 'Detach the repository from this website? Existing files are not deleted.',
    'Hapus website': 'Delete website', 'Hapus website ini': 'Delete this website',
    'File dan database diarsipkan ke /var/backups/nusapanel/deleted selama 30 hari sebelum dihapus permanen.': 'Files and database are archived to /var/backups/nusapanel/deleted for 30 days before permanent deletion.',
    'Kunjungi': 'Visit',

    // SSL
    'Sertifikat SSL (HTTPS)': 'SSL certificate (HTTPS)', 'Terbitkan SSL': 'Issue SSL', 'Terbitkan / perbarui': 'Issue / renew',
    'Alihkan pengunjung HTTP ke HTTPS': 'Redirect HTTP visitors to HTTPS', 'Uji coba saja, tanpa menerbitkan': 'Dry run only, do not issue',
    'Pastikan DNS domain sudah mengarah ke IP VPS, lalu klik Terbitkan. Sertifikat diperpanjang otomatis.': 'Make sure the domain DNS points to the VPS IP, then click Issue. The certificate renews automatically.',
    'Diterbitkan lewat Let\'s Encrypt (HTTP-01) dan diperpanjang otomatis oleh certbot.timer.': 'Issued via Let\'s Encrypt (HTTP-01) and renewed automatically by certbot.timer.',
    'Sertifikat website terkelola': 'Managed website certificates', 'BERLAKU HINGGA': 'VALID UNTIL', 'KEDALUWARSA': 'EXPIRES',
    'Sertifikat server': 'Server certificates', 'Sertifikat yang dikonfigurasi pada server.': 'Certificates configured on the server.',
    'Tanggal dibaca dari file sertifikat server.': 'Dates are read from the server certificate files.',
    'SSL (HTTPS)': 'SSL (HTTPS)', 'SSL website': 'Website SSL', 'STATUS SSL': 'SSL STATUS',
    'Gembok HTTPS untuk website Anda. Gratis dari Let\'s Encrypt dan diperpanjang otomatis.': 'The HTTPS padlock for your websites. Free from Let\'s Encrypt and renewed automatically.',
    'Jika status masih “Belum ada”, klik “Pasang SSL” pada website tersebut.': 'If the status still says “None yet”, click “Install SSL” for that website.',
    'Pengaturan lanjutan (admin)': 'Advanced settings (admin)',
    'Sertifikat server dan perpanjangan manual. Biasanya tidak perlu diubah.': 'Server certificates and manual renewal. Usually nothing to change here.',
    'Berlaku': 'Valid', 'Kedaluwarsa': 'Expired', 'Perpanjangan manual': 'Manual renewal', 'Pasang SSL': 'Install SSL', 'Perbarui SSL': 'Renew SSL',
    'SSL sudah diperpanjang otomatis. Gunakan tombol ini hanya jika ingin memeriksa sekarang.': 'SSL already renews automatically. Use this button only if you want to check right now.',
    'HTTPS otomatis aktif': 'Automatic HTTPS on', 'DOMAIN': 'DOMAIN',
    'SSL hostname panel': 'Panel hostname SSL', 'Sertifikat': 'Certificate', 'Perpanjangan otomatis': 'Automatic renewal',
    'Periksa dan perpanjang jika perlu': 'Check and renew if needed',
    'Tombol ini meminta Certbot memeriksa semua sertifikat yang sudah dikonfigurasi dan memperpanjang yang jatuh tempo. Hasilnya diperiksa pada status layanan dan journal VPS; permintaan diterima bukan berarti perpanjangan berhasil.': 'This button asks Certbot to check every configured certificate and renew those that are due. Check the result in the service status and VPS journal; an accepted request does not mean the renewal succeeded.',
    'Memeriksa status Certbot…': 'Checking Certbot status…', 'Status perpanjangan tidak dapat dibaca.': 'Renewal status cannot be read.',
    'Permintaan pemeriksaan sertifikat dikirim.': 'Certificate check requested.',
    'Periksa dan perpanjang sertifikat yang jatuh tempo? Website atau panel dapat terputus sesaat.': 'Check and renew certificates that are due? Websites or the panel may disconnect briefly.',
    'Belum ada sertifikat yang dikonfigurasi.': 'No certificates configured yet.', 'Sertifikat tidak dapat dibaca.': 'Certificate cannot be read.',
    'Tanggal sertifikat tidak valid.': 'Invalid certificate date.', 'Segera kedaluwarsa': 'Expiring soon', 'Belum berlaku': 'Not yet valid',
    'Tidak ada nama DNS': 'No DNS names',

    // Database and SFTP
    'Database MariaDB': 'MariaDB databases', 'Database per website': 'Databases per website',
    'Satu database per website. Aplikasi terhubung lewat socket lokal tanpa kata sandi (autentikasi unix_socket).': 'One database per website. Applications connect through the local socket without a password (unix_socket authentication).',
    'Host:': 'Host:', '· Socket:': '· Socket:', '· Pengguna = akun website': '· User = website account',
    'DATABASE ': 'DATABASE', 'PENGGUNA': 'USER', 'AKSI': 'ACTIONS', 'WEBSITE ': 'WEBSITE',
    'Belum ada database.': 'No databases yet.', 'Ekspor ke folder private': 'Export to private folder',
    'Impor: unggah file .sql ke folder': 'Import: upload the .sql file to the', 'di Websites → Manajer file, lalu pilih “Impor DB”.': 'folder in Websites → File manager, then choose “Import DB”.',
    'Klik “Buat database” pada baris website yang belum punya database.': 'Click “Create database” on the row of a website without a database.',
    'Database berhasil diimpor.': 'Database imported successfully.',
    'Akun SFTP': 'SFTP accounts', 'PENGGUNA SFTP': 'SFTP USER', 'KUNCI SSH': 'SSH KEY', 'Kelola kunci': 'Manage key',
    'Setiap website punya satu akun SFTP. Masuk lewat IP WireGuard VPS, port 22, hanya dengan kunci SSH.': 'Each website has one SFTP account. Connect through the VPS WireGuard IP, port 22, with an SSH key only.',
    'Kunci publik SSH': 'SSH public key', 'Simpan kunci': 'Save key', 'Kunci SFTP disimpan.': 'SFTP key saved.', 'Akses SFTP dicabut.': 'SFTP access revoked.',
    'ssh-ed25519 AAAA… (kosongkan untuk mencabut akses)': 'ssh-ed25519 AAAA… (leave empty to revoke access)',
    'Host: IP WireGuard VPS · port 22 · pengguna': 'Host: VPS WireGuard IP · port 22 · user',

    // Backups
    'Backup & pemulihan': 'Backup & restore', 'Backup sekarang': 'Back up now',
    'Backup file dan database per website. Pulihkan, unduh, dan hapus backup dari tombol Kelola.': 'File and database backups per website. Restore, download and delete backups from the Manage button.',
    'Arsip lokal (file + database) di VPS. Untuk pemulihan bencana tetap andalkan backup server terenkripsi.': 'Local archives (files + database) on the VPS. For disaster recovery, rely on the encrypted server backup.',
    'ARSIP': 'ARCHIVE', 'UKURAN': 'SIZE', 'DIBUAT': 'CREATED', 'Pulihkan': 'Restore', 'Unduh': 'Download',
    'Belum ada arsip. Klik “Backup sekarang”.': 'No archives yet. Click “Back up now”.', 'Arsip dihapus.': 'Archive deleted.',
    'Simpan jadwal': 'Save schedule', 'Tidak terjadwal': 'Not scheduled', 'Mingguan (Minggu)': 'Weekly (Sunday)',
    'Jadwal backup disimpan.': 'Backup schedule saved.', 'Backup terjadwal dimatikan.': 'Scheduled backup disabled.',
    'Backup harian terenkripsi (restic). Pulihkan file dan/atau database satu website dari snapshot.': 'Encrypted daily backups (restic). Restore the files and/or database of one website from a snapshot.',
    'Jadwal (03:15 UTC)': 'Schedule (03:15 UTC)', 'Jalankan backup': 'Run backup',
    'Jalankan backup di luar jadwal harian. Proses juga menerapkan retensi dan dapat menambah penggunaan penyimpanan. Permintaan diterima bukan berarti backup berhasil; perbarui status setelah selesai dan uji pemulihan secara berkala.': 'Run a backup outside the daily schedule. It also applies retention and may increase storage usage. An accepted request does not mean the backup succeeded; refresh the status when it finishes and test restores regularly.',
    'Perbarui status': 'Refresh status', 'Memeriksa status backup…': 'Checking backup status…', 'Status backup tidak dapat dibaca.': 'Backup status cannot be read.',
    'Jalankan backup dan terapkan retensi sekarang?': 'Run a backup and apply retention now?', 'Permintaan backup dikirim.': 'Backup requested.',
    'Snapshot': 'Snapshot', 'Muat snapshot': 'Load snapshots', 'Belum ada snapshot': 'No snapshots yet', 'Pulihkan website': 'Restore website',
    'File (public dan private)': 'Files (public and private)', 'Pilih website dan snapshot.': 'Select a website and snapshot.',
    'Kondisi saat ini diarsipkan dulu ke /var/backups/nusapanel/pre-restore sebelum ditimpa.': 'The current state is first archived to /var/backups/nusapanel/pre-restore before being overwritten.',
    'Pulihkan database juga? (Batal = hanya file)': 'Restore the database too? (Cancel = files only)',
    'Permintaan dikirim. Perbarui status untuk melihat hasil layanan.': 'Request sent. Refresh the status to see the service result.',
    'Permintaan dikirim. Perbarui status untuk memeriksa hasil.': 'Request sent. Refresh the status to check the result.',

    // Users and packages
    'Akun Anda': 'Your account', 'Akun Anda, kata sandi, autentikasi dua faktor, dan informasi server.': 'Your account, password, two-factor authentication and server information.',
    'Ganti kata sandi': 'Change password', 'Kata sandi saat ini': 'Current password', 'Kata sandi baru': 'New password',
    'Minimal 14 karakter. Semua sesi akan keluar setelah kata sandi diganti.': 'At least 14 characters. All sessions are signed out after the password changes.',
    'Simpan kata sandi': 'Save password', 'Kata sandi diperbarui. Masuk kembali dengan kata sandi baru.': 'Password updated. Sign in again with the new password.',
    'Autentikasi dua faktor': 'Two-factor authentication', 'Siapkan autentikator': 'Set up authenticator',
    'Ganti kata sandi awal terlebih dahulu. Siapkan aplikasi autentikator; pemulihan dilakukan melalui SSH WireGuard.': 'Change the initial password first. Prepare an authenticator app; recovery is done over WireGuard SSH.',
    'Pindai kode QR dengan aplikasi autentikator atau masukkan kunci secara manual. Jangan bagikan kode QR atau kunci ini.': 'Scan the QR code with an authenticator app or enter the key manually. Do not share this QR code or key.',
    'Kunci TOTP': 'TOTP key', 'Konfirmasi dan aktifkan': 'Confirm and enable', 'Aktifkan autentikator': 'Enable authenticator',
    'Setelah konfirmasi, semua sesi akan keluar. Gunakan kode berikutnya untuk masuk kembali.': 'After confirming, all sessions are signed out. Use the next code to sign in again.',
    'Autentikasi dua faktor aktif. Tunggu kode berikutnya lalu masuk kembali.': 'Two-factor authentication is enabled. Wait for the next code, then sign in again.',
    'Kode QR autentikator': 'Authenticator QR code', 'Kode QR autentikator OnaxPanel': 'OnaxPanel authenticator QR code',
    'Akun tim': 'Team accounts', 'Anggota tim': 'Team members', 'Tambah anggota': 'Add member', 'Nama akun': 'Account name',
    'Website yang boleh dikelola': 'Websites they may manage', 'Buat akun': 'Create account', 'Peran': 'Role',
    'Anggota tim hanya dapat mengelola file, database, SSL, dan SFTP website yang diberikan. Autentikator (TOTP) wajib.': 'Team members can only manage the files, databases, SSL and SFTP of the websites assigned to them. An authenticator (TOTP) is required.',
    'Mengubah akses atau menonaktifkan akun langsung mengakhiri sesi anggota tersebut.': 'Changing access or disabling an account ends that member’s sessions immediately.',
    'Akun tim dikelola oleh owner di Pengguna & Paket → Daftar pengguna.': 'Team accounts are managed by the owner in Users & Packages → List users.',
    'Akses jaringan anggota': 'Member network access',
    'Panel dan SFTP hanya dapat dijangkau melalui WireGuard. Setiap anggota memerlukan peer WireGuard yang ditambahkan oleh owner.': 'The panel and SFTP are only reachable through WireGuard. Each member needs a WireGuard peer added by the owner.',
    'Kredensial baru — hanya ditampilkan sekali': 'New credentials — shown only once',
    'Berikan kepada anggota melalui saluran aman. Anggota memindai kode QR di aplikasi autentikator.': 'Give them to the member over a secure channel. The member scans the QR code in an authenticator app.',
    'Saya sudah menyimpannya': 'I have saved them', 'Belum ada anggota tim.': 'No team members yet.',
    'Ubah akses': 'Change access', 'Reset kredensial': 'Reset credentials', 'Nonaktifkan': 'Disable', 'Aktifkan': 'Activate',
    'Akses diperbarui.': 'Access updated.', 'Akun diaktifkan.': 'Account enabled.', 'Akun dihapus.': 'Account deleted.', 'Akun dinonaktifkan.': 'Account disabled.',
    'Anggota': 'Member', 'Owner': 'Owner', 'Administrator': 'Administrator', 'Hanya baca': 'Read-only',
    'Paket hosting': 'Hosting packages', 'Tambah paket': 'Add package', 'Simpan paket': 'Save package',
    'Paket menentukan batas sumber daya tiap website. Paket': 'Packages set the resource limits of each website. The',
    'bawaan tidak dapat diubah.': 'package is built in and cannot be changed.',
    'Mengubah paket yang sedang dipakai langsung menerapkan batas baru ke semua website-nya; ditolak bila pemakaian disk melebihi batas baru.': 'Changing a package in use applies the new limits to all its websites immediately; it is rejected if disk usage exceeds the new limit.',
    'Disk (MB)': 'Disk (MB)', 'Inode (jumlah file)': 'Inodes (number of files)', 'Memori PHP (MB)': 'PHP memory (MB)',
    'Worker PHP': 'PHP workers', 'Batas unggah PHP (MB)': 'PHP upload limit (MB)',
    'NAMA': 'NAME', 'DISK': 'DISK', 'INODE': 'INODES', 'MEMORI PHP': 'PHP MEMORY', 'WORKER PHP': 'PHP WORKERS', 'UNGGAH': 'UPLOAD',
    'DIPAKAI': 'IN USE', 'DIPAKAI WEBSITE': 'USED BY WEBSITES', 'Bawaan instalasi': 'Installation default',

    // Server pages
    'Detail mesin yang dilayani oleh panel.': 'Details of the machine served by the panel.',
    'Hostname': 'Hostname', 'Region': 'Region', 'Sistem operasi': 'Operating system', 'Web server': 'Web server',
    'Ubuntu · Linux': 'Ubuntu · Linux', 'STATUS VPS': 'VPS STATUS', 'LIVE': 'LIVE',
    'CPU aktual': 'Live CPU', 'Memori aktual': 'Live memory', 'Penyimpanan aktual': 'Live storage',
    'Layanan server': 'Server services', 'OnaxPanel Engine dan layanan pendukung': 'OnaxPanel Engine and supporting services',
    'Status komponen diperiksa langsung dari VPS.': 'Component status is checked directly on the VPS.',
    'Komponen': 'Component', 'LAYANAN': 'SERVICE', 'Kontrol layanan': 'Service control',
    'Hanya layanan dalam daftar aman yang dapat dijalankan, dihentikan, atau dimulai ulang. Wajib 2FA.': 'Only services on the safe list can be started, stopped or restarted. 2FA required.',
    'Mulai ulang': 'Restart', 'Mulai': 'Start', 'Hentikan': 'Stop', 'Perbarui': 'Refresh', 'Pool PHP-FPM website': 'Website PHP-FPM pools',
    'Proses': 'Processes', '40 proses dengan pemakaian CPU tertinggi. Diperbarui otomatis tiap 5 detik selama halaman terbuka.': 'The 40 processes with the highest CPU usage. Refreshed automatically every 5 seconds while the page is open.',
    'Versi PHP-FPM yang terpasang di VPS dan dapat dipilih per website.': 'PHP-FPM versions installed on the VPS that can be selected per website.',
    'VERSI': 'VERSION', 'Menambah versi PHP': 'Adding a PHP version',
    'Versi tambahan dipasang dari PPA ondrej/php melalui installer (': 'Additional versions are installed from the ondrej/php PPA through the installer (',
    '). Setiap website tetap berjalan di pool PHP-FPM terisolasi miliknya sendiri.': '). Each website still runs in its own isolated PHP-FPM pool.',
    'Tidak dapat membaca versi PHP.': 'Cannot read PHP versions.', 'Dikelola per website': 'Managed per website',

    // Security pages
    'IP yang boleh membuka panel': 'IPs allowed to open the panel',
    'Hanya IP di daftar ini yang dapat membuka panel. Website tetap dapat diakses publik.': 'Only IPs on this list can open the panel. Websites stay publicly accessible.',
    'Perubahan langsung berlaku tanpa restart. IP Anda saat ini:': 'Changes apply immediately without a restart. Your current IP:',
    'IP / CIDR': 'IP / CIDR', 'KETERANGAN': 'DESCRIPTION', 'Keterangan': 'Description', 'IP atau CIDR baru': 'New IP or CIDR',
    'Tambah IP': 'Add IP', 'mis. hub WireGuard': 'e.g. WireGuard hub', '139.180.217.186 atau 10.77.0.0/24': '139.180.217.186 or 10.77.0.0/24',
    'IP bawaan dari instalasi (web.json) tidak dapat dihapus dari sini, sebagai jalur pemulihan. Perubahan ditolak bila IP Anda sendiri akan terblokir. Wajib 2FA.': 'IPs from the installation (web.json) cannot be removed here, as a recovery path. Changes are rejected if your own IP would be blocked. 2FA required.',
    '200 tindakan terakhir: login, perubahan website, file, database, SSL, SFTP, pemulihan, dan akun tim.': 'Last 200 actions: logins, website changes, files, databases, SSL, SFTP, restores and team accounts.',
    'WAKTU': 'TIME', 'HASIL': 'RESULT', 'TARGET': 'TARGET', 'IP': 'IP', 'Belum ada catatan.': 'No entries yet.',

    // DNS
    'Zona & record DNS': 'DNS zones & records',
    'Kelola zona DNS DigitalOcean. DNS Cloudflare atau penyedia lain tetap dikelola di penyedia tersebut.': 'Manage DigitalOcean DNS zones. Cloudflare or other DNS providers are still managed at that provider.',
    'Perbarui DNS': 'Refresh DNS', 'Perhatikan nameserver': 'Mind the nameservers',
    'Zona DigitalOcean hanya melayani DNS publik setelah nameserver domain didelegasikan ke DigitalOcean. Menambah zona di sini tidak mengubah nameserver registrar atau konfigurasi website.': 'DigitalOcean zones only serve public DNS once the domain nameservers are delegated to DigitalOcean. Adding a zone here does not change the registrar nameservers or website configuration.',
    'Pilih zona untuk melihat dan mengubah record-nya.': 'Select a zone to view and edit its records.', 'Zona aktif': 'Active zone', 'Hapus zona': 'Delete zone',
    'Tambah zona baru': 'Add new zone', 'Tambahkan zona': 'Add zone', 'Record DNS': 'DNS records',
    'A, AAAA, CNAME, MX, dan TXT dapat dikelola. Jenis lainnya ditampilkan tanpa perubahan.': 'A, AAAA, CNAME, MX and TXT can be managed. Other types are shown read-only.',
    'JENIS': 'TYPE', 'NILAI': 'VALUE', 'PRIORITAS': 'PRIORITY', 'Tambahkan record': 'Add record', 'Edit record': 'Edit record',
    'Jenis': 'Type', 'Nama': 'Name', 'Nilai': 'Value', 'TTL (detik)': 'TTL (seconds)', 'Prioritas (MX)': 'Priority (MX)',
    'Simpan record': 'Save record', 'Batal edit': 'Cancel edit', '@ atau www': '@ or www',
    'Koneksi DigitalOcean DNS': 'DigitalOcean DNS connection', 'Token API untuk mengelola DNS': 'API token for managing DNS',
    'Gunakan token khusus dengan izin domain:read, domain:create, domain:update, dan domain:delete. Izin ini berlaku untuk domain di akun DigitalOcean, bukan hanya VPS ini. Token disimpan di VPS dan tidak ditampilkan kembali.': 'Use a dedicated token with domain:read, domain:create, domain:update and domain:delete scopes. These scopes apply to the domains in the DigitalOcean account, not only this VPS. The token is stored on the VPS and never shown again.',
    'Token DigitalOcean': 'DigitalOcean token', 'Kata sandi panel saat ini': 'Current panel password', 'Simpan token DNS': 'Save DNS token',
    'Memeriksa konfigurasi…': 'Checking configuration…', 'Memeriksa koneksi…': 'Checking connection…',
    'Token DNS belum dikonfigurasi.': 'DNS token is not configured.', 'Token DNS sudah tersimpan. Isi formulir untuk menggantinya.': 'DNS token is saved. Fill in the form to replace it.',
    'Token tersimpan. Buka untuk mengganti token.': 'Token saved. Open to replace the token.', 'Belum terhubung. Isi token untuk mulai.': 'Not connected. Enter a token to start.',
    'Token DNS tersimpan.': 'DNS token saved.', 'Konfigurasi DNS tidak dapat diperiksa.': 'DNS configuration cannot be checked.',
    'Gagal terhubung ke DigitalOcean': 'Failed to connect to DigitalOcean', 'Belum ada zona DigitalOcean.': 'No DigitalOcean zones yet.',
    'Memuat record DNS…': 'Loading DNS records…', 'Belum ada record DNS.': 'No DNS records yet.', 'Record DNS tidak dapat dimuat.': 'DNS records cannot be loaded.',
    'Record DNS berhasil dihapus.': 'DNS record deleted.', 'Record DNS berhasil disimpan.': 'DNS record saved.',
    'Record DNS tidak ditemukan. Perbarui daftar.': 'DNS record not found. Refresh the list.', 'Pilih zona DNS terlebih dahulu.': 'Select a DNS zone first.',
    'Prioritas MX wajib diisi.': 'MX priority is required.', 'Zona DNS berhasil dibuat.': 'DNS zone created.',
    'Nama domain tidak cocok. Zona tidak dihapus.': 'The domain name does not match. The zone was not deleted.',
    'Edit': 'Edit',

    // File manager
    'Operasi dijalankan sebagai akun Linux website tersebut dan tidak dapat keluar dari folder website.': 'Operations run as the website’s Linux account and cannot leave the website folder.',
    'Manajer file selalu bekerja pada satu website. Pilih website yang ingin Anda kelola.': 'The file manager always works on one website. Choose the website you want to manage.',
    'MANAJER FILE · WEBSITE': 'FILE MANAGER · WEBSITE', 'Ganti website': 'Switch website', 'Aksi file': 'File actions',
    'Unggah': 'Upload', 'File baru': 'New file', 'Folder baru': 'New folder', 'Salin': 'Copy', 'Pindah': 'Move',
    'Ganti nama': 'Rename', 'Kompres': 'Compress', 'Ekstrak': 'Extract', 'Impor DB': 'Import DB', 'Perbaiki izin': 'Fix permissions',
    'PATH SAAT INI': 'CURRENT PATH', 'Folder': 'Folders', '⌂ Beranda': '⌂ Home', '← Kembali': '← Back', '↻ Muat ulang': '↻ Reload',
    '☑ Pilih semua': '☑ Select all', '☐ Batal pilih': '☐ Deselect', 'Pilih semua': 'Select all',
    'NAMA FILE': 'FILE NAME', 'TERAKHIR DIUBAH': 'LAST MODIFIED', 'IZIN': 'PERMISSIONS',
    'Klik baris untuk memilih, klik ganda folder untuk membuka. Seret file ke sini untuk mengunggah. Folder': 'Click a row to select it, double-click a folder to open it. Drag files here to upload. The',
    'disajikan ke pengunjung;': 'folder is served to visitors;', 'tidak dapat diakses dari web. Maks 256 MB per file.': 'is not reachable from the web. Max 256 MB per file.',
    'Folder kosong. Seret file ke sini untuk mengunggah.': 'Empty folder. Drag files here to upload.',
    'Edit file': 'Edit file', 'Isi file': 'File contents', 'Simpan (Ctrl+S)': 'Save (Ctrl+S)', 'Simpan': 'Save', 'Batal': 'Cancel',
    'Simpan arsip': 'Save archive', 'Perubahan belum disimpan. Tutup editor?': 'Changes are not saved. Close the editor?',
    'File dibuat.': 'File created.', 'File disimpan.': 'File saved.', 'Folder dibuat.': 'Folder created.', 'Nama diganti.': 'Renamed.',
    'Unggahan gagal.': 'Upload failed.', 'Koneksi terputus saat mengunggah.': 'Connection lost while uploading.',
    'Nama arsip .zip (dibuat di folder ini):': 'Archive name .zip (created in this folder):', 'Nama baru:': 'New name:',
    'Nama file baru:': 'New file name:', 'Nama folder baru:': 'New folder name:',
    'Gunakan Pindah untuk memindahkan ke folder lain.': 'Use Move to move items to another folder.',
    'Perbaiki izin folder public agar dapat dibaca web server?': 'Fix permissions of the public folder so the web server can read it?',
    'Gagal memuat': 'Failed to load',
    'Skema warna': 'Color scheme', 'Pilih skema warna': 'Choose a color scheme', 'Tersimpan di browser ini.': 'Saved in this browser.',
    'Indigo (bawaan)': 'Indigo (default)',
    'AKSES PANEL': 'PANEL ACCESS', 'AKSES': 'ACCESS', 'DISIMPAN': 'SAVED', 'OTOMATIS': 'AUTOMATIC', 'Pengguna': 'User', 'Akun': 'Account',
    'Tangguhkan': 'Suspend', 'Ekspor': 'Export', 'HTTP server Go': 'Go HTTP server', 'bawaan': 'built-in', 'Ubah': 'Edit',
    'Jalankan': 'Run', 'Jadwal & pulihkan': 'Schedule & restore', 'Terpasang': 'Installed', ', pengguna': ', user',
    '(tanpa kata sandi).': '(no password).', '· hanya kunci SSH.': '· SSH key only.', 'Kunci aktif:': 'Active key:',
    'https://github.com/user/repo.git atau git@github.com:user/repo.git': 'https://github.com/user/repo.git or git@github.com:user/repo.git', 'Failed to fetch': 'Failed to fetch',
    // Notifications and off-site backup
    'Notifikasi': 'Notifications', 'Memeriksa…': 'Checking…', 'Backup luar VPS': 'Off-site backup', 'Salinan di luar VPS': 'Off-site copy',
    'Terakhir berhasil': 'Last success', 'Jadwal berikutnya': 'Next run', 'Isi': 'Contents', 'Kirim sekarang': 'Send now',
    'Konfigurasi, database, file website, dan arsip backup website': 'Configuration, databases, website files and website backup archives',
    'Salinan terenkripsi (restic) dikirim otomatis tiap malam. Jika VPS rusak atau terhapus, website tetap dapat dipulihkan dari sini.': 'An encrypted copy (restic) is sent automatically every night. If the VPS breaks or is deleted, websites can still be restored from here.',
    'Belum dikonfigurasi': 'Not configured', 'Sebagian aktif': 'Partly active', 'Tidak diketahui': 'Unknown',
    'Daftar website tidak dapat dibaca.': 'The website list could not be read.',
    'Terlambat': 'Overdue', 'Belum pernah': 'Never', '● Terlindungi': '● Protected',
    'Kirim backup ke DigitalOcean Spaces sekarang? Prosesnya berjalan di latar belakang beberapa menit.': 'Send a backup to DigitalOcean Spaces now? It runs in the background for a few minutes.',
    'Backup dikirim. Status diperbarui setelah selesai.': 'Backup started. The status updates once it finishes.',
    'Backup luar VPS belum dikonfigurasi': 'Off-site backup is not configured', 'Data hanya tersimpan di VPS ini.': 'Data is stored on this VPS only.',
    'Backup luar VPS terlambat': 'Off-site backup is overdue', 'Belum pernah berhasil.': 'Never succeeded.',
    'Backup server terakhir gagal': 'The last server backup failed', 'Buka log server → Backup luar VPS.': 'Open Server logs → Off-site backup.',
    'Perpanjangan otomatis mungkin gagal. Periksa DNS lalu terbitkan ulang.': 'Automatic renewal may have failed. Check DNS, then reissue.',
    '✓ Semua aman. Tidak ada yang perlu ditindaklanjuti.': '✓ All good. Nothing needs attention.',
    // Server: logs, MariaDB, SSH, version
    'Layanan, proses, log, PHP, MariaDB, SSH, dan versi panel.': 'Services, processes, logs, PHP, MariaDB, SSH and panel version.',
    'Log server': 'Server logs', 'Web, agent, MariaDB, SSH': 'Web, agent, MariaDB, SSH', 'PHP & DATABASE': 'PHP & DATABASES',
    'Status dan ukuran database': 'Status and database sizes', 'SISTEM': 'SYSTEM', 'Keamanan SSH': 'SSH security',
    'Login root, fail2ban': 'Root login, fail2ban', 'Versi panel': 'Panel version', 'Build dan cara update': 'Build and how to update',
    '300 baris terakhir dari journal systemd. Hanya baca.': 'Last 300 lines from the systemd journal. Read-only.',
    'Pilih layanan': 'Choose a service', 'Gunakan untuk mencari penyebab error atau login yang gagal.': 'Use it to find the cause of errors or failed logins.',
    'Web server (OnaxPanel Engine)': 'Web server (OnaxPanel Engine)', 'Agent panel': 'Panel agent', 'Pemeriksaan kesehatan': 'Health check',
    'Pilih layanan lalu klik Muat.': 'Choose a service, then click Load.', 'Jenis log': 'Log type',
    'Status server database dan ukuran tiap database.': 'Database server status and the size of each database.',
    'Ukuran = data + indeks. Satu database per website.': 'Size = data + indexes. One database per website.',
    'TABEL': 'TABLES', 'PENGATURAN': 'SETTING', 'PENILAIAN': 'ASSESSMENT',
    'Versi': 'Version', 'Koneksi': 'Connections', 'Query lambat': 'Slow queries', 'Tidak terhubung ke website': 'Not linked to a website',
    'Pengaturan SSH yang sedang berlaku di VPS. Hanya baca, agar akses Anda tidak terkunci karena salah klik.': 'SSH settings currently in effect on the VPS. Read-only, so a wrong click cannot lock you out.',
    'Mengubah pengaturan SSH': 'Changing SSH settings', 'Ubah lewat SSH di': 'Edit over SSH in', ', lalu jalankan': ', then run', 'sebelum': 'before',
    '. Biarkan satu sesi SSH tetap terbuka sampai Anda yakin bisa login lagi.': '. Keep one SSH session open until you are sure you can log in again.',
    'Login root (PermitRootLogin)': 'Root login (PermitRootLogin)', 'Root tidak bisa login': 'Root cannot log in', 'Root hanya dengan kunci': 'Root with key only',
    'Root bisa login dengan kata sandi': 'Root can log in with a password', 'Login dengan kata sandi': 'Password login', 'Rawan ditebak': 'Can be brute-forced',
    'Hanya kunci SSH': 'SSH keys only', 'Sebaiknya dimatikan': 'Better turned off', 'Mati': 'Off', 'Login dengan kunci SSH': 'SSH key login',
    'Batas percobaan login': 'Login attempt limit', 'Wajar': 'Reasonable', 'Terlalu longgar': 'Too loose', 'Fail2ban (blokir IP penyerang)': 'Fail2ban (blocks attacker IPs)',
    'Melindungi': 'Protecting', 'Tidak melindungi': 'Not protecting', 'ya': 'yes', 'tidak': 'no',
    'Informasi build OnaxPanel yang sedang berjalan.': 'Build information of the running OnaxPanel.', 'Build saat ini': 'Current build',
    'Dibaca dari biner nusaweb di VPS.': 'Read from the nusaweb binary on the VPS.', 'Versi tampilan': 'Interface version', 'Waktu commit': 'Commit time',
    'tidak diketahui': 'unknown', 'ada perubahan lokal': 'local changes', 'Cara memperbarui': 'How to update',
    'Panel hanya memeriksa versi terbaru. Pembaruan tetap dipasang manual supaya tidak ada perubahan di server tanpa sepengetahuan Anda. Pilih salah satu cara berikut:': 'The panel only checks for the latest version. Updates are still installed manually so nothing changes on the server without your knowledge. Use one of these methods:',
    'Versi terbaru di GitHub': 'Latest version on GitHub', 'Diperiksa otomatis saat halaman ini dibuka (disimpan 10 menit).': 'Checked automatically when this page opens (cached for 10 minutes).',
    'Cek sekarang': 'Check now', 'Token GitHub (baca-saja)': 'GitHub token (read-only)', 'Diperlukan karena repositori privat': 'Required because the repository is private',
    'Cara membuat token di GitHub:': 'How to create the token on GitHub:', 'Buka': 'Open', ', lalu klik': ', then click', 'Pada': 'Under', ', pilih': ', choose',
    'lalu pilih': 'then select', 'ke': 'to', '. Izin lain biarkan tanpa akses.': '. Leave all other permissions at no access.',
    'Salin token (diawali': 'Copy the token (it starts with', ') dan tempel di bawah.': ') and paste it below.',
    'Token hanya dipakai untuk membaca daftar commit, tidak bisa mengubah repositori. Token disimpan di VPS dan tidak ditampilkan kembali.': 'The token is only used to read the commit list and cannot change the repository. It is stored on the VPS and never shown again.',
    'Token GitHub': 'GitHub token', 'Simpan token': 'Save token', 'Hapus token': 'Remove token', 'Tambahkan token': 'Add token',
    'Terbaru': 'Up to date', 'Panel sudah memakai versi terbaru.': 'The panel is running the latest version.', 'Ada pembaruan': 'Update available',
    'Versi yang lebih baru tersedia di GitHub. Pasang dengan salah satu cara di bawah.': 'A newer version is available on GitHub. Install it with one of the methods below.',
    'Lebih baru dari GitHub': 'Newer than GitHub', 'Versi yang berjalan lebih baru dari GitHub (belum di-push).': 'The running version is newer than GitHub (not pushed yet).',
    'Berbeda': 'Diverged', 'Versi yang berjalan dan GitHub punya perubahan masing-masing.': 'The running version and GitHub each have their own changes.',
    'Tidak dapat dibandingkan': 'Cannot compare', 'Perlu token': 'Token needed', 'Gagal memeriksa': 'Check failed',
    'Biner dibuat dari kode yang belum di-commit, jadi perbandingan bisa kurang tepat.': 'The binary was built from uncommitted code, so the comparison may be inaccurate.',
    'Terbaru di GitHub': 'Latest on GitHub', 'Tanggal versi terbaru': 'Latest version date', 'Diperiksa': 'Checked', 'Perubahan yang belum terpasang': 'Changes not installed yet',
    'Token tersimpan. Buka untuk mengganti atau menghapus.': 'Token saved. Open to replace or remove it.', 'Token GitHub tersimpan.': 'GitHub token saved.',
    'Isi kata sandi panel untuk menghapus token.': 'Enter your panel password to remove the token.', 'Token GitHub dihapus.': 'GitHub token removed.',
    'Hapus token GitHub dari VPS? Panel tidak akan bisa memeriksa versi terbaru.': 'Remove the GitHub token from the VPS? The panel will no longer be able to check for the latest version.',
    'Repositori di GitHub bersifat privat. Tambahkan token baca-saja agar panel bisa memeriksa versi terbaru.': 'The GitHub repository is private. Add a read-only token so the panel can check for the latest version.',
    'Token tidak punya akses ke repositori ini. Pastikan token mengizinkan repositori jericojonas/onaxpanel.': 'The token has no access to this repository. Make sure it allows the jericojonas/onaxpanel repository.',
    'Token GitHub tidak valid atau sudah kedaluwarsa.': 'The GitHub token is invalid or has expired.', 'Batas permintaan GitHub tercapai. Coba lagi nanti.': 'GitHub rate limit reached. Try again later.',
    'GitHub tidak dapat dihubungi saat ini. Coba lagi nanti.': 'GitHub cannot be reached right now. Try again later.',
    'File token GitHub tidak dapat dibaca. Simpan ulang tokennya.': 'The GitHub token file cannot be read. Save the token again.',
    'Commit versi yang berjalan tidak diketahui, jadi tidak bisa dibandingkan.': 'The running version’s commit is unknown, so it cannot be compared.',
    'Commit versi yang berjalan belum ada di GitHub (belum di-push).': 'The running version’s commit is not on GitHub yet (not pushed).',
    'Format token GitHub tidak valid.': 'Invalid GitHub token format.', 'Token GitHub tidak dapat disimpan.': 'The GitHub token could not be saved.',
    'Token GitHub tidak dapat dihapus.': 'The GitHub token could not be removed.', 'Kata sandi salah.': 'Wrong password.',
    'Terlalu banyak percobaan. Coba lagi nanti.': 'Too many attempts. Try again later.',
    'Dari komputer Anda (disarankan):': 'From your computer (recommended):',
    'build biner Linux, salin ke VPS, lalu jalankan skrip deploy yang membuat cadangan otomatis sebelum mengganti.': 'build the Linux binaries, copy them to the VPS, then run the deploy script, which makes an automatic backup before replacing them.',
    'Langsung di VPS:': 'Directly on the VPS:', 'pasang Go 1.22+ dan salinan repositori di': 'install Go 1.22+ and a copy of the repository in',
    'Setelah update, keluar lalu masuk lagi dan tekan Ctrl+Shift+R (Cmd+Shift+R di Mac) agar browser memuat tampilan baru.': 'After updating, log out and back in and press Ctrl+Shift+R (Cmd+Shift+R on Mac) so the browser loads the new interface.',
    // PHP settings, rewrite editor, database deletion
    'Pengaturan PHP': 'PHP settings', 'Ekstensi PHP aktif': 'Active PHP extensions', 'memory_limit (MB)': 'memory_limit (MB)', 'Batas unggah (MB)': 'Upload limit (MB)',
    'max_execution_time (detik)': 'max_execution_time (seconds)', 'Maks 60 detik (batas web server).': 'Max 60 seconds (web server limit).',
    'Tampilkan error PHP di halaman (display_errors) — hanya untuk debugging, matikan lagi setelah selesai': 'Show PHP errors on the page (display_errors) — for debugging only, turn it off again afterwards',
    'Kosongkan kolom untuk memakai nilai bawaan paket. Batas paket tidak dapat dilampaui. Menyimpan akan memulai ulang PHP website ini.': 'Leave a field empty to use the package default. Package limits cannot be exceeded. Saving restarts this website’s PHP.',
    'Simpan pengaturan PHP': 'Save PHP settings', 'Kembalikan ke bawaan': 'Reset to defaults', 'Daftar ekstensi tidak tersedia.': 'Extension list unavailable.',
    'Kembalikan pengaturan PHP website ini ke bawaan paket?': 'Reset this website’s PHP settings to the package defaults?',
    'Pengaturan PHP disimpan.': 'PHP settings saved.', 'Pengaturan PHP kembali ke bawaan.': 'PHP settings reset to defaults.',
    'Website ini HTML statis, jadi tidak memakai PHP. Ganti versi PHP di atas untuk mengaktifkannya.': 'This website is static HTML, so it does not use PHP. Choose a PHP version above to enable it.',
    'Mode editor': 'Editor mode', 'Formulir': 'Form', 'Teks': 'Text', 'Satu aturan per baris': 'One rule per line',
    'Format:': 'Format:', '. Akhiri DARI dengan': '. End FROM with', 'untuk mengalihkan semua path di bawahnya. Baris': 'to redirect every path below it. The line',
    'meneruskan URL yang tidak ada ke': 'sends URLs that do not exist to', '. Baris diawali': '. Lines starting with', 'diabaikan.': 'are ignored.',
    'format harus “KODE DARI KE”, mis. 301 /lama /baru.': 'the format must be “CODE FROM TO”, e.g. 301 /old /new.',
    'kode harus 301, 302, 307, atau 308.': 'the code must be 301, 302, 307 or 308.',
    'tulis “front-controller on” atau “front-controller off”.': 'write “front-controller on” or “front-controller off”.',
    'DARI harus diawali “/”.': 'FROM must start with “/”.', 'tanda * hanya boleh di akhir, mis. /blog/*.': 'the * sign is only allowed at the end, e.g. /blog/*.',
    'Hapus database': 'Delete database', 'Domain tidak cocok. Database tidak dihapus.': 'Domain does not match. The database was not deleted.',
    'Website ini dibackup dulu (file + database) sebelum database dan penggunanya dihapus. Setelah itu Anda dapat membuat database baru yang kosong.': 'The website is backed up first (files + database) before the database and its user are deleted. Afterwards you can create a new, empty database.',
    // Team permissions
    'Anggota tim hanya dapat mengelola website yang diberikan, dengan fitur yang Anda izinkan. Autentikator (TOTP) wajib.': 'Team members can only manage the websites they are given, with the features you allow. An authenticator (TOTP) is required.',
    'Fitur yang boleh dipakai': 'Allowed features', 'Manajer file & SFTP': 'File manager & SFTP', 'Pengaturan (PHP, rewrite, cron, Git)': 'Settings (PHP, rewrite, cron, Git)',
    'FITUR': 'FEATURES', 'Nonaktifkan akun': 'Disable account', 'Simpan akses': 'Save access', 'Semua fitur': 'All features',
    'Pengaturan': 'Settings', 'Nonaktif': 'Disabled', 'Disk: memuat…': 'Disk: loading…',
  };

  // Keys use {} for each value; translations may use {1}, {2}… to reorder.
  const PATTERN_SOURCE = [
    // Specific patterns first: the first match wins.
    ['Notifikasi ({})', 'Notifications ({})'], ['Kuota {} hampir penuh', 'Quota of {} almost full'],
    ['Terpakai {}% dari batas paket.', '{}% of the package limit used.'], ['SSL {} kedaluwarsa', 'SSL for {} has expired'],
    ['SSL {} habis {} hari lagi', 'SSL for {} expires in {} days'], ['Terakhir berhasil {}', 'Last success {}'],
    ['aktif · {} IP diblokir sekarang · {} total', 'active · {} IPs banned now · {} total'], ['✓ {}', '✓ {}'],
    ['Baris {}: {}', 'Line {}: {}'], ['Maks {} MB (paket).', 'Max {} MB (package).'],
    ['PHP {} · paket {}. Nilai yang berlaku sekarang: memori {} MB, unggah {} MB, waktu eksekusi {} detik.', 'PHP {} · package {}. Values in effect now: memory {} MB, upload {} MB, execution time {} seconds.'],
    ['Database {} akan dihapus permanen (website dibackup dulu).', 'Database {} will be deleted permanently (the website is backed up first).'],
    ['Ketik domain {} untuk konfirmasi:', 'Type the domain {} to confirm:'], ['Database dihapus. Backup sebelumnya: {}', 'Database deleted. Backup made before: {}'],
    ['Tanpa {}', 'Without {}'],
    ['Aktif {}', 'Up {}'], ['{} hari {} jam', '{} d {} h'], ['{} jam {} menit', '{} h {} min'], ['{} menit', '{} min'],
    ['Berlaku {} hari lagi', 'Valid for {} more days'], ['SSL habis {} hari lagi', 'SSL expires in {} days'],
    ['Sertifikat aktif hingga {}.', 'Certificate valid until {}.'], ['Selamat datang, {}', 'Welcome, {}'],
    ['{} website', '{} websites'], ['{} website terdaftar pada server', '{} websites registered on the server'],
    ['{} website. Klik Kelola untuk SSL, database, dan SFTP.', '{} websites. Click Manage for SSL, databases and SFTP.'],
    ['{} item', '{} items'], ['{} dipilih', '{} selected'], ['{} aktif', '{} active'], ['{} job', '{} jobs'],
    ['{} dari {} pool PHP-FPM aktif', '{} of {} PHP-FPM pools active'],
    ['{} alias · {} subdomain', '{} aliases · {} subdomains'],
    ['{} redirect · front controller aktif', '{} redirects · front controller on'],
    ['{} redirect · front controller mati', '{} redirects · front controller off'],
    ['PHP {} · paket {} · akun {}', 'PHP {} · package {} · account {}'], ['HTML statis · paket {} · akun {}', 'Static HTML · package {} · account {}'],
    ['PHP {} · akun {}', 'PHP {} · account {}'], ['HTML statis · akun {}', 'Static HTML · account {}'],
    ['PHP {} · akun {} · ditangguhkan', 'PHP {} · account {} · suspended'], ['HTML statis · akun {} · ditangguhkan', 'Static HTML · account {} · suspended'],
    ['Statis · {}', 'Static · {}'], ['dibuat {}', 'created {}'], ['Tersimpan {}', 'Saved {}'],
    ['● Terhubung ke DigitalOcean · {} zona', '● Connected to DigitalOcean · {} zones'],
    ['OnaxPanel v{} · terhubung', 'OnaxPanel v{} · connected'], ['v{} · terhubung', 'v{} · connected'],
    ['Website {} dibuat.', 'Website {} created.'], ['Backup {} dibuat.', 'Backup {} created.'],
    ['Database {} dibuat. Pengguna {}, host localhost.', 'Database {} created. User {}, host localhost.'],
    ['Ekspor tersimpan di {}', 'Export saved to {}'], ['Edit {}', 'Edit {}'], ['Kunjungi {}', 'Visit {}'], ['Kelola {}', 'Manage {}'],
    ['Paket {} dihapus.', 'Package {} deleted.'], ['Paket {} disimpan.', 'Package {} saved.'], ['Paket {} diterapkan.', 'Package {} applied.'],
    ['Ubah paket {}', 'Edit package {}'],
    ['Paket {}: disk {} MB, {} file, memori PHP {} MB, {} worker, unggah {} MB.', 'Package {}: disk {} MB, {} files, PHP memory {} MB, {} workers, upload {} MB.'],
    ['{} file diekstrak.', '{} files extracted.'], ['{} file dikompres ke {}.', '{} files compressed into {}.'], ['{} file diunggah.', '{} files uploaded.'],
    ['{} item dihapus.', '{} items deleted.'], ['Izin diperbaiki ({} item).', 'Permissions fixed ({} items).'],
    ['{} berhasil dimulai ulang.', '{} restarted successfully.'], ['{} diaktifkan kembali.', '{} reactivated.'], ['{} ditangguhkan.', '{} suspended.'],
    ['Zona {} dihapus.', 'Zone {} deleted.'], ['Uji coba berhasil untuk {}.', 'Dry run succeeded for {}.'],
    ['Pemulihan selesai. Arsip sebelumnya: {}', 'Restore finished. Previous archive: {}'],
    ['Layanan: {}; hasil terakhir: {}', 'Service: {}; last result: {}'], ['Certbot: {}; hasil terakhir: {}', 'Certbot: {}; last result: {}'],
    ['Layanan: {}. Perbarui status setelah proses selesai.', 'Service: {}. Refresh the status once the process finishes.'],
    ['Hapus akun {}?', 'Delete account {}?'], ['Hapus arsip {}?', 'Delete archive {}?'], ['Hapus paket {}?', 'Delete package {}?'],
    ['Hapus record {} {} dari {}?', 'Delete record {} {} from {}?'], ['Hapus {} dari daftar IP panel?', 'Remove {} from the panel IP list?'],
    ['Aktifkan kembali {}?', 'Reactivate {}?'], ['Buat kata sandi dan kunci autentikator baru untuk {}?', 'Create a new password and authenticator key for {}?'],
    ['Buat zona DNS DigitalOcean untuk {}? Nameserver registrar tidak akan diubah.', 'Create a DigitalOcean DNS zone for {}? The registrar nameservers will not be changed.'],
    ['Ganti PHP ke {}? Pool PHP website ini akan dimulai ulang.', 'Switch PHP to {}? This website’s PHP pool will be restarted.'],
    ['Mulai ulang {}? Website dapat terganggu sebentar.', 'Restart {}? Websites may be briefly disrupted.'],
    ['Impor {} ke database website? Data dengan nama tabel yang sama akan ditimpa.', 'Import {} into the website database? Tables with the same names will be overwritten.'],
    ['Ketik domain {} untuk menghapus website beserta database-nya:', 'Type the domain {} to delete the website and its database:'],
    ['Pulihkan {} dari snapshot {}? Kondisi saat ini akan diarsipkan lalu ditimpa.', 'Restore {} from snapshot {}? The current state will be archived and then overwritten.'],
    ['Pulihkan {} dari {}? File dan database saat ini diarsipkan dulu lalu ditimpa.', 'Restore {} from {}? The current files and database are archived first and then overwritten.'],
    ['Tangguhkan {}?', 'Suspend {}?'], ['Hapus {} item berikut? Tindakan ini tidak dapat dibatalkan.', 'Delete the following {} items? This cannot be undone.'],
    ['{} file sudah ada dan akan ditimpa:', '{} files already exist and will be overwritten:'], ['Lanjutkan?', 'Continue?'],
    ['{} record DNS {} di {}?', '{} DNS record {} in {}?'], ['Salin {} item ke folder:', 'Copy {} items to folder:'], ['Pindah {} item ke folder:', 'Move {} items to folder:'],
    ['Domain yang boleh dikelola {} (pisahkan dengan spasi).', 'Domains {} may manage (separated by spaces).'], ['Tersedia: {}', 'Available: {}'],
    ['Tambahkan sebagai deploy key (read-only) di repositori:', 'Add as a deploy key (read-only) in the repository:'],
    ['Hapus zona {} beserta SEMUA record DNS-nya dari DigitalOcean?', 'Delete zone {} and ALL its DNS records from DigitalOcean?'],
    ['Website dan email yang memakai DNS ini akan berhenti bisa diakses bila nameserver domain masih mengarah ke DigitalOcean.', 'Websites and email using this DNS will stop working if the domain nameservers still point to DigitalOcean.'],
    ['Ketik ulang nama domain untuk konfirmasi:', 'Retype the domain name to confirm:'],
    ['Pengunjung akan melihat halaman “Website sedang ditangguhkan”, PHP dan cron dihentikan. File dan database tetap aman.', 'Visitors will see a “Website suspended” page, and PHP and cron are stopped. Files and database stay safe.'],
    ['Pilih {}', 'Select {}'], ['Buka {}', 'Open {}'], ['Tutup {}', 'Close {}'], ['(tautan)', '(link)'],
    ['{} dari {}', '{} of {}'], ['+{} alias/subdomain', '+{} aliases/subdomains'], ['{} (ditangguhkan)', '{} (suspended)'],
    ['{} backup terakhir', 'Last {} backups'], ['{} pembaruan belum terpasang', '{} updates not installed yet'],
    ['PHP {}', 'PHP {}'], ['Paket {}', 'Package {}'],
  ];

  function escapeRegex(text) { return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'); }
  const PATTERNS = PATTERN_SOURCE.map(([source, target]) => ({
    regex: new RegExp(`^${source.split('{}').map(escapeRegex).join('(.+?)')}$`),
    target,
  }));

  function normalize(text) { return text.replace(/\s+/g, ' ').trim(); }

  let debugMisses = null;
  try { if (localStorage.getItem('nusa-i18n-debug')) debugMisses = window.__i18nMisses = new Set(); } catch (_) { /* ignore */ }

  function translate(text) {
    const key = normalize(text);
    if (!key) return null;
    const result = lookup(key);
    if (result === null && debugMisses && /[a-z]{3}/i.test(key)) debugMisses.add(key);
    return result;
  }

  // Already-English text (e.g. a translated data-title copied into the breadcrumb) must not hit the patterns again.
  const ENGLISH = new Set(Object.values(EXACT));

  function lookup(key) {
    if (Object.prototype.hasOwnProperty.call(EXACT, key)) return EXACT[key];
    if (ENGLISH.has(key)) return null;
    for (const { regex, target } of PATTERNS) {
      const match = key.match(regex);
      if (!match) continue;
      let index = 0;
      const values = match.slice(1).map((value) => lookup(value) ?? value);
      return target.replace(/\{(\d*)\}/g, (_, n) => values[n ? Number(n) - 1 : index++] ?? '');
    }
    return null;
  }

  // Multi-line strings (confirm/prompt dialogs) are translated line by line.
  function t(text) {
    if (typeof text !== 'string') return text;
    if (text.includes('\n')) return text.split('\n').map((line) => (line.trim() ? (translate(line) ?? line) : line)).join('\n');
    return translate(text) ?? text;
  }
  window.t = t;

  const SKIP = 'script, style, code, pre, textarea, svg, .fm-name, .fm-node-name, [data-no-i18n]';
  const ATTRS = ['placeholder', 'title', 'aria-label'];
  const done = new WeakMap();

  function translateTextNode(node) {
    const value = node.nodeValue;
    if (!value || !/[A-Za-z]/.test(value) || done.get(node) === value) return;
    const parent = node.parentElement;
    if (!parent || parent.closest(SKIP)) return;
    const result = translate(value);
    if (result === null) return;
    const lead = value.match(/^\s*/)[0];
    const trail = value.match(/\s*$/)[0];
    const next = lead + result + trail;
    done.set(node, next);
    if (next !== value) node.nodeValue = next;
  }

  // Remember translated attribute values so the observer does not translate them twice.
  const doneAttrs = new WeakMap();
  function translateAttr(element, name) {
    const value = element.getAttribute(name);
    if (!value) return;
    let seen = doneAttrs.get(element);
    if (seen && seen[name] === value) return;
    const result = translate(value);
    if (result === null) return;
    if (!seen) doneAttrs.set(element, (seen = {}));
    seen[name] = result;
    if (result !== value) element.setAttribute(name, result);
  }

  function translateAttrs(element) {
    if (element.closest(SKIP)) return;
    ATTRS.forEach((name) => translateAttr(element, name));
    translateAttr(element, 'data-title');
  }

  function translateTree(root) {
    if (root.nodeType === Node.TEXT_NODE) { translateTextNode(root); return; }
    if (root.nodeType !== Node.ELEMENT_NODE) return;
    translateAttrs(root);
    root.querySelectorAll('*').forEach(translateAttrs);
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) translateTextNode(walker.currentNode);
  }

  const nativeConfirm = window.confirm.bind(window);
  const nativePrompt = window.prompt.bind(window);
  const nativeAlert = window.alert.bind(window);
  window.confirm = (message) => nativeConfirm(t(message));
  window.prompt = (message, value) => nativePrompt(t(message), value);
  window.alert = (message) => nativeAlert(t(message));

  document.title = t(document.title);
  translateTree(document.body);
  document.documentElement.classList.remove('i18n-pending');
  new MutationObserver((mutations) => {
    for (const mutation of mutations) {
      if (mutation.type === 'characterData') translateTextNode(mutation.target);
      else if (mutation.type === 'attributes') translateAttrs(mutation.target);
      else mutation.addedNodes.forEach(translateTree);
    }
  }).observe(document.body, {
    subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: [...ATTRS, 'data-title'],
  });
  bindToggles();
})();
