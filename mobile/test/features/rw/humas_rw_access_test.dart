import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:social_finance/app/navigation_shell.dart';
import 'package:social_finance/core/api/auth_service.dart';
import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/core/api/device_id_service.dart';
import 'package:social_finance/core/models/role.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/notification/data/notification_repository.dart';
import 'package:social_finance/features/rw/data/rw_api_client.dart';
import 'package:social_finance/features/rw/data/rw_models.dart';
import 'package:social_finance/features/rw/data/rw_providers.dart';
import 'package:social_finance/features/rw/presentation/screens/rw_keuangan_screen.dart';

class _MockAuthRepo extends AuthRepository {
  _MockAuthRepo(Map<String, dynamic>? user)
      : super(
          authService: AuthService(
            ApiClient(baseUrl: 'http://test.local'),
            _FakeDeviceId(),
          ),
          apiClient: ApiClient(baseUrl: 'http://test.local'),
        ) {
    state = AsyncData(user);
  }
}

class _FakeDeviceId extends DeviceIdService {
  @override
  Future<String> getDeviceId() async => 'test-device';
}

class _NotificationUnreadCountMock extends StateNotifier<int>
    implements NotificationUnreadCountNotifier {
  _NotificationUnreadCountMock(super.initial);
  @override
  Future<void> refresh() async {}
  @override
  void decrement() {
    if (state > 0) state = state - 1;
  }
  @override
  void clear() {
    state = 0;
  }
}

class _FakeRwApiClient extends RwApiClient {
  _FakeRwApiClient() : super(ApiClient(baseUrl: 'http://test.local'));

  @override
  Future<RwDashboardSummary> getDashboard(String rwId, {String? period}) async =>
      const RwDashboardSummary(
        totalRts: 1,
        totalLocations: 0,
        totalBalance: '0',
        totalIncome: '0',
        totalExpense: '0',
        transactionCount: 0,
      );
  @override
  Future<RwKasReport> getKas(String rwId, {String? period}) async =>
      const RwKasReport(
        totalIncome: '0',
        totalExpense: '0',
        netBalance: '0',
        transactionCount: 0,
      );
  @override
  Future<RwKasReportDetail> getKasReportDetail(
    String rwId, {
    String? period,
    String? startDate,
    String? endDate,
  }) async =>
      const RwKasReportDetail(
        period: '',
        startDate: '',
        endDate: '',
        openingBalance: '0.00',
        totalIncome: '0',
        totalExpense: '0',
        netBalance: '0',
        transactionCount: 0,
      );
  @override
  Future<RwTransactionsResponse> getTransactions({
    required String rwId,
    String? period,
    String? startDate,
    String? endDate,
    int page = 1,
    int pageSize = 20,
    String? type,
    String? categoryId,
  }) async =>
      const RwTransactionsResponse(
        data: [],
        pagination: RwPaginationInfo(page: 1, pageSize: 20, total: 0, totalPages: 1),
      );
  @override
  Future<List<RwFundLocation>> getLocations(String rwId, {String? category, bool? isActive}) async =>
      const [];
  @override
  Future<RwNotificationLogsPage> getNotifications(
    String rwId, {
    int page = 1,
    int pageSize = 20,
    String? eventType,
  }) async =>
      const RwNotificationLogsPage(items: [], page: 1, pageSize: 20, total: 0, totalPages: 1);
  @override
  Future<List<RwNotificationTemplate>> listNotificationTemplates(String rwId, {String? eventType}) async =>
      const [];
}

Map<String, dynamic> humasUser({
  required String rwId,
  String source = 'explicit',
  bool includeRwMembership = true,
}) {
  return {
    'id': 'user-humas',
    'email': 'humas@test.com',
    'name': 'Humas RW',
    'role': AppRole.pengurus,
    'jabatan': 'humas',
    'rt': '001',
    'rw': '002',
    'rw_id': rwId,
    'rw_memberships': includeRwMembership
        ? [
            {
              'rw_id': rwId,
              'rw_name': 'RW 002',
              'rw_number': 2,
              'jabatan': 'humas',
              'source': source,
            }
          ]
        : <Map<String, dynamic>>[],
  };
}

