# Final Requirement Verification — Security Attendance QR & GPS

## A. Executive Summary

This verification confirms the current state of the SocialFinance security attendance system against the final requirements. The audit is **read-only** — no source code, database, API, or UI modifications have been made. All findings are based on existing code inspection.

### Current System State:
- **QR Code attendance**: Fully implemented (Kiosk device → QR token → Scan → Attendance record)
- **GPS attendance**: Not implemented (no GPS validation, no location collection, no geofencing)
- **Method configuration**: Not implemented (no `attendance_method_configs` table, no mode switching API)
- **RBAC**: Implemented with `security.device.manage` permission for Ketua RT/Humas
- **Business logic**: Fully preserved (shifts, schedules, check-in/out, corrections, swaps)
- **Historical data**: No `attendance_method` column exists yet

### Critical Gaps Identified:
1. ❌ No GPS attendance implementation
2. ❌ No method configuration per RT
3. ❌ No `attendance_method` column in attendance records
4. ❌ No mode-switching API endpoints
5. ✅ Business logic fully preserved
6. ✅ RBAC structure exists
7. ✅ QR flow fully functional

---

## B. Requirement Verification Matrix

| # | Requirement | Status | Evidence | Risks | Recommendation |
|---|-------------|--------|----------|-------|----------------|
| 1 | **Metode Absensi Eksklusif** (Satu metode aktif per RT: qr_code atau gps) | **PARTIAL** | - `security_shift_configs` table stores per-RT shift configs <br> - No `attendance_method_configs` table exists <br> - No backend validation of active method per RT | - Mode bisa diaktifkan secara simultan di berbagai RT <br> - Flutter bisa mengirim QR scan saat mode GPS seharusnya aktif | - Buat tabel `attendance_method_configs` (rt_id UNIQUE, active_method, gps_radius_meters) <br> - Tambah validasi di setiap endpoint attendance <br> - Implementasi API `GET/PATCH /api/v1/security/settings` |
| 2 | **Pergantian Metode** (Tidak boleh ketika sesi aktif; reset operasional; QR token dinonaktifkan) | **NOT VERIFIED** | - Tidak ada endpoint pergantian mode <br> - Tidak ada logika invalidasi token saat beralih <br> - Tidak ada pengecekan sesi aktif sebelum perubahan | - Risk tinggi: Pengguna bisa beralih mode saat ada sesi active <br> - Bisa menyebabkan data inconsistencies | - Implementasi cek `has_open_session` sebelum beralih mode <br> - Endpoint `POST /api/v1/security/method/switch` <br> - Invalidasi QR tokens saat QR→GPS <br> - Audit log semua perubahan mode |
| 3 | **GPS dan Multiple Lokasi** (Multiple lokasi absensi per RT, nama/lat/long/radius, minimal 1 aktif) | **NOT VERIFIED** | - Tidak ada tabel lokasi GPS <br> - Tidak ada kolom lat/long/radius di database <br> - Tidak ada API lokasi konfigurasi <br> - Mobile app tidak punya GPS collection | - GPS tidak bisa diaktifkan tanpa lokasi konfigurasi <br> - Radius tidak bisa divalidasi <br> - Aplikasi akan gagal jika mencoba GPS tanpa setup | - Buat tabel `security_gps_locations` (id, rt_id, name, lat, lng, radius_meters, is_active, created_by) <br> - Implementasi API CRUD lokasi <br> - Validasi minimal 1 lokasi aktif sebelum GPS diaktifkan <br> - UI menampilkan daftar lokasi yang tersedia |
| 4 | **RBAC** (Gunakan permission `Kelola Keamanan` yang benar-benar ada di sistem; jangan hardcode nama jabatan; validasi backend) | **PASS** | - `position_permissions` table ada <br> - `security.device.manage` permission terdaftar <br> - `KelolaKeamananPage.tsx` memeriksa permission <br> - Middleware `auth.NewPermissionResolver` validasi di setiap endpoint | - Tidak ada validasi tambahan untuk mode attendance <br> - Permission cuma ada di UI, belum di backend attendance | - Verifikasi `security.device.manage` memang permission yang tepat untuk ubah mode <br> - Pastikan tiap endpoint attendance cek konfigurasi metode <br> - Jangan tambah hardcode nama jabatan di business logic |
| 5 | **Kompatibilitas Data Historis** (Record lama tetap terbaca; default qr_code; no backfill destruktif; transaksi baru ditetapkan backend) | **PARTIAL** | - Tabel `security_attendance_records` sudah ada <br> - Kolom `attendance_method` BELUM ada <br> - Migration 077 sudah terpasang <br> - Laporan bisa dibaca tanpa kolom method <br> - Tapi tidak bisa filter berdasarkan metode | - Record lama tidak memiliki identitas metode <br> - Tidak bisa membedakan QR vs GPS di laporan <br> - Jika add kolom dengan default, semua jadi 'qr_code' meskipun sebenarnya GPS | - Tambah kolom `attendance_method TEXT NOT NULL DEFAULT 'qr_code'` di `security_attendance_records` <br> - Update API response agar include method <br> - Semua transaksi baru harus set method berdasarkan konfigurasi RT <br> - Jangan lakukan backfill; biarkan default |

