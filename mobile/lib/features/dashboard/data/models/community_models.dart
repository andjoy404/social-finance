import 'package:flutter/foundation.dart';

@immutable
class CropRect {
  final double x;
  final double y;
  final double width;
  final double height;

  const CropRect({
    required this.x,
    required this.y,
    required this.width,
    required this.height,
  });

  factory CropRect.fromJson(Map<String, dynamic> json) {
    return CropRect(
      x: (json['x'] as num?)?.toDouble() ?? 0.0,
      y: (json['y'] as num?)?.toDouble() ?? 0.0,
      width: (json['width'] as num?)?.toDouble() ?? 1.0,
      height: (json['height'] as num?)?.toDouble() ?? 1.0,
    );
  }

  Map<String, dynamic> toJson() => {
    'x': x,
    'y': y,
    'width': width,
    'height': height,
  };
}

@immutable
class FocalPoint {
  final double x;
  final double y;

  const FocalPoint({required this.x, required this.y});

  factory FocalPoint.fromJson(Map<String, dynamic> json) {
    return FocalPoint(
      x: (json['x'] as num?)?.toDouble() ?? 0.5,
      y: (json['y'] as num?)?.toDouble() ?? 0.5,
    );
  }

  Map<String, dynamic> toJson() => {'x': x, 'y': y};
}

@immutable
class ImageTransform {
  static const double minScale = 1.0;
  static const double defaultScale = 1.0;
  static const double baseMaxScale = 5.0;
  static const double maxScale = 12.0;

  final double scale; // 1.0 to dynamic max (up to 12.0)
  final double positionX; // 0.0 to 100.0 (50 = center)
  final double positionY; // 0.0 to 100.0 (50 = center)

  const ImageTransform({
    this.scale = defaultScale,
    this.positionX = 50.0,
    this.positionY = 50.0,
  });

  static const ImageTransform defaults = ImageTransform(
    scale: defaultScale,
    positionX: 50.0,
    positionY: 50.0,
  );

  /// Computes the dynamic maximum zoom needed so that at max zoom the image
  /// covers 100% of the banner viewport width (no left/right whitespace),
  /// while guaranteeing at least [baseMaxScale] (5.0x) and capping at [maxScale] (12.0x).
  static double computeDynamicMaxScale({
    double? imageWidth,
    double? imageHeight,
    double viewportAspectRatio = 16.0 / 9.0,
  }) {
    if (imageWidth == null ||
        imageHeight == null ||
        imageWidth <= 0 ||
        imageHeight <= 0 ||
        viewportAspectRatio <= 0) {
      return baseMaxScale;
    }
    final imgAspect = imageWidth / imageHeight;
    final widthFillScale = imgAspect < viewportAspectRatio
        ? (viewportAspectRatio / imgAspect)
        : 1.0;
    final needed = ((widthFillScale * 1.25) * 10.0).ceilToDouble() / 10.0;
    return needed.clamp(baseMaxScale, maxScale);
  }

  /// Computes allowed normalized pan bounds [minPos, maxPos] around 50.0 so
  /// dragging cannot expose empty left/right or top/bottom whitespace once the
  /// image covers that axis.
  static ({double minX, double maxX, double minY, double maxY}) computePanBounds({
    required double scale,
    double? imageWidth,
    double? imageHeight,
    double viewportAspectRatio = 16.0 / 9.0,
  }) {
    if (scale <= 1.0001) {
      return (minX: 50.0, maxX: 50.0, minY: 50.0, maxY: 50.0);
    }
    final halfExcess = (scale - 1.0) / 2.0;
    if (imageWidth == null ||
        imageHeight == null ||
        imageWidth <= 0 ||
        imageHeight <= 0 ||
        viewportAspectRatio <= 0) {
      return (minX: 0.0, maxX: 100.0, minY: 0.0, maxY: 100.0);
    }
    final imgAspect = imageWidth / imageHeight;
    final baseWFrac = imgAspect < viewportAspectRatio
        ? (imgAspect / viewportAspectRatio)
        : 1.0;
    final baseHFrac = imgAspect > viewportAspectRatio
        ? (viewportAspectRatio / imgAspect)
        : 1.0;

    final scaledWFrac = baseWFrac * scale;
    final scaledHFrac = baseHFrac * scale;

    final maxAllowedTxFrac = scaledWFrac > 1.0 ? (scaledWFrac - 1.0) / 2.0 : 0.0;
    final maxAllowedTyFrac = scaledHFrac > 1.0 ? (scaledHFrac - 1.0) / 2.0 : 0.0;

    final maxNormX = (maxAllowedTxFrac / halfExcess).clamp(0.0, 1.0);
    final maxNormY = (maxAllowedTyFrac / halfExcess).clamp(0.0, 1.0);

    return (
      minX: 50.0 - 50.0 * maxNormX,
      maxX: 50.0 + 50.0 * maxNormX,
      minY: 50.0 - 50.0 * maxNormY,
      maxY: 50.0 + 50.0 * maxNormY,
    );
  }