Widget _navShellApp({
  required Map<String, dynamic>? user,
  String initialLocation = '/home',
}) {
  final router = GoRouter(
    initialLocation: initialLocation,
    routes: [
      ShellRoute(
        builder: (context, state, child) => MainNavigationShell(child: child),
        routes: [
          GoRoute(path: '/home', builder: (_, _) => const Text('Home')),
          GoRoute(path: '/home/keuangan', builder: (_, _) => const Text('RT Keuangan')),
          GoRoute(path: '/home/kas', builder: (_, _) => const Text('RT Kas')),
          GoRoute(path: '/home/iuran', builder: (_, _) => const Text('Iuran')),
          GoRoute(path: '/home/notifikasi', builder: (_, _) => const Text('Notifikasi')),
          GoRoute(path: '/home/profile', builder: (_, _) => const Text('Profil')),
          GoRoute(
            path: '/rw/:rwId/keuangan',
            builder: (_, state) {
              final rwId = state.pathParameters['rwId']!;
              final tab = state.uri.queryParameters['tab'];
              final initialTab = switch (tab) {
                'kas' => 1,
                'lokasi' => 2,
                'notifikasi' => 3,
                _ => 0,
              };
              return RwKeuanganScreen(rwId: rwId, initialTab: initialTab);
            },
          ),
        ],
      ),
    ],
  );
  return ProviderScope(
    overrides: [
      authRepositoryProvider.overrideWith((ref) => _MockAuthRepo(user)),
      notificationUnreadCountProvider.overrideWith((ref) => _NotificationUnreadCountMock(0)),
      rwApiClientProvider.overrideWithValue(_FakeRwApiClient()),
    ],
    child: MaterialApp.router(routerConfig: router),
  );
}

