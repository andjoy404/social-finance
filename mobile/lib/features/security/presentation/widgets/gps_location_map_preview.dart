import 'package:flutter/material.dart';
import 'package:flutter_map/flutter_map.dart';
import 'package:latlong2/latlong.dart';

import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/theme/app_radius.dart';
import 'package:social_finance/core/utils/url_launcher_utils.dart';

/// Device GPS coordinate for visual preview only.
class GpsMapDevicePoint {
  final double latitude;
  final double longitude;
  final double? accuracyMeters;
  final bool? isInsideRadius;

  const GpsMapDevicePoint({
    required this.latitude,
    required this.longitude,
    this.accuracyMeters,
    this.isInsideRadius,
  });

  bool get isValid =>
      latitude.isFinite &&
      longitude.isFinite &&
      latitude >= -90 &&
      latitude <= 90 &&
      longitude >= -180 &&
      longitude <= 180;
}

/// Registered or candidate RT GPS attendance location for visual preview.
class GpsMapReferenceLocation {
  final String id;
  final String name;
  final double latitude;
  final double longitude;
  final int radiusMeters;
  final bool isActive;
  final bool isMatched;

  const GpsMapReferenceLocation({
    required this.id,
    required this.name,
    required this.latitude,
    required this.longitude,
    required this.radiusMeters,
    this.isActive = true,
    this.isMatched = false,
  });

  bool get isValid =>
      latitude.isFinite &&
      longitude.isFinite &&
      latitude >= -90 &&
      latitude <= 90 &&
      longitude >= -180 &&
      longitude <= 180 &&
      radiusMeters > 0;
}

/// Builds a standard coordinate-based Google Maps URI requiring no API key.
Uri buildGoogleMapsCoordinateUri(double latitude, double longitude) {
  return Uri.parse(
    'https://www.google.com/maps/search/?api=1&query=${latitude.toStringAsFixed(6)},${longitude.toStringAsFixed(6)}',
  );
}

/// Computes a sensible zoom level for a single reference point and radius
/// so the map is neither zoomed too close nor too far out.
double computeZoomForRadiusMeters(int radiusMeters) {
  if (radiusMeters <= 20) return 18.5;
  if (radiusMeters <= 50) return 17.6;
  if (radiusMeters <= 100) return 17.0;
  if (radiusMeters <= 200) return 16.2;
  if (radiusMeters <= 400) return 15.3;
  if (radiusMeters <= 900) return 14.2;
  if (radiusMeters <= 2000) return 13.0;
  return 11.8;
}

/// Reusable OpenStreetMap (`flutter_map`) GPS preview widget shared by:
/// - Manager Add/Edit GPS Location dialog (`AttendanceMethodSettingsSection`)
/// - Security Officer GPS Attendance panel (`SecurityAbsenScreen`)
///
/// Visual preview only — backend remains the authoritative validator.
/// Tile load failures never block coordinate saving or attendance submission.
class GpsLocationMapPreview extends StatefulWidget {
  final GpsMapDevicePoint? devicePosition;
  final List<GpsMapReferenceLocation> referenceLocations;
  final bool isLoading;
  final String? errorMessage;
  final double height;
  final String openInMapsLabel;
  final Future<bool> Function(Uri uri)? onOpenGoogleMaps;
  final ValueChanged<LatLng>? onMapTap;
  final String? tapHintText;
  final TileProvider? tileProvider;
  final bool initialTileError;

  const GpsLocationMapPreview({
    super.key,
    this.devicePosition,
    this.referenceLocations = const [],
    this.isLoading = false,
    this.errorMessage,
    this.height = 200,
    this.openInMapsLabel = 'Buka di Google Maps',
    this.onOpenGoogleMaps,
    this.onMapTap,
    this.tapHintText,
    this.tileProvider,
    this.initialTileError = false,
  });

  @override
  State<GpsLocationMapPreview> createState() => _GpsLocationMapPreviewState();
}

class _GpsLocationMapPreviewState extends State<GpsLocationMapPreview> {
  late final MapController _mapController;
  bool _mapReady = false;
  late bool _tileLoadFailed;