  ImageTransform clamped({double maxAllowedScale = maxScale}) => ImageTransform(
    scale: scale.clamp(minScale, maxAllowedScale),
    positionX: positionX.clamp(0.0, 100.0),
    positionY: positionY.clamp(0.0, 100.0),
  );

  factory ImageTransform.fromJson(Map<String, dynamic> json) {
    // Legacy values < 1.0 are safely normalized to 1.0
    final rawScale = (json['scale'] as num?)?.toDouble() ?? defaultScale;
    return ImageTransform(
      scale: rawScale.clamp(minScale, maxScale),
      positionX: ((json['position_x'] as num?)?.toDouble() ?? 50.0).clamp(0.0, 100.0),
      positionY: ((json['position_y'] as num?)?.toDouble() ?? 50.0).clamp(0.0, 100.0),
    );
  }

  Map<String, dynamic> toJson() => {
    'scale': double.parse(scale.clamp(minScale, maxScale).toStringAsFixed(2)),
    'position_x': double.parse(positionX.clamp(0.0, 100.0).toStringAsFixed(1)),
    'position_y': double.parse(positionY.clamp(0.0, 100.0).toStringAsFixed(1)),
  };
}

@immutable
class ImageConfig {
  final String? url;
  final CropRect? crop;
  final FocalPoint? focalPoint;
  final double zoom;
  final ImageTransform? transform;

  const ImageConfig({
    this.url,
    this.crop,
    this.focalPoint,
    this.zoom = 1.0,
    this.transform,
  });

  ImageTransform get resolvedTransform {
    if (transform != null) return transform!.clamped();
    return ImageTransform(
      scale: zoom.clamp(ImageTransform.minScale, ImageTransform.maxScale),
      positionX: ((focalPoint?.x ?? 0.5) * 100.0).clamp(0.0, 100.0),
      positionY: ((focalPoint?.y ?? 0.5) * 100.0).clamp(0.0, 100.0),
    );
  }

  factory ImageConfig.fromJson(Map<String, dynamic> json) {
    return ImageConfig(
      url: json['url']?.toString(),
      crop: json['crop'] is Map<String, dynamic>
          ? CropRect.fromJson(json['crop'] as Map<String, dynamic>)
          : null,
      focalPoint: json['focal_point'] is Map<String, dynamic>
          ? FocalPoint.fromJson(json['focal_point'] as Map<String, dynamic>)
          : null,
      zoom: (json['zoom'] as num?)?.toDouble() ?? 1.0,
      transform: json['transform'] is Map<String, dynamic>
          ? ImageTransform.fromJson(json['transform'] as Map<String, dynamic>)
          : null,
    );
  }

  Map<String, dynamic> toJson() => {
    if (url != null) 'url': url,
    if (crop != null) 'crop': crop!.toJson(),
    if (focalPoint != null) 'focal_point': focalPoint!.toJson(),
    'zoom': zoom,
    if (transform != null) 'transform': transform!.toJson(),
  };
}

@immutable
class GradientConfig {
  final String from;
  final String to;
  final int angle;
  final bool glow;

  const GradientConfig({
    required this.from,
    required this.to,
    this.angle = 135,
    this.glow = true,
  });

  factory GradientConfig.fromJson(Map<String, dynamic> json) {
    return GradientConfig(
      from: json['from']?.toString() ?? '#A970FF',
      to: json['to']?.toString() ?? '#1E0836',
      angle: (json['angle'] as num?)?.toInt() ?? 135,
      glow: json['glow'] != false,
    );
  }

  Map<String, dynamic> toJson() => {
    'from': from,
    'to': to,
    'angle': angle,
    'glow': glow,
  };
}

@immutable
class BannerStyleConfig {
  final int version;
  final String backgroundType; // 'color' or 'image'
  final String? backgroundColor;
  final GradientConfig? gradient;
  final ImageConfig? image;
  final double overlayOpacity;
  final bool showDetail;

  const BannerStyleConfig({
    this.version = 1,
    required this.backgroundType,
    this.backgroundColor,
    this.gradient,
    this.image,
    this.overlayOpacity = 0.35,
    this.showDetail = true,
  });

  factory BannerStyleConfig.fromJson(Map<String, dynamic> json) {
    return BannerStyleConfig(
      version: (json['version'] as num?)?.toInt() ?? 1,
      backgroundType: json['background_type']?.toString() ?? 'color',
      backgroundColor: json['background_color']?.toString(),
      gradient: json['gradient'] is Map<String, dynamic>
          ? GradientConfig.fromJson(json['gradient'] as Map<String, dynamic>)
          : null,
      image: json['image'] is Map<String, dynamic>
          ? ImageConfig.fromJson(json['image'] as Map<String, dynamic>)
          : null,
      overlayOpacity: (json['overlay_opacity'] as num?)?.toDouble() ?? 0.35,
      showDetail: json['show_detail'] != false,
    );
  }

  Map<String, dynamic> toJson() => {
    'version': version,
    'background_type': backgroundType,
    if (backgroundColor != null) 'background_color': backgroundColor,
    if (gradient != null) 'gradient': gradient!.toJson(),
    if (image != null) 'image': image!.toJson(),
    'overlay_opacity': overlayOpacity,
    'show_detail': showDetail,
  };
}

