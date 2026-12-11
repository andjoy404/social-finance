import 'dart:io';

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:image_picker/image_picker.dart';

import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/utils/permissions.dart';
import 'package:social_finance/core/widgets/resident_avatar.dart';
import '../../data/profile_photo_api.dart';

/// Avatar + "Ubah Foto / Hapus Foto" actions for a Warga or Petugas Keamanan.
///
/// The Ubah/Hapus actions are visible only to users carrying the
/// resident.profile_photo.manage capability (currently position 'ketua').
/// Authorization is enforced server-side; this widget only hides/shows UI.
///
/// On a successful server upload the new avatar_path is returned via [onChanged];
/// the UI never shows a photo the server has not accepted.
class ResidentPhotoManage extends ConsumerStatefulWidget {
  final String residentId;
  final String fullName;
  final String? avatarPath;
  final bool busy;
  final void Function(String? newAvatarPath) onChanged;

  const ResidentPhotoManage({
    super.key,
    required this.residentId,
    required this.fullName,
    this.avatarPath,
    this.busy = false,
    required this.onChanged,
  });

  @override
  ConsumerState<ResidentPhotoManage> createState() =>
      _ResidentPhotoManageState();
}

class _ResidentPhotoManageState extends ConsumerState<ResidentPhotoManage> {
  bool _busy = false;
  String? _error;

  bool get _isBusy => _busy || widget.busy;

  static const int _maxBytes = 5 * 1024 * 1024; // 5 MiB — must match the backend limit.

  Future<void> _pickAndUpload() async {
    final picker = ImagePicker();
    XFile? picked;
    try {
      picked = await picker.pickImage(
        source: ImageSource.gallery,
        maxWidth: 1024,
        maxHeight: 1024,
        imageQuality: 85,
      );
    } catch (_) {
      _setError('Tidak dapat membuka galeri.');
      return;
    }
    if (picked == null) return;

    try {
      final length = await picked.length();
      if (length > _maxBytes) {
        _setError('Ukuran maksimum foto profil adalah 5 MB.');
        return;
      }
    } on FileSystemException {
      // If size cannot be read, fall through and let the server reject.
    }

    // Show preview confirmation before committing to the server.
    if (!mounted) return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Simpan Foto?'),
        content: SizedBox(
          width: 220,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              ClipRRect(
                borderRadius: BorderRadius.circular(12),
                child: SizedBox(
                  width: 160,
                  height: 160,
                  child: Image.file(File(picked!.path), fit: BoxFit.cover),
                ),
              ),
              const SizedBox(height: 12),
              Text(
                'Foto ${widget.fullName} akan diganti.',
                textAlign: TextAlign.center,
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
            onPressed: () => Navigator.of(ctx).pop(false),
            child: const Text('Batal'),
          ),
          FilledButton(
            key: const Key('resident-photo-confirm-save'),
            onPressed: () => Navigator.of(ctx).pop(true),
            child: const Text('Simpan'),
          ),
        ],
      ),
    );
    if (confirmed != true) return;

    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final api = ref.read(profilePhotoApiProvider);
      final newPath = await api.upload(
        widget.residentId,
        picked.path,
        picked.name,
      );
      if (!mounted) return;
      widget.onChanged(newPath);
    } on DioException catch (e) {
      final status = e.response?.statusCode;
      String message = 'Gagal mengunggah foto.';
      if (status == 403 || status == 401) {
        message = 'Anda tidak berwenang mengubah foto ini.';
      } else if (status == 400) {
        message = 'File foto tidak valid (format atau ukuran).';
      } else if (status == 413) {
        message = 'File terlalu besar (maks 5 MB).';
      }
      _setError(message);
    } catch (_) {
      _setError('Gagal mengunggah foto.');
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _delete() async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Hapus Foto?'),
        content: Text('Foto ${widget.fullName} akan dihapus.'),
        actions: [
          ElevatedButton(
            style: ElevatedButton.styleFrom(
              backgroundColor: AppColors.danger,
              foregroundColor: Colors.white,
              elevation: 0,
            ),
            onPressed: () => Navigator.of(ctx).pop(false),
            child: const Text('Batal'),
          ),
          FilledButton(
            key: const Key('resident-photo-confirm-delete'),
            onPressed: () => Navigator.of(ctx).pop(true),
            child: const Text('Hapus'),
          ),
        ],
      ),
    );
    if (confirmed != true) return;

    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final api = ref.read(profilePhotoApiProvider);
      await api.delete(widget.residentId);
      if (!mounted) return;
      widget.onChanged(null);
    } on DioException catch (e) {
      final status = e.response?.statusCode;
      _setError(
        status == 403 || status == 401
            ? 'Anda tidak berwenang mengubah foto ini.'
            : 'Gagal menghapus foto.',
      );
    } catch (_) {
      _setError('Gagal menghapus foto.');
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  void _setError(String message) {
    if (!mounted) return;
    setState(() {
      _error = message;
    });
  }

  @override
  Widget build(BuildContext context) {
    final user = ref.watch(authRepositoryProvider)?.valueOrNull;
    final canManage = canManageResidentProfilePhoto(user);

    return Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        ResidentAvatar(
          name: widget.fullName,
          avatarPath: widget.avatarPath,
          size: 84,
        ),
        const SizedBox(height: 8),
        if (canManage)
          Wrap(
            spacing: 16,
            alignment: WrapAlignment.center,
            children: [
              OutlinedButton.icon(
                key: const Key('resident-photo-upload'),
                onPressed: _isBusy ? null : _pickAndUpload,
                icon: const Icon(Icons.photo_camera_outlined, size: 16),
                label: const Text('Ubah'),
              ),
              if ((widget.avatarPath ?? '').trim().isNotEmpty)
                TextButton.icon(
                  key: const Key('resident-photo-delete'),
                  onPressed: _isBusy ? null : _delete,
                  icon: const Icon(Icons.delete_outline, size: 16),
                  label: const Text('Hapus'),
                ),
              if (_isBusy)
                const Padding(
                  padding: EdgeInsets.all(6),
                  child: SizedBox(
                    width: 18,
                    height: 18,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  ),
                ),
            ],
          ),
        if (_error != null) ...[
          const SizedBox(height: 6),
          Text(
            _error!,
            textAlign: TextAlign.center,
            style: TextStyle(color: AppColors.danger, fontSize: 12),
          ),
        ],
      ],
    );
  }
}

