import 'dart:async';
import 'dart:io';

import 'package:file_saver/file_saver.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:image_picker/image_picker.dart';

import '../utils/guest_visit_duration.dart' as guest_duration;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:intl/intl.dart';

import 'package:social_finance/core/navigators/form_navigation_guard.dart';
import 'package:social_finance/core/utils/permissions.dart';
import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/widgets/app_button.dart';
import 'package:social_finance/core/widgets/authenticated_network_image.dart';

import 'correction_detail_screen.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/notification/data/models/notification_models.dart';
import 'package:social_finance/features/rw/data/rw_providers.dart';
import 'package:social_finance/core/widgets/accent_action_fab.dart';
import 'package:social_finance/core/widgets/menu_app_bar_title.dart';
import '../../data/security_api_client.dart';
import '../../data/security_models.dart';
import '../providers/security_providers.dart';
import '../utils/attendance_order.dart';
import '../widgets/attendance_method_settings_section.dart';
import '../widgets/attendance_status_badge.dart';
import '../widgets/security_dialog_action_row.dart';
import '../widgets/guest_visit_status_badge.dart';
import '../widgets/security_photo_viewer.dart';
import '../widgets/paket_detail_content.dart';

enum SecurityManagementMode {
  full,
  officerPatrol,
  officerPaket,
  managePatrol,
  managePaket,
}

enum _SecurityTopTab { kelola, absensi, perangkat, patroli, paket }

class SecurityManagementScreen extends ConsumerStatefulWidget {
  final int? initialTopTabIndex;
  final SecurityManagementMode mode;
  final String? initialSubTab;
  final String? targetId;

  const SecurityManagementScreen({
    super.key,
    this.initialTopTabIndex,
    this.mode = SecurityManagementMode.full,
    this.initialSubTab,
    this.targetId,
  });

  @override
  ConsumerState<SecurityManagementScreen> createState() =>
      _SecurityManagementScreenState();
}

class _PaketItemDraft {
  final TextEditingController courierCtrl = TextEditingController();
  final TextEditingController resiCtrl = TextEditingController();
  final TextEditingController descCtrl = TextEditingController();
  XFile? photo;

  void dispose() {
    courierCtrl.dispose();
    resiCtrl.dispose();
    descCtrl.dispose();
  }
}

