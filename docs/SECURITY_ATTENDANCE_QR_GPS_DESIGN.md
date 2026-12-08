# Security Attendance — QR & GPS
## Technical Specification, Architecture & Implementation Plan

**Project:** Social Finance — Urena  
**Module:** Keamanan → Absensi  
**Document Type:** Technical Design Specification  
**Status:** DESIGN BASELINE — NOT YET APPROVED FOR IMPLEMENTATION  
**Version:** 1.0  
**Scope:** Backend, Database, API, Mobile, Authorization, Transaction Safety, Testing

---

# 1. Executive Summary

Dokumen ini mendefinisikan rancangan pengembangan fitur Absensi Keamanan dengan dua metode yang dapat dipilih oleh pengelola RT:

1. QR Code Attendance.
2. GPS Location Attendance.

Kedua metode merupakan alternatif yang saling eksklusif. Setiap RT hanya boleh menggunakan satu metode absensi aktif pada satu waktu.

Metode awal sistem adalah QR Code agar perilaku aplikasi yang sudah berjalan tetap dipertahankan.

Apabila pengelola RT mengubah metode menjadi GPS, petugas keamanan menggunakan GPS untuk melakukan check-in dan check-out melalui akun masing-masing.

Fitur GPS tidak menggunakan QR token, tidak memiliki fallback otomatis ke QR, dan tidak mengubah identitas petugas yang sedang login.

Prinsip utama implementasi:

- Backend menjadi sumber kebenaran metode absensi.
- Satu metode aktif untuk setiap RT.
- Seluruh attendance write menggunakan protokol transaction locking bersama.
- Riwayat absensi lama harus tetap utuh.
- Pengelolaan konfigurasi menggunakan permission yang sudah tersedia.
- Seluruh operasi dibatasi berdasarkan RT scope.
- Implementasi GPS tidak boleh merusak sistem QR yang sudah berjalan.

## 1.1 Objectives

- Memungkinkan pengelola memilih QR atau GPS.
- Memungkinkan beberapa lokasi GPS aktif pada satu RT.
- Memvalidasi posisi petugas berdasarkan radius lokasi.
- Memvalidasi kualitas dan umur data GPS.
- Mempertahankan proses check-in, check-out, jadwal, shift, keterlambatan, dan riwayat absensi yang sudah ada.
- Menjamin pergantian metode tidak menyebabkan race condition.
- Mempertahankan kompatibilitas data historis.

## 1.2 Out of Scope

Fitur berikut tidak termasuk dalam rancangan ini:

- Absensi menggunakan perangkat kiosk dalam mode GPS.
- Absensi GPS offline yang kemudian disinkronkan sebagai absensi resmi.
- Penggunaan QR token untuk validasi GPS.
- Otomatis berpindah metode ketika GPS gagal.
- Menggunakan akun petugas lain untuk melakukan absensi.
- Penghapusan riwayat absensi lama.
- Penggantian keseluruhan modul QR yang sudah berjalan.

---

# 2. Existing System Audit

Bagian ini mencatat kondisi berdasarkan laporan inspeksi repository yang diberikan selama audit Bagian 1–5.

Catatan: referensi file dan baris di bawah merupakan bukti dari laporan coding agent. Referensi tersebut harus dicocokkan kembali dengan source code aktual ketika implementasi dimulai.

## 2.1 Existing Database

Tabel yang dilaporkan sudah tersedia:

| Table | Fungsi |
|---|---|
| `users` | Identitas pengguna |
| `rts` | Identitas RT |
| `user_rt_memberships` | Relasi pengguna dengan RT dan jabatan |
| `security_attendance_records` | Riwayat absensi |
| `security_qr_tokens` | Token QR absensi |
| `security_shift_configs` | Konfigurasi waktu shift |
| `security_schedules` | Jadwal petugas |
| `security_devices` | Perangkat kiosk |

Migrasi yang dilaporkan:

| Migration | Keterangan |
|---|---|
| `001_initial.up.sql` | Membuat tabel `users` |
| `077_security_attendance.up.sql` | Membuat tabel `rts`, `user_rt_memberships`, dan komponen keamanan/absensi |

Temuan struktur:

- `users.id` merupakan UUID primary key.
- `rts.id` merupakan UUID primary key.
- `user_rt_memberships` memiliki `rt_id`, `user_id`, `jabatan`, dan `is_active`.
- Membership menghubungkan pengguna dengan RT.
- Jabatan disimpan pada membership, bukan pada tabel users.

Relasi yang dilaporkan:

- `user_rt_memberships.rt_id` → `rts.id`, `ON DELETE CASCADE`.
- `user_rt_memberships.user_id` → `users.id`, `ON DELETE CASCADE`.
- `rts.created_by` → `users.id`, `ON DELETE RESTRICT`.

## 2.2 Existing QR Attendance Architecture

Fungsi utama yang dilaporkan:

`ConsumeQRAndRecordAttendance`

Lokasi yang dilaporkan:

`backend/internal/security/repository.go`

Referensi yang pernah dilaporkan: sekitar baris 1656.

QR attendance menggunakan beberapa mekanisme locking:

1. `FOR UPDATE OF q` pada QR token.
2. `FOR UPDATE OF s` pada schedule.
3. `pg_advisory_xact_lock` berdasarkan officer, schedule, dan tanggal.
4. `FOR UPDATE` pada attendance record.

Pemeriksaan status absensi dilakukan dalam transaksi.

QR token dilaporkan memiliki:

- TTL sekitar 45 detik.
- Mekanisme single use.
- Status penggunaan token melalui `used_at`.

**Implikasi desain:**

Mekanisme QR yang ada harus dipertahankan, tetapi perlu diintegrasikan ke protokol sinkronisasi RT bersama ketika GPS diperkenalkan.

