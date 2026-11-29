import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'package:social_finance/features/fund_location/data/fund_location_repository.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:image_picker/image_picker.dart';

import 'package:social_finance/core/navigators/form_navigation_guard.dart';
import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/theme/app_radius.dart';
import 'package:social_finance/core/theme/app_spacing.dart';
import 'package:social_finance/core/widgets/app_badge.dart';
import 'package:social_finance/core/widgets/app_button.dart';
import 'package:social_finance/core/widgets/app_card.dart';
import 'package:social_finance/core/widgets/app_text_field.dart';
import 'package:social_finance/core/widgets/empty_state.dart';
import 'package:social_finance/core/utils/rupiah_formatter.dart';

import '../../data/iuran_api_models.dart';
import '../../data/iuran_models.dart';
import '../../data/iuran_providers.dart';
import '../../data/iuran_repository.dart';

/// Payment form screen for making iuran payments.
class IuranPaymentScreen extends ConsumerStatefulWidget {
  final String billId;
  final Uint8List? initialProofBytes;
  final String? initialProofFileName;

  const IuranPaymentScreen({
    super.key,
    required this.billId,
    this.initialProofBytes,
    this.initialProofFileName,
  });

  @override
  ConsumerState<IuranPaymentScreen> createState() => _IuranPaymentScreenState();
}

class _IuranPaymentScreenState extends ConsumerState<IuranPaymentScreen> {
  final _formKey = GlobalKey<FormState>();
  final _tanggalCtrl = TextEditingController();
  final _nominalCtrl = TextEditingController();
  final _catatanCtrl = TextEditingController();

  PaymentMethod? _selectedMethod = PaymentMethod.transfer;
  Uint8List? _proofBytes;
  String? _proofFileName;
  bool _saving = false;
  String? _error;
  bool _nominalPrefilled = false;
  List<BackendBill> _multiBills = [];
  List<String> _selectedPeriods = [];
  bool _loadingMultiBills = false;
  int _selectedMonthCount = 1;
  bool _multiBillsLoaded = false;

  late final FormSnapshot _snapshot;
  FormGuardRegistration? _guardReg;

  String get _routePath => '/home/iuran/pembayaran/${widget.billId}';

  static int _parsePeriodSortKey(String period) {
    final parts = period.split('-');
    if (parts.length >= 2) {
      final y = int.tryParse(parts[0]) ?? 0;
      final m = int.tryParse(parts[1]) ?? 0;
      return y * 100 + m;
    }
    return 0;
  }

  static int _comparePeriods(String a, String b) {
    final keyA = _parsePeriodSortKey(a);
    final keyB = _parsePeriodSortKey(b);
    if (keyA != keyB) {
      return keyA.compareTo(keyB);
    }
    return a.compareTo(b);
  }

  int _billPayableAmount(BackendBill b) {
    final amount = moneyToDisplayRupiah(b.amount);
    final paid = moneyToDisplayRupiah(b.paidAmount ?? '0');
    final pending = moneyToDisplayRupiah(b.pendingAmount ?? '0');
    final cap = amount - paid - pending;
    return cap < 0 ? 0 : cap;
  }

  List<BackendBill> _getSelectedBills(List<BackendBill> bills, int count) {
    if (bills.isEmpty || count <= 0) return <BackendBill>[];
    if (_selectedPeriods.isNotEmpty) {
      final periodSet = _selectedPeriods.toSet();
      final matched = bills.where((b) => periodSet.contains(b.period)).toList();
      if (matched.isNotEmpty) {
        return matched.take(12).toList();
      }
    }
    final maxMonths = bills.length > 12 ? 12 : bills.length;
    final clamped = count.clamp(1, maxMonths > 0 ? maxMonths : 1);
    return bills.take(clamped).toList();
  }

  Map<String, Object?> _currentValues() => {
    'tanggal': _tanggalCtrl.text,
    'nominal': _nominalCtrl.text,
    'catatan': _catatanCtrl.text,
    'method': _selectedMethod,
    'proofBytes': _proofBytes,
    'proofFileName': _proofFileName,
    'selectedMonthCount': _selectedMonthCount,
    'selectedPeriods': _selectedPeriods.join(','),
  };

  void _syncPrefillSnapshot(bool wasDirty) {
    if (!wasDirty) {
      _snapshot.reset(_currentValues());
    }
  }

  @override
  void initState() {
    super.initState();
    _proofBytes = widget.initialProofBytes;
    _proofFileName = widget.initialProofFileName;
    _tanggalCtrl.text = DateTime.now().toLocal().toString().split(' ')[0];
    _snapshot = FormSnapshot(_currentValues());
    _guardReg = FormNavigationGuard.register(
      _routePath,
      isDirty: () => _snapshot.isDirty(_currentValues()),
      isSaving: () => _saving,
    );
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final billState = ref.read(billDetailProvider(widget.billId));
    if (billState is AsyncData<IuranBill?> && billState.value != null) {
      final b = billState.value!;
      if (b.isMultiMonthDues && !_multiBillsLoaded && !_loadingMultiBills) {
        _fetchMultiBills(b);
      }
    }
  }

  @override
  void dispose() {
    FormNavigationGuard.unregister(_routePath, registration: _guardReg);
    _tanggalCtrl.dispose();
    _nominalCtrl.dispose();
    _catatanCtrl.dispose();
    super.dispose();
  }

