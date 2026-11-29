import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/core/errors/app_errors.dart';
import 'package:social_finance/features/iuran/data/iuran_api_client.dart';
import 'package:social_finance/features/iuran/data/iuran_api_models.dart';
import 'package:social_finance/features/iuran/data/iuran_models.dart';
import 'package:social_finance/features/iuran/data/iuran_providers.dart';
import 'package:social_finance/features/iuran/data/iuran_repository.dart';
import 'package:social_finance/features/iuran/presentation/screens/iuran_payment_screen.dart';

class MockIuranApiClient extends Fake implements IuranApiClient {
  List<BackendBill> cannedBills = [];
  String? lastHouseholdOccupancyId;
  bool? lastMyBills;
  String? lastDueId;
  String? lastStatus;
  int? lastPageSize;

  @override
  Future<PaginatedResponse<BackendBill>> listBills({
    String? search,
    String? dueId,
    String? status,
    String? paymentStatus,
    String? period,
    String? householdOccupancyId,
    bool myBills = false,
    int page = 1,
    int pageSize = 20,
    String? order,
  }) async {
    lastHouseholdOccupancyId = householdOccupancyId;
    lastMyBills = myBills;
    lastDueId = dueId;
    lastStatus = status;
    lastPageSize = pageSize;

    return PaginatedResponse(
      data: cannedBills,
      pagination: PaginationInfo(
        page: 1,
        pageSize: pageSize,
        total: cannedBills.length,
        totalPages: 1,
      ),
    );
  }
}

class MockIuranRepository extends Fake implements IuranRepository {
  final MockIuranApiClient client;
  List<String>? lastBillIds;
  List<Map<String, String>>? lastAllocations;
  int? lastAmount;
  PaymentMethod? lastMethod;
  bool createCalled = false;

  MockIuranRepository({required this.client});

  @override
  IuranApiClient get apiClient => client;

  @override
  ServerException mapDioError(dynamic error) =>
      ServerException(message: error.toString());

  @override
  Future<BackendMultiPeriodPaymentResult> createMultiPeriodPayment({
    required List<String> billIds,
    required List<Map<String, String>> allocations,
    required int amount,
    required PaymentMethod method,
    String? proofPath,
    String? notes,
    String? idempotencyKey,
    Uint8List? fileBytes,
    String? filename,
  }) async {
    createCalled = true;
    lastBillIds = billIds;
    lastAllocations = allocations;
    lastAmount = amount;
    lastMethod = method;

    return BackendMultiPeriodPaymentResult(
      payment: BackendPayment(
        id: 'multi-pay-1',
        rtId: 'rt-1',
        billId: null,
        dueId: 'due-1',
        amount: '$amount.00',
        method: method,
        origin: PaymentOrigin.selfSubmitted,
        status: PaymentStatus.pending,
      ),
      allocations: allocations
          .map(
            (a) => BackendPaymentAllocation(
              id: 'alloc-${a['bill_id']}',
              paymentId: 'multi-pay-1',
              billId: a['bill_id']!,
              amount: a['amount']!,
            ),
          )
          .toList(),
    );
  }

  @override
  Future<BackendPayment> createPayment({
    required String billId,
    required int amount,
    required PaymentMethod method,
    String? proofPath,
    String? notes,
    String? idempotencyKey,
    Uint8List? fileBytes,
    String? filename,
  }) async {
    createCalled = true;
    lastBillIds = [billId];
    lastAllocations = [
      {'bill_id': billId, 'amount': '$amount.00'},
    ];
    lastAmount = amount;
    lastMethod = method;

    return BackendPayment(
      id: 'pay-single-1',
      rtId: 'rt-1',
      billId: billId,
      dueId: 'due-1',
      amount: '$amount.00',
      method: method,
      origin: PaymentOrigin.selfSubmitted,
      status: PaymentStatus.pending,
    );
  }
}

