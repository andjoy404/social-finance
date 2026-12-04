import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_map/flutter_map.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/features/security/data/gps_location_service.dart';
import 'package:social_finance/features/security/data/security_api_client.dart';
import 'package:social_finance/features/security/data/security_models.dart';
import 'package:social_finance/features/security/presentation/providers/security_providers.dart';
import 'package:social_finance/features/security/presentation/screens/security_absen_screen.dart';
import 'package:social_finance/features/security/presentation/widgets/attendance_method_settings_section.dart';
import 'package:social_finance/features/security/presentation/widgets/gps_location_map_preview.dart';

// 1x1 transparent PNG bytes so flutter_map TileLayer renders cleanly offline in tests.
final Uint8List _transparentPng = Uint8List.fromList(<int>[
  0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D,
  0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
  0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4, 0x89, 0x00, 0x00, 0x00,
  0x0A, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00,
  0x05, 0x00, 0x01, 0x0D, 0x0A, 0x2D, 0xB4, 0x00, 0x00, 0x00, 0x00, 0x49,
  0x45, 0x4E, 0x44, 0xAE, 0x42, 0x60, 0x82,
]);

class _FakeTileProvider extends TileProvider {
  @override
  ImageProvider getImage(TileCoordinates coordinates, TileLayer options) {
    return MemoryImage(_transparentPng);
  }
}

class _FakeGpsService implements GpsLocationService {
  GpsPositionSnapshot? position;
  GpsLocationException? error;

  @override
  Future<GpsPositionSnapshot> getCurrentPosition({
    Duration timeout = const Duration(seconds: 15),
  }) async {
    if (error != null) throw error!;
    return position ??
        GpsPositionSnapshot(
          latitude: -6.201234,
          longitude: 106.817890,
          accuracyMeters: 6.0,
          capturedAt: DateTime.now().toUtc(),
        );
  }

  @override
  Future<bool> openAppSettings() async => true;

  @override
  Future<bool> openLocationSettings() async => true;
}

class _FakeManagerApiClient extends SecurityApiClient {
  AttendanceMethodConfig settings;
  List<SecurityGpsLocation> locations;
  int createCalls = 0;
  double? lastCreatedLat;
  double? lastCreatedLon;
  int? lastCreatedRadius;

  _FakeManagerApiClient({
    required this.settings,
    required this.locations,
  }) : super(ApiClient(baseUrl: 'http://test.local'));

  @override
  Future<AttendanceMethodConfig> fetchAttendanceSettings() async => settings;

  @override
  Future<List<SecurityGpsLocation>> listGpsLocations({
    bool activeOnly = false,
  }) async {
    if (activeOnly) {
      return locations.where((l) => l.isActive).toList();
    }
    return locations;
  }

  @override
  Future<SecurityGpsLocation> createGpsLocation({
    required String name,
    required double latitude,
    required double longitude,
    required int radiusMeters,
    bool isActive = true,
  }) async {
    createCalls++;
    lastCreatedLat = latitude;
    lastCreatedLon = longitude;
    lastCreatedRadius = radiusMeters;
    final created = SecurityGpsLocation(
      id: 'loc-$createCalls',
      rtId: settings.rtId,
      name: name,
      latitude: latitude,
      longitude: longitude,
      radiusMeters: radiusMeters,
      isActive: isActive,
    );
    locations = [...locations, created];
    return created;
  }

  @override
  Future<List<ShiftSwap>> listSwaps({String? status}) async => const [];

  @override
  Future<List<AttendanceCorrection>> listCorrections({
    String? officerUserId,
    String? status,
  }) async => const [];

  @override
  Future<OfficerAttendanceOverview> fetchMyAttendanceOverview() async {
    return OfficerAttendanceOverview(
      serverTime: DateTime(2026, 12, 5, 8, 5),
      timezone: 'Asia/Jakarta',
      currentSchedule: SecuritySchedule(
        id: 'sched-1',
        rtId: settings.rtId,
        userId: 'user-1',
        officerName: 'Petugas Satu',
        membershipId: 'mem-1',
        shiftConfigId: 'shift-1',
        shiftVersion: 1,
        shiftDate: '2026-12-05',
        shiftName: 'Shift Pagi',
        startTime: '08:00',
        endTime: '16:00',
        crossesMidnight: false,
        latenessToleranceMinutes: 15,
        status: 'scheduled',
      ),
      currentRecord: null,
      upcomingShifts: const [],
      recentHistory: const [],
      occurrences: const [],
    );
  }
}

