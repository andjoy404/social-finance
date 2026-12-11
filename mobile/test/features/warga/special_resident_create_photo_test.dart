import 'dart:io';

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:image_picker/image_picker.dart';

import 'package:social_finance/core/api/auth_service.dart';
import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/warga/data/api_warga_models.dart';
import 'package:social_finance/features/warga/data/profile_photo_api.dart';
import 'package:social_finance/features/warga/data/warga_repository.dart';
import 'package:social_finance/features/warga/presentation/screens/special_resident_create_screen.dart';

class _FakeAuthRepo extends AuthRepository {
  _FakeAuthRepo(Map<String, dynamic> user)
    : super(
        authService: AuthService(ApiClient()),
        apiClient: ApiClient(),
      ) {
    state = AsyncData(user);
  }
}

class _FakeWargaRepository extends WargaRepository {
  int createCalls = 0;
  final List<String> callOrder;
  String returnedResidentId;
  bool shouldFailCreate;

  _FakeWargaRepository({
    required this.callOrder,
    this.returnedResidentId = 'petugas-new-123',
    this.shouldFailCreate = false,
  }) : super(client: ApiClient());

  @override
  Future<String> createSpecialResident({
    required CreateSpecialResidentRequest request,
    String? rtId,
  }) async {
    createCalls++;
    callOrder.add('create');
    if (shouldFailCreate) {
      throw DioException(
        requestOptions: RequestOptions(path: '/api/v1/residents/special'),
        response: Response(
          requestOptions: RequestOptions(path: '/api/v1/residents/special'),
          statusCode: 409,
          data: {'message': 'Email sudah terdaftar'},
        ),
        type: DioExceptionType.badResponse,
      );
    }
    return returnedResidentId;
  }

  @override
  Future<PaginatedResponse<MappedResident>> fetchResidentsWithHouseholds({
    int page = 1,
    int pageSize = 20,
    String? search,
    bool? isActive,
  }) async {
    return const PaginatedResponse<MappedResident>(
      data: [],
      pagination: PaginationInfo(
        page: 1,
        pageSize: 20,
        total: 0,
        totalPages: 1,
      ),
    );
  }
}

class _FakeProfilePhotoApi extends ProfilePhotoApi {
  int uploadCalls = 0;
  final List<String> uploadedResidentIds = [];
  final List<String> callOrder;
  int failCount;

  _FakeProfilePhotoApi({
    required this.callOrder,
    this.failCount = 0,
  }) : super(ApiClient());

  @override
  Future<String> upload(
    String residentId,
    String filePath,
    String fileName,
  ) async {
    uploadCalls++;
    uploadedResidentIds.add(residentId);
    callOrder.add('upload:$residentId');
    if (uploadCalls <= failCount) {
      throw DioException(
        requestOptions: RequestOptions(path: '/api/v1/residents/$residentId/photo'),
        response: Response(
          requestOptions: RequestOptions(path: '/api/v1/residents/$residentId/photo'),
          statusCode: 500,
          data: {'message': 'storage unavailable'},
        ),
        type: DioExceptionType.badResponse,
      );
    }
    return 'community/rt1/profile/$residentId.jpg';
  }
}

Future<void> _setLargeViewport(WidgetTester tester) async {
  tester.view.physicalSize = const Size(800, 2200);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.resetPhysicalSize);
  addTearDown(tester.view.resetDevicePixelRatio);
}

Future<void> _fillValidSpecialResidentForm(WidgetTester tester) async {
  // Full Name, NIK, Phone, Email, Password
  await tester.enterText(find.byType(TextFormField).at(0), 'Pak Satpam');
  await tester.enterText(find.byType(TextFormField).at(1), '3201010101900002');
  await tester.enterText(find.byType(TextFormField).at(2), '081234567891');
  await tester.enterText(find.byType(TextFormField).at(3), 'satpam@urena.id');
  await tester.enterText(find.byType(TextFormField).at(4), 'rahasia123');
  await tester.pump();
}