@immutable
class CommunityBanner {
  final String id;
  final String rtId;
  final String title;
  final String description;
  final String? imageUrl;
  final String sourceType;
  final String? sourceId;
  final String? actionUrl;
  final bool isActive;
  final bool isPinned;
  final int priority;
  final int displayOrder;
  final BannerStyleConfig? styleConfig;
  final DateTime? startDate;
  final DateTime? endDate;
  final DateTime createdAt;

  const CommunityBanner({
    required this.id,
    required this.rtId,
    required this.title,
    required this.description,
    this.imageUrl,
    this.sourceType = 'custom',
    this.sourceId,
    this.actionUrl,
    this.isActive = true,
    this.isPinned = false,
    this.priority = 0,
    this.displayOrder = 0,
    this.styleConfig,
    this.startDate,
    this.endDate,
    required this.createdAt,
  });

  factory CommunityBanner.fromJson(Map<String, dynamic> json) {
    // Backend sends: title, body, image_url, source_type, source_id,
    // deep_link, start_at, end_at, is_pinned, display_order, style_config.
    // Accept legacy aliases (action_url, start_date, end_date, description)
    // as a fallback for resilience.
    return CommunityBanner(
      id: json['id']?.toString() ?? '',
      rtId: json['rt_id']?.toString() ?? '',
      title: json['title']?.toString() ?? '',
      description: (json['body'] ?? json['description'])?.toString() ?? '',
      imageUrl: json['image_url'] as String?,
      sourceType: json['source_type']?.toString() ?? 'custom',
      sourceId: json['source_id'] as String?,
      actionUrl: (json['deep_link'] ?? json['action_url']) as String?,
      isActive: json['is_active'] != false,
      isPinned: json['is_pinned'] == true,
      priority: (json['priority'] as num?)?.toInt() ?? 0,
      displayOrder: (json['display_order'] as num?)?.toInt() ?? 0,
      styleConfig: json['style_config'] is Map<String, dynamic>
          ? BannerStyleConfig.fromJson(
              json['style_config'] as Map<String, dynamic>,
            )
          : null,
      startDate: json['start_at'] != null
          ? DateTime.tryParse(json['start_at'].toString())
          : (json['start_date'] != null
                ? DateTime.tryParse(json['start_date'].toString())
                : null),
      endDate: json['end_at'] != null
          ? DateTime.tryParse(json['end_at'].toString())
          : (json['end_date'] != null
                ? DateTime.tryParse(json['end_date'].toString())
                : null),
      createdAt: json['created_at'] != null
          ? DateTime.tryParse(json['created_at'].toString()) ?? DateTime.now()
          : DateTime.now(),
    );
  }
}

@immutable
class CommunityAdditionalLink {
  final String title;
  final String url;

  const CommunityAdditionalLink({
    required this.title,
    required this.url,
  });

  factory CommunityAdditionalLink.fromJson(Map<String, dynamic> json) {
    return CommunityAdditionalLink(
      title: json['title']?.toString() ?? '',
      url: json['url']?.toString() ?? '',
    );
  }

  Map<String, dynamic> toJson() => {
    'title': title,
    'url': url,
  };
}

List<CommunityAdditionalLink> _parseAdditionalLinks(dynamic raw) {
  if (raw is! List) return const [];
  return raw
      .whereType<Map>()
      .map((e) => CommunityAdditionalLink.fromJson(e.cast<String, dynamic>()))
      .where((l) => l.title.trim().isNotEmpty && l.url.trim().isNotEmpty)
      .toList(growable: false);
}

@immutable
class CommunityOrganizerContact {
  final String name;
  final String type; // 'phone' or 'email'
  final String value;

  const CommunityOrganizerContact({
    required this.name,
    required this.type,
    required this.value,
  });

  factory CommunityOrganizerContact.fromJson(Map<String, dynamic> json) {
    final rawType = json['type']?.toString().toLowerCase() ?? 'phone';
    return CommunityOrganizerContact(
      name: json['name']?.toString() ?? '',
      type: rawType == 'email' ? 'email' : 'phone',
      value: json['value']?.toString() ?? '',
    );
  }

  Map<String, dynamic> toJson() => {
    'name': name,
    'type': type,
    'value': value,
  };
}

List<CommunityOrganizerContact> _parseOrganizerContacts(dynamic raw) {
  if (raw is! List) return const [];
  return raw
      .whereType<Map>()
      .map(
        (e) => CommunityOrganizerContact.fromJson(e.cast<String, dynamic>()),
      )
      .where((c) => c.name.trim().isNotEmpty && c.value.trim().isNotEmpty)
      .toList(growable: false);
}

