import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/core/api/auth_service.dart';
import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/core/models/role.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/dashboard/data/community_repository.dart';
import 'package:social_finance/features/dashboard/data/models/community_models.dart';
import 'package:social_finance/features/dashboard/presentation/screens/dashboard_screen.dart';
import 'package:social_finance/features/iuran/data/iuran_providers.dart';
import 'package:social_finance/features/warga/data/api_warga_models.dart';
import 'package:social_finance/features/warga/data/warga_providers.dart';

class _FakeAuthRepo extends AuthRepository {
  _FakeAuthRepo(Map<String, dynamic> user)
    : super(
        authService: AuthService(ApiClient()),
        apiClient: ApiClient(),
      ) {
    state = AsyncData(user);
  }
}

class _FakeWargaListNotifier extends WargaListNotifier {
  @override
  Future<List<MappedResident>> build() async => const [];
}

class _NoopOverdueNotifier extends OverdueWarningSummaryNotifier {
  @override
  Future<void> refresh({bool throttled = false}) async {}
}

HomeDashboardData _sampleDashboard() {
  return const HomeDashboardData(
    greeting: 'Selamat Siang',
    userName: 'Warga Test',
    userRole: 'warga',
    userJabatan: '',
    rtName: 'RT 001 Urena',
    rt: '001',
    rw: '001',
    banners: [],
    upcomingActivities: [],
    security: SecurityOnDutyInfo(
      isAvailable: true,
      message: 'Petugas keamanan sedang bertugas.',
      subtext: 'Shift aktif',
      officers: [
        SecurityOfficer(
          id: 'u-sec-1',
          name: 'Pak Satpam Bertugas',
          shift: 'Siang (08:00 - 20:00)',
          phone: '081234567890',
        ),
        SecurityOfficer(
          id: 'u-sec-2',
          name: 'Pak Satpam Tanpa HP',
          shift: 'Siang (08:00 - 20:00)',
          phone: null,
        ),
      ],
    ),
    organization: OrganizationStructure(
      rtId: 'rt-1',
      rtName: 'RT 001 Urena',
      rtNumber: '001',
      rwNumber: '001',
      nodes: [
        OrgNode(
          position: 'ketua',
          positionLabel: 'Ketua RT',
          level: 1,
          parentPosition: '',
          members: [
            OrgMember(
              userId: 'u-ketua',
              membershipId: 'm-ketua',
              name: 'Pak Ketua RT',
              jabatan: 'ketua',
              phone: '081111111111',
            ),
          ],
        ),
        OrgNode(
          position: 'kebersihan',
          positionLabel: 'Kebersihan',
          level: 4,
          parentPosition: 'ketua',
          members: [
            OrgMember(
              userId: 'u-keb',
              membershipId: 'm-keb',
              name: 'Pak Kebersihan',
              jabatan: 'kebersihan',
              phone: '084444444444',
            ),
          ],
        ),
        OrgNode(
          position: 'keamanan',
          positionLabel: 'Keamanan',
          level: 4,
          parentPosition: 'ketua',
          members: [
            OrgMember(
              userId: 'u-sec-org-1',
              membershipId: 'm-sec-1',
              name: 'Pak Keamanan Org',
              jabatan: 'keamanan',
              phone: '086666666666',
            ),
            OrgMember(
              userId: 'u-sec-org-2',
              membershipId: 'm-sec-2',
              name: 'Pak Keamanan Org Kosong',
              jabatan: 'keamanan',
              phone: null,
            ),
          ],
        ),
      ],
    ),
  );
}

Widget _buildApp(Map<String, dynamic> user) {
  return ProviderScope(
    overrides: [
      authRepositoryProvider.overrideWith((ref) => _FakeAuthRepo(user)),
      homeDashboardFutureProvider.overrideWith((ref) async => _sampleDashboard()),
      wargaListProvider.overrideWith(() => _FakeWargaListNotifier()),
      overdueWarningSummaryProvider.overrideWith(() => _NoopOverdueNotifier()),
    ],
    child: const MaterialApp(
      home: DashboardScreen(),
    ),
  );
}

void main() {
  group('DashboardScreen — Security Officer Phone Visibility & Privacy', () {
    testWidgets(
      'Beranda & Org Chart expose Petugas Keamanan phone for warga role and hide non-Keamanan phones',
      (tester) async {
        tester.view.physicalSize = const Size(800, 2200);
        tester.view.devicePixelRatio = 1.0;
        addTearDown(tester.view.resetPhysicalSize);
        addTearDown(tester.view.resetDevicePixelRatio);

        await tester.pumpWidget(
          _buildApp({
            'id': 'u-warga',
            'role': AppRole.warga,
            'system_role': 'user',
            'jabatan': '',
          }),
        );
        await tester.pumpAndSettle();

        // Beranda: on-duty security officers show phone & fallback
        expect(find.text('Pak Satpam Bertugas'), findsOneWidget);
        expect(find.text('081234567890'), findsOneWidget);
        expect(find.text('Pak Satpam Tanpa HP'), findsOneWidget);
        expect(find.text('Nomor telepon tidak tersedia'), findsOneWidget);

        // Org Chart: tap Keamanan node -> shows phone & fallback
        await tester.tap(find.byKey(const ValueKey('org-badge-keamanan')));
        await tester.pumpAndSettle();
        expect(find.text('Pak Keamanan Org'), findsOneWidget);
        expect(find.text('086666666666'), findsOneWidget);
        expect(find.text('Pak Keamanan Org Kosong'), findsOneWidget);
        // 1 on Beranda + 1 in modal = 2 fallback texts
        expect(find.text('Nomor telepon tidak tersedia'), findsNWidgets(2));

        // Close bottom sheet
        await tester.tapAt(const Offset(10, 10));
        await tester.pumpAndSettle();

        // Org Chart: tap Ketua RT node -> MUST NOT show phone
        await tester.tap(find.byKey(const ValueKey('org-badge-ketua')));
        await tester.pumpAndSettle();
        expect(find.text('Pak Ketua RT'), findsOneWidget);
        expect(find.text('081111111111'), findsNothing);

        // Close bottom sheet
        await tester.tapAt(const Offset(10, 10));
        await tester.pumpAndSettle();

        // Org Chart: tap Kebersihan node -> MUST NOT show phone
        await tester.tap(find.byKey(const ValueKey('org-badge-kebersihan')));
        await tester.pumpAndSettle();
        expect(find.text('Pak Kebersihan'), findsOneWidget);
        expect(find.text('084444444444'), findsNothing);
      },
    );

    testWidgets(
      'Beranda exposes Petugas Keamanan phone for bendahara role as well',
      (tester) async {
        tester.view.physicalSize = const Size(800, 2200);
        tester.view.devicePixelRatio = 1.0;
        addTearDown(tester.view.resetPhysicalSize);
        addTearDown(tester.view.resetDevicePixelRatio);

        await tester.pumpWidget(
          _buildApp({
            'id': 'u-bend',
            'role': AppRole.pengurus,
            'system_role': 'user',
            'jabatan': 'bendahara',
          }),
        );
        await tester.pumpAndSettle();

        expect(find.text('081234567890'), findsOneWidget);
        expect(find.text('Nomor telepon tidak tersedia'), findsOneWidget);
      },
    );
  });
}