class _SecurityManagementScreenState
    extends ConsumerState<SecurityManagementScreen>
    with TickerProviderStateMixin, WidgetsBindingObserver {
  late TabController _topTabs;
  late List<_SecurityTopTab> _visibleTopTabs;
  late final TabController _kelolaTabs;
  late final TabController _absensiTabs;
  late final TabController _patroliTabs;
  late final TabController _paketTabs;
  bool _loading = true;
  String? _error;
  List<SecurityOfficer> _officers = [];
  List<ShiftConfig> _shifts = [];
  List<SecuritySchedule> _schedules = [];
  List<AttendanceRecord> _attendance = [];
  List<AttendanceCorrection> _corrections = [];
  List<SecurityDevice> _devices = [];
  List<GuestBookEntry> _guests = [];
  int _guestPage = 1;
  int _guestTotal = 0;
  Timer? _guestDebounce;
  Timer? _guestTicker;
  String _guestSearch = '';
  String _attendanceStatus = '';
  String? _officerFilter;
  DateTimeRange? _period;

  // Patrol state
  List<PatrolTemplate> _patrolTemplates = [];
  List<PatrolBundle> _patrolBundles = [];
  final Map<String, XFile> _patrolPhotos = {};
  final _patrolNotesCtrl = TextEditingController();
  bool _submittingPatrol = false;

  // Paket state
  List<PaketReport> _paketReports = [];
  List<MaskedWargaSearchResult> _wargaResults = [];
  MaskedWargaSearchResult? _selectedWarga;
  final _wargaSearchCtrl = TextEditingController();
  Timer? _wargaSearchDebounce;
  bool _searchingWarga = false;
  final List<_PaketItemDraft> _paketDraftItems = [_PaketItemDraft()];
  bool _submittingPaket = false;
  String _paketFilterStatus = '';
  bool _exportingPaket = false;

  Map<String, dynamic>? get _user =>
      ref.read(authRepositoryProvider)?.valueOrNull;
  bool get _isHumas => isHumasUser(_user);
  bool get _isKetuaRt => isKetuaRTUser(_user);
  bool get _useSimplifiedPaketList =>
      widget.mode == SecurityManagementMode.managePaket || _isKetuaRt;

  List<_SecurityTopTab> _computeVisibleTopTabs(Map<String, dynamic>? user) {
    if (isHumasUser(user)) {
      // Humas: Patroli is in Main Menu PATROLI; Paket is strictly hidden.
      return const [
        _SecurityTopTab.kelola,
        _SecurityTopTab.absensi,
        _SecurityTopTab.perangkat,
      ];
    }
    if (isKetuaRTUser(user)) {
      // Ketua RT: Patroli and Paket are in Main Menu; KEAMANAN shows Kelola/Absensi/Perangkat only.
      return const [
        _SecurityTopTab.kelola,
        _SecurityTopTab.absensi,
        _SecurityTopTab.perangkat,
      ];
    }
    return const [
      _SecurityTopTab.kelola,
      _SecurityTopTab.absensi,
      _SecurityTopTab.perangkat,
      _SecurityTopTab.patroli,
      _SecurityTopTab.paket,
    ];
  }

  _SecurityTopTab get _activeTopTab =>
      _visibleTopTabs[_topTabs.index.clamp(0, _visibleTopTabs.length - 1)];

  int _resolveInitialTopTabIndex(List<_SecurityTopTab> visibleTabs) {
    final desired = switch (widget.mode) {
      SecurityManagementMode.officerPatrol ||
      SecurityManagementMode.managePatrol => _SecurityTopTab.patroli,
      SecurityManagementMode.officerPaket ||
      SecurityManagementMode.managePaket => _SecurityTopTab.paket,
      SecurityManagementMode.full => switch (widget.initialTopTabIndex ?? 0) {
        1 => _SecurityTopTab.absensi,
        2 => _SecurityTopTab.perangkat,
        3 => _SecurityTopTab.patroli,
        4 => _SecurityTopTab.paket,
        _ => _SecurityTopTab.kelola,
      },
    };
    final idx = visibleTabs.indexOf(desired);
    return idx >= 0 ? idx : 0;
  }

  Future<void> _onTopTabsChanged() async {
    if (_revertingTab) return;
    if (!_topTabs.indexIsChanging && mounted) {
      final targetIdx = _topTabs.index;
      if (targetIdx != _lastTopTabIndex) {
        final prevTab =
            _visibleTopTabs[_lastTopTabIndex.clamp(
              0,
              _visibleTopTabs.length - 1,
            )];
        final leavingDirtyPatrol =
            prevTab == _SecurityTopTab.patroli &&
            (_isPatrolFormDirty || _submittingPatrol);
        final leavingDirtyPaket =
            prevTab == _SecurityTopTab.paket &&
            (_isPaketFormDirty || _submittingPaket);
        if (leavingDirtyPatrol || leavingDirtyPaket) {
          _revertingTab = true;
          _topTabs.index = _lastTopTabIndex;
          _revertingTab = false;
          final allow = await FormNavigationGuard.confirmTabChange(
            context,
            isDirty: leavingDirtyPatrol
                ? _isPatrolFormDirty
                : _isPaketFormDirty,
            isSaving: leavingDirtyPatrol ? _submittingPatrol : _submittingPaket,
          );
          if (!mounted || !allow) return;
          _revertingTab = true;
          _lastTopTabIndex = targetIdx;
          _topTabs.animateTo(targetIdx);
          _revertingTab = false;
        } else {
          _lastTopTabIndex = targetIdx;
        }
      }
    }
    if (mounted) setState(() {});
    if (!_topTabs.indexIsChanging && mounted) {
      final tab = _activeTopTab;
      if (tab == _SecurityTopTab.patroli) {
        ref.read(securityApiClientProvider).markReadReceipt(domain: 'patrol');
        ref.invalidate(securityAlertsDataProvider);
        _reloadPatrolTemplates();
        _reloadPatrolBundles();
      } else if (tab == _SecurityTopTab.paket) {
        ref.read(securityApiClientProvider).markReadReceipt(domain: 'paket');
        ref.invalidate(securityAlertsDataProvider);
        _reloadPaketReports();
      } else if (tab == _SecurityTopTab.absensi && _absensiTabs.index == 1) {
        ref
            .read(securityApiClientProvider)
            .markReadReceipt(domain: 'correction');
        ref.invalidate(securityAlertsDataProvider);
        _loadData();
      } else {
        _loadData();
      }
    }
  }

  bool get _canWrite => userHasPermission(_user, 'security.schedule.write');
  bool get _canManageDevices =>
      userHasPermission(_user, 'security.device.manage');
  bool get _canDecide => userHasPermission(_user, 'security.correction');
  bool get _canGuestRead => userHasPermission(_user, 'security.guest_book');
  bool get _canManageTemplates =>
      userHasPermission(_user, 'patrol.template.manage');
  bool get _canPatrolRead =>
      userHasPermission(_user, 'patrol.read') ||
      userHasPermission(_user, 'patrol.create');
  bool get _canPatrolWrite => userHasPermission(_user, 'patrol.create');
  bool get _canPaketRead =>
      userHasPermission(_user, 'paket.read') ||
      userHasPermission(_user, 'paket.create');
  bool get _canPaketWrite => userHasPermission(_user, 'paket.create');
  bool get _canPaketStatusChange =>
      userHasPermission(_user, 'paket.status_change');
  bool _refreshing = false;
  bool _targetDialogOpened = false;

  FormGuardRegistration? _guardReg;
  int _lastTopTabIndex = 0;
  int _lastPatroliSubTabIndex = 0;
  int _lastPaketSubTabIndex = 0;
  bool _revertingTab = false;

  String get _routePath => switch (widget.mode) {
    SecurityManagementMode.officerPatrol ||
    SecurityManagementMode.managePatrol => '/home/patroli',
    SecurityManagementMode.officerPaket ||
    SecurityManagementMode.managePaket => '/home/paket',
    SecurityManagementMode.full => '/home/security-management',
  };

  bool get _isPatrolFormDirty =>
      _patrolPhotos.isNotEmpty || _patrolNotesCtrl.text.isNotEmpty;

  bool get _isPaketFormDirty =>
      _selectedWarga != null ||
      _paketDraftItems.length > 1 ||
      _paketDraftItems.any(
        (item) =>
            item.courierCtrl.text.isNotEmpty ||
            item.resiCtrl.text.isNotEmpty ||
            item.descCtrl.text.isNotEmpty ||
            item.photo != null,
      );

  bool get _isInlineFormDirty => switch (widget.mode) {
    SecurityManagementMode.officerPatrol => _isPatrolFormDirty,
    SecurityManagementMode.officerPaket => _isPaketFormDirty,
    SecurityManagementMode.managePatrol ||
    SecurityManagementMode.managePaket => false,
    SecurityManagementMode.full => _isPatrolFormDirty || _isPaketFormDirty,
  };

  bool get _isInlineFormSaving => _submittingPatrol || _submittingPaket;

  Future<bool> _guardSubTabChange({
    required TabController controller,
    required int previousIndex,
    required bool isDirty,
    required bool isSaving,
    required void Function(int) onConfirmedIndex,
  }) async {
    final targetIndex = controller.index;
    if (targetIndex == previousIndex) return false;
    if (previousIndex == 0 && (isDirty || isSaving)) {
      _revertingTab = true;
      controller.index = previousIndex;
      _revertingTab = false;
      final allow = await FormNavigationGuard.confirmTabChange(
        context,
        isDirty: isDirty,
        isSaving: isSaving,
      );
      if (!mounted || !allow) return false;
      _revertingTab = true;
      onConfirmedIndex(targetIndex);
      controller.animateTo(targetIndex);
      _revertingTab = false;
      return true;
    }
    onConfirmedIndex(targetIndex);
    return true;
  }

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _visibleTopTabs = _computeVisibleTopTabs(_user);
    if (_useSimplifiedPaketList) {
      _paketFilterStatus = 'dititipkan';
    }
    final initialIndex = _resolveInitialTopTabIndex(_visibleTopTabs);
    _lastTopTabIndex = initialIndex;
    _topTabs = TabController(
      length: _visibleTopTabs.length,
      vsync: this,
      initialIndex: initialIndex,
    );
    _topTabs.addListener(_onTopTabsChanged);
    _kelolaTabs = TabController(length: 3, vsync: this);
    int absensiSubIndex = 0;
    if (widget.initialSubTab == 'corrections' ||
        widget.initialSubTab == 'koreksi') {
      absensiSubIndex = 1;
    }
    _absensiTabs = TabController(
      length: 2,
      vsync: this,
      initialIndex: absensiSubIndex,
    );
    int patrolSubIndex = 0;
    if (widget.initialSubTab == 'history' ||
        widget.initialSubTab == 'riwayat') {
      patrolSubIndex = 1;
    }
    _lastPatroliSubTabIndex = patrolSubIndex;
    _patroliTabs = TabController(
      length: 2,
      vsync: this,
      initialIndex: patrolSubIndex,
    );
    int paketSubIndex = 0;
    if (widget.initialSubTab == 'list' || widget.initialSubTab == 'daftar') {
      paketSubIndex = 1;
    }
    _lastPaketSubTabIndex = paketSubIndex;
    _paketTabs = TabController(
      length: 2,
      vsync: this,
      initialIndex: paketSubIndex,
    );
    _guardReg = FormNavigationGuard.register(
      _routePath,
      isDirty: () => _isInlineFormDirty,
      isSaving: () => _isInlineFormSaving,
    );
    for (final ctrl in [_kelolaTabs, _absensiTabs, _patroliTabs, _paketTabs]) {
      ctrl.addListener(() async {
        if (_revertingTab) return;
        if (!ctrl.indexIsChanging && mounted) {
          if (ctrl == _patroliTabs && _canPatrolWrite && !_canManageTemplates) {
            final moved = await _guardSubTabChange(
              controller: _patroliTabs,
              previousIndex: _lastPatroliSubTabIndex,
              isDirty: _isPatrolFormDirty,
              isSaving: _submittingPatrol,
              onConfirmedIndex: (idx) => _lastPatroliSubTabIndex = idx,
            );
            if (!moved || !mounted) return;
          } else if (ctrl == _patroliTabs) {
            _lastPatroliSubTabIndex = _patroliTabs.index;
          }
          if (ctrl == _paketTabs &&
              _canPaketWrite &&
              !_useSimplifiedPaketList) {
            final moved = await _guardSubTabChange(
              controller: _paketTabs,
              previousIndex: _lastPaketSubTabIndex,
              isDirty: _isPaketFormDirty,
              isSaving: _submittingPaket,
              onConfirmedIndex: (idx) => _lastPaketSubTabIndex = idx,
            );
            if (!moved || !mounted) return;
          } else if (ctrl == _paketTabs) {
            _lastPaketSubTabIndex = _paketTabs.index;
          }
        }
        if (mounted) setState(() {});
        if (!ctrl.indexIsChanging && mounted) {
          if (ctrl == _paketTabs) {
            if (_paketTabs.index == 1) {
              ref
                  .read(securityApiClientProvider)
                  .markReadReceipt(domain: 'paket');
              ref.invalidate(securityAlertsDataProvider);
              _reloadPaketReports();
            }
          } else {
            if (_activeTopTab == _SecurityTopTab.absensi &&
                _absensiTabs.index == 1) {
              ref
                  .read(securityApiClientProvider)
                  .markReadReceipt(domain: 'correction');
              ref.invalidate(securityAlertsDataProvider);
            }
            _loadData();
          }
        }
      });
    }
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final isPatrolStart =
          widget.mode == SecurityManagementMode.officerPatrol ||
          widget.mode == SecurityManagementMode.managePatrol ||
          (widget.mode == SecurityManagementMode.full &&
              _activeTopTab == _SecurityTopTab.patroli);
      final isPaketStart =
          widget.mode == SecurityManagementMode.officerPaket ||
          widget.mode == SecurityManagementMode.managePaket ||
          (widget.mode == SecurityManagementMode.full &&
              _activeTopTab == _SecurityTopTab.paket);
      if (isPatrolStart) {
        ref.read(securityApiClientProvider).markReadReceipt(domain: 'patrol');
        ref.invalidate(securityAlertsDataProvider);
        _reloadPatrolTemplates();
        _reloadPatrolBundles();
      } else if (isPaketStart) {
        ref.read(securityApiClientProvider).markReadReceipt(domain: 'paket');
        ref.invalidate(securityAlertsDataProvider);
        _reloadPaketReports();
      }
      _loadData();
    });
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) {
      _ensureGuestTicker();
    } else if (state == AppLifecycleState.paused ||
        state == AppLifecycleState.inactive ||
        state == AppLifecycleState.detached ||
        state == AppLifecycleState.hidden) {
      _guestTicker?.cancel();
      _guestTicker = null;
    }
  }

  @override
  void dispose() {
    FormNavigationGuard.unregister(_routePath, registration: _guardReg);
    WidgetsBinding.instance.removeObserver(this);
    _topTabs.removeListener(_onTopTabsChanged);
    _topTabs.dispose();
    _kelolaTabs.dispose();
    _absensiTabs.dispose();
    _patroliTabs.dispose();
    _paketTabs.dispose();
    _patrolNotesCtrl.dispose();
    _wargaSearchCtrl.dispose();
    _wargaSearchDebounce?.cancel();
    for (final item in _paketDraftItems) {
      item.dispose();
    }
    _guestDebounce?.cancel();
    _guestTicker?.cancel();
    _guestTicker = null;
    super.dispose();
  }

  /// Menjalankan reload secara terbatas (mencegah refresh ganda).
  Future<void> _guardedRefresh(Future<void> Function() reload) async {
    if (_refreshing) return;
    _refreshing = true;
    try {
      await reload();
    } finally {
      _refreshing = false;
    }
  }

  void _showRefreshError(Object error) {
    if (!mounted) return;
    ScaffoldMessenger.of(
      context,
    ).showSnackBar(SnackBar(content: Text('Gagal memuat ulang: $error')));
  }

  Future<void> _reloadAttendance() async {
    final api = ref.read(securityApiClientProvider);
    final canReadSchedules =
        userHasPermission(_user, 'security.schedule.read') || _canWrite;
    if (!canReadSchedules) {
      _showRefreshError('Anda tidak memiliki izin memuat data absensi.');
      return;
    }
    try {
      final period = _period;
      final attendance = await api.listManagerAttendance(
        dateFrom: period == null
            ? null
            : DateFormat('yyyy-MM-dd').format(period.start),
        dateTo: period == null
            ? null
            : DateFormat('yyyy-MM-dd').format(period.end),
        userId: _officerFilter,
        status: _attendanceStatus.isEmpty ? null : _attendanceStatus,
      );
      final sortedAttendance = [...attendance]..sort(compareAttendanceRecency);
      final officers = await api.listManagerOfficers();
      if (!mounted) return;
      setState(() {
        _attendance = sortedAttendance;
        _officers = officers;
      });
    } catch (e) {
      if (!mounted) return;
      _showRefreshError(e);
    }
  }

  Future<void> _reloadCorrections() async {
    final api = ref.read(securityApiClientProvider);
    final canReadCorrections =
        _canDecide || userHasPermission(_user, 'security.attendance');
    if (!canReadCorrections) {
      _showRefreshError('Anda tidak memiliki izin memuat data koreksi.');
      return;
    }
    try {
      final corrections = await api.listManagerCorrections();
      if (!mounted) return;
      setState(() => _corrections = corrections);
      // Deep link from correction_submitted notification — open detail
      if (widget.targetId != null &&
          widget.targetId!.isNotEmpty &&
          !_targetDialogOpened) {
        final found = corrections
            .where((c) => c.id == widget.targetId)
            .firstOrNull;
        if (found != null) {
          _targetDialogOpened = true;
          WidgetsBinding.instance.addPostFrameCallback((_) {
            if (mounted) {
              Navigator.push(
                context,
                MaterialPageRoute(
                  builder: (_) => CorrectionDetailScreen(correction: found),
                ),
              );
            }
          });
        }
      }
    } catch (e) {
      if (!mounted) return;
      _showRefreshError(e);
    }
  }

  Future<void> _reloadDevices() async {
    if (!_canManageDevices) {
      _showRefreshError('Anda tidak memiliki izin memuat data perangkat.');
      return;
    }
    try {
      final devices = await ref
          .read(securityApiClientProvider)
          .listManagerDevices();
      if (!mounted) return;
      setState(() => _devices = devices);
    } catch (e) {
      if (!mounted) return;
      _showRefreshError(e);
    }
  }

  Future<void> _reloadGuests({int? page}) async {
    if (!_canGuestRead) {
      _showRefreshError('Anda tidak memiliki izin membaca Buku Tamu.');
      return;
    }
    final targetPage = page ?? _guestPage;
    try {
      final result = await ref
          .read(securityApiClientProvider)
          .listManagerGuestBooks(search: _guestSearch, page: targetPage);
      if (!mounted) return;
      final sortedGuests = [...result.data]
        ..sort(compareGuestBookChronological);
      setState(() {
        _guests = sortedGuests;
        _guestTotal = result.total;
        _guestPage = targetPage;
      });
      _ensureGuestTicker();
    } catch (e) {
      if (!mounted) return;
      _showRefreshError(e);
    }
  }

  Future<void> _reloadPatrolTemplates() async {
    try {
      final list = await ref
          .read(securityApiClientProvider)
          .listPatrolTemplates();
      if (!mounted) return;
      setState(() => _patrolTemplates = list);
    } catch (_) {}
  }

  Future<void> _reloadPatrolBundles() async {
    try {
      final list = await ref
          .read(securityApiClientProvider)
          .listPatrolBundles();
      if (!mounted) return;
      setState(() => _patrolBundles = list);
      if (widget.targetId != null &&
          widget.targetId!.isNotEmpty &&
          !_targetDialogOpened) {
        final found = _patrolBundles
            .where((b) => b.id == widget.targetId)
            .firstOrNull;
        if (found != null) {
          _targetDialogOpened = true;
          WidgetsBinding.instance.addPostFrameCallback((_) {
            if (mounted) _viewPatrolPhotos(found);
          });
        }
      }
    } catch (_) {}
  }

  Future<void> _reloadPaketReports() async {
    try {
      final list = await ref.read(securityApiClientProvider).listPaketReports();
      if (!mounted) return;
      setState(() => _paketReports = list);
      if (widget.targetId != null &&
          widget.targetId!.isNotEmpty &&
          !_targetDialogOpened) {
        final found = _paketReports
            .where((r) => r.id == widget.targetId)
            .firstOrNull;
        if (found != null && found.items.isNotEmpty) {
          _targetDialogOpened = true;
          WidgetsBinding.instance.addPostFrameCallback((_) {
            if (mounted) _openPaketDetailModal(found);
          });
        }
      }
    } catch (_) {}
  }

  Future<ImageSource?> _selectImageSource() async {
    return showModalBottomSheet<ImageSource>(
      context: context,
      builder: (ctx) => SafeArea(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            ListTile(
              leading: const Icon(Icons.camera_alt),
              title: const Text('Kamera'),
              onTap: () => Navigator.pop(ctx, ImageSource.camera),
            ),
            ListTile(
              leading: const Icon(Icons.photo_library),
              title: const Text('Galeri'),
              onTap: () => Navigator.pop(ctx, ImageSource.gallery),
            ),
          ],
        ),
      ),
    );
  }

  Future<XFile?> _pickImage(ImageSource source) async {
    try {
      final picker = ImagePicker();
      return await picker.pickImage(
        source: source,
        imageQuality: 75,
        maxWidth: 1200,
        maxHeight: 1200,
      );
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text('Gagal mengambil foto: $e')));
      }
      return null;
    }
  }

  Future<void> _takePatrolPhoto(String templateId) async {
    final file = await _pickImage(ImageSource.camera);
    if (file != null && mounted) {
      setState(() {
        _patrolPhotos[templateId] = file;
      });
    }
  }

  Future<void> _showAddTemplateDialog() async {
    final nameCtrl = TextEditingController();
    final locCtrl = TextEditingController();
    final formKey = GlobalKey<FormState>();
    final snapshot = FormSnapshot({'name': '', 'loc': ''});
    bool isDirty() =>
        snapshot.isDirty({'name': nameCtrl.text, 'loc': locCtrl.text});

    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => GuardedFormModalScope(
        isDirty: isDirty,
        isSaving: () => false,
        popResult: false,
        child: AlertDialog(
          title: const Text('Tambah Titik Kontrol Gang'),
          content: Form(
            key: formKey,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                TextFormField(
                  controller: nameCtrl,
                  decoration: const InputDecoration(
                    labelText: 'Nama Gang',
                    hintText: 'Cth: Gang Mawar 1',
                    border: OutlineInputBorder(),
                    isDense: true,
                  ),
                  validator: (v) => (v == null || v.trim().isEmpty)
                      ? 'Nama gang wajib diisi'
                      : null,
                ),
                const SizedBox(height: 12),
                TextFormField(
                  controller: locCtrl,
                  decoration: const InputDecoration(
                    labelText: 'Label Lokasi / Patokan',
                    hintText: 'Cth: Depan Pos Ronda / Rumah No. 12',
                    border: OutlineInputBorder(),
                    isDense: true,
                  ),
                  validator: (v) => (v == null || v.trim().isEmpty)
                      ? 'Label lokasi wajib diisi'
                      : null,
                ),
              ],
            ),
          ),
          actions: [
            SecurityDialogActionRow(
              cancelKey: const Key('patrol_template_cancel_button'),
              submitKey: const Key('patrol_template_save_button'),
              onCancel: () => FormNavigationGuard.requestModalClose(
                ctx,
                isDirty: isDirty(),
                isSaving: false,
                result: false,
              ),
              onSubmit: () {
                if (formKey.currentState?.validate() == true) {
                  Navigator.pop(ctx, true);
                }
              },
            ),
          ],
        ),
      ),
    );

    if (confirmed == true && mounted) {
      try {
        final api = ref.read(securityApiClientProvider);
        await api.createPatrolTemplate(
          name: nameCtrl.text.trim(),
          locationLabel: locCtrl.text.trim(),
        );
        if (!mounted) return;
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
            content: Text('Titik kontrol gang berhasil ditambahkan.'),
          ),
        );
        await _reloadPatrolTemplates();
      } catch (e) {
        if (!mounted) return;
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text('Gagal menambahkan gang: $e')));
      }
    }
  }

  Future<void> _showEditTemplateDialog(PatrolTemplate t) async {
    final nameCtrl = TextEditingController(text: t.name);
    final locCtrl = TextEditingController(text: t.locationLabel);
    final formKey = GlobalKey<FormState>();
    final snapshot = FormSnapshot({'name': t.name, 'loc': t.locationLabel});
    bool isDirty() =>
        snapshot.isDirty({'name': nameCtrl.text, 'loc': locCtrl.text});

    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => GuardedFormModalScope(
        isDirty: isDirty,
        isSaving: () => false,
        popResult: false,
        child: AlertDialog(
          title: const Text('Ubah Titik Kontrol Gang'),
          content: Form(
            key: formKey,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                TextFormField(
                  controller: nameCtrl,
                  decoration: const InputDecoration(
                    labelText: 'Nama Gang',
                    border: OutlineInputBorder(),
                    isDense: true,
                  ),
                  validator: (v) => (v == null || v.trim().isEmpty)
                      ? 'Nama gang wajib diisi'
                      : null,
                ),
                const SizedBox(height: 12),
                TextFormField(
                  controller: locCtrl,
                  decoration: const InputDecoration(
                    labelText: 'Label Lokasi / Patokan',
                    border: OutlineInputBorder(),
                    isDense: true,
                  ),
                  validator: (v) => (v == null || v.trim().isEmpty)
                      ? 'Label lokasi wajib diisi'
                      : null,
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
                isDirty: isDirty(),
                isSaving: false,
                result: false,
              ),
              child: const Text('Batal'),
            ),
            FilledButton(
              onPressed: () {
                if (formKey.currentState?.validate() == true) {
                  Navigator.pop(ctx, true);
                }
              },
              child: const Text('Simpan Perubahan'),
            ),
          ],
        ),
      ),
    );

    if (confirmed == true && mounted) {
      try {
        final api = ref.read(securityApiClientProvider);
        await api.updatePatrolTemplate(
          t.id,
          name: nameCtrl.text.trim(),
          locationLabel: locCtrl.text.trim(),
        );
        if (!mounted) return;
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(content: Text('Titik kontrol gang berhasil diubah.')),
        );
        await _reloadPatrolTemplates();
      } catch (e) {
        if (!mounted) return;
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text('Gagal mengubah gang: $e')));
      }
    }
  }

  Future<void> _confirmDeleteTemplate(PatrolTemplate t) async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Hapus Titik Kontrol?'),
        content: Text('Apakah Anda yakin ingin menghapus "${t.name}"?'),
        actions: [
          ElevatedButton(
            style: ElevatedButton.styleFrom(
              backgroundColor: AppColors.danger,
              foregroundColor: Colors.white,
              elevation: 0,
            ),
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Batal'),
          ),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: AppColors.danger),
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Hapus'),
          ),
        ],
      ),
    );

    if (confirmed == true && mounted) {
      try {
        final api = ref.read(securityApiClientProvider);
        await api.deletePatrolTemplate(t.id);
        if (!mounted) return;
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(content: Text('Titik kontrol gang berhasil dihapus.')),
        );
        await _reloadPatrolTemplates();
      } catch (e) {
        if (!mounted) return;
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text('Gagal menghapus gang: $e')));
      }
    }
  }

  Widget _patrolTemplatesTab(ThemeData theme) {
    return RefreshIndicator(
      onRefresh: _reloadPatrolTemplates,
      child: ListView(
        padding: const EdgeInsets.all(12),
        children: [
          Card(
            color: AppColors.accent.withValues(alpha: 0.08),
            child: Padding(
              padding: const EdgeInsets.all(12),
              child: Row(
                children: [
                  const Icon(Icons.info_outline, color: AppColors.accent),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Text(
                      'Kelola titik kontrol patroli wilayah RT. Petugas keamanan akan mengambil foto kontrol pada setiap titik kontrol yang aktif.',
                      style: theme.textTheme.bodySmall?.copyWith(fontSize: 12),
                    ),
                  ),
                ],
              ),
            ),
          ),
          const SizedBox(height: 10),
          if (theme.platform == TargetPlatform.iOS)
            Row(
              crossAxisAlignment: CrossAxisAlignment.center,
              children: [
                Expanded(
                  child: Text(
                    'Daftar Gang & Titik Kontrol (${_patrolTemplates.length})',
                    style: const TextStyle(
                      fontWeight: FontWeight.bold,
                      fontSize: 14,
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                FilledButton.icon(
                  icon: const Icon(Icons.add, size: 18),
                  label: const Text('Tambah Gang'),
                  onPressed: _showAddTemplateDialog,
                ),
              ],
            )
          else
            Row(
              mainAxisAlignment: MainAxisAlignment.spaceBetween,
              children: [
                Text(
                  'Daftar Gang & Titik Kontrol (${_patrolTemplates.length})',
                  style: const TextStyle(
                    fontWeight: FontWeight.bold,
                    fontSize: 14,
                  ),
                ),
                FilledButton.icon(
                  icon: const Icon(Icons.add, size: 18),
                  label: const Text('Tambah Gang'),
                  onPressed: _showAddTemplateDialog,
                ),
              ],
            ),
          const SizedBox(height: 10),
          if (_patrolTemplates.isEmpty) ...[
            const SizedBox(height: 40),
            const Center(child: Text('Belum ada titik kontrol gang.')),
            const SizedBox(height: 12),
            Center(
              child: OutlinedButton.icon(
                icon: const Icon(Icons.add),
                label: const Text('Tambah Titik Kontrol Pertama'),
                onPressed: _showAddTemplateDialog,
              ),
            ),
          ] else ...[
            ..._patrolTemplates.map((t) {
              return Card(
                margin: const EdgeInsets.only(bottom: 10),
                child: Padding(
                  padding: const EdgeInsets.all(12),
                  child: Row(
                    children: [
                      const Icon(
                        Icons.location_on,
                        color: AppColors.seed,
                        size: 24,
                      ),
                      const SizedBox(width: 12),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              t.name,
                              style: const TextStyle(
                                fontWeight: FontWeight.bold,
                                fontSize: 14,
                              ),
                            ),
                            if (t.locationLabel.isNotEmpty)
                              Text(
                                t.locationLabel,
                                style: TextStyle(
                                  color: theme.colorScheme.onSurfaceVariant,
                                  fontSize: 12,
                                ),
                              ),
                          ],
                        ),
                      ),
                      IconButton(
                        icon: const Icon(Icons.edit_outlined, size: 20),
                        tooltip: 'Ubah',
                        onPressed: () => _showEditTemplateDialog(t),
                      ),
                      IconButton(
                        icon: const Icon(
                          Icons.delete_outline,
                          color: AppColors.danger,
                          size: 20,
                        ),
                        tooltip: 'Hapus',
                        onPressed: () => _confirmDeleteTemplate(t),
                      ),
                    ],
                  ),
                ),
              );
            }),
          ],
        ],
      ),
    );
  }

  Future<void> _submitPatrol() async {
    if (_submittingPatrol) return;
    if (_patrolPhotos.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('Ambil minimal 1 foto titik kontrol patroli.'),
        ),
      );
      return;
    }
    setState(() => _submittingPatrol = true);
    try {
      final api = ref.read(securityApiClientProvider);
      final List<Map<String, dynamic>> photos = [];
      for (final entry in _patrolPhotos.entries) {
        final bytes = await entry.value.readAsBytes();
        final key = await api.uploadPatrolPhoto(bytes, entry.value.name);
        photos.add({
          'patrol_template_id': entry.key,
          'image_key': key,
          'captured_at': DateTime.now().toUtc().toIso8601String(),
        });
      }
      final notes = _patrolNotesCtrl.text.trim();
      await api.createPatrolBundle(
        notes: notes.isNotEmpty ? notes : null,
        photos: photos,
      );
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('Laporan patroli berhasil dikirim.')),
      );
      setState(() {
        _patrolPhotos.clear();
        _patrolNotesCtrl.clear();
      });
      await _reloadPatrolBundles();
      if (mounted) {
        setState(() => _patroliTabs.index = 1);
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text('Gagal mengirim patroli: $e')));
      }
    } finally {
      if (mounted) setState(() => _submittingPatrol = false);
    }
  }

  Future<void> _viewPatrolPhotos(PatrolBundle bundle) async {
    await showDialog(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(
          'Foto Patroli - ${bundle.dutyOfficerName.isNotEmpty ? bundle.dutyOfficerName : bundle.createdByName}',
        ),
        content: SizedBox(
          width: 360,
          child: bundle.photos.isEmpty
              ? const Text('Tidak ada foto terlampir.')
              : ListView.builder(
                  shrinkWrap: true,
                  itemCount: bundle.photos.length,
                  itemBuilder: (ctx, idx) {
                    final p = bundle.photos[idx];
                    return Padding(
                      padding: const EdgeInsets.only(bottom: 12),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            p.templateName.isNotEmpty
                                ? p.templateName
                                : 'Titik Kontrol #${idx + 1}',
                            style: const TextStyle(fontWeight: FontWeight.bold),
                          ),
                          if (p.locationLabel.isNotEmpty)
                            Text(
                              p.locationLabel,
                              style: const TextStyle(
                                fontSize: 12,
                                color: Colors.grey,
                              ),
                            ),
                          const SizedBox(height: 6),
                          GestureDetector(
                            onTap: p.imageUrl.isNotEmpty
                                ? () {
                                    final viewerItems = bundle.photos
                                        .where((ph) => ph.imageUrl.isNotEmpty)
                                        .map(
                                          (ph) => SecurityPhotoViewerItem(
                                            imageUrl: ph.imageUrl,
                                            title: ph.templateName.isNotEmpty
                                                ? ph.templateName
                                                : 'Titik Kontrol #${idx + 1}',
                                            subtitle: ph.locationLabel,
                                          ),
                                        )
                                        .toList();
                                    final curIdx = bundle.photos
                                        .where((ph) => ph.imageUrl.isNotEmpty)
                                        .toList()
                                        .indexOf(p);
                                    SecurityPhotoViewerScreen.show(
                                      ctx,
                                      photos: viewerItems,
                                      initialIndex: curIdx >= 0 ? curIdx : 0,
                                    );
                                  }
                                : null,
                            child: ClipRRect(
                              borderRadius: BorderRadius.circular(8),
                              child: p.imageUrl.isNotEmpty
                                  ? AuthenticatedNetworkImage(
                                      imageUrl: p.imageUrl,
                                      height: 180,
                                      width: double.infinity,
                                      fit: BoxFit.cover,
                                    )
                                  : Container(
                                      height: 180,
                                      color: Colors.grey.shade200,
                                      child: const Center(
                                        child: Icon(Icons.broken_image),
                                      ),
                                    ),
                            ),
                          ),
                        ],
                      ),
                    );
                  },
                ),
        ),
        actions: [
          AppButton.danger(text: 'Tutup', onPressed: () => Navigator.pop(ctx)),
        ],
      ),
    );
  }

  void _searchWarga(String q) {
    _wargaSearchDebounce?.cancel();
    _wargaSearchDebounce = Timer(const Duration(milliseconds: 300), () async {
      final term = q.trim();
      if (term.isEmpty) {
        setState(() => _wargaResults = []);
        return;
      }
      setState(() => _searchingWarga = true);
      try {
        final api = ref.read(securityApiClientProvider);
        final results = await api.searchWargaMasked(term);
        if (mounted) {
          setState(() {
            _wargaResults = results;
            _searchingWarga = false;
          });
        }
      } catch (_) {
        if (mounted) setState(() => _searchingWarga = false);
      }
    });
  }

  void _addPaketDraftItem() {
    setState(() {
      _paketDraftItems.add(_PaketItemDraft());
    });
  }

  void _removePaketDraftItem(int index) {
    if (_paketDraftItems.length <= 1) return;
    setState(() {
      _paketDraftItems[index].dispose();
      _paketDraftItems.removeAt(index);
    });
  }

  Future<void> _pickPaketItemPhoto(_PaketItemDraft item) async {
    final file = await _pickImage(ImageSource.camera);
    if (file != null && mounted) {
      setState(() => item.photo = file);
    }
  }

  Future<void> _submitPaket() async {
    if (_submittingPaket) return;
    if (_selectedWarga == null) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('Pilih warga penerima paket terlebih dahulu.'),
        ),
      );
      return;
    }
    setState(() => _submittingPaket = true);
    try {
      final api = ref.read(securityApiClientProvider);
      final List<Map<String, dynamic>> items = [];
      for (final draft in _paketDraftItems) {
        final List<String> imageKeys = [];
        if (draft.photo != null) {
          final bytes = await draft.photo!.readAsBytes();
          final key = await api.uploadPaketPhoto(bytes, draft.photo!.name);
          if (key.isNotEmpty) imageKeys.add(key);
        }
        final courier = draft.courierCtrl.text.trim();
        final resi = draft.resiCtrl.text.trim();
        final desc = draft.descCtrl.text.trim();
        final parts = [
          if (courier.isNotEmpty) 'Kurir: $courier',
          if (resi.isNotEmpty) 'Resi: $resi',
          if (desc.isNotEmpty) desc,
        ];
        final fullDesc = parts.isEmpty ? 'Paket Titipan' : parts.join(' · ');
        items.add({'description': fullDesc, 'image_keys': imageKeys});
      }

      await api.createPaketReport(
        receiverWargaId: _selectedWarga!.id,
        items: items,
      );

      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text(
            'Penitipan paket berhasil dicatat & notifikasi terkirim.',
          ),
        ),
      );

      setState(() {
        _selectedWarga = null;
        _wargaSearchCtrl.clear();
        _wargaResults.clear();
        for (final item in _paketDraftItems) {
          item.dispose();
        }
        _paketDraftItems.clear();
        _paketDraftItems.add(_PaketItemDraft());
      });
      await _reloadPaketReports();
      if (mounted) {
        setState(() => _paketTabs.index = 1);
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text('Gagal menyimpan paket: $e')));
      }
    } finally {
      if (mounted) setState(() => _submittingPaket = false);
    }
  }

  Future<void> _openSerahTerimaDialog(
    PaketReport report,
    PaketItem item,
  ) async {
    final noteCtrl = TextEditingController(text: report.receiverName);
    XFile? proofPhoto;
    final snapshot = FormSnapshot({'note': report.receiverName, 'photo': null});
    bool isDirty() =>
        snapshot.isDirty({'note': noteCtrl.text, 'photo': proofPhoto?.path});

    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDialogState) => GuardedFormModalScope(
          isDirty: isDirty,
          isSaving: () => false,
          popResult: false,
          child: AlertDialog(
            title: const Text('Serah Terima Paket'),
            content: SingleChildScrollView(
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    'Penerima: ${report.receiverName} (${report.receiverHouseNumber})',
                  ),
                  if (item.description != null) ...[
                    const SizedBox(height: 4),
                    Text(
                      'Paket: ${item.description}',
                      style: const TextStyle(fontSize: 12, color: Colors.grey),
                    ),
                  ],
                  const SizedBox(height: 12),
                  TextField(
                    controller: noteCtrl,
                    decoration: const InputDecoration(
                      labelText: 'Nama Pengambil / Catatan',
                      hintText: 'Cth: Warga bersangkutan / Keluarga',
                      border: OutlineInputBorder(),
                      isDense: true,
                    ),
                  ),
                  const SizedBox(height: 12),
                  const Text(
                    'Foto Bukti Pengambilan (Wajib):',
                    style: TextStyle(fontWeight: FontWeight.bold, fontSize: 13),
                  ),
                  const SizedBox(height: 6),
                  if (proofPhoto != null)
                    Stack(
                      alignment: Alignment.topRight,
                      children: [
                        ClipRRect(
                          borderRadius: BorderRadius.circular(8),
                          child: kIsWeb
                              ? Image.network(
                                  proofPhoto!.path,
                                  height: 140,
                                  width: double.infinity,
                                  fit: BoxFit.cover,
                                )
                              : Image.file(
                                  File(proofPhoto!.path),
                                  height: 140,
                                  width: double.infinity,
                                  fit: BoxFit.cover,
                                ),
                        ),
                        IconButton(
                          icon: const Icon(Icons.close, color: Colors.red),
                          onPressed: () =>
                              setDialogState(() => proofPhoto = null),
                        ),
                      ],
                    )
                  else
                    OutlinedButton.icon(
                      icon: const Icon(Icons.camera_alt),
                      label: const Text('Ambil Foto Bukti Serah Terima'),
                      onPressed: () async {
                        final f = await _pickImage(ImageSource.camera);
                        if (f != null) {
                          setDialogState(() => proofPhoto = f);
                        }
                      },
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
                  isDirty: isDirty(),
                  isSaving: false,
                  result: false,
                ),
                child: const Text('Batal'),
              ),
              FilledButton(
                onPressed: proofPhoto == null
                    ? null
                    : () => Navigator.pop(ctx, true),
                child: const Text('Konfirmasi'),
              ),
            ],
          ),
        ),
      ),
    );

    if (confirmed == true && proofPhoto != null) {
      try {
        final api = ref.read(securityApiClientProvider);
        final bytes = await proofPhoto!.readAsBytes();
        final key = await api.uploadPaketPhoto(bytes, proofPhoto!.name);
        await api.updatePaketItemStatus(
          report.id,
          item.id,
          status: 'sudah_diambil',
          proofImageKey: key,
        );
        ref.invalidate(securityAlertsProvider);
        if (!mounted) return;
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(content: Text('Paket berhasil diserahkan.')),
        );
        await _reloadPaketReports();
      } catch (e) {
        if (mounted) {
          ScaffoldMessenger.of(context).showSnackBar(
            SnackBar(content: Text('Gagal serah terima paket: $e')),
          );
        }
      }
    }
  }

  Future<void> _viewPaketPhotos(PaketItem item) async {
    await showDialog(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Foto Paket'),
        content: SizedBox(
          width: 360,
          child: item.photos.isEmpty
              ? const Text('Tidak ada foto terlampir.')
              : ListView.builder(
                  shrinkWrap: true,
                  itemCount: item.photos.length,
                  itemBuilder: (ctx, idx) {
                    final p = item.photos[idx];
                    final isProof = p.photoType == 'bukti_pengambilan';
                    return Padding(
                      padding: const EdgeInsets.only(bottom: 12),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            isProof
                                ? 'Bukti Serah Terima'
                                : 'Foto Paket Saat Dititipkan',
                            style: TextStyle(
                              fontWeight: FontWeight.bold,
                              color: isProof
                                  ? AppColors.success
                                  : AppColors.seed,
                            ),
                          ),
                          const SizedBox(height: 6),
                          GestureDetector(
                            onTap: p.imageUrl.isNotEmpty
                                ? () {
                                    final viewerItems = item.photos
                                        .where((ph) => ph.imageUrl.isNotEmpty)
                                        .map(
                                          (ph) => SecurityPhotoViewerItem(
                                            imageUrl: ph.imageUrl,
                                            title:
                                                ph.photoType ==
                                                    'bukti_pengambilan'
                                                ? 'Bukti Serah Terima'
                                                : ((item
                                                              .description
                                                              ?.isNotEmpty ??
                                                          false)
                                                      ? item.description!
                                                      : 'Foto Paket'),
                                            subtitle: isProof
                                                ? 'Bukti Serah Terima / Pengambilan Paket'
                                                : 'Foto Paket Saat Dititipkan',
                                          ),
                                        )
                                        .toList();
                                    final curIdx = item.photos
                                        .where((ph) => ph.imageUrl.isNotEmpty)
                                        .toList()
                                        .indexOf(p);
                                    SecurityPhotoViewerScreen.show(
                                      ctx,
                                      photos: viewerItems,
                                      initialIndex: curIdx >= 0 ? curIdx : 0,
                                    );
                                  }
                                : null,
                            child: ClipRRect(
                              borderRadius: BorderRadius.circular(8),
                              child: p.imageUrl.isNotEmpty
                                  ? AuthenticatedNetworkImage(
                                      imageUrl: p.imageUrl,
                                      height: 180,
                                      width: double.infinity,
                                      fit: BoxFit.cover,
                                    )
                                  : Container(
                                      height: 180,
                                      color: Colors.grey.shade200,
                                      child: const Center(
                                        child: Icon(Icons.broken_image),
                                      ),
                                    ),
                            ),
                          ),
                        ],
                      ),
                    );
                  },
                ),
        ),
        actions: [
          AppButton.danger(text: 'Tutup', onPressed: () => Navigator.pop(ctx)),
        ],
      ),
    );
  }

  void _debounceGuestSearch(String value) {
    _guestDebounce?.cancel();
    _guestDebounce = Timer(
      const Duration(milliseconds: 350),
      () => _loadGuestSearch(value),
    );
  }

  Future<void> _loadGuestPage(int page) async {
    setState(() {
      _guestPage = page;
      _loading = true;
    });
    try {
      final result = await ref
          .read(securityApiClientProvider)
          .listManagerGuestBooks(search: _guestSearch, page: page);
      if (!mounted) {
        return;
      }
      final sortedGuests = [...result.data]
        ..sort(compareGuestBookChronological);
      setState(() {
        _guests = sortedGuests;
        _guestTotal = result.total;
        _loading = false;
      });
      _ensureGuestTicker();
    } catch (e) {
      if (mounted) {
        setState(() {
          _error = e.toString();
          _loading = false;
        });
      }
    }
  }

  Future<void> _loadData() async {
    final api = ref.read(securityApiClientProvider);
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final canReadSchedules =
          userHasPermission(_user, 'security.schedule.read') || _canWrite;
      final canReadCorrections =
          _canDecide || userHasPermission(_user, 'security.attendance');
      final officers = canReadSchedules
          ? await api.listManagerOfficers()
          : <SecurityOfficer>[];
      final shifts = canReadSchedules
          ? await api.listManagerShifts()
          : <ShiftConfig>[];
      final schedules = canReadSchedules
          ? await api.listManagerSchedules(
              dateFrom: _period == null
                  ? null
                  : DateFormat('yyyy-MM-dd').format(_period!.start),
              dateTo: _period == null
                  ? null
                  : DateFormat('yyyy-MM-dd').format(_period!.end),
              userId: _officerFilter,
            )
          : <SecuritySchedule>[];
      final attendance = canReadSchedules
          ? await api.listManagerAttendance(
              dateFrom: _period == null
                  ? null
                  : DateFormat('yyyy-MM-dd').format(_period!.start),
              dateTo: _period == null
                  ? null
                  : DateFormat('yyyy-MM-dd').format(_period!.end),
              userId: _officerFilter,
              status: _attendanceStatus.isEmpty ? null : _attendanceStatus,
            )
          : <AttendanceRecord>[];
      final corrections = canReadCorrections
          ? await api.listManagerCorrections()
          : <AttendanceCorrection>[];
      final devices = _canManageDevices
          ? await api.listManagerDevices()
          : <SecurityDevice>[];
      final guestPage = _canGuestRead
          ? await api.listManagerGuestBooks(
              search: _guestSearch,
              page: _guestPage,
            )
          : const GuestBookPage([], 0, 1);
      final patrolTemplates = _canPatrolRead
          ? await api.listPatrolTemplates()
          : <PatrolTemplate>[];
      final patrolBundles = _canPatrolRead
          ? await api.listPatrolBundles()
          : <PatrolBundle>[];
      final paketReports = _canPaketRead
          ? await api.listPaketReports()
          : <PaketReport>[];
      final sortedAttendance = [...attendance]..sort(compareAttendanceRecency);
      final sortedGuests = [...guestPage.data]
        ..sort(compareGuestBookChronological);
      if (!mounted) {
        return;
      }
      setState(() {
        _officers = officers;
        _shifts = shifts;
        _schedules = schedules;
        _attendance = sortedAttendance;
        _corrections = corrections;
        _devices = devices;
        _guests = sortedGuests;
        _guestTotal = guestPage.total;
        _patrolTemplates = patrolTemplates;
        _patrolBundles = patrolBundles;
        _paketReports = paketReports;
        _loading = false;
      });
      _ensureGuestTicker();
    } catch (e) {
      if (!mounted) {
        return;
      }
      setState(() {
        _error = e.toString();
        _loading = false;
      });
    }
  }

  Future<void> _loadGuestSearch(String value) async {
    setState(() {
      _guestSearch = value;
      _guestPage = 1;
      _loading = true;
      _error = null;
    });
    try {
      final result = await ref
          .read(securityApiClientProvider)
          .listManagerGuestBooks(search: value, page: 1);
      if (!mounted) {
        return;
      }
      final sortedGuests = [...result.data]
        ..sort(compareGuestBookChronological);
      setState(() {
        _guests = sortedGuests;
        _guestTotal = result.total;
        _loading = false;
      });
      _ensureGuestTicker();
    } catch (e) {
      if (mounted) {
        setState(() {
          _error = e.toString();
          _loading = false;
        });
      }
    }
  }

  Future<void> _showGuestDetail(GuestBookEntry g) async {
    await showDialog<void>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(g.guestName),
        content: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              _detail('Tujuan', g.destinationLabel),
              _detail('Keperluan', g.purpose),
              _detail(
                'Masuk',
                DateFormat('dd/MM/yyyy HH:mm').format(g.checkedInAt),
              ),
              _detail(
                'Keluar',
                g.checkedOutAt == null
                    ? 'Belum keluar'
                    : DateFormat('dd/MM/yyyy HH:mm').format(g.checkedOutAt!),
              ),
              _detail('Telepon', g.phoneMasked ?? '-'),
              _detail('Perangkat', g.deviceName),
              _detail('Catatan', g.notes ?? '-'),
            ],
          ),
        ),
        actions: [
          AppButton.danger(text: 'Tutup', onPressed: () => Navigator.pop(ctx)),
        ],
      ),
    );
  }

  Widget _detail(String label, String value) => Padding(
    padding: const EdgeInsets.only(bottom: 8),
    child: Text('$label: $value'),
  );

  Future<void> _setDateFilter() async {
    final now = DateTime.now();
    final selected = await showDateRangePicker(
      context: context,
      firstDate: DateTime(now.year - 5),
      lastDate: DateTime(now.year + 2),
      initialDateRange: _period,
    );
    if (selected != null) {
      setState(() => _period = selected);
      await _loadData();
    }
  }

  /// Context-sensitive accent FAB showing the primary "Tambah" action for
  /// the active sub-tab. Android-only per current design rules; matches
  /// Lokasi Dana's pill accent button pattern.
  Widget? _buildSecurityFab() {
    if (widget.mode != SecurityManagementMode.full) {
      return null;
    }
    final activeTab = _activeTopTab;
    // Kelola group → Shift / Jadwal only (Petugas has none)
    if (activeTab == _SecurityTopTab.kelola) {
      if (_kelolaTabs.index == 1 && _canWrite) {
        return AccentActionFab(
          tooltip: 'Tambah Shift',
          icon: Icons.schedule,
          onPressed: () => _openShiftForm(),
        );
      }
      if (_kelolaTabs.index == 2 && _canWrite) {
        return AccentActionFab(
          tooltip: 'Tambah Jadwal',
          icon: Icons.event,
          onPressed: () => _openScheduleForm(),
        );
      }
      return null;
    }
    // Perangkat group
    if (activeTab == _SecurityTopTab.perangkat && _canManageDevices) {
      return AccentActionFab(
        tooltip: 'Tambah Perangkat',
        icon: Icons.tablet_android,
        onPressed: _openCreateDeviceForm,
      );
    }
    // Patroli group
    if (activeTab == _SecurityTopTab.patroli &&
        _patroliTabs.index == 0 &&
        _canPatrolWrite) {
      return AccentActionFab(
        tooltip: 'Kirim Patroli',
        icon: Icons.send,
        onPressed: _submitPatrol,
      );
    }
    // Paket group (only for roles with Penerimaan tab, never Ketua RT simplified list)
    if (activeTab == _SecurityTopTab.paket &&
        !_useSimplifiedPaketList &&
        _paketTabs.index == 1 &&
        _canPaketWrite) {
      return AccentActionFab(
        tooltip: 'Titip Paket',
        icon: Icons.add_box,
        onPressed: () => setState(() => _paketTabs.index = 0),
      );
    }
    return null;
  }

  Future<void> _openCreateDeviceForm() async {
    if (!_canManageDevices) {
      return;
    }
    final name = TextEditingController(text: 'Gerbang Urena');
    final location = TextEditingController(text: 'Pos Keamanan Urena');
    final snapshot = FormSnapshot({
      'name': name.text,
      'location': location.text,
    });
    bool isDirty() =>
        snapshot.isDirty({'name': name.text, 'location': location.text});
    final confirm = await showDialog<bool>(
      context: context,
      builder: (ctx) => GuardedFormModalScope(
        isDirty: isDirty,
        isSaving: () => false,
        popResult: false,
        child: AlertDialog(
          title: const Text('Tambah Perangkat Pos'),
          content: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              TextField(
                controller: name,
                decoration: const InputDecoration(
                  labelText: 'Nama perangkat',
                  hintText: 'Contoh: Gerbang Urena',
                ),
              ),
              TextField(
                controller: location,
                decoration: const InputDecoration(
                  labelText: 'Lokasi pemasangan',
                  hintText: 'Contoh: Pos Keamanan Urena',
                ),
              ),
            ],
          ),
          actions: [
            SecurityDialogActionRow(
              cancelKey: const Key('pos_device_cancel_button'),
              submitKey: const Key('pos_device_save_button'),
              onCancel: () => FormNavigationGuard.requestModalClose(
                ctx,
                isDirty: isDirty(),
                isSaving: false,
                result: false,
              ),
              onSubmit: () => Navigator.pop(ctx, true),
            ),
          ],
        ),
      ),
    );
    if (confirm != true || !mounted) {
      return;
    }
    final deviceName = name.text.trim();
    final locationLabel = location.text.trim();
    if (deviceName.length < 2 || deviceName.length > 100) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('Nama perangkat harus 2-100 karakter.')),
      );
      return;
    }
    try {
      final api = ref.read(securityApiClientProvider);
      final result = await api.createManagerDevice(
        deviceName: deviceName,
        locationLabel: locationLabel.isEmpty
            ? 'Pos Keamanan Utama'
            : locationLabel,
      );
      await _loadData();
      if (!mounted) return;
      await _showPairingTokenDialog(
        result,
        title: 'Perangkat Pos berhasil dibuat',
      );
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    }
  }

  Future<void> _openScheduleForm({SecuritySchedule? item}) async {
    if (!_canWrite) {
      return;
    }
    final userId =
        item?.userId ?? (_officers.isEmpty ? '' : _officers.first.userId);
    final shiftId =
        item?.shiftConfigId ?? (_shifts.isEmpty ? '' : _shifts.first.id);
    String selectedUser = userId;
    String selectedShift = shiftId;
    bool isActive = item?.isActive ?? true;
    final notes = TextEditingController(text: item?.notes ?? '');
    final snapshot = FormSnapshot({
      'user': selectedUser,
      'shift': selectedShift,
      'isActive': isActive,
      'notes': notes.text,
    });
    bool isDirty() => snapshot.isDirty({
      'user': selectedUser,
      'shift': selectedShift,
      'isActive': isActive,
      'notes': notes.text,
    });
    final saved = await showDialog<bool>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDialog) => GuardedFormModalScope(
          isDirty: isDirty,
          isSaving: () => false,
          popResult: false,
          child: AlertDialog(
            title: Text(
              item == null ? 'Tambah Jadwal Petugas' : 'Edit Jadwal Petugas',
            ),
            content: SizedBox(
              width: 420,
              child: SingleChildScrollView(
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    DropdownButtonFormField<String>(
                      value: selectedShift.isEmpty ? null : selectedShift,
                      decoration: const InputDecoration(labelText: 'Shift'),
                      items: _shifts
                          .where((s) => s.isActive)
                          .map(
                            (s) => DropdownMenuItem(
                              value: s.id,
                              child: Text(
                                '${s.name} (${s.startTime}–${s.endTime})',
                              ),
                            ),
                          )
                          .toList(),
                      onChanged: (v) =>
                          setDialog(() => selectedShift = v ?? ''),
                    ),
                    const SizedBox(height: 12),
                    DropdownButtonFormField<String>(
                      value: selectedUser.isEmpty ? null : selectedUser,
                      decoration: const InputDecoration(labelText: 'Petugas'),
                      items: _officers
                          .where((o) => o.isActive)
                          .map(
                            (o) => DropdownMenuItem(
                              value: o.userId,
                              child: Text(o.fullName),
                            ),
                          )
                          .toList(),
                      onChanged: (v) => setDialog(() => selectedUser = v ?? ''),
                    ),
                    const SizedBox(height: 12),
                    SwitchListTile(
                      title: const Text('Status Penugasan'),
                      subtitle: Text(isActive ? 'Aktif' : 'Nonaktif'),
                      value: isActive,
                      onChanged: (val) => setDialog(() => isActive = val),
                      contentPadding: EdgeInsets.zero,
                    ),
                    TextField(
                      controller: notes,
                      decoration: const InputDecoration(
                        labelText: 'Catatan (Opsional)',
                      ),
                    ),
                  ],
                ),
              ),
            ),
            actions: [
              SecurityDialogActionRow(
                cancelKey: const Key('schedule_form_cancel_button'),
                submitKey: const Key('schedule_form_save_button'),
                onCancel: () => FormNavigationGuard.requestModalClose(
                  ctx,
                  isDirty: isDirty(),
                  isSaving: false,
                  result: false,
                ),
                onSubmit: () => Navigator.pop(ctx, true),
              ),
            ],
          ),
        ),
      ),
    );
    if (saved != true || selectedUser.isEmpty || selectedShift.isEmpty) {
      return;
    }
    final payload = {
      'user_id': selectedUser,
      'shift_config_id': selectedShift,
      'is_active': isActive,
      'notes': notes.text.trim(),
    };
    try {
      final api = ref.read(securityApiClientProvider);
      if (item == null) {
        await api.createManagerSchedule(payload);
      } else {
        await api.updateManagerSchedule(item.id, payload);
      }
      await _loadData();
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    }
  }

  TimeOfDay _parseShiftTime(String? raw, TimeOfDay fallback) {
    if (raw == null || raw.trim().isEmpty) {
      return fallback;
    }
    final parts = raw.trim().split(':');
    if (parts.length >= 2) {
      final hour = int.tryParse(parts[0]);
      final minute = int.tryParse(parts[1]);
      if (hour != null &&
          minute != null &&
          hour >= 0 &&
          hour <= 23 &&
          minute >= 0 &&
          minute <= 59) {
        return TimeOfDay(hour: hour, minute: minute);
      }
    }
    return fallback;
  }

  Future<void> _openShiftForm({ShiftConfig? item}) async {
    if (!_canWrite) {
      return;
    }
    final startTime = _parseShiftTime(
      item?.startTime,
      const TimeOfDay(hour: 8, minute: 0),
    );
    final endTime = _parseShiftTime(
      item?.endTime,
      const TimeOfDay(hour: 16, minute: 0),
    );
    final api = ref.read(securityApiClientProvider);

    final savedName = await showDialog<String>(
      context: context,
      barrierDismissible: false,
      builder: (ctx) => _ShiftFormDialog(
        item: item,
        api: api,
        initialStartTime: startTime,
        initialEndTime: endTime,
      ),
    );

    if (savedName != null && mounted) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(
            item == null
                ? 'Shift "$savedName" berhasil ditambahkan'
                : 'Shift "$savedName" berhasil diperbarui',
          ),
          backgroundColor: AppColors.success,
        ),
      );
      await _loadData();
    }
  }

  Future<void> _decideCorrection(AttendanceCorrection c, bool approve) async {
    if (!_canDecide || c.requestedBy == (_user?['id']?.toString() ?? '')) {
      return;
    }
    final note = TextEditingController();
    final snapshot = FormSnapshot({'note': ''});
    bool isDirty() => snapshot.isDirty({'note': note.text});
    final confirm = await showDialog<bool>(
      context: context,
      builder: (ctx) => GuardedFormModalScope(
        isDirty: isDirty,
        isSaving: () => false,
        popResult: false,
        child: AlertDialog(
          title: Text(approve ? 'Setujui Koreksi' : 'Tolak Koreksi'),
          content: TextField(
            controller: note,
            decoration: const InputDecoration(labelText: 'Catatan keputusan'),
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
                isDirty: isDirty(),
                isSaving: false,
                result: false,
              ),
              child: const Text('Batal'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(ctx, true),
              child: const Text('Konfirmasi'),
            ),
          ],
        ),
      ),
    );
    if (confirm != true) {
      return;
    }
    try {
      await ref
          .read(securityApiClientProvider)
          .decideCorrection(c.id, approve: approve, note: note.text.trim());
      await _loadData();
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    }
  }

  Future<void> _revokeDevice(SecurityDevice d) async {
    if (!_canManageDevices) {
      return;
    }
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Nonaktifkan perangkat?'),
        content: Text('${d.deviceName} — ${d.locationLabel}'),
        actions: [
          ElevatedButton(
            style: ElevatedButton.styleFrom(
              backgroundColor: AppColors.danger,
              foregroundColor: Colors.white,
              elevation: 0,
            ),
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Batal'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Nonaktifkan'),
          ),
        ],
      ),
    );
    if (ok != true) {
      return;
    }
    try {
      await ref.read(securityApiClientProvider).revokeDevice(d.id);
      await _loadData();
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    }
  }

  Future<void> _rotatePairingToken(SecurityDevice d) async {
    if (!_canManageDevices) {
      return;
    }
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Buat token baru?'),
        content: Text(
          '${d.deviceName} — token pairing lama akan diganti. '
          'Perangkat perlu diaktifkan ulang dengan token baru.',
        ),
        actions: [
          ElevatedButton(
            style: ElevatedButton.styleFrom(
              backgroundColor: AppColors.danger,
              foregroundColor: Colors.white,
              elevation: 0,
            ),
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Batal'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Ya, Buat Ulang'),
          ),
        ],
      ),
    );
    if (ok != true) {
      return;
    }
    try {
      final result = await ref
          .read(securityApiClientProvider)
          .rotateDevicePairing(d.id);
      await _loadData();
      if (!mounted) {
        return;
      }
      await _showPairingTokenDialog(result, title: 'Token pairing baru dibuat');
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text(e.toString())));
      }
    }
  }

  Future<void> _showPairingTokenDialog(
    DeviceProvisionResult result, {
    required String title,
  }) async {
    await showDialog<void>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(title),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('Nama: ${result.device.deviceName}'),
            const SizedBox(height: 8),
            const Text(
              'Gunakan kode pairing ini di halaman Aktivasi Pos pada perangkat kiosk. Kode ini hanya tampil satu kali.',
            ),
            const SizedBox(height: 8),
            SelectableText(
              result.pairingToken,
              style: const TextStyle(
                fontFamily: 'monospace',
                fontSize: 16,
                fontWeight: FontWeight.bold,
              ),
            ),
          ],
        ),
        actions: [
          AppButton.danger(text: 'Tutup', onPressed: () => Navigator.pop(ctx)),
        ],
      ),
    );
  }

  /// Solid background for the tab header (same as app bar surface).
  Widget _securityTabsHeader() {
    final theme = Theme.of(context);
    final alertsData =
        ref.watch(securityAlertsDataProvider).valueOrNull ??
        const SecurityAlertsData();

    return Material(
      color: theme.scaffoldBackgroundColor,
      child: Column(
        children: [
          // Level 1 — group tabs (responsive 5 tabs with zero empty gap)
          TabBar(
            controller: _topTabs,
            isScrollable: false,
            labelColor: AppColors.accent,
            unselectedLabelColor: theme.colorScheme.onSurfaceVariant,
            indicatorColor: AppColors.accent,
            indicatorSize: TabBarIndicatorSize.tab,
            indicatorWeight: 3,
            dividerColor: Colors.transparent,
            labelStyle: const TextStyle(
              fontSize: 11,
              fontWeight: FontWeight.w700,
            ),
            unselectedLabelStyle: const TextStyle(
              fontSize: 11,
              fontWeight: FontWeight.w500,
            ),
            tabs: _visibleTopTabs.map((tab) {
              return switch (tab) {
                _SecurityTopTab.kelola => const Tab(
                  icon: Icon(Icons.groups_outlined, size: 20),
                  text: 'Kelola',
                ),
                _SecurityTopTab.absensi => Tab(
                  icon: Badge(
                    isLabelVisible: alertsData.pendingCorrectionsUnread > 0,
                    label: Text('${alertsData.pendingCorrectionsUnread}'),
                    child: const Icon(Icons.qr_code_scanner, size: 20),
                  ),
                  text: 'Absensi',
                ),
                _SecurityTopTab.perangkat => const Tab(
                  icon: Icon(Icons.tablet, size: 20),
                  text: 'Perangkat',
                ),
                _SecurityTopTab.patroli => Tab(
                  icon: Badge(
                    isLabelVisible: alertsData.patrolUnread > 0,
                    label: Text('${alertsData.patrolUnread}'),
                    child: const Icon(Icons.local_police_outlined, size: 20),
                  ),
                  text: 'Patroli',
                ),
                _SecurityTopTab.paket => Tab(
                  icon: Badge(
                    isLabelVisible: alertsData.paketUnread > 0,
                    label: Text('${alertsData.paketUnread}'),
                    child: const Icon(Icons.inventory_2_outlined, size: 20),
                  ),
                  text: 'Paket',
                ),
              };
            }).toList(),
          ),
          const Divider(height: 1),
          // Level 2 — contextual sub tabs
          _subTabsBar(theme, alertsData),
        ],
      ),
    );
  }

  Widget _subTabsBar(ThemeData theme, SecurityAlertsData alertsData) {
    const unselected = Color(0xff8a9ab0);
    switch (_activeTopTab) {
      case _SecurityTopTab.absensi:
        return TabBar(
          controller: _absensiTabs,
          isScrollable: false,
          labelColor: theme.colorScheme.onSurface,
          unselectedLabelColor: unselected,
          indicatorColor: AppColors.accent,
          indicatorSize: TabBarIndicatorSize.tab,
          indicatorWeight: 2,
          dividerColor: Colors.transparent,
          labelStyle: const TextStyle(
            fontSize: 11,
            fontWeight: FontWeight.w700,
          ),
          unselectedLabelStyle: const TextStyle(
            fontSize: 11,
            fontWeight: FontWeight.w500,
          ),
          tabs: [
            const Tab(icon: Icon(Icons.fingerprint, size: 16), text: 'Absensi'),
            Tab(
              icon: Badge(
                isLabelVisible: alertsData.pendingCorrectionsUnread > 0,
                label: Text('${alertsData.pendingCorrectionsUnread}'),
                child: const Icon(Icons.edit_note, size: 16),
              ),
              text: 'Koreksi',
            ),
          ],
        );
      case _SecurityTopTab.perangkat:
        return const SizedBox.shrink();
      case _SecurityTopTab.patroli:
        final manageOnly = _canManageTemplates && !_canPatrolWrite;
        return TabBar(
          controller: _patroliTabs,
          isScrollable: false,
          labelColor: theme.colorScheme.onSurface,
          unselectedLabelColor: unselected,
          indicatorColor: AppColors.accent,
          indicatorSize: TabBarIndicatorSize.tab,
          indicatorWeight: 2,
          dividerColor: Colors.transparent,
          labelStyle: const TextStyle(
            fontSize: 11,
            fontWeight: FontWeight.w700,
          ),
          unselectedLabelStyle: const TextStyle(
            fontSize: 11,
            fontWeight: FontWeight.w500,
          ),
          tabs: [
            Tab(
              icon: Icon(
                manageOnly ? Icons.list_alt : Icons.camera_alt_outlined,
                size: 16,
              ),
              text: manageOnly ? 'Template Gang' : 'Ambil Foto',
            ),
            Tab(
              icon: Badge(
                isLabelVisible: alertsData.patrolUnread > 0,
                label: Text('${alertsData.patrolUnread}'),
                child: const Icon(Icons.history, size: 16),
              ),
              text: 'Riwayat',
            ),
          ],
        );
      case _SecurityTopTab.paket:
        if (_useSimplifiedPaketList) {
          return const SizedBox.shrink();
        }
        return TabBar(
          controller: _paketTabs,
          isScrollable: false,
          labelColor: theme.colorScheme.onSurface,
          unselectedLabelColor: unselected,
          indicatorColor: AppColors.accent,
          indicatorSize: TabBarIndicatorSize.tab,
          indicatorWeight: 2,
          dividerColor: Colors.transparent,
          labelStyle: const TextStyle(
            fontSize: 11,
            fontWeight: FontWeight.w700,
          ),
          unselectedLabelStyle: const TextStyle(
            fontSize: 11,
            fontWeight: FontWeight.w500,
          ),
          tabs: [
            const Tab(
              icon: Icon(Icons.add_box_outlined, size: 16),
              text: 'Penerimaan',
            ),
            Tab(
              icon: Badge(
                isLabelVisible: alertsData.paketUnread > 0,
                label: Text('${alertsData.paketUnread}'),
                child: const Icon(Icons.inventory, size: 16),
              ),
              text: 'Daftar Paket',
            ),
          ],
        );
      case _SecurityTopTab.kelola:
        return TabBar(
          controller: _kelolaTabs,
          isScrollable: false,
          labelColor: theme.colorScheme.onSurface,
          unselectedLabelColor: unselected,
          indicatorColor: AppColors.accent,
          indicatorSize: TabBarIndicatorSize.tab,
          indicatorWeight: 2,
          dividerColor: Colors.transparent,
          labelStyle: const TextStyle(
            fontSize: 11,
            fontWeight: FontWeight.w700,
          ),
          unselectedLabelStyle: const TextStyle(
            fontSize: 11,
            fontWeight: FontWeight.w500,
          ),
          tabs: const [
            Tab(icon: Icon(Icons.person_outline, size: 16), text: 'Petugas'),
            Tab(icon: Icon(Icons.schedule, size: 16), text: 'Shift'),
            Tab(icon: Icon(Icons.event, size: 16), text: 'Jadwal'),
          ],
        );
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final currentUser = ref.watch(authRepositoryProvider)?.valueOrNull;
    final desiredTopTabs = _computeVisibleTopTabs(currentUser);
    if (!listEquals(desiredTopTabs, _visibleTopTabs)) {
      final prevTab = _activeTopTab;
      _visibleTopTabs = desiredTopTabs;
      final nextIdx = _visibleTopTabs.indexOf(prevTab);
      _topTabs.removeListener(_onTopTabsChanged);
      _topTabs.dispose();
      _topTabs = TabController(
        length: _visibleTopTabs.length,
        vsync: this,
        initialIndex: nextIdx >= 0 ? nextIdx : 0,
      );
      _topTabs.addListener(_onTopTabsChanged);
    }

    final permissions = currentUser?['effective_permissions'] is List
        ? (currentUser!['effective_permissions'] as List)
              .whereType<String>()
              .toSet()
        : <String>{};
    final canRead =
        isSuperAdminUser(currentUser) ||
        isKetuaRTUser(currentUser) ||
        isHumasUser(currentUser) ||
        permissions.contains('security.schedule.read') ||
        permissions.contains('security.schedule.write') ||
        permissions.contains('security.device.manage') ||
        permissions.contains('security.correction') ||
        permissions.contains('patrol.read') ||
        permissions.contains('patrol.create') ||
        permissions.contains('patrol.template.manage') ||
        permissions.contains('paket.read') ||
        permissions.contains('paket.create') ||
        permissions.contains('security.attendance') ||
        _canGuestRead;
    if (!canRead) {
      return Scaffold(
        appBar: AppBar(
          automaticallyImplyLeading: false,
          centerTitle: false,
          title: const MenuAppBarTitle(title: 'Keamanan'),
        ),
        body: const Center(
          child: Text('Anda tidak memiliki akses ke modul keamanan.'),
        ),
      );
    }

    if (widget.mode == SecurityManagementMode.managePatrol) {
      final alertsData =
          ref.watch(securityAlertsDataProvider).valueOrNull ??
          const SecurityAlertsData();
      return Scaffold(
        appBar: AppBar(
          automaticallyImplyLeading: false,
          centerTitle: false,
          title: const MenuAppBarTitle(title: 'Patroli'),
          actions: [
            IconButton(
              icon: const Icon(Icons.refresh),
              onPressed: () {
                _reloadPatrolTemplates();
                _reloadPatrolBundles();
              },
            ),
          ],
          bottom: TabBar(
            controller: _patroliTabs,
            labelColor: theme.colorScheme.onSurface,
            unselectedLabelColor: const Color(0xff8a9ab0),
            indicatorColor: AppColors.accent,
            indicatorSize: TabBarIndicatorSize.tab,
            indicatorWeight: 2,
            tabs: [
              const Tab(
                icon: Icon(Icons.list_alt, size: 16),
                text: 'Template Gang',
              ),
              Tab(
                icon: Badge(
                  isLabelVisible: alertsData.patrolUnread > 0,
                  label: Text('${alertsData.patrolUnread}'),
                  child: const Icon(Icons.history, size: 16),
                ),
                text: 'Riwayat',
              ),
            ],
          ),
        ),
        body: _loading
            ? const Center(child: CircularProgressIndicator())
            : TabBarView(
                controller: _patroliTabs,
                children: [_patrolTemplatesTab(theme), _patrolHistoryTab()],
              ),
      );
    }

    if (widget.mode == SecurityManagementMode.managePaket) {
      if (isHumasUser(currentUser)) {
        return Scaffold(
          appBar: AppBar(
            automaticallyImplyLeading: false,
            centerTitle: false,
            title: const MenuAppBarTitle(title: 'PAKET'),
          ),
          body: const Center(
            child: Text('Anda tidak memiliki akses ke menu Paket.'),
          ),
        );
      }
      return Scaffold(
        appBar: AppBar(
          automaticallyImplyLeading: false,
          centerTitle: false,
          title: const MenuAppBarTitle(title: 'PAKET'),
          actions: [
            IconButton(
              icon: const Icon(Icons.refresh),
              onPressed: _reloadPaketReports,
            ),
          ],
        ),
        body: _loading
            ? const Center(child: CircularProgressIndicator())
            : _paketListTab(),
      );
    }

    if (widget.mode == SecurityManagementMode.officerPatrol) {
      return Scaffold(
        appBar: AppBar(
          automaticallyImplyLeading: false,
          centerTitle: false,
          title: const MenuAppBarTitle(title: 'Patroli Wilayah'),
          actions: [
            IconButton(
              icon: const Icon(Icons.refresh),
              onPressed: () {
                _reloadPatrolTemplates();
                _reloadPatrolBundles();
              },
            ),
          ],
          bottom: TabBar(
            controller: _patroliTabs,
            labelColor: theme.colorScheme.onSurface,
            unselectedLabelColor: const Color(0xff8a9ab0),
            indicatorColor: AppColors.accent,
            indicatorSize: TabBarIndicatorSize.tab,
            indicatorWeight: 2,
            tabs: const [
              Tab(
                icon: Icon(Icons.camera_alt_outlined, size: 16),
                text: 'Ambil Foto',
              ),
              Tab(icon: Icon(Icons.history, size: 16), text: 'Riwayat'),
            ],
          ),
        ),
        body: _loading
            ? const Center(child: CircularProgressIndicator())
            : TabBarView(
                controller: _patroliTabs,
                children: [_patrolFormTab(), _patrolHistoryTab()],
              ),
      );
    }

    if (widget.mode == SecurityManagementMode.officerPaket) {
      if (isHumasUser(currentUser)) {
        return Scaffold(
          appBar: AppBar(
            automaticallyImplyLeading: false,
            centerTitle: false,
            title: const MenuAppBarTitle(title: 'PAKET'),
          ),
          body: const Center(
            child: Text('Anda tidak memiliki akses ke menu Paket.'),
          ),
        );
      }
      return Scaffold(
        appBar: AppBar(
          automaticallyImplyLeading: false,
          centerTitle: false,
          title: const MenuAppBarTitle(title: 'PAKET'),
          actions: [
            IconButton(
              icon: const Icon(Icons.refresh),
              onPressed: _reloadPaketReports,
            ),
          ],
          bottom: TabBar(
            controller: _paketTabs,
            labelColor: theme.colorScheme.onSurface,
            unselectedLabelColor: const Color(0xff8a9ab0),
            indicatorColor: AppColors.accent,
            indicatorSize: TabBarIndicatorSize.tab,
            indicatorWeight: 2,
            tabs: const [
              Tab(
                icon: Icon(Icons.add_box_outlined, size: 16),
                text: 'Penerimaan',
              ),
              Tab(icon: Icon(Icons.inventory, size: 16), text: 'Daftar Paket'),
            ],
          ),
        ),
        body: _loading
            ? const Center(child: CircularProgressIndicator())
            : TabBarView(
                controller: _paketTabs,
                children: [_paketFormTab(), _paketListTab()],
              ),
      );
    }

    return Scaffold(
      appBar: AppBar(
        automaticallyImplyLeading: false,
        centerTitle: false,
        title: const MenuAppBarTitle(title: 'Keamanan'),
        actions: [
          IconButton(onPressed: _loadData, icon: const Icon(Icons.refresh)),
        ],
      ),
      floatingActionButton: _buildSecurityFab(),
      body: Column(
        children: [
          _securityTabsHeader(),
          const Divider(height: 1),
          Expanded(
            child: _loading
                ? const Center(child: CircularProgressIndicator())
                : _error != null
                ? Center(
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Text(_error!, textAlign: TextAlign.center),
                        const SizedBox(height: 12),
                        FilledButton(
                          onPressed: _loadData,
                          child: const Text('Coba Lagi'),
                        ),
                      ],
                    ),
                  )
                : TabBarView(
                    controller: _topTabs,
                    children: _visibleTopTabs.map((tab) {
                      return switch (tab) {
                        _SecurityTopTab.kelola => TabBarView(
                          controller: _kelolaTabs,
                          children: [
                            _officerTab(),
                            if (userHasPermission(
                                  currentUser,
                                  'security.schedule.read',
                                ) ||
                                _canWrite)
                              _shiftTab()
                            else
                              _scheduleReadOnlyTab(),
                            _scheduleTab(),
                          ],
                        ),
                        _SecurityTopTab.absensi => TabBarView(
                          controller: _absensiTabs,
                          children: [_attendanceTab(), _correctionTab()],
                        ),
                        _SecurityTopTab.perangkat => _deviceTab(),
                        _SecurityTopTab.patroli => TabBarView(
                          controller: _patroliTabs,
                          children: [
                            _canManageTemplates && !_canPatrolWrite
                                ? _patrolTemplatesTab(theme)
                                : _patrolFormTab(),
                            _patrolHistoryTab(),
                          ],
                        ),
                        _SecurityTopTab.paket =>
                          _useSimplifiedPaketList
                              ? _paketListTab()
                              : TabBarView(
                                  controller: _paketTabs,
                                  children: [_paketFormTab(), _paketListTab()],
                                ),
                      };
                    }).toList(),
                  ),
          ),
        ],
      ),
    );
  }

  Widget _officerTab() => !_canWrite && !_canGuestRead
      ? _scheduleReadOnlyTab()
      : RefreshIndicator(
          onRefresh: _loadData,
          child: _officers.isEmpty
              ? ListView(
                  children: const [
                    SizedBox(height: 180),
                    Center(child: Text('Belum ada petugas keamanan.')),
                  ],
                )
              : ListView(
                  children: _officers
                      .map(
                        (o) => Card(
                          child: ListTile(
                            title: Text(o.fullName),
                            subtitle: Text(
                              'Keamanan · ${o.isActive ? 'Aktif' : 'Tidak Aktif'}',
                            ),
                            trailing: const Icon(Icons.chevron_right),
                            onTap: () => showDialog<void>(
                              context: context,
                              builder: (ctx) => AlertDialog(
                                title: Text(o.fullName),
                                content: Text(
                                  'Jabatan: Keamanan\nStatus: ${o.isActive ? 'Aktif' : 'Tidak Aktif'}${o.email.isEmpty ? '' : '\nEmail: ${o.email}'}',
                                ),
                                actions: [
                                  AppButton.danger(
                                    text: 'Tutup',
                                    onPressed: () => Navigator.pop(ctx),
                                  ),
                                ],
                              ),
                            ),
                          ),
                        ),
                      )
                      .toList(),
                ),
        );

  Widget _scheduleReadOnlyTab() {
    return RefreshIndicator(
      onRefresh: _loadData,
      child: _schedules.isEmpty
          ? ListView(
              children: const [
                SizedBox(height: 180),
                Center(child: Text('Belum ada petugas terjadwal.')),
              ],
            )
          : ListView(
              children: _schedules
                  .map(
                    (s) => Card(
                      child: ListTile(
                        title: Text(s.officerName),
                        subtitle: Text(
                          'Keamanan · ${s.attendanceStatusLabel ?? s.attendanceStatus ?? '-'}',
                        ),
                        trailing: const Icon(Icons.chevron_right),
                        onTap: () => showDialog<void>(
                          context: context,
                          builder: (ctx) => AlertDialog(
                            title: Text(s.officerName),
                            content: Text(
                              'Penugasan: ${s.shiftName} ${s.startTime}–${s.endTime}\nStatus: ${(s.isActive && s.status == 'scheduled') ? 'Aktif' : 'Nonaktif'}',
                            ),
                            actions: [
                              AppButton.danger(
                                text: 'Tutup',
                                onPressed: () => Navigator.pop(ctx),
                              ),
                            ],
                          ),
                        ),
                      ),
                    ),
                  )
                  .toList(),
            ),
    );
  }

  Widget _shiftTab() => RefreshIndicator(
    onRefresh: _loadData,
    child: Column(
      children: [
        Expanded(
          child: _shifts.isEmpty
              ? Center(
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      const Text('Belum ada shift.'),
                      if (_canWrite) ...[
                        const SizedBox(height: 12),
                        FilledButton.icon(
                          onPressed: () => _openShiftForm(),
                          icon: const Icon(Icons.add),
                          label: const Text('Tambah Shift'),
                        ),
                      ],
                    ],
                  ),
                )
              : ListView(
                  children: _shifts
                      .map(
                        (s) => Card(
                          child: ListTile(
                            title: Text(s.name),
                            subtitle: Text(
                              '${s.startTime.length >= 5 ? s.startTime.substring(0, 5) : s.startTime}–${s.endTime.length >= 5 ? s.endTime.substring(0, 5) : s.endTime} · Toleransi ${s.latenessToleranceMinutes} menit · ${s.isActive ? 'Aktif' : 'Nonaktif'}',
                            ),
                            onTap: _canWrite
                                ? () => _openShiftForm(item: s)
                                : null,
                            trailing: _canWrite
                                ? IconButton(
                                    icon: const Icon(Icons.edit),
                                    tooltip: 'Ubah Shift',
                                    onPressed: () => _openShiftForm(item: s),
                                  )
                                : null,
                          ),
                        ),
                      )
                      .toList(),
                ),
        ),
      ],
    ),
  );

  Widget _scheduleTab() => RefreshIndicator(
    onRefresh: _loadData,
    child: Column(
      children: [
        Wrap(
          spacing: 8,
          children: [
            TextButton.icon(
              onPressed: _setDateFilter,
              icon: const Icon(Icons.date_range),
              label: Text(
                _period == null
                    ? 'Periode'
                    : '${DateFormat('dd/MM').format(_period!.start)}–${DateFormat('dd/MM').format(_period!.end)}',
              ),
            ),
            DropdownButton<String?>(
              value: _officerFilter,
              hint: const Text('Semua Petugas'),
              items: [
                const DropdownMenuItem(
                  value: null,
                  child: Text('Semua Petugas'),
                ),
                ..._officers.map(
                  (o) => DropdownMenuItem(
                    value: o.userId,
                    child: Text(o.fullName),
                  ),
                ),
              ],
              onChanged: (v) {
                setState(() => _officerFilter = v);
                _loadData();
              },
            ),
          ],
        ),
        Expanded(
          child: _schedules.isEmpty
              ? const Center(child: Text('Tidak ada jadwal.'))
              : ListView(
                  children: _schedules
                      .map(
                        (s) => Card(
                          child: ListTile(
                            title: Text('${s.officerName} · ${s.shiftName}'),
                            subtitle: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                Text('${s.startTime}–${s.endTime} WIB'),
                                const SizedBox(height: 4),
                                Wrap(
                                  spacing: 8,
                                  runSpacing: 4,
                                  crossAxisAlignment: WrapCrossAlignment.center,
                                  children: [
                                    Container(
                                      padding: const EdgeInsets.symmetric(
                                        horizontal: 8,
                                        vertical: 2,
                                      ),
                                      decoration: BoxDecoration(
                                        color:
                                            (s.isActive &&
                                                s.status == 'scheduled')
                                            ? Colors.green.withValues(
                                                alpha: 0.15,
                                              )
                                            : Colors.grey.withValues(
                                                alpha: 0.15,
                                              ),
                                        borderRadius: BorderRadius.circular(4),
                                      ),
                                      child: Text(
                                        (s.isActive && s.status == 'scheduled')
                                            ? 'Aktif'
                                            : 'Nonaktif',
                                        style: TextStyle(
                                          color:
                                              (s.isActive &&
                                                  s.status == 'scheduled')
                                              ? Colors.green[800]
                                              : Colors.grey[700],
                                          fontSize: 12,
                                          fontWeight: FontWeight.w600,
                                        ),
                                      ),
                                    ),
                                    if (s.attendanceStatus != null)
                                      AttendanceStatusBadge(
                                        statusCode: s.attendanceStatus,
                                        statusLabel: s.attendanceStatusLabel,
                                      ),
                                  ],
                                ),
                              ],
                            ),
                            trailing: _canWrite
                                ? IconButton(
                                    icon: const Icon(Icons.edit),
                                    onPressed: () => _openScheduleForm(item: s),
                                  )
                                : const Icon(Icons.chevron_right),
                            onTap: () => showDialog<void>(
                              context: context,
                              builder: (ctx) => AlertDialog(
                                title: Text(s.officerName),
                                content: Text(
                                  'Periode tugas: ${s.shiftName} (${s.startTime}–${s.endTime})\nStatus: ${(s.isActive && s.status == 'scheduled') ? 'Aktif' : 'Nonaktif'}\nAbsensi: ${s.attendanceStatusLabel ?? '-'}${s.notes != null && s.notes!.isNotEmpty ? '\nCatatan: ${s.notes}' : ''}',
                                ),
                                actions: [
                                  AppButton.danger(
                                    text: 'Tutup',
                                    onPressed: () => Navigator.pop(ctx),
                                  ),
                                ],
                              ),
                            ),
                          ),
                        ),
                      )
                      .toList(),
                ),
        ),
      ],
    ),
  );

  Widget _attendanceTab() => Column(
    children: [
      Wrap(
        spacing: 8,
        children: [
          TextButton.icon(
            onPressed: _setDateFilter,
            icon: const Icon(Icons.date_range),
            label: const Text('Tanggal'),
          ),
          DropdownButton<String>(
            value: _attendanceStatus.isEmpty ? null : _attendanceStatus,
            hint: const Text('Semua Status'),
            items: const [
              DropdownMenuItem(value: 'hadir', child: Text('Hadir')),
              DropdownMenuItem(value: 'terlambat', child: Text('Terlambat')),
              DropdownMenuItem(
                value: 'belum_hadir',
                child: Text('Belum Hadir'),
              ),
              DropdownMenuItem(
                value: 'tidak_hadir',
                child: Text('Tidak Hadir'),
              ),
              DropdownMenuItem(
                value: 'belum_absen_pulang',
                child: Text('Belum Checkout'),
              ),
            ],
            onChanged: (v) {
              setState(() => _attendanceStatus = v ?? '');
              _loadData();
            },
          ),
          DropdownButton<String?>(
            value: _officerFilter,
            hint: const Text('Petugas'),
            items: [
              const DropdownMenuItem(value: null, child: Text('Semua Petugas')),
              ..._officers.map(
                (o) =>
                    DropdownMenuItem(value: o.userId, child: Text(o.fullName)),
              ),
            ],
            onChanged: (v) {
              setState(() => _officerFilter = v);
              _loadData();
            },
          ),
        ],
      ),
      Expanded(
        child: RefreshIndicator(
          onRefresh: () => _guardedRefresh(_reloadAttendance),
          child: _attendance.isEmpty
              ? ListView(
                  physics: const AlwaysScrollableScrollPhysics(),
                  children: const [
                    SizedBox(height: 220),
                    Center(child: Text('Belum ada catatan absensi.')),
                  ],
                )
              : ListView(
                  physics: const AlwaysScrollableScrollPhysics(),
                  children: _attendance
                      .map(
                        (a) => Card(
                          child: ListTile(
                            title: Text(
                              '${a.officerName} · ${a.shiftName} · ${a.shiftDate}',
                            ),
                            subtitle: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                AttendanceStatusBadge(
                                  statusCode: a.status,
                                  statusLabel: a.statusLabel,
                                ),
                                const SizedBox(height: 4),
                                Text(
                                  'Masuk: ${a.checkedInAt == null ? '-' : DateFormat('dd/MM HH:mm').format(a.checkedInAt!)} · Keluar: ${a.checkedOutAt == null ? '-' : DateFormat('dd/MM HH:mm').format(a.checkedOutAt!)}',
                                ),
                              ],
                            ),
                            onTap: () => showDialog<void>(
                              context: context,
                              builder: (ctx) => AlertDialog(
                                title: Text(a.officerName),
                                content: Text(
                                  'Status: ${a.statusLabel}\nWaktu server masuk: ${a.checkedInAt ?? '-'}\nWaktu server keluar: ${a.checkedOutAt ?? '-'}\nPerangkat masuk: ${a.checkInDeviceName ?? '-'}\nPerangkat keluar: ${a.checkOutDeviceName ?? '-'}\nKoreksi terkunci: ${a.correctionLocked ? 'Ya' : 'Tidak'}',
                                ),
                                actions: [
                                  AppButton.danger(
                                    text: 'Tutup',
                                    onPressed: () => Navigator.pop(ctx),
                                  ),
                                ],
                              ),
                            ),
                          ),
                        ),
                      )
                      .toList(),
                ),
        ),
      ),
    ],
  );

  Widget _statusBadge(String status) {
    Color bg;
    Color fg;
    String label;
    switch (status.toLowerCase().trim()) {
      case 'hadir':
        bg = AppColors.success.withValues(alpha: 0.15);
        fg = AppColors.success;
        label = 'Hadir';
        break;
      case 'belum_hadir':
        bg = AppColors.danger.withValues(alpha: 0.15);
        fg = AppColors.danger;
        label = 'Belum Hadir';
        break;
      case 'izin':
        bg = Colors.blue.withValues(alpha: 0.15);
        fg = Colors.blue;
        label = 'Izin';
        break;
      case 'sakit':
        bg = AppColors.warning.withValues(alpha: 0.15);
        fg = AppColors.warning;
        label = 'Sakit';
        break;
      case 'alpa':
        bg = AppColors.danger.withValues(alpha: 0.15);
        fg = AppColors.danger;
        label = 'Alpa';
        break;
      default:
        bg = Colors.grey.withValues(alpha: 0.15);
        fg = Colors.grey;
        label = status;
    }
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
      decoration: BoxDecoration(
        color: bg,
        borderRadius: BorderRadius.circular(4),
      ),
      child: Text(
        label,
        style: TextStyle(color: fg, fontSize: 11, fontWeight: FontWeight.w700),
      ),
    );
  }

  Widget _decisionBadge(String status) {
    if (status == 'pending') {
      return Container(
        padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
        decoration: BoxDecoration(
          color: AppColors.warning.withValues(alpha: 0.15),
          borderRadius: BorderRadius.circular(4),
        ),
        child: const Text(
          'Pending',
          style: TextStyle(
            color: AppColors.warning,
            fontSize: 10,
            fontWeight: FontWeight.w700,
          ),
        ),
      );
    }
    final isApp = status == 'approved';
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
      decoration: BoxDecoration(
        color: (isApp ? AppColors.success : AppColors.danger).withValues(
          alpha: 0.15,
        ),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Text(
        isApp ? 'Disetujui' : 'Ditolak',
        style: TextStyle(
          color: isApp ? AppColors.success : AppColors.danger,
          fontSize: 10,
          fontWeight: FontWeight.w700,
        ),
      ),
    );
  }

  Widget _buildCorrectionCard(AttendanceCorrection c) {
    final theme = Theme.of(context);
    final canDecideThis =
        _canDecide &&
        c.status == 'pending' &&
        c.requestedBy != (_user?['id']?.toString() ?? '');

    return Card(
      margin: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
      elevation: 1,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(10)),
      child: InkWell(
        onTap: () async {
          final result = await Navigator.push(
            context,
            MaterialPageRoute(
              builder: (_) => CorrectionDetailScreen(correction: c),
            ),
          );
          if (result != null && mounted) {
            await _loadData();
          }
        },
        child: Padding(
          padding: const EdgeInsets.all(12),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              // Header: Petugas, Tanggal, Status
              Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          '${c.officerName} · ${c.shiftDate}',
                          style: theme.textTheme.titleSmall?.copyWith(
                            fontWeight: FontWeight.w700,
                          ),
                        ),
                        if (c.shiftName.isNotEmpty) ...[
                          const SizedBox(height: 2),
                          Text(
                            'Shift: ${c.shiftName}',
                            style: theme.textTheme.bodySmall?.copyWith(
                              color: theme.colorScheme.onSurfaceVariant,
                              fontSize: 11,
                            ),
                          ),
                        ],
                      ],
                    ),
                  ),
                  _correctionDecisionBadge(c.status),
                  if (canDecideThis)
                    PopupMenuButton<bool>(
                      icon: const Icon(Icons.more_vert, size: 20),
                      onSelected: (approve) => _decideCorrection(c, approve),
                      itemBuilder: (_) => const [
                        PopupMenuItem(
                          value: true,
                          child: Row(
                            children: [
                              Icon(
                                Icons.check,
                                color: AppColors.success,
                                size: 18,
                              ),
                              SizedBox(width: 8),
                              Text('Setujui'),
                            ],
                          ),
                        ),
                        PopupMenuItem(
                          value: false,
                          child: Row(
                            children: [
                              Icon(
                                Icons.close,
                                color: AppColors.danger,
                                size: 18,
                              ),
                              SizedBox(width: 8),
                              Text('Tolak'),
                            ],
                          ),
                        ),
                      ],
                    ),
                ],
              ),
              const SizedBox(height: 8),

              // Status change summary
              Row(
                children: [
                  _statusBadge(c.originalStatus),
                  const Padding(
                    padding: EdgeInsets.symmetric(horizontal: 6),
                    child: Icon(Icons.arrow_forward, size: 14),
                  ),
                  _statusBadge(c.requestedStatus),
                  const Spacer(),
                  Text(
                    c.reason.length > 40
                        ? '${c.reason.substring(0, 40)}…'
                        : c.reason,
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
      ),
    );
  }

  Widget _correctionDecisionBadge(String status) {
    final isApp = status == 'approved';
    final isPending = status == 'pending';
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
      decoration: BoxDecoration(
        color:
            (isPending
                    ? AppColors.warning
                    : (isApp ? AppColors.success : AppColors.danger))
                .withValues(alpha: 0.12),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Text(
        isPending ? 'Menunggu' : (isApp ? 'Disetujui' : 'Ditolak'),
        style: TextStyle(
          color: isPending
              ? AppColors.warning
              : (isApp ? AppColors.success : AppColors.danger),
          fontSize: 10,
          fontWeight: FontWeight.w700,
        ),
      ),
    );
  }

  Widget _correctionTab() => RefreshIndicator(
    onRefresh: () => _guardedRefresh(_reloadCorrections),
    child: _corrections.isEmpty
        ? ListView(
            physics: const AlwaysScrollableScrollPhysics(),
            children: const [
              SizedBox(height: 220),
              Center(child: Text('Tidak ada pengajuan koreksi.')),
            ],
          )
        : ListView(
            physics: const AlwaysScrollableScrollPhysics(),
            children: _corrections.map(_buildCorrectionCard).toList(),
          ),
  );

  Widget _patrolFormTab() {
    final theme = Theme.of(context);
    return RefreshIndicator(
      onRefresh: _reloadPatrolTemplates,
      child: ListView(
        padding: const EdgeInsets.all(12),
        children: [
          Card(
            color: AppColors.accent.withValues(alpha: 0.08),
            child: Padding(
              padding: const EdgeInsets.all(12),
              child: Row(
                children: [
                  const Icon(Icons.info_outline, color: AppColors.accent),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Text(
                      'Ambil foto di setiap titik kontrol patroli berikut untuk memastikan keamanan wilayah RT.',
                      style: theme.textTheme.bodySmall?.copyWith(fontSize: 12),
                    ),
                  ),
                ],
              ),
            ),
          ),
          const SizedBox(height: 10),
          if (_patrolTemplates.isEmpty) ...[
            const SizedBox(height: 40),
            const Center(
              child: Text('Tidak ada template titik kontrol aktif.'),
            ),
            const SizedBox(height: 12),
            Center(
              child: OutlinedButton.icon(
                icon: const Icon(Icons.refresh),
                label: const Text('Muat Ulang'),
                onPressed: _reloadPatrolTemplates,
              ),
            ),
          ] else ...[
            ..._patrolTemplates.map((t) {
              final photo = _patrolPhotos[t.id];
              return Card(
                margin: const EdgeInsets.only(bottom: 10),
                child: Padding(
                  padding: const EdgeInsets.all(12),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Row(
                        children: [
                          const Icon(
                            Icons.location_on_outlined,
                            size: 20,
                            color: AppColors.seed,
                          ),
                          const SizedBox(width: 8),
                          Expanded(
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                Text(
                                  t.name,
                                  style: const TextStyle(
                                    fontWeight: FontWeight.bold,
                                    fontSize: 14,
                                  ),
                                ),
                                if (t.locationLabel.isNotEmpty)
                                  Text(
                                    t.locationLabel,
                                    style: TextStyle(
                                      color: theme.colorScheme.onSurfaceVariant,
                                      fontSize: 12,
                                    ),
                                  ),
                              ],
                            ),
                          ),
                          if (photo != null)
                            const Icon(
                              Icons.check_circle,
                              color: AppColors.success,
                              size: 22,
                            ),
                        ],
                      ),
                      const SizedBox(height: 10),
                      if (photo != null) ...[
                        Row(
                          children: [
                            ClipRRect(
                              borderRadius: BorderRadius.circular(8),
                              child: kIsWeb
                                  ? Image.network(
                                      photo.path,
                                      width: 80,
                                      height: 80,
                                      fit: BoxFit.cover,
                                    )
                                  : Image.file(
                                      File(photo.path),
                                      width: 80,
                                      height: 80,
                                      fit: BoxFit.cover,
                                    ),
                            ),
                            const SizedBox(width: 12),
                            Expanded(
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  const Text(
                                    'Foto terlampir',
                                    style: TextStyle(
                                      fontWeight: FontWeight.w600,
                                      fontSize: 12,
                                      color: AppColors.success,
                                    ),
                                  ),
                                  const SizedBox(height: 4),
                                  if (theme.platform == TargetPlatform.iOS)
                                    Wrap(
                                      spacing: 4,
                                      runSpacing: 4,
                                      children: [
                                        TextButton.icon(
                                          icon: const Icon(
                                            Icons.refresh,
                                            size: 16,
                                          ),
                                          label: const Text(
                                            'Ganti',
                                            style: TextStyle(fontSize: 12),
                                          ),
                                          onPressed: () =>
                                              _takePatrolPhoto(t.id),
                                        ),
                                        TextButton.icon(
                                          icon: const Icon(
                                            Icons.delete_outline,
                                            size: 16,
                                            color: AppColors.danger,
                                          ),
                                          label: const Text(
                                            'Hapus',
                                            style: TextStyle(
                                              fontSize: 12,
                                              color: AppColors.danger,
                                            ),
                                          ),
                                          onPressed: () => setState(
                                            () => _patrolPhotos.remove(t.id),
                                          ),
                                        ),
                                      ],
                                    )
                                  else
                                    Row(
                                      children: [
                                        TextButton.icon(
                                          icon: const Icon(
                                            Icons.refresh,
                                            size: 16,
                                          ),
                                          label: const Text(
                                            'Ganti',
                                            style: TextStyle(fontSize: 12),
                                          ),
                                          onPressed: () =>
                                              _takePatrolPhoto(t.id),
                                        ),
                                        TextButton.icon(
                                          icon: const Icon(
                                            Icons.delete_outline,
                                            size: 16,
                                            color: AppColors.danger,
                                          ),
                                          label: const Text(
                                            'Hapus',
                                            style: TextStyle(
                                              fontSize: 12,
                                              color: AppColors.danger,
                                            ),
                                          ),
                                          onPressed: () => setState(
                                            () => _patrolPhotos.remove(t.id),
                                          ),
                                        ),
                                      ],
                                    ),
                                ],
                              ),
                            ),
                          ],
                        ),
                      ] else ...[
                        FilledButton.tonalIcon(
                          icon: const Icon(Icons.camera_alt, size: 18),
                          label: const Text('Ambil Foto Kontrol'),
                          onPressed: () => _takePatrolPhoto(t.id),
                        ),
                      ],
                    ],
                  ),
                ),
              );
            }),
            const SizedBox(height: 10),
            TextField(
              controller: _patrolNotesCtrl,
              maxLines: 2,
              decoration: const InputDecoration(
                labelText: 'Catatan Patroli (Opsional)',
                hintText: 'Cth: Kondisi gang aman, lampu jalan menyala...',
                border: OutlineInputBorder(),
              ),
            ),
            const SizedBox(height: 14),
            FilledButton.icon(
              icon: _submittingPatrol
                  ? const SizedBox(
                      width: 18,
                      height: 18,
                      child: CircularProgressIndicator(
                        strokeWidth: 2,
                        color: Colors.white,
                      ),
                    )
                  : const Icon(Icons.send),
              label: const Text('Kirim Laporan Patroli'),
              onPressed: _submittingPatrol ? null : _submitPatrol,
            ),
            const SizedBox(height: 24),
          ],
        ],
      ),
    );
  }

  Widget _patrolHistoryTab() {
    final theme = Theme.of(context);
    return RefreshIndicator(
      onRefresh: _reloadPatrolBundles,
      child: _patrolBundles.isEmpty
          ? ListView(
              children: const [
                SizedBox(height: 180),
                Center(child: Text('Belum ada riwayat patroli.')),
              ],
            )
          : ListView.builder(
              padding: const EdgeInsets.all(12),
              itemCount: _patrolBundles.length,
              itemBuilder: (ctx, idx) {
                final b = _patrolBundles[idx];
                final officer = b.dutyOfficerName.isNotEmpty
                    ? b.dutyOfficerName
                    : b.createdByName;
                final hasPhoto =
                    b.photos.isNotEmpty && b.photos.first.imageUrl.isNotEmpty;
                return Card(
                  margin: const EdgeInsets.only(bottom: 8),
                  child: ListTile(
                    leading: hasPhoto
                        ? GestureDetector(
                            onTap: () {
                              final items = b.photos
                                  .where((p) => p.imageUrl.isNotEmpty)
                                  .map(
                                    (p) => SecurityPhotoViewerItem(
                                      imageUrl: p.imageUrl,
                                      title: p.templateName.isNotEmpty
                                          ? p.templateName
                                          : 'Titik Kontrol',
                                      subtitle: p.locationLabel.isNotEmpty
                                          ? p.locationLabel
                                          : null,
                                    ),
                                  )
                                  .toList();
                              if (items.isNotEmpty) {
                                SecurityPhotoViewerScreen.show(
                                  context,
                                  photos: items,
                                  initialIndex: 0,
                                );
                              } else {
                                _viewPatrolPhotos(b);
                              }
                            },
                            child: ClipRRect(
                              borderRadius: BorderRadius.circular(8),
                              child: Container(
                                width: 48,
                                height: 48,
                                decoration: BoxDecoration(
                                  border: Border.all(
                                    color: AppColors.lightBorder,
                                  ),
                                  borderRadius: BorderRadius.circular(8),
                                ),
                                child: AuthenticatedNetworkImage(
                                  imageUrl: b.photos.first.imageUrl,
                                  width: 48,
                                  height: 48,
                                  fit: BoxFit.cover,
                                ),
                              ),
                            ),
                          )
                        : const CircleAvatar(
                            backgroundColor: AppColors.hoverTint,
                            child: Icon(
                              Icons.local_police,
                              color: AppColors.seed,
                            ),
                          ),
                    title: Text(
                      officer,
                      style: const TextStyle(fontWeight: FontWeight.bold),
                    ),
                    subtitle: Text(
                      '${DateFormat('dd MMM yyyy, HH:mm').format(b.submittedAt)} · ${b.photoCount} Foto Titik Kontrol\nCatatan: ${b.notes ?? '-'}',
                    ),
                    isThreeLine: true,
                    trailing: const Icon(Icons.arrow_forward_ios, size: 14),
                    onTap: () => _viewPatrolPhotos(b),
                  ),
                );
              },
            ),
    );
  }

  Widget _paketFormTab() {
    final theme = Theme.of(context);
    return ListView(
      padding: const EdgeInsets.all(12),
      children: [
        // Section: Warga
        Card(
          child: Padding(
            padding: const EdgeInsets.all(12),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const Text(
                  'Penerima Paket (Warga RT)',
                  style: TextStyle(fontWeight: FontWeight.bold, fontSize: 14),
                ),
                const SizedBox(height: 8),
                if (_selectedWarga != null) ...[
                  Container(
                    padding: const EdgeInsets.all(10),
                    decoration: BoxDecoration(
                      color: AppColors.accent.withValues(alpha: 0.1),
                      borderRadius: BorderRadius.circular(8),
                      border: Border.all(
                        color: AppColors.accent.withValues(alpha: 0.3),
                      ),
                    ),
                    child: Row(
                      children: [
                        const Icon(Icons.person, color: AppColors.accent),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                _selectedWarga!.fullName,
                                style: const TextStyle(
                                  fontWeight: FontWeight.bold,
                                ),
                              ),
                              Text(
                                'No. Rumah: ${_selectedWarga!.houseNumber}',
                                style: const TextStyle(fontSize: 12),
                              ),
                            ],
                          ),
                        ),
                        IconButton(
                          icon: const Icon(Icons.close),
                          onPressed: () =>
                              setState(() => _selectedWarga = null),
                        ),
                      ],
                    ),
                  ),
                ] else ...[
                  TextField(
                    controller: _wargaSearchCtrl,
                    onChanged: _searchWarga,
                    decoration: InputDecoration(
                      labelText: 'Cari Nama Warga atau No. Rumah',
                      hintText: 'Ketik minimal 1 huruf...',
                      prefixIcon: const Icon(Icons.search),
                      suffixIcon: _searchingWarga
                          ? const SizedBox(
                              width: 20,
                              height: 20,
                              child: Padding(
                                padding: EdgeInsets.all(10),
                                child: CircularProgressIndicator(
                                  strokeWidth: 2,
                                ),
                              ),
                            )
                          : null,
                      border: const OutlineInputBorder(),
                      isDense: true,
                    ),
                  ),
                  if (_wargaSearchCtrl.text.trim().isNotEmpty &&
                      !_searchingWarga &&
                      _wargaResults.isEmpty)
                    Padding(
                      padding: const EdgeInsets.only(top: 8),
                      child: Text(
                        'Tidak ada warga ditemukan dengan kata kunci "${_wargaSearchCtrl.text.trim()}".',
                        style: TextStyle(
                          color: theme.colorScheme.onSurfaceVariant,
                          fontSize: 12,
                          fontStyle: FontStyle.italic,
                        ),
                      ),
                    ),
                  if (_wargaResults.isNotEmpty) ...[
                    const SizedBox(height: 6),
                    Container(
                      constraints: const BoxConstraints(maxHeight: 180),
                      decoration: BoxDecoration(
                        border: Border.all(color: Colors.grey.shade300),
                        borderRadius: BorderRadius.circular(6),
                      ),
                      child: ListView.builder(
                        shrinkWrap: true,
                        itemCount: _wargaResults.length,
                        itemBuilder: (ctx, idx) {
                          final w = _wargaResults[idx];
                          return ListTile(
                            dense: true,
                            title: Text(
                              w.fullName,
                              style: const TextStyle(
                                fontWeight: FontWeight.w600,
                              ),
                            ),
                            subtitle: Text('Rumah: ${w.houseNumber}'),
                            onTap: () {
                              setState(() {
                                _selectedWarga = w;
                                _wargaResults.clear();
                                _wargaSearchCtrl.clear();
                              });
                            },
                          );
                        },
                      ),
                    ),
                  ],
                ],
              ],
            ),
          ),
        ),
        const SizedBox(height: 12),

        // Section: Items
        ..._paketDraftItems.asMap().entries.map((entry) {
          final idx = entry.key;
          final item = entry.value;
          return Card(
            margin: const EdgeInsets.only(bottom: 10),
            child: Padding(
              padding: const EdgeInsets.all(12),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    mainAxisAlignment: MainAxisAlignment.spaceBetween,
                    children: [
                      Text(
                        'Paket #${idx + 1}',
                        style: const TextStyle(
                          fontWeight: FontWeight.bold,
                          fontSize: 13,
                        ),
                      ),
                      if (_paketDraftItems.length > 1)
                        IconButton(
                          icon: const Icon(
                            Icons.delete_outline,
                            color: AppColors.danger,
                            size: 20,
                          ),
                          onPressed: () => _removePaketDraftItem(idx),
                        ),
                    ],
                  ),
                  const SizedBox(height: 6),
                  TextField(
                    controller: item.courierCtrl,
                    decoration: const InputDecoration(
                      labelText: 'Ekspedisi / Kurir',
                      hintText: 'Cth: JNE, J&T, SiCepat, Shopee...',
                      border: OutlineInputBorder(),
                      isDense: true,
                    ),
                  ),
                  const SizedBox(height: 8),
                  TextField(
                    controller: item.resiCtrl,
                    decoration: const InputDecoration(
                      labelText: 'Nomor Resi (Opsional)',
                      hintText: 'Cth: JP1234567890',
                      border: OutlineInputBorder(),
                      isDense: true,
                    ),
                  ),
                  const SizedBox(height: 8),
                  TextField(
                    controller: item.descCtrl,
                    decoration: const InputDecoration(
                      labelText: 'Deskripsi Paket',
                      hintText: 'Cth: Kardus coklat sedang / Plastik hitam',
                      border: OutlineInputBorder(),
                      isDense: true,
                    ),
                  ),
                  const SizedBox(height: 8),
                  if (item.photo != null) ...[
                    Row(
                      children: [
                        ClipRRect(
                          borderRadius: BorderRadius.circular(6),
                          child: kIsWeb
                              ? Image.network(
                                  item.photo!.path,
                                  width: 60,
                                  height: 60,
                                  fit: BoxFit.cover,
                                )
                              : Image.file(
                                  File(item.photo!.path),
                                  width: 60,
                                  height: 60,
                                  fit: BoxFit.cover,
                                ),
                        ),
                        const SizedBox(width: 10),
                        const Expanded(
                          child: Text(
                            'Foto paket terlampir',
                            style: TextStyle(
                              color: AppColors.success,
                              fontSize: 12,
                            ),
                          ),
                        ),
                        IconButton(
                          icon: const Icon(Icons.close, color: Colors.red),
                          onPressed: () => setState(() => item.photo = null),
                        ),
                      ],
                    ),
                  ] else ...[
                    OutlinedButton.icon(
                      icon: const Icon(Icons.camera_alt, size: 16),
                      label: const Text('Foto Paket'),
                      onPressed: () => _pickPaketItemPhoto(item),
                    ),
                  ],
                ],
              ),
            ),
          );
        }),

        OutlinedButton.icon(
          icon: const Icon(Icons.add),
          label: const Text('Tambah Paket Lain (Multi-Item)'),
          onPressed: _addPaketDraftItem,
        ),
        const SizedBox(height: 14),

        FilledButton.icon(
          icon: _submittingPaket
              ? const SizedBox(
                  width: 18,
                  height: 18,
                  child: CircularProgressIndicator(
                    strokeWidth: 2,
                    color: Colors.white,
                  ),
                )
              : const Icon(Icons.save),
          label: const Text('Simpan Penitipan Paket'),
          onPressed: _submittingPaket ? null : _submitPaket,
        ),
        const SizedBox(height: 24),
      ],
    );
  }

  void _openPaketDetailModal(PaketReport report) {
    showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Colors.transparent,
      builder: (sheetCtx) {
        final theme = Theme.of(sheetCtx);
        final isDark = theme.brightness == Brightness.dark;

        return DraggableScrollableSheet(
          initialChildSize: 0.85,
          minChildSize: 0.45,
          maxChildSize: 0.95,
          expand: false,
          builder: (ctx, scrollController) {
            return Container(
              decoration: BoxDecoration(
                color: isDark ? const Color(0xFF1E293B) : Colors.white,
                borderRadius: const BorderRadius.vertical(
                  top: Radius.circular(20),
                ),
              ),
              child: Column(
                children: [
                  Padding(
                    padding: const EdgeInsets.only(top: 12, bottom: 4),
                    child: Container(
                      width: 40,
                      height: 4,
                      decoration: BoxDecoration(
                        color: Colors.grey.withValues(alpha: 0.4),
                        borderRadius: BorderRadius.circular(2),
                      ),
                    ),
                  ),
                  Padding(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 16,
                      vertical: 8,
                    ),
                    child: Row(
                      mainAxisAlignment: MainAxisAlignment.spaceBetween,
                      children: [
                        const Text(
                          'Detail Paket',
                          style: TextStyle(
                            fontSize: 16,
                            fontWeight: FontWeight.bold,
                          ),
                        ),
                        IconButton(
                          key: const Key('paket_modal_close_button'),
                          icon: const Icon(Icons.close),
                          tooltip: 'Tutup',
                          onPressed: () => Navigator.of(sheetCtx).pop(),
                        ),
                      ],
                    ),
                  ),
                  const Divider(height: 1),
                  Expanded(
                    child: PaketDetailContent(report: report, isModal: true),
                  ),
                ],
              ),
            );
          },
        );
      },
    );
  }

  Future<void> _exportPaketReports({required bool isPdf}) async {
    if (_exportingPaket) return;
    setState(() => _exportingPaket = true);
    try {
      final api = ref.read(securityApiClientProvider);
      final bytes = isPdf
          ? await api.exportPaketReportsPdf(status: _paketFilterStatus)
          : await api.exportPaketReportsXlsx(status: _paketFilterStatus);
      final ext = isPdf ? 'pdf' : 'xlsx';
      final fileBase = 'Laporan-Paket-semua-periode';
      final saved = await FileSaver.instance.saveAs(
        name: fileBase,
        bytes: bytes,
        mimeType: isPdf ? MimeType.pdf : MimeType.microsoftExcel,
        fileExtension: ext,
      );
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(
            saved != null
                ? '${ext.toUpperCase()} berhasil disimpan: $fileBase.$ext'
                : 'Penyimpanan ${ext.toUpperCase()} dibatalkan.',
          ),
        ),
      );
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(
        context,
      ).showSnackBar(SnackBar(content: Text('Gagal mengekspor Paket: $e')));
    } finally {
      if (mounted) setState(() => _exportingPaket = false);
    }
  }

  Widget _paketListTab() {
    final theme = Theme.of(context);
    final filtered = _paketReports.where((r) {
      if (_paketFilterStatus.isEmpty) return true;
      if (_paketFilterStatus == 'dititipkan') {
        return r.overallStatus == 'dititipkan';
      }
      if (_paketFilterStatus == 'sudah_diambil') {
        return r.overallStatus == 'sudah_diambil';
      }
      return true;
    }).toList();

    return Column(
      children: [
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
          child: Row(
            children: [
              ChoiceChip(
                label: const Text('Semua'),
                selected: _paketFilterStatus == '',
                onSelected: (_) => setState(() => _paketFilterStatus = ''),
              ),
              const SizedBox(width: 8),
              ChoiceChip(
                label: const Text('Dititipkan'),
                selected: _paketFilterStatus == 'dititipkan',
                onSelected: (_) =>
                    setState(() => _paketFilterStatus = 'dititipkan'),
              ),
              const SizedBox(width: 8),
              ChoiceChip(
                label: const Text('Sudah Diambil'),
                selected: _paketFilterStatus == 'sudah_diambil',
                onSelected: (_) =>
                    setState(() => _paketFilterStatus = 'sudah_diambil'),
              ),
            ],
          ),
        ),
        Padding(
          padding: const EdgeInsets.fromLTRB(12, 0, 12, 8),
          child: Row(
            children: [
              Expanded(
                child: ElevatedButton.icon(
                  key: const Key('paket-report-export-pdf'),
                  onPressed: _exportingPaket
                      ? null
                      : () => _exportPaketReports(isPdf: true),
                  icon: _exportingPaket
                      ? const SizedBox(
                          width: 14,
                          height: 14,
                          child: CircularProgressIndicator(
                            strokeWidth: 2,
                            color: Colors.white,
                          ),
                        )
                      : const Icon(Icons.picture_as_pdf, size: 16),
                  label: Text(_exportingPaket ? 'Membuat PDF…' : 'PDF'),
                  style: ElevatedButton.styleFrom(
                    backgroundColor: AppColors.danger,
                    foregroundColor: Colors.white,
                    elevation: 0,
                    padding: const EdgeInsets.symmetric(vertical: 10),
                  ),
                ),
              ),
              const SizedBox(width: 8),
              Expanded(
                child: ElevatedButton.icon(
                  key: const Key('paket-report-export-xlsx'),
                  onPressed: _exportingPaket
                      ? null
                      : () => _exportPaketReports(isPdf: false),
                  icon: _exportingPaket
                      ? const SizedBox(
                          width: 14,
                          height: 14,
                          child: CircularProgressIndicator(
                            strokeWidth: 2,
                            color: Colors.white,
                          ),
                        )
                      : const Icon(Icons.table_chart, size: 16),
                  label: Text(_exportingPaket ? 'Membuat XLSX…' : 'XLSX'),
                  style: ElevatedButton.styleFrom(
                    backgroundColor: AppColors.success,
                    foregroundColor: Colors.white,
                    elevation: 0,
                    padding: const EdgeInsets.symmetric(vertical: 10),
                  ),
                ),
              ),
            ],
          ),
        ),
        Expanded(
          child: RefreshIndicator(
            onRefresh: _reloadPaketReports,
            child: filtered.isEmpty
                ? ListView(
                    children: [
                      const SizedBox(height: 180),
                      Center(
                        child: Text(
                          _paketFilterStatus == 'dititipkan'
                              ? 'Tidak ada paket yang dititipkan di Pos Security.'
                              : 'Tidak ada paket.',
                        ),
                      ),
                    ],
                  )
                : ListView.builder(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 12,
                      vertical: 4,
                    ),
                    itemCount: filtered.length,
                    itemBuilder: (ctx, idx) {
                      final r = filtered[idx];
                      return Card(
                        key: Key('paket_report_card_${r.id}'),
                        margin: const EdgeInsets.only(bottom: 10),
                        clipBehavior: Clip.antiAlias,
                        child: InkWell(
                          key: Key('paket_report_tap_${r.id}'),
                          onTap: () => _openPaketDetailModal(r),
                          child: Padding(
                            padding: const EdgeInsets.all(12),
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                Row(
                                  crossAxisAlignment: CrossAxisAlignment.start,
                                  children: [
                                    const Icon(
                                      Icons.inventory_2,
                                      color: AppColors.seed,
                                      size: 22,
                                    ),
                                    const SizedBox(width: 8),
                                    Expanded(
                                      child: Column(
                                        crossAxisAlignment:
                                            CrossAxisAlignment.start,
                                        children: [
                                          Text(
                                            '${r.receiverName} (${r.receiverHouseNumber})',
                                            style: const TextStyle(
                                              fontWeight: FontWeight.bold,
                                              fontSize: 14,
                                            ),
                                          ),
                                          Text(
                                            'Diterima: ${DateFormat('dd MMM yyyy, HH:mm').format(r.createdAt)} · Petugas: ${r.createdByName}',
                                            style: TextStyle(
                                              color: theme
                                                  .colorScheme
                                                  .onSurfaceVariant,
                                              fontSize: 11,
                                            ),
                                          ),
                                        ],
                                      ),
                                    ),
                                  ],
                                ),
                                const Divider(height: 16),
                                ...r.items.map((it) {
                                  final isDititipkan =
                                      it.status == 'dititipkan';
                                  final hours = DateTime.now()
                                      .difference(it.createdAt)
                                      .inHours;
                                  final isOverdue = isDititipkan && hours >= 24;

                                  return Container(
                                    margin: const EdgeInsets.only(bottom: 8),
                                    padding: const EdgeInsets.all(8),
                                    decoration: BoxDecoration(
                                      color: theme
                                          .colorScheme
                                          .surfaceContainerHighest
                                          .withValues(alpha: 0.25),
                                      borderRadius: BorderRadius.circular(6),
                                    ),
                                    child: Column(
                                      crossAxisAlignment:
                                          CrossAxisAlignment.start,
                                      children: [
                                        Row(
                                          children: [
                                            Expanded(
                                              child: Text(
                                                it.description ?? 'Paket',
                                                style: const TextStyle(
                                                  fontWeight: FontWeight.w600,
                                                  fontSize: 13,
                                                ),
                                              ),
                                            ),
                                            if (isOverdue)
                                              Container(
                                                padding:
                                                    const EdgeInsets.symmetric(
                                                      horizontal: 6,
                                                      vertical: 2,
                                                    ),
                                                decoration: BoxDecoration(
                                                  color: AppColors.danger
                                                      .withValues(alpha: 0.15),
                                                  borderRadius:
                                                      BorderRadius.circular(4),
                                                ),
                                                child: Text(
                                                  '> 24 Jam ($hours jam)',
                                                  style: const TextStyle(
                                                    color: AppColors.danger,
                                                    fontSize: 10,
                                                    fontWeight: FontWeight.bold,
                                                  ),
                                                ),
                                              )
                                            else if (isDititipkan)
                                              Container(
                                                padding:
                                                    const EdgeInsets.symmetric(
                                                      horizontal: 6,
                                                      vertical: 2,
                                                    ),
                                                decoration: BoxDecoration(
                                                  color: AppColors.warning
                                                      .withValues(alpha: 0.15),
                                                  borderRadius:
                                                      BorderRadius.circular(4),
                                                ),
                                                child: const Text(
                                                  'Dititipkan',
                                                  style: TextStyle(
                                                    color: AppColors.warning,
                                                    fontSize: 10,
                                                    fontWeight: FontWeight.bold,
                                                  ),
                                                ),
                                              )
                                            else
                                              Container(
                                                padding:
                                                    const EdgeInsets.symmetric(
                                                      horizontal: 6,
                                                      vertical: 2,
                                                    ),
                                                decoration: BoxDecoration(
                                                  color: AppColors.success
                                                      .withValues(alpha: 0.15),
                                                  borderRadius:
                                                      BorderRadius.circular(4),
                                                ),
                                                child: const Text(
                                                  'Sudah Diambil',
                                                  style: TextStyle(
                                                    color: AppColors.success,
                                                    fontSize: 10,
                                                    fontWeight: FontWeight.bold,
                                                  ),
                                                ),
                                              ),
                                          ],
                                        ),
                                        if (it.photos.isNotEmpty) ...[
                                          const SizedBox(height: 8),
                                          SizedBox(
                                            height: 56,
                                            child: ListView.separated(
                                              scrollDirection: Axis.horizontal,
                                              itemCount: it.photos.length,
                                              separatorBuilder: (_, _) =>
                                                  const SizedBox(width: 8),
                                              itemBuilder: (ctx, pIdx) {
                                                final photo = it.photos[pIdx];
                                                return GestureDetector(
                                                  onTap: () {
                                                    final viewerItems = it
                                                        .photos
                                                        .where(
                                                          (p) => p
                                                              .imageUrl
                                                              .isNotEmpty,
                                                        )
                                                        .map(
                                                          (
                                                            p,
                                                          ) => SecurityPhotoViewerItem(
                                                            imageUrl:
                                                                p.imageUrl,
                                                            title:
                                                                it.description ??
                                                                'Paket',
                                                            subtitle:
                                                                photo.photoType ==
                                                                    'bukti_pengambilan'
                                                                ? 'Bukti Pengambilan'
                                                                : 'Foto Paket',
                                                          ),
                                                        )
                                                        .toList();
                                                    if (viewerItems
                                                        .isNotEmpty) {
                                                      SecurityPhotoViewerScreen.show(
                                                        context,
                                                        photos: viewerItems,
                                                        initialIndex:
                                                            pIdx <
                                                                viewerItems
                                                                    .length
                                                            ? pIdx
                                                            : 0,
                                                      );
                                                    } else {
                                                      _viewPaketPhotos(it);
                                                    }
                                                  },
                                                  child: ClipRRect(
                                                    borderRadius:
                                                        BorderRadius.circular(
                                                          6,
                                                        ),
                                                    child: Container(
                                                      width: 56,
                                                      height: 56,
                                                      decoration: BoxDecoration(
                                                        border: Border.all(
                                                          color: AppColors
                                                              .lightBorder,
                                                        ),
                                                        borderRadius:
                                                            BorderRadius.circular(
                                                              6,
                                                            ),
                                                      ),
                                                      child:
                                                          photo
                                                              .imageUrl
                                                              .isNotEmpty
                                                          ? AuthenticatedNetworkImage(
                                                              imageUrl: photo
                                                                  .imageUrl,
                                                              width: 56,
                                                              height: 56,
                                                              fit: BoxFit.cover,
                                                            )
                                                          : const Center(
                                                              child: Icon(
                                                                Icons
                                                                    .broken_image,
                                                                size: 20,
                                                              ),
                                                            ),
                                                    ),
                                                  ),
                                                );
                                              },
                                            ),
                                          ),
                                        ],
                                        const SizedBox(height: 6),
                                        Row(
                                          mainAxisAlignment:
                                              MainAxisAlignment.spaceBetween,
                                          children: [
                                            if (it.photos.isNotEmpty)
                                              TextButton.icon(
                                                icon: const Icon(
                                                  Icons.photo_outlined,
                                                  size: 16,
                                                ),
                                                label: Text(
                                                  'Foto (${it.photos.length})',
                                                  style: const TextStyle(
                                                    fontSize: 11,
                                                  ),
                                                ),
                                                onPressed: () =>
                                                    _viewPaketPhotos(it),
                                              )
                                            else
                                              const SizedBox.shrink(),
                                            if (isDititipkan &&
                                                _canPaketStatusChange)
                                              FilledButton.tonalIcon(
                                                icon: const Icon(
                                                  Icons.assignment_turned_in,
                                                  size: 16,
                                                ),
                                                label: const Text(
                                                  'Serah Terima',
                                                  style: TextStyle(
                                                    fontSize: 12,
                                                  ),
                                                ),
                                                onPressed: () =>
                                                    _openSerahTerimaDialog(
                                                      r,
                                                      it,
                                                    ),
                                              ),
                                            if (!isDititipkan &&
                                                it.statusChangedAt != null)
                                              Text(
                                                'Diambil: ${DateFormat('dd/MM HH:mm').format(it.statusChangedAt!)}',
                                                style: TextStyle(
                                                  color: theme
                                                      .colorScheme
                                                      .onSurfaceVariant,
                                                  fontSize: 11,
                                                ),
                                              ),
                                          ],
                                        ),
                                      ],
                                    ),
                                  );
                                }),
                              ],
                            ),
                          ),
                        ),
                      );
                    },
                  ),
          ),
        ),
      ],
    );
  }

  Widget _guestTab() => !_canGuestRead
      ? const Center(child: Text('Tidak memiliki izin membaca Buku Tamu.'))
      : Column(
          children: [
            Padding(
              padding: const EdgeInsets.all(12),
              child: TextField(
                onChanged: _debounceGuestSearch,
                decoration: InputDecoration(
                  hintText: 'Cari nama atau tujuan kunjungan...',
                  prefixIcon: const Icon(Icons.search),
                  suffixIcon: IconButton(
                    onPressed: () => _loadGuestSearch(''),
                    icon: const Icon(Icons.clear),
                  ),
                  border: const OutlineInputBorder(),
                  isDense: true,
                ),
              ),
            ),
            Expanded(
              child: RefreshIndicator(
                onRefresh: () => _guardedRefresh(_reloadGuests),
                child: _loading
                    ? ListView(
                        physics: const AlwaysScrollableScrollPhysics(),
                        children: const [
                          SizedBox(height: 220),
                          Center(child: CircularProgressIndicator()),
                        ],
                      )
                    : _error != null
                    ? ListView(
                        physics: const AlwaysScrollableScrollPhysics(),
                        children: [
                          const SizedBox(height: 220),
                          Center(
                            child: Text(_error!, textAlign: TextAlign.center),
                          ),
                        ],
                      )
                    : _guests.isEmpty
                    ? ListView(
                        physics: const AlwaysScrollableScrollPhysics(),
                        children: const [
                          SizedBox(height: 220),
                          Center(child: Text('Tidak ada catatan Buku Tamu.')),
                        ],
                      )
                    : ListView(
                        physics: const AlwaysScrollableScrollPhysics(),
                        children: _guests
                            .map(
                              (g) => Card(
                                child: ListTile(
                                  title: Text(
                                    '${g.guestName} → ${g.destinationLabel}',
                                  ),
                                  subtitle: Column(
                                    crossAxisAlignment:
                                        CrossAxisAlignment.start,
                                    mainAxisSize: MainAxisSize.min,
                                    children: [
                                      GuestVisitStatusBadge(
                                        checkedOutAt: g.checkedOutAt,
                                      ),
                                      const SizedBox(height: 4),
                                      Text(
                                        '${g.purpose}\nMasuk: ${DateFormat('dd/MM HH:mm').format(g.checkedInAt.toLocal())} · ${g.checkedOutAt == null ? 'Belum keluar' : 'Keluar: ${DateFormat('dd/MM HH:mm').format(g.checkedOutAt!.toLocal())}'}\n${_guestDurationLabel(g)}',
                                      ),
                                    ],
                                  ),
                                  isThreeLine: true,
                                  trailing: const Icon(Icons.chevron_right),
                                  onTap: () => _showGuestDetail(g),
                                ),
                              ),
                            )
                            .toList(),
                      ),
              ),
            ),
            if (_guestTotal > 25)
              Row(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  IconButton(
                    onPressed: _guestPage > 1
                        ? () => _loadGuestPage(_guestPage - 1)
                        : null,
                    icon: const Icon(Icons.chevron_left),
                  ),
                  Text('Halaman $_guestPage · $_guestTotal catatan'),
                  IconButton(
                    onPressed: _guestPage * 25 < _guestTotal
                        ? () => _loadGuestPage(_guestPage + 1)
                        : null,
                    icon: const Icon(Icons.chevron_right),
                  ),
                ],
              ),
          ],
        );

  Widget _deviceTab() => RefreshIndicator(
    onRefresh: () => _guardedRefresh(_reloadDevices),
    child: ListView(
      physics: const AlwaysScrollableScrollPhysics(),
      padding: const EdgeInsets.all(12),
      children: [
        if (_canManageDevices) const AttendanceMethodSettingsSection(),
        if (_devices.isEmpty)
          const Padding(
            padding: EdgeInsets.only(top: 120),
            child: Center(child: Text('Belum ada perangkat pos.')),
          )
        else
          ..._devices.map(
            (d) => Card(
              child: ListTile(
                title: Text(d.deviceName),
                subtitle: Text(
                  '${d.locationLabel} · ${d.isActive ? 'Aktif' : 'Nonaktif'} · ${d.isPaired ? 'Terpasang' : 'Belum dipasangkan'}',
                ),
                trailing: _canManageDevices && d.isActive
                    ? Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          IconButton(
                            icon: const Icon(Icons.vpn_key_outlined),
                            color: AppColors.accent,
                            tooltip: 'Token Baru',
                            onPressed: () => _rotatePairingToken(d),
                          ),
                          IconButton(
                            icon: const Icon(Icons.power_settings_new),
                            tooltip: 'Cabut',
                            onPressed: () => _revokeDevice(d),
                          ),
                        ],
                      )
                    : null,
              ),
            ),
          ),
      ],
    ),
  );

  void _ensureGuestTicker() {
    final hasActive = _guests.any((g) => g.checkedOutAt == null);
    if (hasActive && _guestTicker == null) {
      _guestTicker = Timer.periodic(const Duration(seconds: 30), (_) {
        if (!mounted) return;
        setState(() {});
      });
    } else if (!hasActive) {
      _guestTicker?.cancel();
      _guestTicker = null;
    }
  }

  String _guestDurationLabel(GuestBookEntry g) {
    return guest_duration.guestVisitDurationLabel(
      g.checkedInAt,
      g.checkedOutAt,
    );
  }
}

