import 'package:flutter/material.dart';
import 'package:flutter_map/flutter_map.dart';
import 'package:latlong2/latlong.dart';

import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/theme/app_radius.dart';
import 'package:social_finance/core/theme/app_spacing.dart';
import 'package:social_finance/core/utils/url_launcher_utils.dart';
import 'package:social_finance/features/dashboard/data/models/community_models.dart';
import 'package:social_finance/features/dashboard/presentation/widgets/google_maps_parser.dart';
import 'package:social_finance/features/security/data/gps_location_service.dart';
import 'package:social_finance/features/security/presentation/widgets/gps_location_map_preview.dart';

bool isValidCommunityCoordinate(double? lat, double? lng) {
  if (lat == null || lng == null) return false;
  return lat.isFinite &&
      lng.isFinite &&
      lat >= -90 &&
      lat <= 90 &&
      lng >= -180 &&
      lng <= 180;
}

bool isSafeCommunityHttpUrl(String raw) {
  final trimmed = raw.trim();
  if (trimmed.isEmpty) return false;
  final uri = Uri.tryParse(trimmed);
  return uri != null &&
      (uri.scheme == 'http' || uri.scheme == 'https') &&
      uri.host.isNotEmpty;
}

/// Validates and normalizes additional links before submission.
({List<CommunityAdditionalLink> links, String? error})
validateCommunityAdditionalLinks(List<CommunityAdditionalLink> drafts) {
  final out = <CommunityAdditionalLink>[];
  for (int i = 0; i < drafts.length; i++) {
    final title = drafts[i].title.trim();
    final url = drafts[i].url.trim();
    if (title.isEmpty && url.isEmpty) continue;
    if (title.isEmpty) {
      return (
        links: const [],
        error: 'Judul Link #${i + 1} wajib diisi apabila URL diisi.',
      );
    }
    if (url.isEmpty) {
      return (
        links: const [],
        error: 'URL Link #${i + 1} wajib diisi apabila judul diisi.',
      );
    }
    if (!isSafeCommunityHttpUrl(url)) {
      return (
        links: const [],
        error:
            'URL Link #${i + 1} harus berupa tautan http:// atau https:// yang valid.',
      );
    }
    out.add(CommunityAdditionalLink(title: title, url: url));
  }
  return (links: out, error: null);
}

/// Expandable multiline description field for Kegiatan and Pengumuman forms.
/// Preserves the exact [TextEditingController] contents across expand/collapse.
class ExpandableDescriptionField extends StatefulWidget {
  final TextEditingController controller;
  final String label;
  final String? hintText;

  const ExpandableDescriptionField({
    super.key,
    required this.controller,
    required this.label,
    this.hintText,
  });

  @override
  State<ExpandableDescriptionField> createState() =>
      _ExpandableDescriptionFieldState();
}

class _ExpandableDescriptionFieldState
    extends State<ExpandableDescriptionField> {
  bool _expanded = false;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          mainAxisAlignment: MainAxisAlignment.spaceBetween,
          children: [
            Expanded(
              child: Text(
                widget.label,
                style: theme.textTheme.titleSmall?.copyWith(
                  fontWeight: FontWeight.w600,
                ),
              ),
            ),
            TextButton.icon(
              onPressed: () => setState(() => _expanded = !_expanded),
              icon: Icon(
                _expanded ? Icons.close_fullscreen : Icons.open_in_full,
                size: 16,
              ),
              label: Text(_expanded ? 'Ukuran Normal' : 'Perbesar Editor'),
              style: TextButton.styleFrom(
                visualDensity: VisualDensity.compact,
                padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
              ),
            ),
          ],
        ),
        const SizedBox(height: 6),
        TextField(
          controller: widget.controller,
          keyboardType: TextInputType.multiline,
          textInputAction: TextInputAction.newline,
          minLines: _expanded ? 12 : 5,
          maxLines: _expanded ? 18 : 8,
          decoration: InputDecoration(
            hintText: widget.hintText,
            alignLabelWithHint: true,
            border: OutlineInputBorder(
              borderRadius: BorderRadius.circular(AppRadius.sm),
            ),
          ),
        ),
      ],
    );
  }
}

/// Interactive OpenStreetMap (`flutter_map`) picker for choosing a single
/// coordinate point manually without requiring GPS permission.
class CommunityVisualMapPicker extends StatefulWidget {
  final double? latitude;
  final double? longitude;
  final void Function(double lat, double lng) onSelectPoint;
  final double height;
  final TileProvider? tileProvider;
  final bool initialTileError;

