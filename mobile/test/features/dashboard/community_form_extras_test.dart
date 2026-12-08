import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/features/dashboard/data/models/community_models.dart';
import 'package:social_finance/features/dashboard/presentation/widgets/community_form_extras.dart';
import 'package:social_finance/features/security/data/gps_location_service.dart';

class _FakeGpsService implements GpsLocationService {
  int callCount = 0;
  bool openedLocationSettings = false;
  bool openedAppSettings = false;
  GpsPositionSnapshot? nextPosition;
  GpsLocationException? nextError;

  @override
  Future<GpsPositionSnapshot> getCurrentPosition({
    Duration timeout = const Duration(seconds: 15),
  }) async {
    callCount++;
    if (nextError != null) throw nextError!;
    return nextPosition ??
        GpsPositionSnapshot(
          latitude: -6.2088,
          longitude: 106.8456,
          accuracyMeters: 12.0,
          capturedAt: DateTime.utc(2026, 12, 8),
        );
  }

  @override
  Future<bool> openLocationSettings() async {
    openedLocationSettings = true;
    return true;
  }

  @override
  Future<bool> openAppSettings() async {
    openedAppSettings = true;
    return true;
  }
}

void main() {
  group('Community models serialization & legacy compatibility', () {
    test('parses legacy Activity & Announcement without GPS or links', () {
      final act = CommunityActivity.fromJson({
        'id': 'a1',
        'rt_id': 'rt1',
        'title': 'Kerja Bakti Lama',
        'description': 'Deskripsi lama',
        'location': 'Balai Warga',
        'starts_at': '2026-12-20T08:00:00Z',
        'status': 'upcoming',
        'publication_status': 'published',
        'created_at': '2026-12-01T00:00:00Z',
        'updated_at': '2026-12-01T00:00:00Z',
      });
      expect(act.locationLatitude, isNull);
      expect(act.locationLongitude, isNull);
      expect(act.locationAddress, isNull);
      expect(act.additionalLinks, isEmpty);

      final ann = CommunityAnnouncement.fromJson({
        'id': 'n1',
        'rt_id': 'rt1',
        'title': 'Pengumuman Lama',
        'body': 'Isi lama',
        'priority': 1,
        'display_order': 0,
        'status': 'active',
        'created_at': '2026-12-01T00:00:00Z',
        'updated_at': '2026-12-01T00:00:00Z',
      });
      expect(ann.locationLatitude, isNull);
      expect(ann.locationLongitude, isNull);
      expect(ann.additionalLinks, isEmpty);
    });

    test('parses Activity & Announcement with GPS coordinates and multiple links', () {
      final act = CommunityActivity.fromJson({
        'id': 'a2',
        'rt_id': 'rt1',
        'title': 'Senam Pagi',
        'description': 'Detail',
        'location': 'Lapangan',
        'location_latitude': -6.2088,
        'location_longitude': 106.8456,
        'location_address': 'Lapangan RT 01',
        'additional_links': [
          {'title': 'Pendaftaran Peserta', 'url': 'https://example.com/daftar'},
          {'title': 'Panduan Kegiatan', 'url': 'https://example.com/panduan'},
        ],
        'starts_at': '2026-12-20T08:00:00Z',
        'status': 'upcoming',
        'publication_status': 'published',
        'created_at': '2026-12-01T00:00:00Z',
        'updated_at': '2026-12-01T00:00:00Z',
      });
      expect(act.locationLatitude, -6.2088);
      expect(act.locationLongitude, 106.8456);
      expect(act.locationAddress, 'Lapangan RT 01');
      expect(act.additionalLinks.length, 2);
      expect(act.additionalLinks[0].title, 'Pendaftaran Peserta');
      expect(act.additionalLinks[1].url, 'https://example.com/panduan');
    });

    test('validates additional links properly', () {
      final ok = validateCommunityAdditionalLinks(const [
        CommunityAdditionalLink(title: '  Daftar ', url: ' https://example.com/daftar '),
        CommunityAdditionalLink(title: ' ', url: ' '),
      ]);
      expect(ok.error, isNull);
      expect(ok.links.length, 1);
      expect(ok.links[0].title, 'Daftar');

      final noTitle = validateCommunityAdditionalLinks(const [
        CommunityAdditionalLink(title: '', url: 'https://example.com/x'),
      ]);
      expect(noTitle.error, isNotNull);

      final badScheme = validateCommunityAdditionalLinks(const [
        CommunityAdditionalLink(title: 'Bad', url: 'javascript:alert(1)'),
      ]);
      expect(badScheme.error, isNotNull);
    });
  });

  group('ExpandableDescriptionField widget', () {
    testWidgets('expands, collapses, and preserves multiline content', (tester) async {
      final ctrl = TextEditingController(text: 'Baris 1\nBaris 2\nBaris 3');
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: SingleChildScrollView(
              padding: const EdgeInsets.all(16),
              child: ExpandableDescriptionField(
                controller: ctrl,
                label: 'Deskripsi Kegiatan',
              ),
            ),
          ),
        ),
      );

      TextField field() => tester.widget<TextField>(find.byType(TextField));
      expect(field().minLines, 5);
      expect(find.text('Perbesar Editor'), findsOneWidget);

      await tester.tap(find.text('Perbesar Editor'));
      await tester.pumpAndSettle();
      expect(field().minLines, 12);
      expect(find.text('Ukuran Normal'), findsOneWidget);
      expect(ctrl.text, 'Baris 1\nBaris 2\nBaris 3');

      await tester.tap(find.text('Ukuran Normal'));
      await tester.pumpAndSettle();
      expect(field().minLines, 5);
      expect(ctrl.text, 'Baris 1\nBaris 2\nBaris 3');
      ctrl.dispose();
    });
  });

  group('CommunityGpsLocationPicker widget', () {
    testWidgets('captures GPS only on tap, displays coordinates, and clears cleanly', (tester) async {
      final fakeGps = _FakeGpsService();
      double? savedLat;
      double? savedLng;
      String? savedAddr;

      await tester.pumpWidget(
        MaterialApp(
          home: StatefulBuilder(
            builder: (context, setState) => Scaffold(
              body: SingleChildScrollView(
                padding: const EdgeInsets.all(16),
                child: CommunityGpsLocationPicker(
                  latitude: savedLat,
                  longitude: savedLng,
                  address: savedAddr,
                  gpsService: fakeGps,
                  onChanged: (lat, lng, addr) {
                    setState(() {
                      savedLat = lat;
                      savedLng = lng;
                      savedAddr = addr;
                    });
                  },
                ),
              ),
            ),
          ),
        ),
      );

      // Never auto-fetches on init
      expect(fakeGps.callCount, 0);

      await tester.tap(find.text('Ambil Lokasi Saat Ini'));
      await tester.pumpAndSettle();

      expect(fakeGps.callCount, 1);
      expect(find.text('Lokasi GPS berhasil diperoleh.'), findsOneWidget);
      expect(find.text('-6.208800'), findsOneWidget);
      expect(find.text('106.845600'), findsOneWidget);
      expect(find.text('Hapus Lokasi'), findsOneWidget);

      await tester.tap(find.text('Hapus Lokasi'));
      await tester.pumpAndSettle();
      expect(savedLat, isNull);
      expect(savedLng, isNull);
      expect(find.text('Ambil Lokasi Saat Ini'), findsOneWidget);
    });

    testWidgets('handles GPS disabled & permission denied forever with settings action', (tester) async {
      final fakeGps = _FakeGpsService()
        ..nextError = const GpsLocationException(
          GpsFailureKind.serviceDisabled,
          'GPS nonaktif',
        );

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: SingleChildScrollView(
              padding: const EdgeInsets.all(16),
              child: CommunityGpsLocationPicker(
                latitude: null,
                longitude: null,
                address: null,
                gpsService: fakeGps,
                onChanged: (_, _, _) {},
              ),
            ),
          ),
        ),
      );

      await tester.tap(find.text('Ambil Lokasi Saat Ini'));
      await tester.pumpAndSettle();
      expect(find.text('GPS nonaktif'), findsOneWidget);
      expect(find.text('Buka Pengaturan GPS'), findsOneWidget);
      await tester.tap(find.text('Buka Pengaturan GPS'));
      expect(fakeGps.openedLocationSettings, isTrue);

      fakeGps.nextError = const GpsLocationException(
        GpsFailureKind.permissionDeniedForever,
        'Izin ditolak permanen',
      );
      await tester.tap(find.text('Ambil Lokasi Saat Ini'));
      await tester.pumpAndSettle();
      expect(find.text('Buka Pengaturan Aplikasi'), findsOneWidget);
      await tester.tap(find.text('Buka Pengaturan Aplikasi'));
      expect(fakeGps.openedAppSettings, isTrue);
    });
  });

  group('CommunityAdditionalLinksEditor & Display widgets', () {
    testWidgets('adds, edits, and removes multiple custom links', (tester) async {
      List<CommunityAdditionalLink> links = const [];

      await tester.pumpWidget(
        MaterialApp(
          home: StatefulBuilder(
            builder: (context, setState) => Scaffold(
              body: SingleChildScrollView(
                padding: const EdgeInsets.all(16),
                child: CommunityAdditionalLinksEditor(
                  links: links,
                  onChanged: (next) => setState(() => links = next),
                ),
              ),
            ),
          ),
        ),
      );

      await tester.tap(find.text('Tambah Link'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Tambah Link'));
      await tester.pumpAndSettle();

      expect(find.text('Link #1'), findsOneWidget);
      expect(find.text('Link #2'), findsOneWidget);

      await tester.enterText(find.byType(TextFormField).at(0), 'Pendaftaran Peserta');
      await tester.enterText(find.byType(TextFormField).at(1), 'https://example.com/daftar');
      await tester.enterText(find.byType(TextFormField).at(2), 'Panduan Kegiatan');
      await tester.enterText(find.byType(TextFormField).at(3), 'https://example.com/panduan');
      await tester.pumpAndSettle();

      expect(links.length, 2);
      expect(links[0].title, 'Pendaftaran Peserta');
      expect(links[1].url, 'https://example.com/panduan');

      await tester.tap(find.byTooltip('Hapus Link 1'));
      await tester.pumpAndSettle();
      expect(links.length, 1);
      expect(links[0].title, 'Panduan Kegiatan');
    });

    testWidgets('detail display hides empty sections and opens Maps + custom links', (tester) async {
      final openedUrls = <String>[];

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: CommunityLocationAndLinksDisplay(
              latitude: -6.2088,
              longitude: 106.8456,
              address: 'Balai Warga RT 01',
              links: const [
                CommunityAdditionalLink(
                  title: 'Pendaftaran Peserta',
                  url: 'https://example.com/daftar',
                ),
              ],
              onOpenUrl: (url) async {
                openedUrls.add(url);
                return true;
              },
            ),
          ),
        ),
      );

      expect(find.text('Balai Warga RT 01'), findsOneWidget);
      expect(find.text('Pendaftaran Peserta'), findsOneWidget);

      await tester.tap(find.text('Buka di Google Maps'));
      await tester.tap(find.text('Pendaftaran Peserta'));
      await tester.pumpAndSettle();

      expect(openedUrls, [
        'https://www.google.com/maps/search/?api=1&query=-6.208800,106.845600',
        'https://example.com/daftar',
      ]);
    });
  });
}