class _ShiftFormDialog extends StatefulWidget {
  final ShiftConfig? item;
  final SecurityApiClient api;
  final TimeOfDay initialStartTime;
  final TimeOfDay initialEndTime;

  const _ShiftFormDialog({
    required this.item,
    required this.api,
    required this.initialStartTime,
    required this.initialEndTime,
  });

  @override
  State<_ShiftFormDialog> createState() => _ShiftFormDialogState();
}

class _ShiftFormDialogState extends State<_ShiftFormDialog> {
  final _formKey = GlobalKey<FormState>();
  late final TextEditingController _nameController;
  late final TextEditingController _toleranceController;
  late final TextEditingController _absentCutoffController;
  late final TextEditingController _checkInBeforeController;
  late final TextEditingController _checkInAfterController;
  late final TextEditingController _missingCheckoutController;
  late TimeOfDay _startTime;
  late TimeOfDay _endTime;
  late bool _crosses;
  late bool _isActive;
  bool _isSubmitting = false;
  String? _formError;
  late final FormSnapshot _snapshot;

  Map<String, Object?> _currentValues() => {
    'name': _nameController.text,
    'tolerance': _toleranceController.text,
    'absentCutoff': _absentCutoffController.text,
    'checkInBefore': _checkInBeforeController.text,
    'checkInAfter': _checkInAfterController.text,
    'missingCheckout': _missingCheckoutController.text,
    'startHour': _startTime.hour,
    'startMinute': _startTime.minute,
    'endHour': _endTime.hour,
    'endMinute': _endTime.minute,
    'crosses': _crosses,
    'isActive': _isActive,
  };