  const CommunityVisualMapPicker({
    super.key,
    required this.latitude,
    required this.longitude,
    required this.onSelectPoint,
    this.height = 220,
    this.tileProvider,
    this.initialTileError = false,
  });

  @override
  State<CommunityVisualMapPicker> createState() =>
      _CommunityVisualMapPickerState();
}

class _CommunityVisualMapPickerState extends State<CommunityVisualMapPicker> {
  static const LatLng _defaultCenter = LatLng(-6.2088, 106.8456);
  static const double _defaultZoom = 12.0;
  static const double _selectedZoom = 16.5;

  late final MapController _mapController;
  bool _mapReady = false;
  late bool _tileLoadError;

  @override
  void initState() {
    super.initState();
    _mapController = MapController();
    _tileLoadError = widget.initialTileError;
  }

  @override
  void didUpdateWidget(covariant CommunityVisualMapPicker oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.initialTileError != oldWidget.initialTileError) {
      _tileLoadError = widget.initialTileError;
    }
    if (_mapReady &&
        _hasPoint &&
        (oldWidget.latitude != widget.latitude ||
            oldWidget.longitude != widget.longitude)) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted || !_mapReady || !_hasPoint) return;
        try {
          final currentZoom = _mapController.camera.zoom;
          final targetZoom =
              currentZoom < _selectedZoom ? _selectedZoom : currentZoom;
          _mapController.move(
            LatLng(widget.latitude!, widget.longitude!),
            targetZoom,
          );
        } catch (_) {
          // Ignore if controller detached mid-dispose.
        }
      });
    }
  }

  @override
  void dispose() {
    _mapController.dispose();
    super.dispose();
  }

  bool get _hasPoint =>
      isValidCommunityCoordinate(widget.latitude, widget.longitude);

  void _handleTap(LatLng point) {
    if (!isValidCommunityCoordinate(point.latitude, point.longitude)) return;
    final lat = double.parse(point.latitude.toStringAsFixed(6));
    final lng = double.parse(point.longitude.toStringAsFixed(6));
    widget.onSelectPoint(lat, lng);
  }

  void _adjustZoom(double delta) {
    if (!_mapReady) return;
    try {
      final cam = _mapController.camera;
      final nextZoom = (cam.zoom + delta).clamp(3.0, 19.0);
      _mapController.move(cam.center, nextZoom);
    } catch (_) {}
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final selectedPoint =
        _hasPoint ? LatLng(widget.latitude!, widget.longitude!) : null;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          _hasPoint
              ? 'Ketuk titik lain di peta untuk memindahkan pin lokasi.'
              : 'Belum ada titik terpilih. Ketuk peta untuk menentukan lokasi secara manual atau tekan Ambil Lokasi Saat Ini.',
          style: theme.textTheme.bodySmall?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
        const SizedBox(height: 6),
        ClipRRect(
          borderRadius: BorderRadius.circular(AppRadius.sm),
          child: Container(
            key: const Key('community-visual-map-picker'),
            height: widget.height,
            decoration: BoxDecoration(
              border: Border.all(
                color: theme.dividerColor.withValues(alpha: 0.5),
              ),
              borderRadius: BorderRadius.circular(AppRadius.sm),
              color: theme.colorScheme.surface,
            ),
            child: Stack(
              children: [
                FlutterMap(
                  mapController: _mapController,
                  options: MapOptions(
                    initialCenter: selectedPoint ?? _defaultCenter,
                    initialZoom: _hasPoint ? _selectedZoom : _defaultZoom,
                    minZoom: 3.0,
                    maxZoom: 19.0,
                    onMapReady: () {
                      if (mounted) {
                        setState(() => _mapReady = true);
                      }
                    },
                    onTap: (_, point) => _handleTap(point),
                  ),
                  children: [
                    TileLayer(
                      urlTemplate:
                          'https://tile.openstreetmap.org/{z}/{x}/{y}.png',
                      userAgentPackageName: 'com.socialfinance.app',
                      tileProvider: widget.tileProvider,
                      errorTileCallback: (tile, error, stackTrace) {
                        if (mounted && !_tileLoadError) {
                          setState(() => _tileLoadError = true);
                        }
                      },
                    ),
                    if (selectedPoint != null)
                      MarkerLayer(
                        markers: [
                          Marker(
                            point: selectedPoint,
                            width: 40,
                            height: 40,
                            alignment: Alignment.topCenter,
                            child: const Icon(
                              Icons.location_pin,
                              key: Key('community-map-selected-marker'),
                              color: AppColors.accent,
                              size: 40,
                            ),
                          ),
                        ],
                      ),
                  ],
                ),
                Positioned(
                  right: 8,
                  bottom: 8,
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Material(
                        color: theme.colorScheme.surface.withValues(alpha: 0.9),
                        elevation: 1,
                        borderRadius: BorderRadius.circular(6),
                        child: InkWell(
                          onTap: () => _adjustZoom(1.0),
                          borderRadius: BorderRadius.circular(6),
                          child: const Padding(
                            padding: EdgeInsets.all(6),
                            child: Icon(Icons.add, size: 18),
                          ),
                        ),
                      ),
                      const SizedBox(height: 4),
                      Material(
                        color: theme.colorScheme.surface.withValues(alpha: 0.9),
                        elevation: 1,
                        borderRadius: BorderRadius.circular(6),
                        child: InkWell(
                          onTap: () => _adjustZoom(-1.0),
                          borderRadius: BorderRadius.circular(6),
                          child: const Padding(
                            padding: EdgeInsets.all(6),
                            child: Icon(Icons.remove, size: 18),
                          ),
                        ),
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ),
        ),
        if (_tileLoadError) ...[
          const SizedBox(height: 6),
          Row(
            children: [
              Icon(
                Icons.info_outline,
                size: 14,
                color: theme.colorScheme.onSurfaceVariant,
              ),
              const SizedBox(width: 4),
              Expanded(
                child: Text(
                  'Sebagian tampilan peta gagal dimuat. Anda tetap dapat mengetuk peta atau menggunakan tombol Ambil Lokasi Saat Ini.',
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                ),
              ),
            ],
          ),
        ],
      ],
    );
  }
}

/// Optional GPS coordinate picker reusing [GpsLocationService] (Absensi GPS)
/// alongside [CommunityVisualMapPicker] for manual point selection.
/// Strictly no radius, range, or geofence checks; never auto-fetches on init.
class CommunityGpsLocationPicker extends StatefulWidget {
  final double? latitude;
  final double? longitude;
  final String? address;
  final void Function(double? lat, double? lng, String? address) onChanged;
  final GpsLocationService? gpsService;
  final Future<bool> Function(String url)? onOpenUrl;
  final TileProvider? tileProvider;

  const CommunityGpsLocationPicker({
    super.key,
    required this.latitude,
    required this.longitude,
    required this.address,
    required this.onChanged,
    this.gpsService,
    this.onOpenUrl,
    this.tileProvider,
  });

  @override
  State<CommunityGpsLocationPicker> createState() =>
      _CommunityGpsLocationPickerState();
}

class _CommunityGpsLocationPickerState
    extends State<CommunityGpsLocationPicker> {
  late final GpsLocationService _gpsService;
  late final TextEditingController _addressCtrl;
  late final TextEditingController _mapsLinkCtrl;
  late final TextEditingController _latCtrl;
  late final TextEditingController _lngCtrl;
  bool _isLoading = false;
  String? _statusMessage;
  String? _errorMessage;
  String? _mapsLinkError;
  String? _coordError;
  GpsFailureKind? _failureKind;

  @override
  void initState() {
    super.initState();
    _gpsService = widget.gpsService ?? GeolocatorGpsLocationService();
    _addressCtrl = TextEditingController(text: widget.address ?? '');
    _mapsLinkCtrl = TextEditingController();
    _latCtrl = TextEditingController(
      text: widget.latitude != null ? widget.latitude!.toString() : '',
    );
    _lngCtrl = TextEditingController(
      text: widget.longitude != null ? widget.longitude!.toString() : '',
    );
  }

  @override
  void didUpdateWidget(covariant CommunityGpsLocationPicker oldWidget) {
    super.didUpdateWidget(oldWidget);
    final nextAddr = widget.address ?? '';
    if (nextAddr != _addressCtrl.text) {
      _addressCtrl.text = nextAddr;
    }
    if (oldWidget.latitude != widget.latitude ||
        oldWidget.longitude != widget.longitude) {
      if (isValidCommunityCoordinate(widget.latitude, widget.longitude)) {
        _latCtrl.text = widget.latitude!.toString();
        _lngCtrl.text = widget.longitude!.toString();
        _coordError = null;
      } else {
        _latCtrl.clear();
        _lngCtrl.clear();
        _coordError = null;
      }
    }
  }

  @override
  void dispose() {
    _addressCtrl.dispose();
    _mapsLinkCtrl.dispose();
    _latCtrl.dispose();
    _lngCtrl.dispose();
    super.dispose();
  }

  bool get _hasCoordinates =>
      isValidCommunityCoordinate(widget.latitude, widget.longitude);

  Future<void> _captureLocation() async {
    setState(() {
      _isLoading = true;
      _errorMessage = null;
      _mapsLinkError = null;
      _coordError = null;
      _statusMessage = null;
      _failureKind = null;
    });
    try {
      final snap = await _gpsService.getCurrentPosition();
      if (!mounted) return;
      final lat = double.parse(snap.latitude.toStringAsFixed(6));
      final lng = double.parse(snap.longitude.toStringAsFixed(6));
      widget.onChanged(
        lat,
        lng,
        _addressCtrl.text.trim().isEmpty ? null : _addressCtrl.text.trim(),
      );
      setState(() {
        _isLoading = false;
        _statusMessage = 'Lokasi GPS berhasil diperoleh.';
      });
    } on GpsLocationException catch (e) {
      if (!mounted) return;
      setState(() {
        _isLoading = false;
        _failureKind = e.kind;
        _errorMessage = e.message;
      });
    } catch (_) {
      if (!mounted) return;
      setState(() {
        _isLoading = false;
        _failureKind = GpsFailureKind.unavailable;
        _errorMessage = 'Gagal mengambil lokasi GPS. Silakan coba lagi.';
      });
    }
  }

  void _handleManualMapSelect(double lat, double lng) {
    setState(() {
      _errorMessage = null;
      _mapsLinkError = null;
      _coordError = null;
      _failureKind = null;
      _statusMessage = 'Titik lokasi dipilih melalui peta.';
    });
    widget.onChanged(
      lat,
      lng,
      _addressCtrl.text.trim().isEmpty ? null : _addressCtrl.text.trim(),
    );
  }

  void _applyGoogleMapsLink() {
    final result = parseGoogleMapsUrl(_mapsLinkCtrl.text);
    if (!result.ok) {
      setState(() {
        _mapsLinkError = result.error;
      });
      return;
    }
    setState(() {
      _mapsLinkError = null;
      _errorMessage = null;
      _coordError = null;
      _failureKind = null;
      _statusMessage = 'Koordinat berhasil diambil dari link Google Maps.';
    });
    widget.onChanged(
      result.latitude!,
      result.longitude!,
      _addressCtrl.text.trim().isEmpty ? null : _addressCtrl.text.trim(),
    );
  }

  void _applyManualCoordinates() {
    if (_latCtrl.text.trim().isEmpty && _lngCtrl.text.trim().isEmpty) {
      setState(() {
        _coordError =
            'Masukkan Latitude dan Longitude terlebih dahulu, atau gunakan tombol Hapus Lokasi untuk mengosongkan.';
      });
      return;
    }
    final lat = parseCoordinateNumber(_latCtrl.text);
    final lng = parseCoordinateNumber(_lngCtrl.text);
    if (lat == null || lng == null) {
      setState(() {
        _coordError =
            'Latitude dan Longitude harus berupa angka desimal yang valid (mendukung tanda minus).';
      });
      return;
    }
    if (!isValidLatLngRange(lat, lng)) {
      setState(() {
        _coordError =
            'Koordinat di luar rentang valid (Latitude -90..90, Longitude -180..180).';
      });
      return;
    }
    setState(() {
      _coordError = null;
      _errorMessage = null;
      _mapsLinkError = null;
      _failureKind = null;
      _statusMessage = 'Koordinat manual berhasil diterapkan.';
    });
    widget.onChanged(
      lat,
      lng,
      _addressCtrl.text.trim().isEmpty ? null : _addressCtrl.text.trim(),
    );
  }

  void _clearLocation() {
    _addressCtrl.clear();
    _mapsLinkCtrl.clear();
    _latCtrl.clear();
    _lngCtrl.clear();
    setState(() {
      _errorMessage = null;
      _mapsLinkError = null;
      _coordError = null;
      _statusMessage = null;
      _failureKind = null;
    });
    widget.onChanged(null, null, null);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final openUrl = widget.onOpenUrl ?? UrlDetector.openUrl;

    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        borderRadius: BorderRadius.circular(AppRadius.sm),
        border: Border.all(
          color: theme.dividerColor.withValues(alpha: 0.6),
        ),
        color: theme.colorScheme.surfaceContainerLowest,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Icon(
                Icons.location_on_outlined,
                size: 18,
                color: theme.colorScheme.primary,
              ),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  'Titik Lokasi GPS (Opsional)',
                  style: theme.textTheme.titleSmall?.copyWith(
                    fontWeight: FontWeight.w600,
                  ),
                ),
              ),
            ],
          ),
          const SizedBox(height: 10),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              OutlinedButton.icon(
                onPressed: _isLoading ? null : _captureLocation,
                icon: _isLoading
                    ? const SizedBox(
                        width: 14,
                        height: 14,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      )
                    : const Icon(Icons.my_location, size: 16),
                label: Text(
                  _isLoading
                      ? 'Mengambil Lokasi...'
                      : (_hasCoordinates
                          ? 'Ambil Ulang Lokasi'
                          : 'Ambil Lokasi Saat Ini'),
                ),
              ),
              if (_hasCoordinates)
                OutlinedButton.icon(
                  onPressed: _isLoading ? null : _clearLocation,
                  icon: const Icon(Icons.delete_outline, size: 16),
                  label: const Text('Hapus Lokasi'),
                  style: OutlinedButton.styleFrom(
                    foregroundColor: AppColors.danger,
                  ),
                ),
            ],
          ),
          if (_statusMessage != null && _hasCoordinates) ...[
            const SizedBox(height: 8),
            Row(
              children: [
                const Icon(Icons.check_circle_outline,
                    size: 16, color: Colors.green),
                const SizedBox(width: 6),
                Expanded(
                  child: Text(
                    _statusMessage!,
                    style: theme.textTheme.bodySmall?.copyWith(
                      color: Colors.green.shade700,
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                ),
              ],
            ),
          ],
          if (_errorMessage != null) ...[
            const SizedBox(height: 8),
            Container(
              padding: const EdgeInsets.all(10),
              decoration: BoxDecoration(
                color: Colors.red.withValues(alpha: 0.08),
                border: Border.all(color: Colors.red.withValues(alpha: 0.3)),
                borderRadius: BorderRadius.circular(AppRadius.sm),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    _errorMessage!,
                    style: theme.textTheme.bodySmall?.copyWith(
                      color: AppColors.danger,
                    ),
                  ),
                  if (_failureKind == GpsFailureKind.serviceDisabled) ...[
                    const SizedBox(height: 6),
                    TextButton(
                      onPressed: () => _gpsService.openLocationSettings(),
                      style: TextButton.styleFrom(
                        visualDensity: VisualDensity.compact,
                        padding: EdgeInsets.zero,
                      ),
                      child: const Text('Buka Pengaturan GPS'),
                    ),
                  ],
                  if (_failureKind == GpsFailureKind.permissionDeniedForever) ...[
                    const SizedBox(height: 6),
                    TextButton(
                      onPressed: () => _gpsService.openAppSettings(),
                      style: TextButton.styleFrom(
                        visualDensity: VisualDensity.compact,
                        padding: EdgeInsets.zero,
                      ),
                      child: const Text('Buka Pengaturan Aplikasi'),
                    ),
                  ],
                ],
              ),
            ),
          ],
          const SizedBox(height: 10),
          CommunityVisualMapPicker(
            latitude: _hasCoordinates ? widget.latitude : null,
            longitude: _hasCoordinates ? widget.longitude : null,
            onSelectPoint: _handleManualMapSelect,
            tileProvider: widget.tileProvider,
          ),
          const SizedBox(height: 10),
          // Paste Google Maps Link
          TextField(
            key: const Key('community-google-maps-link-input'),
            controller: _mapsLinkCtrl,
            keyboardType: TextInputType.url,
            textInputAction: TextInputAction.done,
            onChanged: (_) {
              if (_mapsLinkError != null) {
                setState(() => _mapsLinkError = null);
              }
            },
            onSubmitted: (_) => _applyGoogleMapsLink(),
            decoration: InputDecoration(
              labelText: 'Paste Link Google Maps',
              hintText: 'https://www.google.com/maps?q=-6.200000,106.816666',
              isDense: true,
              errorText: _mapsLinkError,
              border: OutlineInputBorder(
                borderRadius: BorderRadius.circular(AppRadius.sm),
              ),
              suffixIcon: TextButton(
                key: const Key('community-google-maps-link-apply'),
                onPressed: _applyGoogleMapsLink,
                child: const Text('Ambil'),
              ),
            ),
          ),
          const SizedBox(height: 10),
          // Editable Latitude & Longitude
          Row(
            children: [
              Expanded(
                child: TextField(
                  key: const Key('community-gps-latitude-input'),
                  controller: _latCtrl,
                  keyboardType: const TextInputType.numberWithOptions(
                    signed: true,
                    decimal: true,
                  ),
                  onChanged: (_) {
                    if (_coordError != null) {
                      setState(() => _coordError = null);
                    }
                  },
                  onSubmitted: (_) => _applyManualCoordinates(),
                  decoration: InputDecoration(
                    labelText: 'Latitude',
                    hintText: '-6.208800',
                    isDense: true,
                    border: OutlineInputBorder(
                      borderRadius: BorderRadius.circular(AppRadius.sm),
                    ),
                  ),
                ),
              ),
              const SizedBox(width: 8),
              Expanded(
                child: TextField(
                  key: const Key('community-gps-longitude-input'),
                  controller: _lngCtrl,
                  keyboardType: const TextInputType.numberWithOptions(
                    signed: true,
                    decimal: true,
                  ),
                  onChanged: (_) {
                    if (_coordError != null) {
                      setState(() => _coordError = null);
                    }
                  },
                  onSubmitted: (_) => _applyManualCoordinates(),
                  decoration: InputDecoration(
                    labelText: 'Longitude',
                    hintText: '106.845600',
                    isDense: true,
                    border: OutlineInputBorder(
                      borderRadius: BorderRadius.circular(AppRadius.sm),
                    ),
                  ),
                ),
              ),
            ],
          ),
          const SizedBox(height: 6),
          Align(
            alignment: Alignment.centerLeft,
            child: OutlinedButton(
              key: const Key('community-apply-coordinates-btn'),
              onPressed: _applyManualCoordinates,
              style: OutlinedButton.styleFrom(
                visualDensity: VisualDensity.compact,
              ),
              child: const Text('Terapkan Koordinat'),
            ),
          ),
          if (_coordError != null) ...[
            const SizedBox(height: 4),
            Text(
              _coordError!,
              style: theme.textTheme.bodySmall?.copyWith(
                color: AppColors.danger,
              ),
            ),
          ],
          if (_hasCoordinates) ...[
            const SizedBox(height: 10),
            TextField(
              controller: _addressCtrl,
              decoration: InputDecoration(
                labelText: 'Label / Alamat Singkat (Opsional)',
                isDense: true,
                border: OutlineInputBorder(
                  borderRadius: BorderRadius.circular(AppRadius.sm),
                ),
              ),
              onChanged: (val) {
                widget.onChanged(
                  widget.latitude,
                  widget.longitude,
                  val.trim().isEmpty ? null : val,
                );
              },
            ),
            const SizedBox(height: 6),
            Align(
              alignment: Alignment.centerLeft,
              child: TextButton.icon(
                onPressed: () {
                  final uri = buildGoogleMapsCoordinateUri(
                    widget.latitude!,
                    widget.longitude!,
                  );
                  openUrl(uri.toString());
                },
                icon: const Icon(Icons.map_outlined, size: 16),
                label: Text(
                  'Buka di Google Maps (${widget.latitude!.toStringAsFixed(6)}, ${widget.longitude!.toStringAsFixed(6)})',
                ),
                style: TextButton.styleFrom(
                  visualDensity: VisualDensity.compact,
                  padding: EdgeInsets.zero,
                ),
              ),
            ),
          ],
        ],
      ),
    );
  }
}