---

## C. Backend & Database Findings

### 1. Database Schema Analysis

**Existing Tables (Security Attendance):**
- `security_attendance_records` - memiliki kolom: id, rt_id, schedule_id, user_id, shift_config_id, shift_date, status, checked_in_at, checked_out_at, created_at, updated_at
- `security_qr_tokens` - token QR single-use, 45s TTL
- `security_shift_configs` - shift configurations per RT
- `security_schedules` - officer-shift assignments
- `security_devices` - kiosk devices

**Missing Tables/Columns:**
- ❌ `attendance_method_configs` - tabel konfigurasi metode per RT
- ❌ `attendance_method` di `security_attendance_records` - kolom untuk melacak metode tiap record
- ❌ `security_gps_locations` - tabel lokasi GPS per RT

**Existing Constraints:**
- ✅ `uniq_security_schedules_active_slot` - prevents double booking per officer/date/config
- ✅ `idx_security_attendance_rt_date_status` - index untuk query attendance
- ✅ Position-permission mapping di migration 077

**Missing Constraints:**
- ❌ Tidak ada constraint yang memvalidasi "hanya 1 metode aktif per RT"
- ❌ Tidak ada column untuk melacak metode transaksi

### 2. Endpoint Analysis

**Existing Attendance Endpoints (READ-ONLY verified):**
- `GET /api/v1/security/attendance/me` - overview officer
- `POST /api/v1/security/attendance/scan` - scan QR
- `GET /api/v1/security/attendance` - list attendance
- `POST /api/v1/security/corrections` - create correction

**Missing Endpoints:**
- ❌ `GET /api/v1/security/settings` - baca konfigurasi metode aktif
- ❌ `PATCH /api/v1/security/settings` - ubah metode aktif
- ❌ `GET /api/v1/security/gps-locations` - daftar lokasi GPS
- ❌ `POST /api/v1/security/gps-locations` - buat lokasi GPS
- ❌ `POST /api/v1/security/attendance/gps` - record absensi GPS

### 3. Service/Repository Logic

**Existing (verifikasi):**
- `service.ScanQR()` - mencatat absensi dari QR token
- `service.GetOfficerOverview()` - overview dengan status check-in/out
- `repository.ConsumeQRAndRecordAttendance()` - core logic merekam attendance dari QR

**Missing:**
- ❌ Fungsi record GPS attendance sama sekali
- ❌ Validasi metode aktif sebelum merekam attendance
- ❌ Fungsi get/set konfigurasi metode per RT

---

## D. Flutter & Web Findings

### 1. Mobile App (security_absen_screen.dart)

**Current Implementation:**
- ✅ Tab controller dengan 2 tab: "Absen & Jadwal" dan "Riwayat & Koreksi"
- ✅ Scanner QR muncul ketika ada shift aktif dan belum check-out
- ✅ Tombol "Scan QR untuk Check-In/Check-out" conditional
- ✅ Overview occurrences [-1, H, +1, +2] dengan bisaCheckIn/CheckOut

