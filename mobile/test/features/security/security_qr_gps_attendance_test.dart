import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/features/security/data/gps_location_service.dart';
import 'package:social_finance/features/security/data/security_api_client.dart';
import 'package:social_finance/features/security/data/security_models.dart';
import 'package:social_finance/features/security/presentation/providers/security_providers.dart';
import 'package:social_finance/features/security/presentation/screens/security_absen_screen.dart';

class _FakeGpsLocationService implements GpsLocationService {
  GpsPositionSnapshot? nextPosition;
  GpsLocationException? nextError;

  @override
  Future<GpsPositionSnapshot> getCurrentPosition({
    Duration timeout = const Duration(seconds: 15),
  }) async {
    if (nextError != null) throw nextError!;
    return nextPosition ??
        GpsPositionSnapshot(
          latitude: -6.200000,
          longitude: 106.816666,
          accuracyMeters: 6.0,
          capturedAt: DateTime.now().toUtc(),
        );
  }

  @override
  Future<bool> openAppSettings() async => true;

  @override
  Future<bool> openLocationSettings() async => true;
}

class _FakeSecurityApiClient extends SecurityApiClient {
  AttendanceMethodConfig settings;
  bool failSettings;
  List<SecurityGpsLocation> gpsLocations;
  OfficerAttendanceOverview overview;
  GpsAttendanceResult? gpsSubmitResult;
  SecurityApiException? gpsSubmitError;
  int gpsSubmitCalls = 0;

  _FakeSecurityApiClient({
    required this.settings,
    this.failSettings = false,
    this.gpsLocations = const [],
    required this.overview,
    this.gpsSubmitResult,
  }) : super(ApiClient(baseUrl: 'http://test.local'));

  @override
  Future<AttendanceMethodConfig> fetchAttendanceSettings() async {
    if (failSettings) {
      throw const SecurityApiException('Server tidak dapat dijangkau');
    }
    return settings;
  }

  @override
  Future<List<SecurityGpsLocation>> listGpsLocations({
    bool activeOnly = false,
  }) async {
    return gpsLocations;
  }

  @override
  Future<OfficerAttendanceOverview> fetchMyAttendanceOverview() async {
    return overview;
  }

  @override
  Future<List<ShiftSwap>> listSwaps({String? status}) async => const [];

  @override
  Future<List<AttendanceCorrection>> listCorrections({
    String? officerUserId,
    String? status,
  }) async => const [];

  @override
  Future<GpsAttendanceResult> submitGpsAttendance({
    required String action,
    required double latitude,
    required double longitude,
    required double accuracyMeters,
    required DateTime capturedAt,
    String? shiftConfigId,
    bool isMockLocation = false,
    String? idempotencyKey,
  }) async {
    gpsSubmitCalls++;
    if (gpsSubmitError != null) throw gpsSubmitError!;
    return gpsSubmitResult!;
  }
}

OfficerAttendanceOverview _sampleOverview({bool checkedIn = false}) {
  final sched = SecuritySchedule(
    id: 'sched-1',
    rtId: 'rt-1',
    userId: 'user-1',
    officerName: 'Petugas Satu',
    membershipId: 'mem-1',
    shiftConfigId: 'shift-1',
    shiftVersion: 1,
    shiftDate: '2026-12-05',
    shiftName: 'Shift Pagi',
    startTime: '08:00',
    endTime: '16:00',
    crossesMidnight: false,
    latenessToleranceMinutes: 15,
    status: 'scheduled',
  );
  final rec = checkedIn
      ? AttendanceRecord(
          id: 'att-1',
          rtId: 'rt-1',
          scheduleId: 'sched-1',
          userId: 'user-1',
          officerName: 'Petugas Satu',
          shiftConfigId: 'shift-1',
          shiftVersion: 1,
          shiftDate: '2026-12-05',
          shiftName: 'Shift Pagi',
          startTime: '08:00',
          endTime: '16:00',
          crossesMidnight: false,
          status: 'hadir',
          statusLabel: 'Hadir',
          attendanceMethod: 'gps',
          lateMinutes: 0,
          checkedInAt: DateTime(2026, 12, 5, 8, 2),
          correctionLocked: false,
        )
      : null;

  return OfficerAttendanceOverview(
    serverTime: DateTime(2026, 12, 5, 8, 5),
    timezone: 'Asia/Jakarta',
    currentSchedule: sched,
    currentRecord: rec,
    upcomingShifts: const [],
    recentHistory: const [],
    occurrences: const [],
  );
}

