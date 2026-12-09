import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_map/flutter_map.dart';
import 'package:latlong2/latlong.dart' hide Path;
import 'package:url_launcher/url_launcher.dart';

import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/theme/app_radius.dart';
import 'package:social_finance/core/theme/app_spacing.dart';
import 'package:social_finance/core/utils/description_editor_utils.dart';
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

final RegExp _organizerPhoneRegex = RegExp(r'^\+?[0-9][0-9\s\-()]{5,24}$');
final RegExp _organizerEmailRegex = RegExp(r'^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$');

bool isValidOrganizerPhone(String raw) {
  final trimmed = raw.trim();
  if (!_organizerPhoneRegex.hasMatch(trimmed)) return false;
  final digits = trimmed.replaceAll(RegExp(r'\D'), '').length;
  return digits >= 6 && digits <= 20;
}

bool isValidOrganizerEmail(String raw) {
  return _organizerEmailRegex.hasMatch(raw.trim());
}

Uri buildTelUri(String phone) {
  final sanitized = phone.trim().replaceAll(RegExp(r'[^+0-9]'), '');
  return Uri(scheme: 'tel', path: sanitized);
}

Uri buildMailtoUri(String email) {
  return Uri(scheme: 'mailto', path: email.trim());
}

Future<bool> openCommunityUri(Uri uri) async {
  const allowed = {'http', 'https', 'tel', 'mailto'};
  if (!allowed.contains(uri.scheme.toLowerCase())) return false;
  try {
    return await launchUrl(uri, mode: LaunchMode.externalApplication);
  } catch (_) {
    return false;
  }
}

/// Validates and normalizes organizer contacts before submission.
({List<CommunityOrganizerContact> contacts, String? error})
validateCommunityOrganizerContacts(List<CommunityOrganizerContact> drafts) {
  final out = <CommunityOrganizerContact>[];
  for (int i = 0; i < drafts.length; i++) {
    final name = drafts[i].name.trim();
    final type = drafts[i].type.trim().toLowerCase();
    final value = drafts[i].value.trim();
    if (name.isEmpty && value.isEmpty) continue;
    if (name.isEmpty) {
      return (contacts: const [], error: 'Nama Kontak #${i + 1} wajib diisi.');
    }
    if (value.isEmpty) {
      return (contacts: const [], error: 'Nilai Kontak #${i + 1} wajib diisi.');
    }
    if (type != 'phone' && type != 'email') {
      return (
        contacts: const [],
        error: 'Jenis Kontak #${i + 1} harus Nomor Telepon atau Email.',
      );
    }
    if (type == 'phone' && !isValidOrganizerPhone(value)) {
      return (
        contacts: const [],
        error:
            'Nomor telepon pada Kontak #${i + 1} tidak valid (gunakan 6–20 digit, boleh diawali + atau 0).',
      );
    }
    if (type == 'email' && !isValidOrganizerEmail(value)) {
      return (
        contacts: const [],
        error: 'Alamat email pada Kontak #${i + 1} tidak valid.',
      );
    }
    out.add(CommunityOrganizerContact(name: name, type: type, value: value));
  }
  return (contacts: out, error: null);
}

