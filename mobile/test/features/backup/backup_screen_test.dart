import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:social_finance/features/backup/data/backup_api_client.dart';
import 'package:social_finance/features/backup/presentation/screens/backup_screen.dart';

class _FakeBackupApiClient extends BackupApiClient {
  final Map<String, dynamic> overviewData;
  _FakeBackupApiClient(this.overviewData) : super(dio: Dio());

  @override
  Future<Map<String, dynamic>> getOverview({String? rtId}) async =>
      overviewData;

  @override
  Future<Map<String, dynamic>> getRetentionConfig() async => {
        'retention_days': 365,
        'scheduler_interval_hours': 24,
        'schedule_time_wib': '02:00',
        'batch_size': 100,
      };

  @override
  Future<Map<String, dynamic>> getArchiveStorageSettings() async => {
        'active_bucket': 'social-finance-payment-proofs',
        'archive_bucket': 'social-finance-archive',
        'storage_healthy': true,
        'archive_total_files': 3,
        'archive_total_bytes': 4096,
      };

  @override
  Future<List<Map<String, dynamic>>> getArchiveTree() async => [];

  @override
  Future<Map<String, dynamic>> listArchives({
    String? module,
    String? submenu,
    String? query,
    int page = 1,
    int perPage = 20,
  }) async =>
      {'data': []};

  @override
  Future<Map<String, dynamic>> listRestoreSessions({int page = 1}) async => {
        'data': [],
      };

  @override
  Future<Map<String, dynamic>> getSystemBackupConfig() async => {
        'config': {
          'max_backup_sets': 10,
          'max_backup_storage_gb': 20,
          'auto_prune_enabled': false,
        },
      };

  @override
  Future<Map<String, dynamic>> listSystemBackups({int page = 1}) async => {
        'data': [],
      };

  @override
  Future<Map<String, dynamic>> listActivityLogs({
    String? category,
    int page = 1,
  }) async =>
      {'data': []};

  @override
  Future<Map<String, dynamic>> listTenantBackupRTs() async => {
        'data': [
          {'id': '11111111-1111-1111-1111-111111111111', 'name': '001'},
          {'id': '22222222-2222-2222-2222-222222222222', 'name': '002'},
        ],
      };

  @override
  Future<Map<String, dynamic>> listTenantBackups({
    String? rtId,
    String? status,
    int page = 1,
  }) async =>
      {
        'data': [
          {
            'id': 'tb-1',
            'backup_code': 'sf-rtbkp-20261207-001',
            'rt_id': '11111111-1111-1111-1111-111111111111',
            'rt_name': '001',
            'status': 'completed',
            'integrity_status': 'verified',
            'total_size_bytes': 4096,
          },
        ],
      };

  @override
  Future<Map<String, dynamic>> listTenantRestoreJournals({
    String? rtId,
    int page = 1,
  }) async =>
      {'data': []};
}

void main() {
  testWidgets(
    'SuperAdmin sees System Backup tab and capacity warning popup when full',
    (tester) async {
      final fakeApi = _FakeBackupApiClient({
        'active_storage_bytes': 1024,
        'active_files_count': 2,
        'archive_storage_bytes': 2048,
        'archive_files_count': 3,
        'backup_storage_bytes': 20 * 1024 * 1024 * 1024,
        'generated_backup_count': 10,
        'imported_backup_count': 1,
        'is_same_host_warning': true,
        'same_host_warning_message': 'Backup di host yang sama.',
        'capacity_status': {
          'status': 'full',
          'sets_counted_toward_cap': 10,
          'max_backup_sets': 10,
          'sets_percent': 100.0,
          'backup_storage_used_bytes': 20 * 1024 * 1024 * 1024,
          'storage_percent': 100.0,
          'host_disk_free_bytes': 6 * 1024 * 1024 * 1024,
          'reasons': ['Jumlah System Backup Sets mencapai batas (10/10).'],
        },
      });

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            backupApiClientProvider.overrideWithValue(fakeApi),
          ],
          child: const MaterialApp(
            home: BackupScreen(
              debugUserOverride: {
                'id': 'sa-1',
                'system_role': 'super_admin',
                'role': 'super_admin',
              },
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('System Backup'), findsOneWidget);
      expect(find.text('Kapasitas System Backup Penuh'), findsOneWidget);
    },
  );

  testWidgets('Ketua RT does NOT see System Backup tab', (tester) async {
    final fakeApi = _FakeBackupApiClient({
      'active_storage_bytes': 1024,
      'active_files_count': 2,
      'archive_storage_bytes': 2048,
      'archive_files_count': 3,
      'is_same_host_warning': true,
      'same_host_warning_message': 'Backup di host yang sama.',
    });

    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          backupApiClientProvider.overrideWithValue(fakeApi),
        ],
        child: const MaterialApp(
          home: BackupScreen(
            debugUserOverride: {
              'id': 'ketua-1',
              'role': 'pengurus',
              'jabatan': 'ketua',
              'effective_permissions': [
                'backup.overview.read',
                'backup.archive.read',
                'backup.archive.restore',
                'backup.activity.read',
              ],
            },
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('File Archive'), findsOneWidget);
    expect(find.text('Backup RT'), findsOneWidget);
    expect(find.text('System Backup'), findsNothing);

    // Open Backup RT tab and verify Ketua RT sees Buat Backup Sekarang and NO RT dropdown
    await tester.tap(find.text('Backup RT'));
    await tester.pumpAndSettle();
    expect(find.text('Buat Backup Sekarang'), findsOneWidget);
    expect(find.text('sf-rtbkp-20261207-001'), findsOneWidget);
    expect(find.byKey(const Key('tenant-rt-selector')), findsNothing);
  });

  testWidgets('SuperAdmin sees Tenant Backup tab with RT selector dropdown', (tester) async {
    final fakeApi = _FakeBackupApiClient({
      'active_storage_bytes': 1024,
      'active_files_count': 2,
      'archive_storage_bytes': 2048,
      'archive_files_count': 3,
      'is_same_host_warning': false,
    });

    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          backupApiClientProvider.overrideWithValue(fakeApi),
        ],
        child: const MaterialApp(
          home: BackupScreen(
            debugUserOverride: {
              'id': 'sa-1',
              'system_role': 'super_admin',
              'role': 'super_admin',
            },
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Tenant Backup'), findsOneWidget);
    expect(find.text('System Backup'), findsOneWidget);
    await tester.tap(find.text('Tenant Backup'));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('tenant-rt-selector')), findsOneWidget);
    expect(find.text('Buat Backup RT'), findsOneWidget);
  });
}