QR tidak boleh menjadi jalur khusus yang dapat melewati pemeriksaan metode aktif.

## 2.3 Existing RBAC

Permission yang dilaporkan tersedia:

`security.device.manage`

Sumber yang dilaporkan:

- `backend/migrations/077_security_attendance.up.sql`, sekitar baris 248–267.
- `backend/internal/auth/models.go`
- `backend/internal/auth/middleware.go`

Permission harus tetap diproses melalui mekanisme resolver yang berlaku.

Jangan mengganti permission resolver dengan pemeriksaan jabatan hardcoded.

Pemeriksaan RT scope tetap wajib, termasuk untuk SuperAdmin.

## 2.4 Existing Limitations

Berdasarkan audit:

- Belum ada GPS attendance implementation.
- Belum ada tabel lokasi GPS.
- Belum ada konfigurasi metode absensi per RT.
- Belum ada kolom `attendance_method`.
- Belum ada GPS attendance API.
- Belum ada GPS location management API.
- Belum ada GPS mobile attendance flow.
- Belum ada protokol lock bersama untuk method switching.

Semua komponen tersebut merupakan pekerjaan baru, bukan fitur yang sudah tersedia.

---

# 3. Functional Requirements

## 3.1 Attendance Method

Setiap RT hanya memiliki satu metode aktif.

Nilai yang diperbolehkan:

- `qr_code`
- `gps`

Metode default:

`qr_code`

Konfigurasi metode disimpan di backend dan menjadi sumber kebenaran seluruh aplikasi.

Mobile tidak boleh menentukan metode aktif sendiri.

## 3.2 QR Mode

Jika metode RT adalah `qr_code`:

- Menu Absensi menampilkan alur QR yang sudah berjalan.
- QR scanner digunakan sebagaimana mekanisme existing.
- GPS attendance endpoint menolak permintaan.
- Riwayat absensi baru mencatat metode `qr_code`.

## 3.3 GPS Mode

Jika metode RT adalah `gps`:

- Menu Absensi menampilkan GPS check-in/check-out.
- Petugas menggunakan akun masing-masing.
- GPS harus tersedia.
- Permission lokasi harus diberikan.
- Koordinat harus memenuhi validasi.
- Akurasi harus memenuhi konfigurasi RT.
- Posisi harus berada di radius salah satu lokasi aktif.
- Backend memvalidasi seluruh persyaratan sebelum mencatat absensi.
- QR attendance endpoint menolak permintaan.
- Riwayat absensi baru mencatat metode `gps`.

## 3.4 Exclusive Method

Tidak diperbolehkan:

- GPS dan QR aktif bersamaan.
- GPS gagal lalu otomatis mencoba QR.
- Mobile memilih metode yang berbeda dari konfigurasi backend.
- Endpoint metode tidak aktif tetap menerima attendance.

Jika metode aktif tidak dapat diketahui karena backend tidak tersedia, aplikasi tidak boleh menganggap metode default secara lokal untuk mengirim absensi.

## 3.5 Multiple GPS Locations

Satu RT dapat mempunyai beberapa lokasi GPS.

Contoh:

| Lokasi | Radius | Status |
|---|---:|---|
| Pos Utama | 50 m | Aktif |
| Pos Gerbang | 75 m | Aktif |
| Pos Belakang | 40 m | Nonaktif |

Angka di atas hanya ilustrasi, bukan nilai default yang sudah disetujui.

Petugas diterima apabila berada di dalam radius minimal satu lokasi aktif.

Logika:

`valid = inside(location_1) OR inside(location_2) OR ...`

Jika tidak ada lokasi aktif, RT tidak boleh menggunakan metode GPS.

---

# 4. Database Design

## 4.1 Proposed Tables

Tabel baru yang direncanakan:

1. `attendance_method_configs`
2. `security_gps_locations`

Perubahan tabel existing:

`security_attendance_records`

Penambahan kolom:

`attendance_method`

## 4.2 attendance_method_configs

Fungsi:

Menyimpan satu konfigurasi metode absensi untuk setiap RT.

Proposed schema:

| Column | Type | Constraint |
|---|---|---|
| `rt_id` | UUID | PRIMARY KEY, FK |
| `active_method` | TEXT | NOT NULL |
| `max_gps_accuracy_meters` | INTEGER | NOT NULL |
| `created_by` | UUID | NOT NULL, FK |
| `updated_by` | UUID | NULLABLE, FK |
| `created_at` | TIMESTAMPTZ | NOT NULL |
| `updated_at` | TIMESTAMPTZ | NOT NULL |

Constraint:

- `rt_id` references `rts(id)`.
- `rt_id` menjadi primary key sehingga satu RT hanya memiliki satu konfigurasi.
- `active_method` hanya menerima `qr_code` atau `gps`.
- `max_gps_accuracy_meters` harus bernilai positif.
- `created_by` menggunakan `ON DELETE RESTRICT`.
- `updated_by` boleh nullable dengan `ON DELETE SET NULL`.

Nilai awal `active_method` adalah `qr_code`.

Tidak boleh membuat dua konfigurasi untuk RT yang sama.

## 4.3 security_gps_locations

Fungsi:

Menyimpan lokasi absensi GPS per RT.

Proposed schema:

| Column | Type | Constraint |
|---|---|---|
| `id` | UUID | PRIMARY KEY |
| `rt_id` | UUID | NOT NULL, FK |
| `name` | TEXT | NOT NULL |
| `latitude` | DOUBLE PRECISION | NOT NULL |
| `longitude` | DOUBLE PRECISION | NOT NULL |
| `radius_meters` | INTEGER | NOT NULL |
| `is_active` | BOOLEAN | NOT NULL |
| `created_by` | UUID | NOT NULL, FK |
| `updated_by` | UUID | NULLABLE, FK |
| `created_at` | TIMESTAMPTZ | NOT NULL |
| `updated_at` | TIMESTAMPTZ | NOT NULL |

