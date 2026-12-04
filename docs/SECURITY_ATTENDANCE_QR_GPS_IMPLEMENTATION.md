# Security Attendance — QR & GPS Implementation Notes

> **Design Source of Truth:** `docs/SECURITY_ATTENDANCE_QR_GPS_DESIGN.md` (untouched).  
> **Manual Testing Guide:** `docs/SECURITY_ATTENDANCE_QR_GPS_MANUAL_TESTING.md`.  
> **Scope:** PostgreSQL Migration `095`, Go Backend (`internal/security`, `internal/rt`, `internal/devseed`, `cmd/api`), Flutter Mobile (`lib/features/security`), Automated Test Suites, and Android Debug Build for Manual Testing.

---

## 1. Fakta Implementasi (Verified Against Actual Codebase)

### 1.1 Database Migration (`095_security_attendance_qr_gps`)
- **Up:** `backend/migrations/095_security_attendance_qr_gps.up.sql`
- **Down:** `backend/migrations/095_security_attendance_qr_gps.down.sql`
- **Skema aktual:**
  1. `attendance_method_configs`:
     - `rt_id UUID PRIMARY KEY REFERENCES rts(id) ON DELETE CASCADE`
     - `active_method TEXT NOT NULL DEFAULT 'qr_code' CHECK (active_method IN ('qr_code', 'gps'))`
     - `max_gps_accuracy_meters INTEGER NOT NULL DEFAULT 10 CHECK (max_gps_accuracy_meters > 0)`
     - `created_by UUID NULL REFERENCES users(id) ON DELETE SET NULL`, `updated_by UUID NULL REFERENCES users(id) ON DELETE SET NULL`
     - **Rekonsiliasi `rts.created_by`:** Tabel `rts` pada `001_initial.up.sql` tidak memiliki kolom `created_by`. Agar tidak membuat *fake system actor*, `attendance_method_configs.created_by` dibuat nullable (`ON DELETE SET NULL`), sedangkan `updated_by` dan `audit_logs` selalu mencatat aktor autentikasi nyata pada setiap mutasi.
  2. `security_gps_locations`:
     - Multi-lokasi per RT (`id`, `rt_id`, `name`, `latitude`, `longitude`, `radius_meters > 0` tanpa cap arbitrer 500 m, `is_active`, `created_by NOT NULL ON DELETE RESTRICT`, `updated_by ON DELETE SET NULL`).
     - Partial unique index: `uniq_security_gps_locations_rt_name_active ON (rt_id, lower(btrim(name))) WHERE is_active = true`.
  3. `security_attendance_records.attendance_method`:
     - `TEXT NULL CHECK (attendance_method IS NULL OR attendance_method IN ('qr_code', 'gps'))` — **tanpa default** dan **tanpa backfill historis**.

### 1.2 Provisioning Konfigurasi RT (Existing & RT Baru)
- **RT existing:** Migration `095` melakukan `INSERT INTO attendance_method_configs ... ON CONFLICT (rt_id) DO NOTHING` untuk semua RT yang sudah ada.
- **RT baru (lifecycle aplikasi):** `rt.Create` (`backend/internal/rt/repository.go`) menyisipkan konfigurasi default `qr_code` dalam **transaksi yang sama** saat RT dibuat sehingga kegagalan provisioning otomatis rollback bersama pembuatan RT.
- **Dev seed:** `devseed/seed.go` menyisipkan konfigurasi default `qr_code` secara idempotent setelah upsert RT.
- **Defense-in-depth:** `lockRTAttendanceConfigTx` tetap menjalankan `INSERT ... SELECT id FROM rts WHERE id = $1 ON CONFLICT (rt_id) DO NOTHING` sebelum `SELECT ... FOR UPDATE`, menjamin row selalu tersedia sebelum dikunci tanpa error FK pada RT tidak valid.

### 1.3 Transaction Locking Protocol (Verified Lock Graph)
Semua operasi yang mengubah atau bergantung pada metode absensi menggunakan common RT configuration lock (`lockRTAttendanceConfigTx` → `SELECT ... FROM attendance_method_configs WHERE rt_id = $1 FOR UPDATE`) sebagai lock pertama:
1. `attendance_method_configs` (`FOR UPDATE`) — **common RT mutex**
2. `security_gps_locations` (`ORDER BY id ASC FOR UPDATE`, saat mutasi lokasi / switch ke GPS / GPS attendance)
3. `security_qr_tokens` (`FOR UPDATE OF q`, khusus jalur QR)
4. `security_schedules` (`ORDER BY id ASC FOR UPDATE OF s`, pada shared attendance core)
5. `pg_advisory_xact_lock(hashtext(rtID:scheduleID:shiftDate))`
6. `security_attendance_records` / `security_attendance_corrections` (`FOR UPDATE`)

Jalur yang terverifikasi menggunakan `lockRTAttendanceConfigTx`:
- QR check-in & check-out (`ConsumeQRAndRecordAttendance`)
- GPS check-in & check-out (`RecordGPSAttendance`)
- Attendance correction create (`CreateCorrection`) & approve/reject (`DecideCorrection`)
- Method switching QR↔GPS (`SwitchAttendanceMethod`)
- GPS accuracy update (`UpdateGPSAccuracy`)
- GPS location create, update, activate/deactivate, delete (`CreateGPSLocation`, `UpdateGPSLocation`, `DeleteGPSLocation`)