  bool get _isDirty => _snapshot.isDirty(_currentValues());

  bool _isEndBeforeOrEqualStart(TimeOfDay s, TimeOfDay e) =>
      (e.hour * 60 + e.minute) <= (s.hour * 60 + s.minute);

  @override
  void initState() {
    super.initState();
    _nameController = TextEditingController(text: widget.item?.name ?? '');
    _toleranceController = TextEditingController(
      text: '${widget.item?.latenessToleranceMinutes ?? 15}',
    );
    _absentCutoffController = TextEditingController(
      text: '${widget.item?.absentCutoffMinutes ?? 60}',
    );
    _checkInBeforeController = TextEditingController(
      text: '${widget.item?.checkInWindowBeforeMinutes ?? 30}',
    );
    _checkInAfterController = TextEditingController(
      text: '${widget.item?.checkInWindowAfterMinutes ?? 60}',
    );
    _missingCheckoutController = TextEditingController(
      text: '${widget.item?.missingCheckoutCutoffMinutes ?? 120}',
    );
    _startTime = widget.initialStartTime;
    _endTime = widget.initialEndTime;
    _crosses =
        widget.item?.crossesMidnight ??
        _isEndBeforeOrEqualStart(_startTime, _endTime);
    _isActive = widget.item?.isActive ?? true;
    _snapshot = FormSnapshot(_currentValues());
  }

