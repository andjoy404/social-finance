import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:latlong2/latlong.dart';

import 'package:social_finance/core/navigators/form_navigation_guard.dart';
import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/theme/app_spacing.dart';
import 'package:social_finance/core/widgets/app_button.dart';

import '../../data/gps_location_service.dart';
import '../../data/security_models.dart';
import '../providers/security_providers.dart';
import 'gps_location_map_preview.dart';

/// Management section for RT Attendance Method (QR vs GPS), RT GPS Accuracy
/// threshold, and GPS Attendance Locations CRUD.
/// Visibility in UI is gated by `security.device.manage`; backend remains the
/// authoritative enforcer for authorization and RT scope.
class AttendanceMethodSettingsSection extends ConsumerStatefulWidget {
  const AttendanceMethodSettingsSection({super.key});

  @override
  ConsumerState<AttendanceMethodSettingsSection> createState() =>
      _AttendanceMethodSettingsSectionState();
}

class _AttendanceMethodSettingsSectionState
    extends ConsumerState<AttendanceMethodSettingsSection> {
  bool _loading = true;
  bool _busy = false;
  String? _error;
  AttendanceMethodConfig? _config;
  List<SecurityGpsLocation> _locations = [];

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) => _load());
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final api = ref.read(securityApiClientProvider);
      final res = await Future.wait([
        api.fetchAttendanceSettings(),
        api.listGpsLocations(),
      ]);
      if (!mounted) return;
      setState(() {
        _config = res[0] as AttendanceMethodConfig;
        _locations = res[1] as List<SecurityGpsLocation>;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _loading = false;
      });
    }
  }

  Future<void> _switchMethod(String target) async {
    if (_busy || _config?.activeMethod == target) return;
    setState(() => _busy = true);
    try {
      final updated = await ref
          .read(securityApiClientProvider)
          .switchAttendanceMethod(target);
      if (!mounted) return;
      setState(() => _config = updated);
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(
            'Metode absensi RT diubah menjadi ${target == 'gps' ? 'GPS' : 'QR Code'}.',
          ),
        ),
      );
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(e.toString()), backgroundColor: AppColors.danger),
      );
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _editAccuracy() async {
    final ctrl = TextEditingController(
      text: (_config?.maxGpsAccuracyMeters ?? 10).toString(),
    );
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Batas Akurasi GPS RT'),
        content: TextField(
          controller: ctrl,
          keyboardType: TextInputType.number,
          decoration: const InputDecoration(
            labelText: 'Maksimal Akurasi (meter)',
            hintText: 'Contoh: 10',
            border: OutlineInputBorder(),
          ),
        ),
        actions: [
          Row(
            children: [
              Expanded(
                child: AppButton.danger(
                  buttonKey: const Key('gps_accuracy_cancel_button'),
                  text: 'Batal',
                  size: AppButtonSize.form,
                  fullWidth: true,
                  onPressed: () => Navigator.of(ctx).pop(false),
                ),
              ),
              const SizedBox(width: AppSpacing.md),
              Expanded(
                child: AppButton.primary(
                  buttonKey: const Key('gps_accuracy_save_button'),
                  text: 'Simpan',
                  size: AppButtonSize.form,
                  fullWidth: true,
                  onPressed: () => Navigator.of(ctx).pop(true),
                ),
              ),
            ],
          ),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    final parsed = int.tryParse(ctrl.text.trim());
    if (parsed == null || parsed <= 0) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('Masukkan angka positif (> 0).')),
      );
      return;
    }
    setState(() => _busy = true);
    try {
      final updated = await ref
          .read(securityApiClientProvider)
          .updateGpsAccuracy(parsed);
      if (!mounted) return;
      setState(() => _config = updated);
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(e.toString()), backgroundColor: AppColors.danger),
      );
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _openLocationDialog({SecurityGpsLocation? existing}) async {
    final result = await showDialog<_GpsLocationFormResult>(
      context: context,
      barrierDismissible: false,
      builder: (_) => _GpsLocationFormDialog(
        existing: existing,
        gpsService: ref.read(gpsLocationServiceProvider),
      ),
    );
    if (result == null || !mounted) return;
    final nameVal = result.name;
    final lat = result.latitude;
    final lon = result.longitude;
    final rad = result.radiusMeters;
    final isActive = result.isActive;
    if (nameVal.length < 2 ||
        lat == null ||
        lon == null ||
        !lat.isFinite ||
        !lon.isFinite ||
        lat < -90 ||
        lat > 90 ||
        lon < -180 ||
        lon > 180 ||
        rad == null ||
        rad <= 0) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text(
            'Periksa nama (min 2 karakter), latitude (-90..90), longitude (-180..180), dan radius (> 0).',
          ),
          backgroundColor: AppColors.danger,
        ),
      );
      return;
    }

    setState(() => _busy = true);
    try {
      final api = ref.read(securityApiClientProvider);
      if (existing == null) {
        await api.createGpsLocation(
          name: nameVal,
          latitude: lat,
          longitude: lon,
          radiusMeters: rad,
          isActive: isActive,
        );
      } else {
        await api.updateGpsLocation(
          existing.id,
          name: nameVal,
          latitude: lat,
          longitude: lon,
          radiusMeters: rad,
          isActive: isActive,
        );
      }
      await _load();
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(e.toString()), backgroundColor: AppColors.danger),
      );
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _deleteLocation(SecurityGpsLocation loc) async {
    final activeCount = _locations.where((l) => l.isActive).length;
    if (_config?.activeMethod == 'gps' && loc.isActive && activeCount <= 1) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text(
            'Lokasi GPS aktif terakhir tidak dapat dihapus saat metode GPS sedang aktif. Pindahkan metode ke QR Code terlebih dahulu.',
          ),
          backgroundColor: AppColors.danger,
        ),
      );
      return;
    }
    final confirm = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Hapus Lokasi GPS?'),
        content: Text(
          'Lokasi "${loc.name}" akan dinonaktifkan secara permanen dari daftar lokasi aktif (riwayat audit tetap tersimpan).',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(ctx).pop(false),
            child: const Text('Batal'),
          ),
          ElevatedButton(
            style: ElevatedButton.styleFrom(backgroundColor: AppColors.danger),
            onPressed: () => Navigator.of(ctx).pop(true),
            child: const Text('Hapus'),
          ),
        ],
      ),
    );
    if (confirm != true || !mounted) return;
    setState(() => _busy = true);
    try {
      await ref.read(securityApiClientProvider).deleteGpsLocation(loc.id);
      await _load();
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text('Lokasi "${loc.name}" berhasil dihapus.')),
      );
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(e.toString()), backgroundColor: AppColors.danger),
      );
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    if (_loading) {
      return const Padding(
        padding: EdgeInsets.all(16),
        child: Center(child: CircularProgressIndicator()),
      );
    }
    if (_error != null) {
      return Card(
        child: ListTile(
          title: const Text('Konfigurasi Metode Absensi'),
          subtitle: Text(_error!, style: const TextStyle(color: AppColors.danger)),
          trailing: IconButton(icon: const Icon(Icons.refresh), onPressed: _load),
        ),
      );
    }
    final cfg = _config!;
    return Card(
      margin: const EdgeInsets.only(bottom: 16),
      child: Padding(
        padding: const EdgeInsets.all(14),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const Text(
              'Metode Absensi RT (Eksklusif)',
              style: TextStyle(fontSize: 15, fontWeight: FontWeight.bold),
            ),
            const SizedBox(height: 8),
            SegmentedButton<String>(
              segments: const [
                ButtonSegment(
                  value: 'qr_code',
                  label: Text('QR Code'),
                  icon: Icon(Icons.qr_code_2),
                ),
                ButtonSegment(
                  value: 'gps',
                  label: Text('GPS'),
                  icon: Icon(Icons.my_location),
                ),
              ],
              selected: {cfg.activeMethod},
              onSelectionChanged: _busy
                  ? null
                  : (sel) => _switchMethod(sel.first),
            ),
            const SizedBox(height: 12),
            Row(
              mainAxisAlignment: MainAxisAlignment.spaceBetween,
              children: [
                Text(
                  'Batas Akurasi GPS RT: ≤ ${cfg.maxGpsAccuracyMeters} m',
                  style: const TextStyle(fontSize: 13),
                ),
                TextButton(
                  onPressed: _busy ? null : _editAccuracy,
                  child: const Text('Ubah'),
                ),
              ],
            ),
            const Divider(),
            Row(
              mainAxisAlignment: MainAxisAlignment.spaceBetween,
              children: [
                const Text(
                  'Lokasi GPS Absensi',
                  style: TextStyle(fontWeight: FontWeight.w600),
                ),
                TextButton.icon(
                  onPressed: _busy ? null : () => _openLocationDialog(),
                  icon: const Icon(Icons.add_location_alt, size: 18),
                  label: const Text('Tambah'),
                ),
              ],
            ),
            if (_locations.isEmpty)
              const Text(
                'Belum ada lokasi GPS terdaftar.',
                style: TextStyle(color: Colors.grey, fontSize: 12),
              )
            else
              ..._locations.map(
                (loc) => ListTile(
                  dense: true,
                  contentPadding: EdgeInsets.zero,
                  leading: Icon(
                    Icons.location_on,
                    color: loc.isActive ? AppColors.success : Colors.grey,
                  ),
                  title: Text(loc.name),
                  subtitle: Text(
                    'Radius ${loc.radiusMeters} m · (${loc.latitude.toStringAsFixed(5)}, ${loc.longitude.toStringAsFixed(5)}) · ${loc.isActive ? 'Aktif' : 'Nonaktif'}',
                  ),
                  trailing: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      IconButton(
                        tooltip: 'Ubah lokasi',
                        icon: const Icon(Icons.edit, size: 18),
                        onPressed: _busy
                            ? null
                            : () => _openLocationDialog(existing: loc),
                      ),
                      if (loc.isActive)
                        IconButton(
                          tooltip: 'Hapus lokasi',
                          icon: const Icon(
                            Icons.delete_outline,
                            size: 18,
                            color: AppColors.danger,
                          ),
                          onPressed: _busy ? null : () => _deleteLocation(loc),
                        ),
                    ],
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }
}

class _GpsLocationFormResult {
  final String name;
  final double? latitude;
  final double? longitude;
  final int? radiusMeters;
  final bool isActive;

  const _GpsLocationFormResult({
    required this.name,
    required this.latitude,
    required this.longitude,
    required this.radiusMeters,
    required this.isActive,
  });
}

class _GpsLocationFormDialog extends StatefulWidget {
  final SecurityGpsLocation? existing;
  final GpsLocationService gpsService;

  const _GpsLocationFormDialog({
    required this.existing,
    required this.gpsService,
  });

  @override
  State<_GpsLocationFormDialog> createState() => _GpsLocationFormDialogState();
}

class _GpsLocationFormDialogState extends State<_GpsLocationFormDialog> {
  static const String _discardTitle = 'Buang perubahan lokasi GPS?';
  static const String _discardContent =
      'Perubahan lokasi GPS belum disimpan dan akan hilang jika Anda keluar.';
  static const String _stayLabel = 'Tetap di Form';
  static const String _discardLabel = 'Keluar Tanpa Menyimpan';

  late final TextEditingController _nameCtrl;
  late final TextEditingController _latCtrl;
  late final TextEditingController _lonCtrl;
  late final TextEditingController _radCtrl;
  late final FormSnapshot _initialSnapshot;
  late bool _isActive;
  bool _acquiringGps = false;
  String? _gpsPreviewError;

  @override
  void initState() {
    super.initState();
    final existing = widget.existing;
    _nameCtrl = TextEditingController(text: existing?.name ?? '');
    _latCtrl = TextEditingController(
      text: existing != null ? existing.latitude.toString() : '',
    );
    _lonCtrl = TextEditingController(
      text: existing != null ? existing.longitude.toString() : '',
    );
    _radCtrl = TextEditingController(
      text: (existing?.radiusMeters ?? 50).toString(),
    );
    _isActive = existing?.isActive ?? true;
    _initialSnapshot = FormSnapshot(_currentFormValues());
  }

  Map<String, Object?> _currentFormValues() => {
    'name': _nameCtrl.text,
    'lat': _latCtrl.text,
    'lon': _lonCtrl.text,
    'radius': _radCtrl.text,
    'is_active': _isActive,
  };

  bool get _isDirty => _initialSnapshot.isDirty(_currentFormValues());

  @override
  void dispose() {
    _nameCtrl.dispose();
    _latCtrl.dispose();
    _lonCtrl.dispose();
    _radCtrl.dispose();
    super.dispose();
  }

  Future<void> _requestClose() async {
    await FormNavigationGuard.requestModalClose(
      context,
      isDirty: _isDirty,
      isSaving: _acquiringGps,
      title: _discardTitle,
      content: _discardContent,
      stayLabel: _stayLabel,
      confirmLabel: _discardLabel,
    );
  }

  void _handleMapTap(LatLng point) {
    if (!mounted) return;
    setState(() {
      _latCtrl.text = point.latitude.toStringAsFixed(6);
      _lonCtrl.text = point.longitude.toStringAsFixed(6);
      _gpsPreviewError = null;
    });
  }

  Future<void> _acquireCurrentLocation() async {
    setState(() {
      _acquiringGps = true;
      _gpsPreviewError = null;
    });
    try {
      final snap = await widget.gpsService.getCurrentPosition();
      if (!mounted) return;
      setState(() {
        _latCtrl.text = snap.latitude.toStringAsFixed(6);
        _lonCtrl.text = snap.longitude.toStringAsFixed(6);
        _acquiringGps = false;
        _gpsPreviewError = null;
      });
    } on GpsLocationException catch (e) {
      if (!mounted) return;
      setState(() {
        _acquiringGps = false;
        _gpsPreviewError = e.message;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _acquiringGps = false;
        _gpsPreviewError = e.toString();
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final parsedLat = double.tryParse(_latCtrl.text.trim());
    final parsedLon = double.tryParse(_lonCtrl.text.trim());
    final parsedRad = int.tryParse(_radCtrl.text.trim());
    final hasValidPreview =
        parsedLat != null &&
        parsedLon != null &&
        parsedLat.isFinite &&
        parsedLon.isFinite &&
        parsedLat >= -90 &&
        parsedLat <= 90 &&
        parsedLon >= -180 &&
        parsedLon <= 180 &&
        parsedRad != null &&
        parsedRad > 0;

    final previewLocations = hasValidPreview
        ? [
            GpsMapReferenceLocation(
              id: widget.existing?.id ?? 'candidate',
              name: _nameCtrl.text.trim().isEmpty
                  ? 'Titik Lokasi GPS'
                  : _nameCtrl.text.trim(),
              latitude: parsedLat,
              longitude: parsedLon,
              radiusMeters: parsedRad,
              isActive: _isActive,
              isMatched: true,
            ),
          ]
        : const <GpsMapReferenceLocation>[];

    return GuardedFormModalScope(
      isDirty: () => _isDirty,
      isSaving: () => _acquiringGps,
      confirmTitle: _discardTitle,
      confirmContent: _discardContent,
      stayLabel: _stayLabel,
      confirmLabel: _discardLabel,
      child: AlertDialog(
        title: Text(
          widget.existing == null ? 'Tambah Lokasi GPS' : 'Ubah Lokasi GPS',
        ),
        content: SizedBox(
          width: 340,
          child: SingleChildScrollView(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                TextField(
                  key: const Key('gps_loc_name_field'),
                  controller: _nameCtrl,
                  onChanged: (_) => setState(() {}),
                  decoration: const InputDecoration(
                    labelText: 'Nama Lokasi',
                    hintText: 'Misal: Pos Keamanan Utama',
                    border: OutlineInputBorder(),
                  ),
                ),
                const SizedBox(height: 10),
                TextField(
                  key: const Key('gps_loc_lat_field'),
                  controller: _latCtrl,
                  onChanged: (_) => setState(() => _gpsPreviewError = null),
                  keyboardType: const TextInputType.numberWithOptions(
                    decimal: true,
                    signed: true,
                  ),
                  decoration: const InputDecoration(
                    labelText: 'Latitude',
                    border: OutlineInputBorder(),
                  ),
                ),
                const SizedBox(height: 10),
                TextField(
                  key: const Key('gps_loc_lon_field'),
                  controller: _lonCtrl,
                  onChanged: (_) => setState(() => _gpsPreviewError = null),
                  keyboardType: const TextInputType.numberWithOptions(
                    decimal: true,
                    signed: true,
                  ),
                  decoration: const InputDecoration(
                    labelText: 'Longitude',
                    border: OutlineInputBorder(),
                  ),
                ),
                const SizedBox(height: 6),
                Align(
                  alignment: Alignment.centerLeft,
                  child: TextButton.icon(
                    key: const Key('gps_loc_use_current_button'),
                    onPressed: _acquiringGps ? null : _acquireCurrentLocation,
                    icon: _acquiringGps
                        ? const SizedBox(
                            width: 14,
                            height: 14,
                            child: CircularProgressIndicator(strokeWidth: 2),
                          )
                        : const Icon(Icons.my_location, size: 16),
                    label: Text(
                      _acquiringGps
                          ? 'Mengambil Lokasi...'
                          : 'Gunakan Lokasi Saat Ini',
                    ),
                  ),
                ),
                const SizedBox(height: 6),
                TextField(
                  key: const Key('gps_loc_radius_field'),
                  controller: _radCtrl,
                  onChanged: (_) => setState(() {}),
                  keyboardType: TextInputType.number,
                  decoration: const InputDecoration(
                    labelText: 'Radius (meter)',
                    border: OutlineInputBorder(),
                  ),
                ),
                const SizedBox(height: 12),
                GpsLocationMapPreview(
                  referenceLocations: previewLocations,
                  isLoading: _acquiringGps,
                  errorMessage: _gpsPreviewError,
                  onMapTap: _handleMapTap,
                  tapHintText:
                      'Ketuk peta untuk menentukan titik lokasi absensi',
                  height: 185,
                ),
                SwitchListTile(
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Lokasi Aktif'),
                  value: _isActive,
                  onChanged: (v) => setState(() => _isActive = v),
                ),
              ],
            ),
          ),
        ),
        actions: [
          Row(
            key: const Key('gps_loc_action_buttons_row'),
            children: [
              Expanded(
                child: AppButton.danger(
                  buttonKey: const Key('gps_loc_cancel_button'),
                  text: 'Batal',
                  size: AppButtonSize.form,
                  fullWidth: true,
                  onPressed: _requestClose,
                ),
              ),
              const SizedBox(width: AppSpacing.md),
              Expanded(
                child: AppButton.primary(
                  buttonKey: const Key('gps_loc_save_button'),
                  text: 'Simpan',
                  size: AppButtonSize.form,
                  fullWidth: true,
                  onPressed: () => Navigator.of(context).pop(
                    _GpsLocationFormResult(
                      name: _nameCtrl.text.trim(),
                      latitude: double.tryParse(_latCtrl.text.trim()),
                      longitude: double.tryParse(_lonCtrl.text.trim()),
                      radiusMeters: int.tryParse(_radCtrl.text.trim()),
                      isActive: _isActive,
                    ),
                  ),
                ),
              ),
            ],
          ),
        ],
      ),
    );
  }
}
