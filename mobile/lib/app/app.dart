import 'dart:async';
import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import 'package:social_finance/core/models/role.dart';
import 'package:social_finance/core/navigators/form_navigation_guard.dart';
import 'package:social_finance/core/utils/permissions.dart';

import 'theme/app_theme.dart';
import 'navigation_shell.dart';
import '../core/theme/app_colors.dart';
import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/core/api/config.dart';
import 'package:social_finance/core/providers/theme_provider.dart';
import '../core/notification/notification_url_helper.dart';
import '../core/notification/community_notification_route.dart';
import '../core/notification/push_notification_service.dart';
import '../features/auth/data/mock_auth_repository.dart';
import '../features/auth/presentation/screens/login_screen.dart';
import '../features/cash/presentation/screens/cash_screen.dart';
import '../features/dues/presentation/screens/dues_screen.dart';
import '../features/dashboard/presentation/screens/dashboard_screen.dart';
import '../features/keuangan/presentation/screens/keuangan_screen.dart';
import '../features/kegiatan/presentation/screens/kegiatan_screen.dart';
import '../features/kegiatan/presentation/screens/kegiatan_detail_screen.dart';
import '../features/kegiatan/presentation/screens/kegiatan_form_screen.dart';
import '../features/pengumuman/presentation/screens/pengumuman_screen.dart';
import '../features/pengumuman/presentation/screens/announcement_detail_screen.dart';
import '../features/pengumuman/presentation/screens/announcement_form_screen.dart';
import '../features/profile/presentation/screens/profile_screen.dart';
import '../features/reports/presentation/screens/reports_screen.dart';
import '../features/warga/data/warga_providers.dart';
import 'package:social_finance/features/warga/presentation/screens/warga_screen.dart';
import 'package:social_finance/features/rw/presentation/screens/rw_list_screen.dart';
import 'package:social_finance/features/rw/presentation/screens/rw_keuangan_screen.dart';
import '../features/warga/presentation/screens/household_create_screen.dart';
import '../features/warga/presentation/screens/household_edit_screen.dart';
import '../features/warga/presentation/screens/special_resident_create_screen.dart';
import '../features/warga/presentation/screens/special_resident_edit_screen.dart';
import '../features/iuran/presentation/screens/iuran_screen.dart';
import 'package:social_finance/features/iuran/presentation/screens/iuran_form_screen.dart';

import '../features/iuran/presentation/screens/iuran_detail_screen.dart';
import '../features/iuran/presentation/screens/iuran_payment_screen.dart';
import '../features/iuran/presentation/screens/iuran_report_screen.dart';
import '../features/iuran/data/iuran_access.dart';
import '../features/iuran/data/iuran_providers.dart';
import '../features/kas/presentation/screens/kas_screen.dart';
import '../features/kas/presentation/screens/kas_detail_screen.dart';
import '../features/kas/presentation/screens/kas_masuk_screen.dart';
import '../features/kas/presentation/screens/kas_keluar_screen.dart';
import '../features/kas/presentation/screens/kas_report_screen.dart';
import '../features/fund_location/presentation/screens/fund_location_screen.dart';
import '../features/notification/data/models/notification_models.dart';
import '../features/notification/presentation/screens/notification_detail_screen.dart';
import '../features/notification/presentation/screens/notification_management_screen.dart';
import '../features/notification/presentation/screens/security_waste_truck_screen.dart';
import '../features/monitoring/presentation/screens/monitoring_screen.dart';
import '../features/backup/presentation/screens/backup_screen.dart';
import '../features/security/presentation/providers/security_providers.dart';
import '../features/security/presentation/screens/pos_activation_screen.dart';
import '../features/security/presentation/screens/pos_kiosk_screen.dart';
import '../features/security/presentation/screens/security_absen_screen.dart';
import '../features/security/presentation/screens/security_management_screen.dart';
import '../features/security/presentation/screens/security_guest_book_screen.dart';
import '../features/security/presentation/screens/paket_detail_screen.dart';

