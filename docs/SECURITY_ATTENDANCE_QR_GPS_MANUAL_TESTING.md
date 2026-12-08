# Manual Testing Checklist — Security Attendance (QR & GPS)

**Project:** Social Finance — Urena  
**Branch:** `urena`  
**Build Target:** `mobile/build/app/outputs/flutter-apk/app-debug.apk` (Debug / Development)  
**Design Reference:** `docs/SECURITY_ATTENDANCE_QR_GPS_DESIGN.md`  
**Implementation Notes:** `docs/SECURITY_ATTENDANCE_QR_GPS_IMPLEMENTATION.md`  

> **Status Dokumen:** Checklist ini disiapkan untuk dijalankan oleh penguji secara manual menggunakan APK debug dan backend development lokal. **Pengujian manual belum dilakukan oleh agent.**

---

## Prasyarat Lingkungan (Development)

1. **Backend & PostgreSQL lokal aktif:**
   - Pastikan container lokal aktif (`docker compose ps`): `social-finance-postgres` (healthy) dan `social-finance-backend` pada port `8080`.
   - Verifikasi health check: `curl http://localhost:8080/health` → `{"database":"healthy","status":"ok"}`.
   - Verifikasi migrasi `095_security_attendance_qr_gps` sudah terpasang di DB development (`social_finance`) dan RT uji memiliki konfigurasi awal `active_method = 'qr_code'`.
2. **Koneksi APK Debug ke Backend Lokal:**
   - **Android Emulator:** Masukkan URL server `http://10.0.2.2:8080` pada halaman Login.
   - **Perangkat Fisik Android (USB + ADB):** Jalankan `adb reverse tcp:8080 tcp:8080`, lalu masukkan URL server `http://localhost:8080` pada halaman Login (atau gunakan IP LAN mesin host `http://<LAN-IP>:8080` jika berada di Wi-Fi yang sama).
3. **Akun Uji (Existing Development Accounts):**
   - **Pengelola (`security.device.manage`):** Akun Ketua RT / Pengurus dengan izin `security.device.manage` pada RT uji (mis. RT 002).
   - **Petugas Keamanan:** Akun petugas keamanan yang memiliki jadwal shift aktif pada RT uji.
   - **Warga / Tanpa Izin:** Akun warga biasa tanpa izin `security.device.manage`.
   - **Akun RT Lain (opsional untuk uji isolasi):** Akun pada RT berbeda (mis. RT 001 atau RT 003).

---

## A. QR Default (Baseline Compatibility)

- **Prasyarat:** RT menggunakan metode awal `qr_code`; petugas memiliki jadwal aktif dalam window check-in; perangkat POS menampilkan QR dinamis.
- **Langkah:**
  1. Login sebagai Petugas Keamanan dan buka menu **Absensi**.
  2. Verifikasi UI menampilkan tombol **Scan QR** (tidak ada panel/tombol GPS).
  3. Lakukan **Check-In** dengan memindai QR POS.
  4. Lakukan **Check-Out** dengan memindai QR POS.
  5. Buka riwayat absensi.
- **Hasil yang Diharapkan:**
  - QR scanner berfungsi normal tanpa regresi kamera.
  - Check-in dan check-out tercatat di backend.
  - Riwayat absensi baru menyimpan metode `qr_code`.
- **Indikator:** `[ ] PASS` / `[ ] FAIL`  
- **Catatan:**

---

## B. Switch Metode QR → GPS

- **Prasyarat:** Tidak ada sesi absensi aktif yang masih terbuka (belum check-out) pada RT uji.
- **Langkah:**
  1. Login sebagai Pengelola (`security.device.manage`) → buka **Manajemen Keamanan** → tab **Perangkat / POS**.
  2. Sebelum menambah lokasi GPS, coba ubah segmen metode ke **GPS**.
  3. Tambahkan minimal 1 lokasi GPS aktif (gunakan tombol **Gunakan Lokasi Saat Ini** atau input koordinat manual, radius mis. `50` m).
  4. Ubah metode absensi dari **QR Code** ke **GPS**.
  5. Login / refresh menu **Absensi** pada akun Petugas Keamanan.
