import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/utils/permissions.dart';
import 'package:social_finance/core/widgets/menu_app_bar_title.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/backup/data/backup_api_client.dart';

class BackupScreen extends ConsumerStatefulWidget {
  final Map<String, dynamic>? debugUserOverride;
  const BackupScreen({super.key, this.debugUserOverride});

  @override
  ConsumerState<BackupScreen> createState() => _BackupScreenState();
}

class _BackupScreenState extends ConsumerState<BackupScreen>
    with TickerProviderStateMixin {
  TabController? _tabController;
  bool _loading = false;
  bool _capacityWarningShown = false;

  Map<String, dynamic>? _overview;
  Map<String, dynamic>? _retentionCfg;
  Map<String, dynamic>? _archiveStorage;
  List<Map<String, dynamic>> _archiveTree = [];
  List<Map<String, dynamic>> _archives = [];
  List<Map<String, dynamic>> _restores = [];
  final Set<String> _selectedArchiveIds = {};
  String _selectedModule = '';
  String _selectedSubmenu = '';

  Map<String, dynamic>? _sysCfg;
  List<Map<String, dynamic>> _backups = [];
  List<Map<String, dynamic>> _logs = [];

  List<Map<String, dynamic>> _tenantRTs = [];
  List<Map<String, dynamic>> _tenantBackups = [];
  List<Map<String, dynamic>> _tenantJournals = [];
  String? _selectedTenantRTId;
  bool _tenantActionBusy = false;

  List<String> _tabLabelsFor(bool isSuperAdmin) => [
        'Overview',
        isSuperAdmin ? 'Tenant Backup' : 'Backup RT',
        'Retention',
        'Archive Storage',
        'File Archive',
        if (isSuperAdmin) 'System Backup',
        'Activity Log',
      ];

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _loadAll();
    });
  }

  @override
  void dispose() {
    _tabController?.dispose();
    super.dispose();
  }

  Future<void> _loadAll() async {
    final user =
        widget.debugUserOverride ?? ref.read(authRepositoryProvider)?.valueOrNull;
    final isSA = isBackupSuperAdmin(user);
    final api = ref.read(backupApiClientProvider);

    setState(() => _loading = true);
    try {
      final results = await Future.wait([
        api.getOverview(),
        api.getRetentionConfig(),
        api.getArchiveStorageSettings(),
        api.getArchiveTree(),
        api.listArchives(module: _selectedModule, submenu: _selectedSubmenu),
        api.listRestoreSessions(),
        api.listActivityLogs(),
        if (isSA) api.getSystemBackupConfig(),
        if (isSA) api.listSystemBackups(),
      ]);

      final tenantResults = await Future.wait([
        api.listTenantBackupRTs().catchError((_) => <String, dynamic>{'data': []}),
        api.listTenantBackups().catchError((_) => <String, dynamic>{'data': []}),
        api.listTenantRestoreJournals().catchError((_) => <String, dynamic>{'data': []}),
      ]);

      if (!mounted) return;
      final ov = results[0] as Map<String, dynamic>;
      setState(() {
        _overview = ov;
        _retentionCfg = results[1] as Map<String, dynamic>;
        _archiveStorage = results[2] as Map<String, dynamic>;
        _archiveTree = results[3] as List<Map<String, dynamic>>;
        _archives = ((results[4] as Map<String, dynamic>)['data'] as List? ?? [])
            .whereType<Map>()
            .map((e) => e.cast<String, dynamic>())
            .toList();
        _restores = ((results[5] as Map<String, dynamic>)['data'] as List? ?? [])
            .whereType<Map>()
            .map((e) => e.cast<String, dynamic>())
            .toList();
        _logs = ((results[6] as Map<String, dynamic>)['data'] as List? ?? [])
            .whereType<Map>()
            .map((e) => e.cast<String, dynamic>())
            .toList();
        _tenantRTs = (tenantResults[0]['data'] as List? ?? [])
            .whereType<Map>()
            .map((e) => e.cast<String, dynamic>())
            .toList();
        _tenantBackups = (tenantResults[1]['data'] as List? ?? [])
            .whereType<Map>()
            .map((e) => e.cast<String, dynamic>())
            .toList();
        _tenantJournals = (tenantResults[2]['data'] as List? ?? [])
            .whereType<Map>()
            .map((e) => e.cast<String, dynamic>())
            .toList();
        if (isSA && results.length >= 9) {
          _sysCfg = (results[7] as Map<String, dynamic>)['config']
              as Map<String, dynamic>?;
          _backups =
              ((results[8] as Map<String, dynamic>)['data'] as List? ?? [])
                  .whereType<Map>()
                  .map((e) => e.cast<String, dynamic>())
                  .toList();
        }
      });

      final cap = ov['capacity_status'] as Map<String, dynamic>?;
      final status = (cap?['status'] ?? '').toString();
      if (isSA &&
          (status == 'warning' || status == 'full') &&
          (!_capacityWarningShown || status == 'full')) {
        _capacityWarningShown = true;
        _showCapacityWarningDialog(cap!);
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('Gagal memuat data Backup: $e')),
        );
      }
    } finally {
      if (mounted) setState(() => _loading = false);
    }
  }

  void _showCapacityWarningDialog(Map<String, dynamic> cap) {
    final isFull = cap['status'] == 'full';
    final reasons = ((cap['reasons'] as List?) ?? const []).join('\n');
    showDialog<void>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Row(
          children: [
            Icon(
              Icons.warning_amber_rounded,
              color: isFull ? AppColors.danger : AppColors.warning,
            ),
            const SizedBox(width: 8),
            Expanded(
              child: Text(
                isFull
                    ? 'Kapasitas System Backup Penuh'
                    : 'Peringatan Kapasitas Backup',
              ),
            ),
          ],
        ),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(reasons.isNotEmpty
                ? reasons
                : 'Kapasitas System Backup mendekati batas.'),
            const SizedBox(height: 12),
            Text(
              'Sets: ${cap['sets_counted_toward_cap']} / ${cap['max_backup_sets'] ?? 'Unlimited'} (${cap['sets_percent']}%)',
            ),
            Text(
              'Storage: ${formatBackupBytes(cap['backup_storage_used_bytes'] as num?)} (${cap['storage_percent']}%)',
            ),
            const SizedBox(height: 8),
            const Text(
              'Backup lama tidak pernah dihapus otomatis. Unduh backup lama terlebih dahulu atau sesuaikan batas kapasitas.',
              style: TextStyle(fontSize: 12),
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(ctx).pop(),
            child: const Text('Tutup'),
          ),
        ],
      ),
    );
  }

  Future<void> _restoreSelected() async {
    if (_selectedArchiveIds.isEmpty) return;
    final api = ref.read(backupApiClientProvider);
    try {
      final sess = await api.createRestoreSession(
        archiveIds: _selectedArchiveIds.toList(),
        reason: 'Penelusuran arsip mobile (Read-Only)',
      );
      if (!mounted) return;
      _selectedArchiveIds.clear();
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(
            'Restore Read-Only siap (${sess['restored_count']}/${sess['total_requested']} file)',
          ),
        ),
      );
      await _loadAll();
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('Gagal membuat restore: $e')),
        );
      }
    }
  }

  Future<void> _openRestoreSessionPreview(String sessionId) async {
    final api = ref.read(backupApiClientProvider);
    try {
      final sess = await api.getRestoreSession(sessionId);
      final items = ((sess['items'] as List?) ?? const [])
          .whereType<Map>()
          .map((e) => e.cast<String, dynamic>())
          .toList();
      if (!mounted) return;
      showModalBottomSheet<void>(
        context: context,
        isScrollControlled: true,
        builder: (ctx) => SafeArea(
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const Text(
                  'File Restore (Mode READ-ONLY)',
                  style: TextStyle(fontSize: 16, fontWeight: FontWeight.bold),
                ),
                const SizedBox(height: 8),
                ...items.map((it) {
                  final arch = it['archive'] as Map<String, dynamic>?;
                  final name =
                      arch?['original_filename']?.toString() ??
                      it['requested_ref_id'].toString();
                  final ready = it['status'] == 'ready';
                  return ListTile(
                    dense: true,
                    title: Text(name),
                    subtitle: Text('Status: ${it['status']}'),
                    trailing: ready
                        ? IconButton(
                            icon: const Icon(Icons.visibility_outlined),
                            onPressed: () async {
                              final bytes = await api.fetchRestoredItemBytes(
                                sessionId,
                                it['id'].toString(),
                              );
                              if (!ctx.mounted) return;
                              showDialog<void>(
                                context: ctx,
                                builder: (_) => Dialog(
                                  child: Padding(
                                    padding: const EdgeInsets.all(12),
                                    child: Image.memory(bytes),
                                  ),
                                ),
                              );
                            },
                          )
                        : null,
                  );
                }),
              ],
            ),
          ),
        ),
      );
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('Gagal membuka sesi restore: $e')),
        );
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final user =
        widget.debugUserOverride ?? ref.watch(authRepositoryProvider)?.valueOrNull;
    final isSA = isBackupSuperAdmin(user);
    final canRestore =
        isSA || userHasPermission(user, 'backup.archive.restore');
    final labels = _tabLabelsFor(isSA);

    if (_tabController == null || _tabController!.length != labels.length) {
      _tabController?.dispose();
      _tabController = TabController(length: labels.length, vsync: this);
    }

    return Scaffold(
      appBar: AppBar(
        title: const MenuAppBarTitle(title: 'BACKUP'),
        actions: [
          IconButton(
            icon: const Icon(Icons.refresh),
            onPressed: _loadAll,
          ),
        ],
        bottom: TabBar(
          controller: _tabController,
          isScrollable: true,
          indicatorColor: AppColors.accent,
          tabs: labels.map((l) => Tab(text: l)).toList(),
        ),
      ),
      body: _loading && _overview == null
          ? const Center(child: CircularProgressIndicator())
          : TabBarView(
              controller: _tabController,
              children: [
                _buildOverviewTab(isSA),
                _buildTenantBackupTab(isSA),
                _buildRetentionTab(isSA),
                _buildArchiveStorageTab(),
                _buildFileArchiveTab(canRestore),
                if (isSA) _buildSystemBackupTab(),
                _buildActivityLogTab(),
              ],
            ),
    );
  }

  Widget _buildOverviewTab(bool isSA) {
    final ov = _overview;
    if (ov == null) return const Center(child: Text('Data belum tersedia'));
    final cap = ov['capacity_status'] as Map<String, dynamic>?;
    return RefreshIndicator(
      onRefresh: _loadAll,
      child: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          if (ov['is_same_host_warning'] == true)
            Card(
              color: Colors.amber.withValues(alpha: 0.14),
              child: Padding(
                padding: const EdgeInsets.all(12),
                child: Row(
                  children: [
                    const Icon(Icons.warning_amber_rounded, color: Colors.amber),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        ov['same_host_warning_message']?.toString() ??
                            'Backup berada di host VPS yang sama.',
                        style: const TextStyle(fontSize: 12),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          const SizedBox(height: 8),
          _metricCard(
            'Active Storage',
            formatBackupBytes(ov['active_storage_bytes'] as num?),
            '${ov['active_files_count'] ?? 0} file aktif',
          ),
          _metricCard(
            'Archive Storage (Permanen)',
            formatBackupBytes(ov['archive_storage_bytes'] as num?),
            '${ov['archive_files_count'] ?? 0} file arsip',
          ),
          if (isSA)
            _metricCard(
              'System Backup Storage',
              formatBackupBytes(ov['backup_storage_bytes'] as num?),
              '${ov['generated_backup_count'] ?? 0} generated · ${ov['imported_backup_count'] ?? 0} imported',
            ),
          if (isSA && cap != null)
            Card(
              child: Padding(
                padding: const EdgeInsets.all(12),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      'Kapasitas System Backup (${cap['status']})',
                      style: const TextStyle(fontWeight: FontWeight.bold),
                    ),
                    const SizedBox(height: 6),
                    Text(
                      'Sets: ${cap['sets_counted_toward_cap']} / ${cap['max_backup_sets'] ?? 'Unlimited'} (${cap['sets_percent']}%)',
                    ),
                    Text(
                      'Disk VPS Bebas: ${formatBackupBytes(cap['host_disk_free_bytes'] as num?)}',
                    ),
                  ],
                ),
              ),
            ),
        ],
      ),
    );
  }

  Widget _buildRetentionTab(bool isSA) {
    final cfg = _retentionCfg;
    if (cfg == null) return const Center(child: Text('Memuat konfigurasi...'));
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        if (!isSA)
          const Card(
            child: Padding(
              padding: EdgeInsets.all(12),
              child: Text(
                'Mode Read-Only: Pengaturan retensi global dikelola SuperAdmin.',
              ),
            ),
          ),
        ListTile(
          title: const Text('Retention Days'),
          trailing: Text('${cfg['retention_days']} hari'),
        ),
        ListTile(
          title: const Text('Scheduler Interval'),
          trailing: Text(
            '${cfg['scheduler_interval_hours']} jam (${cfg['schedule_time_wib']} WIB)',
          ),
        ),
        ListTile(
          title: const Text('Batch Size'),
          trailing: Text('${cfg['batch_size']} file'),
        ),
        const ListTile(
          title: Text('File Archive Policy'),
          trailing: Chip(label: Text('Permanen')),
        ),
        if (isSA)
          Padding(
            padding: const EdgeInsets.only(top: 12),
            child: ElevatedButton.icon(
              icon: const Icon(Icons.archive_outlined),
              label: const Text('Jalankan Archive Job Manual'),
              onPressed: () async {
                await ref
                    .read(backupApiClientProvider)
                    .triggerArchiveJob(dryRun: false, runSync: true);
                if (mounted) {
                  ScaffoldMessenger.of(context).showSnackBar(
                    const SnackBar(content: Text('Archive Job selesai')),
                  );
                }
                await _loadAll();
              },
            ),
          ),
      ],
    );
  }

  Widget _buildArchiveStorageTab() {
    final st = _archiveStorage;
    if (st == null) return const Center(child: Text('Memuat status storage...'));
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        _metricCard(
          'Archive Bucket (Private)',
          st['archive_bucket']?.toString() ?? '-',
          '${st['archive_total_files'] ?? 0} file · ${formatBackupBytes(st['archive_total_bytes'] as num?)}',
        ),
        _metricCard(
          'Active Bucket (Private)',
          st['active_bucket']?.toString() ?? '-',
          'Kesehatan RustFS: ${st['storage_healthy'] == true ? 'Healthy' : 'Unhealthy'}',
        ),
        const ListTile(
          title: Text('Auto-Delete File Archive'),
          trailing: Chip(label: Text('Nonaktif (Permanen)')),
        ),
      ],
    );
  }

  Widget _buildFileArchiveTab(bool canRestore) {
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        if (_archiveTree.isNotEmpty)
          Wrap(
            spacing: 8,
            runSpacing: 6,
            children: [
              ChoiceChip(
                label: const Text('Semua'),
                selected: _selectedModule.isEmpty,
                onSelected: (_) {
                  setState(() {
                    _selectedModule = '';
                    _selectedSubmenu = '';
                  });
                  _loadAll();
                },
              ),
              ..._archiveTree.map((n) {
                final m = n['module_code'].toString();
                final s = (n['submenu_code'] ?? '').toString();
                return ChoiceChip(
                  label: Text('${n['module_label']}/${n['submenu_label']} (${n['file_count']})'),
                  selected: _selectedModule == m && _selectedSubmenu == s,
                  onSelected: (_) {
                    setState(() {
                      _selectedModule = m;
                      _selectedSubmenu = s;
                    });
                    _loadAll();
                  },
                );
              }),
            ],
          ),
        if (canRestore && _selectedArchiveIds.isNotEmpty)
          Padding(
            padding: const EdgeInsets.symmetric(vertical: 8),
            child: ElevatedButton.icon(
              icon: const Icon(Icons.restore_page_outlined),
              label: Text('Restore Read-Only (${_selectedArchiveIds.length} file)'),
              onPressed: _restoreSelected,
            ),
          ),
        const SizedBox(height: 8),
        if (_archives.isEmpty)
          const Padding(
            padding: EdgeInsets.all(24),
            child: Center(child: Text('Belum ada file di File Archive')),
          )
        else
          ..._archives.map((a) {
            final id = a['id'].toString();
            final selected = _selectedArchiveIds.contains(id);
            return CheckboxListTile(
              value: selected,
              onChanged: canRestore
                  ? (v) => setState(() {
                        if (v == true) {
                          _selectedArchiveIds.add(id);
                        } else {
                          _selectedArchiveIds.remove(id);
                        }
                      })
                  : null,
              title: Text(a['original_filename']?.toString() ?? '-'),
              subtitle: Text(
                '${a['module_code']}/${a['submenu_code']} · ${formatBackupBytes(a['size_bytes'] as num?)}',
              ),
            );
          }),
        if (_restores.isNotEmpty) ...[
          const Divider(height: 24),
          const Text(
            'Riwayat Restore (Read-Only)',
            style: TextStyle(fontWeight: FontWeight.bold),
          ),
          ..._restores.map(
            (r) => ListTile(
              title: Text('Sesi ${r['status']} (${r['restored_count']}/${r['total_requested']} file)'),
              subtitle: Text('Kedaluwarsa: ${r['expires_at']}'),
              trailing: TextButton(
                onPressed: () => _openRestoreSessionPreview(r['id'].toString()),
                child: const Text('Buka'),
              ),
            ),
          ),
        ],
      ],
    );
  }

  Widget _buildSystemBackupTab() {
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        if (_sysCfg != null)
          Card(
            child: Padding(
              padding: const EdgeInsets.all(12),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  const Text(
                    'Batas Kapasitas System Backup',
                    style: TextStyle(fontWeight: FontWeight.bold),
                  ),
                  Text(
                    'Max Backup Sets: ${_sysCfg!['max_backup_sets'] ?? 'Unlimited'} · Max Storage: ${_sysCfg!['max_backup_storage_gb'] ?? 'Unlimited'} GB · Auto-Prune: Nonaktif',
                    style: const TextStyle(fontSize: 12),
                  ),
                ],
              ),
            ),
          ),
        const SizedBox(height: 8),
        ElevatedButton.icon(
          icon: const Icon(Icons.backup_outlined),
          label: const Text('Buat System Backup Sekarang'),
          onPressed: () async {
            try {
              await ref.read(backupApiClientProvider).createSystemBackup();
              if (mounted) {
                ScaffoldMessenger.of(context).showSnackBar(
                  const SnackBar(content: Text('System Backup masuk antrean')),
                );
              }
              await _loadAll();
            } catch (e) {
              if (mounted) {
                ScaffoldMessenger.of(context).showSnackBar(
                  SnackBar(content: Text('Gagal: $e')),
                );
              }
            }
          },
        ),
        const SizedBox(height: 12),
        if (_backups.isEmpty)
          const Center(child: Text('Belum ada System Backup'))
        else
          ..._backups.map(
            (b) => Card(
              child: ListTile(
                title: Text(b['backup_code']?.toString() ?? '-'),
                subtitle: Text(
                  'Source: ${b['source']} · Total: ${formatBackupBytes(b['total_size_bytes'] as num?)} · Integritas: ${b['integrity_status']}',
                ),
                trailing: IconButton(
                  icon: const Icon(Icons.verified_outlined),
                  onPressed: () async {
                    await ref
                        .read(backupApiClientProvider)
                        .verifySystemBackup(b['id'].toString());
                    await _loadAll();
                  },
                ),
              ),
            ),
          ),
      ],
    );
  }

  Future<void> _confirmAndRestoreTenant(Map<String, dynamic> b) async {
    final rtName = b['rt_name']?.toString() ?? b['rt_id']?.toString() ?? '-';
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Konfirmasi Restore Backup RT'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const Text(
              'Data RT akan dikembalikan ke kondisi snapshot ini. Data RT lain, akun global, dan data RW tidak akan diubah.',
            ),
            const SizedBox(height: 12),
            Text('Target RT: RT $rtName'),
            Text('Backup: ${b['backup_code']}'),
            Text('Ukuran: ${formatBackupBytes(b['total_size_bytes'] as num?)}'),
            Text('Integritas: ${b['integrity_status']}'),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(ctx).pop(false),
            child: const Text('Batal'),
          ),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: AppColors.danger),
            onPressed: () => Navigator.of(ctx).pop(true),
            child: const Text('Ya, Restore RT'),
          ),
        ],
      ),
    );
    if (confirmed != true) return;
    setState(() => _tenantActionBusy = true);
    try {
      await ref.read(backupApiClientProvider).requestTenantRestore(
            b['id'].toString(),
            rtId: b['rt_id'].toString(),
          );
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text('Restore RT $rtName berhasil dijadwalkan.')),
      );
      await _loadAll();
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('Gagal memulai restore RT: $e')),
        );
      }
    } finally {
      if (mounted) setState(() => _tenantActionBusy = false);
    }
  }

  Widget _buildTenantBackupTab(bool isSA) {
    final activeRTLabel = !isSA && _tenantRTs.isNotEmpty
        ? 'RT ${_tenantRTs.first['name']}'
        : null;
    return RefreshIndicator(
      onRefresh: _loadAll,
      child: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          Card(
            child: Padding(
              padding: const EdgeInsets.all(12),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    isSA ? 'Tenant Backup & Restore (Per RT)' : 'Backup RT',
                    style: const TextStyle(
                      fontSize: 16,
                      fontWeight: FontWeight.bold,
                    ),
                  ),
                  if (activeRTLabel != null) ...[
                    const SizedBox(height: 6),
                    Text('Identitas RT Aktif: $activeRTLabel'),
                  ],
                  if (isSA) ...[
                    const SizedBox(height: 12),
                    DropdownButtonFormField<String>(
                      key: const Key('tenant-rt-selector'),
                      decoration: const InputDecoration(
                        labelText: 'Pilih RT Target',
                        border: OutlineInputBorder(),
                        isDense: true,
                      ),
                      value: _selectedTenantRTId,
                      items: _tenantRTs
                          .map(
                            (rt) => DropdownMenuItem<String>(
                              value: rt['id'].toString(),
                              child: Text('RT ${rt['name']}'),
                            ),
                          )
                          .toList(),
                      onChanged: (v) => setState(() => _selectedTenantRTId = v),
                    ),
                  ],
                  const SizedBox(height: 12),
                  SizedBox(
                    width: double.infinity,
                    child: FilledButton.icon(
                      icon: const Icon(Icons.backup_outlined),
                      label: Text(
                        isSA ? 'Buat Backup RT' : 'Buat Backup Sekarang',
                      ),
                      onPressed: _tenantActionBusy ||
                              (isSA && (_selectedTenantRTId == null || _selectedTenantRTId!.isEmpty))
                          ? null
                          : () async {
                              setState(() => _tenantActionBusy = true);
                              try {
                                await ref
                                    .read(backupApiClientProvider)
                                    .createTenantBackup(
                                      rtId: isSA ? _selectedTenantRTId : null,
                                    );
                                if (!mounted) return;
                                ScaffoldMessenger.of(context).showSnackBar(
                                  const SnackBar(
                                    content: Text('Backup RT berhasil dijadwalkan.'),
                                  ),
                                );
                                await _loadAll();
                              } catch (e) {
                                if (mounted) {
                                  ScaffoldMessenger.of(context).showSnackBar(
                                    SnackBar(
                                      content: Text('Gagal membuat backup RT: $e'),
                                    ),
                                  );
                                }
                              } finally {
                                if (mounted) {
                                  setState(() => _tenantActionBusy = false);
                                }
                              }
                            },
                    ),
                  ),
                ],
              ),
            ),
          ),
          const SizedBox(height: 12),
          const Text(
            'Riwayat Backup RT',
            style: TextStyle(fontWeight: FontWeight.bold),
          ),
          const SizedBox(height: 8),
          if (_tenantBackups.isEmpty)
            const Card(
              child: Padding(
                padding: EdgeInsets.all(16),
                child: Center(child: Text('Belum ada riwayat backup RT.')),
              ),
            )
          else
            ..._tenantBackups.map((b) {
              final status = b['status']?.toString() ?? '-';
              final integrity = b['integrity_status']?.toString() ?? '-';
              final canRestore =
                  (status == 'completed' || status == 'restored') &&
                      integrity == 'verified';
              return Card(
                child: ListTile(
                  title: Text(b['backup_code']?.toString() ?? '-'),
                  subtitle: Text(
                    'RT ${b['rt_name'] ?? '-'} · ${formatBackupBytes(b['total_size_bytes'] as num?)} · Status: $status · Integritas: $integrity',
                  ),
                  trailing: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      IconButton(
                        tooltip: 'Verifikasi',
                        icon: const Icon(Icons.verified_outlined),
                        onPressed: _tenantActionBusy
                            ? null
                            : () async {
                                await ref
                                    .read(backupApiClientProvider)
                                    .verifyTenantBackup(b['id'].toString());
                                await _loadAll();
                              },
                      ),
                      IconButton(
                        tooltip: 'Restore RT',
                        icon: const Icon(Icons.restore_outlined),
                        color: canRestore ? AppColors.danger : null,
                        onPressed: !canRestore || _tenantActionBusy
                            ? null
                            : () => _confirmAndRestoreTenant(b),
                      ),
                    ],
                  ),
                ),
              );
            }),
          if (_tenantJournals.isNotEmpty) ...[
            const SizedBox(height: 16),
            const Text(
              'Riwayat Restore RT',
              style: TextStyle(fontWeight: FontWeight.bold),
            ),
            const SizedBox(height: 8),
            ..._tenantJournals.map((j) {
              final jStatus = j['status']?.toString() ?? '-';
              final canRetry = jStatus == 'needs_recovery' ||
                  jStatus == 'failed' ||
                  jStatus == 'rolled_back';
              return Card(
                child: ListTile(
                  dense: true,
                  title: Text(
                    '${j['backup_code'] ?? j['tenant_backup_id']} · Fase: ${j['phase']}',
                  ),
                  subtitle: Text(
                    'Status: $jStatus · Objek: ${j['objects_restored'] ?? 0}',
                  ),
                  trailing: canRetry
                      ? TextButton(
                          onPressed: _tenantActionBusy
                              ? null
                              : () async {
                                  await ref
                                      .read(backupApiClientProvider)
                                      .retryTenantRestore(j['id'].toString());
                                  await _loadAll();
                                },
                          child: const Text('Retry'),
                        )
                      : null,
                ),
              );
            }),
          ],
        ],
      ),
    );
  }

  Widget _buildActivityLogTab() {
    if (_logs.isEmpty) {
      return const Center(child: Text('Belum ada aktivitas Backup/Archive'));
    }
    return ListView.separated(
      padding: const EdgeInsets.all(16),
      itemCount: _logs.length,
      separatorBuilder: (_, _) => const Divider(height: 1),
      itemBuilder: (_, idx) {
        final l = _logs[idx];
        return ListTile(
          dense: true,
          title: Text('${l['category']} · ${l['action']}'),
          subtitle: Text(
            '${l['actor_name'] ?? 'System'} (${l['status']}) · ${l['created_at']}',
          ),
        );
      },
    );
  }

  Widget _metricCard(String title, String value, String subtitle) {
    return Card(
      child: ListTile(
        title: Text(title, style: const TextStyle(fontSize: 13)),
        subtitle: Text(subtitle, style: const TextStyle(fontSize: 12)),
        trailing: Text(
          value,
          style: const TextStyle(fontSize: 16, fontWeight: FontWeight.bold),
        ),
      ),
    );
  }
}
