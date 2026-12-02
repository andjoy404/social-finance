import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:social_finance/app/navigation_shell.dart';
import 'package:social_finance/core/api/auth_service.dart';
import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/core/api/device_id_service.dart';
import 'package:social_finance/core/api/models.dart';
import 'package:social_finance/core/models/role.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/kas/presentation/screens/kas_report_screen.dart';
import 'package:social_finance/features/notification/data/notification_repository.dart';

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

Map<String, dynamic> buildWargaUser({
  String? jabatan,
  required List<String> effectivePermissions,
  String rwId = 'rw-016',
}) {
  final label = jabatan ?? 'warga';
  return {
    'id': 'user-$label-002',
    'name': '$label-002',
    'email': '$label-002@local.com',
    'role': AppRole.warga,
    'system_role': null,
    'jabatan': jabatan,
    'rt_id': 'rt-002',
    'rt': '002',
    'rt_name': '002',
    'rw_id': rwId,
    'rw_name': '016',
    'rt_rw': 16,
    'effective_permissions': effectivePermissions,
    'rw_memberships': jabatan == null
        ? const <Map<String, dynamic>>[]
        : [
            {
              'rw_id': rwId,
              'rw_number': 16,
              'rw_name': '016',
              'jabatan': jabatan,
              'source': 'rt_inferred',
            },
          ],
  };
}

Widget buildNavShellApp({
  required Map<String, dynamic> user,
  required List<String> visitedRoutes,
}) {
  final router = GoRouter(
    initialLocation: '/home',
    routes: [
      ShellRoute(
        builder: (context, state, child) => MainNavigationShell(child: child),
        routes: [
          GoRoute(
            path: '/home',
            builder: (context, state) {
              visitedRoutes.add(state.uri.toString());
              return const Scaffold(body: Center(child: Text('BERANDA_PAGE')));
            },
          ),
          GoRoute(
            path: '/home/keuangan',
            builder: (context, state) {
              visitedRoutes.add(state.uri.toString());
              return const Scaffold(body: Center(child: Text('RT_KEUANGAN_SCREEN')));
            },
          ),
          GoRoute(
            path: '/home/kas',
            builder: (context, state) {
              visitedRoutes.add(state.uri.toString());
              return const Scaffold(body: Center(child: Text('RT_KAS_SCREEN')));
            },
          ),
          GoRoute(
            path: '/home/iuran',
            builder: (context, state) {
              visitedRoutes.add(state.uri.toString());
              return const Scaffold(body: Center(child: Text('IURAN_PAGE')));
            },
          ),
          GoRoute(
            path: '/rw/:rwId/keuangan',
            builder: (context, state) {
              visitedRoutes.add(state.uri.toString());
              return const Scaffold(body: Center(child: Text('DATA_RW_SCREEN')));
            },
          ),
        ],
      ),
    ],
  );

  return ProviderScope(
    overrides: [
      authRepositoryProvider.overrideWith((ref) => _MockAuthRepo(user)),
      notificationUnreadCountProvider.overrideWith(
        (ref) => _NotificationUnreadCountMock(0),
      ),
    ],
    child: MaterialApp.router(routerConfig: router),
  );
}