void main() {
  group('Humas RW Keuangan/Kas navigation', () {
    testWidgets('Humas with RW scope sees Keuangan in bottom nav and Kas in drawer', (tester) async {
      await tester.pumpWidget(_navShellApp(user: humasUser(rwId: 'rw-002')));
      await tester.pumpAndSettle();

      expect(find.text('Keuangan'), findsOneWidget);
      expect(find.text('Iuran'), findsOneWidget);

      await tester.tap(find.byKey(const Key('nav-item-menu')));
      await tester.pumpAndSettle();
      expect(find.text('Kas'), findsWidgets);
      expect(find.text('Lokasi Dana'), findsNothing);
    });

    testWidgets('Humas without RW scope does not see Keuangan/Kas RW menus', (tester) async {
      final user = {
        'id': 'user-humas',
        'email': 'humas@test.com',
        'name': 'Humas No RW',
        'role': AppRole.pengurus,
        'jabatan': 'humas',
        'rt': '001',
        'rw_memberships': <Map<String, dynamic>>[],
      };
      await tester.pumpWidget(_navShellApp(user: user));
      await tester.pumpAndSettle();

      expect(find.text('Keuangan'), findsNothing);
      await tester.tap(find.byKey(const Key('nav-item-menu')));
      await tester.pumpAndSettle();
      expect(find.text('Kas'), findsNothing);
    });

    testWidgets('Tapping Keuangan as Humas routes to RW beranda read-only view', (tester) async {
      await tester.pumpWidget(_navShellApp(user: humasUser(rwId: 'rw-002')));
      await tester.pumpAndSettle();

      await tester.tap(find.text('Keuangan'));
      await tester.pumpAndSettle();

      expect(find.text('RT Keuangan'), findsNothing);
      final tabBar = tester.widget<TabBar>(find.byType(TabBar));
      expect(tabBar.controller!.index, 0);
      expect(find.text('BERANDA'), findsOneWidget);
    });

    testWidgets('Tapping Kas as Humas routes to RW kas read-only view', (tester) async {
      await tester.pumpWidget(_navShellApp(user: humasUser(rwId: 'rw-002')));
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('nav-item-menu')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Kas').last);
      await tester.pumpAndSettle();

      expect(find.text('RT Kas'), findsNothing);
      final tabBar = tester.widget<TabBar>(find.byType(TabBar));
      expect(tabBar.controller!.index, 1);
      expect(find.text('KAS RW'), findsWidgets);
    });
  });

  group('Humas RW Keuangan screen read-only scope', () {
    Widget rwKeuanganApp({
      required Map<String, dynamic>? user,
      int initialTab = 0,
      String rwId = 'rw-002',
    }) {
      return ProviderScope(
        overrides: [
          authRepositoryProvider.overrideWith((ref) => _MockAuthRepo(user)),
          rwApiClientProvider.overrideWithValue(_FakeRwApiClient()),
        ],
        child: MaterialApp(
          home: RwKeuanganScreen(rwId: rwId, initialTab: initialTab),
        ),
      );
    }

    testWidgets('explicit Humas sees BERANDA and KAS but no LOKASI DANA', (tester) async {
      await tester.pumpWidget(rwKeuanganApp(user: humasUser(rwId: 'rw-002', source: 'explicit')));
      await tester.pumpAndSettle();

      expect(find.text('BERANDA'), findsOneWidget);
      expect(find.text('KAS'), findsOneWidget);
      expect(find.text('LOKASI DANA'), findsNothing);
      final tabBar = tester.widget<TabBar>(find.byType(TabBar));
      expect(tabBar.controller!.index, 0);
    });

    testWidgets('rt_inferred Humas sees BERANDA and KAS read-only, no LOKASI DANA/NOTIFIKASI', (tester) async {
      await tester.pumpWidget(rwKeuanganApp(user: humasUser(rwId: 'rw-002', source: 'rt_inferred')));
      await tester.pumpAndSettle();

      expect(find.text('BERANDA'), findsOneWidget);
      expect(find.text('KAS'), findsOneWidget);
      expect(find.text('LOKASI DANA'), findsNothing);
      expect(find.text('NOTIFIKASI'), findsNothing);
      final tabBar = tester.widget<TabBar>(find.byType(TabBar));
      expect(tabBar.controller!.index, 0);
    });

    testWidgets('initialTab=1 (tab=kas deep link) opens KAS tab content', (tester) async {
      await tester.pumpWidget(rwKeuanganApp(
        user: humasUser(rwId: 'rw-002', source: 'explicit'),
        initialTab: 1,
      ));
      await tester.pumpAndSettle();

      final tabBar = tester.widget<TabBar>(find.byType(TabBar));
      expect(tabBar.controller!.index, 1);
      // KAS content is rendered (read-only RW Kas screen)
      expect(find.text('KAS RW'), findsWidgets);
    });

    testWidgets('route without parameter defaults to BERANDA tab', (tester) async {
      await tester.pumpWidget(rwKeuanganApp(
        user: humasUser(rwId: 'rw-002', source: 'explicit'),
        initialTab: 0,
      ));
      await tester.pumpAndSettle();

      final tabBar = tester.widget<TabBar>(find.byType(TabBar));
      expect(tabBar.controller!.index, 0);
    });
  });

  group('Other roles unchanged', () {
    testWidgets('Ketua RT still sees Keuangan and Kas menus', (tester) async {
      final user = {
        'id': 'user-ketua',
        'email': 'ketua@test.com',
        'name': 'Ketua RT',
        'role': AppRole.pengurus,
        'jabatan': 'ketua',
        'rt': '001',
        'rw': '002',
        'rw_id': 'rw-002',
        'rw_memberships': [
          {'rw_id': 'rw-002', 'rw_name': 'RW 002', 'jabatan': 'ketua', 'source': 'rt_inferred'}
        ],
      };
      await tester.pumpWidget(_navShellApp(user: user));
      await tester.pumpAndSettle();
      expect(find.text('Keuangan'), findsOneWidget);
      await tester.tap(find.byKey(const Key('nav-item-menu')));
      await tester.pumpAndSettle();
      expect(find.text('Kas'), findsWidgets);
    });

    testWidgets('Bendahara still sees Keuangan and Kas menus', (tester) async {
      final user = {
        'id': 'user-bendahara',
        'email': 'bendahara@test.com',
        'name': 'Bendahara RT',
        'role': AppRole.bendahara,
        'jabatan': 'bendahara',
        'rt': '001',
        'rw': '002',
        'rw_id': 'rw-002',
        'rw_memberships': [
          {'rw_id': 'rw-002', 'rw_name': 'RW 002', 'jabatan': 'bendahara', 'source': 'rt_inferred'}
        ],
      };
      await tester.pumpWidget(_navShellApp(user: user));
      await tester.pumpAndSettle();
      expect(find.text('Keuangan'), findsOneWidget);
      await tester.tap(find.byKey(const Key('nav-item-menu')));
      await tester.pumpAndSettle();
      expect(find.text('Kas'), findsWidgets);
    });
  });
}