/// Normalizes a notification deep link and/or FCM data payload into a valid
/// internal GoRouter destination path.
///
/// Rules:
/// - Payment/bill notifications (`iuran_payment_submitted`,
///   `iuran_payment_verified`, `iuran_bill_created`, or links targeting
///   `/iuran/detail/:billId`) route to `/home/iuran/detail/:billId`
///   (preserving `payment_id` query parameter).
/// - Broadcast/informational notifications (`manual_push`,
///   `waste_truck_arrival`, `test_self`, `/notifications`, or payloads with
///   `notification_id`) route to `/home/notifikasi/detail` (or
///   `/home/notifikasi/detail/:id`) with fallback query parameters.
/// - Unknown or incomplete notification payloads safely route to
///   `/home/notifikasi/detail` instead of producing an unregistered path.
String normalizeNotificationTarget(
  String? link, {
  Map<String, dynamic>? payload,
}) {
  String cleanString(dynamic val) => val?.toString().trim() ?? '';

  final rawLink = link?.trim() ?? '';
  final uri = rawLink.isNotEmpty ? Uri.tryParse(rawLink) : null;
  final path = uri?.path ?? '';
  final existingQuery = <String, String>{
    if (uri != null) ...uri.queryParameters,
  };

  final type = cleanString(payload?['type'] ?? existingQuery['type']);
  final notificationId = cleanString(
    payload?['notification_id'] ?? existingQuery['notification_id'],
  );
  final billIdFromPayload = cleanString(
    payload?['bill_id'] ?? existingQuery['bill_id'],
  );
  final paymentIdFromPayload = cleanString(
    payload?['payment_id'] ?? existingQuery['payment_id'],
  );
  final title = cleanString(payload?['title'] ?? existingQuery['title']);
  final body = cleanString(payload?['body'] ?? existingQuery['body']);
  final imageUrl = cleanString(
    payload?['image_url'] ?? existingQuery['image_url'],
  );
  final sentAt = cleanString(payload?['sent_at'] ?? existingQuery['sent_at']);

  final isPaymentType =
      type == 'iuran_payment_submitted' ||
      type == 'iuran_payment_verified' ||
      type == 'iuran_bill_created' ||
      type == 'iuran_payment_reminder' ||
      type == 'iuran_upcoming_due_3_months' ||
      type == 'iuran_overdue_3_months';

  final isDetailNotificationType =
      type == 'manual_push' ||
      type == 'manual_push_rt_perangkat' ||
      type == 'waste_truck_arrival' ||
      type == 'test_self';

  // 1. Check explicit /iuran/detail/:billId or /iuran/:billId patterns
  if (!isDetailNotificationType && path.isNotEmpty) {
    final paketMatch = RegExp(
      r'^/(?:home/)?(?:paket/detail|paket-detail)/([a-zA-Z0-9_-]+)$',
    ).firstMatch(path);
    if (paketMatch != null) {
      final matchedReportId = paketMatch.group(1);
      if (matchedReportId != null &&
          matchedReportId.isNotEmpty &&
          matchedReportId != 'detail') {
        return '/home/paket/detail/$matchedReportId';
      }
    }

    final billMatch = RegExp(
      r'^/(?:home/)?iuran/(?:detail/)?([a-zA-Z0-9_-]+)$',
    ).firstMatch(path);
    if (billMatch != null) {
      final matchedBillId = billMatch.group(1);
      if (matchedBillId != null &&
          matchedBillId.isNotEmpty &&
          matchedBillId != 'detail' &&
          matchedBillId != 'tunggakan' &&
          matchedBillId != 'laporan' &&
          matchedBillId != 'form' &&
          matchedBillId != 'tagihan' &&
          matchedBillId != 'warga' &&
          matchedBillId != 'list' &&
          matchedBillId != 'kelola') {
        final queryParams = <String, String>{...existingQuery};
        if (paymentIdFromPayload.isNotEmpty &&
            !queryParams.containsKey('payment_id')) {
          queryParams['payment_id'] = paymentIdFromPayload;
        }
        if (type == 'iuran_payment_submitted' &&
            !queryParams.containsKey('action')) {
          queryParams['action'] = 'verify';
        } else if (type == 'iuran_payment_verified' &&
            !queryParams.containsKey('view')) {
          queryParams['view'] = 'status';
        }
        final queryString = queryParams.isNotEmpty
            ? '?${Uri(queryParameters: queryParams).query}'
            : '';
        return '/home/iuran/detail/$matchedBillId$queryString';
      }
    }
  }

  // 2. Payment notification type with bill_id in payload
  if (isPaymentType) {
    if (billIdFromPayload.isNotEmpty) {
      final queryParams = <String, String>{};
      if (paymentIdFromPayload.isNotEmpty) {
        queryParams['payment_id'] = paymentIdFromPayload;
      }
      if (type == 'iuran_payment_submitted') {
        queryParams['action'] = 'verify';
      } else if (type == 'iuran_payment_verified') {
        queryParams['view'] = 'status';
      }
      final queryString = queryParams.isNotEmpty
          ? '?${Uri(queryParameters: queryParams).query}'
          : '';
      return '/home/iuran/detail/$billIdFromPayload$queryString';
    }
    return '/home/iuran';
  }

  // 3. Notification detail helper
  String buildNotificationDetailUrl({String? explicitId}) {
    final resolvedId = (explicitId != null && explicitId.isNotEmpty)
        ? explicitId
        : notificationId;
    final basePath = resolvedId.isNotEmpty
        ? '/home/notifikasi/detail/$resolvedId'
        : '/home/notifikasi/detail';
    final queryParams = <String, String>{};
    if (title.isNotEmpty) queryParams['title'] = title;
    if (body.isNotEmpty) queryParams['body'] = body;
    if (imageUrl.isNotEmpty) queryParams['image_url'] = imageUrl;
    if (type.isNotEmpty) queryParams['type'] = type;
    if (sentAt.isNotEmpty) queryParams['sent_at'] = sentAt;
    final queryString = queryParams.isNotEmpty
        ? '?${Uri(queryParameters: queryParams).query}'
        : '';
    return '$basePath$queryString';
  }

  if (type == 'patrol_bundle_submitted' || title.contains('Laporan Patroli')) {
    var bundleId = cleanString(
      payload?['bundle_id'] ?? existingQuery['bundle_id'],
    );
    if (bundleId.isEmpty && payload?['dedup_key'] != null) {
      final parts = cleanString(payload!['dedup_key']).split(':');
      if (parts.length >= 2 && parts[0] == 'patrol') {
        bundleId = parts[1];
      }
    }
    final q = bundleId.isNotEmpty ? '&bundle_id=$bundleId' : '';
    return '/home/security-management?tab=patrol&subtab=history$q';
  }

  // Correction submission notification — navigate to security corrections
  if (type == 'correction_submitted' ||
      title.contains('Pengajuan Koreksi Absensi')) {
    var correctionId = cleanString(
      payload?['correction_id'] ?? existingQuery['correction_id'],
    );
    if (correctionId.isEmpty && payload?['dedup_key'] != null) {
      final parts = cleanString(payload!['dedup_key']).split(':');
      if (parts.length >= 2 && parts[0] == 'correction') {
        correctionId = parts[1];
      }
    }
    final q = correctionId.isNotEmpty ? '&correction_id=$correctionId' : '';
    return '/home/security-management?tab=corrections$q';
  }

  if (type == 'paket_received' ||
      type == 'paket_picked_up' ||
      title.contains('Laporan Paket') ||
      title.contains('Paket Baru Dititipkan') ||
      title.contains('Paket Telah Diambil') ||
      title.contains('Paket Telah Diserahkan')) {
    var reportId = cleanString(
      payload?['report_id'] ??
          payload?['paket_id'] ??
          payload?['package_id'] ??
          existingQuery['report_id'] ??
          existingQuery['paket_id'] ??
          existingQuery['package_id'],
    );
    if (reportId.isEmpty && payload?['dedup_key'] != null) {
      final parts = cleanString(payload!['dedup_key']).split(':');
      if (parts.length >= 2 &&
          (parts[0] == 'paket_ketua' ||
              parts[0] == 'paket_recv' ||
              parts[0] == 'paket_pickup' ||
              parts[0] == 'paket_diserahkan')) {
        reportId = parts[1];
      }
    }
    final dedupKey = payload?['dedup_key']?.toString() ?? '';
    final isKetua =
        title.contains('Laporan Paket Masuk') ||
        title.contains('Paket Telah Diserahkan') ||
        dedupKey.startsWith('paket_ketua') ||
        dedupKey.startsWith('paket_diserahkan');
    final isWarga =
        title.contains('Paket Baru Dititipkan') ||
        title.contains('Paket Telah Diambil') ||
        dedupKey.startsWith('paket_recv') ||
        dedupKey.startsWith('paket_pickup');

    if (reportId.isNotEmpty && !isKetua) {
      return '/home/paket/detail/$reportId';
    }
    if (isWarga) {
      return '/home/notifikasi';
    }
    final q = reportId.isNotEmpty ? '&report_id=$reportId' : '';
    return '/home/security-management?tab=paket&subtab=list$q';
  }

  // 3b. Community Activity & Announcement deep links take priority over generic
  // notification_id detail pages so tapping a Kegiatan/Pengumuman notification
  // opens the exact detail screen by ID (foreground, background, terminated).
  final communityTarget = resolveCommunityNotificationRoute(
    rawDeepLink: rawLink,
    payload: payload,
  );
  if (communityTarget != null) {
    return communityTarget;
  }

  // 4. Explicit notification detail path or legacy /notifications path
  final notifDetailMatch = RegExp(
    r'^/(?:home/)?(?:notifikasi/detail|notifications/detail)(?:/([a-zA-Z0-9_-]+))?$',
  ).firstMatch(path);
  if (notifDetailMatch != null) {
    return buildNotificationDetailUrl(explicitId: notifDetailMatch.group(1));
  }

  if (path == '/notifications' ||
      path == '/home/notifications' ||
      isDetailNotificationType ||
      notificationId.isNotEmpty) {
    return buildNotificationDetailUrl();
  }

  // 5. Standard known routes
  if (rawLink == '/iuran' || rawLink == '/home/iuran') {
    return '/home/iuran';
  }

  if (rawLink.isEmpty) {
    if (payload != null && payload.isNotEmpty) {
      return buildNotificationDetailUrl();
    }
    return '/home';
  }

  final candidate = rawLink.startsWith('/home')
      ? rawLink
      : (rawLink.startsWith('/') ? '/home$rawLink' : '/home/$rawLink');
  final candidatePath = Uri.tryParse(candidate)?.path ?? candidate;

  final isKnownRoute =
      candidatePath == '/home' ||
      candidatePath == '/home/keuangan' ||
      candidatePath == '/home/kegiatan' ||
      candidatePath.startsWith('/home/kegiatan/') ||
      candidatePath == '/home/pengumuman' ||
      candidatePath.startsWith('/home/pengumuman/') ||
      candidatePath == '/home/cash' ||
      candidatePath == '/home/dues' ||
      candidatePath == '/home/iuran' ||
      candidatePath.startsWith('/home/iuran/') ||
      candidatePath == '/home/kas' ||
      candidatePath.startsWith('/home/kas/') ||
      candidatePath == '/home/lokasi-dana' ||
      candidatePath == '/home/warga' ||
      candidatePath.startsWith('/home/warga/') ||
      candidatePath == '/home/reports' ||
      candidatePath == '/home/profile' ||
      candidatePath == '/home/rw' ||
      candidatePath == '/home/security-management' ||
      candidatePath == '/home/patroli' ||
      candidatePath == '/home/paket' ||
      candidatePath.startsWith('/home/paket/') ||
      candidatePath == '/home/notifikasi' ||
      candidatePath.startsWith('/home/notifikasi/');

  if (isKnownRoute) {
    return candidate;
  }

  // 6. Safe fallback for unknown notification links/payloads so GoRouter never
  // lands on the error page when opening a notification.
  return buildNotificationDetailUrl();
}

String? securityOfficerHomeRedirect(String? jabatan, String location) {
  final normalizedJabatan = (jabatan ?? '').trim().toLowerCase();
  if (normalizedJabatan == 'keamanan' &&
      (location == '/login' || location == '/home')) {
    return '/home/patroli';
  }
  return null;
}

String? cleaningOfficerHomeRedirect(String? jabatan, String location) {
  final normalizedJabatan = (jabatan ?? '').trim().toLowerCase();
  if (normalizedJabatan == 'kebersihan' &&
      (location == '/login' || location == '/home')) {
    return '/home/monitoring';
  }
  return null;
}

class App extends ConsumerStatefulWidget {
  const App({super.key});

  @override
  ConsumerState<App> createState() => _AppState();
}

class _RouterRefreshNotifier extends ChangeNotifier {
  bool _lastLoggedIn = false;
  bool _lastPosPaired = false;

  void update(bool isLoggedIn) {
    _lastLoggedIn = isLoggedIn;
    notifyListeners();
  }

  void updatePos(bool isPosPaired) {
    _lastPosPaired = isPosPaired;
    notifyListeners();
  }
}