const List<String> _idFullMonths = [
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

String _formatSingleWibDateTime(DateTime dt) {
  final wib = dt.toUtc().add(const Duration(hours: 7));
  final hh = wib.hour.toString().padLeft(2, '0');
  final mm = wib.minute.toString().padLeft(2, '0');
  return '${wib.day} ${_idFullMonths[wib.month - 1]} ${wib.year}, $hh.$mm';
}

/// Formats the execution schedule range (NEVER publication schedule) for clipboard copy:
/// e.g. "20 Januari 2027, 09.00 – 20 Januari 2027, 15.00 WIB"
String formatCommunityExecutionScheduleRange(
  DateTime? startsAt,
  DateTime? endsAt,
) {
  if (startsAt == null) return '';
  final startText = _formatSingleWibDateTime(startsAt);
  if (endsAt == null) return '$startText WIB';
  return '$startText – ${_formatSingleWibDateTime(endsAt)} WIB';
}

/// Neon smooth icon color tokens matching Web & KAS card visual language.
class CommunityIconColors {
  CommunityIconColors._();

  static const Color schedule = Color(0xFFFF9830); // Neon smooth orange — Waktu / Jadwal
  static const Color startTime = Color(0xFF22C55E); // Neon smooth green — Mulai
  static const Color endTime = Color(0xFFF2495C); // Neon smooth red — Selesai
  static const Color location = Color(0xFFB0B8C4); // Light gray — Lokasi
  static const Color contact = Color(0xFFA970FF); // Neon smooth purple — Penyelenggara / Kontak
  static const Color link = Color(0xFF5794F2); // Neon smooth blue — Link
}

/// Shared hierarchical time display for Detail Kegiatan and Detail Pengumuman:
///
///   `[Waktu icon]` Waktu
///       `[Green Mulai icon]` Mulai
///           `startText`
///       `[Red Selesai icon]` Selesai
///           `endText`
class CommunityTimeHierarchySection extends StatelessWidget {
  final String? startText;
  final String? endText;

  const CommunityTimeHierarchySection({
    super.key,
    this.startText,
    this.endText,
  });

  @override
  Widget build(BuildContext context) {
    final normalizedStart = startText?.trim() ?? '';
    final normalizedEnd = endText?.trim() ?? '';
    if (normalizedStart.isEmpty && normalizedEnd.isEmpty) {
      return const SizedBox.shrink();
    }

    final theme = Theme.of(context);
    final mutedColor = AppColors.textMutedColor(context);

    return Padding(
      key: const Key('community-time-hierarchy-section'),
      padding: const EdgeInsets.only(bottom: 10),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.center,
            children: [
              const Icon(
                Icons.schedule,
                key: Key('community-time-header-icon'),
                size: 18,
                color: CommunityIconColors.schedule,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  'Waktu',
                  style: theme.textTheme.labelSmall?.copyWith(
                    color: mutedColor,
                    fontWeight: FontWeight.w600,
                  ),
                ),
              ),
            ],
          ),
          const SizedBox(height: 6),
          Padding(
            padding: const EdgeInsets.only(left: 26),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                if (normalizedStart.isNotEmpty)
                  Padding(
                    key: const Key('community-time-start-row'),
                    padding: EdgeInsets.only(
                      bottom: normalizedEnd.isNotEmpty ? 8 : 0,
                    ),
                    child: Row(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        const Padding(
                          padding: EdgeInsets.only(top: 1),
                          child: Icon(
                            Icons.play_circle_outline,
                            key: Key('community-time-start-icon'),
                            size: 16,
                            color: CommunityIconColors.startTime,
                          ),
                        ),
                        const SizedBox(width: 6),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                'Mulai',
                                style: theme.textTheme.labelSmall?.copyWith(
                                  color: mutedColor,
                                  fontWeight: FontWeight.w600,
                                ),
                              ),
                              const SizedBox(height: 2),
                              Text(
                                normalizedStart,
                                softWrap: true,
                                style: theme.textTheme.bodyMedium,
                              ),
                            ],
                          ),
                        ),
                      ],
                    ),
                  ),
                if (normalizedEnd.isNotEmpty)
                  Row(
                    key: const Key('community-time-end-row'),
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      const Padding(
                        padding: EdgeInsets.only(top: 1),
                        child: Icon(
                          Icons.stop_circle_outlined,
                          key: Key('community-time-end-icon'),
                          size: 16,
                          color: CommunityIconColors.endTime,
                        ),
                      ),
                      const SizedBox(width: 6),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              'Selesai',
                              style: theme.textTheme.labelSmall?.copyWith(
                                color: mutedColor,
                                fontWeight: FontWeight.w600,
                              ),
                            ),
                            const SizedBox(height: 2),
                            Text(
                              normalizedEnd,
                              softWrap: true,
                              style: theme.textTheme.bodyMedium,
                            ),
                          ],
                        ),
                      ),
                    ],
                  ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