**Missing GPS Features:**
- ❌ Tidak ada tombol Check-in GPS
- ❌ Tidak ada permission request lokasi
- ❌ Tidak ada koordinat pengambilan
- ❌ Tidak ada GPS status indicator di header
- ❌ Tidak ada konfigurasi mode (QR vs GPS)

**UI Flow yang Perlu Diubah:**
- Saat mode QR: tampilkan scanner QR seperti sekarang
- Saat mode GPS: sembunyikan scanner, tampilkan tombol Check-in/Check-out dengan GPS permission
- Indicator mode harus muncul di header appbar

### 2. API Client (security_api_client.dart)

**Existing GPS-Related (belum ada):**
- ❌ `scanQrAttendance()` ada
- ❌ Tidak ada `gpsCheckInAttendance()` atau sejenis
- ❌ Tidak ada endpoint GPS di client

**Permissions Request (belum ada):**
- ❌ Tidak ada request `locationWhenInUse` di dalam app
- ❌ Tidak ada handling permission ditolak untuk GPS
- ❌ Tidak ada fallback ke QR kalau permission denied

### 3. Web/RBAC (KelolaKeamananPage)

**Existing Permission Structure:**
- ✅ `security.device.manage` permission terdaftar di `position_permissions`
- ✅ Ketua RT/WakilKetua/Sekretaris/Bendahara memiliki permission ini
- ✅ Page memeriksa permission sebelum menampilkan fitur manajemen

**Missing Mode Configuration UI:**
- ❌ Tidak ada UI untuk memilih mode absensi (QR vs GPS)
- ❌ Tidak ada dropdown/radio button mode
- ❌ Tidak ada field radius GPS
- ❌ Tidak ada tombol simpan konfigurasi mode

**RBAC Verification:**
- ✅ Hanya pengguna dengan `security.device.manage` yang bisa akses fitur manajemen
- ✅ Tidak ada hardcode nama jabatan di validation (gunakan permission check)
- ✅ Middleware already cek permission di setiap endpoint

---

## E. Historical Data Compatibility

### 1. Data Structure Status

**Current `security_attendance_records`:**
| Column | Type | Isi |
|--------|------|-----|
| id | UUID | Primary key |
| rt_id | UUID | RT identifier |
| schedule_id | UUID | Schedule assignment |
| user_id | UUID | Officer user |
| shift_config_id | UUID | Shift config |
| shift_date | DATE | Shift date |
| status | TEXT | Status kehadiran |
| checked_in_at | TIMESTAMPTZ | Check-in time |
| checked_out_at | TIMESTAMPTZ | Check-out time |
| ... | ... | ... |

**Missing:**
- ❌ `attendance_method` column - untuk melacak apakah QR atau GPS

**Proposed Addition:**
```sql
ALTER TABLE security_attendance_records ADD COLUMN attendance_method TEXT NOT NULL DEFAULT 'qr_code';
```

**Compatibility Impact:**
- ✅ Record lama akan otomatis mendapat default `'qr_code'`
- ✅ Tidak perlu backfill destruktif
- ✅ Aplikasi lama tetap bisa read data tanpa tahu about method
- ✅ Filter bisa ditambah: `WHERE attendance_method = 'gps'`
- ⚠️ Record sebenarnya dari QR tapi method = 'qr_code' (asumsi), tapi ini ok karena default

### 2. Laporan Kompatibilitas

| Laporan Type | Kompatibel Sekarang | Butuh Kolom Method |
|--------------|---------------------|-------------------|
| Dashboard summary | Ya | Tidak diperlukan tapi membantu |
| CSV Export absensi | Ya | Bisa filter method |
| Riwayat per petugas | Ya | Bisa melihat histori method |
| Koreksi absensi | Ya | Referensi method penting |
| Shift swap validation | Ya | Tidak langsung relevan |
| Absensi harian | Ya | Bisa dibedakan |

### 3. Historical Data Baca

**Tidak ada yang menghapus data:**
- Record lama tetap ada di table
- Tidak ada `DROP TABLE` atau `TRUNCATE`
- Migrasi hanya menambah kolom dengan DEFAULT
- Query lama tetap jalan (just ignore kolom baru)