@immutable
class CommunityActivity {
  final String id;
  final String rtId;
  final String title;
  final String description;
  final String location;
  final double? locationLatitude;
  final double? locationLongitude;
  final String? locationAddress;
  final List<CommunityAdditionalLink> additionalLinks;
  final List<CommunityOrganizerContact> organizerContacts;
  final String? posterUrl;
  final String status; // upcoming, ongoing, completed, cancelled
  final String publicationStatus; // draft, published
  final DateTime? archivedAt;
  final DateTime startDate;
  final DateTime? endDate;
  final DateTime? publishStartsAt;
  final DateTime? publishEndsAt;
  final String? budgetPlanned;
  final String? budgetActual;
  final String? picUserId;
  final String? picName;
  final String? picPhone;
  final bool showOnBanner;
  final BannerStyleConfig? styleConfig;
  final String? organizer;
  final String? notes;
  final DateTime createdAt;
  final DateTime updatedAt;

  const CommunityActivity({
    required this.id,
    required this.rtId,
    required this.title,
    required this.description,
    required this.location,
    this.locationLatitude,
    this.locationLongitude,
    this.locationAddress,
    this.additionalLinks = const [],
    this.organizerContacts = const [],
    this.posterUrl,
    required this.status,
    required this.publicationStatus,
    this.archivedAt,
    required this.startDate,
    this.endDate,
    this.publishStartsAt,
    this.publishEndsAt,
    this.budgetPlanned,
    this.budgetActual,
    this.picUserId,
    this.picName,
    this.picPhone,
    this.showOnBanner = false,
    this.styleConfig,
    this.organizer,
    this.notes,
    required this.createdAt,
    required this.updatedAt,
  });

  factory CommunityActivity.fromJson(Map<String, dynamic> json) {
    final startsAt = json['starts_at'] ?? json['start_date'];
    final endsAt = json['ends_at'] ?? json['end_date'];
    return CommunityActivity(
      id: json['id']?.toString() ?? '',
      rtId: json['rt_id']?.toString() ?? '',
      title: json['title']?.toString() ?? '',
      description: json['description']?.toString() ?? '',
      location: json['location']?.toString() ?? '',
      locationLatitude: (json['location_latitude'] as num?)?.toDouble(),
      locationLongitude: (json['location_longitude'] as num?)?.toDouble(),
      locationAddress: json['location_address'] as String?,
      additionalLinks: _parseAdditionalLinks(json['additional_links']),
      organizerContacts: _parseOrganizerContacts(json['organizer_contacts']),
      posterUrl: json['poster_url'] as String?,
      status: json['status']?.toString() ?? 'upcoming',
      publicationStatus: json['publication_status']?.toString() ?? 'draft',
      archivedAt: json['archived_at'] != null
          ? DateTime.tryParse(json['archived_at'].toString())
          : null,
      startDate: startsAt != null
          ? DateTime.tryParse(startsAt.toString()) ?? DateTime.now()
          : DateTime.now(),
      endDate: endsAt != null ? DateTime.tryParse(endsAt.toString()) : null,
      publishStartsAt: json['publish_starts_at'] != null
          ? DateTime.tryParse(json['publish_starts_at'].toString())
          : null,
      publishEndsAt: json['publish_ends_at'] != null
          ? DateTime.tryParse(json['publish_ends_at'].toString())
          : null,
      budgetPlanned: json['budget_planned']?.toString(),
      budgetActual: json['budget_actual']?.toString(),
      picUserId: json['pic_user_id'] as String?,
      picName: json['pic_name'] as String?,
      picPhone: json['pic_phone'] as String?,
      showOnBanner: json['show_on_banner'] == true,
      styleConfig: json['style_config'] is Map<String, dynamic>
          ? BannerStyleConfig.fromJson(
              json['style_config'] as Map<String, dynamic>,
            )
          : null,
      organizer: json['organizer'] as String?,
      notes: json['notes'] as String?,
      createdAt: json['created_at'] != null
          ? DateTime.tryParse(json['created_at'].toString()) ?? DateTime.now()
          : DateTime.now(),
      updatedAt: json['updated_at'] != null
          ? DateTime.tryParse(json['updated_at'].toString()) ?? DateTime.now()
          : DateTime.now(),
    );
  }
}

@immutable
class CommunityAnnouncement {
  final String id;
  final String rtId;
  final String title;
  final String body;
  final String? imageUrl;
  final String? deepLink;
  final double? locationLatitude;
  final double? locationLongitude;
  final String? locationAddress;
  final List<CommunityAdditionalLink> additionalLinks;
  final List<CommunityOrganizerContact> organizerContacts;
  final String? templateId;
  final DateTime? scheduledStart;
  final DateTime? scheduledEnd;
  final DateTime? publishStartsAt;
  final DateTime? publishEndsAt;
  final int priority;
  final int displayOrder;
  final String status; // draft, scheduled, active, expired, archived
  final BannerStyleConfig? styleConfig;
  final DateTime? publishedAt;
  final DateTime createdAt;
  final DateTime updatedAt;

  const CommunityAnnouncement({
    required this.id,
    required this.rtId,
    required this.title,
    required this.body,
    this.imageUrl,
    this.deepLink,
    this.locationLatitude,
    this.locationLongitude,
    this.locationAddress,
    this.additionalLinks = const [],
    this.organizerContacts = const [],
    this.templateId,
    this.scheduledStart,
    this.scheduledEnd,
    this.publishStartsAt,
    this.publishEndsAt,
    required this.priority,
    required this.displayOrder,
    required this.status,
    this.styleConfig,
    this.publishedAt,
    required this.createdAt,
    required this.updatedAt,
  });