### 1.4 Endpoints & Authorization
| Method | Path | Guard | Error / Behavior Kunci |
|--------|------|-------|------------------------|
| `GET` | `/api/v1/security/settings` | `authAndRT` | Mengembalikan `active_method`, `max_gps_accuracy_meters`, `rt_id` |
| `PATCH` | `/api/v1/security/settings/method` | `authAndRT` + `security.device.manage` | Blokir jika ada sesi terbuka (`409 open_attendance_session_exists`); wajib `>=1` lokasi aktif untuk `gps` (`409 no_active_gps_location`); invalidasi atomik QR token unused |
| `PATCH` | `/api/v1/security/settings/gps-accuracy` | `authAndRT` + `security.device.manage` | Update threshold akurasi RT (`> 0`) + audit log |
| `GET` | `/api/v1/security/gps-locations` | `authAndRT` | Manager melihat semua lokasi RT; non-manager hanya lokasi aktif |
| `POST` | `/api/v1/security/gps-locations` | `authAndRT` + `security.device.manage` | Validasi koordinat/radius; duplikat nama aktif → `409 duplicate_gps_location_name` |
| `PATCH` | `/api/v1/security/gps-locations/{id}` | `authAndRT` + `security.device.manage` | Guard lokasi aktif terakhir saat GPS aktif (`409 last_active_gps_location_locked`); malformed UUID → `400` |
| `DELETE` | `/api/v1/security/gps-locations/{id}` | `authAndRT` + `security.device.manage` | Soft deactivation audit-safe (`security_gps_location_deleted`) + guard lokasi aktif terakhir |
| `POST` | `/api/v1/security/attendance/gps` | `authAndRT` + rate limiter (`20/min`) | Tolak field tidak dikenal (`DisallowUnknownFields`), validasi GPS penuh di server, idempotency key, tanpa QR token |

### 1.5 Flutter Mobile (`mobile/lib/features/security`)
- `geolocator: ^13.0.2` dengan izin Android (`ACCESS_FINE_LOCATION`, `ACCESS_COARSE_LOCATION`) dan iOS (`NSLocationWhenInUseUsageDescription`).
- `SecurityAbsenScreen`: selalu fetch konfigurasi metode dari backend (tidak menebak saat offline/error), UI eksklusif QR atau GPS tanpa fallback QR dan tanpa antrean offline, reload otomatis pada `wrong_attendance_method`.
- `AttendanceMethodSettingsSection` (di `SecurityManagementScreen` tab POS/Device, gated `_canManageDevices`): switch metode QR/GPS, ubah batas akurasi GPS RT, tambah/edit/aktif-nonaktif/hapus lokasi GPS dengan guard lokasi aktif terakhir.

---

## 2. Default Konfigurasi (Proposed Defaults — Belum Keputusan Final)

| Konfigurasi | Nilai Proposed Saat Ini | Keterangan |
|---|---|---|
| Initial RT method | `qr_code` | Keputusan desain wajib |
| `max_gps_accuracy_meters` | `10` m | Dapat diubah per RT; menunggu konfirmasi final |
| Default location `radius_meters` (UI form) | `50` m | Dapat diatur per lokasi tanpa cap arbitrer 500 m |
| `DefaultGPSFixMaxAge` | `30` detik | Menunggu konfirmasi final |
| `DefaultGPSFutureTolerance` | `5` detik | Menunggu konfirmasi final |

---

## 3. Batasan Teknis

1. **Mock-location mitigation bukan anti-spoofing absolut:** `is_mock_location` dari OS menolak mock GPS standar (`422 gps_mock_location_detected`), tetapi perangkat rooted atau spoofer eksternal dapat mem-bypass flag OS.
2. **Validasi hardware GPS fisik belum dilakukan:** Pengujian otomatis Flutter menggunakan fake `GpsLocationService`; perilaku GPS hardware nyata (indoor/outdoor drift, dialog permission OS) harus diverifikasi pada perangkat fisik melalui `docs/SECURITY_ATTENDANCE_QR_GPS_MANUAL_TESTING.md`.
3. **Baseline failure pre-existing (di luar fitur ini):** `TestSecurityScheduleExcel_DatabaseIntegration` (`Scenario_2`, `Scenario_9`) sudah gagal sebelum perubahan fitur ini dimulai.

---

## 4. Keputusan Bisnis yang Belum Ditentukan (Design Doc Section 15)

1. Persetujuan final atas nilai default akurasi (`10 m`), radius default UI (`50 m`), max fix age (`30 s`), dan future clock skew (`5 s`).
2. Kebijakan operasional SuperAdmin mengelola metode RT tanpa kehadiran Ketua RT.
3. Kebijakan retensi log audit koordinat GPS.
4. Persetujuan deployment dan eksekusi migrasi `095` ke staging/production.