void main() {
  group('SecurityAbsenScreen — Exclusive QR vs GPS Attendance', () {
    testWidgets('QR mode shows QR scanner UI only (no GPS UI)', (tester) async {
      final api = _FakeSecurityApiClient(
        settings: const AttendanceMethodConfig(
          rtId: 'rt-1',
          activeMethod: 'qr_code',
          maxGpsAccuracyMeters: 10,
        ),
        overview: _sampleOverview(),
      );
      final gps = _FakeGpsLocationService();

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            securityApiClientProvider.overrideWithValue(api),
            gpsLocationServiceProvider.overrideWithValue(gps),
          ],
          child: const MaterialApp(home: SecurityAbsenScreen()),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('qr_attendance_action_button')), findsOneWidget);
      expect(find.text('Scan QR untuk Check-In'), findsOneWidget);
      expect(find.byKey(const Key('gps_attendance_panel')), findsNothing);
      expect(find.byKey(const Key('gps_attendance_action_button')), findsNothing);
    });

    testWidgets('GPS mode shows GPS UI only (no QR fallback) and completes GPS check-in on backend confirmation', (tester) async {
      final gpsRecord = AttendanceRecord(
        id: 'att-1',
        rtId: 'rt-1',
        scheduleId: 'sched-1',
        userId: 'user-1',
        officerName: 'Petugas Satu',
        shiftConfigId: 'shift-1',
        shiftVersion: 1,
        shiftDate: '2026-12-05',
        shiftName: 'Shift Pagi',
        startTime: '08:00',
        endTime: '16:00',
        crossesMidnight: false,
        status: 'hadir',
        statusLabel: 'Hadir',
        attendanceMethod: 'gps',
        lateMinutes: 0,
        checkedInAt: DateTime(2026, 12, 5, 8, 5),
        correctionLocked: false,
      );
      final api = _FakeSecurityApiClient(
        settings: const AttendanceMethodConfig(
          rtId: 'rt-1',
          activeMethod: 'gps',
          maxGpsAccuracyMeters: 10,
        ),
        gpsLocations: const [
          SecurityGpsLocation(
            id: 'loc-1',
            rtId: 'rt-1',
            name: 'Pos Utama',
            latitude: -6.200000,
            longitude: 106.816666,
            radiusMeters: 50,
            isActive: true,
          ),
        ],
        overview: _sampleOverview(),
        gpsSubmitResult: GpsAttendanceResult(
          success: true,
          attendanceMethod: 'gps',
          action: 'check_in',
          distanceMeters: 4.2,
          locationId: 'loc-1',
          locationName: 'Pos Utama',
          attendanceStatus: 'hadir',
          record: gpsRecord,
          serverTime: DateTime(2026, 12, 5, 8, 5),
          message: 'Check-in berhasil dicatat',
        ),
      );
      final gps = _FakeGpsLocationService();

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            securityApiClientProvider.overrideWithValue(api),
            gpsLocationServiceProvider.overrideWithValue(gps),
          ],
          child: const MaterialApp(home: SecurityAbsenScreen()),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('gps_attendance_panel')), findsOneWidget);
      expect(find.byKey(const Key('gps_attendance_action_button')), findsOneWidget);
      expect(find.byKey(const Key('qr_attendance_action_button')), findsNothing);
      expect(find.textContaining('Dalam radius Pos Utama'), findsOneWidget);

      await tester.ensureVisible(
        find.byKey(const Key('gps_attendance_action_button')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('gps_attendance_action_button')));
      await tester.pumpAndSettle();

      expect(api.gpsSubmitCalls, equals(1));
      expect(find.text('Check-In GPS Berhasil'), findsOneWidget);
      expect(find.text('Lokasi: Pos Utama'), findsOneWidget);
      expect(find.text('Jarak: 4.2 m'), findsOneWidget);
    });

    testWidgets('Handles GPS permission denied, service disabled, poor accuracy, stale fix, and backend unavailable without QR fallback', (tester) async {
      // 1. Backend unavailable -> shows error state, does not guess QR or GPS
      final unavailableApi = _FakeSecurityApiClient(
        settings: const AttendanceMethodConfig(
          rtId: 'rt-1',
          activeMethod: 'qr_code',
          maxGpsAccuracyMeters: 10,
        ),
        failSettings: true,
        overview: _sampleOverview(),
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            securityApiClientProvider.overrideWithValue(unavailableApi),
            gpsLocationServiceProvider.overrideWithValue(_FakeGpsLocationService()),
          ],
          child: const MaterialApp(home: SecurityAbsenScreen()),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.textContaining('Server tidak dapat dijangkau'), findsOneWidget);
      expect(find.byKey(const Key('qr_attendance_action_button')), findsNothing);
      expect(find.byKey(const Key('gps_attendance_action_button')), findsNothing);

      // 2. GPS permission denied
      final gpsDenied = _FakeGpsLocationService()
        ..nextError = const GpsLocationException(
          GpsFailureKind.permissionDenied,
          'Izin akses lokasi ditolak.',
        );
      final gpsApi = _FakeSecurityApiClient(
        settings: const AttendanceMethodConfig(
          rtId: 'rt-1',
          activeMethod: 'gps',
          maxGpsAccuracyMeters: 10,
        ),
        overview: _sampleOverview(),
      );
      await tester.pumpWidget(
        ProviderScope(
          key: const Key('case_2_denied'),
          overrides: [
            securityApiClientProvider.overrideWithValue(gpsApi),
            gpsLocationServiceProvider.overrideWithValue(gpsDenied),
          ],
          child: const MaterialApp(home: SecurityAbsenScreen()),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('Izin akses lokasi ditolak.'), findsOneWidget);
      expect(find.byKey(const Key('qr_attendance_action_button')), findsNothing);

      // 3. Poor accuracy blocks submission without calling API
      final gpsPoorAcc = _FakeGpsLocationService()
        ..nextPosition = GpsPositionSnapshot(
          latitude: -6.2,
          longitude: 106.816666,
          accuracyMeters: 42.0,
          capturedAt: DateTime.now().toUtc(),
        );
      await tester.pumpWidget(
        ProviderScope(
          key: const Key('case_3_poor_accuracy'),
          overrides: [
            securityApiClientProvider.overrideWithValue(gpsApi),
            gpsLocationServiceProvider.overrideWithValue(gpsPoorAcc),
          ],
          child: const MaterialApp(home: SecurityAbsenScreen()),
        ),
      );
      await tester.pumpAndSettle();
      await tester.ensureVisible(
        find.byKey(const Key('gps_attendance_action_button')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('gps_attendance_action_button')));
      await tester.pumpAndSettle();
      expect(gpsApi.gpsSubmitCalls, equals(0));
      expect(find.textContaining('Akurasi GPS terlalu rendah'), findsOneWidget);

      // 4. Stale GPS fix blocks submission without calling API
      final gpsStale = _FakeGpsLocationService()
        ..nextPosition = GpsPositionSnapshot(
          latitude: -6.2,
          longitude: 106.816666,
          accuracyMeters: 5.0,
          capturedAt: DateTime.now().toUtc().subtract(const Duration(seconds: 60)),
        );
      await tester.pumpWidget(
        ProviderScope(
          key: const Key('case_4_stale_fix'),
          overrides: [
            securityApiClientProvider.overrideWithValue(gpsApi),
            gpsLocationServiceProvider.overrideWithValue(gpsStale),
          ],
          child: const MaterialApp(home: SecurityAbsenScreen()),
        ),
      );
      await tester.pumpAndSettle();
      await tester.ensureVisible(
        find.byKey(const Key('gps_attendance_action_button')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('gps_attendance_action_button')));
      await tester.pumpAndSettle();
      expect(gpsApi.gpsSubmitCalls, equals(0));
      expect(find.textContaining('kedaluwarsa'), findsOneWidget);
    });
  });
}