Constraint:

- `rt_id` references `rts(id)` dengan `ON DELETE CASCADE`.
- `created_by` references `users(id)` dengan `ON DELETE RESTRICT`.
- `updated_by` boleh nullable dengan `ON DELETE SET NULL`.
- Latitude harus berada dalam rentang -90 sampai 90.
- Longitude harus berada dalam rentang -180 sampai 180.
- Radius harus lebih besar dari nol.
- Koordinat harus finite, bukan NaN atau Infinity.

Tidak ada batas maksimum radius arbitrer 500 meter.

`max_gps_accuracy_meters` tidak boleh disimpan pada tabel lokasi karena merupakan konfigurasi per RT.

## 4.4 Attendance History

Penambahan kolom:

| Column | Type | Constraint |
|---|---|---|
| `attendance_method` | TEXT | NULLABLE |

Nilai untuk record baru:

- `qr_code`
- `gps`

Kebijakan historis:

- Record lama tetap NULL.
- Tidak melakukan backfill otomatis.
- Tidak menggunakan `DEFAULT 'qr_code'`.
- Backend wajib mengisi metode pada setiap record absensi baru.

Metode harus berasal dari konfigurasi backend yang dibaca setelah synchronization lock diperoleh.

Koreksi absensi tidak boleh mengubah metode historis tanpa alasan dan mekanisme audit yang sah.

## 4.5 Configuration Provisioning

Setiap RT harus mempunyai satu row pada `attendance_method_configs`.

Pembuatan row dilakukan ketika RT dibuat atau melalui provisioning yang aman.

Ketentuan:

- Jangan mengandalkan `SELECT ... FOR UPDATE` terhadap row yang belum ada.
- Provisioning harus memastikan row tersedia.
- Gunakan transaksi.
- Gunakan mekanisme unique constraint untuk mencegah duplikasi.
- Jangan membuat actor sistem palsu untuk mengisi `created_by`.
- Jika actor tidak tersedia, kebijakan provisioning harus ditetapkan terlebih dahulu.

## 4.6 Migration Strategy

Nomor migrasi harus ditentukan dari repository aktual saat implementasi.

Jangan mengasumsikan nomor migrasi 080 atau 082.

Urutan konseptual:

1. Menambahkan `attendance_method` nullable.
2. Membuat `attendance_method_configs`.
3. Membuat `security_gps_locations`.
4. Membuat index dan constraint.
5. Menyiapkan provisioning konfigurasi RT.

Pemisahan migration boleh dilakukan apabila diperlukan untuk keamanan deployment dan kemudahan rollback.

Migration tidak boleh menghapus data historis.

Rollback:

- Jangan menghapus attendance records.
- Jangan menghapus riwayat absensi.
- Jangan melakukan rollback destruktif terhadap data lokasi yang sudah dibuat pengguna.
- Operasi downgrade yang menghilangkan kolom atau tabel berisi data harus diperlakukan sebagai operasi manual dengan backup dan persetujuan eksplisit.
- Jangan menjalankan migration di production tanpa persetujuan.

---

# 5. Backend Architecture

## 5.1 Target Architecture

QR dan GPS harus menggunakan adapter validasi masing-masing, tetapi masuk ke satu attendance business flow.

Diagram:

```text
                 Mobile Application
                         |
                         v
                Security Attendance API
                         |
             +-----------+-----------+
             |                       |
             v                       v
          QR Adapter             GPS Adapter
             |                       |
       Validate QR Token       Validate GPS Fix
             |                       |
             v                       v
        QR Context             GPS Context
             |                       |
             +-----------+-----------+
                         |
                         v
              Attendance Business Flow
                         |
              RT Configuration Lock
                         |
                         v
              Attendance State Logic
                         |
             +-----------+-----------+
             |                       |
             v                       v
        Schedule / Shift        Attendance Record
             |                       |
             +-----------+-----------+
                         |
                         v
                    PostgreSQL
```

## 5.2 Adapter Responsibilities

QR Adapter:

- Memvalidasi token.
- Memeriksa TTL.
- Memeriksa single-use.
- Mengonsumsi token sesuai transaksi.
- Menghasilkan konteks absensi yang valid.

GPS Adapter:

- Memvalidasi koordinat.
- Memvalidasi accuracy.
- Memvalidasi umur GPS fix.
- Memeriksa lokasi aktif.
- Menghitung jarak.
- Menghasilkan konteks absensi yang valid.

GPS Adapter tidak boleh memanggil QR token validation.

## 5.3 Shared Attendance Business Flow

Business flow bersama bertanggung jawab atas:

- Identitas officer.
- RT membership.
- Jadwal petugas.
- Shift.
- Check-in/check-out state.
- Duplicate attendance prevention.
- Lateness.
- Attendance history.
- Status dan aturan existing.
- Penyimpanan metode absensi.

Jangan membuat implementasi GPS yang menduplikasi seluruh logika QR.

Tujuan pemisahan adapter adalah agar validasi sumber kehadiran berbeda, sedangkan aturan absensi tetap konsisten.

## 5.4 Server-Side Identity

Server menentukan:

- `user_id` dari authentication context.
- `rt_id` dari membership dan scope yang valid.
- `attendance_method` dari konfigurasi RT.
- Attendance state dari database.

Client tidak boleh menjadi sumber kebenaran untuk:

- `user_id`
- `rt_id`
- `attendance_method`
- Attendance status
- Lateness
- Final attendance timestamp

---

# 6. Transaction Locking Architecture

