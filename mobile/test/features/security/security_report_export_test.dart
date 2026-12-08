import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/core/models/role.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/security/data/security_api_client.dart';
import 'package:social_finance/features/security/data/security_models.dart';
import 'package:social_finance/features/security/presentation/providers/security_providers.dart';
import 'package:social_finance/features/security/presentation/screens/security_guest_book_screen.dart';
import 'package:social_finance/features/security/presentation/screens/security_management_screen.dart';

class _FakeAuthRepo extends StateNotifier<AsyncValue<Map<String, dynamic>?>?>
    implements AuthRepository {
  _FakeAuthRepo(super.state);
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class _FakeExportApiClient extends SecurityApiClient {
  _FakeExportApiClient() : super(ApiClient(baseUrl: 'https://example.test'));

  bool guestPdfCalled = false;
  bool guestXlsxCalled = false;
  bool paketPdfCalled = false;
  bool paketXlsxCalled = false;
  String? lastStatus;
  String? lastSearch;
  bool throw403OnGuestExport = false;

  @override
  Future<GuestBookAccessStatus> fetchGuestBookAccess() async =>
      const GuestBookAccessStatus(
        activeMethod: 'gps',
        canAccess: true,
        canWrite: true,
        isOnDuty: true,
        accessMode: 'gps_officer',
        activeSessionId: 'att-1',
      );

  @override
  Future<GuestBookPage> listManagerGuestBooks({
    String? search,
    int page = 1,
    String? status,
  }) async {
    return GuestBookPage([
      GuestBookEntry(
        id: 'gb-1',
        rtId: 'rt-1',
        deviceId: '',
        deviceName: 'Petugas Keamanan (GPS)',
        guestName: 'Andi Tamu',
        purpose: 'Bertamu',
        destinationLabel: 'Blok A1',
        checkedInAt: DateTime(2026, 12, 6, 8, 0),
      ),
    ], 1, 1);
  }

  @override
  Future<Uint8List> exportGuestBooksPdf({
    String? search,
    String? status,
    String? dateFrom,
    String? dateTo,
  }) async {
    guestPdfCalled = true;
    lastSearch = search;
    lastStatus = status;
    if (throw403OnGuestExport) {
      throw const SecurityApiException(
        'Sesi jaga berakhir.',
        code: 'guest_book_duty_required',
        statusCode: 403,
      );
    }
    return Uint8List.fromList('%PDF-1.4\n%%EOF'.codeUnits);
  }

  @override
  Future<Uint8List> exportGuestBooksXlsx({
    String? search,
    String? status,
    String? dateFrom,
    String? dateTo,
  }) async {
    guestXlsxCalled = true;
    lastSearch = search;
    lastStatus = status;
    return Uint8List.fromList([0x50, 0x4B, 0x03, 0x04]);
  }

  @override
  Future<List<PaketReport>> listPaketReports({String? status}) async {
    return [
      PaketReport(
        id: 'pk-1',
        rtid: 'rt-1',
        receiverWargaId: 'w-1',
        receiverName: 'Pak Budi',
        receiverHouseNumber: 'A-12',
        createdBy: 'sec-1',
        createdByName: 'Satpam 1',
        overallStatus: 'dititipkan',
        totalItemsCount: 1,
        handedOverItemsCount: 0,
        pendingItemsCount: 1,
        createdAt: DateTime(2026, 12, 6, 8, 30),
      ),
    ];
  }

  @override
  Future<Uint8List> exportPaketReportsPdf({
    String? search,
    String? status,
    String? dateFrom,
    String? dateTo,
  }) async {
    paketPdfCalled = true;
    lastStatus = status;
    return Uint8List.fromList('%PDF-1.4\n%%EOF'.codeUnits);
  }

  @override
  Future<Uint8List> exportPaketReportsXlsx({
    String? search,
    String? status,
    String? dateFrom,
    String? dateTo,
  }) async {
    paketXlsxCalled = true;
    lastStatus = status;
    return Uint8List.fromList([0x50, 0x4B, 0x03, 0x04]);
  }
}

void main() {
  testWidgets(
    'SecurityGuestBookScreen XLSX export forwards active search filter',
    (tester) async {
      final api = _FakeExportApiClient();
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            authRepositoryProvider.overrideWith(
              (_) => _FakeAuthRepo(
                const AsyncData({
                  'id': 'sec-1',
                  'role': AppRole.pengurus,
                  'jabatan': 'keamanan',
                  'rt_id': 'rt-1',
                }),
              ),
            ),
            securityApiClientProvider.overrideWithValue(api),
          ],
          child: const MaterialApp(home: SecurityGuestBookScreen()),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('guest-book-export-pdf')), findsOneWidget);
      expect(find.byKey(const Key('guest-book-export-xlsx')), findsOneWidget);

      await tester.enterText(find.byType(TextField), 'Andi');
      await tester.pump(const Duration(milliseconds: 400));
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('guest-book-export-xlsx')));
      await tester.pump(const Duration(milliseconds: 100));
      expect(api.guestXlsxCalled, isTrue);
      expect(api.lastSearch, 'Andi');
    },
  );

  testWidgets(
    'SecurityGuestBookScreen PDF export handles 403 mid-session revocation and locks screen',
    (tester) async {
      final api = _FakeExportApiClient()..throw403OnGuestExport = true;
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            authRepositoryProvider.overrideWith(
              (_) => _FakeAuthRepo(
                const AsyncData({
                  'id': 'sec-1',
                  'role': AppRole.pengurus,
                  'jabatan': 'keamanan',
                  'rt_id': 'rt-1',
                }),
              ),
            ),
            securityApiClientProvider.overrideWithValue(api),
          ],
          child: const MaterialApp(home: SecurityGuestBookScreen()),
        ),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('guest-book-export-pdf')));
      await tester.pumpAndSettle();
      expect(api.guestPdfCalled, isTrue);
      expect(find.byKey(const Key('guest_book_access_blocked')), findsOneWidget);
    },
  );

  testWidgets(
    'Paket screen PDF export forwards active status filter',
    (tester) async {
      final api = _FakeExportApiClient();
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            authRepositoryProvider.overrideWith(
              (_) => _FakeAuthRepo(
                const AsyncData({
                  'id': 'ketua-1',
                  'role': AppRole.pengurus,
                  'jabatan': 'ketua',
                  'rt_id': 'rt-1',
                  'effective_permissions': ['paket.read'],
                }),
              ),
            ),
            securityApiClientProvider.overrideWithValue(api),
          ],
          child: const MaterialApp(
            home: SecurityManagementScreen(
              mode: SecurityManagementMode.managePaket,
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.byKey(const Key('paket-report-export-pdf')), findsOneWidget);
      expect(find.byKey(const Key('paket-report-export-xlsx')), findsOneWidget);

      await tester.tap(find.text('Dititipkan').first);
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('paket-report-export-pdf')));
      await tester.pump(const Duration(milliseconds: 100));
      expect(api.paketPdfCalled, isTrue);
      expect(api.lastStatus, 'dititipkan');
    },
  );

  testWidgets(
    'Paket screen XLSX export forwards active status filter',
    (tester) async {
      final api = _FakeExportApiClient();
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            authRepositoryProvider.overrideWith(
              (_) => _FakeAuthRepo(
                const AsyncData({
                  'id': 'ketua-1',
                  'role': AppRole.pengurus,
                  'jabatan': 'ketua',
                  'rt_id': 'rt-1',
                  'effective_permissions': ['paket.read'],
                }),
              ),
            ),
            securityApiClientProvider.overrideWithValue(api),
          ],
          child: const MaterialApp(
            home: SecurityManagementScreen(
              mode: SecurityManagementMode.managePaket,
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.text('Dititipkan').first);
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('paket-report-export-xlsx')));
      await tester.pump(const Duration(milliseconds: 100));
      expect(api.paketXlsxCalled, isTrue);
      expect(api.lastStatus, 'dititipkan');
    },
  );
}
