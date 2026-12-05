import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:intl/intl.dart';
import 'package:uuid/uuid.dart';

import 'package:social_finance/core/navigators/form_navigation_guard.dart';
import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/theme/app_radius.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';

import '../../data/gps_location_service.dart';
import '../../data/security_api_client.dart';
import '../../data/security_models.dart';
import '../providers/security_providers.dart';
import '../utils/attendance_order.dart';
import '../widgets/attendance_status_badge.dart';
import '../widgets/gps_location_map_preview.dart';
import 'security_guest_book_screen.dart';
import 'security_qr_scanner_screen.dart';

class SecurityAbsenScreen extends ConsumerStatefulWidget {
  const SecurityAbsenScreen({super.key});

  @override
  ConsumerState<SecurityAbsenScreen> createState() =>
      _SecurityAbsenScreenState();
}

class _SecurityAbsenScreenState extends ConsumerState<SecurityAbsenScreen>
    with SingleTickerProviderStateMixin, WidgetsBindingObserver {
  late final TabController _tabController;
  bool _loading = true;
  String? _error;

  OfficerAttendanceOverview? _overview;
  AttendanceMethodConfig? _attendanceSettings;
  GuestBookAccessStatus? _guestBookAccess;
  List<SecurityGpsLocation> _activeGpsLocations = [];
  GpsPositionSnapshot? _gpsSnapshot;
  GpsLocationException? _gpsError;
  bool _gpsAcquiring = false;
  bool _gpsSubmitting = false;
  List<ShiftSwap> _swaps = [];
  List<AttendanceCorrection> _corrections = [];

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _tabController = TabController(length: 2, vsync: this);
    WidgetsBinding.instance.addPostFrameCallback((_) => _loadData());
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed &&
        _attendanceSettings?.isGps == true &&
        !_loading) {
      _refreshGuestBookAccess();
    }
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _tabController.dispose();
    super.dispose();
  }

  Future<void> _refreshGuestBookAccess() async {
    try {
      final access = await ref
          .read(securityApiClientProvider)
          .fetchGuestBookAccess();
      if (!mounted) return;
      setState(() => _guestBookAccess = access);
    } catch (_) {
      // Keep fail-closed state if backend cannot verify duty status.
      if (!mounted) return;
      setState(() => _guestBookAccess = null);
    }
  }

  Future<void> _loadData() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final api = ref.read(securityApiClientProvider);
      // Backend is the sole source of truth for active attendance method.
      // Never guess a local default if settings cannot be fetched.
      final results = await Future.wait([
        api.fetchAttendanceSettings(),
        api.fetchMyAttendanceOverview(),
        api.listSwaps(),
        api.listCorrections(),
      ]);
      final settings = results[0] as AttendanceMethodConfig;
      List<SecurityGpsLocation> gpsLocs = [];
      GuestBookAccessStatus? guestBookAccess;
      if (settings.isGps) {
        gpsLocs = await api.listGpsLocations(activeOnly: true);
        try {
          guestBookAccess = await api.fetchGuestBookAccess();
        } catch (_) {
          guestBookAccess = null;
        }
      }
      if (!mounted) return;
      setState(() {
        _attendanceSettings = settings;
        _activeGpsLocations = gpsLocs;
        _guestBookAccess = guestBookAccess;
        _overview = results[1] as OfficerAttendanceOverview;
        _swaps = results[2] as List<ShiftSwap>;
        _corrections = results[3] as List<AttendanceCorrection>;
        _loading = false;
      });
      if (settings.isGps) {
        await _acquireGpsPreview();
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _loading = false;
      });
    }
  }

  Future<GpsPositionSnapshot?> _acquireGpsPreview() async {
    setState(() {
      _gpsAcquiring = true;
      _gpsError = null;
    });
    try {
      final gpsSvc = ref.read(gpsLocationServiceProvider);
      final snap = await gpsSvc.getCurrentPosition();
      if (!mounted) return null;
      setState(() {
        _gpsSnapshot = snap;
        _gpsError = null;
        _gpsAcquiring = false;
      });
      return snap;
    } on GpsLocationException catch (e) {
      if (!mounted) return null;
      setState(() {
        _gpsSnapshot = null;
        _gpsError = e;
        _gpsAcquiring = false;
      });
      return null;
    } catch (e) {
      if (!mounted) return null;
      setState(() {
        _gpsSnapshot = null;
        _gpsError = GpsLocationException(
          GpsFailureKind.unavailable,
          'Gagal mengambil lokasi GPS: $e',
        );
        _gpsAcquiring = false;
      });
      return null;
    }
  }

  Future<void> _submitGpsAttendance({
    required String actionMode,
    String? shiftConfigId,
  }) async {
    if (_gpsSubmitting) return;
    final settings = _attendanceSettings;
    if (settings == null || !settings.isGps) return;

    setState(() => _gpsSubmitting = true);
    try {
      final snap = await _acquireGpsPreview();
      if (snap == null || !mounted) {
        return;
      }

      // Client-side pre-checks mirror backend per-location rule:
      // EXISTS active location WHERE dist <= loc.radiusMeters AND accuracy <= MAX(rtMaxAcc, loc.radiusMeters).
      // Backend remains the authoritative validator.
      final activeLocs = _activeGpsLocations.where((l) => l.isActive).toList();
      if (activeLocs.isEmpty) {
        if (snap.accuracyMeters > settings.maxGpsAccuracyMeters) {
          setState(() {
            _gpsError = GpsLocationException(
              GpsFailureKind.unavailable,
              'Akurasi GPS terlalu rendah (${snap.accuracyMeters.toStringAsFixed(1)} m, batas maksimal ${settings.maxGpsAccuracyMeters} m).',
            );
          });
          return;
        }
      } else {
        bool hasValidLocation = false;
        SecurityGpsLocation? accFailedLoc;
        double? accFailedDist;
        int accFailedLimit = settings.maxGpsAccuracyMeters;
        for (final loc in activeLocs) {
          final d = haversineDistanceMeters(
            snap.latitude,
            snap.longitude,
            loc.latitude,
            loc.longitude,
          );
          if (d <= loc.radiusMeters) {
            final effectiveMaxAcc = loc.radiusMeters > settings.maxGpsAccuracyMeters
                ? loc.radiusMeters
                : settings.maxGpsAccuracyMeters;
            if (snap.accuracyMeters <= effectiveMaxAcc) {
              hasValidLocation = true;
              break;
            } else if (accFailedDist == null || d < accFailedDist) {
              accFailedDist = d;
              accFailedLoc = loc;
              accFailedLimit = effectiveMaxAcc;
            }
          }
        }
        if (!hasValidLocation && accFailedLoc != null) {
          setState(() {
            _gpsError = GpsLocationException(
              GpsFailureKind.unavailable,
              'Akurasi GPS terlalu rendah (${snap.accuracyMeters.toStringAsFixed(1)} m, batas maksimal untuk ${accFailedLoc!.name} adalah $accFailedLimit m).',
            );
          });
          return;
        }
      }
      final fixAge = DateTime.now().toUtc().difference(snap.capturedAt.toUtc());
      if (fixAge > const Duration(seconds: 30)) {
        setState(() {
          _gpsError = const GpsLocationException(
            GpsFailureKind.unavailable,
            'Data lokasi GPS sudah kedaluwarsa (stale). Silakan muat ulang lokasi.',
          );
        });
        return;
      }

      final api = ref.read(securityApiClientProvider);
      final res = await api.submitGpsAttendance(
        action: actionMode,
        latitude: snap.latitude,
        longitude: snap.longitude,
        accuracyMeters: snap.accuracyMeters,
        capturedAt: snap.capturedAt,
        shiftConfigId: shiftConfigId,
        isMockLocation: snap.isMocked,
        idempotencyKey: const Uuid().v4(),
      );
      if (!mounted) return;
      setState(() => _gpsSubmitting = false);
      await showDialog<void>(
        context: context,
        builder: (ctx) => AlertDialog(
          icon: const Icon(
            Icons.verified_outlined,
            color: AppColors.success,
            size: 48,
          ),
          title: Text(
            res.action == 'check_out'
                ? 'Check-Out GPS Berhasil'
                : 'Check-In GPS Berhasil',
          ),
          content: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(res.message),
              const SizedBox(height: 8),
              Text('Lokasi: ${res.locationName}'),
              Text('Jarak: ${res.distanceMeters.toStringAsFixed(1)} m'),
              Text('Shift: ${res.record.shiftName} (${res.record.shiftDate})'),
              Text('Status: ${res.record.statusLabel}'),
            ],
          ),
          actions: [
            ElevatedButton(
              onPressed: () => Navigator.of(ctx).pop(),
              child: const Text('Tutup'),
            ),
          ],
        ),
      );
      await _loadData();
    } on SecurityApiException catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(e.message), backgroundColor: AppColors.danger),
      );
      // If admin switched method while screen was open, reload settings immediately.
      if (e.code == 'wrong_attendance_method') {
        await _loadData();
      }
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(e.toString()), backgroundColor: AppColors.danger),
      );
    } finally {
      if (mounted) {
        setState(() => _gpsSubmitting = false);
      }
    }
  }

  String _formatTime(DateTime? dt) {
    if (dt == null) return '-';
    return DateFormat('HH:mm').format(dt);
  }

  String _dateLabelText(String label, String labelId, String shiftDate) {
    if (labelId.isNotEmpty) {
      return '$labelId ($shiftDate)';
    }
    switch (label) {
      case 'kemarin':
        return 'Kemarin ($shiftDate)';
      case 'hari_ini':
        return 'Hari Ini ($shiftDate)';
      case 'besok':
        return 'Besok ($shiftDate)';
      case 'lusa':
        return 'Lusa ($shiftDate)';
      default:
        return shiftDate;
    }
  }

  Future<void> _openScanner({
    String actionMode = 'auto',
    String? shiftConfigId,
  }) async {
    final result = await Navigator.of(context).push<AttendanceScanResult>(
      MaterialPageRoute(
        builder: (_) => SecurityQrScannerScreen(
          actionMode: actionMode,
          shiftConfigId: shiftConfigId,
        ),
      ),
    );
    if (result == null || !mounted) return;
    await showDialog<void>(
      context: context,
      builder: (ctx) => AlertDialog(
        icon: const Icon(
          Icons.verified_outlined,
          color: AppColors.success,
          size: 48,
        ),
        title: Text(
          result.action == 'check_out'
              ? 'Check-Out Tercatat'
              : 'Check-In Tercatat',
        ),
        content: Text(
          '${result.message}\n\nPos: ${result.deviceName}\nStatus: ${result.record.statusLabel}\nWaktu Server: ${DateFormat('dd MMM yyyy HH:mm').format(result.serverTime)} WIB',
        ),
        actions: [
          ElevatedButton(
            onPressed: () => Navigator.of(ctx).pop(),
            child: const Text('Selesai'),
          ),
        ],
      ),
    );
    await _loadData();
  }

  Future<void> _openSwapDialog(SecuritySchedule mySchedule) async {
    final api = ref.read(securityApiClientProvider);
    final currentUserId =
        ref.read(authRepositoryProvider)?.valueOrNull?['id']?.toString() ?? '';
    List<SecuritySchedule> candidateSchedules = [];
    try {
      final all = await api.listSchedules(dateFrom: mySchedule.shiftDate);
      candidateSchedules = all
          .where(
            (s) =>
                s.id != mySchedule.id &&
                s.userId != currentUserId &&
                s.status == 'scheduled' &&
                s.checkedInAt == null,
          )
          .toList();
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text('Gagal memuat jadwal pengganti: $e')),
      );
      return;
    }
    if (!mounted) return;

    if (candidateSchedules.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text(
            'Belum ada jadwal petugas lain yang tersedia untuk ditukar.',
          ),
        ),
      );
      return;
    }

    String selectedTargetId = candidateSchedules.first.id;
    final reasonCtrl = TextEditingController();
    final swapSnap = FormSnapshot({'targetId': selectedTargetId, 'reason': ''});
    bool isSwapDirty() =>
        swapSnap.isDirty({'targetId': selectedTargetId, 'reason': reasonCtrl.text});
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDialogState) => GuardedFormModalScope(
          isDirty: isSwapDirty,
          isSaving: () => false,
          popResult: false,
          child: AlertDialog(
            title: const Text('Ajukan Tukar Shift'),
          content: SingleChildScrollView(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  'Shift Anda: ${mySchedule.shiftDate} · ${mySchedule.shiftName} (${mySchedule.assignmentStartDate} – ${mySchedule.assignmentEndDate})',
                  style: const TextStyle(fontWeight: FontWeight.w600),
                ),
                const SizedBox(height: 12),
                DropdownButtonFormField<String>(
                  initialValue: selectedTargetId,
                  isExpanded: true,
                  decoration: const InputDecoration(
                    labelText: 'Tukar Dengan Jadwal Petugas',
                    border: OutlineInputBorder(),
                  ),
                  items: candidateSchedules
                      .map(
                        (s) => DropdownMenuItem(
                          value: s.id,
                          child: Text(
                            '${s.officerName} · ${s.shiftDate} (${s.shiftName})',
                            overflow: TextOverflow.ellipsis,
                          ),
                        ),
                      )
                      .toList(),
                  onChanged: (v) {
                    if (v != null) {
                      setDialogState(() => selectedTargetId = v);
                    }
                  },
                ),
                const SizedBox(height: 12),
                TextField(
                  controller: reasonCtrl,
                  maxLines: 2,
                  decoration: const InputDecoration(
                    labelText: 'Alasan Tukar Shift',
                    border: OutlineInputBorder(),
                  ),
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
              onPressed: () => FormNavigationGuard.requestModalClose(
                ctx,
                isDirty: isSwapDirty(),
                isSaving: false,
                result: false,
              ),
              child: const Text('Batal'),
            ),
            ElevatedButton(
              onPressed: () => Navigator.of(ctx).pop(true),
              child: const Text('Ajukan'),
            ),
          ],
          ),
        ),
      ),
    );
    if (ok != true || !mounted) return;
    if (reasonCtrl.text.trim().isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('Alasan tukar shift wajib diisi.')),
      );
      return;
    }
    try {
      await api.createSwap(
        requesterScheduleId: mySchedule.id,
        targetScheduleId: selectedTargetId,
        reason: reasonCtrl.text.trim(),
      );
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('Pengajuan tukar shift terkirim ke petugas pengganti.'),
        ),
      );
      await _loadData();
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(
        context,
      ).showSnackBar(SnackBar(content: Text(e.toString())));
    }
  }

  Future<void> _respondSwap(ShiftSwap swap, bool accept) async {
    try {
      await ref
          .read(securityApiClientProvider)
          .respondToSwapTarget(swapId: swap.id, accept: accept);
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(
            accept
                ? 'Permintaan diterima. Menunggu persetujuan Ketua RT.'
                : 'Permintaan tukar shift ditolak.',
          ),
        ),
      );
      await _loadData();
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(
        context,
      ).showSnackBar(SnackBar(content: Text(e.toString())));
    }
  }

  Future<void> _openOccurrenceCorrectionDialog(
    OfficerShiftOccurrence occ,
  ) async {
    String requestedStatus = 'hadir';
    if (occ.status == 'hadir' || occ.status == 'terlambat') {
      requestedStatus = 'sudah_absen_pulang';
    }
    final reasonCtrl = TextEditingController();
    final occSnap = FormSnapshot({'status': requestedStatus, 'reason': ''});
    bool isOccDirty() =>
        occSnap.isDirty({'status': requestedStatus, 'reason': reasonCtrl.text});
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDialogState) => GuardedFormModalScope(
          isDirty: isOccDirty,
          isSaving: () => false,
          popResult: false,
          child: AlertDialog(
            title: const Text('Ajukan Koreksi Absensi'),
            content: SingleChildScrollView(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  '${_dateLabelText(occ.dateLabel, occ.dateLabelId, occ.shiftDate)} · ${occ.shiftName} (${occ.statusLabel})',
                  style: const TextStyle(fontWeight: FontWeight.w600),
                ),
                const SizedBox(height: 12),
                DropdownButtonFormField<String>(
                  initialValue: requestedStatus,
                  decoration: const InputDecoration(
                    labelText: 'Status yang Diajukan',
                    border: OutlineInputBorder(),
                  ),
                  items: const [
                    DropdownMenuItem(value: 'hadir', child: Text('Hadir')),
                    DropdownMenuItem(
                      value: 'terlambat',
                      child: Text('Terlambat'),
                    ),
                    DropdownMenuItem(
                      value: 'sudah_absen_pulang',
                      child: Text('Sudah Absen Pulang'),
                    ),
                  ],
                  onChanged: (v) {
                    if (v != null) {
                      setDialogState(() => requestedStatus = v);
                    }
                  },
                ),
                const SizedBox(height: 12),
                TextField(
                  controller: reasonCtrl,
                  maxLines: 3,
                  decoration: const InputDecoration(
                    labelText: 'Alasan Koreksi',
                    hintText: 'Misal: Lupa scan pulang karena darurat',
                    border: OutlineInputBorder(),
                  ),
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
              onPressed: () => FormNavigationGuard.requestModalClose(
                ctx,
                isDirty: isOccDirty(),
                isSaving: false,
                result: false,
              ),
              child: const Text('Batal'),
            ),
            ElevatedButton(
              onPressed: () => Navigator.of(ctx).pop(true),
              child: const Text('Kirim Koreksi'),
            ),
          ],
          ),
        ),
      ),
    );
    if (ok != true || !mounted) return;
    if (reasonCtrl.text.trim().isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('Alasan koreksi wajib diisi.')),
      );
      return;
    }
    try {
      await ref.read(securityApiClientProvider).createCorrection(
            attendanceRecordId: occ.attendanceId,
            scheduleId: occ.scheduleId,
            shiftDate: occ.shiftDate,
            requestType: 'status_change',
            requestedStatus: requestedStatus,
            reason: reasonCtrl.text.trim(),
          );
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text(
            'Pengajuan koreksi dikirim untuk persetujuan Ketua RT.',
          ),
        ),
      );
      await _loadData();
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(
        context,
      ).showSnackBar(SnackBar(content: Text(e.toString())));
    }
  }

  Future<void> _openCorrectionDialog(AttendanceRecord record) async {
    String requestedStatus = 'hadir';
    final reasonCtrl = TextEditingController();
    final corrSnap = FormSnapshot({'status': requestedStatus, 'reason': ''});
    bool isCorrDirty() =>
        corrSnap.isDirty({'status': requestedStatus, 'reason': reasonCtrl.text});
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDialogState) => GuardedFormModalScope(
          isDirty: isCorrDirty,
          isSaving: () => false,
          popResult: false,
          child: AlertDialog(
            title: const Text('Ajukan Koreksi Absensi'),
            content: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                '${record.shiftDate} · ${record.shiftName} (${record.statusLabel})',
                style: const TextStyle(fontWeight: FontWeight.w600),
              ),
              const SizedBox(height: 12),
              DropdownButtonFormField<String>(
                initialValue: requestedStatus,
                decoration: const InputDecoration(
                  labelText: 'Status yang Diajukan',
                  border: OutlineInputBorder(),
                ),
                items: const [
                  DropdownMenuItem(value: 'hadir', child: Text('Hadir')),
                  DropdownMenuItem(
                    value: 'terlambat',
                    child: Text('Terlambat'),
                  ),
                  DropdownMenuItem(
                    value: 'sudah_absen_pulang',
                    child: Text('Sudah Absen Pulang'),
                  ),
                ],
                onChanged: (v) {
                  if (v != null) {
                    setDialogState(() => requestedStatus = v);
                  }
                },
              ),
              const SizedBox(height: 12),
              TextField(
                controller: reasonCtrl,
                maxLines: 3,
                decoration: const InputDecoration(
                  labelText: 'Alasan Koreksi',
                  hintText: 'Misal: Lupa scan pulang karena darurat',
                  border: OutlineInputBorder(),
                ),
              ),
            ],
          ),
          actions: [
            ElevatedButton(
              style: ElevatedButton.styleFrom(
                backgroundColor: AppColors.danger,
                foregroundColor: Colors.white,
                elevation: 0,
              ),
              onPressed: () => FormNavigationGuard.requestModalClose(
                ctx,
                isDirty: isCorrDirty(),
                isSaving: false,
                result: false,
              ),
              child: const Text('Batal'),
            ),
            ElevatedButton(
              onPressed: () => Navigator.of(ctx).pop(true),
              child: const Text('Kirim Koreksi'),
            ),
          ],
          ),
        ),
      ),
    );
    if (ok != true || !mounted) return;
    if (reasonCtrl.text.trim().isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('Alasan koreksi wajib diisi.')),
      );
      return;
    }
    try {
      await ref
          .read(securityApiClientProvider)
          .createCorrection(
            attendanceRecordId: record.id,
            requestType: 'status_change',
            requestedStatus: requestedStatus,
            reason: reasonCtrl.text.trim(),
          );
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text(
            'Pengajuan koreksi dikirim untuk persetujuan Ketua RT.',
          ),
        ),
      );
      await _loadData();
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(
        context,
      ).showSnackBar(SnackBar(content: Text(e.toString())));
    }
  }

  @override
  Widget build(BuildContext context) {
    final currentUserId =
        ref.watch(authRepositoryProvider)?.valueOrNull?['id']?.toString() ?? '';

    return Scaffold(
      appBar: AppBar(
        title: const Text('Absensi Keamanan'),
        bottom: TabBar(
          controller: _tabController,
          tabs: const [
            Tab(text: 'Absen & Jadwal'),
            Tab(text: 'Riwayat & Koreksi'),
          ],
        ),
        actions: [
          IconButton(
            tooltip: 'Muat Ulang',
            onPressed: _loadData,
            icon: const Icon(Icons.refresh),
          ),
        ],
      ),
      body: _loading
          ? const Center(child: CircularProgressIndicator())
          : _error != null
          ? Center(
              child: Padding(
                padding: const EdgeInsets.all(24),
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    const Icon(
                      Icons.error_outline,
                      color: AppColors.danger,
                      size: 48,
                    ),
                    const SizedBox(height: 12),
                    Text(_error!, textAlign: TextAlign.center),
                    const SizedBox(height: 16),
                    ElevatedButton(
                      onPressed: _loadData,
                      child: const Text('Coba Lagi'),
                    ),
                  ],
                ),
              ),
            )
          : TabBarView(
              controller: _tabController,
              children: [
                RefreshIndicator(
                  onRefresh: _loadData,
                  child: _buildAbsenAndScheduleTab(currentUserId),
                ),
                RefreshIndicator(
                  onRefresh: _loadData,
                  child: _buildHistoryAndCorrectionTab(),
                ),
              ],
            ),
    );
  }

  Widget _buildAbsenAndScheduleTab(String currentUserId) {
    final overview = _overview;
    final currentSchedule = overview?.currentSchedule;
    final currentRecord = overview?.currentRecord;
    final canCheckOut =
        currentRecord != null &&
        currentRecord.checkedInAt != null &&
        currentRecord.checkedOutAt == null &&
        (currentRecord.status == 'hadir' ||
            currentRecord.status == 'terlambat');
    final isDoneToday =
        currentRecord != null && currentRecord.status == 'sudah_absen_pulang';

    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
          // Today Shift Card + QR Action
          Card(
            shape: RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(14),
            ),
            child: Padding(
              padding: const EdgeInsets.all(16),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    mainAxisAlignment: MainAxisAlignment.spaceBetween,
                    children: [
                      const Text(
                        'Shift Saat Ini',
                        style: TextStyle(
                          fontSize: 16,
                          fontWeight: FontWeight.bold,
                        ),
                      ),
                      if (currentRecord != null)
                        AttendanceStatusBadge(
                          statusCode: currentRecord.status,
                          statusLabel: currentRecord.statusLabel,
                          fontSize: 12,
                        ),
                    ],
                  ),
                  const SizedBox(height: 10),
                  if (currentSchedule == null)
                    const Text(
                      'Tidak ada shift aktif saat ini. Periksa jadwal mendatang di bawah.',
                      style: TextStyle(color: Colors.grey),
                    )
                  else ...[
                    Text(
                      currentSchedule.shiftDate.isNotEmpty
                          ? '${currentSchedule.shiftName} · ${currentSchedule.shiftDate}'
                          : currentSchedule.shiftName,
                      style: const TextStyle(
                        fontSize: 15,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                    const SizedBox(height: 4),
                    Text(
                      'Jam Tugas: ${currentSchedule.startTime.length >= 5 ? currentSchedule.startTime.substring(0, 5) : currentSchedule.startTime} - ${currentSchedule.endTime.length >= 5 ? currentSchedule.endTime.substring(0, 5) : currentSchedule.endTime} WIB',
                    ),
                    if (currentRecord != null) ...[
                      const SizedBox(height: 8),
                      Row(
                        children: [
                          Expanded(
                            child: Text(
                              'Masuk: ${_formatTime(currentRecord.checkedInAt)}',
                            ),
                          ),
                          Expanded(
                            child: Text(
                              'Pulang: ${_formatTime(currentRecord.checkedOutAt)}',
                            ),
                          ),
                        ],
                      ),
                    ],
                    const SizedBox(height: 14),
                    if (_attendanceSettings?.isGps == true)
                      _buildGpsStatusAndActionPanel(
                        isDoneToday: isDoneToday,
                        canCheckOut: canCheckOut,
                        shiftConfigId: currentSchedule.shiftConfigId,
                      )
                    else if (!isDoneToday)
                      SizedBox(
                        width: double.infinity,
                        child: ElevatedButton.icon(
                          key: const Key('qr_attendance_action_button'),
                          onPressed: () => _openScanner(
                            actionMode: canCheckOut ? 'check_out' : 'auto',
                            shiftConfigId: currentSchedule.shiftConfigId,
                          ),
                          icon: const Icon(Icons.qr_code_scanner),
                          label: Text(
                            canCheckOut
                                ? 'Scan QR untuk Check-Out'
                                : 'Scan QR untuk Check-In',
                          ),
                          style: ElevatedButton.styleFrom(
                            backgroundColor: canCheckOut
                                ? AppColors.warning
                                : AppColors.accent,
                            foregroundColor: Colors.white,
                            padding: const EdgeInsets.symmetric(vertical: 12),
                          ),
                        ),
                      )
                    else
                      const Row(
                        children: [
                          Icon(Icons.check_circle, color: AppColors.success),
                          SizedBox(width: 8),
                          Text('Absensi shift ini telah selesai.'),
                        ],
                      ),
                  ],
                ],
              ),
            ),
          ),
          const SizedBox(height: 16),

          // Buku Tamu entry point — ONLY visible in GPS attendance mode.
          // Backend `fetchGuestBookAccess()` is the sole source of truth for active-duty state.
          if (_attendanceSettings?.isGps == true) ...[
            _buildGpsGuestBookCard(),
            const SizedBox(height: 16),
          ],

          // Dynamic Occurrences [-1, H, +1, +2]
          if ((overview?.occurrences ?? []).isNotEmpty) ...[
            const Text(
              'Jadwal Shift (Kemarin, Hari Ini, Besok, Lusa)',
              style: TextStyle(fontSize: 15, fontWeight: FontWeight.bold),
            ),
            const SizedBox(height: 8),
            ...overview!.occurrences.map((occ) {
              return Card(
                margin: const EdgeInsets.only(bottom: 8),
                child: Padding(
                  padding: const EdgeInsets.all(12),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Row(
                        mainAxisAlignment: MainAxisAlignment.spaceBetween,
                        children: [
                          Text(
                            _dateLabelText(
                              occ.dateLabel,
                              occ.dateLabelId,
                              occ.shiftDate,
                            ),
                            style: const TextStyle(fontWeight: FontWeight.w600),
                          ),
                          AttendanceStatusBadge(
                            statusCode: occ.status,
                            statusLabel: occ.statusLabel,
                            fontSize: 12,
                          ),
                        ],
                      ),
                      const SizedBox(height: 4),
                      Text(
                        occ.crossesMidnight
                            ? '${occ.shiftName} (Lintas Tengah Malam)'
                            : occ.shiftName,
                        style: const TextStyle(fontSize: 14),
                      ),
                      const SizedBox(height: 2),
                      Text(
                        'Jam Tugas: ${occ.startTime.length >= 5 ? occ.startTime.substring(0, 5) : occ.startTime} - ${occ.endTime.length >= 5 ? occ.endTime.substring(0, 5) : occ.endTime} WIB',
                        style:
                            const TextStyle(fontSize: 12, color: Colors.grey),
                      ),
                      if (occ.checkedInAt != null ||
                          occ.checkedOutAt != null) ...[
                        const SizedBox(height: 4),
                        Text(
                          'Masuk: ${_formatTime(occ.checkedInAt)} | Pulang: ${_formatTime(occ.checkedOutAt)}',
                          style: const TextStyle(fontSize: 12),
                        ),
                      ],
                      if (occ.canCheckIn || occ.canCheckOut) ...[
                        const SizedBox(height: 8),
                        SizedBox(
                          width: double.infinity,
                          child: _attendanceSettings?.isGps == true
                              ? ElevatedButton.icon(
                                  onPressed: _gpsSubmitting
                                      ? null
                                      : () => _submitGpsAttendance(
                                          actionMode: occ.canCheckOut
                                              ? 'check_out'
                                              : 'check_in',
                                          shiftConfigId: occ.shiftConfigId,
                                        ),
                                  icon: const Icon(Icons.my_location, size: 18),
                                  label: Text(
                                    occ.canCheckOut
                                        ? 'Absen Pulang (GPS)'
                                        : 'Absen Masuk (GPS)',
                                  ),
                                  style: ElevatedButton.styleFrom(
                                    backgroundColor: occ.canCheckOut
                                        ? AppColors.warning
                                        : AppColors.accent,
                                    foregroundColor: Colors.white,
                                    padding: const EdgeInsets.symmetric(
                                      vertical: 8,
                                    ),
                                  ),
                                )
                              : ElevatedButton.icon(
                                  onPressed: () => _openScanner(
                                    actionMode: occ.canCheckOut
                                        ? 'check_out'
                                        : 'check_in',
                                    shiftConfigId: occ.shiftConfigId,
                                  ),
                                  icon: const Icon(
                                    Icons.qr_code_scanner,
                                    size: 18,
                                  ),
                                  label: Text(
                                    occ.canCheckOut
                                        ? 'Scan QR untuk Check-Out'
                                        : 'Scan QR untuk Check-In',
                                  ),
                                  style: ElevatedButton.styleFrom(
                                    backgroundColor: occ.canCheckOut
                                        ? AppColors.warning
                                        : AppColors.accent,
                                    foregroundColor: Colors.white,
                                    padding: const EdgeInsets.symmetric(
                                      vertical: 8,
                                    ),
                                  ),
                                ),
                        ),
                      ],
                    ],
                  ),
                ),
              );
            }),
            const SizedBox(height: 16),
          ],

          // Incoming Swap Requests for Target
          if (_swaps.isNotEmpty) ...[
            const Text(
              'Permintaan Tukar Shift',
              style: TextStyle(fontSize: 15, fontWeight: FontWeight.bold),
            ),
            const SizedBox(height: 8),
            ..._swaps.map((sw) {
              final canRespondTarget =
                  sw.status == 'pending_target' &&
                  sw.targetUserId == currentUserId;
              return Card(
                margin: const EdgeInsets.only(bottom: 10),
                child: Padding(
                  padding: const EdgeInsets.all(12),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        '${sw.requesterName} (${sw.requesterShiftDate} · ${sw.requesterShiftName}) ↔ ${sw.targetName} (${sw.targetShiftDate} · ${sw.targetShiftName})',
                        style: const TextStyle(fontWeight: FontWeight.w600),
                      ),
                      const SizedBox(height: 4),
                      Text('Alasan: ${sw.reason}'),
                      const SizedBox(height: 4),
                      Text(
                        'Status: ${sw.status}',
                        style: const TextStyle(
                          fontSize: 12,
                          color: Colors.grey,
                        ),
                      ),
                      if (canRespondTarget) ...[
                        const SizedBox(height: 8),
                        Row(
                          mainAxisAlignment: MainAxisAlignment.end,
                          children: [
                            ElevatedButton(
                              onPressed: () => _respondSwap(sw, false),
                              style: ElevatedButton.styleFrom(
                                backgroundColor: AppColors.danger,
                                foregroundColor: Colors.white,
                                elevation: 0,
                                shape: RoundedRectangleBorder(
                                  borderRadius: BorderRadius.circular(AppRadius.base),
                                ),
                              ),
                              child: const Text('Tolak'),
                            ),
                            const SizedBox(width: 8),
                            ElevatedButton(
                              onPressed: () => _respondSwap(sw, true),
                              style: ElevatedButton.styleFrom(
                                backgroundColor: AppColors.success,
                                foregroundColor: Colors.white,
                                shape: RoundedRectangleBorder(
                                  borderRadius: BorderRadius.circular(AppRadius.base),
                                ),
                              ),
                              child: const Text('Setujui Tukar'),
                            ),
                          ],
                        ),
                      ],
                    ],
                  ),
                ),
              );
            }),
            const SizedBox(height: 12),
          ],

          // Upcoming Shifts
          const Text(
            'Jadwal Shift Mendatang',
            style: TextStyle(fontSize: 15, fontWeight: FontWeight.bold),
          ),
          const SizedBox(height: 8),
          if ((overview?.upcomingShifts ?? []).isEmpty)
            const Card(
              child: Padding(
                padding: EdgeInsets.all(16),
                child: Text('Belum ada jadwal mendatang yang ditetapkan.'),
              ),
            )
          else
            ...overview!.upcomingShifts.map(
              (s) => Card(
                margin: const EdgeInsets.only(bottom: 8),
                child: ListTile(
                  leading: const Icon(Icons.calendar_today_outlined),
                  title: Text(
                    s.shiftDate.isNotEmpty
                        ? '${s.shiftDate} · ${s.shiftName}'
                        : s.shiftName,
                  ),
                  subtitle: Text(
                    '${s.startTime.length >= 5 ? s.startTime.substring(0, 5) : s.startTime} - ${s.endTime.length >= 5 ? s.endTime.substring(0, 5) : s.endTime} WIB',
                  ),
                  trailing: TextButton.icon(
                    onPressed: () => _openSwapDialog(s),
                    icon: const Icon(Icons.swap_horiz, size: 18),
                    label: const Text('Tukar'),
                  ),
                ),
              ),
            ),
        ],
      );
  }

  Widget _buildGpsGuestBookCard() {
    final access = _guestBookAccess;
    final canOpen = access != null && access.canAccess && access.isOnDuty;
    final subtitle = canOpen
        ? 'Anda sedang aktif jaga. Anda dapat mengakses dan mencatat Buku Tamu.'
        : (access != null && access.message.isNotEmpty
              ? access.message
              : 'Lakukan Check-In GPS terlebih dahulu untuk mengakses Buku Tamu.');

    return Card(
      key: const Key('gps_guest_book_card'),
      child: Padding(
        padding: const EdgeInsets.all(14),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(
                  Icons.menu_book_outlined,
                  color: canOpen ? AppColors.success : Colors.grey[600],
                ),
                const SizedBox(width: 8),
                const Expanded(
                  child: Text(
                    'Buku Tamu',
                    style: TextStyle(fontSize: 15, fontWeight: FontWeight.bold),
                  ),
                ),
                Container(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 8,
                    vertical: 3,
                  ),
                  decoration: BoxDecoration(
                    color: canOpen
                        ? AppColors.success.withValues(alpha: 0.14)
                        : Colors.orange.withValues(alpha: 0.14),
                    borderRadius: BorderRadius.circular(12),
                  ),
                  child: Text(
                    canOpen ? 'Aktif Jaga' : 'Belum Aktif Jaga',
                    style: TextStyle(
                      fontSize: 11,
                      fontWeight: FontWeight.w600,
                      color: canOpen ? AppColors.success : Colors.orange[800],
                    ),
                  ),
                ),
              ],
            ),
            const SizedBox(height: 8),
            Text(
              subtitle,
              style: TextStyle(fontSize: 12.5, color: Colors.grey[700]),
            ),
            const SizedBox(height: 12),
            SizedBox(
              width: double.infinity,
              child: ElevatedButton.icon(
                key: const Key('open_gps_guest_book_button'),
                onPressed: canOpen
                    ? () async {
                        await Navigator.of(context).push(
                          MaterialPageRoute<void>(
                            builder: (_) => const SecurityGuestBookScreen(),
                          ),
                        );
                        if (mounted) {
                          await _loadData();
                        }
                      }
                    : null,
                icon: const Icon(Icons.menu_book, size: 18),
                label: const Text('Buka Buku Tamu'),
                style: ElevatedButton.styleFrom(
                  backgroundColor: AppColors.accent,
                  foregroundColor: Colors.white,
                  padding: const EdgeInsets.symmetric(vertical: 10),
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildHistoryAndCorrectionTab() {
    final occurrences = _overview?.occurrences ?? [];
    final eligibleOccurrences = occurrences
        .where((o) => o.dateLabel == 'kemarin' || o.dateLabel == 'hari_ini')
        .toList();
    final history = [...?_overview?.recentHistory]
      ..sort(compareAttendanceRecency);
    return ListView(
      padding: const EdgeInsets.all(16),
      children: [
        if (eligibleOccurrences.isNotEmpty) ...[
          const Text(
            'Pelaksanaan Shift (Kemarin & Hari Ini)',
            style: TextStyle(fontSize: 15, fontWeight: FontWeight.bold),
          ),
          const SizedBox(height: 8),
          ...eligibleOccurrences.map((occ) {
            return Card(
              margin: const EdgeInsets.only(bottom: 8),
              child: Padding(
                padding: const EdgeInsets.all(12),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      mainAxisAlignment: MainAxisAlignment.spaceBetween,
                      children: [
                        Expanded(
                          child: Text(
                            '${_dateLabelText(occ.dateLabel, occ.dateLabelId, occ.shiftDate)} · ${occ.shiftName}',
                            style: const TextStyle(fontWeight: FontWeight.w600),
                          ),
                        ),
                        AttendanceStatusBadge(
                          statusCode: occ.status,
                          statusLabel: occ.statusLabel,
                        ),
                      ],
                    ),
                    const SizedBox(height: 4),
                    Text(
                      'Jam Tugas: ${occ.startTime.length >= 5 ? occ.startTime.substring(0, 5) : occ.startTime} - ${occ.endTime.length >= 5 ? occ.endTime.substring(0, 5) : occ.endTime} WIB',
                      style: const TextStyle(fontSize: 12, color: Colors.grey),
                    ),
                    if (occ.checkedInAt != null ||
                        occ.checkedOutAt != null) ...[
                      const SizedBox(height: 2),
                      Text(
                        'Masuk: ${_formatTime(occ.checkedInAt)} | Pulang: ${_formatTime(occ.checkedOutAt)}',
                        style: const TextStyle(fontSize: 12),
                      ),
                    ],
                    if (occ.canCorrect) ...[
                      const SizedBox(height: 6),
                      Align(
                        alignment: Alignment.centerRight,
                        child: TextButton.icon(
                          onPressed: () => _openOccurrenceCorrectionDialog(occ),
                          icon: const Icon(Icons.edit_calendar, size: 16),
                          label: const Text('Ajukan Koreksi'),
                        ),
                      ),
                    ],
                  ],
                ),
              ),
            );
          }),
          const SizedBox(height: 16),
        ],
        const Text(
          'Riwayat Absensi',
          style: TextStyle(fontSize: 15, fontWeight: FontWeight.bold),
        ),
          const SizedBox(height: 8),
          if (history.isEmpty)
            const Card(
              child: Padding(
                padding: EdgeInsets.all(16),
                child: Text('Belum ada riwayat absensi.'),
              ),
            )
          else
            ...history.map(
              (rec) => Card(
                margin: const EdgeInsets.only(bottom: 8),
                child: ListTile(
                  title: Text('${rec.shiftDate} · ${rec.shiftName}'),
                  subtitle: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      AttendanceStatusBadge(
                        statusCode: rec.status,
                        statusLabel: rec.statusLabel,
                      ),
                      const SizedBox(height: 4),
                      Text(
                        'Masuk: ${_formatTime(rec.checkedInAt)} | Pulang: ${_formatTime(rec.checkedOutAt)}',
                      ),
                    ],
                  ),
                  isThreeLine: true,
                  trailing: TextButton(
                    onPressed: () => _openCorrectionDialog(rec),
                    child: const Text('Koreksi'),
                  ),
                ),
              ),
            ),
          const SizedBox(height: 16),
          const Text(
            'Daftar Pengajuan Koreksi',
            style: TextStyle(fontSize: 15, fontWeight: FontWeight.bold),
          ),
          const SizedBox(height: 8),
          if (_corrections.isEmpty)
            const Card(
              child: Padding(
                padding: EdgeInsets.all(16),
                child: Text('Belum ada pengajuan koreksi absensi.'),
              ),
            )
          else
            ..._corrections.map(
              (c) => Card(
                margin: const EdgeInsets.only(bottom: 8),
                child: ListTile(
                  title: Text('${c.shiftDate} · ${c.shiftName}'),
                  subtitle: Text(
                    'Usulan: ${c.requestedStatus} | Alasan: ${c.reason}\nStatus: ${c.status}${c.decisionNote != null ? ' (${c.decisionNote})' : ''}',
                  ),
                  isThreeLine: true,
                ),
              ),
            ),
        ],
      );
  }

  Widget _buildGpsStatusAndActionPanel({
    required bool isDoneToday,
    required bool canCheckOut,
    required String shiftConfigId,
  }) {
    final settings = _attendanceSettings!;
    final snap = _gpsSnapshot;
    final gpsErr = _gpsError;

    SecurityGpsLocation? matchedLoc;
    double? matchedDist;
    int? matchedEffectiveMaxAcc;
    SecurityGpsLocation? inRadiusAccFailedLoc;
    double? inRadiusAccFailedDist;
    int? inRadiusAccFailedLimit;
    SecurityGpsLocation? nearestLoc;
    double? nearestDist;
    bool inRadiusPreview = false;
    if (snap != null && _activeGpsLocations.isNotEmpty) {
      for (final loc in _activeGpsLocations) {
        if (!loc.isActive) continue;
        final d = haversineDistanceMeters(
          snap.latitude,
          snap.longitude,
          loc.latitude,
          loc.longitude,
        );
        if (nearestDist == null || d < nearestDist) {
          nearestDist = d;
          nearestLoc = loc;
        }
        if (d <= loc.radiusMeters) {
          final effectiveMaxAcc = loc.radiusMeters > settings.maxGpsAccuracyMeters
              ? loc.radiusMeters
              : settings.maxGpsAccuracyMeters;
          if (snap.accuracyMeters <= effectiveMaxAcc) {
            inRadiusPreview = true;
            if (matchedDist == null || d < matchedDist) {
              matchedDist = d;
              matchedLoc = loc;
              matchedEffectiveMaxAcc = effectiveMaxAcc;
            }
          } else if (inRadiusAccFailedDist == null || d < inRadiusAccFailedDist) {
            inRadiusAccFailedDist = d;
            inRadiusAccFailedLoc = loc;
            inRadiusAccFailedLimit = effectiveMaxAcc;
          }
        }
      }
    }
    final displayLoc = inRadiusPreview
        ? matchedLoc
        : (inRadiusAccFailedLoc ?? nearestLoc);
    final displayDist = inRadiusPreview
        ? matchedDist
        : (inRadiusAccFailedDist ?? nearestDist);
    final effectiveAccuracyLimit =
        matchedEffectiveMaxAcc ??
        inRadiusAccFailedLimit ??
        (displayLoc != null && displayLoc.radiusMeters > settings.maxGpsAccuracyMeters
            ? displayLoc.radiusMeters
            : settings.maxGpsAccuracyMeters);

    final accuracyOk =
        snap != null && snap.accuracyMeters <= effectiveAccuracyLimit;

    final mapReferenceLocations = _activeGpsLocations
        .where((loc) => loc.isActive)
        .map((loc) {
          final matched =
              snap != null &&
              haversineDistanceMeters(
                    snap.latitude,
                    snap.longitude,
                    loc.latitude,
                    loc.longitude,
                  ) <=
                  loc.radiusMeters;
          return GpsMapReferenceLocation(
            id: loc.id,
            name: loc.name,
            latitude: loc.latitude,
            longitude: loc.longitude,
            radiusMeters: loc.radiusMeters,
            isActive: loc.isActive,
            isMatched: matched,
          );
        })
        .toList(growable: false);

    final mapDevicePoint = snap != null
        ? GpsMapDevicePoint(
            latitude: snap.latitude,
            longitude: snap.longitude,
            accuracyMeters: snap.accuracyMeters,
            isInsideRadius:
                mapReferenceLocations.isEmpty ? null : inRadiusPreview,
          )
        : null;

    return Column(
      key: const Key('gps_attendance_panel'),
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Container(
          width: double.infinity,
          padding: const EdgeInsets.all(12),
          decoration: BoxDecoration(
            color: AppColors.accent.withValues(alpha: 0.08),
            borderRadius: BorderRadius.circular(AppRadius.sm),
            border: Border.all(
              color: gpsErr != null
                  ? AppColors.danger.withValues(alpha: 0.5)
                  : AppColors.accent.withValues(alpha: 0.3),
            ),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                mainAxisAlignment: MainAxisAlignment.spaceBetween,
                children: [
                  const Row(
                    children: [
                      Icon(Icons.gps_fixed, size: 18, color: AppColors.accent),
                      SizedBox(width: 6),
                      Text(
                        'Absensi Lokasi GPS',
                        style: TextStyle(fontWeight: FontWeight.w700),
                      ),
                    ],
                  ),
                  TextButton.icon(
                    onPressed: _gpsAcquiring ? null : _acquireGpsPreview,
                    icon: const Icon(Icons.refresh, size: 16),
                    label: const Text('Perbarui GPS'),
                  ),
                ],
              ),
              if (_gpsAcquiring)
                const Padding(
                  padding: EdgeInsets.symmetric(vertical: 8),
                  child: Row(
                    children: [
                      SizedBox(
                        width: 16,
                        height: 16,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      ),
                      SizedBox(width: 8),
                      Text('Mengambil koordinat GPS...'),
                    ],
                  ),
                )
              else if (gpsErr != null) ...[
                Text(
                  gpsErr.message,
                  style: const TextStyle(color: AppColors.danger, fontSize: 12),
                ),
                if (snap != null && displayLoc != null && displayDist != null)
                  Padding(
                    padding: const EdgeInsets.only(top: 4),
                    child: Text(
                      inRadiusPreview
                          ? 'Status posisi: Dalam radius ${displayLoc.name} (${displayDist.toStringAsFixed(1)} m / ${displayLoc.radiusMeters} m)'
                          : 'Status posisi: Di luar semua radius lokasi aktif (terdekat ${displayLoc.name}: ${displayDist.toStringAsFixed(1)} m / ${displayLoc.radiusMeters} m)',
                      style: TextStyle(
                        fontSize: 12,
                        color: inRadiusPreview
                            ? AppColors.success
                            : AppColors.warning,
                      ),
                    ),
                  ),
                if (gpsErr.kind == GpsFailureKind.serviceDisabled)
                  TextButton(
                    onPressed: () =>
                        ref.read(gpsLocationServiceProvider).openLocationSettings(),
                    child: const Text('Buka Pengaturan Lokasi'),
                  ),
                if (gpsErr.kind == GpsFailureKind.permissionDeniedForever)
                  TextButton(
                    onPressed: () =>
                        ref.read(gpsLocationServiceProvider).openAppSettings(),
                    child: const Text('Buka Pengaturan Aplikasi'),
                  ),
              ] else if (snap != null) ...[
                Text(
                  'Akurasi sinyal GPS: ${snap.accuracyMeters.toStringAsFixed(1)} m (batas efektif ≤ $effectiveAccuracyLimit m, dasar RT ≤ ${settings.maxGpsAccuracyMeters} m)',
                  style: TextStyle(
                    fontSize: 12,
                    color: accuracyOk ? AppColors.success : AppColors.danger,
                    fontWeight: FontWeight.w600,
                  ),
                ),
                if (displayLoc != null && displayDist != null)
                  Text(
                    inRadiusPreview
                        ? 'Dalam radius ${displayLoc.name} (${displayDist.toStringAsFixed(1)} m / ${displayLoc.radiusMeters} m)'
                        : (inRadiusAccFailedLoc != null
                              ? 'Di dalam radius ${inRadiusAccFailedLoc.name} (${inRadiusAccFailedDist!.toStringAsFixed(1)} m / ${inRadiusAccFailedLoc.radiusMeters} m), namun akurasi GPS melampaui batas ${inRadiusAccFailedLimit} m'
                              : 'Di luar semua radius lokasi aktif (terdekat ${displayLoc.name}: ${displayDist.toStringAsFixed(1)} m / ${displayLoc.radiusMeters} m)'),
                    style: TextStyle(
                      fontSize: 12,
                      color: inRadiusPreview
                          ? AppColors.success
                          : (inRadiusAccFailedLoc != null
                                ? AppColors.danger
                                : AppColors.warning),
                    ),
                  )
                else
                  const Text(
                    'Belum ada lokasi GPS aktif pada RT ini.',
                    style: TextStyle(fontSize: 12, color: AppColors.danger),
                  ),
              ] else
                const Text(
                  'Tekan tombol absensi untuk mengambil dan memvalidasi lokasi GPS di server.',
                  style: TextStyle(fontSize: 12, color: Colors.grey),
                ),
              if (mapDevicePoint != null || mapReferenceLocations.isNotEmpty) ...[
                const SizedBox(height: 10),
                GpsLocationMapPreview(
                  devicePosition: mapDevicePoint,
                  referenceLocations: mapReferenceLocations,
                  isLoading:
                      _gpsAcquiring &&
                      mapDevicePoint == null &&
                      mapReferenceLocations.isEmpty,
                  height: 210,
                ),
              ],
            ],
          ),
        ),
        const SizedBox(height: 12),
        if (!isDoneToday)
          SizedBox(
            width: double.infinity,
            child: ElevatedButton.icon(
              key: const Key('gps_attendance_action_button'),
              onPressed: _gpsSubmitting
                  ? null
                  : () => _submitGpsAttendance(
                      actionMode: canCheckOut ? 'check_out' : 'check_in',
                      shiftConfigId: shiftConfigId,
                    ),
              icon: _gpsSubmitting
                  ? const SizedBox(
                      width: 18,
                      height: 18,
                      child: CircularProgressIndicator(
                        strokeWidth: 2,
                        color: Colors.white,
                      ),
                    )
                  : const Icon(Icons.my_location),
              label: Text(
                canCheckOut ? 'Absen Pulang (GPS)' : 'Absen Masuk (GPS)',
              ),
              style: ElevatedButton.styleFrom(
                backgroundColor: canCheckOut
                    ? AppColors.warning
                    : AppColors.accent,
                foregroundColor: Colors.white,
                padding: const EdgeInsets.symmetric(vertical: 12),
              ),
            ),
          )
        else
          const Row(
            children: [
              Icon(Icons.check_circle, color: AppColors.success),
              SizedBox(width: 8),
              Text('Absensi shift ini telah selesai.'),
            ],
          ),
      ],
    );
  }
}