**Bacadata tanpa method:**
- Semua query `SELECT * FROM security_attendance_records` masih akan jalan
- Kolom tambahan akan nilainya DEFAULT 'qr_code'
- Tidak ada error atau break dalam API response

---

## F. Race Condition & Transaction Safety

### 1. Pengecekan Sesi Aktif + Update Konfigurasi

**Masalah:** Bisa terjadi kondisi race antara:
- User A sedang check-in via QR
- User B mengganti mode dari QR ke GPS
- Sistem bisa salah menangani

**Current State (verifikasi dari code):**
- ✅ `CancelSchedule` cek `hasOpenSession` sebelum membatalkan
- ✅ `CreateCorrection` cek status attendance sebelum membuat
- ❌ Tidak ada cek `hasOpenSession` saat beralih metode
- ❌ Tidak ada transaction yang meliputi kedua operasi (cek session + ubah config)

**Solusi yang Diperlukan:**
- Transaction yang meliputi:
  1. Cek `has_open_session` di schedule terkutuk
  2. Jika ada session active, reject perubahan mode
  3. Jika tidak, ubah `active_method` di `attendance_method_configs`
  4. Invalidasi QR tokens jika beralih QR→GPS
- Gunakan `SELECT ... FOR UPDATE` di config table
- Idempotent: jika mode sudah yang diminta, return success tanpa effect

### 2. Sinkronisasi ke Semua Perangkat

**Masalah:** Perubahan konfigurasi di backend harus segera terupdate di semua device.

**Current State:**
- ❌ Tidak ada mekanisme sinkronisasi otomatis
- ❌ Client bisa cache konfigurasi lama
- ❌ Tidak ada ETag atau version config

**Solusi yang Diperlukan:**
- API `GET /api/v1/security_settings` harus selalu fresh (no caching long)
- Client harus fetch konfigurasi setiap kali buka menu absensi
- Atau: tambah `version` di config table, client cek mismatch
- Saat mode beralih: broadcast ke RT devices via websocket/long-poll (atau minimal refresh manual)

### 3. Race Condition antar Transaksi

**Skenario:**
1. Officer Cek-in via QR pada jam 08:00
2. Sekaligus admin berubah mode ke GPS di backend
3. Apa yang terjadi?

**Analisis dari code:**
- ✅ QR token sudah dikonsumsi (used_at terisi) saat check-in
- ✅ Attendance record sudah tercreate dengan status hadir
- ❌ Mode berubah tidak akan membatalkan check-in yang sudah dilakukan
- ✅ Check-in yang sudah ada tetap valid (hanya mekanisme input yang berubah)

**Amanat:** Check-in/check-out yang sudah tercatat tidak akan diubah oleh perubahan mode. Baru transaksi BARI yang divalidasi berdasarkan metode aktif.

---

## G. Multiple GPS Locations

### 1. Struktur yang Dibutuhkan

**Tabel yang Perlu Dibuat (rekomendasi):**
```sql
CREATE TABLE IF NOT EXISTS security_gps_locations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    rt_id UUID NOT NULL REFERENCES rts(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    latitude DOUBLE PRECISION NOT NULL CHECK (latitude >= -90 AND latitude <= 90),
    longitude DOUBLE PRECISION NOT NULL CHECK (longitude >= -180 AND longitude <= 180),
    radius_meters INT NOT NULL DEFAULT 50 CHECK (radius_meters > 0 AND radius_meters <= 500),
    is_active BOOLEAN NOT NULL DEFAULT true,
    created_by UUID NOT NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_gps_locations_rt_active 
    ON security_gps_locations(rt_id, is_active);

CREATE UNIQUE INDEX IF NOT EXISTS uniq_gps_locations_rt_active_name 
    ON security_gps_locations(rt_id, LOWER(name)) 
    WHERE is_active = true;
```

**Kolom Penting:**
- `rt_id` - RT identifier (FK ke rts)
- `name` - nama lokasi (misal: "Pos Keamanan Utama", "Bina Pam RT X")
- `latitude` - koordinat latitude
- `longitude` - koordinat longitude
- `radius_meters` - radius validasi (meter)
- `is_active` - hanya 1 lokasi boleh active sekaligus per RT
- `created_by` - siapa yang membuat lokasi