/// Local draft profile-photo picker for "Tambah Warga" before a resident ID exists.
///
/// Mirrors [ResidentPhotoManage] visually (84dp circular avatar, camera/delete
/// buttons, 5 MiB + JPEG/PNG/WebP guard) and uses the exact same
/// `resident.profile_photo.manage` effective-permission gate.
class ResidentPhotoDraftPicker extends ConsumerStatefulWidget {
  final String fullName;
  final XFile? selectedPhoto;
  final bool busy;
  final String? uploadError;
  final VoidCallback? onRetryUpload;
  final ValueChanged<XFile?> onChanged;
  final Future<XFile?> Function()? pickImageOverride;

  const ResidentPhotoDraftPicker({
    super.key,
    required this.fullName,
    required this.selectedPhoto,
    this.busy = false,
    this.uploadError,
    this.onRetryUpload,
    required this.onChanged,
    this.pickImageOverride,
  });

  static const int maxBytes = 5 * 1024 * 1024; // 5 MiB — matches backend limit.
  static final RegExp _acceptedExtRe = RegExp(
    r'\.(jpe?g|png|webp)$',
    caseSensitive: false,
  );

  static String mapUploadError(Object e) {
    if (e is DioException) {
      final status = e.response?.statusCode;
      if (status == 403 || status == 401) {
        return 'Anda tidak berwenang mengubah foto ini.';
      }
      if (status == 400) {
        return 'File foto tidak valid (format atau ukuran).';
      }
      if (status == 413) {
        return 'File terlalu besar (maks 5 MB).';
      }
      if (status == 415) {
        return 'Format file tidak didukung. Gunakan JPG, PNG, atau WebP.';
      }
    }
    return 'Gagal mengunggah foto.';
  }

  @override
  ConsumerState<ResidentPhotoDraftPicker> createState() =>
      _ResidentPhotoDraftPickerState();
}

