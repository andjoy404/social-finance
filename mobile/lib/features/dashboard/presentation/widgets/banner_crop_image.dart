import 'dart:io';
import 'package:flutter/material.dart';
import 'package:social_finance/core/widgets/community_image.dart';
import 'package:social_finance/features/dashboard/data/models/community_models.dart';

/// Renders a banner image while strictly preserving its natural aspect ratio
/// (NEVER stretches / NEVER uses BoxFit.fill).
///
/// Uses full-image contain base + direct center-anchored translation & uniform
/// scale (1.0x to dynamic max) matching Web CSS 1:1:
///   normX = (positionX - 50) / 50   (in [-1, +1])
///   normY = (positionY - 50) / 50   (in [-1, +1])
///   txFrac = normX * ((scale - 1.0) / 2.0)
///   tyFrac = normY * ((scale - 1.0) / 2.0)
///
///   Web:    object-fit: contain; object-position: center center;
///           transform: translate(${txFrac * 100}%, ${tyFrac * 100}%) scale(${scale});
///           transform-origin: center center;
///   Mobile: BoxFit.contain + Alignment.center wrapped in ClipRect +
///           Transform(alignment: Alignment.center,
///                     transform: Matrix4.identity()
///                       ..translateByDouble(txFrac * w, tyFrac * h, 0, 1)
///                       ..scaleByDouble(scale, scale, 1, 1))
///
/// Increasing positionX ALWAYS moves the image RIGHT; increasing positionY
/// ALWAYS moves the image DOWN — matching direct finger drag direction.
class BannerCropImage extends StatelessWidget {
  final String? imageUrl;
  final File? localFile;
  final CropRect? crop;
  final ImageTransform? transform;
  final double zoom;
  final String alt;
  final ValueChanged<Size>? onImageSizeResolved;

  const BannerCropImage({
    super.key,
    this.imageUrl,
    this.localFile,
    this.crop,
    this.transform,
    this.zoom = 1.0,
    this.alt = 'Banner image',
    this.onImageSizeResolved,
  });

  ImageTransform _resolveTransform() {
    if (transform != null) return transform!.clamped();
    if (crop != null) {
      final centerX = ((crop!.x + crop!.width / 2) * 100.0).clamp(0.0, 100.0);
      final centerY = ((crop!.y + crop!.height / 2) * 100.0).clamp(0.0, 100.0);
      return ImageTransform(
        scale: zoom.clamp(ImageTransform.minScale, ImageTransform.maxScale),
        positionX: centerX,
        positionY: centerY,
      );
    }
    return ImageTransform(
      scale: zoom.clamp(ImageTransform.minScale, ImageTransform.maxScale),
      positionX: 50.0,
      positionY: 50.0,
    );
  }

  @override
  Widget build(BuildContext context) {
    final hasLocal = localFile != null;
    final hasRemote = imageUrl != null && imageUrl!.isNotEmpty;

    if (!hasLocal && !hasRemote) {
      return const SizedBox.shrink();
    }

    final tr = _resolveTransform();
    final normX = ((tr.positionX - 50.0) / 50.0).clamp(-1.0, 1.0);
    final normY = ((tr.positionY - 50.0) / 50.0).clamp(-1.0, 1.0);
    final halfExcess = (tr.scale - 1.0) / 2.0;
    final txFrac = normX * halfExcess;
    final tyFrac = normY * halfExcess;

    Widget buildImage() {
      if (hasLocal) {
        final fileProvider = FileImage(localFile!);
        if (onImageSizeResolved != null) {
          final stream = fileProvider.resolve(ImageConfiguration.empty);
          late final ImageStreamListener listener;
          listener = ImageStreamListener((info, _) {
            final sz = Size(
              info.image.width.toDouble(),
              info.image.height.toDouble(),
            );
            stream.removeListener(listener);
            onImageSizeResolved?.call(sz);
          }, onError: (_, _) {
            stream.removeListener(listener);
          });
          stream.addListener(listener);
        }
        return Image(
          image: fileProvider,
          fit: BoxFit.contain,
          alignment: Alignment.center,
          errorBuilder: (context, error, stackTrace) => const Center(
            child: Icon(Icons.broken_image, color: Colors.white54, size: 32),
          ),
        );
      }
      return CommunityImage(
        imageRef: imageUrl!,
        fit: BoxFit.contain,
        alignment: Alignment.center,
        alt: alt,
        onImageSizeResolved: onImageSizeResolved,
      );
    }

    return ClipRect(
      child: LayoutBuilder(
        builder: (context, constraints) {
          final dx = txFrac * constraints.maxWidth;
          final dy = tyFrac * constraints.maxHeight;
          final matrix = Matrix4.identity()
            ..translateByDouble(dx, dy, 0.0, 1.0)
            ..scaleByDouble(tr.scale, tr.scale, 1.0, 1.0);
          return Transform(
            alignment: Alignment.center,
            transform: matrix,
            child: SizedBox.expand(child: buildImage()),
          );
        },
      ),
    );
  }
}