/// Official 4-color Google Maps pin icon (Red, Blue, Yellow, Green).
class GoogleMapsPinIcon extends StatelessWidget {
  final double size;

  const GoogleMapsPinIcon({super.key, this.size = 18});

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      key: const Key('google-maps-pin-icon'),
      width: size,
      height: size,
      child: CustomPaint(painter: _GoogleMapsPinPainter()),
    );
  }
}

class _GoogleMapsPinPainter extends CustomPainter {
  @override
  void paint(Canvas canvas, Size size) {
    final sx = size.width / 24.0;
    final sy = size.height / 24.0;
    canvas.save();
    canvas.scale(sx, sy);

    // Pin silhouette clip for crisp 4-color composition
    final pinPath = Path()
      ..moveTo(12, 2)
      ..cubicTo(7.58, 2, 4, 5.58, 4, 10)
      ..cubicTo(4, 15.25, 10.5, 20.4, 11.6, 21.75)
      ..cubicTo(11.82, 22.02, 12.18, 22.02, 12.4, 21.75)
      ..cubicTo(13.5, 20.4, 20, 15.25, 20, 10)
      ..cubicTo(20, 5.58, 16.42, 2, 12, 2)
      ..close();

    canvas.clipPath(pinPath);

    // Red top-left
    canvas.drawRect(
      const Rect.fromLTWH(0, 0, 12, 9.5),
      Paint()..color = const Color(0xFFEA4335),
    );
    // Blue top-right
    canvas.drawRect(
      const Rect.fromLTWH(12, 0, 12, 11.5),
      Paint()..color = const Color(0xFF4285F4),
    );
    // Yellow middle-left
    canvas.drawRect(
      const Rect.fromLTWH(0, 9.5, 11.5, 6.5),
      Paint()..color = const Color(0xFFFBBC05),
    );
    // Green bottom & lower-right
    canvas.drawPath(
      Path()
        ..moveTo(0, 16)
        ..lineTo(11.5, 11.5)
        ..lineTo(24, 11.5)
        ..lineTo(24, 24)
        ..lineTo(0, 24)
        ..close(),
      Paint()..color = const Color(0xFF34A853),
    );

    // Inner white dot
    canvas.drawCircle(
      const Offset(12, 9.6),
      2.8,
      Paint()..color = Colors.white,
    );

    canvas.restore();
  }

  @override
  bool shouldRepaint(covariant CustomPainter oldDelegate) => false;
}

/// Single button to copy the entire execution schedule range to clipboard.
/// Intended for Kegiatan & Pengumuman forms (create/edit).
class CommunityCopyScheduleButton extends StatelessWidget {
  final DateTime? startsAt;
  final DateTime? endsAt;
  final Future<void> Function(String text)? onCopyText;

  const CommunityCopyScheduleButton({
    super.key,
    required this.startsAt,
    this.endsAt,
    this.onCopyText,
  });

  @override
  Widget build(BuildContext context) {
    final formatted = formatCommunityExecutionScheduleRange(startsAt, endsAt);

    return Align(
      alignment: Alignment.centerLeft,
      child: OutlinedButton.icon(
        key: const Key('community-copy-schedule-btn'),
        onPressed: () async {
          if (formatted.isEmpty) {
            if (!context.mounted) return;
            ScaffoldMessenger.of(context)
              ..hideCurrentSnackBar()
              ..showSnackBar(
                const SnackBar(
                  content: Text('Jadwal kegiatan belum diisi'),
                  duration: Duration(seconds: 2),
                ),
              );
            return;
          }
          if (onCopyText != null) {
            await onCopyText!(formatted);
          } else {
            await Clipboard.setData(ClipboardData(text: formatted));
          }
          if (!context.mounted) return;
          ScaffoldMessenger.of(context)
            ..hideCurrentSnackBar()
            ..showSnackBar(
              const SnackBar(
                content: Text('Jadwal berhasil disalin'),
                duration: Duration(seconds: 2),
              ),
            );
        },
        icon: const Icon(Icons.copy_outlined, size: 16),
        label: const Text('Copy Jadwal Kegiatan'),
        style: OutlinedButton.styleFrom(
          visualDensity: VisualDensity.compact,
        ),
      ),
    );
  }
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
  late TextDirection _textDirection;

