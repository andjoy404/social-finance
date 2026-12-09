import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:social_finance/features/kas/data/kas_api_models.dart';
import 'package:social_finance/features/kas/export/kas_report_model.dart';
import 'package:social_finance/features/kas/presentation/screens/kas_report_screen.dart';

List<BackendTransaction> _buildFixtureTransactions(int count) {
  final list = <BackendTransaction>[
    BackendTransaction(
      id: 'iuran-1',
      rtId: 'rt-02',
      categoryId: 'cat-iuran',
      type: 'income',
      amount: '150000.00',
      categoryName: 'Iuran Warga',
      paymentMethod: 'TRANSFER',
      description: 'Iuran Blok A1',
      occurredAt: '2026-10-01T08:00:00Z',
      status: 'posted',
    ),
    BackendTransaction(
      id: 'iuran-2',
      rtId: 'rt-02',
      categoryId: 'cat-iuran',
      type: 'income',
      amount: '150000.00',
      categoryName: 'Iuran Warga',
      paymentMethod: 'CASH',
      description: 'Iuran Blok A2',
      occurredAt: '2026-10-02T08:00:00Z',
      status: 'posted',
    ),
  ];
  for (var i = 1; i <= count; i++) {
    list.add(
      BackendTransaction(
        id: 'exp-$i',
        rtId: 'rt-02',
        categoryId: i.isEven ? 'cat-kebersihan' : 'cat-keamanan',
        type: 'expense',
        amount: '${10000 + i * 500}.00',
        categoryName: i.isEven ? 'Kebersihan' : 'Keamanan',
        paymentMethod: i.isEven ? 'TRANSFER' : 'CASH',
        description: 'Pengeluaran Operasional #$i',
        occurredAt: '2026-10-${((i % 25) + 3).toString().padLeft(2, '0')}T09:00:00Z',
        status: 'posted',
      ),
    );
  }
  // Draft transaction must be excluded from both overview and detail appendix
  list.add(
    BackendTransaction(
      id: 'draft-1',
      rtId: 'rt-02',
      categoryId: 'cat-draft',
      type: 'expense',
      amount: '999999.00',
      categoryName: 'Draft',
      paymentMethod: 'CASH',
      description: 'Transaksi Draft Tersembunyi',
      occurredAt: '2026-10-28T09:00:00Z',
      status: 'draft',
    ),
  );
  return list;
}

void main() {
  test('buildKasTransactionDetailRows includes all posted transactions up to the last item', () {
    final txs = _buildFixtureTransactions(40);
    final rows = buildKasTransactionDetailRows(txs);

    // 1 accumulated Iuran Warga row + 40 expense rows = 41 rows (draft excluded)
    expect(rows.length, 41);
    expect(rows.first.keterangan, 'Akumulasi Iuran Warga');
    expect(rows.first.debetCents, 30000000);
    expect(rows.last.keterangan, 'Pengeluaran Operasional #40');
    expect(rows.last.kreditCents, (10000 + 40 * 500) * 100);
    expect(rows.any((r) => r.keterangan.contains('Draft')), isFalse);
  });

  for (final target in [
    (name: 'Android 360dp', platform: TargetPlatform.android, width: 360.0),
    (name: 'iOS 375dp', platform: TargetPlatform.iOS, width: 375.0),
  ]) {
    testWidgets('KasReportDocument fits viewport width with all columns & all transactions on ${target.name}', (tester) async {
      final txs = _buildFixtureTransactions(25);
      final model = buildKasReport(
        transactions: txs,
        openingBalance: '2000000.00',
        period: '2026-10',
        identity: const KasReportIdentity(
          orgName: 'Cluster Urena',
          rtLabel: 'RT 02',
          rwLabel: 'RW 016',
        ),
        generatedAt: DateTime(2026, 10, 23),
      );

      await tester.pumpWidget(
        MaterialApp(
          theme: ThemeData(platform: target.platform),
          home: Scaffold(
            body: SingleChildScrollView(
              child: KasReportDocument(
                model: model,
                transactions: txs,
                zoom: 1.0,
                viewportWidth: target.width,
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // Overview (Page 1) and Lampiran: Rincian Transaksi (Page 2+) both rendered
      expect(find.byKey(const Key('kas-report-statement')), findsOneWidget);
      expect(find.byKey(const Key('kas-report-recap')), findsOneWidget);
      expect(find.byKey(const Key('kas-report-detail-section')), findsOneWidget);
      expect(find.byKey(const Key('kas-report-detail-table')), findsOneWidget);

      // Verify first accumulated row and LAST transaction #25 + its nominal are present
      expect(find.text('Akumulasi Iuran Warga'), findsOneWidget);
      expect(find.text('Pengeluaran Operasional #25'), findsOneWidget);
      expect(find.text(formatRp((10000 + 25 * 500) * 100)), findsAtLeastNWidgets(1));

      // Fit-to-width: rendered width at zoom 1.0 must equal viewportWidth (no horizontal scroll required)
      final docSize = tester.getSize(find.byType(KasReportDocument));
      expect(docSize.width, lessThanOrEqualTo(target.width + 0.01));
    });
  }
}
