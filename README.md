# ANTRI.IN — Sistem Antrean Digital

ANTRI.IN adalah backend REST API untuk sistem antrean digital. Pengunjung dapat mengambil nomor antrean dari ponsel, melihat estimasi waktu tunggu, dan menerima notifikasi saat gilirannya hampir tiba. Petugas dapat memanggil antrean berikutnya, sedangkan admin dapat mengelola layanan dan melihat statistik.

## Tech stack

- **Bahasa dan framework:** Go 1.26, Fiber v2
- **Database utama:** PostgreSQL (pgx v5)
- **Database riwayat dan notifikasi:** MongoDB (driver v2)
- **Message broker dan cache:** Redis, Asynq worker
- **Autentikasi:** JWT
- **Dokumentasi API:** Swagger
- **Deployment:** Docker dan Docker Compose

## Arsitektur

Proyek ini menggunakan pola Clean Architecture dengan pembagian utama berikut:

- `app/model/` — struct data, request, dan response
- `app/repository/` — akses database; mendukung `DBTX` untuk transaksi
- `app/service/` — logika bisnis dan handler HTTP (Fiber)
- `route/` — pendaftaran endpoint
- `middleware/` — autentikasi, permission, dan logging
- `helper/` — response standar, error handling, validator, pagination, dan waktu WIB
- `database/` — koneksi PostgreSQL, MongoDB, Redis, dan seeder
- `migrations/` — migrasi skema database (dipisah per-domain)
- `worker/` — Asynq worker dan pemrosesan outbox
- `tests/integration/` — integration test untuk PostgreSQL dan MongoDB

## Menjalankan dengan Docker

### Prasyarat

- Docker Desktop atau Docker Engine dengan Docker Compose
- Git

### Langkah

1. Clone repository dan masuk ke direktori project:

   ```bash
   git clone https://github.com/GodzGit/Antri.in.git
   cd Antri.in
   ```

2. Salin konfigurasi contoh, lalu isi kredensial lokal (termasuk `JWT_SECRET` minimal 32 karakter, `ADMIN_EMAIL`, dan `ADMIN_PASSWORD`):

   ```bash
   cp .env.example .env
   ```

3. Bangun dan jalankan service:

   ```bash
   docker compose up --build
   ```

   *Catatan: Tabel database akan otomatis terbuat dari file di folder `migrations/` saat container pertama kali menyala.*

4. API tersedia di `http://localhost:3000`.

Untuk melihat log atau menghentikan service:

```bash
docker compose logs -f api
docker compose down
```

**Reset database:**

Jika ingin menghapus semua data dan mengulang migrasi dari awal, gunakan:

```bash
docker compose down -v
```

## Menjalankan secara lokal

### Prasyarat

- Go 1.26 atau lebih baru
- PostgreSQL, MongoDB, dan Redis

### Langkah

1. Buat database PostgreSQL bernama `antriin`.

2. Salin konfigurasi contoh, lalu isi kredensial lokal:

   ```bash
   cp .env.example .env
   ```

   Pastikan nilai `DB_USER`, `DB_PASSWORD`, `JWT_SECRET`, `ADMIN_EMAIL`, dan `ADMIN_PASSWORD` sudah diisi.

3. Unduh dependency dan jalankan API:

   ```bash
   go mod download
   go run .
   ```

API berjalan di `http://localhost:3000` (atau port dari `APP_PORT`).

## Dokumentasi API

Saat server berjalan, buka Swagger di [http://localhost:3000/swagger/index.html](http://localhost:3000/swagger/index.html).

**Akun Admin Awal:**

Gunakan `ADMIN_EMAIL` dan `ADMIN_PASSWORD` yang sudah kamu isi di file `.env` untuk login pertama kali.

**Perlindungan bawaan:**

- **Rate limit login:** setelah 5 kali login gagal dalam 1 menit untuk email dan IP yang sama, `POST /api/auth/login` membalas `429` sampai 1 menit berlalu. Login yang berhasil tidak dihitung.
- **Request ID:** setiap response membawa header `X-Request-ID` yang juga dicatat di log, sehingga error bisa dilacak.
- **Recover:** jika terjadi panic, server tetap berjalan dan membalas `500` dengan format error standar.
- **CORS:** atur origin frontend yang diizinkan lewat `CORS_ALLOW_ORIGINS` di `.env` (pisahkan dengan koma). Kosong berarti semua origin.

## Uji dengan Postman

Koleksi Postman ada di [`postman/ANTRI.IN.postman_collection.json`](postman/ANTRI.IN.postman_collection.json): 51 request dalam 12 folder yang mengikuti alur lengkap, mulai dari admin menyiapkan layanan dan loket, pengunjung mengambil nomor, petugas melayani antrean, notifikasi, statistik, sampai kasus yang harus ditolak.

1. Jalankan aplikasi (lihat [Menjalankan dengan Docker](#menjalankan-dengan-docker)).
2. Di Postman, pilih **Import** lalu pilih file koleksi tersebut.
3. Buka tab **Variables** pada koleksi, isi `admin_email` dan `admin_password` sesuai `ADMIN_EMAIL` dan `ADMIN_PASSWORD` di `.env`. Ubah `base_url` jika port API bukan 3000.
4. Jalankan seluruh koleksi lewat **Run collection** secara berurutan.

Token, ID, email pengguna uji, dan kode layanan diisi otomatis oleh script, sehingga koleksi bisa dijalankan berulang kali. Tiap request memeriksa status code yang diharapkan.

## Menjalankan Test

- **Unit Test:**

  ```bash
  go test ./...
  ```

- **Integration Test:**

  Pastikan Docker menyala, lalu jalankan:

  ```bash
  docker compose up -d
  TEST_DATABASE_URL="postgres://postgres:postgres@localhost:5432/antriin?sslmode=disable" TEST_MONGO_URI="mongodb://localhost:27017" go test ./tests/...
  ```

## Tim — Kelompok 4

- **Bagus Haryo Prasojo** — fondasi, konfigurasi, database, helper, migrasi, Docker, dan Git
- **Isna Mifthakul Ilma** — autentikasi, manajemen pengguna, JWT, dan RBAC
- **M. Anshari Shidqi** — layanan, loket, tiket, transaksi antrean, dan unit test
- **Irfan** — outbox pattern, Asynq worker, notifikasi, statistik, dan Swagger