  @override
  void initState() {
    super.initState();
    _mapController = MapController();
    _tileLoadFailed = widget.initialTileError;
  }

  @override
  void dispose() {
    _mapController.dispose();
    super.dispose();
  }

  List<GpsMapReferenceLocation> get _validLocations =>
      widget.referenceLocations.where((l) => l.isValid).toList(growable: false);

  GpsMapDevicePoint? get _validDevice =>
      widget.devicePosition != null && widget.devicePosition!.isValid
          ? widget.devicePosition
          : null;

  @override
  void didUpdateWidget(covariant GpsLocationMapPreview oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.initialTileError != oldWidget.initialTileError) {
      _tileLoadFailed = widget.initialTileError;
    }
    if (_mapReady && _hasCameraRelevantChange(oldWidget)) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && _mapReady) {
          _fitViewport();
        }
      });
    }
  }

  bool _hasCameraRelevantChange(GpsLocationMapPreview old) {
    final oldDev = old.devicePosition;
    final newDev = widget.devicePosition;
    if (oldDev?.latitude != newDev?.latitude ||
        oldDev?.longitude != newDev?.longitude) {
      return true;
    }
    if (old.referenceLocations.length != widget.referenceLocations.length) {
      return true;
    }
    for (int i = 0; i < widget.referenceLocations.length; i++) {
      final a = old.referenceLocations[i];
      final b = widget.referenceLocations[i];
      if (a.latitude != b.latitude ||
          a.longitude != b.longitude ||
          a.radiusMeters != b.radiusMeters ||
          a.isActive != b.isActive) {
        return true;
      }
    }
    return false;
  }

  List<LatLng> _allPoints() {
    final pts = <LatLng>[];
    final dev = _validDevice;
    if (dev != null) {
      pts.add(LatLng(dev.latitude, dev.longitude));
    }
    for (final loc in _validLocations) {
      pts.add(LatLng(loc.latitude, loc.longitude));
    }
    return pts;
  }

  /// Default canvas center when interactive tap-to-pick mode is enabled before
  /// the user has picked any coordinate. Never persisted or treated as an actual
  /// GPS coordinate.
  static const LatLng _defaultTapCanvasCenter = LatLng(-6.200000, 106.816666);

  LatLng _initialCenter() {
    final pts = _allPoints();
    if (pts.isEmpty) {
      return _defaultTapCanvasCenter;
    }
    if (pts.length == 1) return pts.first;
    double latSum = 0;
    double lonSum = 0;
    for (final p in pts) {
      latSum += p.latitude;
      lonSum += p.longitude;
    }
    return LatLng(latSum / pts.length, lonSum / pts.length);
  }

  double _initialZoom() {
    final locs = _validLocations;
    if (locs.isEmpty && _validDevice == null) {
      return 12.0;
    }
    if (locs.length == 1 && _validDevice == null) {
      return computeZoomForRadiusMeters(locs.first.radiusMeters);
    }
    if (locs.isEmpty && _validDevice != null) {
      return 17.0;
    }
    return 16.0;
  }

  void _handleMapTap(LatLng point) {
    final cb = widget.onMapTap;
    if (cb == null) return;
    if (!point.latitude.isFinite ||
        !point.longitude.isFinite ||
        point.latitude < -90 ||
        point.latitude > 90 ||
        point.longitude < -180 ||
        point.longitude > 180) {
      return;
    }
    cb(point);
  }

  void _fitViewport() {
    final pts = _allPoints();
    if (pts.isEmpty) return;
    try {
      if (pts.length == 1) {
        final zoom = _validLocations.length == 1 && _validDevice == null
            ? computeZoomForRadiusMeters(_validLocations.first.radiusMeters)
            : 17.0;
        _mapController.move(pts.first, zoom);
        return;
      }
      final bounds = LatLngBounds.fromPoints(pts);
      // If all points are virtually identical, avoid zero-area bounds zoom spike.
      final latSpan = (bounds.north - bounds.south).abs();
      final lonSpan = (bounds.east - bounds.west).abs();
      if (latSpan < 0.00005 && lonSpan < 0.00005) {
        final maxRad = _validLocations.isEmpty
            ? 50
            : _validLocations
                .map((l) => l.radiusMeters)
                .reduce((a, b) => a > b ? a : b);
        _mapController.move(pts.first, computeZoomForRadiusMeters(maxRad));
        return;
      }
      _mapController.fitCamera(
        CameraFit.bounds(
          bounds: bounds,
          padding: const EdgeInsets.all(36),
          maxZoom: 17.5,
          minZoom: 10.0,
        ),
      );
    } catch (_) {
      // Never crash dialog or screen if map controller is detached mid-dispose.
    }
  }

  Future<void> _handleOpenInGoogleMaps() async {
    final dev = _validDevice;
    final locs = _validLocations;
    double? lat;
    double? lon;
    if (dev != null) {
      lat = dev.latitude;
      lon = dev.longitude;
    } else if (locs.isNotEmpty) {
      lat = locs.first.latitude;
      lon = locs.first.longitude;
    }
    if (lat == null || lon == null) return;

    final uri = buildGoogleMapsCoordinateUri(lat, lon);
    bool launched = false;
    try {
      if (widget.onOpenGoogleMaps != null) {
        launched = await widget.onOpenGoogleMaps!(uri);
      } else {
        launched = await UrlDetector.openUrl(uri.toString());
      }
    } catch (_) {
      launched = false;
    }
    if (!launched && mounted) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('Tidak dapat membuka Google Maps pada perangkat ini.'),
          backgroundColor: AppColors.danger,
        ),
      );
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final isDark = theme.brightness == Brightness.dark;
    final surfaceBg = isDark
        ? theme.colorScheme.surfaceContainerHighest
        : theme.colorScheme.surfaceContainerLow;
    final borderColor = theme.dividerColor.withValues(alpha: 0.35);

    if (widget.isLoading) {
      return Container(
        key: const Key('gps_map_loading_state'),
        height: widget.height,
        width: double.infinity,
        decoration: BoxDecoration(
          color: surfaceBg,
          borderRadius: BorderRadius.circular(AppRadius.sm),
          border: Border.all(color: borderColor),
        ),
        child: const Center(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              SizedBox(
                width: 22,
                height: 22,
                child: CircularProgressIndicator(strokeWidth: 2.2),
              ),
              SizedBox(height: 8),
              Text(
                'Memuat preview peta GPS...',
                style: TextStyle(fontSize: 12),
              ),
            ],
          ),
        ),
      );
    }

    final dev = _validDevice;
    final locs = _validLocations;
    final hasAnyPoint = dev != null || locs.isNotEmpty;
    final isTapSelectable = widget.onMapTap != null;

    if (!hasAnyPoint && !isTapSelectable) {
      return Container(
        key: const Key('gps_map_empty_state'),
        width: double.infinity,
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 16),
        decoration: BoxDecoration(
          color: surfaceBg,
          borderRadius: BorderRadius.circular(AppRadius.sm),
          border: Border.all(
            color: widget.errorMessage != null
                ? AppColors.danger.withValues(alpha: 0.5)
                : borderColor,
          ),
        ),
        child: Row(
          children: [
            Icon(
              widget.errorMessage != null
                  ? Icons.location_off_outlined
                  : Icons.map_outlined,
              size: 20,
              color: widget.errorMessage != null
                  ? AppColors.danger
                  : theme.colorScheme.onSurfaceVariant,
            ),
            const SizedBox(width: 10),
            Expanded(
              child: Text(
                widget.errorMessage ??
                    'Koordinat belum tersedia. Tekan "Gunakan Lokasi Saat Ini" atau isi latitude & longitude untuk melihat preview peta.',
                style: TextStyle(
                  fontSize: 12,
                  color: widget.errorMessage != null
                      ? AppColors.danger
                      : theme.colorScheme.onSurfaceVariant,
                ),
              ),
            ),
          ],
        ),
      );
    }

    final circles = <CircleMarker>[];
    for (final loc in locs) {
      final circleColor = loc.isMatched
          ? AppColors.success
          : (dev != null ? AppColors.warning : AppColors.accent);
      circles.add(
        CircleMarker(
          point: LatLng(loc.latitude, loc.longitude),
          radius: loc.radiusMeters.toDouble(),
          useRadiusInMeter: true,
          color: circleColor.withValues(alpha: 0.18),
          borderColor: circleColor.withValues(alpha: 0.85),
          borderStrokeWidth: 2,
        ),
      );
    }

    final markers = <Marker>[];
    for (final loc in locs) {
      final pinColor = loc.isMatched
          ? AppColors.success
          : (dev != null ? AppColors.warning : AppColors.accent);
      markers.add(
        Marker(
          point: LatLng(loc.latitude, loc.longitude),
          width: 132,
          height: 84,
          // Alignment.center places the exact center (width/2, height/2) of this
          // Marker box directly on LatLng(loc.latitude, loc.longitude) — matching
          // CircleMarker's geographic center with 0.0px offset at every zoom level.
          alignment: Alignment.center,
          child: Stack(
            key: Key('gps_map_location_marker_${loc.id}'),
            clipBehavior: Clip.none,
            alignment: Alignment.center,
            children: [
              // Floating label pill positioned above the center dot so it never
              // shifts the geographic anchor point.
              Positioned(
                bottom: 52,
                child: Container(
                  constraints: const BoxConstraints(maxWidth: 124),
                  padding: const EdgeInsets.symmetric(
                    horizontal: 6,
                    vertical: 2,
                  ),
                  decoration: BoxDecoration(
                    color: isDark
                        ? Colors.black.withValues(alpha: 0.82)
                        : Colors.white.withValues(alpha: 0.94),
                    borderRadius: BorderRadius.circular(6),
                    border: Border.all(color: pinColor, width: 1),
                  ),
                  child: Text(
                    loc.name.isEmpty ? 'Lokasi GPS' : loc.name,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 10,
                      fontWeight: FontWeight.w600,
                      color: isDark ? Colors.white : Colors.black87,
                    ),
                  ),
                ),
              ),
              // Exact center anchor dot placed at (0, 0) = LatLng(lat, lon).
              Container(
                key: Key('gps_map_location_center_dot_${loc.id}'),
                width: 14,
                height: 14,
                decoration: BoxDecoration(
                  color: pinColor,
                  shape: BoxShape.circle,
                  border: Border.all(color: Colors.white, width: 2.5),
                  boxShadow: [
                    BoxShadow(
                      color: Colors.black.withValues(alpha: 0.35),
                      blurRadius: 4,
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
      );
    }

    if (dev != null) {
      final devColor = dev.isInsideRadius == true
          ? AppColors.success
          : (dev.isInsideRadius == false ? AppColors.danger : AppColors.accent);
      markers.add(
        Marker(
          point: LatLng(dev.latitude, dev.longitude),
          width: 104,
          height: 84,
          alignment: Alignment.center,
          child: Stack(
            key: const Key('gps_map_device_marker'),
            clipBehavior: Clip.none,
            alignment: Alignment.center,
            children: [
              Positioned(
                bottom: 56,
                child: Container(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 6,
                    vertical: 2,
                  ),
                  decoration: BoxDecoration(
                    color: devColor,
                    borderRadius: BorderRadius.circular(6),
                  ),
                  child: const Text(
                    'Posisi Anda',
                    style: TextStyle(
                      fontSize: 9,
                      fontWeight: FontWeight.bold,
                      color: Colors.white,
                    ),
                  ),
                ),
              ),
              Container(
                width: 22,
                height: 22,
                decoration: BoxDecoration(
                  color: devColor,
                  shape: BoxShape.circle,
                  border: Border.all(color: Colors.white, width: 2.5),
                  boxShadow: [
                    BoxShadow(
                      color: Colors.black.withValues(alpha: 0.35),
                      blurRadius: 4,
                    ),
                  ],
                ),
                child: const Icon(
                  Icons.my_location,
                  size: 12,
                  color: Colors.white,
                ),
              ),
            ],
          ),
        ),
      );
    }

    final displayLat = dev?.latitude ?? (locs.isNotEmpty ? locs.first.latitude : null);
    final displayLon = dev?.longitude ?? (locs.isNotEmpty ? locs.first.longitude : null);
    final hintLabel =
        widget.tapHintText ?? 'Ketuk peta untuk menentukan titik lokasi absensi';

    return Column(
      key: hasAnyPoint
          ? const Key('gps_location_map_preview')
          : const Key('gps_location_map_picker_canvas'),
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (!hasAnyPoint) ...[
          Container(
            key: const Key('gps_map_empty_state'),
            width: double.infinity,
            margin: const EdgeInsets.only(bottom: 8),
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
            decoration: BoxDecoration(
              color: surfaceBg,
              borderRadius: BorderRadius.circular(AppRadius.sm),
              border: Border.all(
                color: widget.errorMessage != null
                    ? AppColors.danger.withValues(alpha: 0.5)
                    : borderColor,
              ),
            ),
            child: Row(
              children: [
                Icon(
                  widget.errorMessage != null
                      ? Icons.location_off_outlined
                      : Icons.touch_app_outlined,
                  size: 16,
                  color: widget.errorMessage != null
                      ? AppColors.danger
                      : AppColors.accent,
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    widget.errorMessage ??
                        'Koordinat belum dipilih. $hintLabel, gunakan GPS perangkat, atau isi manual.',
                    style: TextStyle(
                      fontSize: 11.5,
                      color: widget.errorMessage != null
                          ? AppColors.danger
                          : theme.colorScheme.onSurfaceVariant,
                    ),
                  ),
                ),
              ],
            ),
          ),
        ] else if (widget.errorMessage != null) ...[
          Padding(
            padding: const EdgeInsets.only(bottom: 6),
            child: Text(
              widget.errorMessage!,
              style: const TextStyle(fontSize: 11.5, color: AppColors.danger),
            ),
          ),
        ],
        if (isTapSelectable && hasAnyPoint)
          Padding(
            padding: const EdgeInsets.only(bottom: 6),
            child: Row(
              key: const Key('gps_map_tap_hint'),
              children: [
                const Icon(
                  Icons.touch_app_outlined,
                  size: 14,
                  color: AppColors.accent,
                ),
                const SizedBox(width: 6),
                Expanded(
                  child: Text(
                    hintLabel,
                    style: TextStyle(
                      fontSize: 11.5,
                      color: theme.colorScheme.onSurfaceVariant,
                    ),
                  ),
                ),
              ],
            ),
          ),
        ClipRRect(
          borderRadius: BorderRadius.circular(AppRadius.sm),
          child: Container(
            height: widget.height,
            width: double.infinity,
            decoration: BoxDecoration(
              color: surfaceBg,
              border: Border.all(color: borderColor),
              borderRadius: BorderRadius.circular(AppRadius.sm),
            ),
            child: Stack(
              children: [
                FlutterMap(
                  mapController: _mapController,
                  options: MapOptions(
                    initialCenter: _initialCenter(),
                    initialZoom: _initialZoom(),
                    minZoom: 5,
                    maxZoom: 19,
                    onTap: isTapSelectable
                        ? (_, point) => _handleMapTap(point)
                        : null,
                    onMapReady: () {
                      if (!mounted) return;
                      _mapReady = true;
                      if (hasAnyPoint) {
                        _fitViewport();
                      }
                    },
                  ),
                  children: [
                    TileLayer(
                      urlTemplate:
                          'https://tile.openstreetmap.org/{z}/{x}/{y}.png',
                      userAgentPackageName: 'id.urena.social_finance',
                      tileProvider: widget.tileProvider,
                      errorTileCallback: (tile, error, stackTrace) {
                        if (mounted && !_tileLoadFailed) {
                          setState(() => _tileLoadFailed = true);
                        }
                      },
                    ),
                    if (circles.isNotEmpty) CircleLayer(circles: circles),
                    if (markers.isNotEmpty) MarkerLayer(markers: markers),
                  ],
                ),
                // Coordinate badge (only when actual/selected coordinates exist)
                if (displayLat != null && displayLon != null)
                  Positioned(
                    left: 8,
                    bottom: 8,
                    child: Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 8,
                        vertical: 4,
                      ),
                      decoration: BoxDecoration(
                        color: Colors.black.withValues(alpha: 0.72),
                        borderRadius: BorderRadius.circular(6),
                      ),
                      child: Text(
                        '${displayLat.toStringAsFixed(6)}, ${displayLon.toStringAsFixed(6)}',
                        key: const Key('gps_map_coordinate_label'),
                        style: const TextStyle(
                          color: Colors.white,
                          fontSize: 10,
                          fontFamily: 'monospace',
                        ),
                      ),
                    ),
                  ),
                // OSM attribution (required by OSM usage policy)
                Positioned(
                  right: 6,
                  bottom: 6,
                  child: Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 5,
                      vertical: 2,
                    ),
                    decoration: BoxDecoration(
                      color: Colors.black.withValues(alpha: 0.55),
                      borderRadius: BorderRadius.circular(4),
                    ),
                    child: const Text(
                      '© OpenStreetMap',
                      style: TextStyle(color: Colors.white70, fontSize: 9),
                    ),
                  ),
                ),
                // Non-blocking tile failure banner
                if (_tileLoadFailed)
                  Positioned(
                    top: 8,
                    left: 8,
                    right: 8,
                    child: Container(
                      key: const Key('gps_map_tile_error_banner'),
                      padding: const EdgeInsets.symmetric(
                        horizontal: 8,
                        vertical: 5,
                      ),
                      decoration: BoxDecoration(
                        color: AppColors.warning.withValues(alpha: 0.92),
                        borderRadius: BorderRadius.circular(6),
                      ),
                      child: const Row(
                        children: [
                          Icon(
                            Icons.wifi_off,
                            size: 14,
                            color: Colors.black87,
                          ),
                          SizedBox(width: 6),
                          Expanded(
                            child: Text(
                              'Tile peta gagal dimuat. Koordinat & radius tetap valid.',
                              style: TextStyle(
                                fontSize: 11,
                                color: Colors.black87,
                                fontWeight: FontWeight.w600,
                              ),
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
              ],
            ),
          ),
        ),
        if (hasAnyPoint) ...[
          const SizedBox(height: 6),
          Row(
            mainAxisAlignment: MainAxisAlignment.spaceBetween,
            children: [
              if (dev != null && locs.isNotEmpty)
                Flexible(
                  child: Wrap(
                    spacing: 10,
                    runSpacing: 2,
                    children: [
                      _LegendDot(
                        color: dev.isInsideRadius == true
                            ? AppColors.success
                            : (dev.isInsideRadius == false
                                ? AppColors.danger
                                : AppColors.accent),
                        label: 'Posisi Anda',
                      ),
                      const _LegendDot(
                        color: AppColors.warning,
                        label: 'Lokasi Pos RT',
                      ),
                    ],
                  ),
                )
              else
                const SizedBox.shrink(),
              TextButton.icon(
                key: const Key('gps_map_open_google_maps_button'),
                style: TextButton.styleFrom(
                  visualDensity: VisualDensity.compact,
                  padding: const EdgeInsets.symmetric(
                    horizontal: 8,
                    vertical: 4,
                  ),
                ),
                onPressed: _handleOpenInGoogleMaps,
                icon: const Icon(Icons.open_in_new, size: 15),
                label: Text(
                  widget.openInMapsLabel,
                  style: const TextStyle(fontSize: 12),
                ),
              ),
            ],
          ),
        ],
      ],
    );
  }
}

class _LegendDot extends StatelessWidget {
  final Color color;
  final String label;

  const _LegendDot({required this.color, required this.label});

  @override
  Widget build(BuildContext context) {
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Container(
          width: 8,
          height: 8,
          decoration: BoxDecoration(color: color, shape: BoxShape.circle),
        ),
        const SizedBox(width: 4),
        Text(
          label,
          style: TextStyle(
            fontSize: 11,
            color: Theme.of(context).colorScheme.onSurfaceVariant,
          ),
        ),
      ],
    );
  }
}
