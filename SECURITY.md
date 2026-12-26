# Kebijakan Keamanan

OnaxPanel adalah perangkat lunak hosting yang menjalankan operasi tingkat sistem. Konfigurasi yang tidak hati-hati dapat memberi akses ke akun website, database, atau layanan host.

## Melaporkan kerentanan

Untuk masalah keamanan, gunakan GitHub Security Advisories pada repository yang dipublikasikan. Jangan mempublikasikan detail kerentanan sebelum ada waktu untuk analisis dan patch.

Laporkan informasi berikut jika tersedia:

- Versi/commit yang terdampak
- Dampak yang dapat direproduksi
- Konfigurasi dan langkah reproduksi
- Bukti konsep yang aman
- Kompensasi atau mitigasi sementara

## Batas dukungan

- Target utama adalah Ubuntu 24.04 pada arsitektur x86_64/arm64.
- Rilis alpha tidak dijamin aman untuk hosting pelanggan tanpa security review independen.
- Isolasi per website menggunakan akun Linux dan systemd, bukan VM/kontainer penuh.
- Konfigurasi produksi harus membatasi akses panel melalui firewall atau VPN.