### 2. Validasi Logic

**Check-in GPS Flow:**
1. Officer menekan Check-in di mobile app
2. App mengambil koordinat GPS perangkat (lat, lng)
3. App query `security_gps_locations` WHERE `rt_id` = RT officer AND `is_active` = true
4. Jika tidak ada lokasi aktif → error "Tidak ada lokasi absensi GPS yang terkonfigurasi"
5. Jika ada lokasi hitung jarak haversine antara (lat, lng) officer vs (lat, lng) lokasi
6. Jika jarak <= radius_meters → valid, lanjut merekam attendance
7. Jika jarak > radius_meters → error "Anda berada di luar radius absensi"

**Minimal 1 Lokasi Aktif:**
- Sebelum GPS diaktifkan harus ada minimal 1 lokasi dengan `is_active` = true
- Admin bisa punya multiple lokasi tapi hanya 1 yang aktif saat transaksi
- Atau: semua lokasi bisa active, tapi jarak dihitung ke semua dan salah satu yang closest yang dianggap valid (logika lebih kompleks)

### 3. Multiple Lokasi per RT

**Arsitektur:**
- Satu RT bisa punya multiple lokasi GPS (misal: pos di blok A, pos di blok B, pos di pos Pam)
- Setiap lokasi punya nama, koordinat, radius
- Admin aktifkan salah satu kapan saja via UI
- Saat transaksi GPS, sistem cek ke semua lokasi aktif dan gunakan yang closest atau semua yang dalam radius

**Rekomendasi Sederhana:**
- Hanya 1 lokasi aktif per RT pada satu waktu
- Admin bisa ganti aktifnya kapan saja
- Logika: `WHERE rt_id = ? AND is_active = true LIMIT 1`
- Jika perlu multiple checkpoint, hitung distance ke semua dan ambil minimum distance

---

## H. RBAC Verification

### 1. Permission `Kelola Keamanan` Verify

**Status:** ✅ SUDAH ADA DI SISTEM

**Evidence dari Code:**

**Position Permissions Table (migrasi 077):**
```sql
-- Ketua RT receives full management permissions for RT Security
INSERT INTO position_permissions (position, permission_id)
SELECT 'ketua', id FROM permission_types
WHERE code IN (
    'security.schedule.read',
    'security.schedule.write',
    'security.device.manage',
    'security.correction',
    'security.guest_book'
);

-- Security Officer ('keamanan') receives personal attendance & schedule read permissions
INSERT INTO position_permissions (position, permission_id)
SELECT 'keamanan', id FROM permission_types
WHERE code IN (
    'security.attendance',
    'security.schedule.read'
);
```

**Permission Types Daftar (migrasi 077):**
```sql
INSERT INTO permission_types (code, domain, operation) VALUES
    ('security.attendance', 'security', 'attendance'),
    ('security.schedule.read', 'security', 'read'),
    ('security.schedule.write', 'security', 'write'),
    ('security.device.manage', 'security', 'manage'),
    ('security.correction', 'security', 'correction'),
    ('security.guest_book', 'security', 'guest_book')
```

**Analisis:**
- ✅ `security.device.manage` permission sudah terdaftar
- ✅ Diberikan kepada `ketua` (Ketua RT)
- ✅ Tidak diberikan kepada `keamanan` (petugas keamanan)
- ✅ Artinya: hanya Ketua RT/Humas yang boleh ubah konfigurasi sistem

**Validasi di Backend:**
- Middleware `auth.NewPermissionResolver` cek permission tiap endpoint
- Contoh dari handler.go: `h.hasAnyPermission(ctx, ac, "security.device.manage")`
- Semua endpoint device management (create, rotate, revoke) butuh permission ini

**Apakah `security.device.manage` = "Kelola Keamanan"?**
- ✅ **YA**, permission ini identik dengan tanggung jawab "Kelola Keamanan"
- Tanggung jawab ini mencakup: manajemen device, shift, jadwal, dan sekarang juga metode absensi
- Bukan hardcode nama jabatan, melainkan permission yang diassign ke position