/// Customizable multi-entry Additional Links editor for Kegiatan and Pengumuman.
class CommunityAdditionalLinksEditor extends StatefulWidget {
  final List<CommunityAdditionalLink> links;
  final ValueChanged<List<CommunityAdditionalLink>> onChanged;

  const CommunityAdditionalLinksEditor({
    super.key,
    required this.links,
    required this.onChanged,
  });

  @override
  State<CommunityAdditionalLinksEditor> createState() =>
      _CommunityAdditionalLinksEditorState();
}

class _CommunityAdditionalLinksEditorState
    extends State<CommunityAdditionalLinksEditor> {
  int _nextId = 0;
  final List<int> _rowIds = [];

  @override
  void initState() {
    super.initState();
    _syncRowIds();
  }

  @override
  void didUpdateWidget(covariant CommunityAdditionalLinksEditor oldWidget) {
    super.didUpdateWidget(oldWidget);
    _syncRowIds();
  }

  void _syncRowIds() {
    while (_rowIds.length < widget.links.length) {
      _rowIds.add(_nextId++);
    }
    if (_rowIds.length > widget.links.length) {
      _rowIds.removeRange(widget.links.length, _rowIds.length);
    }
  }

  void _addLink() {
    _rowIds.add(_nextId++);
    widget.onChanged([
      ...widget.links,
      const CommunityAdditionalLink(title: '', url: ''),
    ]);
  }

  void _removeLink(int index) {
    if (index < _rowIds.length) {
      _rowIds.removeAt(index);
    }
    final next = [...widget.links]..removeAt(index);
    widget.onChanged(next);
  }

  void _updateLink(int index, {String? title, String? url}) {
    final next = <CommunityAdditionalLink>[];
    for (int i = 0; i < widget.links.length; i++) {
      if (i == index) {
        next.add(
          CommunityAdditionalLink(
            title: title ?? widget.links[i].title,
            url: url ?? widget.links[i].url,
          ),
        );
      } else {
        next.add(widget.links[i]);
      }
    }
    widget.onChanged(next);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    _syncRowIds();
    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        borderRadius: BorderRadius.circular(AppRadius.sm),
        border: Border.all(
          color: theme.dividerColor.withValues(alpha: 0.6),
        ),
        color: theme.colorScheme.surfaceContainerLowest,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Icon(Icons.link, size: 18, color: theme.colorScheme.primary),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  'Link Tambahan (Opsional)',
                  style: theme.textTheme.titleSmall?.copyWith(
                    fontWeight: FontWeight.w600,
                  ),
                ),
              ),
              OutlinedButton.icon(
                onPressed: _addLink,
                icon: const Icon(Icons.add, size: 16),
                label: const Text('Tambah Link'),
                style: OutlinedButton.styleFrom(
                  visualDensity: VisualDensity.compact,
                ),
              ),
            ],
          ),
          const SizedBox(height: 8),
          if (widget.links.isEmpty)
            Text(
              'Belum ada link tambahan. Tambahkan tautan pendaftaran, panduan, atau informasi lain jika diperlukan.',
              style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            )
          else
            Column(
              children: [
                for (int i = 0; i < widget.links.length; i++) ...[
                  _LinkRowCard(
                    key: ValueKey('community-link-row-${_rowIds[i]}'),
                    index: i,
                    link: widget.links[i],
                    onTitleChanged: (v) => _updateLink(i, title: v),
                    onUrlChanged: (v) => _updateLink(i, url: v),
                    onRemove: () => _removeLink(i),
                  ),
                  if (i < widget.links.length - 1) const SizedBox(height: 10),
                ],
              ],
            ),
        ],
      ),
    );
  }
}

