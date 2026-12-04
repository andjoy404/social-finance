import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:social_finance/core/theme/app_colors.dart';

import '../../data/security_models.dart';
import '../providers/security_providers.dart';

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
          TextButton(
            onPressed: () => Navigator.of(ctx).pop(false),
            child: const Text('Batal'),
          ),
          ElevatedButton(
            onPressed: () => Navigator.of(ctx).pop(true),
            child: const Text('Simpan'),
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
    final nameCtrl = TextEditingController(text: existing?.name ?? '');
    final latCtrl = TextEditingController(
      text: existing != null ? existing.latitude.toString() : '',
    );
    final lonCtrl = TextEditingController(
      text: existing != null ? existing.longitude.toString() : '',
    );
    final radCtrl = TextEditingController(
      text: (existing?.radiusMeters ?? 50).toString(),
    );
    bool isActive = existing?.isActive ?? true;

    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDlg) => AlertDialog(
          title: Text(
            existing == null ? 'Tambah Lokasi GPS' : 'Ubah Lokasi GPS',
          ),
          content: SingleChildScrollView(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                TextField(
                  controller: nameCtrl,
                  decoration: const InputDecoration(
                    labelText: 'Nama Lokasi',
                    hintText: 'Misal: Pos Keamanan Utama',
                    border: OutlineInputBorder(),
                  ),
                ),
                const SizedBox(height: 10),
                TextField(
                  controller: latCtrl,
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
                  controller: lonCtrl,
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
                    onPressed: () async {
                      try {
                        final snap = await ref
                            .read(gpsLocationServiceProvider)
                            .getCurrentPosition();
                        latCtrl.text = snap.latitude.toStringAsFixed(6);
                        lonCtrl.text = snap.longitude.toStringAsFixed(6);
                      } catch (e) {
                        if (ctx.mounted) {
                          ScaffoldMessenger.of(ctx).showSnackBar(
                            SnackBar(content: Text(e.toString())),
                          );
                        }
                      }
                    },
                    icon: const Icon(Icons.my_location, size: 16),
                    label: const Text('Gunakan Lokasi Saat Ini'),
                  ),
                ),
                const SizedBox(height: 6),
                TextField(
                  controller: radCtrl,
                  keyboardType: TextInputType.number,
                  decoration: const InputDecoration(
                    labelText: 'Radius (meter)',
                    border: OutlineInputBorder(),
                  ),
                ),
                SwitchListTile(
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Lokasi Aktif'),
                  value: isActive,
                  onChanged: (v) => setDlg(() => isActive = v),
                ),
              ],
            ),
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.of(ctx).pop(false),
              child: const Text('Batal'),
            ),
            ElevatedButton(
              onPressed: () => Navigator.of(ctx).pop(true),
              child: const Text('Simpan'),
            ),
          ],
        ),
      ),
    );
    if (ok != true || !mounted) return;
    final lat = double.tryParse(latCtrl.text.trim());
    final lon = double.tryParse(lonCtrl.text.trim());
    final rad = int.tryParse(radCtrl.text.trim());
    if (nameCtrl.text.trim().length < 2 ||
        lat == null ||
        lon == null ||
        rad == null ||
        rad <= 0) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('Periksa nama, koordinat, dan radius lokasi.'),
        ),
      );
      return;
    }

    setState(() => _busy = true);
    try {
      final api = ref.read(securityApiClientProvider);
      if (existing == null) {
        await api.createGpsLocation(
          name: nameCtrl.text.trim(),
          latitude: lat,
          longitude: lon,
          radiusMeters: rad,
          isActive: isActive,
        );
      } else {
        await api.updateGpsLocation(
          existing.id,
          name: nameCtrl.text.trim(),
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