  @override
  void initState() {
    super.initState();
    _textDirection = detectActiveLineTextDirection(
      widget.controller.text,
      widget.controller.selection.isValid
          ? widget.controller.selection.baseOffset
          : widget.controller.text.length,
    );
    widget.controller.addListener(_syncTextDirection);
  }

  @override
  void didUpdateWidget(covariant ExpandableDescriptionField oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.controller != widget.controller) {
      oldWidget.controller.removeListener(_syncTextDirection);
      widget.controller.addListener(_syncTextDirection);
      _syncTextDirection();
    }
  }

  @override
  void dispose() {
    widget.controller.removeListener(_syncTextDirection);
    super.dispose();
  }

  void _syncTextDirection() {
    final nextDir = detectActiveLineTextDirection(
      widget.controller.text,
      widget.controller.selection.isValid
          ? widget.controller.selection.baseOffset
          : widget.controller.text.length,
    );
    if (nextDir != _textDirection && mounted) {
      setState(() => _textDirection = nextDir);
    }
  }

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
          textDirection: _textDirection,
          textAlign: TextAlign.start,
          inputFormatters: const [DescriptionListFormatter()],
          minLines: _expanded ? 12 : 5,
          maxLines: _expanded ? 18 : 8,
          decoration: InputDecoration(
            hintText: widget.hintText,
            alignLabelWithHint: true,
            helperText:
                'Mendukung Bahasa Arab (RTL otomatis), bullet (- ), dan nomor (1. ).',
            helperMaxLines: 2,
            border: OutlineInputBorder(
              borderRadius: BorderRadius.circular(AppRadius.sm),
            ),
          ),
        ),
      ],
    );
  }
}

/// Renders plain-text Kegiatan/Pengumuman descriptions with automatic per-paragraph
/// LTR/RTL direction (UAX #9) and clean bullet/numbered list indentation.
class CommunityDescriptionText extends StatelessWidget {
  final String text;
  final TextStyle? style;

  const CommunityDescriptionText({
    super.key,
    required this.text,
    this.style,
  });