Bagian ini merupakan salah satu komponen paling kritis.

## 6.1 Common RT Configuration Lock

Setiap operasi yang dapat mengubah atau menggunakan state metode absensi harus mengunci row yang sama di:

`attendance_method_configs`

Contoh:

```sql
SELECT rt_id, active_method, max_gps_accuracy_meters
FROM attendance_method_configs
WHERE rt_id = $1
FOR UPDATE;
```

Contoh di atas merupakan rancangan, bukan implementasi existing.

Lock harus berada di dalam transaksi dan ditahan sampai commit atau rollback.

## 6.2 Operations Requiring the Lock

| Operation | Common RT Lock |
|---|---|
| QR check-in | Required |
| QR check-out | Required |
| GPS check-in | Required |
| GPS check-out | Required |
| Attendance correction create | Required |
| Attendance correction decide | Required |
| Method switching | Required |
| GPS location create | Required |
| GPS location update | Required |
| GPS location deactivate | Required |
| GPS location delete | Required |

Setiap jalur harus mematuhi protokol yang sama.

Lock QR token, schedule, attendance record, atau correction record yang sudah ada tetap diperlukan sesuai kebutuhan.

Common RT lock tidak menggantikan semua row-level lock yang lain.

## 6.3 Locking Sequence

Rancangan urutan lock global:

1. RT configuration row.
2. GPS location rows yang relevan, jika operasi membutuhkannya.
3. QR token row, jika operasi QR membutuhkannya.
4. Schedule rows dalam urutan ID yang konsisten.
5. Advisory lock sesuai identitas officer, schedule, dan tanggal.
6. Attendance/correction rows dalam urutan ID yang konsisten.
7. Commit.

Semua jalur yang saling berinteraksi harus mengikuti urutan global yang sama.

Jika implementasi existing QR memiliki urutan berbeda, refactor harus dilakukan dengan hati-hati agar tidak memperkenalkan deadlock.

## 6.4 Attendance Transaction

Alur check-in/check-out:

```text
BEGIN
  |
  v
Lock RT configuration row
  |
  v
Read active_method
  |
  v
Validate requested adapter matches active_method
  |
  v
Validate officer identity and RT scope
  |
  v
Validate schedule and shift
  |
  v
Validate check-in/check-out state
  |
  v
Lock required attendance rows
  |
  v
Insert/update attendance record
  |
  v
COMMIT
```

Jika salah satu validasi gagal:

`ROLLBACK`

Tidak boleh ada attendance record resmi yang tersimpan apabila validasi metode atau lokasi gagal.

## 6.5 Method Switching Transaction

Alur pergantian metode:

```text
BEGIN
  |
  v
Authorize permission and RT scope
  |
  v
Lock RT configuration row
  |
  v
Read current method
  |
  v
Check whether an open attendance session exists
  |
  v
If open session exists: ROLLBACK
  |
  v
Validate target method prerequisites
  |
  v
Invalidate unused QR tokens if switching to GPS
  |
  v
Update active_method
  |
  v
COMMIT
```

Idempotency check harus dilakukan setelah lock diperoleh.

Tidak boleh memeriksa metode lama sebelum transaksi lalu menggunakan hasil tersebut untuk memutuskan perubahan tanpa membaca ulang setelah lock.

Pergantian metode ditolak apabila ada sesi check-in yang belum check-out.

## 6.6 Location Management Transaction

Semua operasi lokasi GPS harus mengunci konfigurasi RT terlebih dahulu.

Jika GPS sedang aktif:

- Lokasi aktif terakhir tidak boleh dinonaktifkan.
- Lokasi aktif terakhir tidak boleh dihapus.
- Pengubahan koordinat/radius harus divalidasi secara atomik.
- Tidak boleh terjadi kondisi GPS aktif tanpa lokasi aktif.

Jika ingin menonaktifkan seluruh lokasi:

1. Pindahkan RT ke QR terlebih dahulu.
2. Pastikan tidak ada sesi absensi terbuka.
3. Baru izinkan seluruh lokasi dinonaktifkan.

## 6.7 Race Condition Protection

Skenario A — Attendance memperoleh lock terlebih dahulu:

- Attendance menyelesaikan transaksi.
- Method switching menunggu.
- Setelah lock diperoleh, method switching memeriksa sesi terbuka.
- Jika sesi terbuka, switching ditolak.

Skenario B — Method switching memperoleh lock terlebih dahulu:

- Switching memperbarui metode.
- Attendance menunggu.
- Setelah lock diperoleh, attendance membaca metode baru.
- Endpoint metode lama ditolak.

Dengan syarat seluruh jalur write menggunakan protokol lock yang sama, transaksi attendance dari metode lama tidak dapat berhasil setelah switching selesai.

## 6.8 Open Session Definition

Sesi terbuka adalah record attendance yang memiliki check-in valid tetapi belum memiliki check-out.

Pemeriksaan harus menggunakan aturan bisnis existing dan mencakup semua sesi yang dianggap aktif oleh sistem.

Jangan hanya memeriksa sesi berdasarkan hari kalender apabila sistem mengizinkan shift lintas tengah malam.

---

# 7. Authorization & RT Isolation

## 7.1 Management Permission

Pengelolaan konfigurasi metode dan lokasi GPS menggunakan permission:

`security.device.manage`

Permission harus diperiksa melalui resolver yang sudah tersedia.

Tidak boleh membuat aturan baru berdasarkan string jabatan seperti:

```text
if role == "ketua"
```

kecuali aturan tersebut memang bagian dari resolver resmi dan diverifikasi.

## 7.2 Required Authorization

Operasi berikut memerlukan permission management:

