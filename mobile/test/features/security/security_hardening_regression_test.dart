import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/features/security/data/gps_location_service.dart';
import 'package:social_finance/features/security/data/security_models.dart';
import 'package:social_finance/features/security/presentation/widgets/security_dialog_action_row.dart';

void main() {
  group('Task 1 — Uniform Batal & Simpan Action Row', () {
    testWidgets(
      'Batal (left) and Simpan (right) have identical width and height',
      (tester) async {
        await tester.pumpWidget(
          MaterialApp(
            home: Scaffold(
              body: Center(
                child: SizedBox(
                  width: 320,
                  child: SecurityDialogActionRow(
                    cancelKey: const Key('test_cancel'),
                    submitKey: const Key('test_save'),
                    onCancel: () {},
                    onSubmit: () {},
                  ),
                ),
              ),
            ),
          ),
        );

        final cancelRect = tester.getRect(find.byKey(const Key('test_cancel')));
        final saveRect = tester.getRect(find.byKey(const Key('test_save')));

        expect(cancelRect.left, lessThan(saveRect.left));
        expect((cancelRect.width - saveRect.width).abs(), lessThan(0.5));
        expect((cancelRect.height - saveRect.height).abs(), lessThan(0.5));
      },
    );
  });

  group('Task 3 — GPS Radius Evaluation, Stale/Race Protection & Live Stream', () {
    final posUtama = SecurityGpsLocation(
      id: 'loc-1',
      rtId: 'rt-1',
      name: 'Pos Utama',
      latitude: -6.200000,
      longitude: 106.816666,
      radiusMeters: 50,
      isActive: true,
    );

    test('valid coordinates inside, outside, and exact boundary of radius', () {
      final now = DateTime.utc(2026, 12, 9, 11, 45, 0);

      // Inside radius (0 m)
      final inside = evaluateGpsRadiusStatus(
        snapshot: GpsPositionSnapshot(
          latitude: -6.200000,
          longitude: 106.816666,
          accuracyMeters: 8.0,
          capturedAt: now,
        ),
        locations: [posUtama],
        maxGpsAccuracyMeters: 10,
        now: now,
      );
      expect(inside.state, GpsRadiusState.inside);
      expect(inside.isInsideValidRadius, isTrue);

      // Outside radius (~111 m north)
      final outside = evaluateGpsRadiusStatus(
        snapshot: GpsPositionSnapshot(
          latitude: -6.199000,
          longitude: 106.816666,
          accuracyMeters: 8.0,
          capturedAt: now,
        ),
        locations: [posUtama],
        maxGpsAccuracyMeters: 10,
        now: now,
      );
      expect(outside.state, GpsRadiusState.outside);
      expect(outside.isInsideValidRadius, isFalse);

      // Exact boundary (~49.9 m north, within 50 m)
      final boundary = evaluateGpsRadiusStatus(
        snapshot: GpsPositionSnapshot(
          latitude: -6.199552,
          longitude: 106.816666,
          accuracyMeters: 10.0,
          capturedAt: now,
        ),
        locations: [posUtama],
        maxGpsAccuracyMeters: 10,
        now: now,
      );
      expect(boundary.state, GpsRadiusState.inside);
    });

    test(
      'rejects poor GPS accuracy, stale fixes, and mock/invalid coordinates',
      () {
        final now = DateTime.utc(2026, 12, 9, 11, 45, 0);

        // Poor accuracy (80m > effective limit max(10, 50)=50m)
        final poorAcc = evaluateGpsRadiusStatus(
          snapshot: GpsPositionSnapshot(
            latitude: -6.200000,
            longitude: 106.816666,
            accuracyMeters: 80.0,
            capturedAt: now,
          ),
          locations: [posUtama],
          maxGpsAccuracyMeters: 10,
          now: now,
        );
        expect(poorAcc.state, GpsRadiusState.accuracyTooLow);
        expect(poorAcc.isInsideValidRadius, isFalse);

        // Stale fix (> 30s old)
        final stale = evaluateGpsRadiusStatus(
          snapshot: GpsPositionSnapshot(
            latitude: -6.200000,
            longitude: 106.816666,
            accuracyMeters: 5.0,
            capturedAt: now.subtract(const Duration(seconds: 45)),
          ),
          locations: [posUtama],
          maxGpsAccuracyMeters: 10,
          now: now,
        );
        expect(stale.state, GpsRadiusState.stale);

        // Mock location rejected
        final mocked = evaluateGpsRadiusStatus(
          snapshot: GpsPositionSnapshot(
            latitude: -6.200000,
            longitude: 106.816666,
            accuracyMeters: 5.0,
            capturedAt: now,
            isMocked: true,
          ),
          locations: [posUtama],
          maxGpsAccuracyMeters: 10,
          now: now,
        );
        expect(mocked.state, GpsRadiusState.invalidFix);
      },
    );

    test(
      'older GPS fix NEVER overwrites newer GPS fix (race condition protection)',
      () {
        final t1 = DateTime.utc(2026, 12, 9, 11, 45, 0);
        final t2 = DateTime.utc(2026, 12, 9, 11, 45, 5);

        final newerInside = GpsPositionSnapshot(
          latitude: -6.200000,
          longitude: 106.816666,
          accuracyMeters: 6.0,
          capturedAt: t2,
        );
        final olderOutside = GpsPositionSnapshot(
          latitude: -6.198000,
          longitude: 106.816666,
          accuracyMeters: 25.0,
          capturedAt: t1,
        );

        expect(isAcceptableGpsUpdate(newerInside, olderOutside), isFalse);
        expect(isAcceptableGpsUpdate(olderOutside, newerInside), isTrue);
      },
    );

    test(
      'stream transitions automatically from outside to inside without manual refresh',
      () async {
        final controller = StreamController<GpsPositionSnapshot>();
        final now = DateTime.utc(2026, 12, 9, 11, 45, 0);
        GpsPositionSnapshot? current;
        final observedStates = <GpsRadiusState>[];

        final sub = controller.stream.listen((snap) {
          if (isAcceptableGpsUpdate(current, snap)) {
            current = snap;
            observedStates.add(
              evaluateGpsRadiusStatus(
                snapshot: current,
                locations: [posUtama],
                maxGpsAccuracyMeters: 10,
                now: now.add(const Duration(seconds: 4)),
              ).state,
            );
          }
        });

        // 1. Initial coarse fix outside radius
        controller.add(
          GpsPositionSnapshot(
            latitude: -6.199000,
            longitude: 106.816666,
            accuracyMeters: 30.0,
            capturedAt: now,
          ),
        );
        // 2. Refined satellite fix inside radius 3s later
        controller.add(
          GpsPositionSnapshot(
            latitude: -6.200000,
            longitude: 106.816666,
            accuracyMeters: 6.0,
            capturedAt: now.add(const Duration(seconds: 3)),
          ),
        );
        // 3. Stale out-of-order fix arriving late (must be ignored!)
        controller.add(
          GpsPositionSnapshot(
            latitude: -6.198500,
            longitude: 106.816666,
            accuracyMeters: 40.0,
            capturedAt: now.add(const Duration(seconds: 1)),
          ),
        );

        await Future<void>.delayed(const Duration(milliseconds: 20));
        await sub.cancel();
        await controller.close();

        expect(observedStates, [GpsRadiusState.outside, GpsRadiusState.inside]);
      },
    );
  });
}