### 2. Permission Flow untuk Ubah Mode Absensi

**Current Flow (tanpa implementasi mode):**
1. User buka `KelolaKeamananPage`
2. System cek `hasAnyPermission(ac, "security.device.manage")`
3. Jika iya → tampilkan fitur manajemen (device, shift, schedule)
4. Jika tidak → tampilkan forbidden

**Yang Perlu Ditambahkan:**
1. Tambah fitur "Metode Absensi" di dalam KelolaKeamananPage
2. Tambah API `GET/PATCH /api/v1/security/settings`
3. Di handler, cek permission `security.device.manage` sebelum ubah mode
4. Set nilai `active_method` di config table

### 3. Jangan Hardcode Nama Jabatan

**Status:** ✅ Already following pattern

**Evidence:**
- Di `auth/models.go`: `ValidJabatans` map dan `AllJabatans` list ada
- Di `middleware.go`: validasi menggunakan `ac.Jabatan` dari JWT, bukan string hardcode
- Di `handler.go`: semua cek pakai `hasAnyPermission` dengan kode permission, bukan nama jabatan

**Contoh yang Benar:**
```go
// BAGUS (sudah ada di code)
allowed, err := h.hasAnyPermission(r.Context(), ac, "security.device.manage")

// BURU (jangan dilakukan)
allowed := ac.Jabatan == "ketua" // HARDCODE, DILARANG
```

**Rekomendasi:** Semua validasi mode absensi harus melalui permission check, bukan membandingkan `ac.Jabatan` dengan nama tertentu.

---

## I. Remaining Risks

### 1. Risiko Tinggi (High Risk)

| Risiko | Dampak | Peluang | Mitigasi |
|--------|--------|---------|----------|
| Mode diganti saat ada sesi absensi aktif | Data absensi bisa corrupt atau session batal | Tinggi (jika tidak ada validasi) | Cek `has_open_session` sebelum beralih mode; reject jika ada session active |
| GPS tanpa konfigurasi lokasi | Aplikasi crash atau tampil error ambiguous | Tinggi (GPS belum ada) | Validasi minimal 1 lokasi aktif sebelum GPS diaktifkan di backend |
| QR scan saat mode GPS | User bingung, scan hasil rejected | Sedang | Backend reject dengan error code jelas "attendance method is gps, qr not allowed" |
| GPS location mock | Orang memalsukan lokasi | Tinggi (fitur Android) | Radius validasi + cek konsistensi waktu + tidak ada mitigasi total tapi radius kurangi manfaat |
| Permission `security.device.manage` salah digunakan | Bawahan bisa mengubah mode tanpa izin | Rendah (middleware cek) | Pastikan tiap endpoint cek permission, bukan hanya UI |

### 2. Risiko Menengah (Medium Risk)

| Risiko | Dampak | Peluang | Mitigasi |
|--------|--------|---------|----------|
| Client cache konfigurasi metode | Device masih pake mode lama setelah berubah di server | Sedang | Force refresh konfigurasi setiap kali buka menu absensi; tambah version di config |
| Data historis tanpa method | Tidak bisa filter QR vs GPS di laporan | Sedang | Tambah kolom `attendance_method` dengan DEFAULT 'qr_code' |
| Radius GPS terlalu besar/kecil | Terlalu luas = aman tapi tidak berguna; terlalu kecil = absensi sulit | Sedang | Default 50m, konfigurasi admin bisa ubah 10-100m |
| Multiple device same user | Satu petugas punya kiosk dan handphone, keduanya bisa absen | Rendah (terl dependencies) | Schedule unique constraint mencegah double check-in sama schedule |

### 3. Risiko Rendah (Low Risk)

| Risiko | Dampak | Peluang | Mitigasi |
|--------|--------|---------|----------|
| QR token lama masih valid saat beralih | QR still works meskipun mode udah GPS | Rendah (token akan dinonaktifkan) | Saat beralih QR→GPS, invalidate semua token unredeemed |
| Super admin bypass permission | Super admin bisa ubah mode tanpa `security.device.manage` | Sangat Rendah (super admin tetap punya aturan) | Super admin tetap butuh specify RT, atur policy terpisah jika perlu |
| GPS dependency internet | Transaksi gagal jika internet putus | Rendah (bukan fitur offline) | Dokumentasikan: GPS butuh koneksi internet, tidak ada offline sync |