  @override
  Widget build(BuildContext context) {
    final blocks = parseDescriptionLines(text);
    final effectiveStyle =
        style ?? Theme.of(context).textTheme.bodyMedium?.copyWith(height: 1.6);

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (int i = 0; i < blocks.length; i++) ...[
          if (blocks[i].kind == DescriptionBlockKind.empty)
            const SizedBox(height: 8)
          else if (blocks[i].kind == DescriptionBlockKind.bullet ||
              blocks[i].kind == DescriptionBlockKind.numbered)
            Directionality(
              textDirection: blocks[i].direction,
              child: Padding(
                padding: const EdgeInsetsDirectional.only(start: 8, bottom: 4),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      blocks[i].marker ?? '•',
                      style: effectiveStyle?.copyWith(
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        blocks[i].text,
                        style: effectiveStyle,
                        textAlign: TextAlign.start,
                      ),
                    ),
                  ],
                ),
              ),
            )
          else
            Directionality(
              textDirection: blocks[i].direction,
              child: Padding(
                padding: const EdgeInsets.only(bottom: 4),
                child: Text(
                  blocks[i].text,
                  style: effectiveStyle,
                  textAlign: TextAlign.start,
                ),
              ),
            ),
        ],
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
  final bool readOnly;

  const CommunityVisualMapPicker({
    super.key,
    required this.latitude,
    required this.longitude,
    required this.onSelectPoint,
    this.height = 220,
    this.tileProvider,
    this.initialTileError = false,
    this.readOnly = false,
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
        if (!widget.readOnly) ...[
          Text(
            _hasPoint
                ? 'Ketuk titik lain di peta untuk memindahkan pin lokasi.'
                : 'Belum ada titik terpilih. Ketuk peta untuk menentukan lokasi secara manual atau tekan Ambil Lokasi Saat Ini.',
            style: theme.textTheme.bodySmall?.copyWith(
              color: theme.colorScheme.onSurfaceVariant,
            ),
          ),
          const SizedBox(height: 6),
        ],
        ClipRRect(
          borderRadius: BorderRadius.circular(AppRadius.sm),
          child: Container(
            key: Key(
              widget.readOnly
                  ? 'community-visual-map-preview'
                  : 'community-visual-map-picker',
            ),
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
                    onTap: widget.readOnly ? null : (_, point) => _handleTap(point),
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

/// Multi-entry Organizer Contacts editor (phone or email) for Kegiatan & Pengumuman.
class CommunityOrganizerContactsEditor extends StatefulWidget {
  final List<CommunityOrganizerContact> contacts;
  final ValueChanged<List<CommunityOrganizerContact>> onChanged;

  const CommunityOrganizerContactsEditor({
    super.key,
    required this.contacts,
    required this.onChanged,
  });

  @override
  State<CommunityOrganizerContactsEditor> createState() =>
      _CommunityOrganizerContactsEditorState();
}

class _CommunityOrganizerContactsEditorState
    extends State<CommunityOrganizerContactsEditor> {
  int _nextId = 0;
  final List<int> _rowIds = [];

  @override
  void initState() {
    super.initState();
    _syncRowIds();
  }

  @override
  void didUpdateWidget(covariant CommunityOrganizerContactsEditor oldWidget) {
    super.didUpdateWidget(oldWidget);
    _syncRowIds();
  }

  void _syncRowIds() {
    while (_rowIds.length < widget.contacts.length) {
      _rowIds.add(_nextId++);
    }
    if (_rowIds.length > widget.contacts.length) {
      _rowIds.removeRange(widget.contacts.length, _rowIds.length);
    }
  }

  void _addContact() {
    _rowIds.add(_nextId++);
    widget.onChanged([
      ...widget.contacts,
      const CommunityOrganizerContact(name: '', type: 'phone', value: ''),
    ]);
  }

  void _removeContact(int index) {
    if (index < _rowIds.length) {
      _rowIds.removeAt(index);
    }
    final next = [...widget.contacts]..removeAt(index);
    widget.onChanged(next);
  }

  void _updateContact(int index, {String? name, String? type, String? value}) {
    final next = <CommunityOrganizerContact>[];
    for (int i = 0; i < widget.contacts.length; i++) {
      if (i == index) {
        next.add(
          CommunityOrganizerContact(
            name: name ?? widget.contacts[i].name,
            type: type ?? widget.contacts[i].type,
            value: value ?? widget.contacts[i].value,
          ),
        );
      } else {
        next.add(widget.contacts[i]);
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
              Icon(
                Icons.contact_phone_outlined,
                size: 18,
                color: theme.colorScheme.primary,
              ),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  'Kontak Penyelenggara (Opsional)',
                  style: theme.textTheme.titleSmall?.copyWith(
                    fontWeight: FontWeight.w600,
                  ),
                ),
              ),
              OutlinedButton.icon(
                key: const Key('community-add-contact-btn'),
                onPressed: _addContact,
                icon: const Icon(Icons.add, size: 16),
                label: const Text('Tambah Kontak'),
                style: OutlinedButton.styleFrom(
                  visualDensity: VisualDensity.compact,
                ),
              ),
            ],
          ),
          const SizedBox(height: 8),
          if (widget.contacts.isEmpty)
            Text(
              'Belum ada kontak penyelenggara. Tambahkan nomor telepon atau email panitia yang dapat dihubungi warga.',
              style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            )
          else
            Column(
              children: [
                for (int i = 0; i < widget.contacts.length; i++) ...[
                  _ContactRowCard(
                    key: ValueKey('community-contact-row-${_rowIds[i]}'),
                    index: i,
                    contact: widget.contacts[i],
                    onNameChanged: (v) => _updateContact(i, name: v),
                    onTypeChanged: (v) => _updateContact(i, type: v),
                    onValueChanged: (v) => _updateContact(i, value: v),
                    onRemove: () => _removeContact(i),
                  ),
                  if (i < widget.contacts.length - 1)
                    const SizedBox(height: 10),
                ],
              ],
            ),
        ],
      ),
    );
  }
}

