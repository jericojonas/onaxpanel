# Berkontribusi

Terima kasih atas minat Anda berkontribusi ke OnaxPanel.

## Lingkungan pengembangan

- Linux Ubuntu 24.04 untuk fitur hosting, systemd, PHP-FPM, dan MariaDB.
- Go 1.22 atau lebih baru.
- Node.js 20 atau lebih baru untuk tes UI.
- Jangan menjalankan perubahan instalasi atau agent sebagai pengguna root pada mesin produksi.

## Sebelum mengirim perubahan

```sh
CGO_ENABLED=0 go test ./...
node --test app.test.js
bash -n install.sh
```

Untuk perubahan web server atau hosting, tambahkan tes yang menutup perilaku baru dan jalankan tes integrasi Linux yang relevan. Jangan sertakan kata sandi, token, private key, dump database, log produksi, atau alamat/infrastruktur pribadi.

## Pelaporan bug dan keamanan

Jangan membuka issue publik untuk kerentanan yang dapat dieksploitasi. Ikuti [SECURITY.md](SECURITY.md).
