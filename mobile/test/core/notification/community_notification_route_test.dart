import 'package:flutter_test/flutter_test.dart';
import 'package:social_finance/core/notification/community_notification_route.dart';

void main() {
  group('resolveCommunityNotificationRoute', () {
    test('routes activity notification with activity_id even when notification_id is present', () {
      final target = resolveCommunityNotificationRoute(
        rawDeepLink: '/kegiatan/act-123',
        payload: {
          'type': 'activity_created',
          'activity_id': 'act-123',
          'entity_id': 'act-123',
          'notification_id': 'notif-999',
        },
      );
      expect(target, '/home/kegiatan/act-123');
    });

    test('routes activity notification using entity_id and type=activity', () {
      final target = resolveCommunityNotificationRoute(
        payload: {
          'type': 'activity',
          'entity_id': 'act-456',
          'notification_id': 'notif-111',
        },
      );
      expect(target, '/home/kegiatan/act-456');
    });

    test('routes announcement notification with announcement_id or entity_id', () {
      final t1 = resolveCommunityNotificationRoute(
        payload: {
          'type': 'announcement_published',
          'announcement_id': 'ann-789',
          'notification_id': 'notif-222',
        },
      );
      expect(t1, '/home/pengumuman/ann-789');

      final t2 = resolveCommunityNotificationRoute(
        rawDeepLink: '/pengumuman/ann-321',
        payload: {
          'type': 'announcement',
          'entity_id': 'ann-321',
          'notification_id': 'notif-333',
        },
      );
      expect(t2, '/home/pengumuman/ann-321');
    });

    test('falls back safely to list route when ID is missing', () {
      expect(
        resolveCommunityNotificationRoute(payload: {'type': 'activity_created'}),
        '/home/kegiatan',
      );
      expect(
        resolveCommunityNotificationRoute(payload: {'type': 'announcement'}),
        '/home/pengumuman',
      );
    });

    test('returns null for non-community notifications so existing routing stays intact', () {
      expect(
        resolveCommunityNotificationRoute(
          rawDeepLink: '/iuran',
          payload: {'type': 'manual_push', 'notification_id': 'notif-555'},
        ),
        isNull,
      );
    });
  });
}
