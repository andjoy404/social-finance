import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:image_picker/image_picker.dart';

import 'package:social_finance/core/navigators/form_navigation_guard.dart';
import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/theme/app_radius.dart';
import 'package:social_finance/core/theme/app_spacing.dart';
import 'package:social_finance/core/widgets/app_text_field.dart';
import 'package:social_finance/features/warga/data/profile_photo_api.dart';
import 'package:social_finance/features/warga/presentation/widgets/resident_photo_manage.dart';
import '../../data/api_warga_models.dart';
import '../../data/warga_repository.dart';
import '../../data/warga_providers.dart';

/// Screen for creating a new special resident (Petugas Keamanan/Kebersihan).
class SpecialResidentCreateScreen extends ConsumerStatefulWidget {
  final bool isSuperAdmin;

  /// Optional test hook overriding gallery image picking for the draft photo.
  @visibleForTesting
  final Future<XFile?> Function()? pickPhotoOverride;

  const SpecialResidentCreateScreen({
    super.key,
    required this.isSuperAdmin,
    this.pickPhotoOverride,
  });

  @override
  ConsumerState<SpecialResidentCreateScreen> createState() =>
      _SpecialResidentCreateScreenState();
}

class _SpecialResidentCreateScreenState
    extends ConsumerState<SpecialResidentCreateScreen> {
  final _formKey = GlobalKey<FormState>();
  final _fullNameCtrl = TextEditingController();
  final _nikCtrl = TextEditingController();
  final _phoneCtrl = TextEditingController();
  final _emailCtrl = TextEditingController();
  final _passwordCtrl = TextEditingController();

  String _jabatan = 'keamanan';
  bool _isActive = true;
  String? _selectedRtId;
  bool _saving = false;
  List<Map<String, dynamic>> _rtOptions = [];
  bool _rtLoading = false;
  String? _error;
  List<String> _validationErrors = [];

  // Draft profile photo state (uploaded only after special resident create succeeds)
  XFile? _pendingPhoto;
  String? _createdResidentId;
  String? _photoUploadError;
  bool _uploadingPhoto = false;

  static const String _routePath = '/home/warga/baru/petugas';
  late final FormSnapshot _snapshot;
  FormGuardRegistration? _guardReg;

  Map<String, Object?> _currentValues() => {
    'jabatan': _jabatan,
    'fullName': _fullNameCtrl.text,
    'nik': _nikCtrl.text,
    'phone': _phoneCtrl.text,
    'email': _emailCtrl.text,
    'password': _passwordCtrl.text,
    'isActive': _isActive,
    'selectedRtId': _selectedRtId,
    'pendingPhoto': _pendingPhoto?.path,
  };

  @override
  void initState() {
    super.initState();
    _snapshot = FormSnapshot(_currentValues());
    _guardReg = FormNavigationGuard.register(
      _routePath,
      isDirty: () => _snapshot.isDirty(_currentValues()),
      isSaving: () => _saving || _uploadingPhoto,
    );
    _nikCtrl.addListener(() {
      if (_nikCtrl.text.length > 16) {
        _nikCtrl.text = _nikCtrl.text.substring(0, 16);
        _nikCtrl.selection = TextSelection.collapsed(
          offset: _nikCtrl.text.length,
        );
      }
    });
  }

  @override
  void dispose() {
    FormNavigationGuard.unregister(_routePath, registration: _guardReg);
    _fullNameCtrl.dispose();
    _nikCtrl.dispose();
    _phoneCtrl.dispose();
    _emailCtrl.dispose();
    _passwordCtrl.dispose();
    super.dispose();
  }

  Future<void> _loadRts() async {
    if (!widget.isSuperAdmin) return;

    setState(() => _rtLoading = true);
    try {
      final repo = ref.read(wargaRepositoryProvider);
      // No client-side RT whitelist: the backend enforces active+scoped
      // access (super-admin fail-closed on SCOPED_RT_IDS). Show all RTs;
      // out-of-scope picks will be rejected server-side.
      final rts = await repo.fetchRts();
      if (mounted) {
        setState(() => _rtOptions = rts);
      }
    } catch (e) {
      // Silently fail
    } finally {
      if (mounted) setState(() => _rtLoading = false);
    }
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _loadRts();
  }

  bool _validate() {
    final errors = <String>[];

    if (_fullNameCtrl.text.trim().isEmpty) {
      errors.add('Nama harus diisi.');
    }
    if (_nikCtrl.text.trim().isEmpty) {
      errors.add('NIK harus diisi.');
    } else if (!RegExp(r'^[0-9]{16}$').hasMatch(_nikCtrl.text.trim())) {
      errors.add('NIK harus berupa 16 digit angka.');
    }
    if (_phoneCtrl.text.trim().isEmpty) {
      errors.add('Telepon harus diisi.');
    }
    if (_emailCtrl.text.trim().isEmpty) {
      errors.add('Email harus diisi.');
    } else if (!RegExp(
      r'^[^\s@]+@[^\s@]+\.[^\s@]+$',
    ).hasMatch(_emailCtrl.text.trim())) {
      errors.add('Format email tidak valid.');
    }
    if (widget.isSuperAdmin && _selectedRtId == null) {
      errors.add('RT Tujuan harus dipilih.');
    }

    final pwd = _passwordCtrl.text.trim();
    if (pwd.isEmpty) {
      errors.add('Kata sandi harus diisi.');
    } else if (pwd.length < 8) {
      errors.add('Kata sandi minimal 8 karakter.');
    }

    setState(() => _validationErrors = errors);
    return errors.isEmpty;
  }

  Future<void> _uploadPendingPhoto(String residentId) async {
    final photo = _pendingPhoto;
    if (photo == null) return;

    setState(() {
      _uploadingPhoto = true;
      _photoUploadError = null;
    });

    try {
      final fileName = photo.name.isNotEmpty
          ? photo.name
          : photo.path.split('/').last;
      await ref
          .read(profilePhotoApiProvider)
          .upload(residentId, photo.path, fileName);
      await ref.read(wargaListProvider.notifier).refresh();

      if (mounted) {
        setState(() {
          _uploadingPhoto = false;
          _photoUploadError = null;
        });
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(
            content: Text('Data petugas dan foto profil berhasil ditambahkan.'),
            backgroundColor: AppColors.success,
          ),
        );
        FormNavigationGuard.exitAfterSave(
          context,
          routePath: _routePath,
          fallbackRoute: '/home/warga',
        );
      }
    } catch (e) {
      await ref.read(wargaListProvider.notifier).refresh();
      if (mounted) {
        setState(() {
          _uploadingPhoto = false;
          _photoUploadError =
              'Data petugas sudah berhasil dibuat, tetapi foto profil gagal diunggah: '
              '${ResidentPhotoDraftPicker.mapUploadError(e)}';
        });
      }
    }
  }

  Future<void> _save() async {
    // If special resident was already created and only photo upload failed earlier,
    // NEVER re-create the resident — only retry photo upload (or finish if photo removed).
    if (_createdResidentId != null) {
      if (_pendingPhoto != null) {
        await _uploadPendingPhoto(_createdResidentId!);
        return;
      }
      await ref.read(wargaListProvider.notifier).refresh();
      if (mounted) {
        FormNavigationGuard.exitAfterSave(
          context,
          routePath: _routePath,
          fallbackRoute: '/home/warga',
        );
      }
      return;
    }

    if (!_validate()) return;

    setState(() {
      _saving = true;
      _error = null;
      _photoUploadError = null;
    });

    String? createdResidentId;
    try {
      final repo = ref.read(wargaRepositoryProvider);
      final request = CreateSpecialResidentRequest(
        jabatan: _jabatan,
        fullName: _fullNameCtrl.text.trim(),
        nik: _nikCtrl.text.trim(),
        phone: _phoneCtrl.text.trim(),
        email: _emailCtrl.text.trim(),
        password: _passwordCtrl.text.trim(),
        isActive: _isActive,
      );

      createdResidentId = await repo.createSpecialResident(
        request: request,
        rtId: widget.isSuperAdmin ? _selectedRtId : null,
      );
    } catch (e) {
      final error = ref.read(wargaRepositoryProvider).mapDioError(e);
      if (mounted) {
        setState(() {
          _saving = false;
          _error = error.message;
        });
      }
      return;
    }

    if (!mounted) return;

    // Step 2: if a draft photo was picked, upload it using the newly created resident ID.
    if (_pendingPhoto != null) {
      setState(() {
        _saving = false;
        _createdResidentId = createdResidentId;
      });
      await _uploadPendingPhoto(createdResidentId);
      return;
    }

    // No photo selected: refresh warga list and exit cleanly.
    try {
      await ref.read(wargaListProvider.notifier).refresh();
    } finally {
      if (mounted) setState(() => _saving = false);
    }

    if (mounted) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('Data petugas berhasil ditambahkan.'),
          backgroundColor: AppColors.success,
        ),
      );
      // Successful save — exit via official guard path without dialog.
      FormNavigationGuard.exitAfterSave(
        context,
        routePath: _routePath,
        fallbackRoute: '/home/warga',
      );
    }
  }

  /// Show confirmation dialog before canceling the form if dirty.
  /// Used by AppBar back, Android system back, and the Batal button.
  Future<void> _confirmCancel() async {
    await FormNavigationGuard.requestFormCancel(
      context,
      routePath: _routePath,
      fallbackRoute: '/home/warga',
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final isDark = theme.brightness == Brightness.dark;

    return PopScope(
      canPop: false,
      onPopInvokedWithResult: (didPop, result) async {
        if (didPop) return;
        await _confirmCancel();
      },
      child: Scaffold(
        appBar: AppBar(title: const Text('Tambah Petugas')),
        bottomNavigationBar: SafeArea(
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
            child: Row(
              children: [
                Expanded(child: _buildBatalButton()),
                const SizedBox(width: AppSpacing.md),
                Expanded(child: _buildSimpanButton()),
              ],
            ),
          ),
        ),
        body: Form(
          key: _formKey,
          child: ListView(
            padding: const EdgeInsets.all(AppSpacing.base),
            children: [
              // Foto Profil Petugas (hanya tampil untuk pengguna berhak resident.profile_photo.manage)
              Center(
                child: ResidentPhotoDraftPicker(
                  fullName: _fullNameCtrl.text.trim().isEmpty
                      ? 'Petugas Baru'
                      : _fullNameCtrl.text.trim(),
                  selectedPhoto: _pendingPhoto,
                  busy: _saving || _uploadingPhoto,
                  uploadError: _photoUploadError,
                  onRetryUpload: _createdResidentId != null
                      ? () => _uploadPendingPhoto(_createdResidentId!)
                      : null,
                  pickImageOverride: widget.pickPhotoOverride,
                  onChanged: (file) {
                    setState(() {
                      _pendingPhoto = file;
                      _photoUploadError = null;
                    });
                  },
                ),
              ),
              const SizedBox(height: AppSpacing.md),

              // Error message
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
              if (_error != null) const SizedBox(height: AppSpacing.md),

              // Validation errors
              if (_validationErrors.isNotEmpty)
                Container(
                  padding: const EdgeInsets.all(AppSpacing.md),
                  decoration: BoxDecoration(
                    color: AppColors.danger.withValues(
                      alpha: isDark ? 0.15 : 0.08,
                    ),
                    borderRadius: BorderRadius.circular(AppRadius.base),
                  ),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        'Data belum lengkap:',
                        style: theme.textTheme.bodyMedium?.copyWith(
                          fontWeight: FontWeight.w600,
                          color: AppColors.danger,
                        ),
                      ),
                      const SizedBox(height: AppSpacing.sm),
                      ..._validationErrors.map(
                        (e) => Padding(
                          padding: const EdgeInsets.only(bottom: 4),
                          child: Row(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              const Text('• ', style: TextStyle(fontSize: 16)),
                              Expanded(child: Text(e)),
                            ],
                          ),
                        ),
                      ),
                    ],
                  ),
                ),

              // Jenis Petugas
              Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    'Jenis Petugas',
                    style: theme.textTheme.titleMedium?.copyWith(
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                  const SizedBox(height: AppSpacing.sm),
                  DropdownButtonFormField<String>(
                    initialValue: _jabatan,
                    decoration: InputDecoration(
                      border: OutlineInputBorder(
                        borderRadius: BorderRadius.circular(AppRadius.base),
                      ),
                      contentPadding: const EdgeInsets.symmetric(
                        horizontal: AppSpacing.md,
                        vertical: AppSpacing.sm,
                      ),
                    ),
                    items: const [
                      DropdownMenuItem(
                        value: 'keamanan',
                        child: Text('Keamanan'),
                      ),
                      DropdownMenuItem(
                        value: 'kebersihan',
                        child: Text('Kebersihan'),
                      ),
                      DropdownMenuItem(
                        value: 'anggota_rw',
                        child: Text('Anggota RW'),
                      ),
                    ],
                    onChanged: widget.isSuperAdmin
                        ? (value) {
                            if (value != null) {
                              setState(() => _jabatan = value);
                            }
                          }
                        : (value) {
                            // For non-superadmin, show the hint but allow selection
                            // The actual authorization is enforced server-side
                            setState(() => _jabatan = value ?? _jabatan);
                          },
                  ),
                ],
              ),
              const SizedBox(height: AppSpacing.lg),

              // Nama
              AppTextField(
                controller: _fullNameCtrl,
                label: 'Nama',
                hintText: 'Nama lengkap',
              ),
              const SizedBox(height: AppSpacing.lg),

              // NIK
              AppTextField(
                controller: _nikCtrl,
                label: 'NIK',
                hintText: '16 digit',
                keyboardType: TextInputType.number,
                inputFormatters: [
                  FilteringTextInputFormatter.digitsOnly,
                  LengthLimitingTextInputFormatter(16),
                ],
              ),
              const SizedBox(height: AppSpacing.lg),

              // Telepon
              AppTextField(
                controller: _phoneCtrl,
                label: 'Telepon',
                hintText: '08123456789',
                keyboardType: TextInputType.phone,
              ),
              const SizedBox(height: AppSpacing.lg),

              // Email
              AppTextField(
                controller: _emailCtrl,
                label: 'Email',
                hintText: 'nama@email.com',
                keyboardType: TextInputType.emailAddress,
              ),
              const SizedBox(height: AppSpacing.lg),

              // Kata Sandi
              AppTextField(
                controller: _passwordCtrl,
                label: 'Kata Sandi',
                hintText: 'Minimal 8 karakter',
                obscureText: true,
              ),
              const SizedBox(height: AppSpacing.lg),

              // Status
              Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    'Status',
                    style: theme.textTheme.titleMedium?.copyWith(
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                  const SizedBox(height: AppSpacing.sm),
                  SegmentedButton<bool>(
                    segments: [
                      ButtonSegment(
                        value: true,
                        label: const Text('Aktif'),
                        icon: const Icon(Icons.check_circle, size: 18),
                      ),
                      ButtonSegment(
                        value: false,
                        label: const Text('Tidak Aktif'),
                        icon: const Icon(Icons.cancel, size: 18),
                      ),
                    ],
                    selected: {_isActive},
                    onSelectionChanged: (selected) {
                      setState(() => _isActive = selected.first);
                    },
                    style: SegmentedButton.styleFrom(
                      backgroundColor: isDark
                          ? AppColors.darkSurface
                          : AppColors.lightSurface,
                      foregroundColor: isDark
                          ? AppColors.darkText
                          : AppColors.lightText,
                      selectedForegroundColor: AppColors.accent,
                      selectedBackgroundColor: AppColors.accentSoftColor(
                        context,
                      ),
                    ),
                  ),
                ],
              ),

              // RT selector for superadmin
              if (widget.isSuperAdmin) ...[
                const SizedBox(height: AppSpacing.lg),
                Text(
                  'RT Tujuan',
                  style: theme.textTheme.titleMedium?.copyWith(
                    fontWeight: FontWeight.w600,
                  ),
                ),
                const SizedBox(height: AppSpacing.sm),
                if (_rtLoading)
                  const Center(child: CircularProgressIndicator())
                else if (_rtOptions.isEmpty)
                  Text(
                    'Tidak ada RT yang tersedia.',
                    style: theme.textTheme.bodyMedium?.copyWith(
                      color: theme.colorScheme.onSurfaceVariant,
                    ),
                  )
                else
                  DropdownButtonFormField<String>(
                    decoration: InputDecoration(
                      labelText: 'Pilih RT',
                      border: OutlineInputBorder(
                        borderRadius: BorderRadius.circular(AppRadius.base),
                      ),
                      contentPadding: const EdgeInsets.symmetric(
                        horizontal: AppSpacing.md,
                        vertical: AppSpacing.sm,
                      ),
                    ),
                    initialValue: _selectedRtId,
                    hint: const Text('Pilih RT'),
                    items: _rtOptions.map((rt) {
                      final rtNum = ((rt['rt'] as String?) ?? '').padLeft(
                        3,
                        '0',
                      );
                      final rwNum =
                          ((rt['rw'] as num?)?.toInt().toString().padLeft(
                            3,
                            '0',
                          )) ??
                          '';
                      final name = (rt['name'] as String?) ?? 'RT tanpa nama';
                      return DropdownMenuItem(
                        value: rt['id'] as String?,
                        child: Text('RT $rtNum / RW $rwNum — $name'),
                      );
                    }).toList(),
                    onChanged: widget.isSuperAdmin
                        ? (value) => setState(() => _selectedRtId = value)
                        : null,
                    validator: (value) {
                      if (widget.isSuperAdmin &&
                          (value == null || value.isEmpty)) {
                        return 'RT Tujuan harus dipilih.';
                      }
                      return null;
                    },
                  ),
                const SizedBox(height: AppSpacing.lg),
              ],

              const SizedBox.shrink(),
            ],
          ),
        ),
      ),
    );
  }

  Widget _buildSimpanButton() {
    final busy = _saving || _uploadingPhoto;
    return SizedBox(
      height: 48,
      child: ElevatedButton(
        onPressed: busy ? null : _save,
        style: ElevatedButton.styleFrom(
          backgroundColor: AppColors.success,
          foregroundColor: Colors.white,
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 10),
          visualDensity: VisualDensity.compact,
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(AppRadius.base),
          ),
        ),
        child: busy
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
                  Icon(Icons.save_outlined, size: 18),
                  SizedBox(width: 6),
                  Text('Simpan'),
                ],
              ),
      ),
    );
  }

  Widget _buildBatalButton() => SizedBox(
    height: 48,
    child: ElevatedButton(
      onPressed: (_saving || _uploadingPhoto) ? null : _confirmCancel,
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