void main() {
  late Directory tempDir;
  late File samplePhoto1;
  late File samplePhoto2;

  setUpAll(() async {
    tempDir = await Directory.systemTemp.createTemp('sf_petugas_photo_test_');
    samplePhoto1 = File('${tempDir.path}/petugas1.jpg')
      ..writeAsBytesSync([0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10]);
    samplePhoto2 = File('${tempDir.path}/petugas2.png')
      ..writeAsBytesSync([0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]);
  });

  tearDownAll(() async {
    if (tempDir.existsSync()) {
      await tempDir.delete(recursive: true);
    }
  });

  Widget buildTestApp({
    required Map<String, dynamic> user,
    required _FakeWargaRepository repo,
    required _FakeProfilePhotoApi photoApi,
    Future<XFile?> Function()? pickPhotoOverride,
  }) {
    return ProviderScope(
      overrides: [
        authRepositoryProvider.overrideWith((ref) => _FakeAuthRepo(user)),
        wargaRepositoryProvider.overrideWithValue(repo),
        profilePhotoApiProvider.overrideWithValue(photoApi),
      ],
      child: MaterialApp(
        home: SpecialResidentCreateScreen(
          isSuperAdmin: false,
          pickPhotoOverride: pickPhotoOverride,
        ),
      ),
    );
  }

  group('SpecialResidentCreateScreen — Profile Photo Management', () {
    testWidgets(
      'hides photo controls for users without resident.profile_photo.manage permission',
      (tester) async {
        await _setLargeViewport(tester);
        final order = <String>[];
        final repo = _FakeWargaRepository(callOrder: order);
        final photoApi = _FakeProfilePhotoApi(callOrder: order);

        await tester.pumpWidget(
          buildTestApp(
            user: {
              'id': 'u-sek',
              'role': 'pengurus',
              'jabatan': 'sekretaris',
              'effective_permissions': ['warga.write'],
            },
            repo: repo,
            photoApi: photoApi,
          ),
        );
        await tester.pumpAndSettle();

        expect(find.byKey(const Key('resident-photo-draft-section')), findsNothing);
        expect(find.byKey(const Key('resident-photo-draft-pick')), findsNothing);
      },
    );

    testWidgets(
      'authorized user can pick, preview, replace, and remove draft photo before saving',
      (tester) async {
        await _setLargeViewport(tester);
        final order = <String>[];
        final repo = _FakeWargaRepository(callOrder: order);
        final photoApi = _FakeProfilePhotoApi(callOrder: order);
        var pickCount = 0;

        await tester.pumpWidget(
          buildTestApp(
            user: {
              'id': 'u-ketua',
              'role': 'pengurus',
              'jabatan': 'ketua',
              'effective_permissions': ['resident.profile_photo.manage'],
            },
            repo: repo,
            photoApi: photoApi,
            pickPhotoOverride: () async {
              pickCount++;
              return XFile(
                pickCount == 1 ? samplePhoto1.path : samplePhoto2.path,
                name: pickCount == 1 ? 'petugas1.jpg' : 'petugas2.png',
                mimeType: pickCount == 1 ? 'image/jpeg' : 'image/png',
                length: pickCount == 1 ? 6 : 8,
              );
            },
          ),
        );
        await tester.pumpAndSettle();

        expect(find.byKey(const Key('resident-photo-draft-section')), findsOneWidget);
        expect(find.text('Pilih Foto'), findsOneWidget);
        expect(find.byKey(const Key('resident-photo-draft-preview')), findsNothing);

        // Pick photo 1 -> preview appears, buttons become Ganti Foto + Hapus
        await tester.tap(find.byKey(const Key('resident-photo-draft-pick')));
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 50)),
        );
        await tester.pumpAndSettle();
        expect(find.byKey(const Key('resident-photo-draft-preview')), findsOneWidget);
        expect(find.text('Ganti Foto'), findsOneWidget);
        expect(find.byKey(const Key('resident-photo-draft-remove')), findsOneWidget);

        // Replace with photo 2
        await tester.tap(find.byKey(const Key('resident-photo-draft-pick')));
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 50)),
        );
        await tester.pumpAndSettle();
        expect(pickCount, 2);
        expect(find.byKey(const Key('resident-photo-draft-preview')), findsOneWidget);

        // Remove photo before saving
        await tester.tap(find.byKey(const Key('resident-photo-draft-remove')));
        await tester.pumpAndSettle();
        expect(find.byKey(const Key('resident-photo-draft-preview')), findsNothing);
        expect(find.text('Pilih Foto'), findsOneWidget);
        expect(photoApi.uploadCalls, 0);
      },
    );

    testWidgets(
      'create Petugas without photo succeeds and does NOT call photo upload API',
      (tester) async {
        await _setLargeViewport(tester);
        final order = <String>[];
        final repo = _FakeWargaRepository(callOrder: order);
        final photoApi = _FakeProfilePhotoApi(callOrder: order);

        await tester.pumpWidget(
          buildTestApp(
            user: {
              'id': 'u-ketua',
              'role': 'pengurus',
              'jabatan': 'ketua',
              'effective_permissions': ['resident.profile_photo.manage'],
            },
            repo: repo,
            photoApi: photoApi,
          ),
        );
        await tester.pumpAndSettle();

        await _fillValidSpecialResidentForm(tester);
        await tester.tap(find.text('Simpan'));
        await tester.pumpAndSettle();

        expect(repo.createCalls, 1);
        expect(photoApi.uploadCalls, 0);
        expect(order, ['create']);
      },
    );

    testWidgets(
      'create failure does NOT upload photo',
      (tester) async {
        await _setLargeViewport(tester);
        final order = <String>[];
        final repo = _FakeWargaRepository(
          callOrder: order,
          shouldFailCreate: true,
        );
        final photoApi = _FakeProfilePhotoApi(callOrder: order);

        await tester.pumpWidget(
          buildTestApp(
            user: {
              'id': 'u-ketua',
              'role': 'pengurus',
              'jabatan': 'ketua',
              'effective_permissions': ['resident.profile_photo.manage'],
            },
            repo: repo,
            photoApi: photoApi,
            pickPhotoOverride: () async => XFile(
              samplePhoto1.path,
              name: 'petugas1.jpg',
              mimeType: 'image/jpeg',
              length: 6,
            ),
          ),
        );
        await tester.pumpAndSettle();

        await tester.tap(find.byKey(const Key('resident-photo-draft-pick')));
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 50)),
        );
        await tester.pumpAndSettle();
        await _fillValidSpecialResidentForm(tester);

        await tester.tap(find.text('Simpan'));
        await tester.pumpAndSettle();

        expect(repo.createCalls, 1);
        expect(photoApi.uploadCalls, 0);
        expect(find.byKey(const Key('resident-photo-draft-retry')), findsNothing);
      },
    );

    testWidgets(
      'create with photo runs create -> upload in order; failed upload retries ONLY upload without duplicate Petugas',
      (tester) async {
        await _setLargeViewport(tester);
        final order = <String>[];
        final repo = _FakeWargaRepository(
          callOrder: order,
          returnedResidentId: 'petugas-created-77',
        );
        final photoApi = _FakeProfilePhotoApi(callOrder: order, failCount: 1);

        await tester.pumpWidget(
          buildTestApp(
            user: {
              'id': 'u-ketua',
              'role': 'pengurus',
              'jabatan': 'ketua',
              'effective_permissions': ['resident.profile_photo.manage'],
            },
            repo: repo,
            photoApi: photoApi,
            pickPhotoOverride: () async => XFile(
              samplePhoto1.path,
              name: 'petugas1.jpg',
              mimeType: 'image/jpeg',
              length: 6,
            ),
          ),
        );
        await tester.pumpAndSettle();

        await tester.tap(find.byKey(const Key('resident-photo-draft-pick')));
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 50)),
        );
        await tester.pumpAndSettle();
        await _fillValidSpecialResidentForm(tester);

        // 1st Simpan: create succeeds, upload fails
        await tester.tap(find.text('Simpan'));
        await tester.pumpAndSettle();

        expect(repo.createCalls, 1);
        expect(photoApi.uploadCalls, 1);
        expect(photoApi.uploadedResidentIds, ['petugas-created-77']);
        expect(
          find.textContaining(
            'Data petugas sudah berhasil dibuat, tetapi foto profil gagal diunggah',
          ),
          findsOneWidget,
        );
        expect(find.byKey(const Key('resident-photo-draft-retry')), findsOneWidget);

        // Retry via "Coba Unggah Ulang" -> ONLY upload is called again with same resident ID
        await tester.tap(find.byKey(const Key('resident-photo-draft-retry')));
        await tester.pumpAndSettle();

        expect(repo.createCalls, 1);
        expect(photoApi.uploadCalls, 2);
        expect(
          photoApi.uploadedResidentIds,
          ['petugas-created-77', 'petugas-created-77'],
        );
        expect(order, [
          'create',
          'upload:petugas-created-77',
          'upload:petugas-created-77',
        ]);
      },
    );
  });
}
