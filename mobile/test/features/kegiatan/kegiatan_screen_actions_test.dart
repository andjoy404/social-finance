import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/core/api/auth_service.dart';
import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/core/storage/app_storage.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/dashboard/data/community_repository.dart';
import 'package:social_finance/features/dashboard/data/models/community_models.dart';
import 'package:social_finance/features/kegiatan/presentation/screens/kegiatan_screen.dart';
import 'package:social_finance/features/warga/data/api_warga_models.dart';
import 'package:social_finance/features/warga/data/warga_providers.dart';

class _FakeWargaListNotifier extends WargaListNotifier {
  @override
  Future<List<MappedResident>> build() async => const <MappedResident>[];
}

class _FakeAuthRepo extends AuthRepository {
  _FakeAuthRepo(Map<String, dynamic> user)
      : super(
          authService: AuthService(ApiClient()),
          apiClient: ApiClient(),
          preferencesStorage: InMemoryPreferencesStorage(),
          secureAuthStorage: InMemorySecureAuthStorage(),
        ) {
    state = AsyncData(user);
  }
}

class _FakeCommunityRepository extends CommunityRepository {
  List<CommunityActivity> activities;
  final List<String> publishedIds = [];
  final List<String> cancelledIds = [];
  final List<String> archivedIds = [];
  final List<String> deletedIds = [];
  Completer<void>? publishCompleter;
  Completer<void>? cancelCompleter;

  _FakeCommunityRepository(this.activities) : super(dio: Dio());

  @override
  Future<CommunityPage<CommunityActivity>> listActivities({
    String? status,
    String? publicationStatus,
    int page = 1,
    int pageSize = 20,
  }) async {
    return CommunityPage(
      items: List<CommunityActivity>.from(activities),
      page: 1,
      perPage: 20,
      total: activities.length,
      totalPages: 1,
    );
  }

  @override
  Future<void> publishActivity(String id) async {
    publishedIds.add(id);
    if (publishCompleter != null) {
      await publishCompleter!.future;
    }
    activities = activities.map((a) {
      if (a.id != id) return a;
      return CommunityActivity(
        id: a.id,
        rtId: a.rtId,
        title: a.title,
        description: a.description,
        location: a.location,
        startDate: a.startDate,
        endDate: a.endDate,
        status: a.status,
        publicationStatus: 'published',
        showOnBanner: a.showOnBanner,
        createdAt: a.createdAt,
        updatedAt: a.updatedAt,
      );
    }).toList();
  }

  @override
  Future<void> cancelActivity(String id) async {
    cancelledIds.add(id);
    if (cancelCompleter != null) {
      await cancelCompleter!.future;
    }
    activities = activities.map((a) {
      if (a.id != id) return a;
      return CommunityActivity(
        id: a.id,
        rtId: a.rtId,
        title: a.title,
        description: a.description,
        location: a.location,
        startDate: a.startDate,
        endDate: a.endDate,
        status: 'cancelled',
        publicationStatus: a.publicationStatus,
        showOnBanner: false,
        createdAt: a.createdAt,
        updatedAt: a.updatedAt,
      );
    }).toList();
  }

  @override
  Future<void> archiveActivity(String id) async {
    archivedIds.add(id);
  }

  @override
  Future<void> deleteActivity(String id) async {
    deletedIds.add(id);
  }
}

CommunityActivity _makeActivity({
  required String id,
  required String title,
  required String status,
  required String publicationStatus,
}) {
  return CommunityActivity(
    id: id,
    rtId: 'rt-1',
    title: title,
    description: 'Deskripsi $title',
    location: 'Balai Warga',
    startDate: DateTime.utc(2027, 1, 20, 2, 0),
    endDate: DateTime.utc(2027, 1, 20, 8, 0),
    status: status,
    publicationStatus: publicationStatus,
    showOnBanner: true,
    createdAt: DateTime.utc(2027, 1, 1),
    updatedAt: DateTime.utc(2027, 1, 1),
  );
}

