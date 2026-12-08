import 'package:flutter/material.dart';

import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/theme/app_radius.dart';
import 'package:social_finance/core/theme/app_spacing.dart';
import 'package:social_finance/core/utils/url_launcher_utils.dart';
import 'package:social_finance/features/dashboard/data/models/community_models.dart';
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

/// Optional GPS coordinate picker reusing [GpsLocationService] (Absensi GPS).
/// Strictly no radius, range, or geofence checks; never auto-fetches on init.
class CommunityGpsLocationPicker extends StatefulWidget {
  final double? latitude;
  final double? longitude;
  final String? address;
  final void Function(double? lat, double? lng, String? address) onChanged;
  final GpsLocationService? gpsService;
  final Future<bool> Function(String url)? onOpenUrl;

  const CommunityGpsLocationPicker({
    super.key,
    required this.latitude,
    required this.longitude,
    required this.address,
    required this.onChanged,
    this.gpsService,
    this.onOpenUrl,
  });

  @override
  State<CommunityGpsLocationPicker> createState() =>
      _CommunityGpsLocationPickerState();
}

class _CommunityGpsLocationPickerState
    extends State<CommunityGpsLocationPicker> {
  late final GpsLocationService _gpsService;
  late final TextEditingController _addressCtrl;
  bool _isLoading = false;
  String? _statusMessage;
  String? _errorMessage;
  GpsFailureKind? _failureKind;

  @override
  void initState() {
    super.initState();
    _gpsService = widget.gpsService ?? GeolocatorGpsLocationService();
    _addressCtrl = TextEditingController(text: widget.address ?? '');
  }

  @override
  void didUpdateWidget(covariant CommunityGpsLocationPicker oldWidget) {
    super.didUpdateWidget(oldWidget);
    final nextAddr = widget.address ?? '';
    if (nextAddr != _addressCtrl.text) {
      _addressCtrl.text = nextAddr;
    }
  }

  @override
  void dispose() {
    _addressCtrl.dispose();
    super.dispose();
  }

  bool get _hasCoordinates =>
      isValidCommunityCoordinate(widget.latitude, widget.longitude);

  Future<void> _captureLocation() async {
    setState(() {
      _isLoading = true;
      _errorMessage = null;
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

  void _clearLocation() {
    _addressCtrl.clear();
    setState(() {
      _errorMessage = null;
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
          if (_hasCoordinates) ...[
            const SizedBox(height: 10),
            Container(
              padding: const EdgeInsets.all(10),
              decoration: BoxDecoration(
                color: theme.colorScheme.surface,
                borderRadius: BorderRadius.circular(AppRadius.sm),
                border: Border.all(
                  color: theme.dividerColor.withValues(alpha: 0.4),
                ),
              ),
              child: Row(
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text('Latitude', style: theme.textTheme.labelSmall),
                        Text(
                          widget.latitude!.toStringAsFixed(6),
                          style: theme.textTheme.bodyMedium?.copyWith(
                            fontWeight: FontWeight.w600,
                          ),
                        ),
                      ],
                    ),
                  ),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text('Longitude', style: theme.textTheme.labelSmall),
                        Text(
                          widget.longitude!.toStringAsFixed(6),
                          style: theme.textTheme.bodyMedium?.copyWith(
                            fontWeight: FontWeight.w600,
                          ),
                        ),
                      ],
                    ),
                  ),
                ],
              ),
            ),
            const SizedBox(height: 8),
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
                label: const Text('Buka di Google Maps'),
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
