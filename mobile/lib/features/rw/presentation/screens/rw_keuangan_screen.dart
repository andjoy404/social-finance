import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:social_finance/core/api/models.dart';
import 'package:social_finance/core/models/role.dart';
import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/utils/rw_utils.dart';
import 'package:social_finance/core/widgets/menu_app_bar_title.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/rw/data/rw_providers.dart';

import 'rw_dashboard_screen.dart';
import 'rw_fund_location_screen.dart';
import 'rw_kas_screen.dart';
import 'rw_notification_screen.dart';

/// Screen gabungan Keuangan / DATA RW dengan Tab: BERANDA, KAS, dan LOKASI DANA.
class RwKeuanganScreen extends ConsumerStatefulWidget {
  final String rwId;
  final int initialTab;

  const RwKeuanganScreen({
    super.key,
    required this.rwId,
    this.initialTab = 0,
  });

  @override
  ConsumerState<RwKeuanganScreen> createState() => _RwKeuanganScreenState();
}

class _RwKeuanganScreenState extends ConsumerState<RwKeuanganScreen>
    with TickerProviderStateMixin {
  TabController? _tabController;

  @override
  void initState() {
    super.initState();
    _tabController = TabController(
      length: 2,
      vsync: this,
      initialIndex: widget.initialTab.clamp(0, 1),
    );
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted && widget.rwId.isNotEmpty) {
        ref.invalidate(rwUnreadCountProvider(widget.rwId));
      }
    });
  }

  @override
  void didUpdateWidget(covariant RwKeuanganScreen oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.rwId != widget.rwId && widget.rwId.isNotEmpty) {
      ref.invalidate(rwUnreadCountProvider(widget.rwId));
    }
    if (oldWidget.initialTab != widget.initialTab) {
      final validIndex = widget.initialTab.clamp(0, _tabController!.length - 1);
      if (_tabController!.index != validIndex) {
        _tabController!.index = validIndex;
      }
    }
  }

  Widget _buildTabIcon(
    IconData icon, {
    required bool showBadge,
    required Key badgeKey,
    required Color borderColor,
  }) {
    if (!showBadge) {
      return Icon(icon, size: 20);
    }
    return Stack(
      clipBehavior: Clip.none,
      children: [
        Icon(icon, size: 20),
        Positioned(
          top: -2,
          right: -4,
          child: Container(
            key: badgeKey,
            width: 8,
            height: 8,
            decoration: BoxDecoration(
              color: AppColors.danger,
              shape: BoxShape.circle,
              border: Border.all(
                color: borderColor,
                width: 1.5,
              ),
            ),
          ),
        ),
      ],
    );
  }

  @override
  void dispose() {
    _tabController?.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final authState = ref.watch(authRepositoryProvider);
    final user = authState?.valueOrNull;
    final rawRwMemberships = (user?['rw_memberships'] as List?)
            ?.whereType<Map<String, dynamic>>()
            .map((e) => RWMembership.fromJson(e.cast<String, dynamic>()))
            .toList() ??
        <RWMembership>[];
    List<RWMembership> rwMemberships = rawRwMemberships;
    if (rwMemberships.isEmpty) {
      final userRwId = (user?['rw_id'] ?? '').toString().trim();
      final jab = (user?['jabatan'] ?? '').toString().trim().toLowerCase();
      final role = (user?['role'] ?? '').toString().split('.').last.trim().toLowerCase();
      final isAnggotaRT =
          jab == 'anggota_rt' || (jab == 'anggota' && role == 'pengurus');
      final isAnggotaRW = jab == 'anggota_rw';
      if (userRwId.isNotEmpty && (isAnggotaRT || isAnggotaRW || jab.isNotEmpty)) {
        rwMemberships = [
          RWMembership(
            rwId: userRwId,
            rwName: user?['rw_name']?.toString(),
            rwNumber: user?['rt_rw'] is num
                ? (user!['rt_rw'] as num).toInt()
                : int.tryParse(user?['rw']?.toString() ?? ''),
            jabatan: jab.isNotEmpty ? jab : (isAnggotaRW ? 'anggota_rw' : 'anggota_rt'),
            source: 'rt_inferred',
          ),
        ];
      }
    }
    final currentMembership =
        rwMemberships.where((m) => m.rwId == widget.rwId).firstOrNull;
    final rwNumberText = currentMembership?.rwNumber != null
        ? currentMembership!.rwNumber!.toString().padLeft(3, '0')
        : resolveRwNumber(widget.rwId, rwMemberships);

    // Final Matrix:
    // Pengurus RT (rt_inferred, including anggota_rt): Beranda RW + KAS RW (read-only). Lokasi Dana/Notifikasi NO.
    // Pengurus RW (explicit): Beranda, KAS, Lokasi Dana, Notifikasi (read; write by jabatan).
    // Ketua RW & Bendahara RW explicit: write-capable per feature/backend.
    // Super Admin: all tabs.
    final isSuperAdmin =
        user?['role'] == AppRole.superAdmin ||
        user?['role'] == 'super_admin' ||
        user?['system_role'] == 'super_admin';
    final isExplicitMember = currentMembership?.source == 'explicit';
    final userRwId = (user?['rw_id'] ?? '').toString().trim();
    final widgetRwId = widget.rwId;
    // Normalize RW ID comparison: try direct match, then strip 'rw-' prefix if present
    final rwIdsMatch = userRwId == widgetRwId ||
        (userRwId.length > 2 && widgetRwId.length > 2 &&
            userRwId.replaceFirst('rw-', '') == widgetRwId.replaceFirst('rw-', '')) ||
        (userRwId.length <= 2 && widgetRwId.length <= 2 &&
            userRwId == widgetRwId) ||
        (userRwId.isNotEmpty && widgetRwId.isNotEmpty &&
            userRwId.replaceAll(RegExp(r'[^0-9]'), '') ==
                widgetRwId.replaceAll(RegExp(r'[^0-9]'), ''));
    final showKas =
        isSuperAdmin ||
        currentMembership != null ||
        rwIdsMatch;
    final showLokasiDana = rwMembershipHasLokasiDanaAccess(
      user,
      widget.rwId,
      rwMemberships: rwMemberships.map((m) => m.toJson()).toList(),
    );
    final showNotifikasi =
        isSuperAdmin || isExplicitMember; // explicit read + SA; rt_inferred hidden
    final tabCount = 1 + (showKas ? 1 : 0) + (showLokasiDana ? 1 : 0) + (showNotifikasi ? 1 : 0);

    // Recreate controller if tab count changed (e.g. inferred → explicit or
    // vice versa). TabController.length has no setter, so we must dispose
    // and allocate a new controller rather than mutating in place.
    if (_tabController == null || _tabController!.length != tabCount) {
      final oldIndex = _tabController?.index ?? widget.initialTab;
      final desiredIndex =
          (oldIndex == 0 && widget.initialTab != 0) ? widget.initialTab : oldIndex;
      _tabController?.dispose();
      _tabController = TabController(
        length: tabCount,
        vsync: this,
        initialIndex: desiredIndex.clamp(0, tabCount - 1),
      );
    }

    final isRwBadgeEligible = isRwUnreadBadgeEligible(
      user,
      rwMemberships: rwMemberships,
      rwId: widget.rwId,
    );
    final rwUnreadState = (isRwBadgeEligible && widget.rwId.isNotEmpty)
        ? ref.watch(rwTabUnreadStateProvider(widget.rwId))
        : const RwTabUnreadState();
    final dotBorderColor = Theme.of(context).scaffoldBackgroundColor;

    return Scaffold(
      appBar: AppBar(
        automaticallyImplyLeading: true,
        centerTitle: false,
        title: MenuAppBarTitle(title: 'Data RW', rw: rwNumberText),
        bottom: TabBar(
          controller: _tabController,
          labelColor: AppColors.accent,
          indicatorColor: AppColors.accent,
          indicatorWeight: 3,
          tabs: [
            Tab(
              icon: _buildTabIcon(
                Icons.dashboard_outlined,
                showBadge: isRwBadgeEligible && rwUnreadState.hasBerandaUnread,
                badgeKey: const Key('rw-tab-beranda-unread-dot'),
                borderColor: dotBorderColor,
              ),
              text: 'BERANDA',
            ),
            if (showKas)
              Tab(
                icon: _buildTabIcon(
                  Icons.account_balance_wallet_outlined,
                  showBadge: isRwBadgeEligible && rwUnreadState.hasKasUnread,
                  badgeKey: const Key('rw-tab-kas-unread-dot'),
                  borderColor: dotBorderColor,
                ),
                text: 'KAS',
              ),
            if (showLokasiDana)
              Tab(
                icon: _buildTabIcon(
                  Icons.account_balance_outlined,
                  showBadge:
                      isRwBadgeEligible && rwUnreadState.hasLokasiDanaUnread,
                  badgeKey: const Key('rw-tab-lokasi-dana-unread-dot'),
                  borderColor: dotBorderColor,
                ),
                text: 'LOKASI DANA',
              ),
            if (showNotifikasi)
              Tab(
                icon: _buildTabIcon(
                  Icons.notifications_outlined,
                  showBadge:
                      isRwBadgeEligible && rwUnreadState.hasNotifikasiUnread,
                  badgeKey: const Key('rw-tab-notifikasi-unread-dot'),
                  borderColor: dotBorderColor,
                ),
                text: 'NOTIFIKASI',
              ),
          ],
        ),
      ),
      body: TabBarView(
        controller: _tabController,
        children: [
          RwDashboardScreen(rwId: widget.rwId, isTabView: true),
          if (showKas) RwKasScreen(rwId: widget.rwId, isTabView: true),
          if (showLokasiDana)
            RwFundLocationScreen(rwId: widget.rwId, isTabView: true),
          if (showNotifikasi)
            RwNotificationScreen(rwId: widget.rwId),
        ],
      ),
    );
  }
}