void main() {
  testWidgets(
    'KegiatanScreen shows header KEGIATAN, applies Web status/permission visibility for Publish & Batalkan, executes actions with confirmation & loading guard, and avoids overflow on 320dp screen',
    (tester) async {
      // Narrow Android screen (320dp) to verify zero overflow
      tester.view.physicalSize = const Size(320, 800);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(() {
        tester.view.resetPhysicalSize();
        tester.view.resetDevicePixelRatio();
      });

      final repo = _FakeCommunityRepository([
        _makeActivity(
          id: 'act-draft',
          title: 'Kerja Bakti Draft',
          status: 'upcoming',
          publicationStatus: 'draft',
        ),
        _makeActivity(
          id: 'act-pub',
          title: 'Rapat RT Aktif',
          status: 'upcoming',
          publicationStatus: 'published',
        ),
        _makeActivity(
          id: 'act-cancel',
          title: 'Senam Dibatalkan',
          status: 'cancelled',
          publicationStatus: 'published',
        ),
      ]);

      final managerUser = <String, dynamic>{
        'id': 'u-mgr',
        'role': 'pengurus',
        'jabatan': 'ketua',
        'rt': '001',
        'rw': '016',
        'effective_permissions': <String>['activities.create', 'activities.update'],
      };

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            authRepositoryProvider.overrideWith((ref) => _FakeAuthRepo(managerUser)),
            communityRepositoryProvider.overrideWithValue(repo),
            wargaListProvider.overrideWith(_FakeWargaListNotifier.new),
          ],
          child: const MaterialApp(
            home: KegiatanScreen(loadInTest: true),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // 1. Header title is KEGIATAN (not KEGIATAN WARGA)
      expect(find.text('KEGIATAN'), findsOneWidget);
      expect(find.text('KEGIATAN WARGA'), findsNothing);

      // 2. Draft item: Preview, Ubah, Publish, Batalkan, Hapus, Arsip
      expect(find.byKey(const Key('kegiatan-preview-action-act-draft')), findsOneWidget);
      expect(find.byKey(const Key('kegiatan-edit-action-act-draft')), findsOneWidget);
      expect(find.byKey(const Key('kegiatan-publish-action-act-draft')), findsOneWidget);
      expect(find.byKey(const Key('kegiatan-cancel-action-act-draft')), findsOneWidget);
      expect(find.byKey(const Key('kegiatan-delete-action-act-draft')), findsOneWidget);
      expect(find.byKey(const Key('kegiatan-archive-action-act-draft')), findsOneWidget);

      // 3. Published active item: Preview, Ubah, Publish (Terbitkan Ulang), Batalkan, Arsip (NO Hapus)
      expect(find.byKey(const Key('kegiatan-preview-action-act-pub')), findsOneWidget);
      expect(find.byKey(const Key('kegiatan-edit-action-act-pub')), findsOneWidget);
      expect(find.byKey(const Key('kegiatan-publish-action-act-pub')), findsOneWidget);
      expect(find.byKey(const Key('kegiatan-cancel-action-act-pub')), findsOneWidget);
      expect(find.byKey(const Key('kegiatan-delete-action-act-pub')), findsNothing);
      expect(find.byKey(const Key('kegiatan-archive-action-act-pub')), findsOneWidget);

      // 4. Cancelled item: Preview, Ubah, Arsip — NO Publish and NO Batalkan
      await tester.scrollUntilVisible(
        find.byKey(const Key('kegiatan-preview-action-act-cancel')),
        200,
        scrollable: find.byType(Scrollable).last,
      );
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('kegiatan-preview-action-act-cancel')), findsOneWidget);
      expect(find.byKey(const Key('kegiatan-edit-action-act-cancel')), findsOneWidget);
      expect(find.byKey(const Key('kegiatan-archive-action-act-cancel')), findsOneWidget);
      expect(find.byKey(const Key('kegiatan-publish-action-act-cancel')), findsNothing);
      expect(find.byKey(const Key('kegiatan-cancel-action-act-cancel')), findsNothing);

      // 5. Execute Publish on draft with loading state & double-submit protection
      await tester.scrollUntilVisible(
        find.byKey(const Key('kegiatan-publish-action-act-draft')),
        -200,
        scrollable: find.byType(Scrollable).last,
      );
      await tester.pumpAndSettle();

      repo.publishCompleter = Completer<void>();
      await tester.tap(find.byKey(const Key('kegiatan-publish-action-act-draft')));
      await tester.pumpAndSettle();
      expect(find.text('Publikasikan Kegiatan?'), findsOneWidget);
      await tester.tap(find.text('Ya, Publikasikan'));
      await tester.pump();

      // While in-flight, button is disabled (prevents double-submit)
      final publishBtnDuringLoad = tester.widget<IconButton>(
        find.byKey(const Key('kegiatan-publish-action-act-draft')),
      );
      expect(publishBtnDuringLoad.onPressed, isNull);
      expect(repo.publishedIds, ['act-draft']);

      repo.publishCompleter!.complete();
      repo.publishCompleter = null;
      await tester.pumpAndSettle();
      expect(find.text('Kegiatan berhasil diterbitkan'), findsOneWidget);

      // 6. Execute Batalkan on active item — calls cancelActivity, NOT archive/delete
      await tester.scrollUntilVisible(
        find.byKey(const Key('kegiatan-cancel-action-act-pub')),
        200,
        scrollable: find.byType(Scrollable).last,
      );
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('kegiatan-cancel-action-act-pub')));
      await tester.pumpAndSettle();
      expect(find.text('Batalkan Kegiatan?'), findsOneWidget);
      await tester.tap(find.text('Ya, Batalkan'));
      await tester.pumpAndSettle();

      expect(repo.cancelledIds, ['act-pub']);
      expect(repo.archivedIds, isEmpty);
      expect(repo.deletedIds, isEmpty);
      expect(find.text('Kegiatan berhasil dibatalkan'), findsOneWidget);
      // After cancellation, Publish & Batalkan icons disappear for act-pub
      expect(find.byKey(const Key('kegiatan-publish-action-act-pub')), findsNothing);
      expect(find.byKey(const Key('kegiatan-cancel-action-act-pub')), findsNothing);
    },
  );

  testWidgets(
    'KegiatanScreen hides Publish, Batalkan, Ubah, and Arsip for non-manager (warga)',
    (tester) async {
      final repo = _FakeCommunityRepository([
        _makeActivity(
          id: 'act-1',
          title: 'Kerja Bakti Warga',
          status: 'upcoming',
          publicationStatus: 'published',
        ),
      ]);

      final wargaUser = <String, dynamic>{
        'id': 'u-warga',
        'role': 'warga',
        'rt': '001',
        'rw': '016',
        'permissions': <String>[],
      };

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            authRepositoryProvider.overrideWith((ref) => _FakeAuthRepo(wargaUser)),
            communityRepositoryProvider.overrideWithValue(repo),
            wargaListProvider.overrideWith(_FakeWargaListNotifier.new),
          ],
          child: const MaterialApp(
            home: KegiatanScreen(loadInTest: true),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('kegiatan-preview-action-act-1')), findsOneWidget);
      expect(find.byKey(const Key('kegiatan-edit-action-act-1')), findsNothing);
      expect(find.byKey(const Key('kegiatan-publish-action-act-1')), findsNothing);
      expect(find.byKey(const Key('kegiatan-cancel-action-act-1')), findsNothing);
      expect(find.byKey(const Key('kegiatan-archive-action-act-1')), findsNothing);
    },
  );
}
