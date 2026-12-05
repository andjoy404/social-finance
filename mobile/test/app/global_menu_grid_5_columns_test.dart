import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:social_finance/app/navigation_shell.dart';
import 'package:social_finance/core/models/role.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/rw/data/rw_providers.dart';
import 'package:social_finance/features/security/data/security_models.dart';

class _FakeAuthRepo extends StateNotifier<AsyncValue<Map<String, dynamic>?>?>
    implements AuthRepository {
  _FakeAuthRepo(super.state);
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

GoRouter _buildShellRouter({String initialLocation = '/home'}) {
  return GoRouter(
    initialLocation: initialLocation,
    routes: [
      ShellRoute(
        builder: (context, state, child) => MainNavigationShell(child: child),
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
            path: '/home/kas',
            builder: (context, state) => const Text('Halaman Kas'),
          ),
          GoRoute(
            path: '/home/iuran',
            builder: (context, state) => const Text('Halaman Iuran'),
          ),
          GoRoute(
            path: '/home/patroli',
            builder: (context, state) => const Text('Halaman Patroli'),
          ),
          GoRoute(
            path: '/home/monitoring',
            builder: (context, state) => const Text('Halaman Sampah'),
          ),
        ],
      ),
    ],
  );
}

Future<void> _pumpRole(
  WidgetTester tester, {
  required Map<String, dynamic> user,
  Size size = const Size(412, 915),
  String initialLocation = '/home',
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.resetPhysicalSize);
  addTearDown(tester.view.resetDevicePixelRatio);

  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        authRepositoryProvider.overrideWith(
          (_) => _FakeAuthRepo(AsyncData(user)),
        ),
        securityAlertsDataProvider.overrideWith(
          (ref) async => const SecurityAlertsData(),
        ),
        securityAlertsProvider.overrideWith((ref) async => false),
      ],
      child: MaterialApp.router(
        routerConfig: _buildShellRouter(initialLocation: initialLocation),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  const allowedRtId = 'a95c1cb5-2f67-4ea5-9197-bfec537b6d7b';

  final kasEligibleRoles = <String, Map<String, dynamic>>{
    'Ketua RT': {
      'id': 'u-ketua',
      'role': AppRole.pengurus,
      'jabatan': 'ketua',
      'rt': '002',
      'rt_id': allowedRtId,
      'effective_permissions': [
        'finance.read',
        'security.schedule.read',
        'security.guest_book',
        'patrol.read',
        'paket.read',
      ],
    },
    'Wakil Ketua': {
      'id': 'u-wakil',
      'role': AppRole.pengurus,
      'jabatan': 'wakil_ketua',
      'rt': '002',
      'rt_id': allowedRtId,
    },
    'Sekretaris': {
      'id': 'u-sekretaris',
      'role': AppRole.pengurus,
      'jabatan': 'sekretaris',
      'rt': '002',
      'rt_id': allowedRtId,
    },
    'Bendahara': {
      'id': 'u-bendahara',
      'role': AppRole.bendahara,
      'jabatan': 'bendahara',
      'rt': '002',
      'rt_id': allowedRtId,
    },
    'Sosial': {
      'id': 'u-sosial',
      'role': AppRole.pengurus,
      'jabatan': 'sosial',
      'rt': '002',
      'rt_id': allowedRtId,
    },
    'Operasional': {
      'id': 'u-ops',
      'role': AppRole.pengurus,
      'jabatan': 'operasional',
      'rt': '002',
      'rt_id': allowedRtId,
    },
    'Warga': {
      'id': 'u-warga',
      'role': AppRole.warga,
      'jabatan': '',
      'rt': '002',
      'rt_id': allowedRtId,
    },
  };

  final kasIneligibleRoles = <String, Map<String, dynamic>>{
    'Keamanan': {
      'id': 'u-keamanan',
      'role': AppRole.pengurus,
      'jabatan': 'keamanan',
      'rt': '002',
      'rt_id': allowedRtId,
    },
    'Kebersihan': {
      'id': 'u-kebersihan',
      'role': AppRole.warga,
      'jabatan': 'kebersihan',
      'rt': '002',
      'rt_id': allowedRtId,
    },
    'Anggota RT': {
      'id': 'u-anggota-rt',
      'role': AppRole.pengurus,
      'jabatan': 'anggota_rt',
      'rt': '002',
      'rt_id': allowedRtId,
    },
    'Humas (tanpa RW)': {
      'id': 'u-humas',
      'role': AppRole.pengurus,
      'jabatan': 'humas',
      'rt': '002',
      'rt_id': allowedRtId,
    },
  };

  for (final entry in kasEligibleRoles.entries) {
    testWidgets(
      '${entry.key}: Static Main Menu has 5 items with Iuran centered (Beranda | Keuangan | Iuran | Kas | Menu), no duplicate KAS/Iuran, and Expanded Menu uses 5 columns',
      (tester) async {
        await _pumpRole(tester, user: entry.value);

        // Static Main Menu: exact 5 items with Iuran in the exact center slot (index 2 of 5)
        expect(find.byKey(const Key('nav-item-beranda')), findsOneWidget);
        expect(find.byKey(const Key('nav-item-keuangan')), findsOneWidget);
        expect(find.byKey(const Key('nav-item-iuran')), findsOneWidget);
        expect(find.byKey(const Key('nav-item-kas')), findsOneWidget);
        expect(find.byKey(const Key('nav-item-menu')), findsOneWidget);

        // Exact order check: Beranda < Keuangan < Iuran < Kas < Menu
        final xBeranda = tester.getCenter(find.byKey(const Key('nav-item-beranda'))).dx;
        final xKeuangan = tester.getCenter(find.byKey(const Key('nav-item-keuangan'))).dx;
        final xIuran = tester.getCenter(find.byKey(const Key('nav-item-iuran'))).dx;
        final xKas = tester.getCenter(find.byKey(const Key('nav-item-kas'))).dx;
        final xMenu = tester.getCenter(find.byKey(const Key('nav-item-menu'))).dx;
        expect(
          xBeranda < xKeuangan &&
              xKeuangan < xIuran &&
              xIuran < xKas &&
              xKas < xMenu,
          isTrue,
        );

        // Visual center check: Iuran sits at the horizontal midpoint of Static Main Menu bar
        final barCenterX = tester
            .getCenter(find.byKey(const Key('static-main-menu-bar')))
            .dx;
        expect(xIuran, closeTo(barCenterX, 2.0));

        // Tapping Iuran navigates directly to /home/iuran
        await tester.tap(find.byKey(const Key('nav-item-iuran')));
        await tester.pumpAndSettle();
        expect(find.text('Halaman Iuran'), findsOneWidget);

        // Tapping KAS navigates directly to /home/kas
        await tester.tap(find.byKey(const Key('nav-item-kas')));
        await tester.pumpAndSettle();
        expect(find.text('Halaman Kas'), findsOneWidget);

        // Open Expanded Menu -> 5 columns, NO duplicate KAS and NO duplicate Iuran
        await tester.tap(find.byKey(const Key('nav-item-menu')));
        await tester.pumpAndSettle();
        expect(find.byKey(const Key('grid-item-kas')), findsNothing);
        expect(find.byKey(const Key('grid-item-iuran')), findsNothing);
        expect(find.byKey(const Key('nav-item-kas')), findsOneWidget);
        expect(find.byKey(const Key('nav-item-iuran')), findsOneWidget);

        final grid = tester.widget<GridView>(
          find.byKey(const Key('collapsed-menu-grid')),
        );
        final delegate =
            grid.gridDelegate as SliverGridDelegateWithFixedCrossAxisCount;
        expect(delegate.crossAxisCount, 5);
      },
    );
  }

  for (final entry in kasIneligibleRoles.entries) {
    testWidgets(
      '${entry.key}: does NOT receive KAS in Static Main Menu or Expanded Menu, Expanded Menu uses 5 columns',
      (tester) async {
        await _pumpRole(
          tester,
          user: entry.value,
          initialLocation: entry.key == 'Keamanan' ? '/home/patroli' : '/home',
        );

        expect(find.byKey(const Key('nav-item-kas')), findsNothing);

        await tester.tap(find.byKey(const Key('nav-item-menu')));
        await tester.pumpAndSettle();
        expect(find.byKey(const Key('grid-item-kas')), findsNothing);
        expect(find.byKey(const Key('nav-item-kas')), findsNothing);

        final grid = tester.widget<GridView>(
          find.byKey(const Key('collapsed-menu-grid')),
        );
        final delegate =
            grid.gridDelegate as SliverGridDelegateWithFixedCrossAxisCount;
        expect(delegate.crossAxisCount, 5);
      },
    );
  }

  testWidgets(
    'Ketua RT: Static Main Menu (5 items) & Expanded Menu (5 cols multi-row) have zero overflow at 320px narrow screen',
    (tester) async {
      await _pumpRole(
        tester,
        user: kasEligibleRoles['Ketua RT']!,
        size: const Size(320, 640),
      );

      // All 5 Static Main Menu items share the same row Y at 320px, with Iuran centered
      final y1 = tester.getCenter(find.byKey(const Key('nav-item-beranda'))).dy;
      for (final k in const [
        'nav-item-keuangan',
        'nav-item-iuran',
        'nav-item-kas',
        'nav-item-menu',
      ]) {
        expect(tester.getCenter(find.byKey(Key(k))).dy, closeTo(y1, 0.5));
      }
      final barCenterX = tester
          .getCenter(find.byKey(const Key('static-main-menu-bar')))
          .dx;
      expect(
        tester.getCenter(find.byKey(const Key('nav-item-iuran'))).dx,
        closeTo(barCenterX, 2.0),
      );

      // Open Expanded Menu -> items 0..4 on row 1, item 5+ on row 2
      await tester.tap(find.byKey(const Key('nav-item-menu')));
      await tester.pumpAndSettle();

      final gridItems = find.byWidgetPredicate(
        (w) =>
            w.key is ValueKey<String> &&
            (w.key as ValueKey<String>).value.startsWith('grid-item-'),
      );
      expect(gridItems.evaluate().length, greaterThanOrEqualTo(6));

      final row1Y = tester.getTopLeft(gridItems.at(0)).dy;
      for (var i = 1; i < 5; i++) {
        expect(tester.getTopLeft(gridItems.at(i)).dy, closeTo(row1Y, 0.5));
      }
      final row2Y = tester.getTopLeft(gridItems.at(5)).dy;
      expect(row2Y, greaterThan(row1Y));
      expect(tester.takeException(), isNull);
    },
  );
}