class _LinkRowCard extends StatelessWidget {
  final int index;
  final CommunityAdditionalLink link;
  final ValueChanged<String> onTitleChanged;
  final ValueChanged<String> onUrlChanged;
  final VoidCallback onRemove;

  const _LinkRowCard({
    super.key,
    required this.index,
    required this.link,
    required this.onTitleChanged,
    required this.onUrlChanged,
    required this.onRemove,
  });

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Container(
      padding: const EdgeInsets.all(10),
      decoration: BoxDecoration(
        color: theme.colorScheme.surface,
        borderRadius: BorderRadius.circular(AppRadius.sm),
        border: Border.all(color: theme.dividerColor.withValues(alpha: 0.4)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            mainAxisAlignment: MainAxisAlignment.spaceBetween,
            children: [
              Text(
                'Link #${index + 1}',
                style: theme.textTheme.labelMedium?.copyWith(
                  fontWeight: FontWeight.w600,
                ),
              ),
              IconButton(
                onPressed: onRemove,
                tooltip: 'Hapus Link ${index + 1}',
                icon: const Icon(Icons.delete_outline,
                    size: 18, color: AppColors.danger),
                visualDensity: VisualDensity.compact,
                constraints: const BoxConstraints(),
                padding: EdgeInsets.zero,
              ),
            ],
          ),
          const SizedBox(height: 8),
          TextFormField(
            initialValue: link.title,
            onChanged: onTitleChanged,
            decoration: InputDecoration(
              labelText: 'Judul Link',
              hintText: 'Contoh: Pendaftaran Peserta',
              isDense: true,
              border: OutlineInputBorder(
                borderRadius: BorderRadius.circular(AppRadius.sm),
              ),
            ),
          ),
          const SizedBox(height: 8),
          TextFormField(
            initialValue: link.url,
            onChanged: onUrlChanged,
            keyboardType: TextInputType.url,
            decoration: InputDecoration(
              labelText: 'URL',
              hintText: 'https://example.com/...',
              isDense: true,
              border: OutlineInputBorder(
                borderRadius: BorderRadius.circular(AppRadius.sm),
              ),
            ),
          ),
        ],
      ),
    );
  }
}