void main() {
  const financeReadPerms = [
    'finance.read',
    'activities.read',
    'announcements.read',
    'banner_templates.read',
    'organization.read',
  ];

  group('Keuangan & Kas Destination Parity — Warga, Sosial, Operasional', () {
    test('AuthUser.fromJson parses effective_permissions containing finance.read', () {
      final parsed = AuthUser.fromJson({
        'id': 'u-1',
        'full_name': 'sosial-002',
        'email': 'sosial-002@local.com',
        'role': 'warga',
        'jabatan': 'sosial',
        'rt_id': 'rt-002',
        'effective_permissions': financeReadPerms,
      });

      expect(parsed.effectivePermissionsAvailable, isTrue);
      expect(parsed.effectivePermissions, contains('finance.read'));
    });

    for (final entry in <String, String?>{
      'Warga biasa': null,
      'Sosial': 'sosial',
      'Operasional': 'operasional',
    }.entries) {
      final label = entry.key;
      final jabatan = entry.value;

      testWidgets(
        '$label membuka halaman Keuangan yang sama (/home/keuangan), BUKAN Data RW',
        (tester) async {
          final visited = <String>[];
          final user = buildWargaUser(
            jabatan: jabatan,
            effectivePermissions: financeReadPerms,
          );

          await tester.pumpWidget(buildNavShellApp(user: user, visitedRoutes: visited));
          await tester.pumpAndSettle();

          expect(find.text('Keuangan'), findsOneWidget);
          await tester.tap(find.text('Keuangan'));
          await tester.pumpAndSettle();

          expect(find.text('RT_KEUANGAN_SCREEN'), findsOneWidget);
          expect(find.text('DATA_RW_SCREEN'), findsNothing);
          expect(visited.last, '/home/keuangan');
        },
      );

      testWidgets(
        '$label membuka halaman Kas yang sama (/home/kas), BUKAN Data RW',
        (tester) async {
          final visited = <String>[];
          final user = buildWargaUser(
            jabatan: jabatan,
            effectivePermissions: financeReadPerms,
          );

          await tester.pumpWidget(buildNavShellApp(user: user, visitedRoutes: visited));
          await tester.pumpAndSettle();

          // Open Menu sheet and tap Kas
          await tester.tap(find.text('Menu'));
          await tester.pumpAndSettle();

          expect(find.text('Kas'), findsOneWidget);
          await tester.tap(find.text('Kas'));
          await tester.pumpAndSettle();

          expect(find.text('RT_KAS_SCREEN'), findsOneWidget);
          expect(find.text('DATA_RW_SCREEN'), findsNothing);
          expect(visited.last, '/home/kas');
        },
      );
    }

    test('KasReportAccess preserves read-only RBAC for Sosial & Operasional (no admin export/print) and blocks Keamanan', () {
      for (final jab in ['sosial', 'operasional']) {
        final access = KasReportAccess.from(
          systemRole: null,
          jabatan: jab,
          role: 'warga',
        );
        expect(access.canView, isTrue, reason: '$jab can view Kas report read-only');
        expect(access.canExportXlsx, isFalse, reason: '$jab must NOT export XLSX');
        expect(access.canPrint, isFalse, reason: '$jab must NOT print privileged report');
      }

      final keamananAccess = KasReportAccess.from(
        systemRole: null,
        jabatan: 'keamanan',
        role: 'warga',
      );
      expect(keamananAccess.canView, isFalse);
    });

    testWidgets(
      'Menu sheet hides Lokasi Dana for Warga, Sosial, and Operasional while showing Kas',
      (tester) async {
        for (final jab in <String?>[null, 'sosial', 'operasional']) {
          final visited = <String>[];
          final user = buildWargaUser(
            jabatan: jab,
            effectivePermissions: financeReadPerms,
          );
          await tester.pumpWidget(buildNavShellApp(user: user, visitedRoutes: visited));
          await tester.pumpAndSettle();

          await tester.tap(find.text('Menu'));
          await tester.pumpAndSettle();

          expect(find.text('Kas'), findsOneWidget);
          expect(find.text('Lokasi Dana'), findsNothing);
        }
      },
    );

    testWidgets(
      'User without finance.read does NOT automatically see Keuangan tab',
      (tester) async {
        final visited = <String>[];
        final user = buildWargaUser(
          jabatan: 'sosial',
          effectivePermissions: const [
            'activities.read',
            'announcements.read',
            'organization.read',
          ],
        );

        await tester.pumpWidget(buildNavShellApp(user: user, visitedRoutes: visited));
        await tester.pumpAndSettle();

        expect(find.text('Keuangan'), findsNothing);
      },
    );
  });
}