- **Hasil yang Diharapkan:**
  - Langkah 2 ditolak backend (`no_active_gps_location`) dengan pesan jelas.
  - Setelah lokasi aktif tersedia, perubahan ke **GPS** berhasil.
  - Pada akun Petugas Keamanan, QR scanner **tidak muncul lagi** dan panel **Absensi GPS** muncul eksklusif.
  - Jika sebelumnya ada QR token yang belum dipakai, token tersebut tidak lagi valid.
- **Indikator:** `[ ] PASS` / `[ ] FAIL`  
- **Catatan:**

---

## C. GPS Valid (Check-In & Check-Out)

- **Prasyarat:** Metode RT = `gps`, lokasi GPS aktif terdaftar pada posisi uji, GPS perangkat aktif, izin lokasi diberikan, petugas memiliki jadwal aktif.
- **Langkah:**
  1. Login sebagai Petugas Keamanan dan buka menu **Absensi**.
  2. Berikan izin lokasi saat diminta oleh OS.
  3. Pastikan indikator lokasi menampilkan akurasi dalam batas RT dan status **Dalam radius <Nama Lokasi>**.
  4. Tekan tombol **Check-In GPS** dan amati loading state.
  5. Setelah dialog sukses muncul, pastikan nama lokasi dan jarak berasal dari backend.
  6. Lakukan **Check-Out GPS** pada shift yang sama.
  7. Periksa riwayat absensi.
- **Hasil yang Diharapkan:**
  - Loading state tampil selama request berjalan; aplikasi tidak menyatakan berhasil sebelum respons backend diterima.
  - Check-in dan check-out diterima backend (`attendance_method = gps`).
  - Riwayat absensi mencatat metode **GPS**.
- **Indikator:** `[ ] PASS` / `[ ] FAIL`  
- **Catatan:**

---

## D. GPS Invalid & Negative Cases (Tanpa Fallback QR)

- **Prasyarat:** Metode RT = `gps`.
- **Langkah Uji (masing-masing skenario):**
  1. **GPS / Location Services dimatikan** di pengaturan perangkat → tekan Refresh/Check-In.
  2. **Permission lokasi ditolak** → buka menu Absensi.
  3. **Permission dicabut saat aplikasi berjalan** (melalui Settings Android) → kembali ke aplikasi dan tekan Check-In GPS.
  4. **Lokasi tidak tersedia** (sinyal GPS gagal/timeout di ruang tertutup).
  5. **Akurasi buruk** (reported accuracy > `max_gps_accuracy_meters`, mis. ubah batas akurasi RT menjadi `5` m lalu uji di dalam ruangan).
  6. **Di luar radius** (pindahkan lokasi GPS uji jauh dari posisi fisik atau berjalan keluar radius) → tekan Check-In GPS.
  7. **GPS fix stale** (jika disimulasikan melalui test environment / mock delay > 30 detik).
  8. **Mock location** (jika diuji dengan aplikasi fake GPS pada lingkungan test Android).
- **Hasil yang Diharapkan:**
  - Seluruh skenario ditolak dengan pesan error yang jelas dan spesifik.
  - **Tidak ada** tombol fallback ke QR scanner.
  - **Tidak ada** antrean absensi GPS offline dan tidak ada record absensi palsu yang tersimpan di backend.
- **Indikator:** `[ ] PASS` / `[ ] FAIL`  
- **Catatan:**

---

## E. Multiple GPS Locations (OR Logic)

- **Prasyarat:** Metode RT = `gps`.
- **Langkah:**
  1. Tambahkan **Lokasi 1** (mis. `Pos Utama`, radius `50` m) dan **Lokasi 2** (mis. `Pos Gerbang`, radius `50` m) pada posisi berbeda.
  2. Uji absensi saat berada di dalam radius **Lokasi 1** (di luar Lokasi 2).
  3. Uji absensi saat berada di dalam radius **Lokasi 2** (di luar Lokasi 1).
  4. Uji absensi saat berada di luar kedua radius.
- **Hasil yang Diharapkan:**
  - Lokasi 1 diterima dengan nama `Pos Utama`.
  - Lokasi 2 diterima dengan nama `Pos Gerbang`.
  - Posisi di luar kedua radius ditolak (`gps_outside_radius`).
- **Indikator:** `[ ] PASS` / `[ ] FAIL`  
- **Catatan:**

---

## F. Location Management & Last-Active Guard

