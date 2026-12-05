import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_map/flutter_map.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/core/navigators/form_navigation_guard.dart';
import 'package:social_finance/core/theme/app_colors.dart';
import 'package:social_finance/core/theme/app_spacing.dart';
import 'package:social_finance/core/widgets/app_button.dart';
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

  group('Back Navigation & Unsaved Changes Warning (Tambah & Ubah Lokasi GPS)', () {
    setUp(() {
      FormNavigationGuard.resetForTesting();
    });

    testWidgets(
      'Tambah mode: clean Back closes immediately; dirty Back shows warning with Tetap di Form & Keluar Tanpa Menyimpan; reverting to initial clears dirty',
      (tester) async {
        final api = _FakeManagerApiClient(
          settings: const AttendanceMethodConfig(
            rtId: 'rt-1',
            activeMethod: 'gps',
            maxGpsAccuracyMeters: 10,
          ),
          locations: const [],
        );
        final gps = _FakeGpsService();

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

        // 1. Open Tambah -> Back without changes closes immediately without warning
        await tester.tap(find.text('Tambah'));
        await tester.pumpAndSettle();
        expect(find.text('Tambah Lokasi GPS'), findsOneWidget);

        await tester.binding.handlePopRoute();
        await tester.pumpAndSettle();
        expect(find.text('Tambah Lokasi GPS'), findsNothing);
        expect(find.text('Tetap di Form'), findsNothing);

        // 2. Open Tambah -> edit name -> Back shows warning
        await tester.tap(find.text('Tambah'));
        await tester.pumpAndSettle();
        await tester.enterText(
          find.byKey(const Key('gps_loc_name_field')),
          'Pos Baru',
        );
        await tester.pump();

        await tester.binding.handlePopRoute();
        await tester.pumpAndSettle();
        expect(find.text('Buang perubahan lokasi GPS?'), findsOneWidget);
        expect(find.text('Tetap di Form'), findsOneWidget);
        expect(find.text('Keluar Tanpa Menyimpan'), findsOneWidget);

        // 3. Tap Tetap di Form -> warning closes, input preserved
        await tester.tap(find.text('Tetap di Form'));
        await tester.pumpAndSettle();
        expect(find.text('Tambah Lokasi GPS'), findsOneWidget);
        expect(
          tester
              .widget<TextField>(find.byKey(const Key('gps_loc_name_field')))
              .controller!
              .text,
          equals('Pos Baru'),
        );

        // 4. Revert name back to initial empty string -> Back closes without warning
        await tester.enterText(find.byKey(const Key('gps_loc_name_field')), '');
        await tester.pump();
        await tester.binding.handlePopRoute();
        await tester.pumpAndSettle();
        expect(find.text('Tambah Lokasi GPS'), findsNothing);
        expect(find.text('Tetap di Form'), findsNothing);

        // 5. Open Tambah -> edit radius -> Back -> Keluar Tanpa Menyimpan closes form without saving
        await tester.tap(find.text('Tambah'));
        await tester.pumpAndSettle();
        await tester.enterText(
          find.byKey(const Key('gps_loc_radius_field')),
          '150',
        );
        await tester.pump();
        await tester.binding.handlePopRoute();
        await tester.pumpAndSettle();
        expect(find.text('Keluar Tanpa Menyimpan'), findsOneWidget);

        await tester.tap(find.text('Keluar Tanpa Menyimpan'));
        await tester.pumpAndSettle();
        expect(find.text('Tambah Lokasi GPS'), findsNothing);
        expect(api.createCalls, equals(0));
      },
    );

    testWidgets(
      'Ubah mode: compares against initial values; reverting clears dirty; saving exits without warning',
      (tester) async {
        final api = _FakeManagerApiClient(
          settings: const AttendanceMethodConfig(
            rtId: 'rt-1',
            activeMethod: 'gps',
            maxGpsAccuracyMeters: 10,
          ),
          locations: const [
            SecurityGpsLocation(
              id: 'loc-1',
              rtId: 'rt-1',
              name: 'Pos Utama',
              latitude: -6.200000,
              longitude: 106.816666,
              radiusMeters: 60,
              isActive: true,
            ),
          ],
        );
        final gps = _FakeGpsService();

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

        // Open Ubah dialog
        await tester.tap(find.byIcon(Icons.edit));
        await tester.pumpAndSettle();
        expect(find.text('Ubah Lokasi GPS'), findsOneWidget);

        // Modify radius -> Back triggers warning
        await tester.enterText(
          find.byKey(const Key('gps_loc_radius_field')),
          '95',
        );
        await tester.pump();
        await tester.binding.handlePopRoute();
        await tester.pumpAndSettle();
        expect(find.text('Tetap di Form'), findsOneWidget);

        await tester.tap(find.text('Tetap di Form'));
        await tester.pumpAndSettle();

        // Revert radius back to initial 60 -> Back closes cleanly without warning
        await tester.enterText(
          find.byKey(const Key('gps_loc_radius_field')),
          '60',
        );
        await tester.pump();
        await tester.binding.handlePopRoute();
        await tester.pumpAndSettle();
        expect(find.text('Ubah Lokasi GPS'), findsNothing);
        expect(find.text('Tetap di Form'), findsNothing);
      },
    );
  });

  group('Map Tap-to-Pick Location & 3-Way Synchronization', () {
    testWidgets(
      'Tapping OpenStreetMap updates lat/lon, marker, preserves radius, syncs with manual input & GPS, and rejects invalid coords',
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
            latitude: -6.205555,
            longitude: 106.822222,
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

        await tester.tap(find.text('Tambah'));
        await tester.pumpAndSettle();

        // Set custom radius 175 before tapping map
        await tester.enterText(
          find.byKey(const Key('gps_loc_name_field')),
          'Pos Ketuk Peta',
        );
        await tester.enterText(
          find.byKey(const Key('gps_loc_radius_field')),
          '175',
        );
        await tester.pump();

        // Tap directly on FlutterMap canvas to pick coordinates
        final mapFinder = find.byType(FlutterMap);
        await tester.ensureVisible(mapFinder);
        await tester.pump();
        await tester.tap(mapFinder);
        // flutter_map waits for double-tap disambiguation (~300ms) before firing onTap.
        await tester.pump(const Duration(milliseconds: 450));
        await tester.pump();

        // Lat/lon fields populated from tap, marker & coordinate label rendered, radius preserved (175)
        final latField = tester.widget<TextField>(
          find.byKey(const Key('gps_loc_lat_field')),
        );
        final lonField = tester.widget<TextField>(
          find.byKey(const Key('gps_loc_lon_field')),
        );
        final radField = tester.widget<TextField>(
          find.byKey(const Key('gps_loc_radius_field')),
        );
        expect(double.tryParse(latField.controller!.text), isNotNull);
        expect(double.tryParse(lonField.controller!.text), isNotNull);
        expect(radField.controller!.text, equals('175'));
        expect(find.byKey(const Key('gps_location_map_preview')), findsOneWidget);
        expect(find.byKey(const Key('gps_map_tap_hint')), findsOneWidget);
        final circleLayer = tester.widget<CircleLayer>(find.byType(CircleLayer));
        expect(circleLayer.circles.first.radius, equals(175.0));

        // Pan gesture on map does not throw
        await tester.drag(mapFinder, const Offset(30, 20));
        await tester.pump();

        // Manual coordinate edit updates preview coordinate label
        await tester.ensureVisible(find.byKey(const Key('gps_loc_lat_field')));
        await tester.enterText(
          find.byKey(const Key('gps_loc_lat_field')),
          '-6.211111',
        );
        await tester.enterText(
          find.byKey(const Key('gps_loc_lon_field')),
          '106.833333',
        );
        await tester.pump();
        expect(find.text('-6.211111, 106.833333'), findsOneWidget);

        // Gunakan Lokasi Saat Ini moves marker to device GPS
        await tester.ensureVisible(
          find.byKey(const Key('gps_loc_use_current_button')),
        );
        await tester.tap(find.byKey(const Key('gps_loc_use_current_button')));
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 100));
        expect(find.text('-6.205555, 106.822222'), findsOneWidget);

        // Invalid coordinates (lat=95) rejected on Save without calling API
        await tester.ensureVisible(find.byKey(const Key('gps_loc_lat_field')));
        await tester.enterText(find.byKey(const Key('gps_loc_lat_field')), '95');
        await tester.pump();
        await tester.ensureVisible(find.byKey(const Key('gps_loc_save_button')));
        await tester.tap(find.byKey(const Key('gps_loc_save_button')));
        await tester.pumpAndSettle();
        expect(api.createCalls, equals(0));
      },
    );
  });

  group('Point 1 & Point 2 Regression — Geographic 10m Radius Centering & Standardized Buttons', () {
    testWidgets(
      '10m radius circle uses geographic meters and marker center dot aligns exactly at circle center (0px offset)',
      (tester) async {
        await tester.pumpWidget(
          MaterialApp(
            home: Scaffold(
              body: SizedBox(
                width: 340,
                child: GpsLocationMapPreview(
                  tileProvider: _FakeTileProvider(),
                  height: 220,
                  referenceLocations: const [
                    GpsMapReferenceLocation(
                      id: 'pos-10m',
                      name: 'Pos 10m',
                      latitude: -6.200000,
                      longitude: 106.816666,
                      radiusMeters: 10,
                      isMatched: true,
                    ),
                  ],
                ),
              ),
            ),
          ),
        );
        await tester.pump();

        final circleLayer = tester.widget<CircleLayer>(find.byType(CircleLayer));
        final markerLayer = tester.widget<MarkerLayer>(find.byType(MarkerLayer));
        expect(circleLayer.circles.length, equals(1));
        expect(markerLayer.markers.length, equals(1));

        final circle = circleLayer.circles.first;
        final marker = markerLayer.markers.first;

        // Geographic meter mode & identical center LatLng
        expect(circle.useRadiusInMeter, isTrue);
        expect(circle.radius, equals(10.0));
        expect(circle.point.latitude, equals(marker.point.latitude));
        expect(circle.point.longitude, equals(marker.point.longitude));
        expect(marker.alignment, equals(Alignment.center));
        expect(computeZoomForRadiusMeters(10), equals(18.5));

        // Rendered center dot must sit at the exact screen center of the map viewport
        final mapCenter = tester.getCenter(find.byType(FlutterMap));
        final dotCenter = tester.getCenter(
          find.byKey(const Key('gps_map_location_center_dot_pos-10m')),
        );
        expect((dotCenter.dx - mapCenter.dx).abs(), lessThan(0.5));
        expect((dotCenter.dy - mapCenter.dy).abs(), lessThan(0.5));

        // Changing radius & coordinates updates circle and marker together
        await tester.pumpWidget(
          MaterialApp(
            home: Scaffold(
              body: SizedBox(
                width: 340,
                child: GpsLocationMapPreview(
                  tileProvider: _FakeTileProvider(),
                  height: 220,
                  referenceLocations: const [
                    GpsMapReferenceLocation(
                      id: 'pos-10m',
                      name: 'Pos 10m',
                      latitude: -6.205000,
                      longitude: 106.820000,
                      radiusMeters: 100,
                      isMatched: true,
                    ),
                  ],
                ),
              ),
            ),
          ),
        );
        await tester.pump();
        final updatedCircle =
            tester.widget<CircleLayer>(find.byType(CircleLayer)).circles.first;
        final updatedMarker =
            tester.widget<MarkerLayer>(find.byType(MarkerLayer)).markers.first;
        expect(updatedCircle.useRadiusInMeter, isTrue);
        expect(updatedCircle.radius, equals(100.0));
        expect(updatedCircle.point.latitude, equals(-6.205000));
        expect(updatedCircle.point.longitude, equals(106.820000));
        expect(updatedCircle.point, equals(updatedMarker.point));
      },
    );

    testWidgets(
      'Batal (solid danger) and Simpan (solid success) buttons are 50:50 Expanded, 48px high, AppSpacing.md apart, Batal left / Simpan right',
      (tester) async {
        final api = _FakeManagerApiClient(
          settings: const AttendanceMethodConfig(
            rtId: 'rt-1',
            activeMethod: 'gps',
            maxGpsAccuracyMeters: 10,
          ),
          locations: const [],
        );
        final gps = _FakeGpsService();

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

        await tester.tap(find.text('Tambah'));
        await tester.pumpAndSettle();

        final cancelFinder = find.byKey(const Key('gps_loc_cancel_button'));
        final saveFinder = find.byKey(const Key('gps_loc_save_button'));
        expect(cancelFinder, findsOneWidget);
        expect(saveFinder, findsOneWidget);

        // Verify solid danger (red) & solid success (green) ElevatedButton styles
        final cancelBtn = tester.widget<ElevatedButton>(cancelFinder);
        final saveBtn = tester.widget<ElevatedButton>(saveFinder);
        expect(
          cancelBtn.style?.backgroundColor?.resolve(<WidgetState>{}),
          equals(AppColors.danger),
        );
        expect(
          cancelBtn.style?.foregroundColor?.resolve(<WidgetState>{}),
          equals(Colors.white),
        );
        expect(
          saveBtn.style?.backgroundColor?.resolve(<WidgetState>{}),
          equals(AppColors.success),
        );
        expect(
          saveBtn.style?.foregroundColor?.resolve(<WidgetState>{}),
          equals(Colors.white),
        );

        // Verify AppButton variants & form size (48px)
        final appButtons = tester.widgetList<AppButton>(find.byType(AppButton)).toList();
        expect(appButtons.length, equals(2));
        expect(appButtons[0].variant, equals(AppButtonVariant.danger));
        expect(appButtons[0].size, equals(AppButtonSize.form));
        expect(appButtons[1].variant, equals(AppButtonVariant.primary));
        expect(appButtons[1].size, equals(AppButtonSize.form));

        // Verify 50:50 equal widths, 48px height, Batal on left, Simpan on right, AppSpacing.md gap
        final cancelRect = tester.getRect(cancelFinder);
        final saveRect = tester.getRect(saveFinder);
        expect(cancelRect.left, lessThan(saveRect.left));
        expect((cancelRect.width - saveRect.width).abs(), lessThan(0.5));
        expect(cancelRect.height, equals(48.0));
        expect(saveRect.height, equals(48.0));
        expect(
          (saveRect.left - cancelRect.right - AppSpacing.md).abs(),
          lessThan(0.5),
        );
      },
    );

    testWidgets(
      'Officer multi-location preview selects matched Lokasi 2 (radius 30m) even when outside nearer Lokasi 1 (radius 10m), and distinguishes accuracy error from radius',
      (tester) async {
        final api = _FakeManagerApiClient(
          settings: const AttendanceMethodConfig(
            rtId: 'rt-1',
            activeMethod: 'gps',
            maxGpsAccuracyMeters: 10,
          ),
          locations: const [
            SecurityGpsLocation(
              id: 'loc-1',
              rtId: 'rt-1',
              name: 'Lokasi 1',
              latitude: -6.200000,
              longitude: 106.816666,
              radiusMeters: 10,
              isActive: true,
            ),
            SecurityGpsLocation(
              id: 'loc-2',
              rtId: 'rt-1',
              name: 'Lokasi 2',
              latitude: -6.200250,
              longitude: 106.816666,
              radiusMeters: 30,
              isActive: true,
            ),
          ],
        );
        // Position is ~12.2m south of Lokasi 1 (OUTSIDE 10m) and ~15.6m north of Lokasi 2 (INSIDE 30m).
        final gps = _FakeGpsService()
          ..position = GpsPositionSnapshot(
            latitude: -6.200110,
            longitude: 106.816666,
            accuracyMeters: 6.0,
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

        expect(find.textContaining('Dalam radius Lokasi 2'), findsOneWidget);
        expect(find.textContaining('Dalam radius Lokasi 1'), findsNothing);

        // Accuracy 15m at Lokasi 1 center (-6.200000) while Lokasi 2 is >30m away ->
        // only inside Lokasi 1 (radius 10m), where 15m > MAX(10, 10)=10m -> rejected!
        api.locations = const [
          SecurityGpsLocation(
            id: 'loc-1',
            rtId: 'rt-1',
            name: 'Lokasi 1',
            latitude: -6.200000,
            longitude: 106.816666,
            radiusMeters: 10,
            isActive: true,
          ),
          SecurityGpsLocation(
            id: 'loc-2',
            rtId: 'rt-1',
            name: 'Lokasi 2',
            latitude: -6.201000,
            longitude: 106.816666,
            radiusMeters: 20,
            isActive: true,
          ),
        ];
        // Reload screen with disjoint Lokasi 1 (10m) & Lokasi 2 (20m)
        gps.position = GpsPositionSnapshot(
          latitude: -6.200000,
          longitude: 106.816666,
          accuracyMeters: 15.0,
          capturedAt: DateTime.now().toUtc(),
        );
        await tester.pumpWidget(
          ProviderScope(
            key: const Key('disjoint_multi_loc_scope'),
            overrides: [
              securityApiClientProvider.overrideWithValue(api),
              gpsLocationServiceProvider.overrideWithValue(gps),
            ],
            child: const MaterialApp(home: SecurityAbsenScreen()),
          ),
        );
        await tester.pumpAndSettle();

        await tester.ensureVisible(
          find.byKey(const Key('gps_attendance_action_button')),
        );
        await tester.pumpAndSettle();
        await tester.tap(find.byKey(const Key('gps_attendance_action_button')));
        await tester.pumpAndSettle();

        expect(
          find.textContaining('batas maksimal untuk Lokasi 1 adalah 10 m'),
          findsOneWidget,
        );

        // Accuracy 15m inside Lokasi 2 (radius 20m) satisfies MAX(10, 20)=20m -> preview shows Dalam radius Lokasi 2
        gps.position = GpsPositionSnapshot(
          latitude: -6.201000,
          longitude: 106.816666,
          accuracyMeters: 15.0,
          capturedAt: DateTime.now().toUtc(),
        );
        await tester.drag(find.byType(ListView).first, const Offset(0, 300));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Perbarui GPS'));
        await tester.pumpAndSettle();

        expect(find.textContaining('Dalam radius Lokasi 2'), findsOneWidget);
        expect(find.textContaining('batas efektif ≤ 20 m'), findsOneWidget);
      },
    );
  });
}
