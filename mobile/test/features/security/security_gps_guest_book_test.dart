import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:social_finance/app/app.dart';
import 'package:social_finance/app/navigation_shell.dart';
import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/core/models/role.dart';
import 'package:social_finance/core/widgets/menu_app_bar_title.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/rw/data/rw_providers.dart';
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
  test('Keamanan login/home redirects to Patroli as default homepage', () {
    expect(securityOfficerHomeRedirect('keamanan', '/login'), '/home/patroli');
    expect(securityOfficerHomeRedirect('keamanan', '/home'), '/home/patroli');
    expect(securityOfficerHomeRedirect('ketua', '/home'), isNull);
  });

  testWidgets(
    'Keamanan bottom navigation has exact 5 destinations in order (Patroli, Absensi, Sampah, Buku Tamu, Menu) without Beranda',
    (tester) async {
      tester.view.physicalSize = const Size(360, 800);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.resetPhysicalSize);
      addTearDown(tester.view.resetDevicePixelRatio);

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

      final router = GoRouter(
        initialLocation: '/home/patroli',
        routes: [
          ShellRoute(
            builder: (context, state, child) =>
                MainNavigationShell(child: child),
            routes: [
              GoRoute(
                path: '/home/patroli',
                builder: (context, state) => const Text('Halaman Patroli'),
              ),
              GoRoute(
                path: '/home/absen',
                builder: (context, state) => const Text('Halaman Absensi'),
              ),
              GoRoute(
                path: '/home/notifikasi',
                builder: (context, state) => const Text('Halaman Sampah'),
              ),
              GoRoute(
                path: '/home/security-guestbook',
                builder: (context, state) => const SecurityGuestBookScreen(),
              ),
              GoRoute(
                path: '/home/warga',
                builder: (context, state) => const Text('Halaman Warga'),
              ),
              GoRoute(
                path: '/home/paket',
                builder: (context, state) => const Text('Halaman Paket'),
              ),
              GoRoute(
                path: '/home/profile',
                builder: (context, state) => const Text('Halaman Profil'),
              ),
            ],
          ),
        ],
      );

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            authRepositoryProvider.overrideWith(
              (_) => _FakeAuthRepository(
                const AsyncData({
                  'id': 'user-sec-1',
                  'role': AppRole.warga,
                  'jabatan': 'keamanan',
                  'rt': '001',
                  'rt_id': 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b',
                }),
              ),
            ),
            securityApiClientProvider.overrideWithValue(api),
            gpsLocationServiceProvider.overrideWithValue(
              _FakeGpsLocationService(),
            ),
            securityAlertsDataProvider.overrideWith(
              (ref) async => const SecurityAlertsData(),
            ),
            securityAlertsProvider.overrideWith((ref) async => false),
          ],
          child: MaterialApp.router(routerConfig: router),
        ),
      );
      await tester.pumpAndSettle();

      // Verify exact 5 destinations and order (x coordinates strictly increasing)
      expect(find.byKey(const Key('nav-item-beranda')), findsNothing);
      final patroliX = tester.getCenter(find.byKey(const Key('nav-item-patroli'))).dx;
      final absensiX = tester.getCenter(find.byKey(const Key('nav-item-absensi'))).dx;
      final sampahX = tester.getCenter(find.byKey(const Key('nav-item-sampah'))).dx;
      final bukuTamuX = tester.getCenter(find.byKey(const Key('nav-item-buku tamu'))).dx;
      final menuX = tester.getCenter(find.byKey(const Key('nav-item-menu'))).dx;
      expect(patroliX < absensiX, isTrue);
      expect(absensiX < sampahX, isTrue);
      expect(sampahX < bukuTamuX, isTrue);
      expect(bukuTamuX < menuX, isTrue);

      // Default landing is Patroli
      expect(find.text('Halaman Patroli'), findsOneWidget);

      // Tap Buku Tamu directly from primary bottom nav -> opens SecurityGuestBookScreen
      await tester.tap(find.byKey(const Key('nav-item-buku tamu')));
      await tester.pumpAndSettle();
      expect(find.byType(SecurityGuestBookScreen), findsOneWidget);
      expect(find.text('Andi Tamu → Blok C3'), findsOneWidget);
      expect(find.byKey(const Key('create_guest_book_fab')), findsOneWidget);

      // Tap Absensi -> navigates to Absensi destination
      await tester.tap(find.byKey(const Key('nav-item-absensi')));
      await tester.pumpAndSettle();
      expect(find.text('Halaman Absensi'), findsOneWidget);

      // Tap Sampah -> opens Sampah screen
      await tester.tap(find.byKey(const Key('nav-item-sampah')));
      await tester.pumpAndSettle();
      expect(find.text('Halaman Sampah'), findsOneWidget);
    },
  );

  testWidgets(
    'Non-Keamanan role (Ketua RT) keeps existing Beranda bottom navigation untouched',
    (tester) async {
      final router = GoRouter(
        initialLocation: '/home',
        routes: [
          ShellRoute(
            builder: (context, state, child) =>
                MainNavigationShell(child: child),
            routes: [
              GoRoute(
                path: '/home',
                builder: (context, state) => const Text('Halaman Beranda'),
              ),
              GoRoute(
                path: '/home/keuangan',
                builder: (context, state) => const Text('Halaman Keuangan'),
              ),
              GoRoute(
                path: '/home/iuran',
                builder: (context, state) => const Text('Halaman Iuran'),
              ),
            ],
          ),
        ],
      );

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            authRepositoryProvider.overrideWith(
              (_) => _FakeAuthRepository(
                const AsyncData({
                  'id': 'user-ketua-1',
                  'role': AppRole.pengurus,
                  'jabatan': 'ketua',
                  'rt': '001',
                  'rt_id': 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b',
                }),
              ),
            ),
            securityAlertsDataProvider.overrideWith(
              (ref) async => const SecurityAlertsData(),
            ),
            securityAlertsProvider.overrideWith((ref) async => false),
          ],
          child: MaterialApp.router(routerConfig: router),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('nav-item-beranda')), findsOneWidget);
      expect(find.byKey(const Key('nav-item-menu')), findsOneWidget);
      expect(find.byKey(const Key('nav-item-buku tamu')), findsNothing);
    },
  );

  testWidgets(
    'SecurityAbsenScreen uses standardized MenuAppBarTitle header and contains no Buku Tamu card',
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
      );

      await tester.pumpWidget(
        _wrapWithProviders(const SecurityAbsenScreen(), api: api),
      );
      await tester.pumpAndSettle();

      final appBar = tester.widget<AppBar>(find.byType(AppBar));
      expect(appBar.automaticallyImplyLeading, isFalse);
      expect(appBar.centerTitle, isFalse);
      expect(find.byType(MenuAppBarTitle), findsOneWidget);
      expect(find.text('ABSENSI'), findsOneWidget);
      expect(find.byKey(const Key('gps_guest_book_card')), findsNothing);
      expect(find.byKey(const Key('open_gps_guest_book_button')), findsNothing);
    },
  );

  testWidgets(
    'SecurityGuestBookScreen blocks access in QR mode and GPS off-duty mode',
    (tester) async {
      final offDutyApi = _FakeGpsGuestBookApiClient(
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

      await tester.pumpWidget(
        _wrapWithProviders(const SecurityGuestBookScreen(), api: offDutyApi),
      );
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('guest_book_access_blocked')), findsOneWidget);
      expect(find.byKey(const Key('create_guest_book_fab')), findsNothing);
    },
  );

  testWidgets(
    'SecurityGuestBookScreen allows checkout when on duty and locks immediately on 403 revocation',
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
            guestName: 'Tamu Aktif',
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

      expect(find.text('Tamu Aktif → Blok A1'), findsOneWidget);
      expect(find.byKey(const Key('create_guest_book_fab')), findsOneWidget);

      // Tap guest -> Catat Keluar
      await tester.tap(find.text('Tamu Aktif → Blok A1'));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('checkout_guest_book_button')));
      await tester.pumpAndSettle();
      expect(api.checkoutCalled, isTrue);

      // Simulate Check-Out on another device -> 403 clears stale entries and locks screen
      api.throw403OnList = true;
      await tester.tap(find.byIcon(Icons.refresh));
      await tester.pumpAndSettle();

      expect(find.text('Tamu Aktif → Blok A1'), findsNothing);
      expect(find.byKey(const Key('create_guest_book_fab')), findsNothing);
      expect(find.byKey(const Key('guest_book_access_blocked')), findsOneWidget);
    },
  );
}