- Melihat konfigurasi pengelolaan metode.
- Mengubah metode aktif.
- Mengubah GPS accuracy threshold.
- Membuat lokasi GPS.
- Mengubah lokasi GPS.
- Mengaktifkan lokasi.
- Menonaktifkan lokasi.
- Menghapus atau mengarsipkan lokasi.

## 7.3 Attendance Authorization

Petugas keamanan:

- Menggunakan akun masing-masing.
- Hanya melakukan absensi untuk dirinya sendiri.
- Tidak boleh mengirim `officer_id` untuk mewakili petugas lain.
- Tidak boleh menentukan RT secara bebas dari request.
- Harus memiliki membership aktif yang sesuai.

## 7.4 SuperAdmin

SuperAdmin tidak boleh otomatis dianggap mempunyai akses lintas RT tanpa batas.

Setiap operasi tetap harus mempunyai RT target yang eksplisit dan valid.

Kebijakan apakah SuperAdmin dapat mengatur metode RT tanpa kehadiran Ketua RT merupakan keputusan produk yang harus disetujui sebelum implementasi.

Setiap tindakan administratif harus memiliki audit trail yang mencatat actor, target RT, tindakan, dan waktu.

## 7.5 RT Isolation

Backend harus memastikan:

- Lokasi GPS hanya dapat diakses dalam RT yang berwenang.
- Config tidak dapat dibaca atau diubah lintas RT.
- Attendance tidak dapat ditulis untuk RT lain.
- GPS location ID dari RT lain ditolak.
- ID yang dikirim client tidak menggantikan pemeriksaan authorization.

---

# 8. GPS Validation Design

## 8.1 GPS Input

Client mengirimkan:

- Latitude.
- Longitude.
- Horizontal accuracy.
- GPS fix timestamp.
- Action: `check_in` atau `check_out`.

Server menerima data sebagai input tidak tepercaya.

## 8.2 Coordinate Validation

Latitude:

`-90 <= latitude <= 90`

Longitude:

`-180 <= longitude <= 180`

Kedua nilai harus:

- Numeric.
- Finite.
- Tidak NaN.
- Tidak Infinity.

## 8.3 Accuracy Validation

Accuracy harus bernilai valid dan positif.

Syarat:

`reported_accuracy <= max_gps_accuracy_meters`

Nilai threshold berada di konfigurasi RT.

Jangan menyimpan threshold tersebut di setiap lokasi GPS.

## 8.4 Stale GPS Fix

Server harus menolak GPS fix yang terlalu lama.

Perbandingan:

`server_received_at - gps_fix_timestamp`

Batas umur GPS fix harus berupa konfigurasi kebijakan yang terdokumentasi.

Nilai maksimum umur fix dan toleransi timestamp masa depan masih perlu ditentukan.

Jangan mengandalkan jam perangkat sebagai satu-satunya sumber waktu.

## 8.5 Haversine Distance

Jarak dihitung antara koordinat perangkat dan koordinat lokasi.

Rumus:

```text
a = sin²(Δφ/2)
  + cos(φ1) × cos(φ2) × sin²(Δλ/2)

c = 2 × atan2(√a, √(1-a))

distance = R × c
```

Dengan:

- `φ` = latitude dalam radian.
- `λ` = longitude dalam radian.
- `R` = radius bumi sekitar 6,371,000 meter.

Penerimaan:

`distance <= radius_meters`

Jika ada beberapa lokasi aktif, satu lokasi yang valid sudah cukup.

## 8.6 Mock Location

Mock-location detection bukan jaminan anti-spoofing mutlak.

Mitigasi yang dapat diterapkan:

- Memeriksa mock-location indicators yang tersedia di platform.
- Memeriksa accuracy.
- Memeriksa umur GPS fix.
- Mencatat metadata validasi.
- Mendeteksi anomali perpindahan posisi.
- Mencatat hasil validasi untuk investigasi.

Jangan menyatakan bahwa GPS dapat menjamin lokasi fisik perangkat secara absolut.

## 8.7 GPS Failure Policy

Jika:

- Permission lokasi ditolak.
- GPS tidak tersedia.
- Koordinat tidak valid.
- Accuracy tidak memenuhi syarat.
- GPS fix sudah stale.
- Posisi berada di luar semua radius.
- Tidak ada lokasi aktif.
- Metode RT bukan GPS.

Maka attendance GPS ditolak.

Tidak ada fallback ke QR.

---

# 9. API Design

Seluruh endpoint menggunakan authentication dan authorization middleware yang sesuai.

Prefix:

`/api/v1/security`

## 9.1 Attendance Settings

### GET /settings

Mengambil konfigurasi absensi RT.

Response konseptual:

```json
{
  "active_method": "qr_code",
  "max_gps_accuracy_meters": null,
  "rt_id": "server-resolved-rt-id"
}
```

Nilai RT harus berasal dari scope yang sudah divalidasi.

### PATCH /settings/method

Mengubah metode aktif.

Request:

```json
{
  "active_method": "gps"
}
```

Server harus:

- Memeriksa permission.
- Memeriksa RT scope.
- Mengunci config row.
- Memeriksa sesi terbuka.
- Memastikan lokasi aktif tersedia apabila target GPS.
- Menginvalidasi QR token yang belum digunakan apabila berpindah ke GPS.
- Memperbarui konfigurasi secara atomik.

### PATCH /settings/gps-accuracy

Mengubah threshold accuracy GPS.

Request:

```json
{
  "max_gps_accuracy_meters": 10
}
```

Nilai 10 hanya contoh, belum merupakan keputusan final.

## 9.2 GPS Location Management

### GET /gps-locations

Mengambil lokasi GPS dalam RT scope.

### POST /gps-locations

Membuat lokasi GPS.

Request:

```json
{
  "name": "Pos Utama",
  "latitude": -6.200000,
  "longitude": 106.816666,
  "radius_meters": 50
}
```

