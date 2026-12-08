import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:image_picker/image_picker.dart';

import 'package:social_finance/core/navigators/form_navigation_guard.dart';
import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/theme/app_radius.dart';
import 'package:social_finance/core/theme/app_spacing.dart';
import 'package:social_finance/core/widgets/app_card.dart';
import 'package:social_finance/core/widgets/menu_app_bar_title.dart';
import 'package:social_finance/features/dashboard/data/community_repository.dart';
import 'package:social_finance/features/dashboard/data/models/community_models.dart';
import 'package:social_finance/features/dashboard/presentation/widgets/banner_style_editor.dart';
import 'package:social_finance/features/dashboard/presentation/widgets/community_form_extras.dart';
import 'package:social_finance/features/security/data/gps_location_service.dart';

const _allowedDeepLinkPrefixes = [
  '/keuangan',
  '/iuran',
  '/kas',
  '/kegiatan',
  '/warga',
  '/notifikasi',
  '/pengumuman',
  '/profil',
];

class AnnouncementFormScreen extends ConsumerStatefulWidget {
  final String? announcementId;
  final CommunityAnnouncement? initialAnnouncement;
  final GpsLocationService? gpsService;

  const AnnouncementFormScreen({
    super.key,
    this.announcementId,
    this.initialAnnouncement,
    this.gpsService,
  });

  @override
  ConsumerState<AnnouncementFormScreen> createState() =>
      _AnnouncementFormScreenState();
}

