import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../theme/app_colors.dart';

/// Shows a floating, horizontally & vertically centered SnackBar notification
/// confirming the exit action, styled with the application's theme colors.
void showExitAppSnackBar(BuildContext context) {
  final theme = Theme.of(context);
  final isDark = theme.brightness == Brightness.dark;

  final bgColor = isDark
      ? const Color(0xFF1E1E22)
      : const Color(0xFF26262B);
  final borderColor = isDark
      ? AppColors.darkBorder
      : const Color(0xFF3E3E44);

  ScaffoldMessenger.of(context).removeCurrentSnackBar();
  ScaffoldMessenger.of(context).showSnackBar(
    SnackBar(
      behavior: SnackBarBehavior.floating,
      elevation: 6,
      margin: const EdgeInsets.symmetric(horizontal: 52, vertical: 20),
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(12),
        side: BorderSide(
          color: borderColor,
          width: 0.8,
        ),
      ),
      backgroundColor: bgColor,
      duration: const Duration(seconds: 2),
      content: const Center(
        heightFactor: 1.0,
        child: Text(
          'Tekan sekali lagi untuk keluar dari aplikasi',
          textAlign: TextAlign.center,
          style: TextStyle(
            color: Colors.white,
            fontSize: 13,
            fontWeight: FontWeight.w500,
            letterSpacing: 0.1,
            height: 1.3,
          ),
        ),
      ),
    ),
  );
}

/// A wrapper widget that provides consistent Android 2x Back-to-Close handling
/// for top-level root tabs.
///
/// Behavior on Android:
/// 1. If an ancestor [DoubleBackExitScope] already exists (e.g. inside
///    `MainNavigationShell`), this widget is a transparent pass-through so a
///    single Back event is never handled twice.
/// 2. On non-Android platforms (e.g. iOS), this widget is a pass-through so
///    native iOS navigation / swipe-back behavior is never altered.
/// 3. First back press at root: does NOT pop/close the screen, displays a
///    centered floating SnackBar ("Tekan sekali lagi untuk keluar dari aplikasi").
/// 4. Second back press within [exitInterval] (default 2s): exits the app via
///    [onExitApp] (defaults to [SystemNavigator.pop]).
/// 5. Back press after > [exitInterval]: treated as first back press again.
class DoubleBackExitScope extends StatefulWidget {
  final Widget child;
  final bool allowPop;
  final Future<bool> Function()? onBeforeExit;
  final Duration exitInterval;
  final DateTime Function()? nowProvider;
  final VoidCallback? onExitApp;

  const DoubleBackExitScope({
    super.key,
    required this.child,
    this.allowPop = false,
    this.onBeforeExit,
    this.exitInterval = const Duration(seconds: 2),
    this.nowProvider,
    this.onExitApp,
  });

  @override
  State<DoubleBackExitScope> createState() => _DoubleBackExitScopeState();
}

class _DoubleBackExitScopeState extends State<DoubleBackExitScope> {
  DateTime? _lastBackPressTime;
  bool _handlingPop = false;

  @override
  Widget build(BuildContext context) {
    // Only apply 2x Back-to-Close on Android; preserve iOS native behavior.
    if (Theme.of(context).platform != TargetPlatform.android) {
      return widget.child;
    }
    // Avoid duplicate nested PopScope handling when wrapped by an ancestor
    // DoubleBackExitScope (such as MainNavigationShell).
    if (context.findAncestorWidgetOfExactType<DoubleBackExitScope>() != null) {
      return widget.child;
    }

    return PopScope(
      canPop: widget.allowPop,
      onPopInvokedWithResult: (didPop, result) async {
        if (didPop || _handlingPop) return;
        _handlingPop = true;
        try {
          if (widget.onBeforeExit != null) {
            final canProceed = await widget.onBeforeExit!();
            if (!canProceed || !context.mounted) return;
          }
          final now = (widget.nowProvider ?? DateTime.now)();
          if (_lastBackPressTime == null ||
              now.difference(_lastBackPressTime!) > widget.exitInterval) {
            _lastBackPressTime = now;
            showExitAppSnackBar(context);
          } else {
            _lastBackPressTime = null;
            (widget.onExitApp ?? SystemNavigator.pop)();
          }
        } finally {
          _handlingPop = false;
        }
      },
      child: widget.child,
    );
  }
}