  Future<void> _fetchMultiBills(IuranBill bill) async {
    if (bill.dueId == null || bill.dueId!.isEmpty) return;
    setState(() {
      _loadingMultiBills = true;
      _error = null;
    });
    try {
      final repo = ref.read(iuranRepositoryProvider);
      final occId = bill.householdOccupancyId;
      final allBills = <BackendBill>[];
      int currentPage = 1;
      int totalPages = 1;

      do {
        final res = await repo.apiClient.listBills(
          dueId: bill.dueId,
          householdOccupancyId:
              (occId != null && occId.isNotEmpty) ? occId : null,
          myBills: occId == null || occId.isEmpty,
          page: currentPage,
          pageSize: 100,
        );
        allBills.addAll(res.data);
        totalPages =
            res.pagination.totalPages > 0 ? res.pagination.totalPages : 1;
        currentPage++;
      } while (currentPage <= totalPages);

      // Deduplicate by bill ID
      final seenIds = <String>{};
      final uniqueBills = <BackendBill>[];
      for (final b in allBills) {
        if (seenIds.add(b.id)) {
          uniqueBills.add(b);
        }
      }

      final payable = uniqueBills.where((b) {
        final matchesOcc =
            occId == null || occId.isEmpty || b.householdOccupancyId == occId;
        final isPayableStatus =
            b.status == BillStatus.unpaid || b.status == BillStatus.partial;
        return matchesOcc &&
            isPayableStatus &&
            b.dueIsActive != false &&
            b.isObligatory != false &&
            _billPayableAmount(b) > 0;
      }).toList();

      // Sort strictly chronologically by year and month
      payable.sort((a, b) => _comparePeriods(a.period, b.period));

      if (mounted) {
        final wasDirty = _snapshot.isDirty(_currentValues());
        // Preserve selected periods across refresh if they still exist in payable
        final preservedPeriods = _selectedPeriods
            .where((p) => payable.any((b) => b.period == p))
            .toList();
        final newCount = preservedPeriods.length;

        setState(() {
          _multiBills = payable;
          _selectedPeriods = preservedPeriods;
          _selectedMonthCount = newCount;
          _loadingMultiBills = false;
          _multiBillsLoaded = true;

          final selectedBills = _getSelectedBills(payable, newCount);
          final tot = selectedBills.fold<int>(
            0,
            (sum, b) => sum + _billPayableAmount(b),
          );
          _nominalCtrl.text = RupiahInputFormatter.formatForInput(tot);
        });
        _syncPrefillSnapshot(wasDirty);
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _loadingMultiBills = false;
          _multiBillsLoaded = true;
        });
      }
    }
  }

  Future<void> _pickImage(ImageSource source) async {
    try {
      final picker = ImagePicker();
      final pickedFile = await picker.pickImage(
        source: source,
        maxWidth: 1920,
        maxHeight: 1920,
        imageQuality: 85,
      );
      if (pickedFile != null) {
        final bytes = await pickedFile.readAsBytes();
        if (bytes.lengthInBytes > 5 * 1024 * 1024) {
          if (mounted) {
            ScaffoldMessenger.of(context).showSnackBar(
              const SnackBar(
                content: Text('Ukuran bukti pembayaran maksimal 5 MB'),
                backgroundColor: AppColors.danger,
              ),
            );
          }
          return;
        }
        setState(() {
          _proofBytes = bytes;
          _proofFileName = pickedFile.name;
        });
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('Gagal memilih gambar: $e'),
            backgroundColor: AppColors.warning,
          ),
        );
      }
    }
  }

  void _removeProof() {
    setState(() {
      _proofBytes = null;
      _proofFileName = null;
    });
  }

  Future<void> _save() async {
    if (!_validate()) return;

    setState(() {
      _saving = true;
      _error = null;
    });

    try {
      final billState = ref.read(billDetailProvider(widget.billId));
      final bill = switch (billState) {
        AsyncData(:final value) => value,
        _ => null,
      };

      if (bill != null && !bill.isObligatory) {
        if (mounted) {
          setState(() {
            _error =
                'Tagihan ini tidak wajib dibayar karena sebelum tanggal mulai menempati rumah.';
            _saving = false;
          });
        }
        return;
      }

      final repo = ref.read(iuranRepositoryProvider);

      if (bill != null && bill.isMultiMonthDues) {
        if (_selectedMonthCount == 0) {
          if (mounted) {
            setState(() {
              _error =
                  'Silakan pilih jumlah bulan yang ingin dibayar (minimal 1 bulan).';
              _saving = false;
            });
          }
          return;
        }
        final selectedBills = _getSelectedBills(
          _multiBills,
          _selectedMonthCount,
        );

        if (selectedBills.isEmpty) {
          if (mounted) {
            setState(() {
              _error = 'Tidak ada tagihan yang dapat dibayar.';
              _saving = false;
            });
          }
          return;
        }

        final billIds = selectedBills.map((b) => b.id).toList();
        final allocations = selectedBills
            .map((b) => {
                  'bill_id': b.id,
                  'amount': '${_billPayableAmount(b)}.00',
                })
            .toList();
        final totalAmount = selectedBills.fold<int>(
          0,
          (sum, b) => sum + _billPayableAmount(b),
        );

        BackendPayment payment;
        if (selectedBills.length > 1) {
          final res = await repo.createMultiPeriodPayment(
            billIds: billIds,
            allocations: allocations,
            amount: totalAmount,
            method: _selectedMethod ?? PaymentMethod.transfer,
            notes: _catatanCtrl.text.trim().isEmpty
                ? null
                : _catatanCtrl.text.trim(),
            fileBytes: _proofBytes,
            filename: _proofFileName,
          );
          payment = res.payment;
        } else {
          payment = await repo.createPayment(
            billId: selectedBills[0].id,
            amount: totalAmount,
            method: _selectedMethod ?? PaymentMethod.transfer,
            notes: _catatanCtrl.text.trim().isEmpty
                ? null
                : _catatanCtrl.text.trim(),
            fileBytes: _proofBytes,
            filename: _proofFileName,
          );
        }

        if (mounted) {
          for (final id in billIds) {
            ref.invalidate(billDetailProvider(id));
            ref.invalidate(billPaymentsProvider(id));
          }
          ref.invalidate(billsProvider);
          ref.invalidate(myBillsProvider);
          ref.read(overdueWarningSummaryProvider.notifier).refresh();

          final isPending = payment.status == PaymentStatus.pending;
          final msg = isPending
              ? 'Pembayaran berhasil diajukan dan menunggu verifikasi.'
              : 'Pembayaran berhasil dicatat.';

          ScaffoldMessenger.of(context).showSnackBar(
            SnackBar(
              content: Text(msg),
              backgroundColor: isPending ? AppColors.infoBlue : AppColors.success,
              behavior: SnackBarBehavior.floating,
              shape: RoundedRectangleBorder(
                borderRadius: BorderRadius.circular(AppRadius.base),
              ),
            ),
          );
          if (Navigator.canPop(context)) {
            // Multi-bill payment successful — exit via official guard path.
            FormNavigationGuard.exitAfterSave(
              context,
              routePath: _routePath,
              fallbackRoute: '/home/iuran',
            );
          }
        }
        return;
      }

      final isRegularDues = bill != null && bill.isRegularDues;
      final isFullPayment = bill != null && bill.isFullPayment;
      final isAmountLocked = isRegularDues && isFullPayment;
      final amount = isAmountLocked
          ? (bill.paymentCapacity > 0 ? bill.paymentCapacity : bill.nominal)
          : parseRupiahInput(_nominalCtrl.text);
      if (amount == null || amount <= 0) {
        if (mounted) {
          setState(
            () => _error = 'Nominal pembayaran harus berupa angka yang valid.',
          );
        }
        return;
      }

      await repo.createPayment(
        billId: widget.billId,
        amount: amount,
        method: _selectedMethod ?? PaymentMethod.transfer,
        notes: _catatanCtrl.text.trim().isEmpty
            ? null
            : _catatanCtrl.text.trim(),
        fileBytes: _proofBytes,
        filename: _proofFileName,
      );

      // Invalidate cached providers so list/detail screens fetch fresh data
      if (mounted) {
        ref.invalidate(billDetailProvider(widget.billId));
        ref.invalidate(billPaymentsProvider(widget.billId));
        ref.invalidate(billsProvider);
        ref.invalidate(myBillsProvider);
        ref.read(overdueWarningSummaryProvider.notifier).refresh();
      }

      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: const Text('Pembayaran berhasil dicatat.'),
            backgroundColor: AppColors.success,
            behavior: SnackBarBehavior.floating,
            shape: RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(AppRadius.base),
            ),
          ),
        );
        // Single-bill payment successful — exit via official guard path.
        FormNavigationGuard.exitAfterSave(
          context,
          routePath: _routePath,
          fallbackRoute: '/home/iuran',
        );
      }
    } catch (e) {
      if (mounted) {
        final repo = ref.read(iuranRepositoryProvider);
        final mapped = repo.mapDioError(e);
        setState(() {
          _error = mapped.message;
          _saving = false;
        });
      }
    }
  }

  bool _validate() {
    final billState = ref.read(billDetailProvider(widget.billId));
    final bill = switch (billState) {
      AsyncData(:final value) => value,
      _ => null,
    };
    if (bill != null && bill.isMultiMonthDues) {
      if (_multiBillsLoaded && _multiBills.isEmpty) {
        setState(
          () => _error =
              'Semua tagihan untuk iuran ini telah lunas atau tidak ada tagihan tertunggak.',
        );
        return false;
      }
      if (_selectedMonthCount == 0) {
        setState(
          () => _error =
              'Silakan pilih jumlah bulan yang ingin dibayar (minimal 1 bulan).',
        );
        return false;
      }
    }

    if (!_formKey.currentState!.validate()) return false;

    final amount = parseRupiahInput(_nominalCtrl.text);
    if (amount != null) {
      final state = ref.read(billDetailProvider(widget.billId));
      if (state is AsyncData<IuranBill?> && state.value != null) {
        final bill = state.value!;
        if (!bill.isObligatory) {
          if (mounted) {
            setState(
              () => _error =
                  'Tagihan ini tidak wajib dibayar karena sebelum tanggal mulai menempati rumah.',
            );
          }
          return false;
        }
        if (bill.isMultiMonthDues) {
          final selBills = _getSelectedBills(
            _multiBills,
            _selectedMonthCount,
          );
          final expectedAmount = selBills.fold<int>(
            0,
            (sum, b) => sum + _billPayableAmount(b),
          );
          if (amount != expectedAmount) {
            if (mounted) {
              setState(
                () => _error =
                    'Nominal harus sesuai dengan total tagihan yang dipilih (${formatRupiah(expectedAmount)}).',
              );
            }
            return false;
          }
        } else if (bill.isRegularDues) {
          final capacity = bill.paymentCapacity;
          if (amount > capacity && capacity > 0) {
            if (mounted) {
              setState(() => _error = 'Nominal melebihi sisa tagihan.');
            }
            return false;
          }
          if (bill.isFullPayment && amount != capacity && capacity > 0) {
            if (mounted) {
              setState(
                () => _error =
                    'Iuran ini mewajibkan pembayaran lunas penuh (${formatRupiah(capacity)}).',
              );
            }
            return false;
          }
        }
      }
    }

    if (_proofBytes == null || _proofBytes!.isEmpty) {
      setState(
        () => _error =
            'Bukti pembayaran wajib dilampirkan. Silakan unggah foto bukti pembayaran sebelum melanjutkan.',
      );
      return false;
    }

    return true;
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final isDark = theme.brightness == Brightness.dark;

    // Listen to bill detail once to pre-fill nominal with remaining balance if empty
    ref.listen<AsyncValue<IuranBill?>>(billDetailProvider(widget.billId), (
      prev,
      next,
    ) {
      if (!_nominalPrefilled &&
          next is AsyncData<IuranBill?> &&
          next.value != null) {
        final b = next.value!;
        if (b.isRegularDues &&
            _nominalCtrl.text.isEmpty &&
            b.paymentCapacity > 0) {
          final wasDirty = _snapshot.isDirty(_currentValues());
          _nominalPrefilled = true;
          _nominalCtrl.text = RupiahInputFormatter.formatForInput(
            b.paymentCapacity,
          );
          _syncPrefillSnapshot(wasDirty);
        }
      }
      if (next is AsyncData<IuranBill?> && next.value != null) {
        final b = next.value!;
        if (b.isMultiMonthDues && !_multiBillsLoaded && !_loadingMultiBills) {
          _fetchMultiBills(b);
        }
      }
    });

    // Watch bill detail from API
    final billState = ref.watch(billDetailProvider(widget.billId));
    final currentBill = switch (billState) {
      AsyncData(:final value) => value,
      _ => null,
    };
    final isMultiMonth = currentBill != null && currentBill.isMultiMonthDues;
    final isRegularDues = currentBill != null && currentBill.isRegularDues;
    final isFullPayment = currentBill != null && currentBill.isFullPayment;
    final isAmountLocked = isMultiMonth || (isRegularDues && isFullPayment);

    if (currentBill != null) {
      if (isMultiMonth) {
        final selBills = _getSelectedBills(
          _multiBills,
          _selectedMonthCount,
        );
        final targetAmount = selBills.isNotEmpty
            ? selBills.fold<int>(
                0,
                (sum, b) => sum + _billPayableAmount(b),
              )
            : 0;
        final formatted = RupiahInputFormatter.formatForInput(targetAmount);
        if (_nominalCtrl.text != formatted) {
          _nominalPrefilled = true;
          _nominalCtrl.text = formatted;
        }
      } else if (isAmountLocked) {
        final targetAmount = currentBill.paymentCapacity > 0
            ? currentBill.paymentCapacity
            : currentBill.nominal;
        final formattedFull = RupiahInputFormatter.formatForInput(targetAmount);
        if (_nominalCtrl.text != formattedFull) {
          final wasDirty = _snapshot.isDirty(_currentValues());
          _nominalPrefilled = true;
          _nominalCtrl.text = formattedFull;
          _syncPrefillSnapshot(wasDirty);
        }
      } else if (!_nominalPrefilled &&
          _nominalCtrl.text.isEmpty &&
          isRegularDues &&
          currentBill.paymentCapacity > 0) {
        final wasDirty = _snapshot.isDirty(_currentValues());
        _nominalPrefilled = true;
        _nominalCtrl.text = RupiahInputFormatter.formatForInput(
          currentBill.paymentCapacity,
        );
        _syncPrefillSnapshot(wasDirty);
      }
    }

    return PopScope(
      canPop: false,
      onPopInvokedWithResult: (didPop, result) async {
        if (didPop) return;
        await FormNavigationGuard.requestFormCancel(
          context,
          routePath: _routePath,
          fallbackRoute: '/home/iuran',
        );
      },
      child: Scaffold(
        appBar: AppBar(title: const Text('Pembayaran Iuran')),
        bottomNavigationBar: SafeArea(
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
            child: Row(
              children: [
                Expanded(child: _buildBatalButton()),
                const SizedBox(width: AppSpacing.md),
                Expanded(
                  child: _buildBayarButton(
                    currentBill,
                    isMultiMonth,
                    isRegularDues,
                  ),
                ),
              ],
            ),
          ),
        ),
        body: Form(
          key: _formKey,
          child: ListView(
            cacheExtent: 1000,
            padding: const EdgeInsets.symmetric(
              horizontal: AppSpacing.base,
              vertical: AppSpacing.sm,
            ),
            children: [
              // ── Error message ──
              if (_error != null)
                Container(
                  padding: const EdgeInsets.all(AppSpacing.md),
                  decoration: BoxDecoration(
                    color: AppColors.danger.withValues(
                      alpha: isDark ? 0.2 : 0.1,
                    ),
                    borderRadius: BorderRadius.circular(AppRadius.base),
                    border: Border.all(
                      color: AppColors.danger.withValues(
                        alpha: isDark ? 0.4 : 0.2,
                      ),
                    ),
                  ),
                  child: Text(
                    _error!,
                    style: theme.textTheme.bodyMedium?.copyWith(
                      color: AppColors.danger,
                    ),
                  ),
                ),
              if (_error != null) const SizedBox(height: AppSpacing.sm),

              // ── Non-obligatory warning banner ──
              if (currentBill != null && !currentBill.isObligatory) ...[
                Container(
                  padding: const EdgeInsets.all(AppSpacing.md),
                  decoration: BoxDecoration(
                    color: AppColors.danger.withValues(
                      alpha: isDark ? 0.2 : 0.1,
                    ),
                    borderRadius: BorderRadius.circular(AppRadius.base),
                    border: Border.all(
                      color: AppColors.danger.withValues(
                        alpha: isDark ? 0.4 : 0.2,
                      ),
                    ),
                  ),
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      const Icon(
                        Icons.warning_amber_rounded,
                        color: AppColors.danger,
                        size: 20,
                      ),
                      const SizedBox(width: AppSpacing.sm),
                      Expanded(
                        child: Text(
                          'Tagihan ini sebelum tanggal mulai menempati rumah (tidak wajib dibayar & bukan tunggakan). Pembayaran tidak dapat diproses.',
                          style: theme.textTheme.bodyMedium?.copyWith(
                            color: AppColors.danger,
                            fontWeight: FontWeight.w500,
                          ),
                        ),
                      ),
                    ],
                  ),
                ),
                const SizedBox(height: AppSpacing.sm),
              ],

              // ── Jenis Pembayaran: Reguler / Sukarela / Multi-Bulan ──
              if (currentBill != null) ...[
                Row(
                  mainAxisAlignment: MainAxisAlignment.spaceBetween,
                  children: [
                    Text(
                      'Jenis Pembayaran',
                      style: theme.textTheme.titleMedium?.copyWith(
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                    AppBadge(
                      label: currentBill.isMultiMonthDues
                          ? 'MULTI-BULAN'
                          : (currentBill.isVoluntaryDues
                                ? 'SUKARELA'
                                : 'REGULER'),
                      backgroundColor: currentBill.isMultiMonthDues
                          ? AppColors.accent.withValues(alpha: 0.15)
                          : (currentBill.isVoluntaryDues
                                ? AppColors.infoBlue.withValues(alpha: 0.15)
                                : AppColors.lightSuccessSoft),
                      textColor: currentBill.isMultiMonthDues
                          ? AppColors.accent
                          : (currentBill.isVoluntaryDues
                                ? AppColors.infoBlue
                                : AppColors.success),
                    ),
                  ],
                ),
                const SizedBox(height: AppSpacing.sm),
              ],

              // ── Bill Summary ──
              switch (billState) {
                AsyncData(:final value) when value != null => _buildBillSummary(
                  theme,
                  isDark,
                  value,
                ),
                AsyncData() => Center(
                  child: Padding(
                    padding: const EdgeInsets.all(AppSpacing.lg),
                    child: EmptyState(
                      icon: Icons.receipt_long_outlined,
                      title: 'Tagihan Tidak Ditemukan',
                      description: 'Detail tagihan tidak tersedia.',
                      actionText: 'Kembali',
                      onAction: () => FormNavigationGuard.requestFormCancel(
                        context,
                        routePath: _routePath,
                        fallbackRoute: '/home/iuran',
                      ),
                    ),
                  ),
                ),
                AsyncError() => Center(
                  child: SingleChildScrollView(
                    padding: const EdgeInsets.all(AppSpacing.lg),
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Text(
                          'Gagal Memuat Data Tagihan',
                          style: theme.textTheme.titleLarge,
                        ),
                        const SizedBox(height: AppSpacing.sm),
                        ElevatedButton.icon(
                          onPressed: () =>
                              ref.refresh(billDetailProvider(widget.billId)),
                          icon: const Icon(Icons.refresh),
                          label: const Text('Coba Lagi'),
                        ),
                      ],
                    ),
                  ),
                ),
                _ => const Center(child: CircularProgressIndicator()),
              },

              const SizedBox(height: AppSpacing.md),

              // ── Metode Pembayaran ──
              Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    'Metode Pembayaran',
                    style: theme.textTheme.titleMedium?.copyWith(
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                  const SizedBox(height: AppSpacing.xs),
                  Row(
                    children: [
                      SizedBox(
                        width: 220,
                        child: SegmentedButton<PaymentMethod>(
                          segments: [
                            ButtonSegment(
                              value: PaymentMethod.cash,
                              label: const Text('Tunai'),
                              icon: const Icon(
                                Icons.payments_outlined,
                                color: AppColors.infoBlue,
                              ),
                            ),
                            ButtonSegment(
                              value: PaymentMethod.transfer,
                              label: const Text('Transfer'),
                              icon: const Icon(
                                Icons.account_balance_outlined,
                                color: AppColors.accent,
                              ),
                            ),
                          ],
                          selected: {_selectedMethod ?? PaymentMethod.transfer},
                          onSelectionChanged: (selection) {
                            setState(() {
                              _selectedMethod = selection.first;
                            });
                          },
                          style: SegmentedButton.styleFrom(
                            side: const BorderSide(
                              color: AppColors.lightBorder,
                            ),
                          ),
                        ),
                      ),
                      const SizedBox(width: 8),
                      Expanded(child: _RekeningBar()),
                    ],
                  ),
                ],
              ),
              const SizedBox(height: AppSpacing.md),

              // ── Nominal Pembayaran ──
              AppTextField(
                key: const Key('payment-amount-field'),
                controller: _nominalCtrl,
                label: 'Nominal Pembayaran',
                hintText: 'Masukkan nominal',
                readOnly: isAmountLocked,
                enabled: !isAmountLocked,
                suffixIcon: isAmountLocked
                    ? const Icon(Icons.lock_outline, size: 18)
                    : null,
                keyboardType: TextInputType.number,
                inputFormatters: [RupiahInputFormatter()],
                validator: (value) {
                  if (value == null || value.trim().isEmpty) {
                    return 'Nominal harus diisi.';
                  }
                  final amount = parseRupiahInput(value);
                  if (amount == null || amount <= 0) {
                    return 'Nominal harus berupa angka.';
                  }
                  final state = ref.read(billDetailProvider(widget.billId));
                  if (state is AsyncData<IuranBill?> && state.value != null) {
                    final bill = state.value!;
                    if (bill.isRegularDues) {
                      if (_multiBills.isNotEmpty) {
                        // For regular dues with multi-bills loaded, the nominal is fixed to the selected bills sum
                        final selBills = _getSelectedBills(
                          _multiBills,
                          _selectedMonthCount,
                        );
                        final expectedAmount = selBills.fold<int>(
                          0,
                          (sum, b) => sum + _billPayableAmount(b),
                        );
                        if (amount != expectedAmount) {
                          return 'Nominal harus sesuai dengan total tagihan yang dipilih (${formatRupiah(expectedAmount)}).';
                        }
                      } else {
                        if (amount > bill.paymentCapacity &&
                            bill.paymentCapacity > 0) {
                          return 'Nominal melebihi sisa tagihan.';
                        }
                        if (bill.isFullPayment &&
                            amount != bill.paymentCapacity &&
                            bill.paymentCapacity > 0) {
                          return 'Iuran ini mewajibkan pembayaran lunas penuh (${formatRupiah(bill.paymentCapacity)}).';
                        }
                      }
                    }
                  }
                  return null;
                },
              ),
              const SizedBox(height: AppSpacing.lg),

              // ── Catatan Pembayaran ──
              AppTextField(
                controller: _catatanCtrl,
                label: 'Catatan Pembayaran',
                hintText: 'Catatan opsional (mis: bayar via transfer)',
              ),
              const SizedBox(height: AppSpacing.lg),

              // ── Tanggal Pembayaran (otomatis hari ini) ──
              Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    'Tanggal Pembayaran',
                    style: theme.textTheme.titleMedium?.copyWith(
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                  const SizedBox(height: AppSpacing.xs),
                  Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: AppSpacing.md,
                      vertical: AppSpacing.sm,
                    ),
                    decoration: BoxDecoration(
                      border: Border.all(color: AppColors.darkBorder),
                      borderRadius: BorderRadius.circular(AppRadius.base),
                      color: isDark
                          ? AppColors.darkSurface
                          : AppColors.lightSurface,
                    ),
                    child: Row(
                      children: [
                        Icon(
                          Icons.calendar_today,
                          size: 20,
                          color: AppColors.accent,
                        ),
                        const SizedBox(width: AppSpacing.md),
                        Expanded(
                          child: Text(
                            _tanggalCtrl.text.isEmpty
                                ? 'Pilih tanggal'
                                : _tanggalCtrl.text,
                            style: theme.textTheme.bodyLarge?.copyWith(
                              color: isDark
                                  ? AppColors.darkTextMuted
                                  : AppColors.lightTextMuted,
                            ),
                          ),
                        ),
                        const Icon(Icons.lock, size: 16, color: Colors.grey),
                      ],
                    ),
                  ),
                ],
              ),
              const SizedBox(height: AppSpacing.lg),

              // ── Bukti Pembayaran (Upload Bukti) ──
              Text(
                'Bukti Pembayaran (Opsional)',
                style: theme.textTheme.titleSmall?.copyWith(
                  fontWeight: FontWeight.w600,
                ),
              ),
              const SizedBox(height: AppSpacing.xs),
              Text(
                'Unggah foto resi atau bukti transfer (JPG, PNG, WebP maks 5MB)',
                style: theme.textTheme.bodySmall?.copyWith(
                  color: isDark
                      ? AppColors.darkTextMuted
                      : AppColors.lightTextMuted,
                ),
              ),
              const SizedBox(height: AppSpacing.sm),
              if (_proofBytes != null) ...[
                Container(
                  padding: const EdgeInsets.all(AppSpacing.md),
                  decoration: BoxDecoration(
                    color: isDark
                        ? AppColors.darkSurface
                        : AppColors.lightSurfaceSubtle,
                    borderRadius: BorderRadius.circular(AppRadius.base),
                    border: Border.all(
                      color: AppColors.accent.withValues(alpha: 0.3),
                    ),
                  ),
                  child: Row(
                    children: [
                      ClipRRect(
                        borderRadius: BorderRadius.circular(AppRadius.sm),
                        child: Image.memory(
                          _proofBytes!,
                          width: 56,
                          height: 56,
                          fit: BoxFit.cover,
                        ),
                      ),
                      const SizedBox(width: AppSpacing.md),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              _proofFileName ?? 'bukti_pembayaran.jpg',
                              style: theme.textTheme.bodyMedium?.copyWith(
                                fontWeight: FontWeight.w500,
                              ),
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                            ),
                            const SizedBox(height: 2),
                            Text(
                              '${(_proofBytes!.lengthInBytes / 1024).toStringAsFixed(1)} KB',
                              style: theme.textTheme.bodySmall?.copyWith(
                                color: isDark
                                    ? AppColors.darkTextMuted
                                    : AppColors.lightTextMuted,
                              ),
                            ),
                          ],
                        ),
                      ),
                      IconButton(
                        icon: const Icon(
                          Icons.delete_outline,
                          color: AppColors.danger,
                        ),
                        onPressed: _removeProof,
                        tooltip: 'Hapus Bukti',
                      ),
                    ],
                  ),
                ),
              ] else ...[
                Row(
                  children: [
                    Expanded(
                      child: AppButton.accentSoft(
                        buttonKey: const Key('iuranPaymentProofGalleryBtn'),
                        text: 'Galeri',
                        icon: Icons.photo_library_outlined,
                        size: AppButtonSize.medium,
                        fullWidth: true,
                        onPressed: () => _pickImage(ImageSource.gallery),
                      ),
                    ),
                    const SizedBox(width: AppSpacing.sm),
                    Expanded(
                      child: AppButton.accentSoft(
                        buttonKey: const Key('iuranPaymentProofCameraBtn'),
                        text: 'Kamera',
                        icon: Icons.camera_alt_outlined,
                        size: AppButtonSize.medium,
                        fullWidth: true,
                        onPressed: () => _pickImage(ImageSource.camera),
                      ),
                    ),
                  ],
                ),
              ],
              const SizedBox(height: AppSpacing.xxl),

              const SizedBox.shrink(),
            ],
          ),
        ),
      ),
    );
  }

  Widget _buildBillSummary(ThemeData theme, bool isDark, IuranBill bill) {
    final maxMonths = _multiBills.length > 12 ? 12 : _multiBills.length;
    final selectedBills = bill.isMultiMonthDues
        ? _getSelectedBills(_multiBills, _selectedMonthCount)
        : <BackendBill>[];
    final totalAmount = bill.isMultiMonthDues
        ? (_selectedMonthCount > 0
              ? selectedBills.fold<int>(
                  0,
                  (sum, b) => sum + _billPayableAmount(b),
                )
              : 0)
        : bill.remainingAmount;

    return AppCard(
      useEmphasis: true,
      padding: const EdgeInsets.all(AppSpacing.md),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            mainAxisAlignment: MainAxisAlignment.spaceBetween,
            children: [
              Text(
                'Ringkasan Tagihan',
                style: theme.textTheme.titleMedium?.copyWith(
                  fontWeight: FontWeight.w600,
                ),
              ),
              if (_loadingMultiBills)
                const SizedBox(
                  width: 16,
                  height: 16,
                  child: CircularProgressIndicator(strokeWidth: 2),
                ),
            ],
          ),
          const SizedBox(height: AppSpacing.sm),
          Row(
            children: [
              Icon(Icons.home_outlined, size: 18, color: AppColors.accent),
              const SizedBox(width: AppSpacing.sm),
              Expanded(
                child: Text(
                  'Rumah',
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: isDark
                        ? AppColors.darkTextMuted
                        : AppColors.lightTextMuted,
                  ),
                ),
              ),
              Text(
                bill.householdName,
                style: theme.textTheme.bodyMedium?.copyWith(
                  fontWeight: FontWeight.w500,
                ),
              ),
            ],
          ),
          const SizedBox(height: AppSpacing.sm),
          Row(
            children: [
              Icon(
                Icons.receipt_long_outlined,
                size: 18,
                color: AppColors.accent,
              ),
              const SizedBox(width: AppSpacing.sm),
              Expanded(
                child: Text(
                  'Jenis Iuran',
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: isDark
                        ? AppColors.darkTextMuted
                        : AppColors.lightTextMuted,
                  ),
                ),
              ),
              Text(
                bill.iuranType,
                style: theme.textTheme.bodyMedium?.copyWith(
                  fontWeight: FontWeight.w500,
                ),
              ),
            ],
          ),
          const SizedBox(height: AppSpacing.sm),
          Row(
            children: [
              Icon(
                Icons.calendar_today_outlined,
                size: 18,
                color: AppColors.accent,
              ),
              const SizedBox(width: AppSpacing.sm),
              Expanded(
                child: Text(
                  'Periode',
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: isDark
                        ? AppColors.darkTextMuted
                        : AppColors.lightTextMuted,
                  ),
                ),
              ),
              AppBadge(
                label: bill.isMultiMonthDues
                    ? (selectedBills.length > 1
                          ? '${formatPeriod(selectedBills.first.period)} s/d ${formatPeriod(selectedBills.last.period)} (${selectedBills.length} Bulan)'
                                .toUpperCase()
                          : (selectedBills.length == 1
                                ? formatPeriod(
                                    selectedBills.first.period,
                                  ).toUpperCase()
                                : (bill.year != null
                                      ? 'TAHUN ${bill.year}'
                                      : bill.periode.toUpperCase())))
                    : bill.periode.toUpperCase(),
                backgroundColor: isDark
                    ? AppColors.darkAccentSoft
                    : AppColors.lightAccentSoft,
                textColor: AppColors.accent,
              ),
            ],
          ),
          const Divider(height: 16),
          Row(
            children: [
              Icon(
                Icons.account_balance_wallet_outlined,
                size: 18,
                color: AppColors.accent,
              ),
              const SizedBox(width: AppSpacing.sm),
              Expanded(
                child: Text(
                  bill.isVoluntaryDues ? 'Sifat Tagihan' : 'Sisa Tagihan',
                  style: theme.textTheme.bodyMedium?.copyWith(
                    fontWeight: FontWeight.w600,
                  ),
                ),
              ),
              Text(
                bill.isVoluntaryDues ? 'Sukarela' : formatRupiah(totalAmount),
                style: theme.textTheme.titleLarge?.copyWith(
                  color: bill.isVoluntaryDues
                      ? AppColors.infoBlue
                      : AppColors.accent,
                  fontWeight: FontWeight.bold,
                ),
              ),
            ],
          ),
          if (bill.isMultiMonthDues) ...[
            const SizedBox(height: AppSpacing.sm),
            const Divider(height: 16),
            if (!_loadingMultiBills && _multiBills.isEmpty && _multiBillsLoaded)
              const Padding(
                padding: EdgeInsets.symmetric(vertical: AppSpacing.xs),
                child: Text(
                  'Semua tagihan untuk iuran ini telah lunas atau tidak ada tagihan tertunggak.',
                  style: TextStyle(
                    color: AppColors.lightTextMuted,
                    fontSize: 13,
                  ),
                ),
              )
            else if (_multiBills.isNotEmpty) ...[
              Text(
                'Jumlah Bulan yang Dibayar',
                style: theme.textTheme.bodySmall?.copyWith(
                  fontWeight: FontWeight.w600,
                  color: isDark
                      ? AppColors.darkTextMuted
                      : AppColors.lightTextMuted,
                ),
              ),
              const SizedBox(height: AppSpacing.xs),
              DropdownButtonFormField<int>(
                key: const Key('dropdown_month_count'),
                value: _selectedMonthCount,
                decoration: InputDecoration(
                  contentPadding: const EdgeInsets.symmetric(
                    horizontal: 12,
                    vertical: 8,
                  ),
                  border: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(AppRadius.base),
                    borderSide: BorderSide(color: AppColors.accent),
                  ),
                ),
                items: [
                  DropdownMenuItem(
                    value: 0,
                    child: Text('0 Bulan — Pilih jumlah bulan (1-$maxMonths)'),
                  ),
                  ...List.generate(maxMonths, (index) {
                    final count = index + 1;
                    return DropdownMenuItem(
                      value: count,
                      child: Text('$count Bulan ($count Tagihan)'),
                    );
                  }),
                ],
                onChanged: (val) {
                  if (val != null) {
                    setState(() {
                      _selectedMonthCount = val;
                      if (val == 0) {
                        _selectedPeriods = [];
                      } else {
                        final maxMonths =
                            _multiBills.length > 12 ? 12 : _multiBills.length;
                        final count = val.clamp(1, maxMonths);
                        _selectedPeriods = _multiBills
                            .take(count)
                            .map((b) => b.period)
                            .toList();
                      }
                      final countBills = _getSelectedBills(_multiBills, val);
                      final tot = countBills.fold<int>(
                        0,
                        (sum, b) => sum + _billPayableAmount(b),
                      );
                      _nominalCtrl.text = RupiahInputFormatter.formatForInput(
                        tot,
                      );
                    });
                  }
                },
              ),
              const SizedBox(height: 4),
              Text(
                _selectedMonthCount == 0
                    ? 'Silakan pilih jumlah bulan yang ingin dibayar (minimal 1 bulan).'
                    : 'Pembayaran $_selectedMonthCount bulan diproses berurutan sesuai aturan FIFO.',
                style: theme.textTheme.bodySmall?.copyWith(
                  color: isDark
                      ? AppColors.darkTextMuted
                      : AppColors.lightTextMuted,
                  fontSize: 12,
                ),
              ),
              if (_selectedMonthCount > 0) ...[
                const SizedBox(height: AppSpacing.sm),
                ...selectedBills.map((b) {
                  return Padding(
                    padding: const EdgeInsets.symmetric(vertical: 3),
                    child: Row(
                      mainAxisAlignment: MainAxisAlignment.spaceBetween,
                      children: [
                        Text(
                          formatPeriod(b.period),
                          style: theme.textTheme.bodyMedium?.copyWith(
                            fontWeight: FontWeight.w500,
                          ),
                        ),
                        Text(
                          RupiahFormatter.format(
                            _billPayableAmount(b),
                          ),
                          style: theme.textTheme.bodyMedium?.copyWith(
                            color: isDark
                                ? AppColors.darkText
                                : AppColors.lightText,
                          ),
                        ),
                      ],
                    ),
                  );
                }),
              ],
              const SizedBox(height: AppSpacing.xs),
              Text(
                'Pembayaran diproses berurutan dari tagihan tertua sesuai aturan FIFO.',
                style: theme.textTheme.bodySmall?.copyWith(
                  fontSize: 11,
                  color: isDark
                      ? AppColors.darkTextMuted
                      : AppColors.lightTextMuted,
                ),
              ),
              if (_multiBills.length > 12) ...[
                const SizedBox(height: 2),
                Text(
                  'Maksimal 12 bulan per transaksi.',
                  style: theme.textTheme.bodySmall?.copyWith(
                    fontSize: 11,
                    color: AppColors.warning,
                  ),
                ),
              ],
            ],
          ],
        ],
      ),
    );
  }

  Widget _buildBayarButton(
    IuranBill? currentBill,
    bool isMultiMonth,
    bool isRegularDues,
  ) {
    return SizedBox(
      height: 48,
      child: ElevatedButton(
        key: const Key('btn_save'),
        onPressed:
            _saving ||
                (currentBill != null && !currentBill.isObligatory) ||
                (isMultiMonth &&
                    (_selectedMonthCount == 0 ||
                        (_multiBillsLoaded && _multiBills.isEmpty))) ||
                (isRegularDues &&
                    currentBill != null &&
                    !currentBill.isVoluntaryDues &&
                    currentBill.paymentCapacity <= 0)
            ? null
            : _save,
        style: ElevatedButton.styleFrom(
          backgroundColor: AppColors.success,
          foregroundColor: Colors.white,
          disabledBackgroundColor: AppColors.success,
          disabledForegroundColor: Colors.white,
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 10),
          visualDensity: VisualDensity.compact,
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(AppRadius.base),
          ),
        ),
        child: _saving
            ? SizedBox(
                width: 16,
                height: 16,
                child: CircularProgressIndicator(
                  strokeWidth: 2,
                  backgroundColor: Colors.transparent,
                  valueColor: AlwaysStoppedAnimation<Color>(Colors.white),
                ),
              )
            : const Row(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  Icon(Icons.payment, size: 18),
                  SizedBox(width: 6),
                  Text('Bayar'),
                ],
              ),
      ),
    );
  }

  Widget _buildBatalButton() => SizedBox(
    height: 48,
    child: ElevatedButton(
      key: const Key('btn_cancel'),
      onPressed: _saving
          ? null
          : () => FormNavigationGuard.requestFormCancel(
              context,
              routePath: _routePath,
              fallbackRoute: '/home/iuran',
            ),
      style: ElevatedButton.styleFrom(
        backgroundColor: AppColors.danger,
        foregroundColor: Colors.white,
        elevation: 0,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(AppRadius.base),
        ),
      ),
      child: const Row(
        mainAxisAlignment: MainAxisAlignment.center,
        children: [
          Icon(Icons.close, size: 18),
          SizedBox(width: 6),
          Text('Batal'),
        ],
      ),
    ),
  );
}

