/// Resolves Kegiatan (activity) and Pengumuman (announcement) deep link targets
/// from FCM / native notification payloads before falling back to generic
/// notification detail pages.
///
/// Supports:
/// - `type`: `'activity'`, `'activity_*'`, `'announcement'`, `'announcement_*'`
/// - `entity_id`, `activity_id`, `announcement_id`
/// - `route` / `deep_link` (`/kegiatan/:id`, `/home/kegiatan/:id`, `/pengumuman/:id`, `/home/pengumuman/:id`)
///
/// Returns `null` if the payload is not a community activity/announcement notification.
String? resolveCommunityNotificationRoute({
  String? rawDeepLink,
  Map<String, dynamic>? payload,
}) {
  String clean(Object? v) => v?.toString().trim() ?? '';

  final type = clean(payload?['type']).toLowerCase();
  final routeRaw = clean(payload?['route']);
  final linkRaw = clean(rawDeepLink ?? payload?['deep_link']);
  final candidateLink = routeRaw.isNotEmpty ? routeRaw : linkRaw;
  final candidatePath = Uri.tryParse(candidateLink)?.path ?? candidateLink;

  final activityPathMatch = RegExp(
    r'^/(?:home/)?kegiatan/([a-zA-Z0-9_-]+)$',
  ).firstMatch(candidatePath);
  final announcementPathMatch = RegExp(
    r'^/(?:home/)?pengumuman/([a-zA-Z0-9_-]+)$',
  ).firstMatch(candidatePath);

  final entityId = clean(payload?['entity_id']);
  final activityId = clean(payload?['activity_id']);
  final announcementId = clean(payload?['announcement_id']);

  final isActivityType = type == 'activity' || type.startsWith('activity_');
  if (isActivityType || activityId.isNotEmpty || activityPathMatch != null) {
    final resolvedId = activityId.isNotEmpty
        ? activityId
        : (entityId.isNotEmpty
            ? entityId
            : (activityPathMatch?.group(1) ?? ''));
    if (resolvedId.isNotEmpty &&
        resolvedId != 'create' &&
        resolvedId != 'edit') {
      return '/home/kegiatan/$resolvedId';
    }
    return '/home/kegiatan';
  }

  final isAnnouncementType =
      type == 'announcement' || type.startsWith('announcement_');
  if (isAnnouncementType ||
      announcementId.isNotEmpty ||
      announcementPathMatch != null) {
    final resolvedId = announcementId.isNotEmpty
        ? announcementId
        : (entityId.isNotEmpty
            ? entityId
            : (announcementPathMatch?.group(1) ?? ''));
    if (resolvedId.isNotEmpty &&
        resolvedId != 'create' &&
        resolvedId != 'edit') {
      return '/home/pengumuman/$resolvedId';
    }
    return '/home/pengumuman';
  }

  return null;
}