  factory CommunityAnnouncement.fromJson(Map<String, dynamic> json) {
    return CommunityAnnouncement(
      id: json['id']?.toString() ?? '',
      rtId: json['rt_id']?.toString() ?? '',
      title: json['title']?.toString() ?? '',
      body: json['body']?.toString() ?? '',
      imageUrl: json['image_url'] as String?,
      deepLink: json['deep_link'] as String?,
      locationLatitude: (json['location_latitude'] as num?)?.toDouble(),
      locationLongitude: (json['location_longitude'] as num?)?.toDouble(),
      locationAddress: json['location_address'] as String?,
      additionalLinks: _parseAdditionalLinks(json['additional_links']),
      organizerContacts: _parseOrganizerContacts(json['organizer_contacts']),
      templateId: json['template_id'] as String?,
      scheduledStart: json['scheduled_start'] != null
          ? DateTime.tryParse(json['scheduled_start'].toString())
          : null,
      scheduledEnd: json['scheduled_end'] != null
          ? DateTime.tryParse(json['scheduled_end'].toString())
          : null,
      publishStartsAt: json['publish_starts_at'] != null
          ? DateTime.tryParse(json['publish_starts_at'].toString())
          : null,
      publishEndsAt: json['publish_ends_at'] != null
          ? DateTime.tryParse(json['publish_ends_at'].toString())
          : null,
      priority: (json['priority'] as num?)?.toInt() ?? 1,
      displayOrder: (json['display_order'] as num?)?.toInt() ?? 0,
      status: json['status']?.toString() ?? 'draft',
      styleConfig: json['style_config'] is Map<String, dynamic>
          ? BannerStyleConfig.fromJson(
              json['style_config'] as Map<String, dynamic>,
            )
          : null,
      publishedAt: json['published_at'] != null
          ? DateTime.tryParse(json['published_at'].toString())
          : null,
      createdAt: json['created_at'] != null
          ? DateTime.tryParse(json['created_at'].toString()) ?? DateTime.now()
          : DateTime.now(),
      updatedAt: json['updated_at'] != null
          ? DateTime.tryParse(json['updated_at'].toString()) ?? DateTime.now()
          : DateTime.now(),
    );
  }
}

@immutable
class BannerTemplate {
  final String id;
  final String? rtId;
  final String name;
  final String category;
  final String titleTemplate;
  final String bodyTemplate;
  final String? imageUrl;
  final int defaultPriority;
  final bool isSystem;
  final bool isActive;

  const BannerTemplate({
    required this.id,
    this.rtId,
    required this.name,
    required this.category,
    required this.titleTemplate,
    required this.bodyTemplate,
    this.imageUrl,
    required this.defaultPriority,
    this.isSystem = false,
    this.isActive = true,
  });

  factory BannerTemplate.fromJson(Map<String, dynamic> json) {
    return BannerTemplate(
      id: json['id']?.toString() ?? '',
      rtId: json['rt_id'] as String?,
      name: json['name']?.toString() ?? '',
      category: json['category']?.toString() ?? 'general',
      titleTemplate: json['title_template']?.toString() ?? '',
      bodyTemplate: json['body_template']?.toString() ?? '',
      imageUrl: json['image_url'] as String?,
      defaultPriority: (json['default_priority'] as num?)?.toInt() ?? 1,
      isSystem: json['is_system'] == true,
      isActive: json['is_active'] != false,
    );
  }
}

/// Canonical tier structure for Struktur Organisasi RT diagram (top-to-bottom):
/// Tier 1: Ketua
/// Tier 2: Wakil Ketua
/// Tier 3: Bendahara = Sekretaris = Humas (horizontal)
/// Tier 4: Keamanan = Kebersihan = Sosial = Operasional (horizontal)
const List<List<String>> kCanonicalOrgChartTiers = [
  ['ketua'],
  ['wakil_ketua'],
  ['bendahara', 'sekretaris', 'humas'],
  ['keamanan', 'kebersihan', 'sosial', 'operasional'],
];

/// Normalizes a position key or label into one of the canonical RT position keys.
String normalizeOrgPosition(String position, [String label = '']) {
  String norm(String s) =>
      s.trim().toLowerCase().replaceAll(RegExp(r'[\s\-]+'), '_');
  final p = norm(position);
  final l = norm(label);
  for (final candidate in [p, l]) {
    switch (candidate) {
      case 'ketua':
      case 'ketua_rt':
        return 'ketua';
      case 'wakil_ketua':
      case 'wakil_ketua_rt':
      case 'wakil':
        return 'wakil_ketua';
      case 'bendahara':
      case 'bendahara_rt':
        return 'bendahara';
      case 'humas':
      case 'humas_rt':
      case 'seksi_humas':
      case 'seksi_humas_rt':
        return 'humas';
      case 'sekretaris':
      case 'sekretaris_rt':
        return 'sekretaris';
      case 'keamanan':
      case 'keamanan_rt':
      case 'seksi_keamanan':
      case 'seksi_keamanan_rt':
        return 'keamanan';
      case 'kebersihan':
      case 'kebersihan_rt':
      case 'seksi_kebersihan':
      case 'seksi_kebersihan_rt':
        return 'kebersihan';
      case 'sosial':
      case 'sosial_rt':
      case 'seksi_sosial':
      case 'seksi_sosial_rt':
        return 'sosial';
      case 'operasional':
      case 'operasional_rt':
      case 'seksi_operasional':
      case 'seksi_operasional_rt':
        return 'operasional';
    }
  }
  return p;
}

