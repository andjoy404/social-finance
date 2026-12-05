import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/security/data/gps_location_service.dart';
import 'package:social_finance/features/security/data/security_api_client.dart';
import 'package:social_finance/features/security/data/security_models.dart';
import 'package:social_finance/features/security/presentation/providers/security_providers.dart';
import 'package:social_finance/features/security/presentation/screens/security_absen_screen.dart';
import 'package:social_finance/features/security/presentation/screens/security_guest_book_screen.dart';

class _FakeAuthRepository
    extends StateNotifier<AsyncValue<Map<String, dynamic>?>?>
    implements AuthRepository {
  _FakeAuthRepository(super.state);

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class _FakeGpsLocationService implements GpsLocationService {
  @override
  Future<GpsPositionSnapshot> getCurrentPosition({
    Duration timeout = const Duration(seconds: 15),
  }) async {
    return GpsPositionSnapshot(
      latitude: -6.200000,
      longitude: 106.816666,
      accuracyMeters: 5.0,
      capturedAt: DateTime.now().toUtc(),
      isMocked: false,
    );
  }

  @override
  Future<bool> openLocationSettings() async => true;

  @override
  Future<bool> openAppSettings() async => true;
}

class _FakeGpsGuestBookApiClient extends SecurityApiClient {
  _FakeGpsGuestBookApiClient({
    required this.activeMethod,
    required this.accessStatus,
    this.entries = const [],
  }) : super(ApiClient(baseUrl: 'https://example.test'));

  String activeMethod;
  GuestBookAccessStatus accessStatus;
  List<GuestBookEntry> entries;
  bool throw403OnList = false;
  bool checkoutCalled = false;
  bool createCalled = false;

  @override
  Future<AttendanceMethodConfig> fetchAttendanceSettings() async =>
      AttendanceMethodConfig(
        rtId: 'rt-001',
        activeMethod: activeMethod,
        maxGpsAccuracyMeters: 10,
      );

  @override
  Future<List<SecurityGpsLocation>> listGpsLocations({
    bool activeOnly = false,
  }) async => const [
    SecurityGpsLocation(
      id: 'loc-1',
      rtId: 'rt-001',
      name: 'Pos Utama',
      latitude: -6.200000,
      longitude: 106.816666,
      radiusMeters: 50,
      isActive: true,
    ),
  ];

  @override
  Future<GuestBookAccessStatus> fetchGuestBookAccess() async => accessStatus;

  @override
  Future<OfficerAttendanceOverview> fetchMyAttendanceOverview() async {
    return OfficerAttendanceOverview(
      serverTime: DateTime(2026, 12, 5, 9, 0),
      timezone: 'Asia/Jakarta',
      currentSchedule: SecuritySchedule(
        id: 'sch-1',
        rtId: 'rt-001',
        userId: 'user-sec-1',
        officerName: 'Pak Budi',
        membershipId: 'mem-1',
        shiftConfigId: 'shift-pagi',
        shiftVersion: 1,
        shiftDate: '2026-12-05',
        shiftName: 'Shift Pagi',
        startTime: '08:00:00',
        endTime: '16:00:00',
        crossesMidnight: false,
        latenessToleranceMinutes: 15,
        status: 'scheduled',
      ),
      currentRecord: AttendanceRecord(
        id: 'att-1',
        rtId: 'rt-001',
        scheduleId: 'sch-1',
        userId: 'user-sec-1',
        officerName: 'Pak Budi',
        shiftConfigId: 'shift-pagi',
        shiftVersion: 1,
        shiftDate: '2026-12-05',
        shiftName: 'Shift Pagi',
        startTime: '08:00:00',
        endTime: '16:00:00',
        crossesMidnight: false,
        status: accessStatus.isOnDuty ? 'hadir' : 'belum_hadir',
        statusLabel: accessStatus.isOnDuty ? 'Hadir' : 'Belum Hadir',
        lateMinutes: 0,
        correctionLocked: false,
        checkedInAt: accessStatus.isOnDuty
            ? DateTime(2026, 12, 5, 8, 5)
            : null,
      ),
      upcomingShifts: const [],
      recentHistory: const [],
      occurrences: const [],
    );
  }

  @override
  Future<List<ShiftSwap>> listSwaps() async => const [];

  @override
  Future<List<AttendanceCorrection>> listCorrections() async => const [];

  @override
  Future<GuestBookPage> listManagerGuestBooks({
    String? search,
    int page = 1,
    String? status,
  }) async {
    if (throw403OnList) {
      throw const SecurityApiException(
        'Sesi jaga Anda telah berakhir. Akses Buku Tamu ditutup.',
        code: 'guest_book_duty_required',
        statusCode: 403,
      );
    }
    return GuestBookPage(entries, entries.length, 1);
  }

  @override
  Future<GuestBookEntry> createOfficerGuestBook({
    required String guestName,
    String? phone,
    required String purpose,
    required String destinationLabel,
    String? hostHouseholdId,
    String? vehiclePlate,
    String? notes,
    String? photoKey,
  }) async {
    createCalled = true;
    final entry = GuestBookEntry(
      id: 'gb-new',
      rtId: 'rt-001',
      deviceId: '',
      deviceName: 'Petugas Keamanan (GPS)',
      guestName: guestName,
      purpose: purpose,
      destinationLabel: destinationLabel,
      checkedInAt: DateTime(2026, 12, 5, 9, 10),
    );
    entries = [...entries, entry];
    return entry;
  }

  @override
  Future<GuestBookEntry> checkoutOfficerGuestBook(String entryId) async {
    checkoutCalled = true;
    final existing = entries.firstWhere((e) => e.id == entryId);
    final updated = GuestBookEntry(
      id: existing.id,
      rtId: existing.rtId,
      deviceId: existing.deviceId,
      deviceName: existing.deviceName,
      guestName: existing.guestName,
      purpose: existing.purpose,
      destinationLabel: existing.destinationLabel,
      checkedInAt: existing.checkedInAt,
      checkedOutAt: DateTime(2026, 12, 5, 9, 30),
    );
    entries = entries.map((e) => e.id == entryId ? updated : e).toList();
    return updated;
  }
}

Widget _wrapWithProviders(
  Widget child, {
  required _FakeGpsGuestBookApiClient api,
}) {
  return ProviderScope(
    overrides: [
      authRepositoryProvider.overrideWith(
        (_) => _FakeAuthRepository(
          const AsyncValue.data({
            'id': 'user-sec-1',
            'role': 'pengurus',
            'jabatan': 'keamanan',
            'rt_id': 'rt-001',
          }),
        ),
      ),
      securityApiClientProvider.overrideWithValue(api),
      gpsLocationServiceProvider.overrideWithValue(_FakeGpsLocationService()),
    ],
    child: MaterialApp(home: child),
  );
}

void main() {
  testWidgets(
    'QR mode: SecurityAbsenScreen hides GPS Buku Tamu card completely',
    (tester) async {
      final api = _FakeGpsGuestBookApiClient(
        activeMethod: 'qr_code',
        accessStatus: const GuestBookAccessStatus(
          activeMethod: 'qr_code',
          canAccess: false,
          canWrite: false,
          isOnDuty: false,
          accessMode: 'denied',
          reason: 'qr_mode_pos_only',
          message:
              'Buku Tamu hanya tersedia di perangkat absensi POS saat metode absensi QR Code aktif.',
        ),
      );

      await tester.pumpWidget(
        _wrapWithProviders(const SecurityAbsenScreen(), api: api),
      );
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('gps_guest_book_card')), findsNothing);
      expect(find.byKey(const Key('open_gps_guest_book_button')), findsNothing);
    },
  );

  testWidgets(
    'GPS mode before Check-In: Buku Tamu card is visible but disabled',
    (tester) async {
      final api = _FakeGpsGuestBookApiClient(
        activeMethod: 'gps',
        accessStatus: const GuestBookAccessStatus(
          activeMethod: 'gps',
          canAccess: false,
          canWrite: false,
          isOnDuty: false,
          accessMode: 'denied',
          reason: 'not_on_duty',
          message:
              'Anda belum aktif jaga. Silakan lakukan Check-In GPS terlebih dahulu untuk mengakses Buku Tamu.',
        ),
      );

      tester.view.physicalSize = const Size(1080, 2400);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.resetPhysicalSize);
      addTearDown(tester.view.resetDevicePixelRatio);

      await tester.pumpWidget(
        _wrapWithProviders(const SecurityAbsenScreen(), api: api),
      );
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('gps_guest_book_card')), findsOneWidget);
      expect(find.text('Belum Aktif Jaga'), findsOneWidget);
      final btn = tester.widget<ElevatedButton>(
        find.byKey(const Key('open_gps_guest_book_button')),
      );
      expect(btn.onPressed, isNull);
    },
  );

  testWidgets(
    'GPS mode while on duty: Buku Tamu opens, lists entries, and allows checkout',
    (tester) async {
      final api = _FakeGpsGuestBookApiClient(
        activeMethod: 'gps',
        accessStatus: const GuestBookAccessStatus(
          activeMethod: 'gps',
          canAccess: true,
          canWrite: true,
          isOnDuty: true,
          accessMode: 'gps_officer',
          activeSessionId: 'att-1',
        ),
        entries: [
          GuestBookEntry(
            id: 'gb-1',
            rtId: 'rt-001',
            deviceId: '',
            deviceName: 'Petugas Keamanan (GPS)',
            guestName: 'Andi Tamu',
            purpose: 'Mengantar Paket',
            destinationLabel: 'Blok C3',
            checkedInAt: DateTime(2026, 12, 5, 8, 30),
          ),
        ],
      );

      tester.view.physicalSize = const Size(1080, 2400);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.resetPhysicalSize);
      addTearDown(tester.view.resetDevicePixelRatio);

      await tester.pumpWidget(
        _wrapWithProviders(const SecurityAbsenScreen(), api: api),
      );
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('gps_guest_book_card')), findsOneWidget);
      expect(find.text('Aktif Jaga'), findsOneWidget);
      final openBtnFinder = find.byKey(const Key('open_gps_guest_book_button'));
      await tester.ensureVisible(openBtnFinder);
      await tester.tap(openBtnFinder);
      await tester.pumpAndSettle();

      // Now on SecurityGuestBookScreen
      expect(find.byKey(const Key('create_guest_book_fab')), findsOneWidget);
      expect(find.text('Andi Tamu → Blok C3'), findsOneWidget);

      // Tap guest entry -> tap Catat Keluar
      await tester.tap(find.text('Andi Tamu → Blok C3'));
      await tester.pumpAndSettle();
      expect(
        find.byKey(const Key('checkout_guest_book_button')),
        findsOneWidget,
      );
      await tester.tap(find.byKey(const Key('checkout_guest_book_button')));
      await tester.pumpAndSettle();
      expect(api.checkoutCalled, isTrue);
    },
  );

  testWidgets(
    'Mid-session 403 revocation clears stale entries and locks SecurityGuestBookScreen',
    (tester) async {
      final api = _FakeGpsGuestBookApiClient(
        activeMethod: 'gps',
        accessStatus: const GuestBookAccessStatus(
          activeMethod: 'gps',
          canAccess: true,
          canWrite: true,
          isOnDuty: true,
          accessMode: 'gps_officer',
          activeSessionId: 'att-1',
        ),
        entries: [
          GuestBookEntry(
            id: 'gb-1',
            rtId: 'rt-001',
            deviceId: '',
            deviceName: 'Petugas Keamanan (GPS)',
            guestName: 'Tamu Lama',
            purpose: 'Bertamu',
            destinationLabel: 'Blok A1',
            checkedInAt: DateTime(2026, 12, 5, 8, 30),
          ),
        ],
      );

      await tester.pumpWidget(
        _wrapWithProviders(const SecurityGuestBookScreen(), api: api),
      );
      await tester.pumpAndSettle();

      expect(find.text('Tamu Lama → Blok A1'), findsOneWidget);
      expect(find.byKey(const Key('create_guest_book_fab')), findsOneWidget);

      // Simulate Check-Out on another device: next list returns 403 guest_book_duty_required.
      api.throw403OnList = true;
      await tester.tap(find.byIcon(Icons.refresh));
      await tester.pumpAndSettle();

      expect(find.text('Tamu Lama → Blok A1'), findsNothing);
      expect(find.byKey(const Key('create_guest_book_fab')), findsNothing);
      expect(find.byKey(const Key('guest_book_access_blocked')), findsOneWidget);
    },
  );
}