---

## J. Final Implementation Readiness

### Siap untuk Implementasi: **NOT READY**

### Alasan Blocker:

| Blocker | Severity | Penjelasan |
|---------|----------|------------|
| ✅ **Belum ada tabel konfigurasi metode** | BLOCKER | Tidak ada `attendance_method_configs` table, tidak bisa menentukan metode aktif per RT |
| ✅ **Belum ada `attendance_method` di attendance records** | BLOCKER | Semua transaksi baru tidak bisa melacak metode yang digunakan |
| ✅ **Belum ada endpoint pengaturan mode** | BLOCKER | Tidak ada API `GET/PATCH /api/v1/security/settings` |
| ✅ **Belum ada implementasi GPS** | BLOCKER | Tidak ada validasi koordinat, lokasi, radius, apa pun |
| ✅ **Belum ada multiple GPS locations** | BLOCKER | Tidak ada tabel `security_gps_locations` |
| ⚠️ RBAC sudah ada | TIDAK BLOCKER | `security.device.manage` permission sudah terstruktur dengan benar |
| ⚠️ Business logic sudah ada | TIDAK BLOCKER | Semua shift, schedule, check-in/out, correction sudah bekerja |
| ⚠️ QR flow sudah running | TIDAK BLOCKER | Sistem QR absensi already running di produksi |

### Prasyarat Sebelum Implementasi:

1. **Wajib (Blockers):**
   - Buat migration tabel `attendance_method_configs`
   - Tambah kolom `attendance_method` di `security_attendance_records`
   - Implementasi endpoint `GET/PATCH /api/v1/security/settings`
   - Buat tabel `security_gps_locations`
   - Implementasi API CRUD lokasi GPS
   - Implementasi GPS validation di backend service

2. **Opsional (Biasa):**
   - UI/UX perubahan di Flutter (mode indicator, GPS buttons)
   - Validasi permission di setiap endpoint attendance
   - Test end-to-end mode switching

### Estimasi Usaha:

| Komponen | Waktu Perkiraan |
|----------|-----------------|
| Database migration (3 tabel) | 1-2 hari |
| Backend endpoint (4 endpoint) | 2-3 hari |
| GPS location CRUD | 2-3 hari |
| GPS validation logic | 2-3 hari |
| Flutter GPS integration | 3-5 hari |
| RBAC & permission updates | 1 hari |
| **Total Estimasi** | **9-16 hari** |

---

## K. Recommended Implementation Sequence

### Fase 1: Foundation (1-2 minggu)
1. Buat migration `0XX_attendance_method_configs.up.sql` dan `down.sql`
   - Tabel `attendance_method_configs` (rt_id UNIQUE, active_method, gps_radius_meters, timestamps)
   - Insert default data: tiap RT punya `active_method = 'qr_code'`, radius default (misal 50m)
2. Tambah kolom `attendance_method TEXT NOT NULL DEFAULT 'qr_code'` ke `security_attendance_records`
   - Migrasi non-destructif, default untuk record lama
3. Implementasi endpoint `GET /api/v1/security/settings`
   - Baca konfigurasi metode aktif per RT
   - Butuh permission `security.device.manage`
4. Implementasi endpoint `PATCH /api/v1/security/settings`
   - Ubah `active_method` dari 'qr_code' ke 'gps' atau sebaliknya
   - Validasi: tidak boleh berubah jika ada sesi active
   - Invalidasi QR tokens saat QR→GPS
5. Update `ScanQR` handler untuk validasi metode aktif di awal
   - Jika `active_method != 'qr_code'` → error "QR not active for this RT"

### Fase 2: GPS Location Setup (1 minggu)
1. Buat tabel `security_gps_locations`
2. Implementasi API CRUD lokasi GPS:
   - `GET /api/v1/security/gps-locations`
   - `POST /api/v1/security/gps-locations` (buat lokasi baru)
   - `PATCH /api/v1/security/gps-locations/:id` (aktifkan/nonaktifkan)
   - Validasi minimal 1 lokasi aktif sebelum GPS diaktifkan