class _AnnouncementFormScreenState
    extends ConsumerState<AnnouncementFormScreen> {
  final _titleCtrl = TextEditingController();
  final _bodyCtrl = TextEditingController();
  final _deepLinkCtrl = TextEditingController();
  final _priorityCtrl = TextEditingController(text: '10');
  final _displayOrderCtrl = TextEditingController(text: '0');

  List<BannerTemplate> _templates = [];
  String? _selectedTemplateId;
  String? _imageUrl;
  BannerStyleConfig? _styleConfig;
  DateTime? _scheduledStart;
  DateTime? _scheduledEnd;
  DateTime? _publishStartsAt;
  DateTime? _publishEndsAt;
  double? _locationLatitude;
  double? _locationLongitude;
  String? _locationAddress;
  List<CommunityAdditionalLink> _additionalLinks = const [];
  List<CommunityOrganizerContact> _organizerContacts = const [];
  bool _publishNow = true;

  bool _isLoading = false;
  bool _isSaving = false;
  bool _isUploadingImage = false;
  String? _error;

  // Snapshot & guard registration
  late final FormSnapshot _snapshot;
  FormGuardRegistration? _guardReg;

  bool get _isEditing =>
      widget.announcementId != null && widget.announcementId!.isNotEmpty;

  String get _routePath => _isEditing
      ? '/home/pengumuman/${widget.announcementId}/edit'
      : '/home/pengumuman/create';

  Map<String, Object?> _currentValues() => {
    'title': _titleCtrl.text,
    'body': _bodyCtrl.text,
    'deepLink': _deepLinkCtrl.text,
    'locationLatitude': _locationLatitude,
    'locationLongitude': _locationLongitude,
    'locationAddress': _locationAddress,
    'additionalLinks': _additionalLinks.map((l) => l.toJson()).toList(),
    'organizerContacts': _organizerContacts.map((c) => c.toJson()).toList(),
    'priority': _priorityCtrl.text,
    'displayOrder': _displayOrderCtrl.text,
    'scheduledStart': _scheduledStart,
    'scheduledEnd': _scheduledEnd,
    'publishStartsAt': _publishStartsAt,
    'publishEndsAt': _publishEndsAt,
    'imageUrl': _imageUrl,
    'selectedTemplateId': _selectedTemplateId,
    'styleConfig': _styleConfig?.toJson(),
    'publishNow': _publishNow,
  };

  bool get _isDirty => !_isLoading && _snapshot.isDirty(_currentValues());

  void _initSnapshot() {
    _snapshot.reset(_currentValues());
  }

  @override
  void initState() {
    super.initState();
    _snapshot = FormSnapshot(_currentValues());
    _guardReg = FormNavigationGuard.register(
      _routePath,
      isDirty: () => _isDirty,
      isSaving: () => _isSaving || _isUploadingImage,
    );
    if (widget.initialAnnouncement != null) {
      final existing = widget.initialAnnouncement!;
      _titleCtrl.text = existing.title;
      _bodyCtrl.text = existing.body;
      _deepLinkCtrl.text = existing.deepLink ?? '';
      _locationLatitude = existing.locationLatitude;
      _locationLongitude = existing.locationLongitude;
      _locationAddress = existing.locationAddress;
      _additionalLinks = List<CommunityAdditionalLink>.from(
        existing.additionalLinks,
      );
      _organizerContacts = List<CommunityOrganizerContact>.from(
        existing.organizerContacts,
      );
      _priorityCtrl.text = existing.priority.toString();
      _displayOrderCtrl.text = existing.displayOrder.toString();
      _scheduledStart = existing.scheduledStart?.toLocal();
      _scheduledEnd = existing.scheduledEnd?.toLocal();
      _publishStartsAt = existing.publishStartsAt?.toLocal();
      _publishEndsAt = existing.publishEndsAt?.toLocal();
      _imageUrl = existing.imageUrl;
      _selectedTemplateId = existing.templateId;
      _styleConfig = existing.styleConfig;
      _publishNow = false;
      _initSnapshot();
      return;
    }
    if (Platform.environment.containsKey('FLUTTER_TEST')) {
      _initSnapshot();
      return;
    }
    _bootstrap();
  }

  Future<void> _bootstrap() async {
    setState(() => _isLoading = true);
    final repo = ref.read(communityRepositoryProvider);
    try {
      final templates = await repo.listBannerTemplates();
      if (!mounted) return;

      CommunityAnnouncement? existing;
      if (_isEditing) {
        existing = await repo.getAnnouncement(widget.announcementId!);
      }
      if (!mounted) return;

      setState(() {
        _templates = templates;
        if (existing != null) {
          _titleCtrl.text = existing.title;
          _bodyCtrl.text = existing.body;
          _deepLinkCtrl.text = existing.deepLink ?? '';
          _locationLatitude = existing.locationLatitude;
          _locationLongitude = existing.locationLongitude;
          _locationAddress = existing.locationAddress;
          _additionalLinks = List<CommunityAdditionalLink>.from(
            existing.additionalLinks,
          );
          _organizerContacts = List<CommunityOrganizerContact>.from(
            existing.organizerContacts,
          );
          _priorityCtrl.text = existing.priority.toString();
          _displayOrderCtrl.text = existing.displayOrder.toString();
          _scheduledStart = existing.scheduledStart?.toLocal();
          _scheduledEnd = existing.scheduledEnd?.toLocal();
          _publishStartsAt = existing.publishStartsAt?.toLocal();
          _publishEndsAt = existing.publishEndsAt?.toLocal();
          _imageUrl = existing.imageUrl;
          _selectedTemplateId = existing.templateId;
          _styleConfig = existing.styleConfig ??
              (existing.imageUrl != null && existing.imageUrl!.isNotEmpty
                  ? BannerStyleConfig(
                      backgroundType: 'image',
                      image: ImageConfig(url: existing.imageUrl, zoom: 1.0),
                      showDetail: true,
                    )
                  : BannerStyleConfig(
                      backgroundType: 'color',
                      backgroundColor: '#A970FF',
                      gradient: computeNeonGradientConfig('#A970FF'),
                      showDetail: true,
                    ));
          _publishNow = false;
        } else {
          _styleConfig = BannerStyleConfig(
            backgroundType: 'color',
            backgroundColor: '#A970FF',
            gradient: computeNeonGradientConfig('#A970FF'),
            showDetail: true,
          );
        }
        _initSnapshot();
        _isLoading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _isLoading = false;
      });
    }
  }

  Future<void> _handlePop() async {
    await FormNavigationGuard.requestFormCancel(
      context,
      routePath: _routePath,
      isDirtyOverride: () => _isDirty,
      isSavingOverride: () => _isSaving || _isUploadingImage,
      fallbackRoute: '/home/pengumuman',
      result: false,
    );
  }

  @override
  void dispose() {
    FormNavigationGuard.unregister(_routePath, registration: _guardReg);
    _titleCtrl.dispose();
    _bodyCtrl.dispose();
    _deepLinkCtrl.dispose();
    _priorityCtrl.dispose();
    _displayOrderCtrl.dispose();
    super.dispose();
  }

  Future<DateTime?> _pickDateTime(DateTime? initial) async {
    final now = DateTime.now();
    final base = initial ?? now.add(const Duration(days: 1));
    final date = await showDatePicker(
      context: context,
      initialDate: base,
      firstDate: DateTime(now.year - 1),
      lastDate: DateTime(now.year + 5),
    );
    if (date == null || !mounted) return null;
    final time = await showTimePicker(
      context: context,
      initialTime: TimeOfDay(hour: base.hour, minute: base.minute),
    );
    if (time == null) return null;
    return DateTime(date.year, date.month, date.day, time.hour, time.minute);
  }

  Future<void> _pickImage() async {
    final picker = ImagePicker();
    final picked = await picker.pickImage(
      source: ImageSource.gallery,
      imageQuality: 85,
      maxWidth: 1600,
    );
    if (picked == null || !mounted) return;

    final file = File(picked.path);
    final size = await file.length();
    if (size > 5 * 1024 * 1024) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(content: Text('Ukuran gambar maksimal 5 MB')),
        );
      }
      return;
    }

    setState(() {
      _isUploadingImage = true;
      _error = null;
    });
    try {
      final repo = ref.read(communityRepositoryProvider);
      final res = await repo.uploadCommunityImage(
        file,
        'announcement',
      );
      final url = res['image_url'];
      if (url is String && url.isNotEmpty) {
        setState(() => _imageUrl = url);
      } else {
        setState(() => _error = 'Gagal mengunggah gambar');
      }
    } catch (_) {
      setState(() => _error = 'Gagal mengunggah gambar');
    } finally {
      if (mounted) setState(() => _isUploadingImage = false);
    }
  }

  void _applyTemplate(BannerTemplate? tmpl) {
    if (tmpl == null) return;
    setState(() {
      _selectedTemplateId = tmpl.id;
      if (_titleCtrl.text.trim().isEmpty) {
        _titleCtrl.text = tmpl.titleTemplate;
      }
      if (_bodyCtrl.text.trim().isEmpty) {
        _bodyCtrl.text = tmpl.bodyTemplate;
      }
      if (tmpl.imageUrl != null &&
          tmpl.imageUrl!.isNotEmpty &&
          (_imageUrl == null || _imageUrl!.isEmpty)) {
        _imageUrl = tmpl.imageUrl;
      }
      if (_priorityCtrl.text.trim().isEmpty ||
          _priorityCtrl.text.trim() == '10') {
        _priorityCtrl.text = tmpl.defaultPriority.toString();
      }
    });
  }

  Future<void> _submit() async {
    final title = _titleCtrl.text.trim();
    final body = _bodyCtrl.text.trim();
    final deepLink = _deepLinkCtrl.text.trim();
    final priority = int.tryParse(_priorityCtrl.text.trim()) ?? 1;
    final displayOrder = int.tryParse(_displayOrderCtrl.text.trim()) ?? 0;

    if (title.isEmpty || body.isEmpty) {
      setState(() => _error = 'Judul dan isi pengumuman wajib diisi');
      return;
    }
    if (_scheduledStart != null &&
        _scheduledEnd != null &&
        !_scheduledEnd!.isAfter(_scheduledStart!)) {
      setState(() => _error = 'Jadwal berakhir harus setelah jadwal mulai');
      return;
    }
    if (_publishStartsAt != null &&
        _publishEndsAt != null &&
        !_publishEndsAt!.isAfter(_publishStartsAt!)) {
      setState(
        () => _error = 'Selesai Publikasi harus setelah Mulai Publikasi',
      );
      return;
    }
    if (deepLink.isNotEmpty) {
      final ok = _allowedDeepLinkPrefixes.any(
        (p) => deepLink == p || deepLink.startsWith('$p/'),
      );
      if (!ok) {
        setState(
          () => _error =
              'Tautan harus internal (contoh: /keuangan, /kegiatan, /pengumuman)',
        );
        return;
      }
    }

    final linkCheck = validateCommunityAdditionalLinks(_additionalLinks);
    if (linkCheck.error != null) {
      setState(() => _error = linkCheck.error);
      return;
    }
    final contactCheck = validateCommunityOrganizerContacts(_organizerContacts);
    if (contactCheck.error != null) {
      setState(() => _error = contactCheck.error);
      return;
    }

    setState(() {
      _isSaving = true;
      _error = null;
    });

    final effectiveImageUrl = _styleConfig?.backgroundType == 'image'
        ? _styleConfig?.image?.url ?? _imageUrl
        : null;

    final hasGps = isValidCommunityCoordinate(
      _locationLatitude,
      _locationLongitude,
    );
    final payload = <String, dynamic>{
      'title': title,
      'body': body,
      'image_url': effectiveImageUrl,
      'deep_link': deepLink.isEmpty ? null : deepLink,
      'location_latitude': hasGps ? _locationLatitude : null,
      'location_longitude': hasGps ? _locationLongitude : null,
      'location_address': hasGps &&
              _locationAddress != null &&
              _locationAddress!.trim().isNotEmpty
          ? _locationAddress!.trim()
          : null,
      'additional_links': linkCheck.links.map((l) => l.toJson()).toList(),
      'organizer_contacts': contactCheck.contacts
          .map((c) => c.toJson())
          .toList(),
      'template_id': _selectedTemplateId,
      'scheduled_start': _scheduledStart?.toUtc().toIso8601String(),
      'scheduled_end': _scheduledEnd?.toUtc().toIso8601String(),
      'publish_starts_at': _publishStartsAt?.toUtc().toIso8601String(),
      'publish_ends_at': _publishEndsAt?.toUtc().toIso8601String(),
      'priority': priority,
      'display_order': displayOrder,
      'style_config': _styleConfig?.toJson(),
    };

    try {
      final repo = ref.read(communityRepositoryProvider);
      if (_isEditing) {
        await repo.updateAnnouncement(widget.announcementId!, payload);
        if (!mounted) return;
        FormNavigationGuard.exitAfterSave(
          context,
          routePath: _routePath,
          fallbackRoute: '/home/pengumuman',
          result: true,
        );
      } else {
        payload['publish_now'] = _publishNow;
        await repo.createAnnouncement(payload);
        if (!mounted) return;
        FormNavigationGuard.exitAfterSave(
          context,
          routePath: _routePath,
          fallbackRoute: '/home/pengumuman',
          result: true,
        );
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = e.toString();
        _isSaving = false;
      });
    }
  }

  String _formatDateTime(DateTime? value) {
    if (value == null) return 'Tidak dijadwalkan';
    final d = value.toLocal();
    const months = [
      'Jan',
      'Feb',
      'Mar',
      'Apr',
      'Mei',
      'Jun',
      'Jul',
      'Agu',
      'Sep',
      'Okt',
      'Nov',
      'Des',
    ];
    final day = d.day.toString().padLeft(2, '0');
    final hour = d.hour.toString().padLeft(2, '0');
    final minute = d.minute.toString().padLeft(2, '0');
    return '$day ${months[d.month - 1]} ${d.year}, $hour:$minute';
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final textStyle = theme.textTheme.bodyMedium;

    InputDecoration decoration(String label, {String? hint}) => InputDecoration(
      labelText: label,
      hintText: hint,
      border: OutlineInputBorder(
        borderRadius: BorderRadius.circular(AppRadius.sm),
      ),
    );

    return PopScope(
      canPop: false,
      onPopInvokedWithResult: (didPop, result) async {
        if (didPop) return;
        await _handlePop();
      },
      child: Scaffold(
        appBar: AppBar(
          centerTitle: false,
          leading: IconButton(
            icon: const Icon(Icons.arrow_back),
            onPressed: _handlePop,
          ),
          title: MenuAppBarTitle(
            title: _isEditing ? 'Ubah Pengumuman' : 'Tambah Pengumuman',
          ),
        ),
      body: _isLoading
          ? const Center(child: CircularProgressIndicator.adaptive())
          : ListView(
              padding: const EdgeInsets.all(AppSpacing.base),
              children: [
                if (_error != null) ...[
                  Container(
                    padding: const EdgeInsets.all(12),
                    margin: const EdgeInsets.only(bottom: 12),
                    decoration: BoxDecoration(
                      color: Colors.red.withValues(alpha: 0.12),
                      border: Border.all(
                        color: Colors.red.withValues(alpha: 0.4),
                      ),
                      borderRadius: BorderRadius.circular(AppRadius.sm),
                    ),
                    child: Text(
                      _error!,
                      style: textStyle?.copyWith(color: AppColors.danger),
                    ),
                  ),
                ],

                // Template picker (create mode only)
                if (!_isEditing && _templates.isNotEmpty) ...[
                  Text(
                    'Template Banner (opsional)',
                    style: theme.textTheme.titleSmall,
                  ),
                  const SizedBox(height: 6),
                  DropdownButtonFormField<String?>(
                    value: _selectedTemplateId,
                    decoration: decoration('Pilih template'),
                    items: [
                      const DropdownMenuItem<String?>(
                        value: null,
                        child: Text('-- Kustom (tanpa template) --'),
                      ),
                      ..._templates.map(
                        (t) => DropdownMenuItem<String?>(
                          value: t.id,
                          child: Text('${t.name} (${t.category})'),
                        ),
                      ),
                    ],
                    onChanged: (value) {
                      BannerTemplate? tmpl;
                      if (value != null) {
                        for (final t in _templates) {
                          if (t.id == value) {
                            tmpl = t;
                            break;
                          }
                        }
                      }
                      _applyTemplate(tmpl);
                    },
                  ),
                  const SizedBox(height: AppSpacing.base),
                ],

                TextField(
                  controller: _titleCtrl,
                  decoration: decoration('Judul Pengumuman *'),
                  textInputAction: TextInputAction.next,
                ),
                const SizedBox(height: AppSpacing.base),
                ExpandableDescriptionField(
                  controller: _bodyCtrl,
                  label: 'Isi Pengumuman *',
                  hintText: 'Tuliskan pesan lengkap pengumuman untuk warga...',
                ),
                const SizedBox(height: AppSpacing.base),
                CommunityOrganizerContactsEditor(
                  contacts: _organizerContacts,
                  onChanged: (next) {
                    setState(() => _organizerContacts = next);
                  },
                ),
                const SizedBox(height: AppSpacing.base),
                CommunityGpsLocationPicker(
                  latitude: _locationLatitude,
                  longitude: _locationLongitude,
                  address: _locationAddress,
                  gpsService: widget.gpsService,
                  onChanged: (lat, lng, addr) {
                    setState(() {
                      _locationLatitude = lat;
                      _locationLongitude = lng;
                      _locationAddress = addr;
                    });
                  },
                ),
                const SizedBox(height: AppSpacing.base),
                CommunityAdditionalLinksEditor(
                  links: _additionalLinks,
                  onChanged: (next) {
                    setState(() => _additionalLinks = next);
                  },
                ),
                const SizedBox(height: AppSpacing.base),
                TextField(
                  controller: _deepLinkCtrl,
                  decoration: decoration(
                    'Tautan Internal (opsional)',
                    hint: 'Contoh: /keuangan, /kegiatan, /pengumuman',
                  ),
                ),
                const SizedBox(height: AppSpacing.base),
                Row(
                  children: [
                    Expanded(
                      child: TextField(
                        controller: _priorityCtrl,
                        decoration: decoration('Prioritas'),
                        keyboardType: TextInputType.number,
                      ),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: TextField(
                        controller: _displayOrderCtrl,
                        decoration: decoration('Urutan'),
                        keyboardType: TextInputType.number,
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: AppSpacing.base),
                Text(
                  'Jadwal Publikasi (Banner Beranda)',
                  style: theme.textTheme.titleSmall,
                ),
                const SizedBox(height: 2),
                Text(
                  'Atur kapan pengumuman mulai dan berhenti tampil di Banner Beranda.',
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                ),
                const SizedBox(height: 6),
                _scheduleTile(
                  label: 'Mulai Publikasi (Opsional)',
                  value: _publishStartsAt,
                  onPick: () async {
                    final picked = await _pickDateTime(
                      _publishStartsAt ?? DateTime.now(),
                    );
                    if (picked != null) {
                      setState(() => _publishStartsAt = picked);
                    }
                  },
                  onClear: () => setState(() => _publishStartsAt = null),
                ),
                const SizedBox(height: 8),
                _scheduleTile(
                  label: 'Selesai Publikasi (Opsional)',
                  value: _publishEndsAt,
                  onPick: () async {
                    final picked = await _pickDateTime(
                      _publishEndsAt ??
                          (_publishStartsAt ?? DateTime.now())
                              .add(const Duration(days: 7)),
                    );
                    if (picked != null) {
                      setState(() => _publishEndsAt = picked);
                    }
                  },
                  onClear: () => setState(() => _publishEndsAt = null),
                ),
                const SizedBox(height: AppSpacing.base),
                Text(
                  'Waktu Tayang (opsional)',
                  style: theme.textTheme.titleSmall,
                ),
                const SizedBox(height: 6),
                _scheduleTile(
                  label: 'Waktu Mulai (Opsional)',
                  value: _scheduledStart,
                  onPick: () async {
                    final picked = await _pickDateTime(_scheduledStart);
                    if (picked != null) {
                      setState(() => _scheduledStart = picked);
                    }
                  },
                  onClear: () => setState(() => _scheduledStart = null),
                ),
                const SizedBox(height: 8),
                _scheduleTile(
                  label: 'Waktu Selesai (Opsional)',
                  value: _scheduledEnd,
                  onPick: () async {
                    final picked = await _pickDateTime(_scheduledEnd);
                    if (picked != null) {
                      setState(() => _scheduledEnd = picked);
                    }
                  },
                  onClear: () => setState(() => _scheduledEnd = null),
                ),
                const SizedBox(height: 8),
                CommunityCopyScheduleButton(
                  startsAt: _scheduledStart,
                  endsAt: _scheduledEnd,
                ),
                const SizedBox(height: AppSpacing.base),

                Text(
                  'Desain & Background Banner',
                  style: theme.textTheme.titleSmall,
                ),
                const SizedBox(height: 8),
                BannerStyleEditor(
                  value: _styleConfig,
                  titlePreview: _titleCtrl.text.isEmpty
                      ? 'Judul Pengumuman'
                      : _titleCtrl.text,
                  bodyPreview: _bodyCtrl.text.isEmpty
                      ? 'Isi pengumuman...'
                      : _bodyCtrl.text,
                  category: 'announcement',
                  onChanged: (newConfig) {
                    setState(() {
                      _styleConfig = newConfig;
                      if (newConfig.backgroundType == 'image' &&
                          newConfig.image?.url != null) {
                        _imageUrl = newConfig.image!.url;
                      }
                    });
                  },
                ),
                const SizedBox(height: AppSpacing.base),

                if (!_isEditing)
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    title: const Text('Publikasikan langsung'),
                    subtitle: const Text('Tampil di banner Beranda'),
                    value: _publishNow,
                    onChanged: (value) => setState(() => _publishNow = value),
                  ),

                const SizedBox(height: AppSpacing.base),
                Row(
                  children: [
                    Expanded(
                      child: SizedBox(
                        height: 48,
                        child: ElevatedButton(
                          onPressed: _isSaving ? null : _handlePop,
                          style: ElevatedButton.styleFrom(
                            backgroundColor: AppColors.danger,
                            foregroundColor: Colors.white,
                            elevation: 0,
                            shape: RoundedRectangleBorder(
                              borderRadius: BorderRadius.circular(AppRadius.base),
                            ),
                          ),
                          child: const Text('Batal'),
                        ),
                      ),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: SizedBox(
                        height: 48,
                        child: ElevatedButton(
                          onPressed: (_isSaving || _isUploadingImage)
                              ? null
                              : _submit,
                          style: ElevatedButton.styleFrom(
                            backgroundColor: AppColors.success,
                            foregroundColor: Colors.white,
                            elevation: 0,
                            shape: RoundedRectangleBorder(
                              borderRadius: BorderRadius.circular(AppRadius.base),
                            ),
                          ),
                          child: Text(_isSaving ? 'Menyimpan...' : 'Simpan'),
                        ),
                      ),
                    ),
                  ],
                ),
              ],
            ),
      ),
    );
  }

  Widget _scheduleTile({
    required String label,
    required DateTime? value,
    required VoidCallback onPick,
    required VoidCallback onClear,
  }) {
    return InkWell(
      onTap: onPick,
      borderRadius: BorderRadius.circular(AppRadius.sm),
      child: AppCard(
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
          child: Row(
            children: [
              const Icon(Icons.schedule, size: 18),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      label,
                      style: const TextStyle(fontSize: 11, color: Colors.grey),
                    ),
                    Text(_formatDateTime(value)),
                  ],
                ),
              ),
              if (value != null)
                IconButton(
                  tooltip: 'Hapus jadwal',
                  icon: const Icon(Icons.close, size: 18),
                  onPressed: onClear,
                ),
            ],
          ),
        ),
      ),
    );
  }
}