bool _parseActiveFlag(dynamic value) {
  if (value == null) return true;
  if (value is bool) return value;
  if (value is num) return value != 0;
  final s = value.toString().trim().toLowerCase();
  if (s == 'false' ||
      s == '0' ||
      s == 'inactive' ||
      s == 'nonaktif' ||
      s == 'non-aktif' ||
      s == 'disabled' ||
      s == 'deactivated') {
    return false;
  }
  return true;
}

bool _isPlaceholderMemberName(String rawName) {
  final n = rawName.trim().toLowerCase();
  return n.isEmpty ||
      n == '-' ||
      n == 'null' ||
      n == 'kosong' ||
      n == 'belum terisi' ||
      n == 'belum ditentukan' ||
      n == 'belum ada';
}

@immutable
class OrgMember {
  final String userId;
  final String membershipId;
  final String name;
  final String jabatan;
  final String? phone;
  final int level;
  final bool isActive;

  const OrgMember({
    required this.userId,
    this.membershipId = '',
    required this.name,
    required this.jabatan,
    this.phone,
    this.level = 1,
    this.isActive = true,
  });

  /// Whether this member represents an active warga with a valid name.
  bool get isActiveMember => isActive && !_isPlaceholderMemberName(name);

  OrgMember copyWith({
    String? userId,
    String? membershipId,
    String? name,
    String? jabatan,
    String? phone,
    int? level,
    bool? isActive,
  }) {
    return OrgMember(
      userId: userId ?? this.userId,
      membershipId: membershipId ?? this.membershipId,
      name: name ?? this.name,
      jabatan: jabatan ?? this.jabatan,
      phone: phone ?? this.phone,
      level: level ?? this.level,
      isActive: isActive ?? this.isActive,
    );
  }

  factory OrgMember.fromJson(Map<String, dynamic> json) {
    final active =
        _parseActiveFlag(json['is_active']) &&
        _parseActiveFlag(json['active']) &&
        _parseActiveFlag(json['user_is_active']) &&
        _parseActiveFlag(json['resident_is_active']) &&
        _parseActiveFlag(json['membership_is_active']) &&
        _parseActiveFlag(json['household_is_active']) &&
        _parseActiveFlag(json['status']);
    return OrgMember(
      userId: json['user_id']?.toString() ?? '',
      membershipId: json['membership_id']?.toString() ?? '',
      name: (json['full_name'] ?? json['name'])?.toString() ?? '',
      jabatan: json['jabatan']?.toString() ?? '',
      phone: json['phone'] as String?,
      level: (json['level'] as num?)?.toInt() ?? 1,
      isActive: active,
    );
  }
}

@immutable
class OrgNode {
  final String position;
  final String positionLabel;
  final int level;
  final String parentPosition;
  final List<OrgMember> members;

  const OrgNode({
    required this.position,
    required this.positionLabel,
    required this.level,
    this.parentPosition = '',
    required this.members,
  });

  /// Active members only (excluding inactive or placeholder members).
  List<OrgMember> get activeMembers =>
      members.where((m) => m.isActiveMember).toList();

  /// Whether this position has at least one active member.
  bool get hasActiveMembers => members.any((m) => m.isActiveMember);

  OrgNode copyWith({
    String? position,
    String? positionLabel,
    int? level,
    String? parentPosition,
    List<OrgMember>? members,
  }) {
    return OrgNode(
      position: position ?? this.position,
      positionLabel: positionLabel ?? this.positionLabel,
      level: level ?? this.level,
      parentPosition: parentPosition ?? this.parentPosition,
      members: members ?? this.members,
    );
  }

  factory OrgNode.fromJson(Map<String, dynamic> json) {
    final rawMembers = json['members'] as List? ?? [];
    return OrgNode(
      position: (json['position'] ?? json['key'])?.toString() ?? '',
      positionLabel:
          (json['position_label'] ?? json['title'])?.toString() ?? '',
      level: (json['level'] as num?)?.toInt() ?? 1,
      parentPosition:
          (json['parent_position'] ?? json['parent'])?.toString() ?? '',
      members: rawMembers
          .whereType<Map<String, dynamic>>()
          .map((m) => OrgMember.fromJson(m))
          .toList(),
    );
  }
}

@immutable
class OrganizationStructure {
  final String rtId;
  final String rtName;
  final String rtNumber;
  final String rwNumber;
  final List<OrgNode> nodes;