### PATCH /gps-locations/{id}

Mengubah nama, koordinat, radius, atau status aktif.

### DELETE /gps-locations/{id}

Penghapusan harus mengikuti kebijakan lifecycle lokasi dan transaction locking.

Soft deactivation lebih disarankan agar riwayat pengelolaan tetap dapat diaudit.

## 9.3 GPS Attendance

### POST /attendance/gps

Request:

```json
{
  "action": "check_in",
  "latitude": -6.200000,
  "longitude": 106.816666,
  "accuracy_meters": 8.5,
  "captured_at": "2026-12-05T08:00:00+07:00"
}
```

Response konseptual:

```json
{
  "success": true,
  "attendance_method": "gps",
  "action": "check_in",
  "distance_meters": 12.4,
  "location_name": "Pos Utama",
  "attendance_status": "present"
}
```

`distance_meters` dan `location_name` berasal dari validasi server.

Jangan menerima `user_id`, `officer_id`, `rt_id`, atau `attendance_method` dari client sebagai sumber kebenaran.

## 9.4 Existing QR Endpoint

Endpoint QR yang sudah ada harus dimodifikasi agar:

- Memperoleh common RT lock.
- Membaca metode aktif setelah lock.
- Menolak request jika metode aktif adalah GPS.
- Tetap mempertahankan validasi QR token.
- Menyimpan `attendance_method = qr_code` pada record baru.

## 9.5 HTTP Status

| Status | Penggunaan |
|---|---|
| 200 | Request berhasil |
| 201 | Resource berhasil dibuat |
| 400 | Payload tidak valid |
| 401 | Tidak terautentikasi |
| 403 | Permission atau RT scope ditolak |
| 404 | Resource tidak ditemukan dalam scope |
| 409 | Metode salah, sesi terbuka, atau konflik state |
| 422 | Validasi GPS atau attendance gagal |
| 500 | Internal server error |

Detail error harus konsisten dengan format API existing.

Jangan mengembalikan informasi internal database kepada client.

---

# 10. Mobile Application Design

## 10.1 Method Fetching

Saat membuka menu Absensi:

1. Ambil konfigurasi dari backend.
2. Tampilkan loading.
3. Periksa metode aktif.
4. Render UI sesuai metode.
5. Jika gagal mengambil konfigurasi, jangan menebak metode.

## 10.2 QR UI

Jika `active_method = qr_code`:

- Tampilkan QR scanner existing.
- Pertahankan perilaku dan desain yang sudah ada.
- Jangan tampilkan GPS attendance sebagai alternatif aktif.

## 10.3 GPS UI

Jika `active_method = gps`:

- Tampilkan status lokasi.
- Tampilkan indikator GPS accuracy.
- Tampilkan status apakah perangkat berada dalam radius lokasi aktif.
- Tampilkan tombol check-in/check-out berdasarkan status attendance.
- Tampilkan nama lokasi yang tervalidasi oleh backend.

Mobile tidak boleh memutuskan bahwa absensi berhasil hanya berdasarkan perhitungan lokal.

Backend tetap menjadi penentu hasil akhir.

## 10.4 GPS Permission Handling

Tangani kondisi:

- Permission belum diminta.
- Permission ditolak.
- Permission ditolak permanen.
- Location service nonaktif.
- GPS acquisition timeout.
- Accuracy buruk.
- GPS fix stale.
- Jaringan tidak tersedia.
- Backend menolak posisi.

Jika permission ditolak, berikan instruksi kepada pengguna untuk mengaktifkan permission.

Jangan berpindah otomatis ke QR.

## 10.5 Attendance State

UI harus mengikuti state dari backend:

- Belum check-in.
- Sudah check-in.
- Sudah check-out.
- Tidak memiliki jadwal.
- Tidak memenuhi syarat attendance.

Jangan menyimpan status resmi hanya berdasarkan state lokal.

## 10.6 Account Isolation

Attendance request harus menggunakan akun yang sedang login.

Jangan menyediakan pilihan identitas petugas untuk melakukan attendance atas nama pengguna lain.

---

# 11. Audit Logging

Setiap operasi konfigurasi harus dapat ditelusuri.

Minimal informasi:

- Actor user ID.
- Target RT ID.
- Action.
- Previous value.
- New value.
- Timestamp.
- Result.
- Reason apabila operasi ditolak.

Perubahan yang wajib dicatat:

- Method switching.
- Accuracy threshold change.
- GPS location create.
- GPS location update.
- GPS location activation.
- GPS location deactivation.
- GPS location deletion.

Jangan menyimpan password, token autentikasi, atau data sensitif lain dalam audit log.

GPS coordinates dan metadata perangkat harus mengikuti kebijakan retensi dan privasi aplikasi.

---

# 12. Testing Strategy

Testing dilaksanakan di environment development/test, bukan langsung di production.

## 12.1 Backend Unit Tests

GPS validation:

- Latitude valid.
- Longitude valid.
- Latitude di luar rentang.
- Longitude di luar rentang.
- NaN.
- Infinity.
- Accuracy memenuhi threshold.
- Accuracy melampaui threshold.
- Stale GPS fix.
- Future timestamp.
- Haversine distance.
- Tepat pada batas radius.
- Di luar radius.
- Beberapa lokasi aktif dengan OR logic.
- Tidak ada lokasi aktif.

## 12.2 Backend Integration Tests

- GPS check-in berhasil.
- GPS check-out berhasil.
- QR tetap berhasil ketika metode QR.
- QR ditolak ketika metode GPS.
- GPS ditolak ketika metode QR.
- GPS tidak mengonsumsi QR token.
- Metode baru tercatat di attendance history.
- Historical attendance tetap NULL.
- Sesi terbuka menolak method switching.
- RT isolation.
- Unauthorized configuration access.