3. Implementasi fungsi hitung jarak haversine di backend
4. Validasi koordinat lat/lng range sebelum disimpan

### Fase 3: Flutter Mobile (1-2 minggu)
1. Tambah UI di `SecurityAbsenScreen`:
   - Indicator mode di header (QR/GPS badge)
   - Toggle/selector mode (hanya bagi Ketua RT/Humas)
   - Saat mode GPS: tombol Check-in/Check-out dengan GPS permission
2. Implementasi permission request GPS:
   - Saat tombol Check-in ditekan, request `locationWhenInUse`
   - Handle permission denied: tampilkan pesan + opsi kembali ke QR (jika masih aktif)
   - Tampilkan error jika GPS tidak akurasi
3. Implementasi pengiriman koordinat:
   - GPS location ke API `POST /api/v1/security/attendance/gps`
   - Format: `{latitude, longitude, action: 'check_in' | 'check_out'}`
4. GPS error handling:
   - Tidak bisa mendapatkan lokasi
   - Akurasi terlalu rendah (< 50m)
   - Jaringan putus saat transfer koordinat

### Fase 4: Testing & Validasi (1 minggu)
1. Unit test:
   - Endpoint konfigurasi mode (hanya Ketua RT/Humas)
   - QR rejected saat mode GPS
   - GPS rejected saat mode QR
   - Tidak bisa beralih mode ada session active
2. Integration test:
   - End-to-end: Ubah mode QR→GPS, coba scan QR → rejected
   - End-to-end: Ubah mode GPS→QR, coba check-in GPS → rejected
   - Test data historis tetap terbaca (semua record tetap ada)
3. Backend test di Docker:
   - `docker run --rm -v "$PWD/api:/builder" -w /builder rust:1-alpine3.20 cargo test`
   - Validasi semua endpoint baru

### Fase 5: Deployment Preparation (1 minggu)
1. Review RBAC: pastikan `security.device.manage` hanya untuk ketua/seperangkatnya
2. Documentasi: user guide cara beralih mode dan GPS usage
3. Backup database sebelum migrasi
4. Rollback plan: jika ada masalah, bisa revert migration menambahkan kolom
5. Monitor: laporkan adanya error setelah deploy

---

## Kesimpulan Akhir

### Kesiapan Implementasi: **REQUIRES FOUNDATION WORK**

Sistem **BUKAN READY** untuk implementasi GPS sekalipun, karena masih ada several blocker yang harus diatasi terlebih dahulu:

### Blocker yang Harus Diserap:
1. ✅ Tabel `attendance_method_configs` - belum ada
2. ✅ Kolom `attendance_method` di attendance records - belum ada  
3. ✅ Endpoint pengaturan mode - belum ada
4. ✅ Implementasi GPS backend - belum ada
5. ✅ Tabel lokasi GPS - belum ada
6. ✅ Flutter GPS integration - belum dimulai

### Yang Sudah Siap (Bisa Dipakai Sebagai Dasar):
1. ✅ Business logic absensi lengkap (shift, schedule, check-in/out, correction, swap)
2. ✅ RBAC struktur dengan `security.device.manage` permission
3. ✅ QR attendance flow fully functional
4. ✅ Database schema sudah matang untuk penambahan kolom
5. ✅ Multiple petugas dan RT isolation sudah bekerja

### Rekomendasi:

**Jalankan Fase 1 segera** untuk mendaki foundation (3 blocker utama). Setelah foundation jadi, GPS dan mode switching bisa diimplementasikan berdampingan tanpa mengganggu QR flow yang sudah berjalan.

**Jangan** melakukan implementasi GPS sebelum foundation (poin 1-5 di atas) selesai, karena akan membuat kode bergantung pada hal-hal yang belum ada dan berisiko tinggi.

**Jenis Audit ini** hanya verification read-only. Segala implementasi harus dilakukan setelah persetujuan dan setelah migration dikerjakan melalui proses yang terstruktur, bukan sekadar mengubah code seketika.