  const OrganizationStructure({
    this.rtId = '',
    this.rtName = '',
    this.rtNumber = '',
    this.rwNumber = '',
    this.nodes = const [],
  });

  OrganizationStructure copyWith({
    String? rtId,
    String? rtName,
    String? rtNumber,
    String? rwNumber,
    List<OrgNode>? nodes,
  }) {
    return OrganizationStructure(
      rtId: rtId ?? this.rtId,
      rtName: rtName ?? this.rtName,
      rtNumber: rtNumber ?? this.rtNumber,
      rwNumber: rwNumber ?? this.rwNumber,
      nodes: nodes ?? this.nodes,
    );
  }

  /// Nodes grouped by level, ordered ascending.
  Map<int, List<OrgNode>> get levels {
    final grouped = <int, List<OrgNode>>{};
    for (final node in nodes) {
      grouped.putIfAbsent(node.level, () => <OrgNode>[]).add(node);
    }
    return grouped;
  }

  /// Builds the canonical 4-tier RT organization diagram structure, filtering out
  /// empty positions and inactive members, and ordering strictly by:
  /// Tier 1: Ketua
  /// Tier 2: Wakil Ketua
  /// Tier 3: Bendahara = Sekretaris
  /// Tier 4: Keamanan = Kebersihan = Sosial = Operasional
  List<List<OrgNode>> buildActiveDiagramTiers({
    bool Function(OrgMember member)? extraActiveFilter,
  }) {
    final activeByPosition = <String, OrgNode>{};
    final extraNodes = <OrgNode>[];
    final knownPositions = <String>{
      for (final tier in kCanonicalOrgChartTiers) ...tier,
    };

    for (final node in nodes) {
      final canonicalPos = normalizeOrgPosition(
        node.position,
        node.positionLabel,
      );
      if (canonicalPos.isEmpty) continue;

      final filteredMembers = node.members.where((m) {
        if (!m.isActiveMember) return false;
        if (extraActiveFilter != null && !extraActiveFilter(m)) return false;
        return true;
      }).toList();

      if (filteredMembers.isEmpty) {
        continue;
      }

      if (knownPositions.contains(canonicalPos)) {
        final existing = activeByPosition[canonicalPos];
        if (existing == null) {
          activeByPosition[canonicalPos] = node.copyWith(
            position: canonicalPos,
            members: filteredMembers,
          );
        } else {
          final merged = <OrgMember>[...existing.members];
          for (final m in filteredMembers) {
            final duplicate = merged.any(
              (em) =>
                  (em.userId.isNotEmpty && em.userId == m.userId) ||
                  (em.userId.isEmpty &&
                      em.name.trim().toLowerCase() ==
                          m.name.trim().toLowerCase()),
            );
            if (!duplicate) merged.add(m);
          }
          activeByPosition[canonicalPos] = existing.copyWith(members: merged);
        }
      } else {
        extraNodes.add(node.copyWith(members: filteredMembers));
      }
    }

    final tiers = <List<OrgNode>>[];
    for (var tIdx = 0; tIdx < kCanonicalOrgChartTiers.length; tIdx++) {
      final tierPositions = kCanonicalOrgChartTiers[tIdx];
      final rowNodes = <OrgNode>[];
      for (final pos in tierPositions) {
        final n = activeByPosition[pos];
        if (n != null && n.members.isNotEmpty) {
          rowNodes.add(n.copyWith(level: tIdx + 1));
        }
      }
      if (rowNodes.isNotEmpty) {
        tiers.add(rowNodes);
      }
    }

    if (extraNodes.isNotEmpty) {
      tiers.add(extraNodes);
    }

    return tiers;
  }

  factory OrganizationStructure.fromJson(Map<String, dynamic> json) {
    // Backend sends { rt_id, rt_name, rt_number, rw_number, nodes: [...] }.
    // Accept the legacy { levels: { "1": [...] } } shape as a fallback.
    final rawNodes = json['nodes'] as List?;
    if (rawNodes != null) {
      return OrganizationStructure(
        rtId: json['rt_id']?.toString() ?? '',
        rtName: json['rt_name']?.toString() ?? '',
        rtNumber: json['rt_number']?.toString() ?? '',
        rwNumber: json['rw_number']?.toString() ?? '',
        nodes: rawNodes
            .whereType<Map<String, dynamic>>()
            .map((n) => OrgNode.fromJson(n))
            .toList(),
      );
    }

    final legacyNodes = <OrgNode>[];
    final rawLevels = json['levels'] as Map<String, dynamic>? ?? {};
    rawLevels.forEach((key, val) {
      final lvl = int.tryParse(key) ?? 1;
      if (val is List) {
        for (final item in val.whereType<Map<String, dynamic>>()) {
          legacyNodes.add(OrgNode.fromJson({...item, 'level': lvl}));
        }
      }
    });

    return OrganizationStructure(nodes: legacyNodes);
  }
}

@immutable
class SecurityOfficer {
  final String id;
  final String name;
  final String? phone;
  final String shift;
  final String? shiftStartTime;
  final String? shiftEndTime;
  final String? avatarPath;
  final String? avatarThumbPath;