## 12.3 Transaction Concurrency Tests

Wajib menguji race condition:

1. QR attendance bersamaan dengan QR → GPS switching.
2. GPS attendance bersamaan dengan GPS → QR switching.
3. QR check-out bersamaan dengan switching.
4. GPS check-out bersamaan dengan switching.
5. Correction bersamaan dengan switching.
6. Deaktivasi lokasi terakhir bersamaan dengan GPS attendance.
7. Perubahan radius bersamaan dengan GPS attendance.
8. Dua request attendance bersamaan untuk officer dan schedule yang sama.

Kriteria:

- Tidak ada attendance yang berhasil melalui metode lama setelah switching berhasil.
- Tidak ada dua sesi aktif yang melanggar aturan.
- Tidak ada lokasi nonaktif yang diterima.
- Tidak ada kondisi GPS aktif tanpa lokasi aktif.
- Tidak ada deadlock yang tidak ditangani.
- Tidak ada duplicate attendance akibat race condition.

## 12.4 RBAC Tests

- Ketua dengan permission yang sesuai.
- Pengguna tanpa permission.
- Security officer hanya melakukan attendance sendiri.
- Pengguna dari RT lain.
- SuperAdmin dengan RT target eksplisit.
- SuperAdmin tanpa RT scope.
- Manipulasi ID lokasi milik RT lain.

## 12.5 Flutter Tests

- Fetch method QR.
- Fetch method GPS.
- Loading.
- Backend unavailable.
- GPS permission denied.
- Location service disabled.
- Poor accuracy.
- Stale fix.
- GPS check-in.
- GPS check-out.
- Wrong method response.
- Regression QR.
- Login/logout state.
- RT/account switching.

## 12.6 Regression

Fungsi QR existing wajib tetap bekerja sesuai perilaku sebelumnya setelah seluruh perubahan selesai.

Jangan menghapus atau mengganti mekanisme QR yang masih dibutuhkan.

---

# 13. Implementation Phases

Implementasi harus dilakukan bertahap.

Setiap fase memiliki audit hasil sebelum fase berikutnya dimulai.

| Phase | Scope | Deliverable |
|---|---|---|
| 1 | Database foundation | Migration dan schema baru |
| 2 | Backend shared attendance architecture | QR/GPS adapter dan shared flow |
| 3 | Transaction synchronization | Common RT locking |
| 4 | Authorization and RT isolation | Permission dan scope enforcement |
| 5 | GPS validation and location service | Haversine dan GPS validation |
| 6 | REST API | Settings, locations, GPS attendance |
| 7 | Flutter mobile | QR/GPS exclusive UI |
| 8 | Automated validation | Unit, integration, concurrency, regression |

## Phase 1 — Database Foundation

- Verifikasi nomor migrasi berikutnya.
- Tambahkan nullable `attendance_method`.
- Buat `attendance_method_configs`.
- Buat `security_gps_locations`.
- Buat constraint dan index.
- Siapkan provisioning RT.
- Pastikan tidak ada backfill historis.

Acceptance:

- Migration dapat diterapkan pada database development.
- Existing records tetap utuh.
- RT memiliki satu konfigurasi.
- FK dan constraints valid.

## Phase 2 — Backend Shared Architecture

- Pisahkan QR adapter.
- Buat GPS adapter interface.
- Reuse shared attendance business logic.
- Pertahankan QR validation existing.
- GPS tidak menggunakan QR token.

Acceptance:

- QR behavior tetap kompatibel.
- GPS memiliki jalur validasi terpisah.
- Business rules tidak diduplikasi.

## Phase 3 — Transaction Synchronization

- Implementasikan common RT config lock.
- Integrasikan seluruh attendance write.
- Integrasikan corrections.
- Integrasikan method switching.
- Integrasikan GPS location mutations.
- Audit lock ordering.

Acceptance:

- Semua jalur mengikuti lock protocol.
- Method switching aman dari race.
- Tidak ada sesi terbuka saat pergantian metode berhasil.

## Phase 4 — Authorization

- Integrasikan permission resolver.
- Pastikan RT scope.
- Audit SuperAdmin.
- Terapkan actor identity server-side.

Acceptance:

- Tidak ada akses lintas RT tanpa kewenangan.
- Tidak ada jabatan hardcoded yang melewati resolver.

## Phase 5 — GPS Service

- Haversine.
- Accuracy validation.
- Stale fix.
- Coordinate validation.
- Multiple active locations.
- Mock-location indicators.

Acceptance:

- GPS validation deterministik.
- Hanya lokasi aktif yang dapat digunakan.

## Phase 6 — API

- Settings endpoint.
- Method switching endpoint.
- GPS locations CRUD.
- GPS attendance endpoint.
- QR endpoint method enforcement.
- Consistent errors.

Acceptance:

- Endpoint hanya menerima metode aktif.
- Server menentukan user, RT, dan method.

## Phase 7 — Flutter

- Fetch active method.
- QR exclusive UI.
- GPS exclusive UI.
- Permission handling.
- GPS acquisition.
- Check-in/check-out.
- Backend response handling.

Acceptance:

- Tidak ada fallback.
- Tidak ada offline official attendance.
- UI konsisten dengan backend.

## Phase 8 — Testing & Validation

- Unit tests.
- Integration tests.
- Concurrency tests.
- RBAC tests.
- RT isolation tests.
- QR regression.
- Flutter regression.

Acceptance:

- Semua test wajib lulus.
- Tidak ada regression QR.
- Tidak ada race condition kritis.
- Hasil audit tersedia sebelum deployment.

---

# 14. Proposed Configuration Values