class _ContactRowCard extends StatelessWidget {
  final int index;
  final CommunityOrganizerContact contact;
  final ValueChanged<String> onNameChanged;
  final ValueChanged<String> onTypeChanged;
  final ValueChanged<String> onValueChanged;
  final VoidCallback onRemove;

  const _ContactRowCard({
    super.key,
    required this.index,
    required this.contact,
    required this.onNameChanged,
    required this.onTypeChanged,
    required this.onValueChanged,
    required this.onRemove,
  });

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final isEmail = contact.type == 'email';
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
                'Kontak #${index + 1}',
                style: theme.textTheme.labelMedium?.copyWith(
                  fontWeight: FontWeight.w600,
                ),
              ),
              IconButton(
                onPressed: onRemove,
                tooltip: 'Hapus Kontak ${index + 1}',
                icon: const Icon(
                  Icons.delete_outline,
                  size: 18,
                  color: AppColors.danger,
                ),
                visualDensity: VisualDensity.compact,
                constraints: const BoxConstraints(),
                padding: EdgeInsets.zero,
              ),
            ],
          ),
          const SizedBox(height: 8),
          TextFormField(
            key: Key('community-contact-name-$index'),
            initialValue: contact.name,
            onChanged: onNameChanged,
            decoration: InputDecoration(
              labelText: 'Nama Kontak',
              hintText: 'Contoh: Ketua Panitia',
              isDense: true,
              border: OutlineInputBorder(
                borderRadius: BorderRadius.circular(AppRadius.sm),
              ),
            ),
          ),
          const SizedBox(height: 8),
          DropdownButtonFormField<String>(
            key: Key('community-contact-type-$index'),
            initialValue: isEmail ? 'email' : 'phone',
            decoration: InputDecoration(
              labelText: 'Jenis Kontak',
              isDense: true,
              border: OutlineInputBorder(
                borderRadius: BorderRadius.circular(AppRadius.sm),
              ),
            ),
            items: const [
              DropdownMenuItem(value: 'phone', child: Text('Nomor Telepon')),
              DropdownMenuItem(value: 'email', child: Text('Email')),
            ],
            onChanged: (val) {
              if (val != null) onTypeChanged(val);
            },
          ),
          const SizedBox(height: 8),
          TextFormField(
            key: Key('community-contact-value-$index'),
            initialValue: contact.value,
            onChanged: onValueChanged,
            keyboardType: isEmail
                ? TextInputType.emailAddress
                : TextInputType.phone,
            decoration: InputDecoration(
              labelText: isEmail ? 'Alamat Email' : 'Nomor Telepon',
              hintText: isEmail
                  ? 'Contoh: panitia@email.com'
                  : 'Contoh: 081234567890 atau +62812...',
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

/// Read-only interactive display of Organizer Contacts, GPS Map Preview,
/// and Additional Links for Detail screens.
/// Renders nothing when no contacts, GPS coordinates, or valid links exist.
class CommunityLocationAndLinksDisplay extends StatelessWidget {
  final double? latitude;
  final double? longitude;
  final String? address;
  final List<CommunityAdditionalLink> links;
  final List<CommunityOrganizerContact> contacts;
  final Future<bool> Function(String url)? onOpenUrl;
  final Future<bool> Function(Uri uri)? onOpenUri;
  final Future<void> Function(String text)? onCopyText;
  final TileProvider? tileProvider;

  const CommunityLocationAndLinksDisplay({
    super.key,
    this.latitude,
    this.longitude,
    this.address,
    this.links = const [],
    this.contacts = const [],
    this.onOpenUrl,
    this.onOpenUri,
    this.onCopyText,
    this.tileProvider,
  });

  Future<void> _copy(BuildContext context, String text) async {
    if (onCopyText != null) {
      await onCopyText!(text);
    } else {
      await Clipboard.setData(ClipboardData(text: text));
    }
    if (!context.mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(
      const SnackBar(
        content: Text('Berhasil disalin'),
        duration: Duration(seconds: 2),
      ),
    );
  }

  Future<void> _open(Uri uri) async {
    if (onOpenUri != null) {
      await onOpenUri!(uri);
      return;
    }
    if (onOpenUrl != null && (uri.scheme == 'http' || uri.scheme == 'https')) {
      await onOpenUrl!(uri.toString());
      return;
    }
    await openCommunityUri(uri);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final hasGps = isValidCommunityCoordinate(latitude, longitude);
    final validLinks = links
        .where((l) => l.title.trim().isNotEmpty && isSafeCommunityHttpUrl(l.url))
        .toList(growable: false);
    final validContacts = contacts
        .where(
          (c) =>
              c.name.trim().isNotEmpty &&
              ((c.type == 'phone' && isValidOrganizerPhone(c.value)) ||
                  (c.type == 'email' && isValidOrganizerEmail(c.value))),
        )
        .toList(growable: false);

    if (!hasGps && validLinks.isEmpty && validContacts.isEmpty) {
      return const SizedBox.shrink();
    }

    final mapsUri =
        hasGps ? buildGoogleMapsCoordinateUri(latitude!, longitude!) : null;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // 2. Kontak Penyelenggara (borderless, blended with detail info)
        if (validContacts.isNotEmpty) ...[
          Column(
            key: const Key('community-detail-contacts-section'),
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  const Icon(
                    Icons.contact_phone_outlined,
                    size: 18,
                    color: CommunityIconColors.contact,
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      'Kontak Penyelenggara',
                      style: theme.textTheme.titleSmall?.copyWith(
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 6),
              Padding(
                padding: const EdgeInsets.only(left: 26),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    for (int i = 0; i < validContacts.length; i++) ...[
                      Builder(
                        builder: (context) {
                          final c = validContacts[i];
                          final isEmail = c.type == 'email';
                          final uri = isEmail
                              ? buildMailtoUri(c.value)
                              : buildTelUri(c.value);
                          return Padding(
                            padding: const EdgeInsets.symmetric(vertical: 4),
                            child: Row(
                              children: [
                                Expanded(
                                  child: InkWell(
                                    key: Key('community-contact-open-$i'),
                                    onTap: () => _open(uri),
                                    borderRadius: BorderRadius.circular(6),
                                    child: Padding(
                                      padding: const EdgeInsets.symmetric(
                                        vertical: 2,
                                      ),
                                      child: Column(
                                        crossAxisAlignment:
                                            CrossAxisAlignment.start,
                                        children: [
                                          Text(
                                            c.name,
                                            style: theme.textTheme.labelMedium
                                                ?.copyWith(
                                              fontWeight: FontWeight.w600,
                                            ),
                                          ),
                                          const SizedBox(height: 2),
                                          Row(
                                            children: [
                                              Icon(
                                                isEmail
                                                    ? Icons.email_outlined
                                                    : Icons.phone_outlined,
                                                size: 15,
                                                color:
                                                    CommunityIconColors.contact,
                                              ),
                                              const SizedBox(width: 6),
                                              Expanded(
                                                child: Text(
                                                  c.value,
                                                  style: theme
                                                      .textTheme.bodyMedium
                                                      ?.copyWith(
                                                    color: theme
                                                        .colorScheme.primary,
                                                    fontWeight: FontWeight.w600,
                                                  ),
                                                ),
                                              ),
                                            ],
                                          ),
                                        ],
                                      ),
                                    ),
                                  ),
                                ),
                                IconButton(
                                  key: Key('community-contact-copy-$i'),
                                  tooltip:
                                      'Salin ${isEmail ? 'email' : 'nomor'} ${c.name}',
                                  onPressed: () => _copy(context, c.value),
                                  icon:
                                      const Icon(Icons.copy_outlined, size: 18),
                                  visualDensity: VisualDensity.compact,
                                ),
                              ],
                            ),
                          );
                        },
                      ),
                    ],
                  ],
                ),
              ),
            ],
          ),
          if (validLinks.isNotEmpty || hasGps)
            const SizedBox(height: AppSpacing.md),
        ],

        // 3. Link (borderless, renamed from Link Tambahan -> Link)
        if (validLinks.isNotEmpty) ...[
          Column(
            key: const Key('community-detail-links-section'),
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  const Icon(
                    Icons.link,
                    size: 18,
                    color: CommunityIconColors.link,
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      'Link',
                      style: theme.textTheme.titleSmall?.copyWith(
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 6),
              Padding(
                padding: const EdgeInsets.only(left: 26),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    for (int i = 0; i < validLinks.length; i++) ...[
                      Padding(
                        padding: const EdgeInsets.symmetric(vertical: 4),
                        child: Row(
                          children: [
                            Expanded(
                              child: InkWell(
                                key: Key('community-link-open-$i'),
                                onTap: () {
                                  final uri = Uri.tryParse(validLinks[i].url);
                                  if (uri != null) _open(uri);
                                },
                                borderRadius: BorderRadius.circular(6),
                                child: Padding(
                                  padding:
                                      const EdgeInsets.symmetric(vertical: 4),
                                  child: Row(
                                    children: [
                                      const Icon(
                                        Icons.open_in_new,
                                        size: 16,
                                        color: CommunityIconColors.link,
                                      ),
                                      const SizedBox(width: 8),
                                      Expanded(
                                        child: Text(
                                          validLinks[i].title,
                                          style: theme.textTheme.bodyMedium
                                              ?.copyWith(
                                            color: theme.colorScheme.primary,
                                            fontWeight: FontWeight.w600,
                                          ),
                                        ),
                                      ),
                                    ],
                                  ),
                                ),
                              ),
                            ),
                            IconButton(
                              key: Key('community-link-copy-$i'),
                              tooltip: 'Salin URL ${validLinks[i].title}',
                              onPressed: () =>
                                  _copy(context, validLinks[i].url),
                              icon: const Icon(Icons.copy_outlined, size: 18),
                              visualDensity: VisualDensity.compact,
                            ),
                          ],
                        ),
                      ),
                    ],
                  ],
                ),
              ),
            ],
          ),
          if (hasGps) const SizedBox(height: AppSpacing.md),
        ],

        // 4. Lokasi & Peta (always at the very bottom)
        if (hasGps) ...[
          Container(
            key: const Key('community-detail-location-section'),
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
                    const Icon(
                      Icons.location_on_outlined,
                      size: 18,
                      color: CommunityIconColors.location,
                    ),
                    const SizedBox(width: 6),
                    Expanded(
                      child: Text(
                        'Lokasi & Peta',
                        style: theme.textTheme.titleSmall?.copyWith(
                          fontWeight: FontWeight.w600,
                        ),
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 8),
                CommunityVisualMapPicker(
                  latitude: latitude,
                  longitude: longitude,
                  onSelectPoint: (_, _) {},
                  height: 190,
                  readOnly: true,
                  tileProvider: tileProvider,
                ),
                if (address != null && address!.trim().isNotEmpty) ...[
                  const SizedBox(height: 8),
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
                Wrap(
                  spacing: 8,
                  runSpacing: 8,
                  children: [
                    OutlinedButton.icon(
                      key: const Key('community-maps-open-btn'),
                      onPressed: () => _open(mapsUri!),
                      icon: const GoogleMapsPinIcon(size: 16),
                      label: const Text('Buka di Google Maps'),
                      style: OutlinedButton.styleFrom(
                        visualDensity: VisualDensity.compact,
                      ),
                    ),
                    OutlinedButton.icon(
                      key: const Key('community-maps-copy-btn'),
                      onPressed: () => _copy(context, mapsUri!.toString()),
                      icon: const Icon(Icons.copy_outlined, size: 16),
                      label: const Text('Salin Link Maps'),
                      style: OutlinedButton.styleFrom(
                        visualDensity: VisualDensity.compact,
                      ),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ],
      ],
    );
  }
}