  @override
  void dispose() {
    _nameController.dispose();
    _toleranceController.dispose();
    _absentCutoffController.dispose();
    _checkInBeforeController.dispose();
    _checkInAfterController.dispose();
    _missingCheckoutController.dispose();
    super.dispose();
  }

  Future<void> _submit() async {
    if (!_formKey.currentState!.validate()) {
      return;
    }
    if (_startTime.hour == _endTime.hour &&
        _startTime.minute == _endTime.minute) {
      setState(() {
        _formError = 'Jam mulai dan jam selesai tidak boleh sama';
      });
      return;
    }
    setState(() {
      _isSubmitting = true;
      _formError = null;
    });

    final crossesMidnight =
        _crosses || _isEndBeforeOrEqualStart(_startTime, _endTime);
    final payload = {
      'name': _nameController.text.trim(),
      'start_time':
          '${_startTime.hour.toString().padLeft(2, '0')}:${_startTime.minute.toString().padLeft(2, '0')}',
      'end_time':
          '${_endTime.hour.toString().padLeft(2, '0')}:${_endTime.minute.toString().padLeft(2, '0')}',
      'crosses_midnight': crossesMidnight,
      'lateness_tolerance_minutes':
          int.tryParse(_toleranceController.text.trim()) ?? 15,
      'absent_cutoff_minutes':
          int.tryParse(_absentCutoffController.text.trim()) ?? 60,
      'check_in_window_before_minutes':
          int.tryParse(_checkInBeforeController.text.trim()) ?? 30,
      'check_in_window_after_minutes':
          int.tryParse(_checkInAfterController.text.trim()) ?? 60,
      'missing_checkout_cutoff_minutes':
          int.tryParse(_missingCheckoutController.text.trim()) ?? 120,
      'is_active': _isActive,
    };

    try {
      if (widget.item == null) {
        await widget.api.createManagerShift(payload);
      } else {
        await widget.api.updateManagerShift(widget.item!.id, payload);
      }
      if (mounted) {
        Navigator.pop(context, _nameController.text.trim());
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _isSubmitting = false;
          _formError = e.toString().replaceFirst(RegExp(r'^Exception:\s*'), '');
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    return GuardedFormModalScope(
      isDirty: () => _isDirty,
      isSaving: () => _isSubmitting,
      popResult: null,
      child: AlertDialog(
        title: Text(widget.item == null ? 'Tambah Shift' : 'Ubah Shift'),
        content: SingleChildScrollView(
          child: Form(
            key: _formKey,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                if (_formError != null) ...[
                  Container(
                    padding: const EdgeInsets.all(10),
                    margin: const EdgeInsets.only(bottom: 12),
                    decoration: BoxDecoration(
                      color: Theme.of(context).colorScheme.errorContainer,
                      borderRadius: BorderRadius.circular(8),
                    ),
                    child: Row(
                      children: [
                        Icon(
                          Icons.error_outline,
                          size: 18,
                          color: Theme.of(context).colorScheme.error,
                        ),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            _formError!,
                            style: TextStyle(
                              color: Theme.of(context).colorScheme.error,
                              fontSize: 13,
                            ),
                          ),
                        ),
                      ],
                    ),
                  ),
                ],
                TextFormField(
                  key: const Key('shift_name_field'),
                  controller: _nameController,
                  enabled: !_isSubmitting,
                  decoration: const InputDecoration(
                    labelText: 'Nama Shift *',
                    hintText: 'Contoh: Shift Malam',
                  ),
                  validator: (v) {
                    final trimmed = v?.trim() ?? '';
                    if (trimmed.isEmpty) {
                      return 'Nama shift wajib diisi';
                    }
                    if (trimmed.length < 2 || trimmed.length > 80) {
                      return 'Nama shift harus antara 2 dan 80 karakter';
                    }
                    return null;
                  },
                ),
                const SizedBox(height: 8),
                ListTile(
                  key: const Key('shift_start_time_tile'),
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Jam Mulai (WIB) *'),
                  subtitle: Text(
                    '${_startTime.hour.toString().padLeft(2, '0')}:${_startTime.minute.toString().padLeft(2, '0')}',
                  ),
                  trailing: const Icon(
                    Icons.access_time,
                    color: AppColors.accent,
                  ),
                  onTap: _isSubmitting
                      ? null
                      : () async {
                          final picked = await showTimePicker(
                            context: context,
                            initialTime: _startTime,
                          );
                          if (picked != null && mounted) {
                            setState(() {
                              _startTime = picked;
                              if (_isEndBeforeOrEqualStart(
                                _startTime,
                                _endTime,
                              )) {
                                _crosses = true;
                              }
                              _formError = null;
                            });
                          }
                        },
                ),
                ListTile(
                  key: const Key('shift_end_time_tile'),
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Jam Selesai (WIB) *'),
                  subtitle: Text(
                    '${_endTime.hour.toString().padLeft(2, '0')}:${_endTime.minute.toString().padLeft(2, '0')}',
                  ),
                  trailing: const Icon(
                    Icons.access_time,
                    color: AppColors.accent,
                  ),
                  onTap: _isSubmitting
                      ? null
                      : () async {
                          final picked = await showTimePicker(
                            context: context,
                            initialTime: _endTime,
                          );
                          if (picked != null && mounted) {
                            setState(() {
                              _endTime = picked;
                              if (_isEndBeforeOrEqualStart(
                                _startTime,
                                _endTime,
                              )) {
                                _crosses = true;
                              }
                              _formError = null;
                            });
                          }
                        },
                ),
                SwitchListTile(
                  key: const Key('shift_crosses_midnight_switch'),
                  contentPadding: EdgeInsets.zero,
                  value: _crosses,
                  title: const Text('Shift Lintas Tengah Malam'),
                  onChanged: _isSubmitting
                      ? null
                      : (v) => setState(() => _crosses = v),
                ),
                const SizedBox(height: 6),
                TextFormField(
                  key: const Key('shift_tolerance_field'),
                  controller: _toleranceController,
                  enabled: !_isSubmitting,
                  keyboardType: TextInputType.number,
                  decoration: const InputDecoration(
                    labelText: 'Toleransi Telat (menit) *',
                  ),
                  validator: (v) {
                    final val = int.tryParse(v?.trim() ?? '');
                    if (val == null || val < 0 || val > 240) {
                      return 'Toleransi telat harus antara 0 dan 240 menit';
                    }
                    return null;
                  },
                ),
                const SizedBox(height: 8),
                TextFormField(
                  key: const Key('shift_absent_cutoff_field'),
                  controller: _absentCutoffController,
                  enabled: !_isSubmitting,
                  keyboardType: TextInputType.number,
                  decoration: const InputDecoration(
                    labelText: 'Batas Alpa (menit) *',
                  ),
                  validator: (v) {
                    final val = int.tryParse(v?.trim() ?? '');
                    if (val == null || val < 0 || val > 480) {
                      return 'Batas alpa harus antara 0 dan 480 menit';
                    }
                    return null;
                  },
                ),
                const SizedBox(height: 8),
                TextFormField(
                  key: const Key('shift_checkin_before_field'),
                  controller: _checkInBeforeController,
                  enabled: !_isSubmitting,
                  keyboardType: TextInputType.number,
                  decoration: const InputDecoration(
                    labelText: 'Buka Check-In Sebelum (menit) *',
                  ),
                  validator: (v) {
                    final val = int.tryParse(v?.trim() ?? '');
                    if (val == null || val < 0 || val > 360) {
                      return 'Buka Check-In sebelum harus antara 0 dan 360 menit';
                    }
                    return null;
                  },
                ),
                const SizedBox(height: 8),
                TextFormField(
                  key: const Key('shift_checkin_after_field'),
                  controller: _checkInAfterController,
                  enabled: !_isSubmitting,
                  keyboardType: TextInputType.number,
                  decoration: const InputDecoration(
                    labelText: 'Tutup Check-In Sesudah (menit) *',
                  ),
                  validator: (v) {
                    final val = int.tryParse(v?.trim() ?? '');
                    if (val == null || val < 0 || val > 480) {
                      return 'Tutup Check-In sesudah harus antara 0 dan 480 menit';
                    }
                    return null;
                  },
                ),
                const SizedBox(height: 8),
                TextFormField(
                  key: const Key('shift_missing_checkout_field'),
                  controller: _missingCheckoutController,
                  enabled: !_isSubmitting,
                  keyboardType: TextInputType.number,
                  decoration: const InputDecoration(
                    labelText: 'Batas Lupa Checkout (menit) *',
                  ),
                  validator: (v) {
                    final val = int.tryParse(v?.trim() ?? '');
                    if (val == null || val < 0 || val > 720) {
                      return 'Batas lupa checkout harus antara 0 dan 720 menit';
                    }
                    return null;
                  },
                ),
                const SizedBox(height: 8),
                SwitchListTile(
                  key: const Key('shift_is_active_switch'),
                  contentPadding: EdgeInsets.zero,
                  value: _isActive,
                  title: const Text('Aktif'),
                  onChanged: _isSubmitting
                      ? null
                      : (v) => setState(() => _isActive = v),
                ),
              ],
            ),
          ),
        ),
        actions: [
          SecurityDialogActionRow(
            cancelKey: const Key('shift_form_cancel_button'),
            submitKey: const Key('shift_form_save_button'),
            isSubmitting: _isSubmitting,
            onCancel: () => FormNavigationGuard.requestModalClose(
              context,
              isDirty: _isDirty,
              isSaving: _isSubmitting,
              result: null,
            ),
            onSubmit: _submit,
          ),
        ],
      ),
    );
  }
}