class _AppState extends ConsumerState<App> with WidgetsBindingObserver {
  // Track targets currently being processed to prevent duplicate navigation
  // from multiple callbacks triggered by the same user interaction
  // (e.g., initial native link + initial Firebase message arriving within
  // milliseconds).  Entries are removed after a short debounce window so
  // that subsequent user taps — even on the same target — are always
  // allowed to navigate.
  final Set<String> _deeplinkInFlight = {};
  static const Duration _deeplinkDedupWindow = Duration(milliseconds: 2000);

  /// Pending destination captured when a notification is tapped while the user
  /// is not authenticated (or while startup session restore is in flight, or
  /// when token refresh fails permanently while opening a notification).
  /// Consumed and cleared once authentication completes.
  String? _pendingDeepLink;
  String? _lastNotificationTarget;
  bool _isExplicitLogout = false;

  late final _RouterRefreshNotifier _refreshNotifier;
  late final GoRouter _router;
  final GlobalKey<ScaffoldMessengerState> _scaffoldMessengerKey =
      GlobalKey<ScaffoldMessengerState>();
  ProviderSubscription<AsyncValue<Map<String, dynamic>?>?>? _authSubscription;
  ProviderSubscription<PosSessionState>? _posSubscription;
  StreamSubscription? _foregroundSub;
  StreamSubscription? _messageOpenedSub;
  StreamSubscription? _nativeTappedSub;
  late final WidgetRef _ref;

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    super.didChangeAppLifecycleState(state);
    if (state == AppLifecycleState.resumed) {
      // Never clear session on background/idle. When resuming, if the user's
      // profile is stale (restored from cache while offline) or in an error/
      // permissions_unavailable state, trigger a single-flight profile reload.
      final user = ref.read(authRepositoryProvider)?.valueOrNull;
      final profileStatus = user?['profile_status'] as String?;
      if (user != null &&
          (profileStatus == 'stale' ||
              profileStatus == 'error' ||
              profileStatus == 'permissions_unavailable')) {
        ref.read(authRepositoryProvider.notifier).reloadProfile();
      }
      if (user != null) {
        ref.read(authRepositoryProvider.notifier).ensureFreshSession();
        ref.read(pushNotificationServiceProvider).ensureDeviceRegistered();
      }
      if (isPlainWargaUser(user)) {
        ref
            .read(overdueWarningSummaryProvider.notifier)
            .refresh(throttled: true);
      }
    }
  }

  String _normalizeDeepLink(String? link, {Map<String, dynamic>? payload}) {
    return normalizeNotificationTarget(link, payload: payload);
  }

  bool _canUserAccessNotificationMenu(Map<String, dynamic>? user) {
    return canUserAccessNotificationMenu(user);
  }

  String _getEffectiveRwIdFromUser(Map<String, dynamic>? user) {
    if (user == null) return '';
    final rawList = user['rw_memberships'];
    if (rawList is List && rawList.isNotEmpty) {
      final first = rawList.first;
      if (first is Map && first['rw_id'] != null) {
        return first['rw_id'].toString();
      }
    }
    return (user['rw_id'] ?? '').toString().trim();
  }

  String _resolveAuthorizedTarget(String target, Map<String, dynamic>? user) {
    final uri = Uri.tryParse(target);
    final loc = uri?.path ?? target;

    if (loc.startsWith('/home/paket/detail/')) {
      return target;
    }

    if (loc == '/home/notifikasi' && !_canUserAccessNotificationMenu(user)) {
      return '/home';
    }

    final isRTOperational =
        loc.startsWith('/home/kas') ||
        loc.startsWith('/home/lokasi-dana') ||
        loc.startsWith('/home/iuran') ||
        loc.startsWith('/home/warga');
    if (isRTOperational && !isAllowedRT(user)) {
      return '/home';
    }

    final jab = (user?['jabatan'] ?? '').toString().trim().toLowerCase();
    if (isHumasUser(user)) {
      if (loc == '/home/keuangan') {
        final rwId = _getEffectiveRwIdFromUser(user);
        return rwId.isNotEmpty ? '/rw/$rwId/keuangan?tab=beranda' : '/home';
      }
      if (loc.startsWith('/home/kas')) {
        final rwId = _getEffectiveRwIdFromUser(user);
        return rwId.isNotEmpty ? '/rw/$rwId/keuangan?tab=kas' : '/home';
      }
      if (loc.startsWith('/home/lokasi-dana')) {
        return '/home';
      }
      if (loc == '/home/paket') {
        return '/home';
      }
      if (loc == '/home/security-management') {
        final tab = uri?.queryParameters['tab'];
        if (tab == 'paket') {
          return '/home/security-management';
        }
        if (tab == 'patrol') {
          final params = <String, String>{};
          final subtab = uri?.queryParameters['subtab'];
          final bundleId = uri?.queryParameters['bundle_id'];
          if (subtab != null && subtab.isNotEmpty) params['subtab'] = subtab;
          if (bundleId != null && bundleId.isNotEmpty) {
            params['bundle_id'] = bundleId;
          }
          return Uri(
            path: '/home/patroli',
            queryParameters: params.isEmpty ? null : params,
          ).toString();
        }
      }
    }
    if (isKetuaRTUser(user) && loc == '/home/security-management') {
      final tab = uri?.queryParameters['tab'];
      if (tab == 'patrol') {
        final params = <String, String>{};
        final subtab = uri?.queryParameters['subtab'];
        final bundleId = uri?.queryParameters['bundle_id'];
        if (subtab != null && subtab.isNotEmpty) params['subtab'] = subtab;
        if (bundleId != null && bundleId.isNotEmpty) {
          params['bundle_id'] = bundleId;
        }
        return Uri(
          path: '/home/patroli',
          queryParameters: params.isEmpty ? null : params,
        ).toString();
      }
      if (tab == 'paket') {
        final params = <String, String>{};
        final subtab = uri?.queryParameters['subtab'];
        final reportId = uri?.queryParameters['report_id'];
        if (subtab != null && subtab.isNotEmpty) params['subtab'] = subtab;
        if (reportId != null && reportId.isNotEmpty) {
          params['report_id'] = reportId;
        }
        return Uri(
          path: '/home/paket',
          queryParameters: params.isEmpty ? null : params,
        ).toString();
      }
    }
    if ((jab == 'operasional' || jab == 'sosial') &&
        (loc.startsWith('/home/lokasi-dana') ||
            loc.startsWith('/home/kas/masuk') ||
            loc.startsWith('/home/kas/keluar') ||
            loc.startsWith('/home/kas/edit'))) {
      return '/home';
    }

    if (loc.startsWith('/home/lokasi-dana')) {
      final role = user?['role'] as AppRole?;
      final systemRole = user?['system_role'] as String?;
      final jabatan = (user?['jabatan'] ?? '').toString().toLowerCase();
      if (jabatan == 'sekretaris') return '/home';
      final canAccess =
          systemRole == 'super_admin' ||
          role == AppRole.bendahara ||
          role == AppRole.pengurus ||
          jabatan == 'ketua' ||
          jabatan == 'wakil_ketua' ||
          jabatan == 'bendahara';
      if (!canAccess) {
        return '/home';
      }
    }

    if (loc.startsWith('/home/iuran/')) {
      if (!canAccessIuranPath(loc, user)) {
        return '/home/iuran';
      }
    }

    if (loc.startsWith('/rw/')) {
      if (!_canAccessRWPath(loc, user)) {
        return '/home';
      }
    }

    return target;
  }

  bool _canAccessRWPath(String path, Map<String, dynamic>? user) {
    if (user == null) return false;
    final systemRole = (user['system_role'] ?? '').toString().toLowerCase();
    final role = (user['role'] ?? '').toString().toLowerCase();
    final isSuperAdmin =
        systemRole == 'super_admin' ||
        role == 'super_admin' ||
        role.contains('superadmin');
    final rawMemberships =
        (user['rw_memberships'] as List?)
            ?.whereType<Map<String, dynamic>>()
            .toList() ??
        <Map<String, dynamic>>[];
    // Include anggota/anggota_rt/anggota_rw/operasional/humas/sosial so
    // RT/RW officials with RW read scope can access RW Dashboard and RW Kas.
    final validMemberships = rawMemberships.where((m) {
      if (isSuperAdmin) return true;
      final jabatan = (m['jabatan'] ?? '').toString().toLowerCase();
      return [
        'ketua',
        'wakil_ketua',
        'sekretaris',
        'bendahara',
        'anggota',
        'anggota_rt',
        'anggota_rw',
        'operasional',
        'humas',
        'humas_rt',
        'seksi_humas',
        'seksi_humas_rt',
        'sosial',
      ].contains(jabatan);
    }).toList();

    final userRwId = (user['rw_id'] ?? '').toString().trim();
    if (validMemberships.isEmpty && userRwId.isNotEmpty) {
      final segments = path.split('/').where((s) => s.isNotEmpty).toList();
      if (segments.length >= 2 && segments[0] == 'rw') {
        return segments[1] == userRwId;
      }
      return true;
    }

    if (validMemberships.isEmpty) return false;
    final segments = path.split('/').where((s) => s.isNotEmpty).toList();
    if (segments.length >= 2 && segments[0] == 'rw') {
      final rwId = segments[1];
      return validMemberships.any(
        (m) => (m['rw_id'] ?? m['id'] ?? '').toString() == rwId,
      );
    }
    return true;
  }

  void _navigateToDeepLink(String? link, {Map<String, dynamic>? payload}) {
    final target = _normalizeDeepLink(link, payload: payload);

    // Skip if this target is already in the dedup window (covers duplicate
    // callbacks from the same user tap — initial native link + onMessage,
    // tap stream + onMessage, etc.).  After the window expires the target
    // is automatically removed so a subsequent user tap is always allowed.
    if (_deeplinkInFlight.contains(target)) {
      return;
    }
    _deeplinkInFlight.add(target);
    Future.delayed(_deeplinkDedupWindow, () {
      _deeplinkInFlight.remove(target);
    });

    // If this notification tap is specifically a Manual Notification (`manual_push`)
    // and its body contains at least one valid HTTP/HTTPS URL, open the first valid
    // URL in the external default browser instead of navigating in-app.
    final externalManualUrl =
        resolveManualNotificationTrayExternalUrl(link, payload: payload) ??
        resolveManualNotificationTrayExternalUrl(target, payload: payload);
    if (externalManualUrl != null) {
      ref
          .read(pushNotificationServiceProvider)
          .openExternalUrl(externalManualUrl);
      return;
    }

    final user = ref.read(authRepositoryProvider)?.valueOrNull;
    if (user == null) {
      // User is not logged in (or session restoration is still in progress).
      // Save the validated pending destination so GoRouter can navigate to it
      // immediately after login or session restore succeeds.
      if (target != '/home' && target != '/login') {
        _pendingDeepLink = target;
      }
      _router.go('/login');
      return;
    }

    if (target != '/home' && target != '/login') {
      _lastNotificationTarget = target;
    }
    final authorizedTarget = _resolveAuthorizedTarget(target, user);
    try {
      _router.go(authorizedTarget);
    } catch (e) {
      debugPrint('Navigation error to $authorizedTarget: $e');
      _router.go('/home');
    }
  }

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _ref = ref;
    _refreshNotifier = _RouterRefreshNotifier();
    final initialAuth = ref.read(authRepositoryProvider);
    _refreshNotifier._lastLoggedIn = initialAuth?.valueOrNull != null;
    _refreshNotifier._lastPosPaired = ref.read(posSessionProvider).isPaired;

    WidgetsBinding.instance.addPostFrameCallback((_) {
      ref.read(authRepositoryProvider.notifier).restoreSession();
      ref.read(posSessionProvider.notifier).restoreSession();
      final notifService = ref.read(pushNotificationServiceProvider);
      notifService.getInitialNativeNotificationPayload().then((payload) {
        if (payload != null && payload.isNotEmpty) {
          final deepLink = payload['deep_link'] as String?;
          _navigateToDeepLink(deepLink, payload: payload);
        } else {
          notifService.getInitialNativeDeepLink().then((deepLink) {
            if (deepLink != null && deepLink.isNotEmpty) {
              _navigateToDeepLink(deepLink);
            }
          });
        }
      });
      notifService.initialize().then((_) {
        if (_refreshNotifier._lastLoggedIn) {
          notifService.onUserLoggedIn();
          final apiClient = ref.read(apiClientProvider);
          final activeUser = ref.read(authRepositoryProvider)?.valueOrNull;
          final activeRtId =
              (activeUser?['rt_id'] ??
                      (activeUser?['rt'] is Map
                          ? activeUser!['rt']['id']
                          : null))
                  ?.toString()
                  .trim();
          notifService.syncNativeNotificationAuth(
            accessToken: apiClient.token,
            rtId: activeRtId,
            baseUrl: apiClient.baseUrl,
          );
        }
        notifService.getInitialMessage().then((message) {
          if (message != null) {
            final notification = message.notification;
            final payload = <String, dynamic>{
              ...message.data,
              if ((message.data['title'] == null ||
                      message.data['title'].toString().isEmpty) &&
                  notification?.title != null)
                'title': notification!.title,
              if ((message.data['body'] == null ||
                      message.data['body'].toString().isEmpty) &&
                  notification?.body != null)
                'body': notification!.body,
              if ((message.data['image_url'] == null ||
                      message.data['image_url'].toString().isEmpty) &&
                  notification?.android?.imageUrl != null)
                'image_url': notification!.android!.imageUrl,
            };
            final deepLink = payload['deep_link'] as String?;
            if ((deepLink != null && deepLink.isNotEmpty) ||
                payload.isNotEmpty) {
              _navigateToDeepLink(deepLink, payload: payload);
            }
          }
        });
      });

      _nativeTappedSub = notifService.onNativeNotificationPayloadTapped.listen((
        payload,
      ) {
        final deepLink = payload['deep_link'] as String?;
        _navigateToDeepLink(deepLink, payload: payload);
      });

      _foregroundSub = notifService.onForegroundMessage.listen((message) async {
        final notification = message.notification;
        final title =
            notification?.title ?? message.data['title'] ?? 'Notifikasi Baru';
        final body = notification?.body ?? message.data['body'] ?? '';
        final rawDeepLink = message.data['deep_link'] as String?;
        final rawImageUrl =
            (message.data['image_url'] as String?) ??
            notification?.android?.imageUrl;
        final activeBaseUrl = ref.read(apiClientProvider).baseUrl;
        final imageUrl = ApiConfig.resolveImageUrl(
          rawImageUrl,
          fallbackBaseUrl: activeBaseUrl,
        );
        final payload = <String, dynamic>{
          ...message.data,
          'title': title,
          'body': body,
          if (imageUrl != null && imageUrl.isNotEmpty) 'image_url': imageUrl,
        };
        final normalizedTarget = _normalizeDeepLink(
          rawDeepLink,
          payload: payload,
        );

        final isAndroid =
            !kIsWeb && defaultTargetPlatform == TargetPlatform.android;
        bool nativeHeadsUpDisplayed = false;
        if (isAndroid) {
          final apiClient = ref.read(apiClientProvider);
          final activeUser = ref.read(authRepositoryProvider)?.valueOrNull;
          final activeRtId =
              (activeUser?['rt_id'] ??
                      (activeUser?['rt'] is Map
                          ? activeUser!['rt']['id']
                          : null))
                  ?.toString()
                  .trim();
          // Display true native Android heads-up banner at top of screen with high priority & action button
          final notifIdStr = message.data['notification_id'] as String?;
          final dedupSeed = (notifIdStr != null && notifIdStr.trim().isNotEmpty)
              ? 'nid:${notifIdStr.trim()}'
              : (message.messageId != null &&
                    message.messageId!.trim().isNotEmpty)
              ? 'mid:${message.messageId!.trim()}'
              : '$title:$body';
          final deterministicId = dedupSeed.hashCode & 0x7FFFFFFF;
          final displayResult = await notifService.showHeadsUpNotification(
            title: title,
            body: body,
            deepLink: normalizedTarget,
            imageUrl: imageUrl,
            authToken: apiClient.token,
            rtId: activeRtId,
            baseUrl: activeBaseUrl,
            notificationId: notifIdStr,
            type: message.data['type'] as String?,
            sentAt: message.data['sent_at'] as String?,
            id: deterministicId == 0 ? 1001 : deterministicId,
          );
          nativeHeadsUpDisplayed =
              displayResult['status'] == 'ANDROID_DISPLAY_REQUESTED';
          // Avoid showing dual notifications for the same message on Android when native heads-up succeeded.
        }

        if (!nativeHeadsUpDisplayed && mounted) {
          // Fallback to floating SnackBar on web, unsupported platforms, or when
          // Android native notifications/channel/permission are blocked.
          _scaffoldMessengerKey.currentState?.hideCurrentSnackBar();
          _scaffoldMessengerKey.currentState?.showSnackBar(
            SnackBar(
              behavior: SnackBarBehavior.floating,
              elevation: 8,
              backgroundColor: const Color(
                0xFF1E293B,
              ), // Dark solid Slate-800 for high contrast in all themes
              shape: RoundedRectangleBorder(
                borderRadius: BorderRadius.circular(12),
                side: const BorderSide(color: Color(0xFF334155), width: 1),
              ),
              margin: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
              duration: const Duration(seconds: 6),
              content: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Container(
                    padding: const EdgeInsets.all(8),
                    decoration: BoxDecoration(
                      color: const Color(0xFFFBBF24).withValues(alpha: 0.15),
                      shape: BoxShape.circle,
                    ),
                    child: const Icon(
                      Icons.notifications_active_rounded,
                      color: Color(0xFFFBBF24),
                      size: 22,
                    ),
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          title,
                          style: const TextStyle(
                            fontWeight: FontWeight.bold,
                            fontSize: 14,
                            color: Colors.white,
                          ),
                        ),
                        if (body.isNotEmpty) ...[
                          const SizedBox(height: 4),
                          Text(
                            body,
                            style: const TextStyle(
                              fontSize: 13,
                              color: Color(0xFFCBD5E1),
                            ),
                          ),
                        ],
                      ],
                    ),
                  ),
                ],
              ),
              action: SnackBarAction(
                label: 'LIHAT',
                textColor: const Color(0xFFFBBF24),
                onPressed: () {
                  _navigateToDeepLink(rawDeepLink, payload: payload);
                },
              ),
            ),
          );
        }
      });

      _messageOpenedSub = notifService.onMessageOpenedApp.listen((message) {
        final notification = message.notification;
        final payload = <String, dynamic>{
          ...message.data,
          if ((message.data['title'] == null ||
                  message.data['title'].toString().isEmpty) &&
              notification?.title != null)
            'title': notification!.title,
          if ((message.data['body'] == null ||
                  message.data['body'].toString().isEmpty) &&
              notification?.body != null)
            'body': notification!.body,
          if ((message.data['image_url'] == null ||
                  message.data['image_url'].toString().isEmpty) &&
              notification?.android?.imageUrl != null)
            'image_url': notification!.android!.imageUrl,
        };
        final deepLink = payload['deep_link'] as String?;
        if ((deepLink != null && deepLink.isNotEmpty) || payload.isNotEmpty) {
          _navigateToDeepLink(deepLink, payload: payload);
        }
      });
    });

    final authNotifier = ref.read(authRepositoryProvider.notifier);
    authNotifier.onBeforeLogout = () async {
      _isExplicitLogout = true;
      _pendingDeepLink = null;
      _lastNotificationTarget = null;
      final notifSvc = _ref.read(pushNotificationServiceProvider);
      await Future.wait([
        notifSvc.clearNativeNotificationAuth(),
        notifSvc.onUserLoggedOut(),
      ]);
    };
    authNotifier.onClearNativeAuth = () async {
      await _ref
          .read(pushNotificationServiceProvider)
          .clearNativeNotificationAuth();
    };

    _authSubscription = ref.listenManual<AsyncValue<Map<String, dynamic>?>?>(
      authRepositoryProvider,
      (previous, next) {
        final activeUser = next?.valueOrNull;
        final isLoggedIn = activeUser != null;
        if (isLoggedIn) {
          final apiClient = _ref.read(apiClientProvider);
          final activeRtId =
              (activeUser['rt_id'] ??
                      (activeUser['rt'] is Map ? activeUser['rt']['id'] : null))
                  ?.toString()
                  .trim();
          _ref
              .read(pushNotificationServiceProvider)
              .syncNativeNotificationAuth(
                accessToken: apiClient.token,
                rtId: activeRtId,
                baseUrl: apiClient.baseUrl,
              );
        }
        if (isLoggedIn != _refreshNotifier._lastLoggedIn) {
          if (!isLoggedIn) {
            if (!_isExplicitLogout &&
                _pendingDeepLink == null &&
                _lastNotificationTarget != null) {
              // If session refresh failed permanently while opening a
              // notification destination, preserve it as pendingDeepLink so
              // the user lands on the notification target after re-login.
              _pendingDeepLink = _lastNotificationTarget;
            }
            _lastNotificationTarget = null;
            _isExplicitLogout = false;
            _ref.read(wargaSearchQueryProvider.notifier).state = '';
            final notifSvc = _ref.read(pushNotificationServiceProvider);
            notifSvc.clearNativeNotificationAuth();
            notifSvc.onUserLoggedOut();
          } else {
            _isExplicitLogout = false;
            _ref.read(pushNotificationServiceProvider).onUserLoggedIn();
          }
        }
        _refreshNotifier.update(isLoggedIn);
      },
    );

    _posSubscription = ref.listenManual<PosSessionState>(posSessionProvider, (
      previous,
      next,
    ) {
      if (next.isPaired != _refreshNotifier._lastPosPaired) {
        _refreshNotifier.updatePos(next.isPaired);
      }
    });

    _router = GoRouter(
      initialLocation: _refreshNotifier._lastPosPaired
          ? '/pos'
          : (_refreshNotifier._lastLoggedIn ? '/home' : '/login'),
      debugLogDiagnostics: true,
      refreshListenable: _refreshNotifier,
      redirect: (context, state) {
        final posPaired = ref.read(posSessionProvider).isPaired;
        final loc = state.matchedLocation;
        if (posPaired) {
          if (loc != '/pos') return '/pos';
          return null;
        }
        if (loc == '/pos') {
          return '/pos/activate';
        }
        final authState = ref.read(authRepositoryProvider);
        final loggedIn = authState?.valueOrNull != null;
        if (loggedIn && _pendingDeepLink != null) {
          final pending = _pendingDeepLink!;
          _pendingDeepLink = null;
          _lastNotificationTarget = null;
          final user = authState?.valueOrNull;
          return _resolveAuthorizedTarget(pending, user);
        }
        if (!loggedIn && loc != '/login' && loc != '/pos/activate') {
          return '/login';
        }
        if (loggedIn) {
          final user = authState?.valueOrNull;
          final jabatan = (user?['jabatan'] ?? '')
              .toString()
              .trim()
              .toLowerCase();
          if (loc == '/pos/activate') return '/home';
          if (loc == '/home/absen' && jabatan != 'keamanan') {
            return '/home';
          }
          final perms =
              (user?['effective_permissions'] as List?)
                  ?.whereType<String>()
                  .toSet() ??
              <String>{};
          if (loc == '/home/backup' && !canAccessBackup(user)) {
            return '/home';
          }
          if (loc == '/home/security-management' &&
              (jabatan == 'sekretaris' ||
                  (jabatan != 'keamanan' &&
                      !perms.contains('security.schedule.read') &&
                      !perms.contains('security.schedule.write') &&
                      !perms.contains('security.device.manage') &&
                      !perms.contains('security.correction') &&
                      !perms.contains('security.guest_book') &&
                      !perms.contains('patrol.read') &&
                      !perms.contains('paket.read')))) {
            final reportId = state.uri.queryParameters['report_id'];
            if (reportId != null && reportId.isNotEmpty) {
              return '/home/paket/detail/$reportId';
            }
            return '/home';
          }
          if (loc == '/home/paket' &&
              jabatan != 'keamanan' &&
              !perms.contains('paket.read') &&
              !perms.contains('paket.create')) {
            return '/home';
          }
          if (loc == '/home/security-guestbook' &&
              jabatan != 'keamanan' &&
              !perms.contains('security.guest_book')) {
            return '/home';
          }
          final securityLanding = securityOfficerHomeRedirect(jabatan, loc);
          if (securityLanding != null) return securityLanding;
          final cleaningLanding = cleaningOfficerHomeRedirect(jabatan, loc);
          if (cleaningLanding != null) return cleaningLanding;
          // Anggota RW: redirect to RW Dashboard directly, never to RT Beranda or Warga.
          final isAnggotaRW = jabatan == 'anggota_rw';
          if (isAnggotaRW) {
            final rwMemberships =
                (user?['rw_memberships'] as List?)
                    ?.whereType<Map<String, dynamic>>()
                    .toList() ??
                <Map<String, dynamic>>[];
            String rwId = '';
            if (rwMemberships.isNotEmpty) {
              final firstRw = rwMemberships.first;
              rwId = firstRw['rw_id'] as String? ?? '';
            }
            if (rwId.isEmpty) {
              rwId = (user?['rw_id'] ?? '').toString().trim();
            }
            if (rwId.isNotEmpty) {
              if (loc == '/login' || loc == '/home' || loc == '/') {
                return '/rw/$rwId/keuangan?tab=beranda';
              }
              // Allow staying on rw paths, rw-data, notifikasi, and profile (NOT warga)
              if (loc.startsWith('/rw/') ||
                  loc == '/home/rw-data' ||
                  loc.startsWith('/home/rw-data/') ||
                  loc == '/home/notifikasi' ||
                  loc.startsWith('/home/notifikasi/') ||
                  loc.startsWith('/home/paket/detail/') ||
                  loc == '/home/profile' ||
                  loc.startsWith('/home/profile/')) {
                return null;
              }
              return '/rw/$rwId/keuangan?tab=beranda';
            }
          }

          // Anggota RT: redirect to RW Dashboard, not Beranda.
          final role = (user?['role'] ?? '')
              .toString()
              .split('.')
              .last
              .trim()
              .toLowerCase();
          final isPengurus =
              user?['role'] == AppRole.pengurus || role == 'pengurus';
          final isAnggotaRT =
              jabatan == 'anggota_rt' || (jabatan == 'anggota' && isPengurus);
          if (isAnggotaRT) {
            final rwMemberships =
                (user?['rw_memberships'] as List?)
                    ?.whereType<Map<String, dynamic>>()
                    .toList() ??
                <Map<String, dynamic>>[];
            String rwId = '';
            if (rwMemberships.isNotEmpty) {
              final firstRw = rwMemberships.first;
              rwId = firstRw['rw_id'] as String? ?? '';
            }
            if (rwId.isEmpty) {
              rwId = (user?['rw_id'] ?? '').toString().trim();
            }
            if (rwId.isNotEmpty) {
              if (loc == '/login' || loc == '/home' || loc == '/') {
                return '/rw/$rwId/keuangan?tab=beranda';
              }
              // Allow staying on rw paths, rw-data, warga, notifikasi, and profile
              if (loc.startsWith('/rw/') ||
                  loc == '/home/rw-data' ||
                  loc.startsWith('/home/rw-data/') ||
                  loc == '/home/warga' ||
                  loc.startsWith('/home/warga/') ||
                  loc == '/home/notifikasi' ||
                  loc.startsWith('/home/notifikasi/') ||
                  loc.startsWith('/home/paket/detail/') ||
                  loc == '/home/profile' ||
                  loc.startsWith('/home/profile/')) {
                return null;
              }
              return '/rw/$rwId/keuangan?tab=beranda';
            } else {
              if (loc == '/login' || loc == '/home' || loc == '/') {
                return '/home/warga';
              }
              if (loc == '/home/warga' ||
                  loc.startsWith('/home/warga/') ||
                  loc == '/home/notifikasi' ||
                  loc.startsWith('/home/notifikasi/') ||
                  loc.startsWith('/home/paket/detail/') ||
                  loc == '/home/profile' ||
                  loc.startsWith('/home/profile/')) {
                return null;
              }
              return '/home/warga';
            }
          }
          if (loc == '/login') return '/home';
          // A restored session or system Back can land on /home; route
          // security officers to their first authorized tab instead.
          if (loc == '/home/notifikasi') {
            // Petugas keamanan membuka fitur khusus pengiriman notifikasi
            // truk sampah (template read-only + foto + kirim), bukan menu
            // manajemen notifikasi warga.
            if (jabatan == 'keamanan') {
              return '/home/notifikasi/waste-truck';
            }
            if (!_canUserAccessNotificationMenu(user)) {
              return '/home';
            }
          }
          final isRTOperational =
              loc.startsWith('/home/kas') ||
              loc.startsWith('/home/lokasi-dana') ||
              loc.startsWith('/home/iuran') ||
              loc.startsWith('/home/warga');
          final isSecurityWargaPath =
              jabatan == 'keamanan' && loc == '/home/warga';
          if (isRTOperational && !isAllowedRT(user) && !isSecurityWargaPath) {
            return '/home';
          }
          if (isHumasUser(user)) {
            if (loc == '/home/keuangan') {
              final rwId = _getEffectiveRwIdFromUser(user);
              return rwId.isNotEmpty
                  ? '/rw/$rwId/keuangan?tab=beranda'
                  : '/home';
            }
            if (loc.startsWith('/home/kas')) {
              final rwId = _getEffectiveRwIdFromUser(user);
              return rwId.isNotEmpty ? '/rw/$rwId/keuangan?tab=kas' : '/home';
            }
            if (loc.startsWith('/home/lokasi-dana')) {
              return '/home';
            }
            if (loc == '/home/paket') {
              return '/home';
            }
            if (loc == '/home/security-management') {
              final tab = state.uri.queryParameters['tab'];
              if (tab == 'paket') {
                return '/home/security-management';
              }
              if (tab == 'patrol') {
                final params = <String, String>{};
                final subtab = state.uri.queryParameters['subtab'];
                final bundleId = state.uri.queryParameters['bundle_id'];
                if (subtab != null && subtab.isNotEmpty) {
                  params['subtab'] = subtab;
                }
                if (bundleId != null && bundleId.isNotEmpty) {
                  params['bundle_id'] = bundleId;
                }
                return Uri(
                  path: '/home/patroli',
                  queryParameters: params.isEmpty ? null : params,
                ).toString();
              }
            }
          }
          if (isKetuaRTUser(user) && loc == '/home/security-management') {
            final tab = state.uri.queryParameters['tab'];
            if (tab == 'patrol') {
              final params = <String, String>{};
              final subtab = state.uri.queryParameters['subtab'];
              final bundleId = state.uri.queryParameters['bundle_id'];
              if (subtab != null && subtab.isNotEmpty) {
                params['subtab'] = subtab;
              }
              if (bundleId != null && bundleId.isNotEmpty) {
                params['bundle_id'] = bundleId;
              }
              return Uri(
                path: '/home/patroli',
                queryParameters: params.isEmpty ? null : params,
              ).toString();
            }
            if (tab == 'paket') {
              final params = <String, String>{};
              final subtab = state.uri.queryParameters['subtab'];
              final reportId = state.uri.queryParameters['report_id'];
              if (subtab != null && subtab.isNotEmpty) {
                params['subtab'] = subtab;
              }
              if (reportId != null && reportId.isNotEmpty) {
                params['report_id'] = reportId;
              }
              return Uri(
                path: '/home/paket',
                queryParameters: params.isEmpty ? null : params,
              ).toString();
            }
          }
          if ((jabatan == 'operasional' || jabatan == 'sosial') &&
              (loc.startsWith('/home/lokasi-dana') ||
                  loc.startsWith('/home/kas/masuk') ||
                  loc.startsWith('/home/kas/keluar') ||
                  loc.startsWith('/home/kas/edit'))) {
            return '/home';
          }
          if (loc.startsWith('/home/lokasi-dana')) {
            final role = user?['role'] as AppRole?;
            final systemRole = user?['system_role'] as String?;
            final jabatan = (user?['jabatan'] ?? '').toString().toLowerCase();
            if (jabatan == 'sekretaris') return '/home';
            final canAccess =
                systemRole == 'super_admin' ||
                role == AppRole.bendahara ||
                role == AppRole.pengurus ||
                jabatan == 'ketua' ||
                jabatan == 'wakil_ketua' ||
                jabatan == 'bendahara';
            if (!canAccess) {
              return '/home';
            }
          }
          if (loc.startsWith('/home/iuran/')) {
            if (!canAccessIuranPath(loc, user)) {
              return '/home/iuran';
            }
          }
          // Monitoring untuk petugas kebersihan, keamanan, dan ketua RT.
          if (loc == '/home/monitoring') {
            if (jabatan != 'kebersihan' &&
                jabatan != 'keamanan' &&
                jabatan != 'ketua') {
              return '/home';
            }
          }
          // Waste truck hanya untuk petugas keamanan.
          if (loc.startsWith('/home/notifikasi/waste-truck')) {
            final jabatan = (user?['jabatan'] ?? '').toString().toLowerCase();
            if (jabatan != 'keamanan') {
              return '/home';
            }
          }
          if (loc.startsWith('/rw/')) {
            if (!_canAccessRWPath(loc, user)) {
              return '/home';
            }
          }
        }
        return null;
      },
      errorBuilder: (context, state) => Scaffold(
        appBar: AppBar(title: const Text('Halaman Tidak Ditemukan')),
        body: Center(
          child: Padding(
            padding: const EdgeInsets.all(24.0),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                const Icon(
                  Icons.error_outline,
                  size: 64,
                  color: AppColors.warning,
                ),
                const SizedBox(height: 16),
                const Text(
                  'Halaman Tidak Ditemukan',
                  style: TextStyle(fontSize: 18, fontWeight: FontWeight.bold),
                ),
                const SizedBox(height: 8),
                Text(
                  'Rute "${state.uri.path}" tidak tersedia.',
                  textAlign: TextAlign.center,
                  style: const TextStyle(color: Colors.grey),
                ),
                const SizedBox(height: 24),
                ElevatedButton(
                  onPressed: () => context.go('/home'),
                  child: const Text('Kembali ke Beranda'),
                ),
              ],
            ),
          ),
        ),
      ),
      routes: [
        GoRoute(
          path: '/login',
          name: 'login',
          builder: (context, state) => const LoginScreen(),
        ),
        GoRoute(
          path: '/pos/activate',
          name: 'pos_activate',
          onExit: FormNavigationGuard.onRouteExit,
          builder: (context, state) => const PosActivationScreen(),
        ),
        GoRoute(
          path: '/pos',
          name: 'pos_kiosk',
          builder: (context, state) => const PosKioskScreen(),
        ),
        GoRoute(
          path: '/notifications',
          redirect: (context, state) {
            final query = state.uri.hasQuery ? '?${state.uri.query}' : '';
            return '/home/notifikasi/detail$query';
          },
        ),
        GoRoute(path: '/iuran', redirect: (context, state) => '/home/iuran'),
        GoRoute(
          path: '/iuran/detail/:billId',
          redirect: (context, state) {
            final query = state.uri.hasQuery ? '?${state.uri.query}' : '';
            return '/home/iuran/detail/${state.pathParameters['billId']}$query';
          },
        ),
        GoRoute(
          path: '/iuran/:billId',
          redirect: (context, state) {
            final billId = state.pathParameters['billId'];
            if (billId == null || billId.isEmpty) return '/home/iuran';
            if (billId == 'tunggakan') return '/home/iuran/tunggakan';
            if (billId == 'tagihan') return '/home/iuran';
            if (billId == 'kelola') return '/home/iuran/kelola';
            if (billId == 'laporan') return '/home/iuran/laporan';
            if (billId == 'form') return '/home/iuran/form';
            if (billId == 'detail') return '/home/iuran';
            final query = state.uri.hasQuery ? '?${state.uri.query}' : '';
            return '/home/iuran/detail/$billId$query';
          },
        ),
        ShellRoute(
          builder: (context, state, child) {
            return MainNavigationShell(child: child);
          },
          routes: [
            GoRoute(
              path: '/home',
              name: 'home',
              builder: (context, state) => const DashboardScreen(),
            ),
            GoRoute(
              path: '/home/keuangan',
              name: 'keuangan',
              builder: (context, state) => const KeuanganScreen(),
            ),
            GoRoute(
              path: '/home/backup',
              name: 'backup',
              builder: (context, state) => const BackupScreen(),
            ),
            GoRoute(
              path: '/home/kegiatan',
              name: 'kegiatan',
              builder: (context, state) => const KegiatanScreen(),
              routes: [
                GoRoute(
                  path: 'create',
                  name: 'kegiatan_create',
                  onExit: FormNavigationGuard.onRouteExit,
                  builder: (context, state) => const KegiatanFormScreen(),
                ),
                GoRoute(
                  path: ':id',
                  name: 'kegiatan_detail',
                  builder: (context, state) => KegiatanDetailScreen(
                    activityId: state.pathParameters['id']!,
                  ),
                  routes: [
                    GoRoute(
                      path: 'edit',
                      name: 'kegiatan_edit',
                      onExit: FormNavigationGuard.onRouteExit,
                      builder: (context, state) => KegiatanFormScreen(
                        activityId: state.pathParameters['id'],
                      ),
                    ),
                  ],
                ),
              ],
            ),
            GoRoute(
              path: '/home/pengumuman',
              name: 'pengumuman',
              builder: (context, state) => const PengumumanScreen(),
              routes: [
                GoRoute(
                  path: 'create',
                  name: 'pengumuman_create',
                  onExit: FormNavigationGuard.onRouteExit,
                  builder: (context, state) => const AnnouncementFormScreen(),
                ),
                GoRoute(
                  path: ':id',
                  name: 'pengumuman_detail',
                  builder: (context, state) => AnnouncementDetailScreen(
                    announcementId: state.pathParameters['id']!,
                  ),
                  routes: [
                    GoRoute(
                      path: 'edit',
                      name: 'pengumuman_edit',
                      onExit: FormNavigationGuard.onRouteExit,
                      builder: (context, state) => AnnouncementFormScreen(
                        announcementId: state.pathParameters['id'],
                      ),
                    ),
                  ],
                ),
              ],
            ),
            GoRoute(
              path: '/home/notifikasi',
              name: 'notifikasi',
              builder: (context, state) => const NotificationManagementScreen(),
              routes: [
                GoRoute(
                  path: 'detail',
                  name: 'notifikasi_detail',
                  builder: (context, state) {
                    final q = state.uri.queryParameters;
                    return NotificationDetailScreen(
                      notificationId: q['notification_id'],
                      initialTitle: q['title'],
                      initialBody: q['body'],
                      initialImageUrl: q['image_url'],
                      initialEventType: q['type'],
                      initialSentAt: q['sent_at'],
                      openedFromNotificationList: q['from'] == 'notifikasi',
                    );
                  },
                ),
                GoRoute(
                  path: 'detail/:id',
                  name: 'notifikasi_detail_by_id',
                  builder: (context, state) {
                    final q = state.uri.queryParameters;
                    return NotificationDetailScreen(
                      notificationId: state.pathParameters['id'],
                      initialTitle: q['title'],
                      initialBody: q['body'],
                      initialImageUrl: q['image_url'],
                      initialEventType: q['type'],
                      initialSentAt: q['sent_at'],
                      openedFromNotificationList: q['from'] == 'notifikasi',
                    );
                  },
                ),
              ],
            ),
            GoRoute(
              path: '/home/notifikasi/waste-truck',
              name: 'notifikasi_waste_truck',
              onExit: FormNavigationGuard.onRouteExit,
              builder: (context, state) => const SecurityWasteTruckScreen(),
            ),
            GoRoute(
              path: '/home/monitoring',
              name: 'monitoring',
              builder: (context, state) => MonitoringScreen(
                readOnly: state.uri.queryParameters['mode'] == 'read_only',
              ),
            ),
            GoRoute(
              path: '/home/absen',
              name: 'security_absen',
              builder: (context, state) => const SecurityAbsenScreen(),
            ),
            GoRoute(
              path: '/home/security-management',
              name: 'security_management',
              onExit: FormNavigationGuard.onRouteExit,
              builder: (context, state) {
                final tab = state.uri.queryParameters['tab'];
                final subtab = state.uri.queryParameters['subtab'];
                final bundleId = state.uri.queryParameters['bundle_id'];
                final reportId = state.uri.queryParameters['report_id'];
                final correctionId = state.uri.queryParameters['correction_id'];
                int initialTop = 0;
                if (tab == 'patrol') initialTop = 3;
                if (tab == 'paket') initialTop = 4;
                if (tab == 'absen' || tab == 'corrections') initialTop = 1;
                return SecurityManagementScreen(
                  initialTopTabIndex: initialTop,
                  mode: SecurityManagementMode.full,
                  initialSubTab: tab == 'corrections' ? 'corrections' : subtab,
                  targetId: bundleId ?? reportId ?? correctionId,
                );
              },
            ),
            GoRoute(
              path: '/home/patroli',
              name: 'security_patroli',
              onExit: FormNavigationGuard.onRouteExit,
              builder: (context, state) {
                final user = ref.read(authRepositoryProvider)?.valueOrNull;
                final jabatan = (user?['jabatan'] ?? '')
                    .toString()
                    .trim()
                    .toLowerCase();
                final subtab = state.uri.queryParameters['subtab'];
                final bundleId = state.uri.queryParameters['bundle_id'];
                final useManagePatrol =
                    jabatan != 'keamanan' &&
                    (isKetuaRTUser(user) ||
                        isHumasUser(user) ||
                        (userHasPermission(user, 'patrol.template.manage') &&
                            !userHasPermission(user, 'patrol.create')));
                return SecurityManagementScreen(
                  mode: useManagePatrol
                      ? SecurityManagementMode.managePatrol
                      : SecurityManagementMode.officerPatrol,
                  initialSubTab: subtab,
                  targetId: bundleId,
                );
              },
            ),
            GoRoute(
              path: '/home/paket',
              name: 'security_paket',
              onExit: FormNavigationGuard.onRouteExit,
              builder: (context, state) {
                final user = ref.read(authRepositoryProvider)?.valueOrNull;
                final subtab = state.uri.queryParameters['subtab'];
                final reportId = state.uri.queryParameters['report_id'];
                final useManagePaket = isKetuaRTUser(user);
                return SecurityManagementScreen(
                  mode: useManagePaket
                      ? SecurityManagementMode.managePaket
                      : SecurityManagementMode.officerPaket,
                  initialSubTab: subtab,
                  targetId: reportId,
                );
              },
              routes: [
                GoRoute(
                  path: 'detail/:id',
                  name: 'paket_detail',
                  builder: (context, state) {
                    final reportId = state.pathParameters['id'] ?? '';
                    final from =
                        state.uri.queryParameters['from'] ?? 'notifikasi';
                    return PaketDetailScreen(reportId: reportId, from: from);
                  },
                ),
              ],
            ),
            GoRoute(
              path: '/home/security-guestbook',
              name: 'security_guestbook',
              builder: (context, state) => const SecurityGuestBookScreen(),
            ),
            GoRoute(
              path: '/home/cash',
              name: 'cash',
              builder: (context, state) => const CashScreen(),
            ),
            GoRoute(
              path: '/home/dues',
              name: 'dues',
              builder: (context, state) => const DuesScreen(),
            ),
            GoRoute(
              path: '/home/iuran',
              name: 'iuran',
              builder: (context, state) => const IuranScreen(),
              routes: [
                GoRoute(
                  path: 'detail/:billId',
                  name: 'iuran_detail',
                  builder: (context, state) {
                    final billId = state.pathParameters['billId']!;
                    final paymentId = state.uri.queryParameters['payment_id'];
                    final action = state.uri.queryParameters['action'];
                    final view = state.uri.queryParameters['view'];
                    return IuranDetailScreen(
                      billId: billId,
                      initialPaymentId: paymentId,
                      initialAction: action,
                      initialView: view,
                    );
                  },
                ),
                GoRoute(
                  path: 'pembayaran/:billId',
                  name: 'iuran_payment',
                  onExit: FormNavigationGuard.onRouteExit,
                  builder: (context, state) {
                    final billId = state.pathParameters['billId']!;
                    return IuranPaymentScreen(billId: billId);
                  },
                ),
                GoRoute(
                  path: 'laporan',
                  name: 'iuran_report',
                  builder: (context, state) => const IuranReportScreen(),
                ),
                GoRoute(
                  path: 'form',
                  name: 'iuran_form',
                  onExit: FormNavigationGuard.onRouteExit,
                  builder: (context, state) => const IuranFormScreen(),
                ),
              ],
            ),
            GoRoute(
              path: '/home/kas',
              name: 'kas',
              builder: (context, state) => const KasScreen(),
              routes: [
                GoRoute(
                  path: 'masuk',
                  name: 'kas_masuk',
                  onExit: FormNavigationGuard.onRouteExit,
                  builder: (context, state) => const KasMasukScreen(),
                ),
                GoRoute(
                  path: 'keluar',
                  name: 'kas_keluar',
                  onExit: FormNavigationGuard.onRouteExit,
                  builder: (context, state) => const KasKeluarScreen(),
                ),
                GoRoute(
                  path: 'detail/:id',
                  name: 'kas_detail_prefixed',
                  builder: (context, state) {
                    final txId = state.pathParameters['id']!;
                    return KasDetailScreen(transactionId: txId);
                  },
                ),
                GoRoute(
                  path: ':id',
                  name: 'kas_detail',
                  builder: (context, state) {
                    final txId = state.pathParameters['id']!;
                    return KasDetailScreen(transactionId: txId);
                  },
                ),
                GoRoute(
                  path: 'laporan',
                  name: 'kas_report',
                  builder: (context, state) => const KasReportScreen(),
                ),
              ],
            ),
            GoRoute(
              path: '/home/lokasi-dana',
              name: 'lokasi_dana',
              builder: (context, state) => const FundLocationScreen(),
            ),
            GoRoute(
              path: '/home/warga',
              name: 'warga',
              builder: (context, state) => const WargaScreen(),
              routes: [
                GoRoute(
                  path: 'baru',
                  name: 'warga_baru',
                  onExit: FormNavigationGuard.onRouteExit,
                  builder: (context, state) {
                    final authState = ref.read(authRepositoryProvider);
                    final systemRole =
                        authState?.valueOrNull?['system_role'] as String?;
                    return HouseholdCreateScreen(
                      isSuperAdmin: systemRole == 'super_admin',
                    );
                  },
                ),
                GoRoute(
                  path: 'edit/household/:householdId',
                  name: 'warga_edit',
                  onExit: FormNavigationGuard.onRouteExit,
                  builder: (context, state) {
                    final householdId = state.pathParameters['householdId']!;
                    return HouseholdEditScreen(householdId: householdId);
                  },
                ),
                GoRoute(
                  path: 'baru/petugas',
                  name: 'warga_petugas_baru',
                  onExit: FormNavigationGuard.onRouteExit,
                  builder: (context, state) {
                    final authState = ref.read(authRepositoryProvider);
                    final systemRole =
                        authState?.valueOrNull?['system_role'] as String?;
                    return SpecialResidentCreateScreen(
                      isSuperAdmin: systemRole == 'super_admin',
                    );
                  },
                ),
                GoRoute(
                  path: 'edit/petugas/:residentId',
                  name: 'warga_resident_edit',
                  onExit: FormNavigationGuard.onRouteExit,
                  builder: (context, state) {
                    final residentId = state.pathParameters['residentId']!;
                    return SpecialResidentEditScreen(residentId: residentId);
                  },
                ),
              ],
            ),
            GoRoute(
              path: '/home/reports',
              name: 'reports',
              builder: (context, state) => const ReportsScreen(),
            ),
            GoRoute(
              path: '/home/profile',
              name: 'profile',
              builder: (context, state) => const ProfileScreen(),
            ),
            GoRoute(
              path: '/home/rw',
              name: 'rw',
              builder: (context, state) => const RwListScreen(),
            ),
            // RW Data Viewing Routes (for users with RW context)
            GoRoute(
              path: '/rw/:rwId/dashboard',
              name: 'rw_dashboard',
              redirect: (context, state) {
                final rwId = state.pathParameters['rwId']!;
                return '/rw/$rwId/keuangan?tab=beranda';
              },
            ),
            GoRoute(
              path: '/rw/:rwId/keuangan',
              name: 'rw_keuangan',
              builder: (context, state) {
                final rwId = state.pathParameters['rwId']!;
                final tabParam = state.uri.queryParameters['tab'];
                final initialTab = switch (tabParam) {
                  'kas' => 1,
                  'lokasi' => 2,
                  'notifikasi' =>
                    3, // best-effort; RwKeuanganScreen clamps to visible tabs
                  _ => 0,
                };
                return RwKeuanganScreen(rwId: rwId, initialTab: initialTab);
              },
            ),
            GoRoute(
              path: '/rw/:rwId/kas',
              redirect: (context, state) {
                final rwId = state.pathParameters['rwId']!;
                return '/rw/$rwId/keuangan?tab=kas';
              },
            ),
            GoRoute(
              path: '/rw/:rwId/lokasi-dana',
              redirect: (context, state) {
                final rwId = state.pathParameters['rwId']!;
                return '/rw/$rwId/keuangan?tab=lokasi';
              },
            ),
          ],
        ),
      ],
    );
    _router.routerDelegate.addListener(_onRouterLocationChanged);
  }

  void _onRouterLocationChanged() {
    final currentPath = _router.routeInformationProvider.value.uri.path;
    FormNavigationGuard.clearStaleApprovedExits(activePath: currentPath);
  }

  @override
  void dispose() {
    _router.routerDelegate.removeListener(_onRouterLocationChanged);
    WidgetsBinding.instance.removeObserver(this);
    _foregroundSub?.cancel();
    _messageOpenedSub?.cancel();
    _nativeTappedSub?.cancel();
    _authSubscription?.close();
    _posSubscription?.close();
    _router.dispose();
    _refreshNotifier.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final themeMode = ref.watch(themeProvider);

    return MaterialApp.router(
      scaffoldMessengerKey: _scaffoldMessengerKey,
      title: 'Social Finance',
      debugShowCheckedModeBanner: false,
      theme: AppTheme.lightTheme,
      darkTheme: AppTheme.darkTheme,
      themeMode: themeMode.themeMode,
      routerConfig: _router,
    );
  }
}
