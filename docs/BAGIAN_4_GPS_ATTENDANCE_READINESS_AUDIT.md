# BAGIAN 4: GPS ATTENDANCE IMPLEMENTATION READINESS AUDIT
## STATUS: ABSOLUTE READ-ONLY — BELUM ADA PERSETUJUAN IMPLEMENTASI

### Audit: Kebutuhan fitur GPS vs kode yang tersedia. Semua temuan read-only, tanpa modifikasi.

| # | Sub-Audit | Status | Katatan Kunci |
|---|-----------|--------|---------------|
| 1 | QR architecture | ✅ VERIFIED | Handler.go:678-704, Service.go:354, Repository.go:1656. `ConsumeQRAndRecordAttendance` dengan `security_qr_tokens` (45s TTL, single-use). 4 lock point: qr token, schedules, advisory lock, attendance record. |
| 2 | RT method config | ❌ NOT VERIFIED | Tidak ada kolom `attendance_method`. Tidak ada konfigurasi metode aktif per RT. `security_devices.location_label` hanyalah teks label kiosk, bukan koordinat GPS. |
| 3 | RBAC | ✅ VERIFIED | `security.device.manage` di `position_permissions` (077:248-267). Resolver `auth/models.go`. Handler checks: ListDevices/CreateDevice/RotatePairing/RevokeDevice semua cek permission. Tidak ada jabatan hardcoded. |
| 4 | GPS location | ❌ NOT VERIFIED | Tidak ada tabel `gps_locations`. `security_devices.location_label` (migrasi 077:8) = label teks kiosk saja. Tidak ada `radius_meters`, `max_gps_accuracy_meters`, atau FK ke `rts`. |
| 5 | GPS validation | ❌ NOT VERIFIED | Tidak ada Haversine function. Tidak ada `max_gps_accuracy_meters`. Tidak ada validasi koordinat finite. Tidak ada deteksi mock-location. |
| 6 | Transaction architecture | ⚠️ PARTIAL | QR pattern diverifikasi: BEGIN TX → FOR UPDATE qr/schedules → `pg_advisory_xact_lock` per officer+schedule+date → FOR UPDATE attendance record. GPS lock protocol belum dirancang. |
| 7 | Attendance history | ❌ NOT VERIFIED | Tidak ada kolom `attendance_method` di `security_attendance_records` (077:144-167). Data historis belum memiliki kolom ini. Migrasi menambah column DEFAULT 'qr_code' tanpa backfill diperlukan. |
| 8 | API and mobile | ❌ NOT VERIFIED | Hanya `scanQrAttendance` di `security_api_client.dart`. Mobile screen `security_absen_screen.dart` + `security_qr_scanner_screen.dart` hanya QR. Endpoint GPS belum ada: `ScanGPSAttendance`, `SetActiveMethod`, `ListGPSLocations`. |
| 9 | Migration | ❌ NOT VERIFIED | Migrasi terakhir: 077 (Bagian 2). Tidak ada migrasi GPS. `attendance_method` column belum ada di mana pun. Usulan: migrasi baru menambah column + tabel `gps_locations`. |

### Matriks Kebutuhan vs Kondisi Aktual

| Fitur | Diterima | Kondisi Aktual | Blocker |
|-------|----------|----------------|---------|
| QR attendance | ✅ TERSedia | `ConsumeQRAndRecordAttendance`, `security_qr_tokens`, lock pattern | — |
| GPS attendance | ❌ TIDAK ADA | Tidak ada function/tabel/endpoint | Blocker 1-2-3-4-5-6 |
| Metode aktif per RT | ❌ TIDAK ADA | Kolom/tidak ada konfigurasi | Blocker 2 |
| RBAC device.manage | ✅ TERSedia | `position_permissions` table | — |
| GPS locations table | ❌ TIDAK ADA | Hanya `security_devices.location_label` teks | Blocker 4 |
| GPS validation | ❌ TIDAK ADA | Tidak ada Haversine/threshold/detection | Blocker 5 |
| Transaction lock bersama | ⚠️ PARTIAL | QR pattern ada, GPS belum dirancang | Blocker 6 |
| Kolom attendance_method | ❌ TIDAK ADA | Tidak ada di schema | Blocker 7 |
| API GPS endpoint | ❌ TIDAK ADA | Hanya `scanQrAttendance` | Blocker 8 |
| Migration GPS | ❌ TIDAK ADA | Belum ada | Blocker 9 |

### Daftar Blocker Sebelum Implementasi (9 items)

1. **Tidak ada tabel lokasi GPS** — Belum ada tabel untuk koordinat GPS terdaftar per RT + radius/threshold
2. **Tidak ada kolom `attendance_method`** — Belum ada cara membedakan QR vs GPS di record absensi
3. **Tidak ada validasi GPS** — Belum ada Haversine, accuracy threshold, mock-location detection
4. **Tidak ada konfigurasi metode aktif** — Belum ada cara memilih QR atau GPS sebagai metode aktif per RT
5. **Tidak ada endpoint API GPS** — Belum ada handler/service check-in/check-out GPS
6. **Tidak ada mobile GPS flow** — Belum ada screen, API client method, atau UI GPS attendance
7. **Tidak ada desain transaction lock untuk GPS** — Belum ada protokol lock bersama antar metode
8. **Riwayat data historis** — Menambah kolum method tanpa backfill membutuhkan penetapan kebijakan
9. **Persetujuan implementasi** — Belum ada persetujuan user untuk memulai Fase 1-8

### Rekomendasi Urutan Implementasi (Fase 1-8)

**Fase 1:** Database — Menambah `attendance_method` column (DEFAULT 'qr_code', NOT NULL) + tabel `gps_locations` (rt_id, lat/lng, radius_meters, max_accuracy_meters, is_active) + index

**Fase 2:** GPS Validation — Implementasi Haversine di Go + validasi koordinat finite + `max_gps_accuracy_meters` konfigurasi + deteksi mock-location heuristic

**Fase 3:** RT Method Configuration — Endpoint `SetActiveMethod` + UI toggle mobile + default metode 'qr_code' untuk RT belum di-set

**Fase 4:** GPS Attendance Endpoints — `ScanGPSAttendance` handler, `ListGPSLocations`, `ValidateGPSLocation` service

**Fase 5:** Mobile Integration — Add GPS method ke `security_api_client.dart`, buat screen GPS di Flutter, update `security_absen_screen.dart`

**Fase 6:** Transaction Lock Consistency — Desain lock protokol bersama: method switch + QR check-in/check-out + GPS check-in/check-out + anti-deadlock strategy

**Fase 7:** Historical Data — Penyesuaian migrasi data absensi lama + kebijakan: data sebelum migrasi = `method_unknown` atau `qr_code`

**Fase 8:** Testing & Validation — Unit test Haversine, integration test endpoint GPS, RBAC cross-tenant test, performance test

### Output:
- **File:** `BAGIAN_4_GPS_ATTENDANCE_READINESS_AUDIT.md`
- **Semua analisis read-only:** Tidak ada source code, database, API, UI, atau dokumentasi dimodifikasi
- **Bukti:** Path file dan nomor baris aktual dari setiap temuan kode
- **Status:** Menunggu persetujuan user untuk memulai Fase 1-8 implementasi GPS attendance