  const SecurityOfficer({
    required this.id,
    required this.name,
    this.phone,
    required this.shift,
    this.shiftStartTime,
    this.shiftEndTime,
    this.avatarPath,
    this.avatarThumbPath,
  });

  factory SecurityOfficer.fromJson(Map<String, dynamic> json) {
    return SecurityOfficer(
      id: json['user_id']?.toString() ?? json['id']?.toString() ?? '',
      name: (json['full_name'] ?? json['name'])?.toString() ?? '',
      phone: (json['phone_number'] ?? json['phone']) as String?,
      shift: (json['shift_name'] ?? json['shift'])?.toString() ?? '',
      shiftStartTime:
          (json['shift_start'] ?? json['shift_start_time']) as String?,
      shiftEndTime: (json['shift_end'] ?? json['shift_end_time']) as String?,
      avatarPath: json['avatar_path']?.toString(),
      avatarThumbPath: json['avatar_thumb_path']?.toString(),
    );
  }
}

@immutable
class SecurityOnDutyInfo {
  final bool isAvailable;
  final List<SecurityOfficer> officers;
  final String message;
  final String subtext;

  const SecurityOnDutyInfo({
    required this.isAvailable,
    required this.officers,
    required this.message,
    required this.subtext,
  });

  factory SecurityOnDutyInfo.fromJson(Map<String, dynamic> json) {
    final rawOfficers = json['officers'] as List? ?? [];
    return SecurityOnDutyInfo(
      isAvailable: json['is_available'] == true,
      officers: rawOfficers
          .whereType<Map<String, dynamic>>()
          .map((o) => SecurityOfficer.fromJson(o))
          .toList(),
      message:
          json['message']?.toString() ??
          'Tidak ada petugas keamanan yang sedang bertugas.',
      subtext: json['subtext']?.toString() ?? '',
    );
  }
}

@immutable
class HomeDashboardData {
  final String greeting;
  final String userName;
  final String userRole;
  final String userJabatan;
  final String rt;
  final String rw;
  final String rtName;
  final List<CommunityBanner> banners;
  final SecurityOnDutyInfo security;
  final OrganizationStructure organization;
  final List<CommunityActivity> upcomingActivities;

  const HomeDashboardData({
    required this.greeting,
    required this.userName,
    this.userRole = '',
    this.userJabatan = '',
    required this.rt,
    required this.rw,
    this.rtName = '',
    required this.banners,
    required this.security,
    required this.organization,
    required this.upcomingActivities,
  });

  HomeDashboardData copyWith({
    String? greeting,
    String? userName,
    String? userRole,
    String? userJabatan,
    String? rt,
    String? rw,
    String? rtName,
    List<CommunityBanner>? banners,
    SecurityOnDutyInfo? security,
    OrganizationStructure? organization,
    List<CommunityActivity>? upcomingActivities,
  }) {
    return HomeDashboardData(
      greeting: greeting ?? this.greeting,
      userName: userName ?? this.userName,
      userRole: userRole ?? this.userRole,
      userJabatan: userJabatan ?? this.userJabatan,
      rt: rt ?? this.rt,
      rw: rw ?? this.rw,
      rtName: rtName ?? this.rtName,
      banners: banners ?? this.banners,
      security: security ?? this.security,
      organization: organization ?? this.organization,
      upcomingActivities: upcomingActivities ?? this.upcomingActivities,
    );
  }

  factory HomeDashboardData.fromJson(Map<String, dynamic> json) {
    final rawBanners = json['banners'] as List? ?? [];
    final rawActivities = json['upcoming_activities'] as List? ?? [];
    // Backend sends 'security_on_duty'; accept 'security' as fallback.
    final rawSecurity = json['security_on_duty'] ?? json['security'];

    return HomeDashboardData(
      greeting: json['greeting']?.toString() ?? 'Selamat datang,',
      userName:
          (json['user_full_name'] ?? json['user_name'])?.toString() ??
          'Pengguna',
      userRole: json['user_role']?.toString() ?? '',
      userJabatan: json['user_jabatan']?.toString() ?? '',
      rt: (json['rt_number'] ?? json['rt'])?.toString() ?? '',
      rw: (json['rw_number'] ?? json['rw'])?.toString() ?? '',
      rtName: json['rt_name']?.toString() ?? '',
      banners: rawBanners
          .whereType<Map<String, dynamic>>()
          .map((b) => CommunityBanner.fromJson(b))
          .toList(),
      security: rawSecurity is Map<String, dynamic>
          ? SecurityOnDutyInfo.fromJson(rawSecurity)
          : const SecurityOnDutyInfo(
              isAvailable: false,
              officers: [],
              message: 'Tidak ada petugas keamanan yang sedang bertugas.',
              subtext: '',
            ),
      organization: json['organization'] is Map<String, dynamic>
          ? OrganizationStructure.fromJson(
              json['organization'] as Map<String, dynamic>,
            )
          : const OrganizationStructure(),
      upcomingActivities: rawActivities
          .whereType<Map<String, dynamic>>()
          .map((a) => CommunityActivity.fromJson(a))
          .toList(),
    );
  }
}