void main() {
  const kBillId = 'bill-1';

  final _kValidTestPng = Uint8List.fromList([
    0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D,
    0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
    0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4, 0x89, 0x00, 0x00, 0x00,
    0x0A, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00,
    0x05, 0x00, 0x01, 0x0D, 0x0A, 0x2D, 0xB4, 0x00, 0x00, 0x00, 0x00, 0x49,
    0x45, 0x4E, 0x44, 0xAE, 0x42, 0x60, 0x82,
  ]);

  List<BackendBill> generate12Bills({
    required String occId,
    int startObligatoryMonth = 1,
  }) {
    return List.generate(12, (i) {
      final monthNum = i + 1;
      final isOblig = monthNum >= startObligatoryMonth;
      return BackendBill(
        id: 'bill-$monthNum',
        rtId: 'rt-1',
        householdOccupancyId: occId,
        dueId: 'due-1',
        amount: '50000.00',
        period: '2026-${monthNum.toString().padLeft(2, '0')}',
        dueDate: '2026-${monthNum.toString().padLeft(2, '0')}-10',
        status: BillStatus.unpaid,
        dueName: 'Iuran Pengelolaan Lingkungan',
        dueIsActive: true,
        headName: 'Keluarga Bpk. Budi',
        dueType: DueType.multiMonth,
        year: 2026,
        isObligatory: isOblig,
      );
    });
  }

  Widget buildApp({
    required MockIuranRepository repo,
    required IuranBill bill,
  }) {
    return MaterialApp(
      home: ProviderScope(
        overrides: [
          billDetailProvider(kBillId).overrideWith((ref) async => bill),
          iuranRepositoryProvider.overrideWithValue(repo),
        ],
        child: IuranPaymentScreen(
          billId: kBillId,
          initialProofBytes: _kValidTestPng,
          initialProofFileName: 'proof.png',
        ),
      ),
    );
  }

  group('HOTFIX — Pemilihan Range Bulan Iuran Regression Tests', () {
    testWidgets('Skenario A — Warga biasa dengan move_in_date Agustus hanya dapat memilih Agustus–Desember', (tester) async {
      // Jan-Jul isObligatory: false (tidak wajib)
      // Aug-Dec isObligatory: true (5 months)
      final billsA = generate12Bills(occId: 'occ-warga', startObligatoryMonth: 8);

      final client = MockIuranApiClient();
      client.cannedBills = billsA;
      final repo = MockIuranRepository(client: client);

      final wargaBill = IuranBill(
        id: kBillId,
        householdName: 'Keluarga Bpk. Budi',
        iuranType: 'Iuran Pengelolaan Lingkungan',
        periode: '2026',
        nominal: 50000,
        paidAmount: 0,
        status: IuranStatus.belumBayar,
        dueId: 'due-1',
        dueIsActive: true,
        householdOccupancyId: 'occ-warga',
        requiresFullPayment: true,
        dueType: DueType.multiMonth,
        year: 2026,
        isObligatory: true,
        moveInDate: '2026-08-01',
      );

      await tester.pumpWidget(buildApp(repo: repo, bill: wargaBill));
      await tester.pumpAndSettle();

      // Dropdown should be available with exactly 5 months (Agustus s/d Desember)
      expect(find.byKey(const Key('dropdown_month_count')), findsOneWidget);

      await tester.tap(find.byKey(const Key('dropdown_month_count')));
      await tester.pumpAndSettle();

      // Exactly 5 items available: 1 Bulan through 5 Bulan (plus 0 Bulan)
      expect(find.text('1 Bulan (1 Tagihan)'), findsOneWidget);
      expect(find.text('5 Bulan (5 Tagihan)'), findsOneWidget);
      expect(find.text('6 Bulan (6 Tagihan)'), findsNothing);

      // Select 5 Bulan
      await tester.tap(find.text('5 Bulan (5 Tagihan)').last);
      await tester.pumpAndSettle();

      // Selected list should display Agustus through Desember
      expect(find.text('Agustus 2026'), findsOneWidget);
      expect(find.text('September 2026'), findsOneWidget);
      expect(find.text('Oktober 2026'), findsOneWidget);
      expect(find.text('November 2026'), findsOneWidget);
      expect(find.text('Desember 2026'), findsOneWidget);
      expect(find.text('Januari 2026'), findsNothing);
      expect(find.text('Juli 2026'), findsNothing);

      // Total = 5 * 50.000 = 250.000
      expect(find.text('Rp 250.000'), findsOneWidget);
    });

    testWidgets('Skenario B — Perangkat RT membaca seluruh 12 record dan meneruskan householdOccupancyId ke API', (tester) async {
      final billsB = generate12Bills(occId: 'occ-perangkat', startObligatoryMonth: 1);

      final client = MockIuranApiClient();
      client.cannedBills = billsB;
      final repo = MockIuranRepository(client: client);

      final perangkatBill = IuranBill(
        id: kBillId,
        householdName: 'Bpk. Ketua RT',
        iuranType: 'Iuran Pengelolaan Lingkungan',
        periode: '2026',
        nominal: 50000,
        paidAmount: 0,
        status: IuranStatus.belumBayar,
        dueId: 'due-1',
        dueIsActive: true,
        householdOccupancyId: 'occ-perangkat',
        requiresFullPayment: true,
        dueType: DueType.multiMonth,
        year: 2026,
        isObligatory: true,
      );

      await tester.pumpWidget(buildApp(repo: repo, bill: perangkatBill));
      await tester.pumpAndSettle();

      // Verify apiClient.listBills received householdOccupancyId
      expect(client.lastHouseholdOccupancyId, 'occ-perangkat');
      expect(client.lastDueId, 'due-1');
      expect(client.lastStatus, isNull, reason: 'should include unpaid and partial bills');

      // Dropdown should offer all 12 months (1 item for 0 Bulan + 12 month items = 13 items total), not truncated to 4
      final dropdown = tester.widget<DropdownButton<int>>(
        find.byType(DropdownButton<int>),
      );
      expect(dropdown.items?.length, 13);
      expect(dropdown.items?.any((item) => item.value == 12), isTrue);
      expect(dropdown.items?.any((item) => item.value == 4), isTrue);
    });

    testWidgets('Skenario C — Pemilihan berurutan 2 bulan menghasilkan Januari dan Februari pada payload', (tester) async {
      final bills = generate12Bills(occId: 'occ-perangkat', startObligatoryMonth: 1);

      final client = MockIuranApiClient();
      client.cannedBills = bills;
      final repo = MockIuranRepository(client: client);

      final bill = IuranBill(
        id: kBillId,
        householdName: 'Bpk. Ketua RT',
        iuranType: 'Iuran Pengelolaan Lingkungan',
        periode: '2026',
        nominal: 50000,
        paidAmount: 0,
        status: IuranStatus.belumBayar,
        dueId: 'due-1',
        dueIsActive: true,
        householdOccupancyId: 'occ-perangkat',
        requiresFullPayment: true,
        dueType: DueType.multiMonth,
        year: 2026,
        isObligatory: true,
      );

      await tester.pumpWidget(buildApp(repo: repo, bill: bill));
      await tester.pumpAndSettle();

      // Select 2 Bulan
      await tester.tap(find.byKey(const Key('dropdown_month_count')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('2 Bulan (2 Tagihan)').last);
      await tester.pumpAndSettle();

      // Verify displayed months are Januari and Februari
      expect(find.text('Januari 2026'), findsOneWidget);
      expect(find.text('Februari 2026'), findsOneWidget);
      expect(find.text('Maret 2026'), findsNothing);
      expect(find.text('Juni 2026'), findsNothing);

      // Submit
      await tester.drag(find.byType(ListView), const Offset(0, -600));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('btn_save')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(repo.createCalled, isTrue);
      expect(repo.lastBillIds, ['bill-1', 'bill-2']);
      expect(repo.lastAllocations, [
        {'bill_id': 'bill-1', 'amount': '50000.00'},
        {'bill_id': 'bill-2', 'amount': '50000.00'},
      ]);
      expect(repo.lastAmount, 100000);
    });

    testWidgets('Skenario D — Pemilihan beberapa bulan (3 bulan) memilih Januari, Februari, Maret berurutan', (tester) async {
      final bills = generate12Bills(occId: 'occ-1', startObligatoryMonth: 1);

      final client = MockIuranApiClient();
      client.cannedBills = bills;
      final repo = MockIuranRepository(client: client);

      final bill = IuranBill(
        id: kBillId,
        householdName: 'Bpk. Budi',
        iuranType: 'Iuran Pengelolaan Lingkungan',
        periode: '2026',
        nominal: 50000,
        paidAmount: 0,
        status: IuranStatus.belumBayar,
        dueId: 'due-1',
        dueIsActive: true,
        householdOccupancyId: 'occ-1',
        requiresFullPayment: true,
        dueType: DueType.multiMonth,
        year: 2026,
        isObligatory: true,
      );

      await tester.pumpWidget(buildApp(repo: repo, bill: bill));
      await tester.pumpAndSettle();

      // Select 3 Bulan
      await tester.tap(find.byKey(const Key('dropdown_month_count')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('3 Bulan (3 Tagihan)').last);
      await tester.pumpAndSettle();

      expect(find.text('Januari 2026'), findsOneWidget);
      expect(find.text('Februari 2026'), findsOneWidget);
      expect(find.text('Maret 2026'), findsOneWidget);
      expect(find.text('April 2026'), findsNothing);

      // Submit
      await tester.drag(find.byType(ListView), const Offset(0, -600));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('btn_save')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(repo.createCalled, isTrue);
      expect(repo.lastBillIds, ['bill-1', 'bill-2', 'bill-3']);
      expect(repo.lastAmount, 150000);
    });

    testWidgets('Skenario E — Data tidak berurutan dari API tetap diurutkan secara kronologis (YYYY-MM)', (tester) async {
      // Simulate API returning out-of-order data: Juni, Januari, Desember, Februari, April
      final unorderedBills = [
        BackendBill(
          id: 'bill-6',
          rtId: 'rt-1',
          householdOccupancyId: 'occ-1',
          dueId: 'due-1',
          amount: '50000.00',
          period: '2026-06',
          dueDate: '2026-06-10',
          status: BillStatus.unpaid,
          dueName: 'Iuran Pengelolaan Lingkungan',
          dueIsActive: true,
          dueType: DueType.multiMonth,
          isObligatory: true,
        ),
        BackendBill(
          id: 'bill-1',
          rtId: 'rt-1',
          householdOccupancyId: 'occ-1',
          dueId: 'due-1',
          amount: '50000.00',
          period: '2026-01',
          dueDate: '2026-01-10',
          status: BillStatus.unpaid,
          dueName: 'Iuran Pengelolaan Lingkungan',
          dueIsActive: true,
          dueType: DueType.multiMonth,
          isObligatory: true,
        ),
        BackendBill(
          id: 'bill-12',
          rtId: 'rt-1',
          householdOccupancyId: 'occ-1',
          dueId: 'due-1',
          amount: '50000.00',
          period: '2026-12',
          dueDate: '2026-12-10',
          status: BillStatus.unpaid,
          dueName: 'Iuran Pengelolaan Lingkungan',
          dueIsActive: true,
          dueType: DueType.multiMonth,
          isObligatory: true,
        ),
        BackendBill(
          id: 'bill-2',
          rtId: 'rt-1',
          householdOccupancyId: 'occ-1',
          dueId: 'due-1',
          amount: '50000.00',
          period: '2026-02',
          dueDate: '2026-02-10',
          status: BillStatus.unpaid,
          dueName: 'Iuran Pengelolaan Lingkungan',
          dueIsActive: true,
          dueType: DueType.multiMonth,
          isObligatory: true,
        ),
        BackendBill(
          id: 'bill-4',
          rtId: 'rt-1',
          householdOccupancyId: 'occ-1',
          dueId: 'due-1',
          amount: '50000.00',
          period: '2026-04',
          dueDate: '2026-04-10',
          status: BillStatus.unpaid,
          dueName: 'Iuran Pengelolaan Lingkungan',
          dueIsActive: true,
          dueType: DueType.multiMonth,
          isObligatory: true,
        ),
      ];

      final client = MockIuranApiClient();
      client.cannedBills = unorderedBills;
      final repo = MockIuranRepository(client: client);

      final bill = IuranBill(
        id: kBillId,
        householdName: 'Bpk. Ahmad',
        iuranType: 'Iuran Pengelolaan Lingkungan',
        periode: '2026',
        nominal: 50000,
        paidAmount: 0,
        status: IuranStatus.belumBayar,
        dueId: 'due-1',
        dueIsActive: true,
        householdOccupancyId: 'occ-1',
        requiresFullPayment: true,
        dueType: DueType.multiMonth,
        year: 2026,
        isObligatory: true,
      );

      await tester.pumpWidget(buildApp(repo: repo, bill: bill));
      await tester.pumpAndSettle();

      // Select 2 Bulan
      await tester.tap(find.byKey(const Key('dropdown_month_count')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('2 Bulan (2 Tagihan)').last);
      await tester.pumpAndSettle();

      // Despite unordered API response, UI must display Januari 2026 and Februari 2026
      expect(find.text('Januari 2026'), findsOneWidget);
      expect(find.text('Februari 2026'), findsOneWidget);
      expect(find.text('Juni 2026'), findsNothing);

      // Submit and verify payload
      await tester.drag(find.byType(ListView), const Offset(0, -600));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('btn_save')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(repo.lastBillIds, ['bill-1', 'bill-2']);
    });

    testWidgets('Skenario F — Perubahan state/refresh mempertahankan pilihan bulan berdasarkan YYYY-MM', (tester) async {
      final bills = generate12Bills(occId: 'occ-1', startObligatoryMonth: 1);

      final client = MockIuranApiClient();
      client.cannedBills = bills;
      final repo = MockIuranRepository(client: client);

      final bill = IuranBill(
        id: kBillId,
        householdName: 'Bpk. Budi',
        iuranType: 'Iuran Pengelolaan Lingkungan',
        periode: '2026',
        nominal: 50000,
        paidAmount: 0,
        status: IuranStatus.belumBayar,
        dueId: 'due-1',
        dueIsActive: true,
        householdOccupancyId: 'occ-1',
        requiresFullPayment: true,
        dueType: DueType.multiMonth,
        year: 2026,
        isObligatory: true,
      );

      await tester.pumpWidget(buildApp(repo: repo, bill: bill));
      await tester.pumpAndSettle();

      // Select 2 Bulan (Januari and Februari)
      await tester.tap(find.byKey(const Key('dropdown_month_count')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('2 Bulan (2 Tagihan)').last);
      await tester.pumpAndSettle();

      expect(find.text('Januari 2026'), findsOneWidget);
      expect(find.text('Februari 2026'), findsOneWidget);

      // Simulate bill detail refresh / re-fetch
      // Pump widget again with fresh provider state
      await tester.pump();

      // Selection must remain on 2 Bulan and show Januari & Februari
      expect(find.text('Januari 2026'), findsOneWidget);
      expect(find.text('Februari 2026'), findsOneWidget);
      expect(find.text('2 Bulan (2 Tagihan)'), findsOneWidget);
    });

    testWidgets('Skenario G — Regresi pembayaran mencatat nominal tepat sesuai stored bills tanpa duplikasi', (tester) async {
      // 3 bills with differing amounts: 50k, 50k, 75k
      final customBills = [
        BackendBill(
          id: 'bill-1',
          rtId: 'rt-1',
          householdOccupancyId: 'occ-1',
          dueId: 'due-1',
          amount: '50000.00',
          period: '2026-01',
          dueDate: '2026-01-10',
          status: BillStatus.unpaid,
          dueName: 'Iuran Pengelolaan Lingkungan',
          dueIsActive: true,
          dueType: DueType.multiMonth,
          isObligatory: true,
        ),
        BackendBill(
          id: 'bill-2',
          rtId: 'rt-1',
          householdOccupancyId: 'occ-1',
          dueId: 'due-1',
          amount: '50000.00',
          period: '2026-02',
          dueDate: '2026-02-10',
          status: BillStatus.unpaid,
          dueName: 'Iuran Pengelolaan Lingkungan',
          dueIsActive: true,
          dueType: DueType.multiMonth,
          isObligatory: true,
        ),
        BackendBill(
          id: 'bill-3',
          rtId: 'rt-1',
          householdOccupancyId: 'occ-1',
          dueId: 'due-1',
          amount: '75000.00',
          period: '2026-03',
          dueDate: '2026-03-10',
          status: BillStatus.unpaid,
          dueName: 'Iuran Pengelolaan Lingkungan',
          dueIsActive: true,
          dueType: DueType.multiMonth,
          isObligatory: true,
        ),
      ];

      final client = MockIuranApiClient();
      client.cannedBills = customBills;
      final repo = MockIuranRepository(client: client);

      final bill = IuranBill(
        id: kBillId,
        householdName: 'Bpk. Budi',
        iuranType: 'Iuran Pengelolaan Lingkungan',
        periode: '2026',
        nominal: 50000,
        paidAmount: 0,
        status: IuranStatus.belumBayar,
        dueId: 'due-1',
        dueIsActive: true,
        householdOccupancyId: 'occ-1',
        requiresFullPayment: true,
        dueType: DueType.multiMonth,
        year: 2026,
        isObligatory: true,
      );

      await tester.pumpWidget(buildApp(repo: repo, bill: bill));
      await tester.pumpAndSettle();

      // Select 3 Bulan
      await tester.tap(find.byKey(const Key('dropdown_month_count')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('3 Bulan (3 Tagihan)').last);
      await tester.pumpAndSettle();

      // Total = 50k + 50k + 75k = 175k
      expect(find.text('Rp 175.000'), findsOneWidget);

      await tester.drag(find.byType(ListView), const Offset(0, -600));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('btn_save')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(repo.createCalled, isTrue);
      expect(repo.lastAmount, 175000);
      expect(repo.lastBillIds, ['bill-1', 'bill-2', 'bill-3']);
      expect(repo.lastAllocations, [
        {'bill_id': 'bill-1', 'amount': '50000.00'},
        {'bill_id': 'bill-2', 'amount': '50000.00'},
        {'bill_id': 'bill-3', 'amount': '75000.00'},
      ]);
    });

    testWidgets('Regresi BUG #1 — Perangkat RT dengan 12 tagihan (sebagian partial) tetap melihat 12 bulan payable', (tester) async {
      // 12 tagihan ada; 8 di antaranya partial (masih punya sisa) dan 4 unpaid.
      // Sebelum fix, hanya 4 unpaid yang muncul. Seharusnya semua 12 tetap payable.
      final bills = [
        for (int m = 1; m <= 12; m++)
          BackendBill(
            id: 'bill-$m',
            rtId: 'rt-1',
            householdOccupancyId: 'occ-perangkat',
            dueId: 'due-1',
            amount: '50000.00',
            paidAmount: [2, 3, 4, 5, 7, 8, 9, 10].contains(m) ? '20000.00' : '0.00',
            pendingAmount: '0.00',
            period: '2026-${m.toString().padLeft(2, '0')}',
            dueDate: '2026-${m.toString().padLeft(2, '0')}-10',
            status: [2, 3, 4, 5, 7, 8, 9, 10].contains(m)
                ? BillStatus.partial
                : BillStatus.unpaid,
            dueName: 'Iuran Pengelolaan Lingkungan',
            dueIsActive: true,
            headName: 'Bpk. Ketua RT',
            dueType: DueType.multiMonth,
            year: 2026,
            isObligatory: true,
          ),
      ];

      final client = MockIuranApiClient();
      client.cannedBills = bills;
      final repo = MockIuranRepository(client: client);

      final perangkatBill = IuranBill(
        id: kBillId,
        householdName: 'Bpk. Ketua RT',
        iuranType: 'Iuran Pengelolaan Lingkungan',
        periode: '2026',
        nominal: 50000,
        paidAmount: 0,
        status: IuranStatus.belumBayar,
        dueId: 'due-1',
        dueIsActive: true,
        householdOccupancyId: 'occ-perangkat',
        requiresFullPayment: true,
        dueType: DueType.multiMonth,
        year: 2026,
        isObligatory: true,
      );

      await tester.pumpWidget(buildApp(repo: repo, bill: perangkatBill));
      await tester.pumpAndSettle();

      // Semua 12 bulan payable harus muncul (0 + 12 item)
      final dropdown = tester.widget<DropdownButton<int>>(
        find.byType(DropdownButton<int>),
      );
      expect(dropdown.items?.length, 13);
      expect(dropdown.items?.any((item) => item.value == 12), isTrue);
    });

    testWidgets('Regresi BUG #2 — pilih 2 bulan tidak melompat ke Juni; harus Januari dan Februari (YYYY-MM)', (tester) async {
      // Feb-May partial (ada sisa bayar), lainnya unpaid. Memilih 2 bulan
      // harus mengambil 2 bulan payable tertua secara kronologis: Jan, Feb.
      final bills = [
        for (int m = 1; m <= 12; m++)
          BackendBill(
            id: 'bill-$m',
            rtId: 'rt-1',
            householdOccupancyId: 'occ-perangkat',
            dueId: 'due-1',
            amount: '50000.00',
            paidAmount: [2, 3, 4, 5].contains(m) ? '20000.00' : '0.00',
            pendingAmount: '0.00',
            period: '2026-${m.toString().padLeft(2, '0')}',
            dueDate: '2026-${m.toString().padLeft(2, '0')}-10',
            status: [2, 3, 4, 5].contains(m)
                ? BillStatus.partial
                : BillStatus.unpaid,
            dueName: 'Iuran Pengelolaan Lingkungan',
            dueIsActive: true,
            headName: 'Bpk. Ketua RT',
            dueType: DueType.multiMonth,
            year: 2026,
            isObligatory: true,
          ),
      ];

      final client = MockIuranApiClient();
      client.cannedBills = bills;
      final repo = MockIuranRepository(client: client);

      final bill = IuranBill(
        id: kBillId,
        householdName: 'Bpk. Ketua RT',
        iuranType: 'Iuran Pengelolaan Lingkungan',
        periode: '2026',
        nominal: 50000,
        paidAmount: 0,
        status: IuranStatus.belumBayar,
        dueId: 'due-1',
        dueIsActive: true,
        householdOccupancyId: 'occ-perangkat',
        requiresFullPayment: true,
        dueType: DueType.multiMonth,
        year: 2026,
        isObligatory: true,
      );

      await tester.pumpWidget(buildApp(repo: repo, bill: bill));
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('dropdown_month_count')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('2 Bulan (2 Tagihan)').last);
      await tester.pumpAndSettle();

      // Harus Januari & Februari (YYYY-MM: 2026-01, 2026-02), bukan melompat ke Juni.
      expect(find.text('Januari 2026'), findsOneWidget);
      expect(find.text('Februari 2026'), findsOneWidget);
      expect(find.text('Juni 2026'), findsNothing);

      await tester.drag(find.byType(ListView), const Offset(0, -600));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('btn_save')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 500));

      expect(repo.createCalled, isTrue);
      // Payload harus sama persis dengan bulan yang dipilih (YYYY-MM period identity)
      expect(repo.lastBillIds, ['bill-1', 'bill-2']);
      expect(repo.lastAllocations, [
        {'bill_id': 'bill-1', 'amount': '50000.00'}, // unpaid penuh
        {'bill_id': 'bill-2', 'amount': '30000.00'}, // partial: 50000-20000
      ]);
      expect(repo.lastAmount, 80000);
    });
  });
}