void main() {
  group('GpsLocationMapPreview — Reusable Widget', () {
    testWidgets('shows empty state without dummy coordinates when none provided', (
      tester,
    ) async {
      await tester.pumpWidget(
        const MaterialApp(
          home: Scaffold(
            body: GpsLocationMapPreview(),
          ),
        ),
      );
      expect(find.byKey(const Key('gps_map_empty_state')), findsOneWidget);
      expect(find.byKey(const Key('gps_location_map_preview')), findsNothing);
    });

    testWidgets('shows loading state and error state clearly', (tester) async {
      await tester.pumpWidget(
        const MaterialApp(
          home: Scaffold(
            body: GpsLocationMapPreview(isLoading: true),
          ),
        ),
      );
      expect(find.byKey(const Key('gps_map_loading_state')), findsOneWidget);

      await tester.pumpWidget(
        const MaterialApp(
          home: Scaffold(
            body: GpsLocationMapPreview(
              errorMessage: 'Izin lokasi ditolak.',
            ),
          ),
        ),
      );
      expect(find.text('Izin lokasi ditolak.'), findsOneWidget);
    });

    testWidgets(
      'renders marker, radius circle, coordinate label, updates on change, and opens Google Maps URI',
      (tester) async {
        Uri? launchedUri;
        await tester.pumpWidget(
          MaterialApp(
            theme: ThemeData.dark(),
            home: Scaffold(
              body: GpsLocationMapPreview(
                tileProvider: _FakeTileProvider(),
                referenceLocations: const [
                  GpsMapReferenceLocation(
                    id: 'pos-1',
                    name: 'Pos Utama',
                    latitude: -6.200000,
                    longitude: 106.816666,
                    radiusMeters: 75,
                    isMatched: true,
                  ),
                ],
                onOpenGoogleMaps: (uri) async {
                  launchedUri = uri;
                  return true;
                },
              ),
            ),
          ),
        );
        await tester.pump();

        expect(find.byKey(const Key('gps_location_map_preview')), findsOneWidget);
        expect(find.byKey(const Key('gps_map_location_marker_pos-1')), findsOneWidget);
        expect(find.text('-6.200000, 106.816666'), findsOneWidget);

        final circleLayer = tester.widget<CircleLayer>(find.byType(CircleLayer));
        expect(circleLayer.circles.length, equals(1));
        expect(circleLayer.circles.first.radius, equals(75.0));
        expect(circleLayer.circles.first.useRadiusInMeter, isTrue);

        await tester.tap(find.byKey(const Key('gps_map_open_google_maps_button')));
        await tester.pump();
        expect(
          launchedUri.toString(),
          equals('https://www.google.com/maps/search/?api=1&query=-6.200000,106.816666'),
        );

        // Update coordinate & radius dynamically
        await tester.pumpWidget(
          MaterialApp(
            theme: ThemeData.dark(),
            home: Scaffold(
              body: GpsLocationMapPreview(
                tileProvider: _FakeTileProvider(),
                referenceLocations: const [
                  GpsMapReferenceLocation(
                    id: 'pos-1',
                    name: 'Pos Utama',
                    latitude: -6.210000,
                    longitude: 106.820000,
                    radiusMeters: 150,
                    isMatched: true,
                  ),
                ],
              ),
            ),
          ),
        );
        await tester.pump();
        expect(find.text('-6.210000, 106.820000'), findsOneWidget);
        final updatedCircleLayer = tester.widget<CircleLayer>(
          find.byType(CircleLayer),
        );
        expect(updatedCircleLayer.circles.first.radius, equals(150.0));
      },
    );

    testWidgets(
      'renders distinct device marker and multiple RT location markers + circles, and handles tile failure non-blockingly',
      (tester) async {
        await tester.pumpWidget(
          MaterialApp(
            home: Scaffold(
              body: GpsLocationMapPreview(
                tileProvider: _FakeTileProvider(),
                initialTileError: true,
                devicePosition: const GpsMapDevicePoint(
                  latitude: -6.200100,
                  longitude: 106.816700,
                  accuracyMeters: 5.5,
                  isInsideRadius: true,
                ),
                referenceLocations: const [
                  GpsMapReferenceLocation(
                    id: 'loc-a',
                    name: 'Pos Utama',
                    latitude: -6.200000,
                    longitude: 106.816666,
                    radiusMeters: 50,
                    isMatched: true,
                  ),
                  GpsMapReferenceLocation(
                    id: 'loc-b',
                    name: 'Pos Gerbang',
                    latitude: -6.201500,
                    longitude: 106.818000,
                    radiusMeters: 80,
                    isMatched: false,
                  ),
                ],
              ),
            ),
          ),
        );
        await tester.pump();

        expect(find.byKey(const Key('gps_map_device_marker')), findsOneWidget);
        expect(find.byKey(const Key('gps_map_location_marker_loc-a')), findsOneWidget);
        expect(find.byKey(const Key('gps_map_location_marker_loc-b')), findsOneWidget);
        expect(find.byKey(const Key('gps_map_tile_error_banner')), findsOneWidget);
        expect(find.text('-6.200100, 106.816700'), findsOneWidget);
        expect(find.byKey(const Key('gps_map_open_google_maps_button')), findsOneWidget);

        final circleLayer = tester.widget<CircleLayer>(find.byType(CircleLayer));
        expect(circleLayer.circles.length, equals(2));
      },
    );
  });

  group('Manager Add GPS Location Dialog & Officer GPS Screen Integration', () {
    testWidgets(
      'Manager dialog shows preview after Gunakan Lokasi Saat Ini and saves coordinates without regression',
      (tester) async {
        final api = _FakeManagerApiClient(
          settings: const AttendanceMethodConfig(
            rtId: 'rt-1',
            activeMethod: 'gps',
            maxGpsAccuracyMeters: 10,
          ),
          locations: const [],
        );
        final gps = _FakeGpsService()
          ..position = GpsPositionSnapshot(
            latitude: -6.202500,
            longitude: 106.819500,
            accuracyMeters: 5.0,
            capturedAt: DateTime.now().toUtc(),
          );

        await tester.pumpWidget(
          ProviderScope(
            overrides: [
              securityApiClientProvider.overrideWithValue(api),
              gpsLocationServiceProvider.overrideWithValue(gps),
            ],
            child: const MaterialApp(
              home: Scaffold(
                body: SingleChildScrollView(
                  child: AttendanceMethodSettingsSection(),
                ),
              ),
            ),
          ),
        );
        await tester.pumpAndSettle();

        // Open Add Location dialog
        await tester.tap(find.text('Tambah'));
        await tester.pumpAndSettle();

        // Initially no coordinates -> empty map state
        expect(find.byKey(const Key('gps_map_empty_state')), findsOneWidget);

        // Fill name & tap Gunakan Lokasi Saat Ini
        await tester.enterText(
          find.byKey(const Key('gps_loc_name_field')),
          'Pos Barat',
        );
        await tester.tap(find.byKey(const Key('gps_loc_use_current_button')));
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 100));

        // Preview appears with actual GPS coordinates & open Google Maps button
        expect(find.byKey(const Key('gps_location_map_preview')), findsOneWidget);
        expect(find.text('-6.202500, 106.819500'), findsOneWidget);
        expect(find.byKey(const Key('gps_map_open_google_maps_button')), findsOneWidget);

        // Update radius -> preview circle updates
        await tester.ensureVisible(
          find.byKey(const Key('gps_loc_radius_field')),
        );
        await tester.enterText(
          find.byKey(const Key('gps_loc_radius_field')),
          '120',
        );
        await tester.pump();
        final circleLayer = tester.widget<CircleLayer>(find.byType(CircleLayer));
        expect(circleLayer.circles.first.radius, equals(120.0));

        // Save location -> API called with actual GPS coordinates & radius
        await tester.ensureVisible(
          find.byKey(const Key('gps_loc_save_button')),
        );
        await tester.tap(find.byKey(const Key('gps_loc_save_button')));
        await tester.pumpAndSettle();
        expect(api.createCalls, equals(1));
        expect(api.lastCreatedLat, closeTo(-6.2025, 0.0001));
        expect(api.lastCreatedLon, closeTo(106.8195, 0.0001));
        expect(api.lastCreatedRadius, equals(120));
      },
    );

    testWidgets(
      'Officer GPS Attendance screen shows map preview with device + active RT locations and updates on Perbarui GPS',
      (tester) async {
        final api = _FakeManagerApiClient(
          settings: const AttendanceMethodConfig(
            rtId: 'rt-1',
            activeMethod: 'gps',
            maxGpsAccuracyMeters: 10,
          ),
          locations: const [
            SecurityGpsLocation(
              id: 'pos-1',
              rtId: 'rt-1',
              name: 'Pos Utama',
              latitude: -6.200000,
              longitude: 106.816666,
              radiusMeters: 50,
              isActive: true,
            ),
            SecurityGpsLocation(
              id: 'pos-2',
              rtId: 'rt-1',
              name: 'Pos Selatan',
              latitude: -6.200800,
              longitude: 106.817000,
              radiusMeters: 60,
              isActive: true,
            ),
          ],
        );
        final gps = _FakeGpsService()
          ..position = GpsPositionSnapshot(
            latitude: -6.200050,
            longitude: 106.816680,
            accuracyMeters: 5.0,
            capturedAt: DateTime.now().toUtc(),
          );

        await tester.pumpWidget(
          ProviderScope(
            overrides: [
              securityApiClientProvider.overrideWithValue(api),
              gpsLocationServiceProvider.overrideWithValue(gps),
            ],
            child: const MaterialApp(home: SecurityAbsenScreen()),
          ),
        );
        await tester.pumpAndSettle();

        expect(find.byKey(const Key('gps_location_map_preview')), findsOneWidget);
        expect(find.byKey(const Key('gps_map_device_marker')), findsOneWidget);
        expect(find.byKey(const Key('gps_map_location_marker_pos-1')), findsOneWidget);
        expect(find.byKey(const Key('gps_map_location_marker_pos-2')), findsOneWidget);
        expect(find.text('-6.200050, 106.816680'), findsOneWidget);

        // Update GPS position and press Perbarui GPS
        gps.position = GpsPositionSnapshot(
          latitude: -6.200790,
          longitude: 106.817010,
          accuracyMeters: 4.5,
          capturedAt: DateTime.now().toUtc(),
        );
        await tester.tap(find.text('Perbarui GPS'));
        await tester.pumpAndSettle();
        expect(find.text('-6.200790, 106.817010'), findsOneWidget);
      },
    );
  });
}
