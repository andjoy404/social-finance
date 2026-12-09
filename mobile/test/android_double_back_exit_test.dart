import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:social_finance/app/navigation_shell.dart';
import 'package:social_finance/core/navigators/form_navigation_guard.dart';
import 'package:social_finance/core/widgets/double_back_exit_scope.dart';

void main() {
  tearDown(() {
    FormNavigationGuard.resetForTesting();
  });

  group('isDirectlyOnTopLevelTab query-string & security routes', () {
    const securityTabs = [
      '/home',
      '/home/security-management',
      '/home/patroli',
      '/home/paket',
      '/home/notifikasi',
    ];

    test('matches KEAMANAN, PATROLI, PAKET with or without query parameters', () {
      expect(isDirectlyOnTopLevelTab('/home/security-management', securityTabs), isTrue);
      expect(
        isDirectlyOnTopLevelTab('/home/security-management?tab=patrol&subtab=riwayat', securityTabs),
        isTrue,
      );
      expect(isDirectlyOnTopLevelTab('/home/patroli', securityTabs), isTrue);
      expect(
        isDirectlyOnTopLevelTab('/home/patroli?subtab=riwayat&bundle_id=abc', securityTabs),
        isTrue,
      );
      expect(isDirectlyOnTopLevelTab('/home/paket', securityTabs), isTrue);
      expect(
        isDirectlyOnTopLevelTab('/home/paket?subtab=daftar&report_id=xyz', securityTabs),
        isTrue,
      );
    });

    test('returns false for nested detail/sub-routes so Back pops normally', () {
      expect(isDirectlyOnTopLevelTab('/home/paket/detail/rep-123', securityTabs), isFalse);
      expect(isDirectlyOnTopLevelTab('/home/kas/laporan', securityTabs), isFalse);
    });
  });

  group('DoubleBackExitScope Android 2x Back-to-Close', () {
    testWidgets('1st back shows SnackBar, 2nd within 2s exits, >2s resets to 1st', (tester) async {
      var now = DateTime(2026, 12, 10, 3, 0, 0);
      var exitCalls = 0;

      await tester.pumpWidget(
        MaterialApp(
          theme: ThemeData(platform: TargetPlatform.android),
          home: DoubleBackExitScope(
            nowProvider: () => now,
            onExitApp: () => exitCalls++,
            child: const Scaffold(body: Text('KEAMANAN Root')),
          ),
        ),
      );

      // 1st back -> shows SnackBar, does NOT exit
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      expect(find.text('Tekan sekali lagi untuk keluar dari aplikasi'), findsOneWidget);
      expect(exitCalls, 0);

      // After > 2 seconds -> resets to 1st attempt, does NOT exit
      now = now.add(const Duration(seconds: 3));
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      expect(find.text('Tekan sekali lagi untuk keluar dari aplikasi'), findsOneWidget);
      expect(exitCalls, 0);

      // 2nd back within 2 seconds -> triggers exit
      now = now.add(const Duration(milliseconds: 1200));
      await tester.binding.handlePopRoute();
      await tester.pump();
      expect(exitCalls, 1);
    });

    testWidgets('nested DoubleBackExitScope does NOT double-handle a single Back event', (tester) async {
      var now = DateTime(2026, 12, 10, 3, 0, 0);
      var outerExits = 0;
      var innerExits = 0;

      await tester.pumpWidget(
        MaterialApp(
          theme: ThemeData(platform: TargetPlatform.android),
          home: DoubleBackExitScope(
            nowProvider: () => now,
            onExitApp: () => outerExits++,
            child: DoubleBackExitScope(
              nowProvider: () => now,
              onExitApp: () => innerExits++,
              child: const Scaffold(body: Text('Nested Tab')),
            ),
          ),
        ),
      );

      // Single back press must NOT trigger exit via double handling
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      expect(find.text('Tekan sekali lagi untuk keluar dari aplikasi'), findsOneWidget);
      expect(outerExits, 0);
      expect(innerExits, 0);

      // Second back press within 2s triggers ONLY the outer scope once
      now = now.add(const Duration(milliseconds: 500));
      await tester.binding.handlePopRoute();
      await tester.pump();
      expect(outerExits, 1);
      expect(innerExits, 0);
    });

    testWidgets('dialog overlay gets Back priority before DoubleBackExitScope', (tester) async {
      var exitCalls = 0;
      late BuildContext rootCtx;

      await tester.pumpWidget(
        MaterialApp(
          theme: ThemeData(platform: TargetPlatform.android),
          home: DoubleBackExitScope(
            onExitApp: () => exitCalls++,
            child: Scaffold(
              body: Builder(
                builder: (ctx) {
                  rootCtx = ctx;
                  return const Text('PATROLI Root');
                },
              ),
            ),
          ),
        ),
      );

      showDialog<void>(
        context: rootCtx,
        builder: (_) => const AlertDialog(title: Text('Detail Patroli')),
      );
      await tester.pumpAndSettle();
      expect(find.text('Detail Patroli'), findsOneWidget);

      // First back closes dialog, does NOT show exit SnackBar
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      expect(find.text('Detail Patroli'), findsNothing);
      expect(find.text('Tekan sekali lagi untuk keluar dari aplikasi'), findsNothing);
      expect(exitCalls, 0);

      // Next back on root now shows exit SnackBar
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      expect(find.text('Tekan sekali lagi untuk keluar dari aplikasi'), findsOneWidget);
    });

    testWidgets('pushed nested page pops normally before root 2x Back-to-Close', (tester) async {
      var exitCalls = 0;
      late BuildContext rootCtx;

      await tester.pumpWidget(
        MaterialApp(
          theme: ThemeData(platform: TargetPlatform.android),
          home: DoubleBackExitScope(
            onExitApp: () => exitCalls++,
            child: Scaffold(
              body: Builder(
                builder: (ctx) {
                  rootCtx = ctx;
                  return const Text('PAKET Root');
                },
              ),
            ),
          ),
        ),
      );

      Navigator.of(rootCtx).push(
        MaterialPageRoute<void>(
          builder: (_) => const Scaffold(body: Text('PAKET Detail Page')),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('PAKET Detail Page'), findsOneWidget);

      // Back pops pushed page normally
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      expect(find.text('PAKET Detail Page'), findsNothing);
      expect(find.text('PAKET Root'), findsOneWidget);
      expect(exitCalls, 0);
    });

    testWidgets('clean inline FormNavigationGuard on KEAMANAN/PATROLI/PAKET does not block 2x Back', (tester) async {
      var isDirty = false;
      FormNavigationGuard.register('/home/patroli', isDirty: () => isDirty);

      var exitCalls = 0;
      var now = DateTime(2026, 12, 10, 3, 0, 0);

      await tester.pumpWidget(
        MaterialApp(
          theme: ThemeData(platform: TargetPlatform.android),
          home: DoubleBackExitScope(
            nowProvider: () => now,
            onExitApp: () => exitCalls++,
            onBeforeExit: () async {
              if (FormNavigationGuard.isDirty('/home/patroli')) {
                return false;
              }
              return true;
            },
            child: const Scaffold(body: Text('PATROLI Menu')),
          ),
        ),
      );

      // Clean state -> 1st back shows SnackBar, 2nd back exits
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      expect(find.text('Tekan sekali lagi untuk keluar dari aplikasi'), findsOneWidget);

      now = now.add(const Duration(milliseconds: 500));
      await tester.binding.handlePopRoute();
      await tester.pump();
      expect(exitCalls, 1);

      // Dirty state -> Back is guarded and does NOT exit
      isDirty = true;
      now = now.add(const Duration(milliseconds: 500));
      await tester.binding.handlePopRoute();
      await tester.pump();
      expect(exitCalls, 1);
    });

    testWidgets('iOS platform is completely unaffected (pass-through)', (tester) async {
      var exitCalls = 0;
      await tester.pumpWidget(
        MaterialApp(
          theme: ThemeData(platform: TargetPlatform.iOS),
          home: DoubleBackExitScope(
            onExitApp: () => exitCalls++,
            child: const Scaffold(body: Text('iOS Screen')),
          ),
        ),
      );

      expect(find.byType(PopScope), findsNothing);
      expect(find.text('iOS Screen'), findsOneWidget);
      expect(exitCalls, 0);
    });
  });
}