/// Compact rekening info — 3 baris vertikal, format sama dengan Beranda.
class _RekeningBar extends ConsumerWidget {
  const _RekeningBar();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final async = ref.watch(publicRekeningProvider);
    return async.when(
      data: (list) {
        if (list.isEmpty) return const SizedBox.shrink();
        final first = list.first;
        final bank = (first.bankName ?? '').trim();
        final number = (first.accountNumber ?? '').trim();
        final holder = (first.accountHolder ?? '').trim();
        final name = bank.isNotEmpty ? bank : (first.name.isNotEmpty ? first.name : 'Rekening RT');

        return Padding(
          padding: const EdgeInsets.only(bottom: 8),
          child: GestureDetector(
            onTap: number.isNotEmpty
                ? () {
                    Clipboard.setData(ClipboardData(text: number));
                    ScaffoldMessenger.of(context).showSnackBar(
                      SnackBar(
                        content: Text('Nomor rekening $number disalin'),
                        behavior: SnackBarBehavior.floating,
                        duration: const Duration(seconds: 2),
                      ),
                    );
                  }
                : null,
            child: Container(
              decoration: BoxDecoration(
                border: Border.all(
                  color: AppColors.accent.withValues(alpha: 0.2),
                ),
                borderRadius: BorderRadius.circular(AppRadius.base),
                color: AppColors.accent.withValues(alpha: 0.06),
              ),
              padding: const EdgeInsets.all(AppSpacing.base),
              child: Row(
                children: [
                  Expanded(
                    child: Column(
                      mainAxisAlignment: MainAxisAlignment.center,
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          name,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: theme.textTheme.bodySmall?.copyWith(
                            fontWeight: FontWeight.w700,
                            color: AppColors.infoBlue,
                          ),
                        ),
                        const SizedBox(height: 2),
                        Text(
                          number,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: const TextStyle(
                            fontFamily: 'monospace',
                            letterSpacing: 0.6,
                            fontWeight: FontWeight.w700,
                            fontSize: 11,
                            color: AppColors.accent,
                          ),
                        ),
                        if (holder.isNotEmpty) ...[
                          const SizedBox(height: 2),
                          Text(
                            'A/N $holder',
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: theme.textTheme.bodySmall?.copyWith(
                              color: const Color(0xFF8B8B9E),
                              fontStyle: FontStyle.italic,
                            ),
                          ),
                        ],
                      ],
                    ),
                  ),
                  if (number.isNotEmpty)
                    Icon(Icons.copy_rounded, size: 16, color: AppColors.accent),
                ],
              ),
            ),
          ),
        );
      },
      loading: () => const SizedBox.shrink(),
      error: (_, _) => const SizedBox.shrink(),
    );
  }
}