class _ResidentPhotoDraftPickerState
    extends ConsumerState<ResidentPhotoDraftPicker> {
  String? _validationError;

  Future<void> _pickPhoto() async {
    XFile? picked;
    try {
      if (widget.pickImageOverride != null) {
        picked = await widget.pickImageOverride!();
      } else {
        final picker = ImagePicker();
        picked = await picker.pickImage(
          source: ImageSource.gallery,
          maxWidth: 1024,
          maxHeight: 1024,
          imageQuality: 85,
        );
      }
    } catch (_) {
      if (mounted) {
        setState(() => _validationError = 'Tidak dapat membuka galeri.');
      }
      return;
    }
    if (picked == null) return;

    final fileName = picked.name.isNotEmpty ? picked.name : picked.path;
    final mime = picked.mimeType?.toLowerCase();
    final validMime = mime == 'image/jpeg' ||
        mime == 'image/png' ||
        mime == 'image/webp';
    final validExt = ResidentPhotoDraftPicker._acceptedExtRe.hasMatch(fileName);
    if (!validMime && !validExt) {
      if (mounted) {
        setState(
          () => _validationError =
              'Format foto tidak didukung. Gunakan JPG, PNG, atau WebP.',
        );
      }
      return;
    }

    try {
      final length = await picked.length();
      if (length > ResidentPhotoDraftPicker.maxBytes) {
        if (mounted) {
          setState(
            () => _validationError =
                'Ukuran maksimum foto profil adalah 5 MB.',
          );
        }
        return;
      }
    } on FileSystemException {
      // Fall through and let backend enforce size limit.
    }

    if (!mounted) return;
    setState(() => _validationError = null);
    widget.onChanged(picked);
  }

  void _removePhoto() {
    setState(() => _validationError = null);
    widget.onChanged(null);
  }

  @override
  Widget build(BuildContext context) {
    final user = ref.watch(authRepositoryProvider)?.valueOrNull;
    final canManage = canManageResidentProfilePhoto(user);
    if (!canManage) {
      return const SizedBox.shrink();
    }

    final photo = widget.selectedPhoto;
    final displayError = widget.uploadError ?? _validationError;

    return Column(
      key: const Key('resident-photo-draft-section'),
      mainAxisSize: MainAxisSize.min,
      children: [
        if (photo != null)
          ClipOval(
            key: const Key('resident-photo-draft-preview'),
            child: SizedBox(
              width: 84,
              height: 84,
              child: Image.file(
                File(photo.path),
                width: 84,
                height: 84,
                fit: BoxFit.cover,
                errorBuilder: (_, _, _) => ResidentAvatar(
                  name: widget.fullName,
                  avatarPath: null,
                  size: 84,
                ),
              ),
            ),
          )
        else
          ResidentAvatar(
            name: widget.fullName,
            avatarPath: null,
            size: 84,
          ),
        const SizedBox(height: 8),
        Wrap(
          spacing: 12,
          runSpacing: 8,
          alignment: WrapAlignment.center,
          children: [
            OutlinedButton.icon(
              key: const Key('resident-photo-draft-pick'),
              onPressed: widget.busy ? null : _pickPhoto,
              icon: const Icon(Icons.photo_camera_outlined, size: 16),
              label: Text(photo == null ? 'Pilih Foto' : 'Ganti Foto'),
            ),
            if (photo != null)
              TextButton.icon(
                key: const Key('resident-photo-draft-remove'),
                onPressed: widget.busy ? null : _removePhoto,
                icon: const Icon(Icons.delete_outline, size: 16),
                label: const Text('Hapus'),
              ),
            if (widget.busy)
              const Padding(
                padding: EdgeInsets.all(6),
                child: SizedBox(
                  width: 18,
                  height: 18,
                  child: CircularProgressIndicator(strokeWidth: 2),
                ),
              ),
          ],
        ),
        if (displayError != null) ...[
          const SizedBox(height: 8),
          Text(
            displayError,
            key: const Key('resident-photo-draft-error'),
            style: TextStyle(color: AppColors.danger, fontSize: 12),
            textAlign: TextAlign.center,
          ),
        ],
        if (widget.uploadError != null &&
            widget.onRetryUpload != null &&
            photo != null) ...[
          const SizedBox(height: 8),
          FilledButton.icon(
            key: const Key('resident-photo-draft-retry'),
            onPressed: widget.busy ? null : widget.onRetryUpload,
            icon: const Icon(Icons.refresh, size: 16),
            label: const Text('Coba Unggah Ulang'),
          ),
        ],
      ],
    );
  }
}