/// Read-only display of GPS Location and Additional Links for Detail screens.
/// Renders nothing when neither GPS coordinates nor valid links are present.
class CommunityLocationAndLinksDisplay extends StatelessWidget {
  final double? latitude;
  final double? longitude;
  final String? address;
  final List<CommunityAdditionalLink> links;
  final Future<bool> Function(String url)? onOpenUrl;

  const CommunityLocationAndLinksDisplay({
    super.key,
    this.latitude,
    this.longitude,
    this.address,
    this.links = const [],
    this.onOpenUrl,
  });

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final hasGps = isValidCommunityCoordinate(latitude, longitude);
    final validLinks = links
        .where((l) => l.title.trim().isNotEmpty && isSafeCommunityHttpUrl(l.url))
        .toList(growable: false);

    if (!hasGps && validLinks.isEmpty) {
      return const SizedBox.shrink();
    }

    final openUrl = onOpenUrl ?? UrlDetector.openUrl;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (hasGps) ...[
          Container(
            padding: const EdgeInsets.all(AppSpacing.md),
            decoration: BoxDecoration(
              color: theme.colorScheme.surfaceContainerLowest,
              borderRadius: BorderRadius.circular(AppRadius.sm),
              border: Border.all(
                color: theme.dividerColor.withValues(alpha: 0.5),
              ),
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Icon(
                      Icons.location_on_outlined,
                      size: 18,
                      color: theme.colorScheme.primary,
                    ),
                    const SizedBox(width: 6),
                    Text(
                      'Lokasi GPS',
                      style: theme.textTheme.titleSmall?.copyWith(
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ],
                ),
                if (address != null && address!.trim().isNotEmpty) ...[
                  const SizedBox(height: 6),
                  Text(address!.trim(), style: theme.textTheme.bodyMedium),
                ],
                const SizedBox(height: 4),
                Text(
                  '${latitude!.toStringAsFixed(6)}, ${longitude!.toStringAsFixed(6)}',
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                ),
                const SizedBox(height: 8),
                OutlinedButton.icon(
                  onPressed: () {
                    final uri = buildGoogleMapsCoordinateUri(
                      latitude!,
                      longitude!,
                    );
                    openUrl(uri.toString());
                  },
                  icon: const Icon(Icons.map_outlined, size: 16),
                  label: const Text('Buka di Google Maps'),
                  style: OutlinedButton.styleFrom(
                    visualDensity: VisualDensity.compact,
                  ),
                ),
              ],
            ),
          ),
        ],
        if (hasGps && validLinks.isNotEmpty)
          const SizedBox(height: AppSpacing.md),
        if (validLinks.isNotEmpty) ...[
          Container(
            padding: const EdgeInsets.all(AppSpacing.md),
            decoration: BoxDecoration(
              color: theme.colorScheme.surfaceContainerLowest,
              borderRadius: BorderRadius.circular(AppRadius.sm),
              border: Border.all(
                color: theme.dividerColor.withValues(alpha: 0.5),
              ),
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Icon(Icons.link, size: 18, color: theme.colorScheme.primary),
                    const SizedBox(width: 6),
                    Text(
                      'Link Tambahan',
                      style: theme.textTheme.titleSmall?.copyWith(
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 8),
                for (int i = 0; i < validLinks.length; i++) ...[
                  InkWell(
                    onTap: () => openUrl(validLinks[i].url),
                    borderRadius: BorderRadius.circular(AppRadius.sm),
                    child: Container(
                      width: double.infinity,
                      padding: const EdgeInsets.symmetric(
                        horizontal: 10,
                        vertical: 10,
                      ),
                      decoration: BoxDecoration(
                        color: theme.colorScheme.surface,
                        borderRadius: BorderRadius.circular(AppRadius.sm),
                        border: Border.all(
                          color: theme.dividerColor.withValues(alpha: 0.4),
                        ),
                      ),
                      child: Row(
                        children: [
                          Icon(
                            Icons.open_in_new,
                            size: 16,
                            color: theme.colorScheme.primary,
                          ),
                          const SizedBox(width: 8),
                          Expanded(
                            child: Text(
                              validLinks[i].title,
                              style: theme.textTheme.bodyMedium?.copyWith(
                                color: theme.colorScheme.primary,
                                fontWeight: FontWeight.w600,
                              ),
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                  if (i < validLinks.length - 1) const SizedBox(height: 8),
                ],
              ],
            ),
          ),
        ],
      ],
    );
  }
}
