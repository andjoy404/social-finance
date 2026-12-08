import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import 'package:social_finance/core/navigators/form_navigation_guard.dart';
import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/theme/app_radius.dart';
import 'package:social_finance/core/theme/app_spacing.dart';
import 'package:social_finance/core/utils/rupiah_formatter.dart';
import 'package:social_finance/core/widgets/app_button.dart';
import 'package:social_finance/core/widgets/app_card.dart';
import 'package:social_finance/core/widgets/app_text_field.dart';
import 'package:social_finance/core/widgets/double_back_exit_scope.dart';
import 'package:social_finance/core/widgets/empty_state.dart';
import 'package:social_finance/core/widgets/menu_app_bar_title.dart';
import 'package:social_finance/core/models/role.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/kas/data/kas_api_models.dart';
import 'package:social_finance/features/kas/data/kas_models.dart';
import 'package:social_finance/features/kas/data/kas_repository.dart';
import 'package:social_finance/features/kas/presentation/screens/kas_report_screen.dart';

bool _hasKasWriteAccess(WidgetRef ref) {
  final authState = ref.read(authRepositoryProvider);
  final systemRole = authState?.valueOrNull?['system_role'] as String?;
  if (systemRole == 'super_admin') return true;

  final jabatan = authState?.valueOrNull?['jabatan'] as String?;
  // Sekretaris RT tidak memiliki WRITE Kas — hanya READ.
  // Humas, Sosial, dan Operasional hanya memiliki akses READ Kas; tidak boleh WRITE transaksi.
  if (jabatan == 'humas' ||
      jabatan == 'humas_rt' ||
      jabatan == 'seksi_humas' ||
      jabatan == 'seksi_humas_rt' ||
      jabatan == 'sosial' ||
      jabatan == 'operasional') {
    return false;
  }
  if (jabatan != null &&
      (jabatan == 'ketua' ||
          jabatan == 'bendahara' ||
          jabatan == 'wakil_ketua')) {
    return true;
  }

  final role = authState?.valueOrNull?['role'] as AppRole?;
  return role == AppRole.bendahara || role == AppRole.pengurus;
}

/// Check if user can access KAS report (Laporan KAS).
///
/// View: semua kecuali jabatan keamanan/kebersihan (super_admin selalu boleh).
/// Export: jabatan ketua/wakil_ketua atau role bendahara.
bool _canAccessKasReport(WidgetRef ref) {
  final authState = ref.read(authRepositoryProvider);
  final user = authState?.valueOrNull;
  final jabatan = (user?['jabatan'] ?? '').toString().toLowerCase().trim();
  final systemRole = user?['system_role'] as String?;
  final blocked = jabatan == 'keamanan' || jabatan == 'kebersihan';
  return systemRole == 'super_admin' || (user != null && !blocked);
}

/// Main KAS (Cash) screen with transaction list — connected to real backend.
class KasScreen extends ConsumerStatefulWidget {
  const KasScreen({super.key});

  @override
  ConsumerState<KasScreen> createState() => _KasScreenState();
}

class _KasScreenState extends ConsumerState<KasScreen> {
  late final TextEditingController _searchController;
  bool _filtersExpanded = false;

  static const _monthNames = [
    'Januari',
    'Februari',
    'Maret',
    'April',
    'Mei',
    'Juni',
    'Juli',
    'Agustus',
    'September',
    'Oktober',
    'November',
    'Desember',
  ];

  DateTime _activeDate = DateTime.now();
  int _selectedYear = DateTime.now().year;
  bool _isYearFilterActive = false;

  // Filter states
  String _filterArus = 'all'; // 'all', 'masuk', 'keluar'
  String _filterMetode = 'all'; // 'all', 'CASH', 'TRANSFER'

  // Data state
  bool _loading = true;
  String? _error;
  List<KasTransaction> _allTransactions = [];
  List<KasTransaction> _filteredTransactions = [];
  BackendBalance? _balance;
  Timer? _debounce;

  @override
  void initState() {
    super.initState();
    _searchController = TextEditingController();
    _loadData();
  }

  @override
  void dispose() {
    _searchController.dispose();
    _debounce?.cancel();
    super.dispose();
  }

  String _formatMonthYear(DateTime dt) {
    return '${_monthNames[dt.month - 1]} ${dt.year}';
  }

  void _prevMonth() {
    setState(() {
      _activeDate = DateTime(_activeDate.year, _activeDate.month - 1, 1);
    });
    _loadData();
  }

  void _nextMonth() {
    setState(() {
      _activeDate = DateTime(_activeDate.year, _activeDate.month + 1, 1);
    });
    _loadData();
  }

  void _prevYear() {
    setState(() {
      _selectedYear--;
    });
    _loadData();
  }

  void _nextYear() {
    setState(() {
      _selectedYear++;
    });
    _loadData();
  }