- **Prasyarat:** Login sebagai Pengelola (`security.device.manage`).
- **Langkah:**
  1. **Tambah lokasi** baru dengan nama valid → berhasil.
  2. Coba tambah lokasi aktif dengan **nama duplikat** pada RT yang sama → ditolak (`409`).
  3. **Edit lokasi** (ubah nama, koordinat, dan radius, termasuk radius > 500 m untuk memastikan tidak ada cap arbitrer 500 m) → berhasil.
  4. **Nonaktifkan lokasi** non-terakhir → berhasil; pastikan tidak dipakai untuk validasi GPS.
  5. **Aktifkan kembali** lokasi tersebut → berhasil.
  6. **Hapus lokasi** (ikon tong sampah + konfirmasi) pada lokasi non-terakhir → berhasil (soft deactivation, audit tersimpan).
  7. Saat metode RT = `gps` dan hanya tersisa **1 lokasi aktif**, coba **nonaktifkan** atau **hapus** lokasi terakhir tersebut.
- **Hasil yang Diharapkan:**
  - Langkah 1, 3, 4, 5, 6 berhasil dan UI terbarui.
  - Langkah 7 **ditolak** dengan pesan jelas agar memindahkan metode ke QR terlebih dahulu.
- **Indikator:** `[ ] PASS` / `[ ] FAIL`  
- **Catatan:**

---

## G. Switch Metode GPS → QR & Open Session Guard

- **Prasyarat:** Metode RT = `gps`.
- **Langkah:**
  1. Buat sesi check-in GPS yang masih terbuka (belum check-out), lalu coba ubah metode ke **QR Code**.
  2. Selesaikan check-out GPS sehingga tidak ada sesi terbuka.
  3. Ubah metode dari **GPS** ke **QR Code**.
  4. Refresh menu **Absensi** pada akun Petugas Keamanan.
  5. (Jika sempat terbuka sebelum switch) tekan aksi GPS sebelum refresh.
- **Hasil yang Diharapkan:**
  - Langkah 1 ditolak backend (`open_attendance_session_exists`).
  - Langkah 3 berhasil setelah seluruh sesi ditutup.
  - Menu Absensi kembali menampilkan QR scanner eksklusif; request GPS ditolak backend (`wrong_attendance_method`) dan aplikasi otomatis memuat ulang konfigurasi.
- **Indikator:** `[ ] PASS` / `[ ] FAIL`  
- **Catatan:**

---

## H. RBAC & RT Isolation

- **Prasyarat:** Akun Pengelola (`security.device.manage`), Akun Warga/tanpa izin, dan Akun RT lain.
- **Langkah:**
  1. Login sebagai Pengelola (`security.device.manage`) → verifikasi bagian pengaturan metode & lokasi GPS tampil dan berfungsi.
  2. Login sebagai Warga / pengguna tanpa `security.device.manage` → verifikasi tidak dapat melihat/mengubah pengaturan metode atau lokasi GPS (dan jika dipanggil langsung ke API, ditolak `403`).
  3. Login sebagai akun RT lain → verifikasi daftar lokasi GPS RT A tidak muncul di RT B dan pengaturan metode RT A tidak memengaruhi RT B.
- **Hasil yang Diharapkan:**
  - Tidak ada akses lintas RT dan seluruh operasi manajemen terproteksi di backend.
- **Indikator:** `[ ] PASS` / `[ ] FAIL`  
- **Catatan:**

---

## I. Regression (QR, History, Correction, Dashboard/Report)

- **Prasyarat:** Terdapat data absensi historis lama (`attendance_method = NULL`), record QR baru, dan record GPS baru.
- **Langkah:**
  1. Buka daftar **Riwayat Absensi** di mobile dan dashboard/manajemen keamanan.
  2. Pastikan record historis lama tetap tampil normal tanpa error dan tidak diubah paksa menjadi metode tertentu.
  3. Ajukan **Koreksi Absensi** dari akun petugas dan proses **Approve/Reject** dari akun Ketua RT.
  4. Periksa ringkasan **Dashboard Keamanan** dan **Export CSV** absensi.
- **Hasil yang Diharapkan:**
  - Tidak ada crash, error parsing, atau regresi pada QR, riwayat, koreksi, dashboard, maupun ekspor laporan.
- **Indikator:** `[ ] PASS` / `[ ] FAIL`  
- **Catatan:**
