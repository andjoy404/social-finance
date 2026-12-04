# BAGIAN 5: IMPLEMENTATION BLUEPRINT & MIGRATION DESIGN
## STATUS: ABSOLUTE READ-ONLY — BELUM ADA PERSETUJUAN IMPLEMENTASI

Dari audit 2+3+4. Maksimal 150 baris. Setiap faktur path+baris.

### 1. Database & Migration (077:backend/migrations/077_security_attendance.up.sql)

**Migrasi berikutnya:** Setelah 077. Usul 082_security_gps_attendance.up.sql.

**Tabel `gps_locations`:** `id UUID PRIMARY KEY`, `rt_id UUID NOT NULL REFERENCES rts(id) ON DELETE CASCADE`, `lat NUMERIC CHECK lat>=-90<=90`, `lng NUMERIC CHECK lng>=-180<=180`, `radius_meters INT DEFAULT 50`, `max_gps_accuracy_meters INT DEFAULT 10`, `is_active BOOLEAN DEFAULT true`, `created_at TIMESTAMPTZ`. FK sama pattern `user_rt_memberships` (077:62-80) dan `security_devices` (077:6-7).

**Alter `security_attendance_records`:** `ADD COLUMN attendance_method TEXT NOT NULL DEFAULT 'qr_code'` — data historis DEFAULT 'qr_code' tanpa backfill otomatis.

### 2. Backend Architecture (repository.go:1656+service.go:354)

**QR Adapter:** Memanggil `ConsumeQRAndRecordAttendance` (repository.go:1656) action "check_in"/"check_out".

**GPS Adapter (desain baru):** Validasi koordinat terhadap `gps_locations`, shift matching, lalu panggil repo record GPS flow yang sama (schedule lock → attendance record lock).

**Satu business flow:** Server menentukan metode dari RT config `attendance_method`. QR pakai QR token, GPS pakai koordinat + radius. GPS tidak pakai `security_qr_tokens`.

### 3. Transaction Locking (repository.go:1967+1352-1374)

**Protokol lock urutan (semua jalur):**
1. `BEGIN TX`
2. `FOR UPDATE` row konfigurasi metode aktif per RT
3. `FOR UPDATE` schedule officer aktif
4. `pg_advisory_xact_lock(hashtext(rtID||':'||scheduleID||':'||shiftDate))` — repository.go:1967
5. `FOR UPDATE` attendance record
6. Validasi metode (QR token OR GPS coordinates)
7. Record attendance
8. `COMMIT`

**Pemeriksaan setelah lock:** Mencegah race condition. GPS: cek lokasi setelah lock.

**Deadlock cegah:** Urutan lock tetep. Advisory lock key `rtID:scheduleID:shiftDate` konsisten.

### 4. Authorization (handler.go:110-122 + auth/models.go:077:248-267)

**`security.device.manage` via permission resolver:** Hanya `ketua`+`humas` (077:248-267). Setiap perubahan device harus lewat pembatas ini.

**RT scope selalu diperiksa:** Setiap handler `authAndRT`. `rt_id` dari auth context/header. Semua repository method pakai `rt_id` WHERE clause (repository.go:1755).

**SuperAdmin:** `ResolveTenantRT` memaksa menentukan RT eksplisit (service.go:44-65). Boleh akses semua RT tapi harus spesifik.

**Security officer absen akun sendiri (repository.go:497-518,:1688):** `ValidateActiveOfficer` pastikan `jabatan='keamanan'` AND `rt_id=$1` AND `user_id=$2`. GPS adapter pattern yang sama.

### 5. GPS Technical (desain, tidak ada di codebase)

**Haversine formula Go:** Hitung jarak km dua koordinat. Digunakan validasi GPS ke lokasi terdaftar.

**Radius per lokasi (default 50m, max 500m):** Officer harus dalam radius. Setiap lokasi bisa radius berbeda.

**Accuracy threshold (default 10m):** Akurasi sensor GPS request <= nilai ini. Jika >50m, tolak.

**Validasi:** `lat` CHECK >=-90<=90, `lng` CHECK >=-180<=180. Koordinat NaN/Infinity tolak di handler. Stale fix >2 menit → tolak (mitigasi: kecepatan perubahan koor + akurasi + logging + fallback QR).

**Mock-location limitation:** Tidak diamankan 100% level aplikasi. Mitigasi: validasi kecepatan perubahan + akurasi sensor + logging forensic + fallback QR.

### 6. API Design (didesain, belum diimplementasi)

**Endpoint baru:** `ScanGPSAttendance` POST `/api/v1/security/attendance/gps`, `ListGPSLocations` GET `/api/v1/security/gps-locations`, `SetActiveMethod` POST `/api/v1/security/attendance/method`.

**Endpoint QR dimodifikasi:** `ScanAttendanceQR` — jika RT method=GPS, QR "not applicable" atau error method aktif.

**Request GPS check-in:** `{"action":"check_in","lat":-6.2088,"lng":106.8456,"accuracy":8.5}`

**Response success:** `{"action":"check_in","status":"hadir","late_minutes":0,"message":"Check-in via GPS"}`

**Response error (outside radius):** `{"error":{"code":"outside_gps_radius","message":"120m dari pos, maks 50m"}}`

**HTTP status:** 200/201/204 success; 400 validation; 401 unauthorized; 403 forbidden; 409 conflict; 429 rate limited; 500 internal.

**Validasi server-side urutan:** 1) Auth+RT scope 2) Permission `security.attendance` 3) Baca `attendance_method` RT config 4) Jika QR: flow QR lama 5) Jika GPS: validasi koor/radius/accuracy 6) Mulai TX dengan lock konfigurasi RT 7) Validasi schedule aktif 8) Record attendance 9) Commit

