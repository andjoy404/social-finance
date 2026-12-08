import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:social_finance/core/navigators/form_navigation_guard.dart';
import 'package:social_finance/core/widgets/app_button.dart';
import 'package:social_finance/core/widgets/community_image.dart';
import 'package:social_finance/features/dashboard/data/models/community_models.dart';
import 'package:social_finance/features/dashboard/presentation/widgets/banner_crop_image.dart';
import 'package:social_finance/features/dashboard/presentation/widgets/banner_style_editor.dart';
import 'package:social_finance/features/pengumuman/presentation/screens/announcement_form_screen.dart';

void main() {
  group('Unified Banner Image Transform & Mobile UX Regression', () {
    testWidgets(
      'BannerCropImage uses full-image BoxFit.contain, center-anchored direct translation + scale, and normalizes legacy < 1.0 to 1.0',
      (tester) async {
        // Legacy < 1.0 normalized to 1.0
        final legacy = ImageTransform.fromJson({'scale': 0.5, 'position_x': 50, 'position_y': 50});
        expect(legacy.scale, closeTo(1.0, 0.001));

        // Dynamic max zoom calculation
        expect(ImageTransform.computeDynamicMaxScale(imageWidth: 640, imageHeight: 360), closeTo(5.0, 0.01));
        expect(ImageTransform.computeDynamicMaxScale(imageWidth: 480, imageHeight: 480), closeTo(5.0, 0.01));
        expect(ImageTransform.computeDynamicMaxScale(imageWidth: 360, imageHeight: 640), closeTo(5.0, 0.01));
        expect(ImageTransform.computeDynamicMaxScale(imageWidth: 360, imageHeight: 1120), closeTo(7.0, 0.01));

        const transform = ImageTransform(
          scale: 3.0,
          positionX: 75.0, // normX = +0.5 -> moves RIGHT (+tx)
          positionY: 25.0, // normY = -0.5 -> moves UP (-ty)
        );

        await tester.pumpWidget(
          const ProviderScope(
            child: MaterialApp(
              home: Scaffold(
                body: SizedBox(
                  width: 320,
                  height: 180,
                  child: BannerCropImage(
                    imageUrl: '/api/v1/community/images/test.png',
                    transform: transform,
                  ),
                ),
              ),
            ),
          ),
        );

        final communityImg = tester.widget<CommunityImage>(
          find.byType(CommunityImage),
        );
        expect(communityImg.fit, BoxFit.contain);
        expect(communityImg.fit, isNot(BoxFit.fill));
        expect(communityImg.alignment, Alignment.center);

        final transformWidget = tester.widget<Transform>(
          find.descendant(
            of: find.byType(BannerCropImage),
            matching: find.byType(Transform),
          ),
        );
        expect(transformWidget.alignment, Alignment.center);
        expect(transformWidget.transform.storage[0], closeTo(3.0, 0.001));
        expect(transformWidget.transform.storage[5], closeTo(3.0, 0.001));
        // tx = +0.5 * ((3-1)/2) * 320 = +160.0 (RIGHT), ty = -0.5 * 1.0 * 180 = -90.0 (UP)
        expect(transformWidget.transform.storage[12], closeTo(160.0, 0.5));
        expect(transformWidget.transform.storage[13], closeTo(-90.0, 0.5));

        await tester.pumpAndSettle();
      },
    );

    testWidgets(
      'BannerStyleEditor enforces 1.0x min, 5.0x preset, direct drag/nudge direction, Reset, and high-contrast AppButton.accentSoft',
      (tester) async {
        BannerStyleConfig? latest;
        final saved = BannerStyleConfig(
          version: 1,
          backgroundType: 'image',
          image: const ImageConfig(
            url: '/api/v1/community/images/sample.png',
            zoom: 0.7, // legacy sub-1.0 -> normalized to 1.0
            focalPoint: FocalPoint(x: 0.5, y: 0.5),
            transform: ImageTransform(scale: 0.7, positionX: 50.0, positionY: 50.0),
          ),
          showDetail: true,
        );

        await tester.pumpWidget(
          ProviderScope(
            child: MaterialApp(
              theme: ThemeData.dark(),
              home: Scaffold(
                body: SingleChildScrollView(
                  child: BannerStyleEditor(
                    value: saved,
                    onChanged: (cfg) => latest = cfg,
                  ),
                ),
              ),
            ),
          ),
        );
        await tester.pump();

        // Gallery button uses AppButton with accentSoft variant (high contrast)
        final galleryBtn = tester.widget<AppButton>(
          find.byWidgetPredicate(
            (w) => w is AppButton && w.buttonKey == const Key('banner_pick_gallery_button'),
          ),
        );
        expect(galleryBtn.variant, AppButtonVariant.accentSoft);

        // Slider range is 1.0x to 5.0x; 0.5x chip removed; 5.0x chip present
        final slider = tester.widget<Slider>(
          find.byKey(const Key('banner_zoom_slider')),
        );
        expect(slider.min, closeTo(1.0, 0.001));
        expect(slider.max, closeTo(5.0, 0.001));
        expect(slider.value, closeTo(1.0, 0.01));
        expect(find.text('0.5x'), findsNothing);
        expect(find.text('5.0x'), findsOneWidget);

        // Tap 5.0x preset
        final maxChip = find.text('5.0x');
        await tester.ensureVisible(maxChip);
        await tester.pumpAndSettle();
        await tester.tap(maxChip);
        await tester.pump();
        expect(latest?.image?.transform?.scale, closeTo(5.0, 0.01));

        // Direct drag right (+dx) -> positionX INCREASES
        final workspace = find.byType(BannerCropImage).first;
        await tester.ensureVisible(workspace);
        await tester.pumpAndSettle();
        final center = tester.getCenter(workspace);
        await tester.timedDragFrom(center, const Offset(100, 0), const Duration(milliseconds: 200));
        await tester.pump();
        final afterRight = latest!.image!.transform!;
        expect(afterRight.positionX, greaterThan(50.0));

        // Direct drag left (-dx) -> positionX DECREASES
        await tester.timedDragFrom(center, const Offset(-160, 0), const Duration(milliseconds: 200));
        await tester.pump();
        final afterLeft = latest!.image!.transform!;
        expect(afterLeft.positionX, lessThan(afterRight.positionX));

        // Direct nudge down (+dy) -> positionY INCREASES; nudge up (-dy) -> positionY DECREASES
        final nudgeDown = find.byTooltip('Geser Bawah');
        await tester.ensureVisible(nudgeDown);
        await tester.pumpAndSettle();
        await tester.tap(nudgeDown);
        await tester.pump();
        final afterDown = latest!.image!.transform!;
        expect(afterDown.positionY, greaterThan(50.0));

        final nudgeUp = find.byTooltip('Geser Atas');
        await tester.tap(nudgeUp);
        await tester.tap(nudgeUp);
        await tester.pump();
        final afterUp = latest!.image!.transform!;
        expect(afterUp.positionY, lessThan(afterDown.positionY));

        // Reset restores (1.0, 50.0, 50.0) without deleting image URL
        final resetFinder = find.text('Reset');
        await tester.ensureVisible(resetFinder);
        await tester.pumpAndSettle();
        await tester.tap(resetFinder);
        await tester.pump();
        expect(latest?.image?.url, '/api/v1/community/images/sample.png');
        expect(latest?.image?.transform?.scale, closeTo(1.0, 0.01));
        expect(latest?.image?.transform?.positionX, closeTo(50.0, 0.1));
        expect(latest?.image?.transform?.positionY, closeTo(50.0, 0.1));
      },
    );

    testWidgets(
      'AnnouncementFormScreen Back button shows confirmation when dirty, keeps data on Tetap di Halaman, and pops on Ya, Batalkan',
      (tester) async {
        final router = GoRouter(
          initialLocation: '/home/pengumuman',
          routes: [
            GoRoute(
              path: '/home/pengumuman',
              builder: (ctx, _) => Scaffold(
                body: Center(
                  child: ElevatedButton(
                    onPressed: () => ctx.push('/home/pengumuman/create'),
                    child: const Text('PENGUMUMAN_LIST'),
                  ),
                ),
              ),
              routes: [
                GoRoute(
                  path: 'create',
                  onExit: FormNavigationGuard.onRouteExit,
                  builder: (_, _) => const AnnouncementFormScreen(),
                ),
              ],
            ),
          ],
        );

        await tester.pumpWidget(
          ProviderScope(
            child: MaterialApp.router(routerConfig: router),
          ),
        );
        await tester.pumpAndSettle();

        await tester.tap(find.text('PENGUMUMAN_LIST'));
        await tester.pumpAndSettle();

        expect(find.byType(AnnouncementFormScreen), findsOneWidget);

        // Make form dirty by typing a title
        await tester.enterText(find.byType(TextField).first, 'Kerja Bakti Minggu');
        await tester.pump();

        // Tap AppBar Back button -> confirmation dialog appears
        await tester.tap(find.byIcon(Icons.arrow_back));
        await tester.pumpAndSettle();

        expect(find.text('Apakah Anda yakin ingin membatalkan?'), findsOneWidget);

        // Choose Tetap di Halaman -> stays on form and preserves input
        await tester.tap(find.text('Tetap di Halaman'));
        await tester.pumpAndSettle();
        expect(find.byType(AnnouncementFormScreen), findsOneWidget);
        expect(find.text('Kerja Bakti Minggu'), findsOneWidget);

        // Tap Back again and confirm cancellation -> returns to list
        await tester.tap(find.byIcon(Icons.arrow_back));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Ya, Batalkan'));
        await tester.pumpAndSettle();

        expect(find.text('PENGUMUMAN_LIST'), findsOneWidget);
      },
    );
  });
}
