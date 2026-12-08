import 'dart:typed_data';
import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:social_finance/core/api/client.dart';

final backupApiClientProvider = Provider<BackupApiClient>((ref) {
  final apiClient = ref.watch(apiClientProvider);
  return BackupApiClient(dio: apiClient.dio);
});

class BackupApiClient {
  final Dio dio;
  const BackupApiClient({required this.dio});

  static const _base = '/api/v1/backup';

  Future<Map<String, dynamic>> getOverview({String? rtId}) async {
    final res = await dio.get<Map<String, dynamic>>(
      '$_base/overview',
      queryParameters: {if (rtId != null && rtId.isNotEmpty) 'rt_id': rtId},
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> getRetentionConfig() async {
    final res = await dio.get<Map<String, dynamic>>('$_base/retention/config');
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> updateRetentionConfig(
    Map<String, dynamic> payload,
  ) async {
    final res = await dio.put<Map<String, dynamic>>(
      '$_base/retention/config',
      data: payload,
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> triggerArchiveJob({
    bool dryRun = false,
    bool runSync = true,
  }) async {
    final res = await dio.post<Map<String, dynamic>>(
      '$_base/retention/jobs',
      data: {'dry_run': dryRun, 'run_sync': runSync},
      options: Options(
        headers: {'Idempotency-Key': 'mob-arch-${DateTime.now().millisecondsSinceEpoch}'},
      ),
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> getArchiveStorageSettings() async {
    final res = await dio.get<Map<String, dynamic>>(
      '$_base/storage/archive-settings',
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<List<Map<String, dynamic>>> getArchiveTree() async {
    final res = await dio.get<Map<String, dynamic>>('$_base/archives/tree');
    final list = (res.data?['data'] as List?) ?? const [];
    return list
        .whereType<Map>()
        .map((e) => e.cast<String, dynamic>())
        .toList();
  }

  Future<Map<String, dynamic>> listArchives({
    String? module,
    String? submenu,
    String? query,
    int page = 1,
    int perPage = 20,
  }) async {
    final res = await dio.get<Map<String, dynamic>>(
      '$_base/archives',
      queryParameters: {
        if (module != null && module.isNotEmpty) 'module': module,
        if (submenu != null && submenu.isNotEmpty) 'submenu': submenu,
        if (query != null && query.isNotEmpty) 'q': query,
        'page': page,
        'per_page': perPage,
      },
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> createRestoreSession({
    required List<String> archiveIds,
    String reason = '',
  }) async {
    final res = await dio.post<Map<String, dynamic>>(
      '$_base/archives/restores',
      data: {'archive_ids': archiveIds, 'reason': reason},
      options: Options(
        headers: {'Idempotency-Key': 'mob-res-${DateTime.now().millisecondsSinceEpoch}'},
      ),
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> listRestoreSessions({int page = 1}) async {
    final res = await dio.get<Map<String, dynamic>>(
      '$_base/archives/restores',
      queryParameters: {'page': page, 'per_page': 10},
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> getRestoreSession(String sessionId) async {
    final res = await dio.get<Map<String, dynamic>>(
      '$_base/archives/restores/$sessionId',
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Uint8List> fetchRestoredItemBytes(
    String sessionId,
    String itemId, {
    bool download = false,
  }) async {
    final mode = download ? 'download' : 'preview';
    final res = await dio.get<List<int>>(
      '$_base/archives/restores/$sessionId/items/$itemId/$mode',
      options: Options(responseType: ResponseType.bytes),
    );
    return Uint8List.fromList(res.data ?? const []);
  }

  Future<Map<String, dynamic>> getSystemBackupConfig() async {
    final res = await dio.get<Map<String, dynamic>>('$_base/system/config');
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> updateSystemBackupConfig(
    Map<String, dynamic> payload,
  ) async {
    final res = await dio.put<Map<String, dynamic>>(
      '$_base/system/config',
      data: {...payload, 'auto_prune_enabled': false},
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> listSystemBackups({int page = 1}) async {
    final res = await dio.get<Map<String, dynamic>>(
      '$_base/system/backups',
      queryParameters: {'page': page, 'per_page': 15},
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> createSystemBackup() async {
    final res = await dio.post<Map<String, dynamic>>(
      '$_base/system/backups',
      data: {'run_sync': false},
      options: Options(
        headers: {'Idempotency-Key': 'mob-bkp-${DateTime.now().millisecondsSinceEpoch}'},
      ),
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> verifySystemBackup(String backupId) async {
    final res = await dio.post<Map<String, dynamic>>(
      '$_base/system/backups/$backupId/verify',
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> runRecoveryPreflight(String backupId) async {
    final res = await dio.post<Map<String, dynamic>>(
      '$_base/system/recovery/preflight',
      data: {'backup_id': backupId},
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> listActivityLogs({
    String? category,
    int page = 1,
  }) async {
    final res = await dio.get<Map<String, dynamic>>(
      '$_base/activity-logs',
      queryParameters: {
        if (category != null && category.isNotEmpty) 'category': category,
        'page': page,
        'per_page': 20,
      },
    );
    return res.data ?? <String, dynamic>{};
  }

  // --- Tenant Backup & Independent RT Restore ---

  Future<Map<String, dynamic>> listTenantBackupRTs() async {
    final res = await dio.get<Map<String, dynamic>>('$_base/tenants/rts');
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> listTenantBackups({
    String? rtId,
    String? status,
    int page = 1,
  }) async {
    final res = await dio.get<Map<String, dynamic>>(
      '$_base/tenants',
      queryParameters: {
        if (rtId != null && rtId.isNotEmpty) 'rt_id': rtId,
        if (status != null && status.isNotEmpty) 'status': status,
        'page': page,
        'per_page': 20,
      },
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> createTenantBackup({String? rtId}) async {
    final res = await dio.post<Map<String, dynamic>>(
      '$_base/tenants',
      data: {if (rtId != null && rtId.isNotEmpty) 'rt_id': rtId},
      options: Options(
        headers: {'Idempotency-Key': 'mob-rtbkp-${DateTime.now().millisecondsSinceEpoch}'},
      ),
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> verifyTenantBackup(String backupId) async {
    final res = await dio.post<Map<String, dynamic>>(
      '$_base/tenants/$backupId/verify',
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> requestTenantRestore(
    String backupId, {
    required String rtId,
  }) async {
    final res = await dio.post<Map<String, dynamic>>(
      '$_base/tenants/$backupId/restore',
      data: {'rt_id': rtId, 'confirm': true},
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> listTenantRestoreJournals({
    String? rtId,
    int page = 1,
  }) async {
    final res = await dio.get<Map<String, dynamic>>(
      '$_base/tenants/restores',
      queryParameters: {
        if (rtId != null && rtId.isNotEmpty) 'rt_id': rtId,
        'page': page,
        'per_page': 20,
      },
    );
    return res.data ?? <String, dynamic>{};
  }

  Future<Map<String, dynamic>> retryTenantRestore(String journalId) async {
    final res = await dio.post<Map<String, dynamic>>(
      '$_base/tenants/restores/$journalId/retry',
    );
    return res.data ?? <String, dynamic>{};
  }
}

String formatBackupBytes(num? bytes) {
  if (bytes == null || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  var val = bytes.toDouble();
  var idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return '${val >= 10 || idx == 0 ? val.toStringAsFixed(0) : val.toStringAsFixed(2)} ${units[idx]}';
}