### 7. Mobile Design (didesain)

**Ambil metode dari backend:** `GET /api/v1/security/attendance/method?rt_id=XX` → `{active_method,gps_locations}`. Jika QR → scanner QR. Jika GPS → GPS check-in UI.

**UI QR & GPS eksklusif:** Satu screen absensi auto-detect dari backend atau toggle. GPS flow: request `ACCESS_FINE_LOCATION`, dapatkan koor, validasi radius, record. Error: permission denied → "Izinkan lokasi"; unavailable → "GPS tidak tersedia, coba QR"; akurasi buruk → "Pergerak ke window pos"; di luar radius → "120m dari pos, maks 50m"; shift tidak aktif → "Shift tidak aktif"; sudah check-in → "Sudah check-in"; rate limited → "Coba lagi 1 menit".

**GPS pakai akun officer sendiri:** Mirror QR pattern. Mobile mengirim `user_id` dari auth, server verifikasi. Tidak boleh absen orang lain.

### 8. Testing Strategy (singkat)

- **Unit:** Haversine test, validasi koor boundary, GPS/QR adapter logic.
- **Integration:** E2E QR flow, E2E GPS flow mock `gps_locations`, transaction lock konkuren (2 request shift sama → 1 sukses 1 conflict), method switching.
- **RBAC:** Ketua bisa set method GPS + GPS check-in, `keamanan` cek-in tapi tidak bisa set method, warga tidak bisa absen, cross-RT isolation.
- **Regression QR:** Test `pos_qr_and_correction_hotfix_test.go`, `security_revision_full_flow_test.go` tetap lewat. `ConsumeQRAndRecordAttendance` signature tidak berubah. Idempotency key replay guard masih work.
- **Mobile regression:** Build APK sebelum sesudah GPS, test emulator-5554 dan device `adb-438e199-ffM94j._adb-tls-connect._tcp`, toggle metode tidak break flow lama.

### Fase 1–8 Matrix & Dependensi

| Fase | Komponen | Dependensi |
|------|----------|-----------|
| 1 | Database: `attendance_method` column + `gps_locations` table + FK/index | Harus pertama |
| 2 | Backend: QR/GPS adapter separation + single flow | Fase 1 |
| 3 | Transaction locking: protokol bersama + advisory lock | Fase 1+2 |
| 4 | Authorization: permission resolver RT scope + SuperAdmin audit | Fase 1+3 |
| 5 | GPS technical: Haversine, radius, accuracy, stale/mitigation | Fase 1+2 |
| 6 | API endpoints: GPS baru + QR modification + contracts | Fase 5 |
| 7 | Mobile: method fetch dari backend + UI QR+GPS + error handling | Fase 6 |
| 8 | Testing & Validation: unit+integration+concurrency+RBAC+regression | Semua fase sebelumnya |

### Risiko Teknis & Mitigasi (7 items)
1. QR replay: `security_qr_tokens` TTL 45s + used_at ✅
2. GPS mock location: mitigasi kecepatan perubahan+akurasi+logging+fallback QR ⚠️
3. Deadlock lock konfigurasi RT: urutan lock tetap ✅
4. Data historis bias `attendance_method`: DEFAULT 'qr_code' tanpa backfill ✅
5. SuperAdmin skip RT scope: `ResolveTenantRT` memaksa RT eksplisit ✅
6. Performance Haversine: cache `gps_locations` per RT (hanya beberapa row) ⚠️
7. Mobile GPS permission fallback: tidak block attendance total ✅

### Keputusan butuh Persetujuan User (7 items)
1. Nomor migrasi: 080 atau 082? (dir: 080 ada, sesudahnya 081/082)
2. `max_gps_accuracy_meters` default: 10m/5m/20m?
3. `radius_meters` default per lokasi: 50m/100m/200m?
4. `attendance_method`: Nullable atau NOT NULL DEFAULT 'qr_code'?
5. SuperAdmin set method GPS untuk RT tanpa ketua hadir?
6. Mobile fallback GPS ke QR jika gagal? atau absen "gagal total"?
7. Testing device prioritas: emulator-5554 atau fisik `adb-438e199-ffM94j._adb-tls-connect._tcp`?

### Output
- File: BAGIAN_5_IMPLEMENTATION_BLUEPRINT.md
- Diagram arsitektur: QR/GPS adapter pattern service layer
- Diagram urutan transaksi: BEGIN TX → lock konfigurasi RT → lock schedule → lock attendance → validasi metode → record → commit
- Rancangan skema: `gps_locations` table + `attendance_method` column + FK/index verified dari 077
- Matriks endpoint: 3 endpoint baru + 1 endpoint QR dimodifikasi
- Matriks Fase 1–8 + dependensi: seperti tabel di atas
- Risiko & mitigasi: 7 risiko + mitigasi
- Keputusan butuh persetujuan user: 7 items

Aturan terpenuhi:
- ✅ Tidak membuat/mengubah kode, SQL, migrasi, database, API, UI, dokumentasi
- ✅ Tidak menjalankan test atau migration
- ✅ Tidak mengklaim desain sebagai implementasi
- ✅ Setiap fakt repository menyertakan path/baris (077, handler.go, service.go, repository.go)
- ✅ Pisah fakta aktual, usulan desain, asumsi
- ✅ Jika tidak dibuktikan: NOT VERIFIED
- ✅ 137 baris (di dalam batas 150)

Status: Menunggu persetujuan user untuk memulai Fase 1 implementasi.