  List<DropdownMenuItem<String>> _buildPeriodDropdownItems() {
    final items = <String, String>{};
    final now = DateTime.now();
    // Show 24 months from -6 months to +17 months
    for (int i = -6; i < 18; i++) {
      final d = DateTime(now.year, now.month + i, 1);
      final key = '${_monthNames[d.month - 1]} ${d.year}';
      items[key] = key;
    }
    return items.entries.map((e) {
      return DropdownMenuItem<String>(
        value: e.value,
        child: Text(
          e.value,
          style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 12),
        ),
      );
    }).toList();
  }

  List<DropdownMenuItem<String>> _buildYearDropdownItems() {
    final now = DateTime.now();
    final items = List.generate(15, (i) => now.year - 7 + i);
    return items.map((y) {
      return DropdownMenuItem<String>(
        value: y.toString(),
        child: Text(
          y.toString(),
          style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 12),
        ),
      );
    }).toList();
  }

  Future<void> _pickMonth() async {
    final months = [
      'Semua Bulan',
      'Januari',
      'Februari',
      'Maret',
      'April',
      'Mei',
      'Juni',
      'Juli',
      'Agustus',
      'September',
      'Oktober',
      'November',
      'Desember',
    ];
    final currentYear = DateTime.now().year;
    int selYear = _activeDate.year;
    int selMonth = _activeDate.month;

    return await showModalBottomSheet<void>(
      context: context,
      shape: const RoundedRectangleBorder(
        borderRadius: BorderRadius.vertical(
          top: Radius.circular(AppRadius.base),
        ),
      ),
      builder: (ctx) => StatefulBuilder(
        builder: (_, setModalState) {
          final isDark = Theme.of(ctx).brightness == Brightness.dark;

          return Padding(
            padding: EdgeInsets.fromLTRB(
              AppSpacing.base,
              AppSpacing.base,
              AppSpacing.base,
              MediaQuery.of(ctx).viewInsets.bottom + AppSpacing.base,
            ),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  'Pilih Bulan',
                  style: Theme.of(ctx).textTheme.titleMedium?.copyWith(
                    fontWeight: FontWeight.w600,
                  ),
                ),
                const SizedBox(height: AppSpacing.sm),
                GridView.builder(
                  shrinkWrap: true,
                  physics: const NeverScrollableScrollPhysics(),
                  gridDelegate: const SliverGridDelegateWithFixedCrossAxisCount(
                    crossAxisCount: 4,
                    childAspectRatio: 2.2,
                    crossAxisSpacing: 8,
                    mainAxisSpacing: 8,
                  ),
                  itemCount: months.length,
                  itemBuilder: (_, i) {
                    final isAll = i == 0;
                    final isSelected = isAll
                        ? _isYearFilterActive
                        : (i == selMonth && !_isYearFilterActive);
                    return InkWell(
                      onTap: () {
                        setState(() {
                          if (isAll) {
                            _isYearFilterActive = true;
                          } else {
                            _activeDate = DateTime(selYear, i, 1);
                            _isYearFilterActive = false;
                          }
                        });
                        _loadData();
                        if (ctx.mounted) Navigator.of(ctx).pop();
                      },
                      borderRadius: BorderRadius.circular(AppRadius.base),
                      child: Container(
                        decoration: BoxDecoration(
                          color: isSelected
                              ? AppColors.accent.withValues(alpha: 0.2)
                              : (isDark
                                    ? AppColors.darkSurfaceHover
                                    : AppColors.lightSurfaceHover),
                          borderRadius: BorderRadius.circular(AppRadius.base),
                          border: Border.all(
                            color: isSelected
                                ? AppColors.accent
                                : (isDark
                                      ? AppColors.darkBorder
                                      : AppColors.lightBorder),
                            width: isSelected ? 2 : 1,
                          ),
                        ),
                        alignment: Alignment.center,
                        child: Text(
                          months[i],
                          style: TextStyle(
                            color: isSelected
                                ? AppColors.accent
                                : (isDark
                                      ? AppColors.darkText
                                      : AppColors.lightText),
                            fontWeight: isSelected ? FontWeight.w600 : null,
                          ),
                        ),
                      ),
                    );
                  },
                ),
              ],
            ),
          );
        },
      ),
    );
  }

  Future<void> _pickYear() async {
    final currentYear = DateTime.now().year;
    int selYear = _selectedYear;

    return await showModalBottomSheet<void>(
      context: context,
      shape: const RoundedRectangleBorder(
        borderRadius: BorderRadius.vertical(
          top: Radius.circular(AppRadius.base),
        ),
      ),
      builder: (ctx) => StatefulBuilder(
        builder: (_, setModalState) {
          final isDark = Theme.of(ctx).brightness == Brightness.dark;
          final years = List.generate(15, (i) => currentYear - 7 + i);

          return Padding(
            padding: EdgeInsets.fromLTRB(
              AppSpacing.base,
              AppSpacing.base,
              AppSpacing.base,
              MediaQuery.of(ctx).viewInsets.bottom + AppSpacing.base,
            ),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  'Pilih Tahun',
                  style: Theme.of(ctx).textTheme.titleMedium?.copyWith(
                    fontWeight: FontWeight.w600,
                  ),
                ),
                const SizedBox(height: AppSpacing.md),
                GridView.builder(
                  shrinkWrap: true,
                  physics: const NeverScrollableScrollPhysics(),
                  gridDelegate: const SliverGridDelegateWithFixedCrossAxisCount(
                    crossAxisCount: 4,
                    childAspectRatio: 2.0,
                    crossAxisSpacing: 8,
                    mainAxisSpacing: 8,
                  ),
                  itemCount: years.length,
                  itemBuilder: (_, i) {
                    final year = years[i];
                    final isSelected = year == selYear;
                    return InkWell(
                      onTap: () {
                        setState(() {
                          _selectedYear = year;
                          _isYearFilterActive = true;
                        });
                        _loadData();
                        if (ctx.mounted) Navigator.of(ctx).pop();
                      },
                      borderRadius: BorderRadius.circular(AppRadius.base),
                      child: Container(
                        decoration: BoxDecoration(
                          color: isSelected
                              ? (isDark
                                    ? AppColors.darkAccentSoft
                                    : AppColors.lightAccentSoft)
                              : (isDark
                                    ? AppColors.darkSurfaceHover
                                    : AppColors.lightSurfaceHover),
                          borderRadius: BorderRadius.circular(AppRadius.base),
                          border: Border.all(
                            color: isSelected
                                ? AppColors.accent
                                : (isDark
                                      ? AppColors.darkBorder
                                      : AppColors.lightBorder),
                            width: isSelected ? 2 : 1,
                          ),
                        ),
                        alignment: Alignment.center,
                        child: Text(
                          year.toString(),
                          style: TextStyle(
                            color: isSelected
                                ? AppColors.accent
                                : (isDark
                                      ? AppColors.darkText
                                      : AppColors.lightText),
                            fontWeight: isSelected ? FontWeight.w600 : null,
                          ),
                        ),
                      ),
                    );
                  },
                ),
              ],
            ),
          );
        },
      ),
    );
  }

  Future<void> _loadData() async {
    if (!mounted) return;
    setState(() {
      _loading = true;
      _error = null;
    });

    final repository = ref.read(kasRepositoryProvider);
    final String? periodParam;
    final String? startDateParam;
    final String? endDateParam;

    if (_isYearFilterActive) {
      periodParam = null;
      startDateParam = '${_selectedYear}-01-01';
      endDateParam = '${_selectedYear}-12-31';
    } else {
      periodParam =
          '${_activeDate.year}-${_activeDate.month.toString().padLeft(2, '0')}';
      startDateParam = null;
      endDateParam = null;
    }

    try {
      final futureTransactions = repository.fetchAllTransactions(
        period: periodParam,
        startDate: startDateParam,
        endDate: endDateParam,
      );
      final futureBalance = repository.fetchBalance(
        period: periodParam,
        startDate: startDateParam,
        endDate: endDateParam,
      );

      final results = await Future.wait([futureTransactions, futureBalance]);

      if (!mounted) return;

      _allTransactions = results[0] as List<KasTransaction>;
      _balance = results[1] as BackendBalance;

      setState(() {
        _loading = false;
        _applyFilters(_allTransactions);
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _error = repository.mapDioError(e).message;
      });
    }
  }

  /// Refresh KAS data without showing the initial full-page loading indicator.
  ///
  /// Used by pull-to-refresh (RefreshIndicator) so the existing content
  /// remains visible while new data is fetched.  Errors are set into
  /// [_error] which the build method renders as a recoverable error card.
  Future<void> _refreshData() async {
    if (!mounted) return;

    final repository = ref.read(kasRepositoryProvider);
    final String? periodParam;
    final String? startDateParam;
    final String? endDateParam;

    if (_isYearFilterActive) {
      periodParam = null;
      startDateParam = '${_selectedYear}-01-01';
      endDateParam = '${_selectedYear}-12-31';
    } else {
      periodParam =
          '${_activeDate.year}-${_activeDate.month.toString().padLeft(2, '0')}';
      startDateParam = null;
      endDateParam = null;
    }

    try {
      final futureTransactions = repository.fetchAllTransactions(
        period: periodParam,
        startDate: startDateParam,
        endDate: endDateParam,
      );
      final futureBalance = repository.fetchBalance(
        period: periodParam,
        startDate: startDateParam,
        endDate: endDateParam,
      );

      final results = await Future.wait([futureTransactions, futureBalance]);

      if (!mounted) return;

      _allTransactions = results[0] as List<KasTransaction>;
      _balance = results[1] as BackendBalance;

      setState(() {
        _error = null;
        _applyFilters(_allTransactions);
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = repository.mapDioError(e).message;
      });
    }
  }

  void _clearSearch() {
    _searchController.clear();
    _refreshFiltered();
  }

  void _onSearchChanged(String query) {
    _debounce?.cancel();
    _debounce = Timer(const Duration(milliseconds: 300), () {
      if (mounted) _refreshFiltered();
    });
  }

  void _refreshFiltered() {
    setState(() {
      _applyFilters(_allTransactions);
    });
  }

  void _applyFilters(List<KasTransaction> all) {
    final query = _searchController.text.trim().toLowerCase();
    _filteredTransactions = all.where((tx) {
      if (query.isNotEmpty &&
          !tx.keterangan.toLowerCase().contains(query) &&
          !tx.kategori.label.toLowerCase().contains(query) &&
          !(tx.expenseCategory ?? '').toLowerCase().contains(query) &&
          !(tx.referensi ?? '').toLowerCase().contains(query) &&
          !(tx.citizenName ?? '').toLowerCase().contains(query) &&
          !(tx.officerName ?? '').toLowerCase().contains(query) &&
          !(tx.houseNumber ?? '').toLowerCase().contains(query) &&
          !(tx.dueName ?? '').toLowerCase().contains(query)) {
        return false;
      }
      if (_filterArus == 'masuk' && tx.jenis != KasJenis.masuk) {
        return false;
      }
      if (_filterArus == 'keluar' && tx.jenis != KasJenis.keluar) {
        return false;
      }
      if (_filterMetode != 'all') {
        final m = (tx.paymentMethod ?? '').trim().toUpperCase();
        if (_filterMetode == 'CASH' && m != 'CASH' && m != 'TUNAI') {
          return false;
        }
        if (_filterMetode == 'TRANSFER' &&
            m != 'TRANSFER' &&
            m != 'BANK' &&
            m != 'BANK_TRANSFER' &&
            m != 'QRIS') {
          return false;
        }
      }
      return true;
    }).toList();
  }

  void _showSummaryChipDetail({
    required BuildContext context,
    required String label,
    required String value,
    required Color color,
    IconData? icon,
    String? subtitle,
  }) {
    showModalBottomSheet<void>(
      context: context,
      shape: const RoundedRectangleBorder(
        borderRadius: BorderRadius.vertical(top: Radius.circular(AppRadius.lg)),
      ),
      builder: (ctx) {
        final isDark = Theme.of(ctx).brightness == Brightness.dark;
        return SafeArea(
          child: Padding(
            padding: const EdgeInsets.all(AppSpacing.base),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Center(
                  child: Container(
                    width: 36,
                    height: 4,
                    decoration: BoxDecoration(
                      color: isDark ? AppColors.darkBorder : AppColors.lightBorder,
                      borderRadius: BorderRadius.circular(2),
                    ),
                  ),
                ),
                const SizedBox(height: AppSpacing.base),
                Row(
                  children: [
                    if (icon != null) ...[
                      Container(
                        padding: const EdgeInsets.all(8),
                        decoration: BoxDecoration(
                          color: color.withValues(alpha: isDark ? 0.2 : 0.1),
                          borderRadius: BorderRadius.circular(AppRadius.sm),
                        ),
                        child: Icon(icon, size: 20, color: color),
                      ),
                      const SizedBox(width: AppSpacing.sm),
                    ],
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            label,
                            style: Theme.of(ctx).textTheme.bodySmall?.copyWith(
                              color: isDark
                                  ? AppColors.darkTextMuted
                                  : AppColors.lightTextMuted,
                              fontWeight: FontWeight.w600,
                            ),
                          ),
                          const SizedBox(height: 2),
                          SelectableText(
                            value,
                            style: Theme.of(ctx).textTheme.headlineSmall?.copyWith(
                              color: color,
                              fontWeight: FontWeight.w700,
                            ),
                          ),
                        ],
                      ),
                    ),
                  ],
                ),
                if (subtitle != null) ...[
                  const SizedBox(height: AppSpacing.sm),
                  Text(
                    subtitle,
                    style: Theme.of(ctx).textTheme.bodyMedium?.copyWith(
                      color: isDark
                          ? AppColors.darkTextMuted
                          : AppColors.lightTextMuted,
                    ),
                  ),
                ],
                const SizedBox(height: AppSpacing.base),
                AppButton.danger(
                  text: 'Tutup',
                  fullWidth: true,
                  onPressed: () => Navigator.pop(ctx),
                ),
              ],
            ),
          ),
        );
      },
    );
  }

  Future<void> _showEditOpeningBalanceDialog(int currentOpening) async {
    final periodKey =
        '${_activeDate.year}-${_activeDate.month.toString().padLeft(2, '0')}';
    final nominalCtrl = TextEditingController(
      text: currentOpening > 0 ? currentOpening.toString() : '0',
    );
    final reasonCtrl = TextEditingController();
    bool saving = false;
    String? error;
    final snapshot = FormSnapshot({
      'nominal': nominalCtrl.text,
      'reason': '',
    });
    bool isDirty() => snapshot.isDirty({
      'nominal': nominalCtrl.text,
      'reason': reasonCtrl.text,
    });

    await showDialog<void>(
      context: context,
      builder: (dialogCtx) {
        return StatefulBuilder(
          builder: (statefulCtx, setDialogState) {
            return GuardedFormModalScope(
              isDirty: isDirty,
              isSaving: () => saving,
              child: AlertDialog(
                title: Text('Ubah Saldo Awal (${_formatMonthYear(_activeDate)})'),
              content: SingleChildScrollView(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Container(
                      padding: const EdgeInsets.all(AppSpacing.sm),
                      decoration: BoxDecoration(
                        color: AppColors.infoBlue.withValues(alpha: 0.12),
                        borderRadius: BorderRadius.circular(AppRadius.sm),
                        border: Border.all(
                          color: AppColors.infoBlue.withValues(alpha: 0.3),
                        ),
                      ),
                      child: Text(
                        'Mengubah saldo awal memengaruhi saldo akhir dan riwayat neraca periode ini.',
                        style: Theme.of(
                          context,
                        ).textTheme.bodySmall?.copyWith(color: AppColors.infoBlue),
                      ),
                    ),
                    const SizedBox(height: AppSpacing.md),
                    if (error != null) ...[
                      Text(
                        error!,
                        style: const TextStyle(
                          color: AppColors.danger,
                          fontSize: 12,
                        ),
                      ),
                      const SizedBox(height: AppSpacing.sm),
                    ],
                    AppTextField(
                      controller: nominalCtrl,
                      label: 'Saldo Awal (Rp)',
                      keyboardType: TextInputType.number,
                    ),
                    const SizedBox(height: AppSpacing.md),
                    AppTextField(
                      controller: reasonCtrl,
                      label: 'Alasan Penyesuaian (opsional)',
                      hintText: 'Misal: Penyesuaian kas fisik',
                    ),
                  ],
                ),
              ),
              actions: [
                ElevatedButton(
                  style: ElevatedButton.styleFrom(
                    backgroundColor: AppColors.danger,
                    foregroundColor: Colors.white,
                    elevation: 0,
                  ),
                  onPressed: saving
                      ? null
                      : () => FormNavigationGuard.requestModalClose(
                          dialogCtx,
                          isDirty: isDirty(),
                          isSaving: saving,
                        ),
                  child: const Text('Batal'),
                ),
                ElevatedButton(
                  style: ElevatedButton.styleFrom(
                    backgroundColor: AppColors.success,
                    foregroundColor: Colors.white,
                  ),
                  onPressed: saving
                      ? null
                      : () async {
                          final val =
                              int.tryParse(nominalCtrl.text.trim()) ?? 0;
                          setDialogState(() {
                            saving = true;
                            error = null;
                          });
                          try {
                            final repo = ref.read(kasRepositoryProvider);
                            await repo.updateOpeningBalance(
                              period: periodKey,
                              openingBalance: val.toString(),
                              reason: reasonCtrl.text.trim().isNotEmpty
                                  ? reasonCtrl.text.trim()
                                  : null,
                            );
                            if (dialogCtx.mounted) {
                              Navigator.pop(dialogCtx);
                            }
                            if (mounted) {
                              ScaffoldMessenger.of(context).showSnackBar(
                                const SnackBar(
                                  content: Text(
                                    'Saldo awal berhasil diperbarui.',
                                  ),
                                  backgroundColor: AppColors.success,
                                ),
                              );
                              _loadData();
                            }
                          } catch (e) {
                            setDialogState(() {
                              saving = false;
                              error = 'Gagal menyimpan saldo awal: $e';
                            });
                          }
                        },
                  child: saving
                      ? const SizedBox(
                          width: 16,
                          height: 16,
                          child: CircularProgressIndicator(strokeWidth: 2),
                        )
                      : const Text('Simpan'),
                ),
              ],
            ),
            );
          },
        );
      },
    );
  }

  void _showAddTransactionDialog(BuildContext context) {
    showModalBottomSheet<void>(
      context: context,
      shape: const RoundedRectangleBorder(
        borderRadius: BorderRadius.vertical(top: Radius.circular(AppRadius.lg)),
      ),
      builder: (bottomSheetContext) {
        return SafeArea(
          child: Padding(
            padding: const EdgeInsets.symmetric(vertical: AppSpacing.md),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                ListTile(
                  leading: Container(
                    padding: const EdgeInsets.all(8),
                    decoration: BoxDecoration(
                      color: AppColors.success.withValues(alpha: 0.15),
                      borderRadius: BorderRadius.circular(AppRadius.sm),
                    ),
                    child: const Icon(
                      Icons.arrow_downward,
                      color: AppColors.success,
                    ),
                  ),
                  title: const Text('Catat Kas Masuk'),
                  subtitle: const Text(
                    'Catat pemasukan kas baru di luar iuran warga',
                  ),
                  onTap: () {
                    Navigator.pop(bottomSheetContext);
                    context.push('/home/kas/masuk').then((_) => _loadData());
                  },
                ),
                ListTile(
                  leading: Container(
                    padding: const EdgeInsets.all(8),
                    decoration: BoxDecoration(
                      color: AppColors.danger.withValues(alpha: 0.15),
                      borderRadius: BorderRadius.circular(AppRadius.sm),
                    ),
                    child: const Icon(
                      Icons.arrow_upward,
                      color: AppColors.danger,
                    ),
                  ),
                  title: const Text('Catat Kas Keluar'),
                  subtitle: const Text(
                    'Catat pengeluaran kas atau biaya operasional',
                  ),
                  onTap: () {
                    Navigator.pop(bottomSheetContext);
                    context.push('/home/kas/keluar').then((_) => _loadData());
                  },
                ),
              ],
            ),
          ),
        );
      },
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final isDark = theme.brightness == Brightness.dark;

    if (_loading) {
      return Scaffold(
        appBar: AppBar(
          automaticallyImplyLeading: false,
          centerTitle: false,
          title: const MenuAppBarTitle(title: 'Kas'),
          actions: [
            if (_canAccessKasReport(ref))
              IconButton(
                key: const Key('kas-report-btn'),
                icon: const Icon(Icons.assessment_outlined),
                tooltip: 'Laporan KAS',
                onPressed: () {
                  final String? period;
                  final String? startDate;
                  final String? endDate;
                  if (_isYearFilterActive) {
                    period = null;
                    startDate = '${_selectedYear}-01-01';
                    endDate = '${_selectedYear}-12-31';
                  } else {
                    period =
                        '${_activeDate.year}-${_activeDate.month.toString().padLeft(2, '0')}';
                    startDate = null;
                    endDate = null;
                  }
                  Navigator.of(context).push(
                    MaterialPageRoute<void>(
                      builder: (_) => KasReportScreen(
                        period: period,
                        startDate: startDate,
                        endDate: endDate,
                      ),
                    ),
                  );
                },
              ),
          ],
        ),
        body: const Center(child: CircularProgressIndicator()),
      );
    }

    if (_error != null) {
      return Scaffold(
        appBar: AppBar(
          automaticallyImplyLeading: false,
          centerTitle: false,
          title: const MenuAppBarTitle(title: 'Kas'),
        ),
        body: Center(
          child: SingleChildScrollView(
            padding: const EdgeInsets.all(AppSpacing.lg),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                const Icon(Icons.error_outline, size: 48, color: Colors.red),
                const SizedBox(height: AppSpacing.md),
                Text(
                  'Gagal memuat data',
                  style: theme.textTheme.titleMedium?.copyWith(
                    fontWeight: FontWeight.w600,
                  ),
                ),
                const SizedBox(height: AppSpacing.sm),
                Text(
                  _error!,
                  textAlign: TextAlign.center,
                  style: theme.textTheme.bodyMedium?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                ),
                const SizedBox(height: AppSpacing.lg),
                ElevatedButton.icon(
                  onPressed: _loadData,
                  icon: const Icon(Icons.refresh),
                  label: const Text('Coba Lagi'),
                ),
              ],
            ),
          ),
        ),
      );
    }

    // Calculate summary from real balance
    final openingBalance = RupiahFormatter.parseMoneyString(
      _balance?.openingBalance ?? '0',
    );
    final totalMasuk = RupiahFormatter.parseMoneyString(
      _balance?.totalIncome ?? '0',
    );
    final totalKeluar = RupiahFormatter.parseMoneyString(
      _balance?.totalExpense ?? '0',
    );
    final netMovement = RupiahFormatter.parseMoneyString(
      _balance?.netMovement ?? (_balance?.netBalance ?? '0'),
    );
    final closingBalance = RupiahFormatter.parseMoneyString(
      _balance?.closingBalance ?? (_balance?.netBalance ?? '0'),
    );
    final canWrite = _hasKasWriteAccess(ref);

    return DoubleBackExitScope(
      child: Scaffold(
        appBar: AppBar(
          automaticallyImplyLeading: false,
          centerTitle: false,
          title: const MenuAppBarTitle(title: 'Kas'),
          actions: [
            if (_canAccessKasReport(ref))
              IconButton(
                key: const Key('kas-report-btn'),
                icon: const Icon(Icons.assessment_outlined),
                tooltip: 'Laporan KAS',
                onPressed: () {
                  final String? period;
                  final String? startDate;
                  final String? endDate;
                  if (_isYearFilterActive) {
                    period = null;
                    startDate = '${_selectedYear}-01-01';
                    endDate = '${_selectedYear}-12-31';
                  } else {
                    period =
                        '${_activeDate.year}-${_activeDate.month.toString().padLeft(2, '0')}';
                    startDate = null;
                    endDate = null;
                  }
                  Navigator.of(context).push(
                    MaterialPageRoute<void>(
                      builder: (_) => KasReportScreen(
                        period: period,
                        startDate: startDate,
                        endDate: endDate,
                      ),
                    ),
                  );
                },
              ),
          ],
        ),
        floatingActionButton: canWrite
            ? () {
                final button = Container(
                  key: const Key('kas-add-transaction-btn'),
                  decoration: BoxDecoration(
                    color: AppColors.accentSoftColor(context),
                    borderRadius: BorderRadius.circular(24),
                    border: Border.all(color: AppColors.accent, width: 1),
                    boxShadow: [
                      BoxShadow(
                        color: AppColors.accent.withValues(alpha: 0.15),
                        blurRadius: 8,
                        offset: const Offset(0, 0),
                      ),
                    ],
                  ),
                  child: Material(
                    color: Colors.transparent,
                    clipBehavior: Clip.none,
                    child: InkWell(
                      onTap: () => _showAddTransactionDialog(context),
                      borderRadius: BorderRadius.circular(24),
                      child: const SizedBox(
                        height: 44,
                        child: Padding(
                          padding: EdgeInsets.symmetric(horizontal: 16),
                          child: Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Text(
                                '+',
                                style: TextStyle(
                                  color: AppColors.accent,
                                  fontWeight: FontWeight.w700,
                                  fontSize: 16,
                                ),
                              ),
                              SizedBox(width: 6),
                              Icon(
                                Icons.wallet,
                                size: 18,
                                color: AppColors.accent,
                              ),
                            ],
                          ),
                        ),
                      ),
                    ),
                  ),
                );
                return Tooltip(message: 'Tambah Transaksi', child: button);
              }()
            : null,
        body: RefreshIndicator(
          onRefresh: _refreshData,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const SizedBox(height: AppSpacing.sm),

              // ── FILTER COLLAPSIBLE ──
              InkWell(
                onTap: () {
                  setState(() {
                    _filtersExpanded = !_filtersExpanded;
                  });
                },
                borderRadius: BorderRadius.circular(AppRadius.base),
                child: Column(
                  children: [
                    Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 12,
                        vertical: 10,
                      ),
                      decoration: BoxDecoration(
                        color: isDark
                            ? AppColors.darkSurface
                            : AppColors.lightSurface,
                        borderRadius: BorderRadius.circular(AppRadius.base),
                        border: Border.all(
                          color: isDark
                              ? AppColors.accent.withValues(alpha: 0.35)
                              : AppColors.accent.withValues(alpha: 0.25),
                          width: 1,
                        ),
                        boxShadow: isDark
                            ? [
                                BoxShadow(
                                  color: AppColors.accent.withValues(
                                    alpha: 0.12,
                                  ),
                                  blurRadius: 8,
                                  spreadRadius: 0,
                                ),
                              ]
                            : null,
                      ),
                      child: Row(
                        children: [
                          Icon(
                            Icons.tune,
                            size: 18,
                            color: isDark
                                ? AppColors.darkText
                                : AppColors.lightText,
                          ),
                          const SizedBox(width: 8),
                          Text(
                            'Filter',
                            style: theme.textTheme.bodyMedium?.copyWith(
                              fontWeight: FontWeight.w600,
                            ),
                          ),
                          const Spacer(),
                          AnimatedRotation(
                            turns: _filtersExpanded ? 0 : 0.5,
                            duration: const Duration(milliseconds: 200),
                            child: Icon(
                              Icons.keyboard_arrow_down,
                              size: 20,
                              color: AppColors.accent,
                            ),
                          ),
                        ],
                      ),
                    ),
                    AnimatedSize(
                      duration: const Duration(milliseconds: 200),
                      curve: Curves.easeInOut,
                      alignment: Alignment.topCenter,
                      child: _filtersExpanded
                          ? Column(
                              mainAxisSize: MainAxisSize.min,
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                const SizedBox(height: 12),
                                // Row 1: Periode + Tahun (same style as filters, opens picker)
                                Padding(
                                  padding: const EdgeInsets.symmetric(
                                    horizontal: AppSpacing.base,
                                  ),
                                  child: Row(
                                    children: [
                                      Expanded(
                                        child: InkWell(
                                          onTap: _pickMonth,
                                          borderRadius: BorderRadius.circular(
                                            AppRadius.base,
                                          ),
                                          child: Container(
                                            height: 38,
                                            alignment: Alignment.centerLeft,
                                            padding: const EdgeInsets.symmetric(
                                              horizontal: 10,
                                            ),
                                            decoration: BoxDecoration(
                                              color: isDark
                                                  ? AppColors.darkSurface
                                                  : AppColors.lightSurface,
                                              borderRadius:
                                                  BorderRadius.circular(
                                                    AppRadius.base,
                                                  ),
                                              border: Border.all(
                                                color: isDark
                                                    ? AppColors.accent
                                                          .withValues(
                                                            alpha: 0.35,
                                                          )
                                                    : AppColors.accent
                                                          .withValues(
                                                            alpha: 0.25,
                                                          ),
                                                width: 1,
                                              ),
                                            ),
                                            child: Text(
                                              _isYearFilterActive
                                                  ? 'Semua Bulan'
                                                  : _monthNames[_activeDate
                                                            .month -
                                                        1],
                                              style: theme.textTheme.bodySmall
                                                  ?.copyWith(
                                                    fontWeight: FontWeight.w600,
                                                  ),
                                              maxLines: 1,
                                              overflow: TextOverflow.ellipsis,
                                            ),
                                          ),
                                        ),
                                      ),
                                      const SizedBox(width: AppSpacing.sm),
                                      Expanded(
                                        child: InkWell(
                                          onTap: _pickYear,
                                          borderRadius: BorderRadius.circular(
                                            AppRadius.base,
                                          ),
                                          child: Container(
                                            height: 38,
                                            alignment: Alignment.centerLeft,
                                            padding: const EdgeInsets.symmetric(
                                              horizontal: 10,
                                            ),
                                            decoration: BoxDecoration(
                                              color: isDark
                                                  ? AppColors.darkSurface
                                                  : AppColors.lightSurface,
                                              borderRadius:
                                                  BorderRadius.circular(
                                                    AppRadius.base,
                                                  ),
                                              border: Border.all(
                                                color: isDark
                                                    ? AppColors.accent
                                                          .withValues(
                                                            alpha: 0.35,
                                                          )
                                                    : AppColors.accent
                                                          .withValues(
                                                            alpha: 0.25,
                                                          ),
                                                width: 1,
                                              ),
                                            ),
                                            child: Text(
                                              _selectedYear.toString(),
                                              style: theme.textTheme.bodySmall
                                                  ?.copyWith(
                                                    fontWeight: FontWeight.w600,
                                                  ),
                                              maxLines: 1,
                                              overflow: TextOverflow.ellipsis,
                                            ),
                                          ),
                                        ),
                                      ),
                                    ],
                                  ),
                                ),

                                const SizedBox(height: AppSpacing.xs),

                                // Row 2: Arus Kas + Metode (no change)
                                Padding(
                                  padding: const EdgeInsets.symmetric(
                                    horizontal: AppSpacing.base,
                                  ),
                                  child: Row(
                                    children: [
                                      Expanded(
                                        child: Container(
                                          height: 38,
                                          padding: const EdgeInsets.symmetric(
                                            horizontal: 10,
                                          ),
                                          decoration: BoxDecoration(
                                            color: isDark
                                                ? AppColors.darkSurface
                                                : AppColors.lightSurface,
                                            borderRadius: BorderRadius.circular(
                                              AppRadius.base,
                                            ),
                                            border: Border.all(
                                              color: isDark
                                                  ? AppColors.accent.withValues(
                                                      alpha: 0.35,
                                                    )
                                                  : AppColors.accent.withValues(
                                                      alpha: 0.25,
                                                    ),
                                              width: 1,
                                            ),
                                          ),
                                          child: DropdownButtonHideUnderline(
                                            child: DropdownButton<String>(
                                              value: _filterArus,
                                              isExpanded: true,
                                              style: theme.textTheme.bodySmall
                                                  ?.copyWith(
                                                    fontWeight: FontWeight.w600,
                                                  ),
                                              dropdownColor:
                                                  theme.scaffoldBackgroundColor,
                                              items: const [
                                                DropdownMenuItem(
                                                  value: 'all',
                                                  child: Text('Semua Arus Kas'),
                                                ),
                                                DropdownMenuItem(
                                                  value: 'masuk',
                                                  child: Text(
                                                    'Pemasukan (Masuk)',
                                                  ),
                                                ),
                                                DropdownMenuItem(
                                                  value: 'keluar',
                                                  child: Text(
                                                    'Pengeluaran (Keluar)',
                                                  ),
                                                ),
                                              ],
                                              onChanged: (val) {
                                                if (val != null) {
                                                  setState(
                                                    () => _filterArus = val,
                                                  );
                                                  _refreshFiltered();
                                                }
                                              },
                                            ),
                                          ),
                                        ),
                                      ),
                                      const SizedBox(width: AppSpacing.sm),
                                      Expanded(
                                        child: Container(
                                          height: 38,
                                          padding: const EdgeInsets.symmetric(
                                            horizontal: 10,
                                          ),
                                          decoration: BoxDecoration(
                                            color: isDark
                                                ? AppColors.darkSurface
                                                : AppColors.lightSurface,
                                            borderRadius: BorderRadius.circular(
                                              AppRadius.base,
                                            ),
                                            border: Border.all(
                                              color: isDark
                                                  ? AppColors.accent.withValues(
                                                      alpha: 0.35,
                                                    )
                                                  : AppColors.accent.withValues(
                                                      alpha: 0.25,
                                                    ),
                                              width: 1,
                                            ),
                                          ),
                                          child: DropdownButtonHideUnderline(
                                            child: DropdownButton<String>(
                                              value: _filterMetode,
                                              isExpanded: true,
                                              style: theme.textTheme.bodySmall
                                                  ?.copyWith(
                                                    fontWeight: FontWeight.w600,
                                                  ),
                                              dropdownColor:
                                                  theme.scaffoldBackgroundColor,
                                              items: const [
                                                DropdownMenuItem(
                                                  value: 'all',
                                                  child: Text('Semua Metode'),
                                                ),
                                                DropdownMenuItem(
                                                  value: 'CASH',
                                                  child: Text('Tunai (Cash)'),
                                                ),
                                                DropdownMenuItem(
                                                  value: 'TRANSFER',
                                                  child: Text('Transfer Bank'),
                                                ),
                                              ],
                                              onChanged: (val) {
                                                if (val != null) {
                                                  setState(
                                                    () => _filterMetode = val,
                                                  );
                                                  _refreshFiltered();
                                                }
                                              },
                                            ),
                                          ),
                                        ),
                                      ),
                                    ],
                                  ),
                                ),

                                const SizedBox(height: AppSpacing.xs),

                                // Search
                                Padding(
                                  padding: const EdgeInsets.symmetric(
                                    horizontal: AppSpacing.base,
                                  ),
                                  child: SizedBox(
                                    height: 38,
                                    child: AppTextField(
                                      controller: _searchController,
                                      hintText: 'Cari transaksi...',
                                      isDense: true,
                                      fillColor: isDark
                                          ? AppColors.darkSurface
                                          : AppColors.lightSurface,
                                      textAlignVertical:
                                          TextAlignVertical.center,
                                      contentPadding:
                                          const EdgeInsets.symmetric(
                                            horizontal: 12,
                                            vertical: 0,
                                          ),
                                      prefixIconConstraints:
                                          const BoxConstraints(
                                            minWidth: 36,
                                            minHeight: 38,
                                          ),
                                      suffixIconConstraints:
                                          const BoxConstraints(
                                            minWidth: 36,
                                            minHeight: 38,
                                          ),
                                      prefixIcon: const Icon(
                                        Icons.search,
                                        size: 18,
                                      ),
                                      suffixIcon:
                                          _searchController.text.isNotEmpty
                                          ? IconButton(
                                              padding: EdgeInsets.zero,
                                              icon: const Icon(
                                                Icons.clear,
                                                size: 18,
                                              ),
                                              onPressed: _clearSearch,
                                            )
                                          : null,
                                      onChanged: _onSearchChanged,
                                    ),
                                  ),
                                ),
                              ],
                            )
                          : const SizedBox.shrink(),
                    ),
                  ],
                ),
              ),
              const SizedBox(height: AppSpacing.sm),

              // ── 5 Neraca Summary Cards ──
              Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: AppSpacing.base,
                ),
                child: Column(
                  children: [
                    Row(
                      children: [
                        Expanded(
                          child: SummaryChip(
                            label: 'Saldo Awal',
                            value: RupiahFormatter.format(openingBalance),
                            color: AppColors.infoBlue,
                            icon: Icons.flag_outlined,
                            isEditable: canWrite,
                            onEdit: () =>
                                _showEditOpeningBalanceDialog(openingBalance),
                            onTap: () => _showSummaryChipDetail(
                              context: context,
                              label: 'Saldo Awal',
                              value: RupiahFormatter.format(openingBalance),
                              color: AppColors.infoBlue,
                              icon: Icons.flag_outlined,
                              subtitle: 'Saldo awal pada periode aktif.',
                            ),
                          ),
                        ),
                        const SizedBox(width: AppSpacing.sm),
                        Expanded(
                          child: SummaryChip(
                            label: 'Saldo Akhir',
                            value: RupiahFormatter.format(closingBalance),
                            color: AppColors.accent,
                            icon: Icons.account_balance_wallet_rounded,
                            onTap: () => _showSummaryChipDetail(
                              context: context,
                              label: 'Saldo Akhir',
                              value: RupiahFormatter.format(closingBalance),
                              color: AppColors.accent,
                              icon: Icons.account_balance_wallet_rounded,
                              subtitle: 'Saldo akhir berjalan (Saldo Awal + Total Masuk - Total Keluar).',
                            ),
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: AppSpacing.xs),
                    Row(
                      children: [
                        Expanded(
                          child: SummaryChip(
                            label: 'Total Masuk',
                            value: '+${RupiahFormatter.format(totalMasuk)}',
                            color: AppColors.success,
                            icon: Icons.arrow_downward,
                            onTap: () => _showSummaryChipDetail(
                              context: context,
                              label: 'Total Masuk',
                              value: '+${RupiahFormatter.format(totalMasuk)}',
                              color: AppColors.success,
                              icon: Icons.arrow_downward,
                              subtitle: 'Total seluruh penerimaan kas RT pada periode ini.',
                            ),
                          ),
                        ),
                        const SizedBox(width: AppSpacing.sm),
                        Expanded(
                          child: SummaryChip(
                            label: 'Total Keluar',
                            value: '-${RupiahFormatter.format(totalKeluar)}',
                            color: AppColors.danger,
                            icon: Icons.arrow_upward,
                            onTap: () => _showSummaryChipDetail(
                              context: context,
                              label: 'Total Keluar',
                              value: '-${RupiahFormatter.format(totalKeluar)}',
                              color: AppColors.danger,
                              icon: Icons.arrow_upward,
                              subtitle: 'Total seluruh pengeluaran kas RT pada periode ini.',
                            ),
                          ),
                        ),
                        const SizedBox(width: AppSpacing.sm),
                        Expanded(
                          child: SummaryChip(
                            label: 'Mutasi Bersih',
                            value:
                                '${netMovement >= 0 ? '+' : '-'}${RupiahFormatter.format(netMovement.abs())}',
                            color: AppColors.infoBlue,
                            icon: netMovement >= 0
                                ? Icons.arrow_downward
                                : Icons.arrow_upward,
                            onTap: () => _showSummaryChipDetail(
                              context: context,
                              label: 'Mutasi Bersih',
                              value: '${netMovement >= 0 ? '+' : '-'}${RupiahFormatter.format(netMovement.abs())}',
                              color: AppColors.infoBlue,
                              icon: netMovement >= 0 ? Icons.arrow_downward : Icons.arrow_upward,
                              subtitle: 'Selisih total penerimaan dikurangi total pengeluaran.',
                            ),
                          ),
                        ),
                      ],
                    ),
                  ],
                ),
              ),
              const SizedBox(height: AppSpacing.sm),

              // ── Content (Transaction List directly below Summary Cards, no divider) ──
              Expanded(
                child: _filteredTransactions.isEmpty
                    ? Center(
                        child: SingleChildScrollView(
                          physics: const AlwaysScrollableScrollPhysics(),
                          padding: const EdgeInsets.all(AppSpacing.lg),
                          child: _searchController.text.isNotEmpty
                              ? EmptyState(
                                  icon: Icons.search_off,
                                  title: 'Transaksi Tidak Ditemukan',
                                  description:
                                      'Tidak ada transaksi yang sesuai dengan pencarian.',
                                  actionText: 'Hapus Pencarian',
                                  onAction: _clearSearch,
                                )
                              : const EmptyState(
                                  icon: Icons.receipt_long_outlined,
                                  title: 'Belum Ada Transaksi',
                                  description:
                                      'Transaksi KAS akan muncul di sini.',
                                ),
                        ),
                      )
                    : ListView.separated(
                        physics: const AlwaysScrollableScrollPhysics(),
                        padding: const EdgeInsets.fromLTRB(
                          AppSpacing.base,
                          AppSpacing.xs,
                          AppSpacing.base,
                          AppSpacing.xl,
                        ),
                        itemCount: _filteredTransactions.length,
                        separatorBuilder: (context, index) =>
                            const SizedBox(height: AppSpacing.sm),
                        itemBuilder: (context, index) {
                          final tx = _filteredTransactions[index];
                          return KasTransactionCard(
                            transaction: tx,
                            isDark: isDark,
                            onTap: () =>
                                context.push('/home/kas/detail/${tx.id}'),
                          );
                        },
                      ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

String cleanKasDescription(String desc) {
  if (desc.isEmpty) return '';
  return desc
      .replaceAll(
        RegExp(r'\s*\(Bill:\s*[a-f0-9-]+\)', caseSensitive: false),
        '',
      )
      .replaceAll(RegExp(r'\s*\(Period:\s*[^)]+\)', caseSensitive: false), '')
      .replaceAll(
        RegExp(r'\s*Payment for bill\s*[a-f0-9-]+', caseSensitive: false),
        'Pembayaran Iuran',
      )
      .replaceAll(
        RegExp(r'\s*Voluntary contribution for due\s+', caseSensitive: false),
        'Iuran Sukarela: ',
      )
      .trim();
}

/// Sanitize a reference number from backend/mock data so 'null' or 'unknown'
/// strings are never displayed as valid references.
String? sanitizeKasReference(String? rawRef) {
  if (rawRef == null) return null;
  final trimmed = rawRef.trim();
  if (trimmed.isEmpty) return null;
  final lower = trimmed.toLowerCase();
  if (lower == 'null' ||
      lower == 'unknown' ||
      lower == '-' ||
      lower == 'undefined') {
    return null;
  }
  return trimmed;
}

/// Detect whether an incoming transaction belongs to the IPL due/category.
bool isIplKasTransaction({
  String? dueName,
  String? categoryLabel,
  String? description,
}) {
  final iplPattern = RegExp(r'\bipl\b', caseSensitive: false);
  if (dueName != null && iplPattern.hasMatch(dueName)) return true;
  if (categoryLabel != null && iplPattern.hasMatch(categoryLabel)) return true;
  if (description != null && iplPattern.hasMatch(description)) return true;
  return false;
}

/// Strip house number / warga identity patterns from incoming descriptions.
String stripIncomingHouseIdentity(String text) {
  if (text.isEmpty) return '';
  return text
      .replaceAll(
        RegExp(
          r'\s*[·•—-]\s*Warga(\s*[·•—-]\s*[A-Za-z0-9/._-]+)?',
          caseSensitive: false,
        ),
        '',
      )
      .replaceAll(
        RegExp(r'\bWarga\s*[·•—-]\s*[A-Za-z0-9/._-]+', caseSensitive: false),
        '',
      )
      .replaceAll(RegExp(r'\s*[·•—-]\s*KK\s*\d+', caseSensitive: false), '')
      .trim();
}

/// Compact summary chip for the top summary row.
class SummaryChip extends StatelessWidget {
  final String label;
  final String value;
  final Color color;
  final bool isEditable;
  final VoidCallback? onEdit;
  final VoidCallback? onTap;
  final IconData? icon;

  const SummaryChip({
    super.key,
    required this.label,
    required this.value,
    required this.color,
    this.isEditable = false,
    this.onEdit,
    this.onTap,
    this.icon,
  });

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final isDark = theme.brightness == Brightness.dark;
    return InkWell(
      onTap: onTap ?? (isEditable ? onEdit : null),
      borderRadius: BorderRadius.circular(AppRadius.base),
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
        decoration: BoxDecoration(
          color: color.withValues(alpha: isDark ? 0.08 : 0.05),
          borderRadius: BorderRadius.circular(AppRadius.base),
          border: Border.all(
            color: color.withValues(alpha: isDark ? 0.25 : 0.15),
            width: 1,
          ),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Row(
              children: [
                if (icon != null) ...[
                  Container(
                    padding: const EdgeInsets.all(3),
                    decoration: BoxDecoration(
                      color: color.withValues(alpha: isDark ? 0.2 : 0.1),
                      borderRadius: BorderRadius.circular(AppRadius.xs),
                    ),
                    child: Icon(icon, size: 11, color: color),
                  ),
                  const SizedBox(width: 5),
                ],
                Expanded(
                  child: Text(
                    label,
                    style: TextStyle(
                      fontSize: 10,
                      fontWeight: FontWeight.w600,
                      color: AppColors.textMutedColor(context),
                    ),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
                if (isEditable)
                  InkWell(
                    onTap: onEdit,
                    child: const Padding(
                      padding: EdgeInsets.only(left: 2),
                      child: Icon(Icons.edit, size: 12, color: AppColors.accent),
                    ),
                  ),
              ],
            ),
            const SizedBox(height: 4),
            FittedBox(
              fit: BoxFit.scaleDown,
              alignment: Alignment.centerLeft,
              child: Text(
                value,
                style: TextStyle(
                  color: color,
                  fontWeight: FontWeight.w700,
                  fontSize: 13,
                ),
                maxLines: 1,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Compact small badge used inside KasTransactionCard for category labels.
class _SmallBadge extends StatelessWidget {
  final String label;
  final Color color;
  final bool isDark;

  const _SmallBadge({
    required this.label,
    required this.color,
    required this.isDark,
  });

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
      decoration: BoxDecoration(
        color: color.withValues(alpha: isDark ? 0.25 : 0.12),
        borderRadius: BorderRadius.circular(AppRadius.xs),
      ),
      child: Text(
        label,
        style: TextStyle(
          color: color,
          fontWeight: FontWeight.w600,
          fontSize: 9,
        ),
      ),
    );
  }
}

/// Transaction card for the KAS list.
class KasTransactionCard extends StatelessWidget {
  final KasTransaction transaction;
  final bool isDark;
  final VoidCallback? onTap;
  final VoidCallback? onCopy;

  const KasTransactionCard({
    super.key,
    required this.transaction,
    required this.isDark,
    this.onTap,
    this.onCopy,
  });

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final isIncoming = transaction.jenis == KasJenis.masuk;
    final accentColor = isIncoming ? AppColors.success : AppColors.danger;
    final icon = isIncoming ? Icons.arrow_downward : Icons.arrow_upward;
    final paymentMethod = switch ((transaction.paymentMethod ?? '')
        .trim()
        .toUpperCase()) {
      'CASH' || 'TUNAI' => (
        label: 'Tunai',
        icon: Icons.payments_outlined,
        color: AppColors.infoBlue,
      ),
      'TRANSFER' || 'BANK' || 'BANK_TRANSFER' || 'QRIS' => (
        label: 'Transfer',
        icon: Icons.account_balance_outlined,
        color: AppColors.accent,
      ),
      _ => (
        label: 'Metode pembayaran tidak diketahui',
        icon: Icons.help_outline,
        color: theme.colorScheme.onSurfaceVariant,
      ),
    };
    final rawNominal = RupiahFormatter.formatMoneyString(transaction.nominal);
    final nominalDisplay = isIncoming ? '+$rawNominal' : '-$rawNominal';

    final isIuranIncome =
        isIncoming &&
        ((transaction.dueName != null &&
                transaction.dueName!.trim().isNotEmpty) ||
            transaction.kategori == KasCategory.iuranWarga ||
            transaction.kategori == KasCategory.iuranPaksa);
    final showIplBadge =
        isIncoming &&
        isIplKasTransaction(
          dueName: transaction.dueName,
          categoryLabel: transaction.kategori.label,
          description: transaction.keterangan,
        );
    final cleanRef = sanitizeKasReference(transaction.referensi);

    // For sukarela iuran, extract the iuran name to show as badge in row 1
    final dueTrimmed = transaction.dueName?.trim() ?? '';
    final isSukarela =
        isIuranIncome &&
        (dueTrimmed.toLowerCase().contains('sukarela') ||
            transaction.keterangan.toLowerCase().contains('voluntary'));
    String sukarelaName = '';
    if (isSukarela && dueTrimmed.isNotEmpty) {
      // Strip "Iuran Sukarela: " prefix if present
      sukarelaName = dueTrimmed.replaceFirst(
        RegExp(r'^Iuran Sukarela:\s*', caseSensitive: false),
        '',
      );
      if (sukarelaName.isEmpty) sukarelaName = dueTrimmed;
    }

    // ── Text parts for row layout ──
    final refText = cleanRef ?? 'Tanpa Referensi';

    String detailText;
    if (isIuranIncome) {
      if (isSukarela) {
        // Sukarela: badge shows name in row 2, no detail after kategori
        detailText = '';
      } else if (dueTrimmed.isNotEmpty && dueTrimmed.toUpperCase() != 'IPL') {
        // Iuran reguler: just show "Pembayaran Iuran" — no detail after it
        detailText = 'Pembayaran Iuran';
      } else {
        // IPL: just show "Pembayaran Iuran"
        detailText = 'Pembayaran Iuran';
      }
    } else if (isIncoming) {
      final cleaned = stripIncomingHouseIdentity(
        cleanKasDescription(transaction.keterangan),
      );
      detailText = cleaned;
    } else {
      final cleaned = cleanKasDescription(transaction.keterangan);
      detailText = cleaned;
    }

    // ── Full display text for row 2 ──
    // For iuran income (non-sukarela), show due name · reference (with safe fallback).
    // For everything else, prepend kategori label to detailText.
    String row2Text;
    if (isIuranIncome && !isSukarela) {
      // Iuran transaksi: tampilkan nama due dan referensi (dengan fallback aman)
      if (dueTrimmed.isNotEmpty) {
        row2Text = '$dueTrimmed · $refText';
      } else {
        row2Text = refText;
      }
    } else if (detailText == 'Pembayaran Iuran') {
      row2Text = 'Pembayaran Iuran';
    } else {
      final categoryLabel = (transaction.expenseCategory != null &&
              transaction.expenseCategory!.isNotEmpty)
          ? transaction.expenseCategory!
          : transaction.kategori.label;
      row2Text = detailText.isNotEmpty
          ? '$categoryLabel · $detailText'
          : categoryLabel;
    }

    return InkWell(
      onTap: onTap,
      borderRadius: BorderRadius.circular(AppRadius.sm),
      child: AppCard(
        padding: const EdgeInsets.symmetric(
          horizontal: AppSpacing.base,
          vertical: 12,
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            // ── Row 1: Direction Icon + Reference + Nominal (Right) ──
            Row(
              children: [
                Container(
                  padding: const EdgeInsets.all(4),
                  decoration: BoxDecoration(
                    color: accentColor.withValues(alpha: isDark ? 0.20 : 0.12),
                    borderRadius: BorderRadius.circular(4),
                  ),
                  child: Icon(icon, size: 14, color: accentColor),
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    refText,
                    style: theme.textTheme.bodySmall?.copyWith(
                      fontWeight: FontWeight.w500,
                      fontSize: 11,
                    ),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
                if (onCopy != null) ...[
                  const SizedBox(width: 4),
                  Material(
                    color: Colors.transparent,
                    child: InkWell(
                      onTap: onCopy,
                      borderRadius: BorderRadius.circular(4),
                      child: Padding(
                        padding: const EdgeInsets.all(4),
                        child: Icon(
                          Icons.copy_outlined,
                          size: 14,
                          color: AppColors.accent,
                        ),
                      ),
                    ),
                  ),
                ],
                const SizedBox(width: 8),
                Column(
                  crossAxisAlignment: CrossAxisAlignment.end,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(
                      nominalDisplay,
                      style: theme.textTheme.titleSmall?.copyWith(
                        color: accentColor,
                        fontWeight: FontWeight.bold,
                        fontSize: 13,
                      ),
                    ),
                    Text(
                      isIncoming ? 'masuk' : 'keluar',
                      style: theme.textTheme.bodySmall?.copyWith(
                        color: accentColor,
                        fontSize: 10,
                      ),
                    ),
                  ],
                ),
              ],
            ),
            const SizedBox(height: 4),

            // ── Row 2: Payment Icon + Category Badge(s) + Kategori · Keterangan + Date ──
            Row(
              crossAxisAlignment: CrossAxisAlignment.center,
              children: [
                // ── Payment method icon ──
                Container(
                  padding: const EdgeInsets.all(4),
                  decoration: BoxDecoration(
                    color: paymentMethod.color.withValues(
                      alpha: isDark ? 0.20 : 0.12,
                    ),
                    borderRadius: BorderRadius.circular(4),
                  ),
                  child: Tooltip(
                    message: paymentMethod.label,
                    child: Semantics(
                      label: paymentMethod.label,
                      child: Icon(
                        paymentMethod.icon,
                        size: 14,
                        color: paymentMethod.color,
                      ),
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                // ── Badge(s) + Kategori label · Keterangan ──
                Expanded(
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      // IPL badge
                      if (showIplBadge) ...[
                        _SmallBadge(
                          label: 'IPL',
                          color: AppColors.infoBlue,
                          isDark: isDark,
                        ),
                        const SizedBox(width: 4),
                      ],
                      // Sukarela badge
                      if (isSukarela && sukarelaName.isNotEmpty) ...[
                        _SmallBadge(
                          label: sukarelaName,
                          color: AppColors.infoBlue,
                          isDark: isDark,
                        ),
                        const SizedBox(width: 4),
                      ],
                      // Kategori label + Keterangan (or full text for iuran)
                      Expanded(
                        child: Text(
                          row2Text,
                          style: theme.textTheme.bodySmall?.copyWith(
                            color: theme.colorScheme.onSurfaceVariant,
                            fontSize: 11,
                          ),
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                        ),
                      ),
                    ],
                  ),
                ),
                const SizedBox(width: 8),
                // ── Date ──
                Text(
                  formatTanggal(transaction.tanggal),
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                    fontSize: 11,
                  ),
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}