Nilai berikut merupakan usulan awal, bukan keputusan final.

| Configuration | Proposed Value | Status |
|---|---:|---|
| Initial method | `qr_code` | Design decision |
| GPS accuracy threshold | 10 m | Awaiting approval |
| Default location radius | 50 m | Awaiting approval |
| GPS fix maximum age | 30 seconds | Awaiting approval |
| Future timestamp tolerance | 5 seconds | Awaiting approval |

Nilai threshold harus disesuaikan dengan kebutuhan operasional dan kualitas perangkat.

Jangan menganggap angka usulan sebagai batas permanen.

Radius lokasi tetap dapat diatur per lokasi.

Accuracy threshold tetap berada di konfigurasi RT.

---

# 15. Decisions Requiring Product Approval

Sebelum implementasi, keputusan berikut harus ditetapkan:

| Decision | Status |
|---|---|
| Default accuracy 10 m | Pending |
| Default radius 50 m | Pending |
| GPS fix maximum age 30 s | Pending |
| Future timestamp tolerance 5 s | Pending |
| SuperAdmin management without Ketua presence | Pending |
| Exact GPS audit log retention | Pending |
| Exact migration number | Verify repository at implementation |

Hal yang tidak perlu dinegosiasikan ulang:

- Tidak ada fallback QR/GPS.
- Tidak ada hybrid mode.
- Historical method tetap nullable.
- Tidak ada backfill asumtif.
- Satu metode aktif per RT.
- Multiple GPS locations diperbolehkan.
- GPS threshold berada di konfigurasi RT.
- Semua attendance writes mengikuti common RT lock.
- Server menentukan attendance method.
- RT scope wajib diperiksa.

---

# 16. Deployment & Operational Safety

Implementasi harus mengikuti tahapan:

1. Audit repository terbaru.
2. Verifikasi branch dan working tree.
3. Identifikasi migrasi terakhir.
4. Backup database dan file sebelum deployment.
5. Review migration.
6. Jalankan migration di development/test.
7. Jalankan backend tests.
8. Jalankan Flutter tests.
9. Audit perubahan QR.
10. Review concurrency dan authorization.
11. Persetujuan deployment.
12. Deployment sesuai prosedur proyek.

Jangan:

- Menjalankan migration production tanpa persetujuan.
- Menghapus data historis.
- Melakukan destructive git operation.
- Mengganti konfigurasi production secara otomatis.
- Mengubah file WIP yang tidak terkait.
- Menganggap lulus build berarti seluruh fungsi sudah tervalidasi.

Hasil audit dan test harus tersedia sebelum commit/push.

---

# 17. Definition of Done

Fitur dinyatakan selesai apabila seluruh kriteria berikut terpenuhi.

## Database

- [ ] Satu konfigurasi metode per RT.
- [ ] Default QR.
- [ ] GPS locations mendukung multiple active locations.
- [ ] Radius per lokasi.
- [ ] Accuracy threshold per RT.
- [ ] Historical attendance tetap utuh.
- [ ] Tidak ada backfill asumtif.

## Backend

- [ ] QR adapter tetap berfungsi.
- [ ] GPS adapter berfungsi.
- [ ] Shared attendance business flow.
- [ ] Server menentukan method.
- [ ] Tidak ada QR token dependency pada GPS.
- [ ] Method switching transaction-safe.

## Security

- [ ] Permission resolver digunakan.
- [ ] RT scope ditegakkan.
- [ ] Security officer hanya attendance sendiri.
- [ ] SuperAdmin policy diterapkan sesuai keputusan.
- [ ] Audit log tersedia.

## GPS

- [ ] Coordinate validation.
- [ ] Accuracy validation.
- [ ] Stale fix validation.
- [ ] Haversine.
- [ ] Multiple locations OR logic.
- [ ] Nonaktif location tidak diterima.
- [ ] Tidak ada fallback QR.

## Transaction

- [ ] Semua attendance write menggunakan common RT lock.
- [ ] Corrections menggunakan protokol yang sama.
- [ ] Method switching menggunakan lock yang sama.
- [ ] GPS location mutations menggunakan lock yang sama.
- [ ] Tidak ada open session ketika switching berhasil.
- [ ] Concurrency tests lulus.

## Mobile

- [ ] UI mengikuti active method backend.
- [ ] QR/GPS saling eksklusif.
- [ ] GPS permission handling.
- [ ] GPS unavailable handling.
- [ ] No offline official attendance.
- [ ] QR regression lulus.

## Delivery

- [ ] Migration review.
- [ ] Automated test report.
- [ ] Security review.
- [ ] Concurrency review.
- [ ] QR regression report.
- [ ] WIP terjaga.
- [ ] Deployment mendapat persetujuan.

---

# 18. Final Architecture Principles

Seluruh implementasi harus mempertahankan prinsip berikut:

1. Backend adalah sumber kebenaran.
2. Satu RT hanya mempunyai satu metode absensi aktif.
3. QR dan GPS adalah dua adapter berbeda untuk satu attendance business flow.
4. GPS tidak menggunakan QR token.
5. GPS gagal berarti attendance gagal, bukan fallback.
6. Semua attendance write disinkronisasi melalui common RT configuration lock.
7. Method switching hanya dilakukan tanpa sesi absensi terbuka.
8. GPS location management harus aman terhadap concurrency.
9. Historical records tidak boleh dimanipulasi untuk mengisi metode yang tidak diketahui.
10. Permission dan RT scope selalu diperiksa.
11. Tidak ada implementasi yang boleh merusak QR attendance existing.
12. Tidak ada migration atau deployment production tanpa persetujuan.

**END OF DOCUMENT**

**Document Status:** DESIGN BASELINE — IMPLEMENTATION NOT YET AUTHORIZED