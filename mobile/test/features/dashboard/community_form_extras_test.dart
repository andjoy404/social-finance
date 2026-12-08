import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_map/flutter_map.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/features/dashboard/data/models/community_models.dart';
import 'package:social_finance/features/dashboard/presentation/widgets/community_form_extras.dart';
import 'package:social_finance/features/security/data/gps_location_service.dart';

/// 1x1 transparent PNG for zero-network FlutterMap widget tests.
final Uint8List _transparentPngBytes = Uint8List.fromList(<int>[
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
    return MemoryImage(_transparentPngBytes);
  }
}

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
                  tileProvider: _FakeTileProvider(),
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

      // Never auto-fetches on init; map renders with no marker yet
      expect(fakeGps.callCount, 0);
      expect(find.byKey(const Key('community-visual-map-picker')), findsOneWidget);
      expect(find.byKey(const Key('community-map-selected-marker')), findsNothing);

      await tester.tap(find.text('Ambil Lokasi Saat Ini'));
      await tester.pumpAndSettle();

      expect(fakeGps.callCount, 1);
      expect(find.text('Lokasi GPS berhasil diperoleh.'), findsOneWidget);
      expect(
        tester.widget<TextField>(find.byKey(const Key('community-gps-latitude-input'))).controller?.text,
        '-6.2088',
      );
      expect(
        tester.widget<TextField>(find.byKey(const Key('community-gps-longitude-input'))).controller?.text,
        '106.8456',
      );
      expect(find.byKey(const Key('community-map-selected-marker')), findsOneWidget);
      expect(find.text('Hapus Lokasi'), findsOneWidget);

      await tester.tap(find.text('Hapus Lokasi'));
      await tester.pumpAndSettle();
      expect(savedLat, isNull);
      expect(savedLng, isNull);
      expect(
        tester.widget<TextField>(find.byKey(const Key('community-gps-latitude-input'))).controller?.text,
        isEmpty,
      );
      expect(find.byKey(const Key('community-map-selected-marker')), findsNothing);
      expect(find.text('Ambil Lokasi Saat Ini'), findsOneWidget);
    });

    testWidgets('manual map tap selects coordinates without requesting GPS permission and shows edit marker', (tester) async {
      final fakeGps = _FakeGpsService();
      double? savedLat;
      double? savedLng;

      await tester.pumpWidget(
        MaterialApp(
          home: StatefulBuilder(
            builder: (context, setState) => Scaffold(
              body: SingleChildScrollView(
                padding: const EdgeInsets.all(16),
                child: CommunityGpsLocationPicker(
                  latitude: savedLat,
                  longitude: savedLng,
                  address: null,
                  gpsService: fakeGps,
                  tileProvider: _FakeTileProvider(),
                  onChanged: (lat, lng, _) {
                    setState(() {
                      savedLat = lat;
                      savedLng = lng;
                    });
                  },
                ),
              ),
            ),
          ),
        ),
      );

      final mapFinder = find.byKey(const Key('community-visual-map-picker'));
      expect(mapFinder, findsOneWidget);
      expect(find.byKey(const Key('community-map-selected-marker')), findsNothing);

      // Tap center of map to place marker manually (wait past double-tap arena timeout)
      await tester.tap(find.byType(FlutterMap));
      await tester.pump(const Duration(milliseconds: 500));
      await tester.pumpAndSettle();

      expect(fakeGps.callCount, 0);
      expect(savedLat, isNotNull);
      expect(savedLng, isNotNull);
      expect(find.byKey(const Key('community-map-selected-marker')), findsOneWidget);
      expect(find.text('Titik lokasi dipilih melalui peta.'), findsOneWidget);
    });

    testWidgets('edit mode displays initial saved coordinates marker on map', (tester) async {
      final fakeGps = _FakeGpsService();
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: SingleChildScrollView(
              padding: const EdgeInsets.all(16),
              child: CommunityGpsLocationPicker(
                latitude: -6.175392,
                longitude: 106.827153,
                address: 'Monas',
                gpsService: fakeGps,
                tileProvider: _FakeTileProvider(),
                onChanged: (_, _, _) {},
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(fakeGps.callCount, 0);
      expect(find.byKey(const Key('community-map-selected-marker')), findsOneWidget);
      expect(
        tester.widget<TextField>(find.byKey(const Key('community-gps-latitude-input'))).controller?.text,
        '-6.175392',
      );
      expect(
        tester.widget<TextField>(find.byKey(const Key('community-gps-longitude-input'))).controller?.text,
        '106.827153',
      );
    });

    testWidgets('supports Google Maps link parsing, manual coordinate editing, and preserves valid state on errors', (tester) async {
      final fakeGps = _FakeGpsService();
      double? savedLat;
      double? savedLng;

      await tester.pumpWidget(
        MaterialApp(
          home: StatefulBuilder(
            builder: (context, setState) => Scaffold(
              body: SingleChildScrollView(
                padding: const EdgeInsets.all(16),
                child: CommunityGpsLocationPicker(
                  latitude: savedLat,
                  longitude: savedLng,
                  address: null,
                  gpsService: fakeGps,
                  tileProvider: _FakeTileProvider(),
                  onChanged: (lat, lng, _) {
                    setState(() {
                      savedLat = lat;
                      savedLng = lng;
                    });
                  },
                ),
              ),
            ),
          ),
        ),
      );

      // 1. Valid Google Maps link updates coordinates & shows marker
      await tester.enterText(
        find.byKey(const Key('community-google-maps-link-input')),
        'https://www.google.com/maps/@-6.200000,106.816666,17z',
      );
      await tester.tap(find.byKey(const Key('community-google-maps-link-apply')));
      await tester.pumpAndSettle();

      expect(fakeGps.callCount, 0);
      expect(savedLat, -6.2);
      expect(savedLng, 106.816666);
      expect(find.byKey(const Key('community-map-selected-marker')), findsOneWidget);

      // 2. Short URL fails safely without overwriting coordinates
      await tester.enterText(
        find.byKey(const Key('community-google-maps-link-input')),
        'https://maps.app.goo.gl/short123',
      );
      await tester.tap(find.byKey(const Key('community-google-maps-link-apply')));
      await tester.pumpAndSettle();
      expect(find.textContaining('Link pendek Google Maps'), findsOneWidget);
      expect(savedLat, -6.2);
      expect(savedLng, 106.816666);

      // 3. Invalid manual coordinate shows inline error & keeps marker unchanged
      await tester.enterText(
        find.byKey(const Key('community-gps-latitude-input')),
        '95.0',
      );
      await tester.enterText(
        find.byKey(const Key('community-gps-longitude-input')),
        '106.816666',
      );
      await tester.tap(find.byKey(const Key('community-apply-coordinates-btn')));
      await tester.pumpAndSettle();
      expect(find.textContaining('di luar rentang valid'), findsOneWidget);
      expect(savedLat, -6.2);

      // 4. Valid manual coordinates update marker & state
      await tester.enterText(
        find.byKey(const Key('community-gps-latitude-input')),
        '-6.1753924',
      );
      await tester.enterText(
        find.byKey(const Key('community-gps-longitude-input')),
        '106.8271528',
      );
      await tester.tap(find.byKey(const Key('community-apply-coordinates-btn')));
      await tester.pumpAndSettle();
      expect(savedLat, -6.1753924);
      expect(savedLng, 106.8271528);
      expect(find.byKey(const Key('community-map-selected-marker')), findsOneWidget);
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
                tileProvider: _FakeTileProvider(),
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
      final openedUris = <Uri>[];
      final copiedTexts = <String>[];

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: SingleChildScrollView(
              child: CommunityLocationAndLinksDisplay(
                latitude: -6.2088,
                longitude: 106.8456,
                address: 'Balai Warga RT 01',
                tileProvider: _FakeTileProvider(),
                contacts: const [
                  CommunityOrganizerContact(
                    name: 'Ketua Panitia',
                    type: 'phone',
                    value: '081234567890',
                  ),
                  CommunityOrganizerContact(
                    name: 'Sekretariat',
                    type: 'email',
                    value: 'panitia@email.com',
                  ),
                ],
                links: const [
                  CommunityAdditionalLink(
                    title: 'Pendaftaran Peserta',
                    url: 'https://example.com/daftar',
                  ),
                ],
                onOpenUri: (uri) async {
                  openedUris.add(uri);
                  return true;
                },
                onCopyText: (text) async {
                  copiedTexts.add(text);
                },
              ),
            ),
          ),
        ),
      );

      expect(find.byKey(const Key('community-visual-map-preview')), findsOneWidget);
      expect(find.byKey(const Key('community-map-selected-marker')), findsOneWidget);
      expect(find.text('Balai Warga RT 01'), findsOneWidget);
      expect(find.text('081234567890'), findsOneWidget);
      expect(find.text('panitia@email.com'), findsOneWidget);
      expect(find.text('Pendaftaran Peserta'), findsOneWidget);

      await tester.tap(find.byKey(const Key('community-contact-open-0')));
      await tester.tap(find.byKey(const Key('community-contact-open-1')));
      await tester.ensureVisible(find.byKey(const Key('community-maps-open-btn')));
      await tester.tap(find.byKey(const Key('community-maps-open-btn')));
      await tester.ensureVisible(find.byKey(const Key('community-link-open-0')));
      await tester.tap(find.byKey(const Key('community-link-open-0')));
      await tester.pumpAndSettle();

      expect(openedUris.map((u) => u.toString()).toList(), [
        'tel:081234567890',
        'mailto:panitia@email.com',
        'https://www.google.com/maps/search/?api=1&query=-6.208800,106.845600',
        'https://example.com/daftar',
      ]);

      await tester.ensureVisible(find.byKey(const Key('community-contact-copy-0')));
      await tester.tap(find.byKey(const Key('community-contact-copy-0')));
      await tester.ensureVisible(find.byKey(const Key('community-maps-copy-btn')));
      await tester.tap(find.byKey(const Key('community-maps-copy-btn')));
      await tester.ensureVisible(find.byKey(const Key('community-link-copy-0')));
      await tester.tap(find.byKey(const Key('community-link-copy-0')));
      await tester.pumpAndSettle();

      expect(copiedTexts, [
        '081234567890',
        'https://www.google.com/maps/search/?api=1&query=-6.208800,106.845600',
        'https://example.com/daftar',
      ]);
      expect(find.text('Berhasil disalin'), findsOneWidget);
    });

    testWidgets('CommunityOrganizerContactsEditor adds, switches type, validates, and removes contacts', (tester) async {
      List<CommunityOrganizerContact> contacts = const [];

      await tester.pumpWidget(
        MaterialApp(
          home: StatefulBuilder(
            builder: (context, setState) => Scaffold(
              body: SingleChildScrollView(
                padding: const EdgeInsets.all(16),
                child: CommunityOrganizerContactsEditor(
                  contacts: contacts,
                  onChanged: (next) => setState(() => contacts = next),
                ),
              ),
            ),
          ),
        ),
      );

      await tester.tap(find.byKey(const Key('community-add-contact-btn')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('community-add-contact-btn')));
      await tester.pumpAndSettle();

      await tester.enterText(find.byKey(const Key('community-contact-name-0')), 'Ketua Panitia');
      await tester.enterText(find.byKey(const Key('community-contact-value-0')), '081234567890');
      await tester.enterText(find.byKey(const Key('community-contact-name-1')), 'Sekretariat');
      await tester.tap(find.byKey(const Key('community-contact-type-1')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Email').last);
      await tester.pumpAndSettle();
      await tester.enterText(find.byKey(const Key('community-contact-value-1')), 'panitia@email.com');
      await tester.pumpAndSettle();

      final check = validateCommunityOrganizerContacts(contacts);
      expect(check.error, isNull);
      expect(check.contacts.length, 2);
      expect(check.contacts[0].value, '081234567890');
      expect(check.contacts[1].type, 'email');
      expect(check.contacts[1].value, 'panitia@email.com');

      await tester.tap(find.byTooltip('Hapus Kontak 1'));
      await tester.pumpAndSettle();
      expect(contacts.length, 1);
      expect(contacts[0].name, 'Sekretariat');
    });
  });

  group('Publish schedule models & Copy Jadwal Kegiatan button', () {
    test('parses publish_starts_at and publish_ends_at on Activity and Announcement', () {
      final act = CommunityActivity.fromJson({
        'id': 'a-pub-1',
        'rt_id': 'rt1',
        'title': 'Kegiatan Terjadwal',
        'description': 'Deskripsi',
        'location': 'Balai',
        'starts_at': '2027-01-20T02:00:00Z',
        'ends_at': '2027-01-20T08:00:00Z',
        'publish_starts_at': '2027-01-10T01:00:00Z',
        'publish_ends_at': '2027-01-19T12:00:00Z',
        'status': 'upcoming',
        'publication_status': 'published',
        'created_at': '2027-01-01T00:00:00Z',
        'updated_at': '2027-01-01T00:00:00Z',
      });
      expect(act.publishStartsAt, DateTime.utc(2027, 1, 10, 1, 0));
      expect(act.publishEndsAt, DateTime.utc(2027, 1, 19, 12, 0));

      final ann = CommunityAnnouncement.fromJson({
        'id': 'n-pub-1',
        'rt_id': 'rt1',
        'title': 'Pengumuman Terjadwal',
        'body': 'Isi',
        'priority': 1,
        'display_order': 0,
        'status': 'active',
        'publish_starts_at': '2027-01-10T01:00:00Z',
        'publish_ends_at': '2027-01-19T12:00:00Z',
        'created_at': '2027-01-01T00:00:00Z',
        'updated_at': '2027-01-01T00:00:00Z',
      });
      expect(ann.publishStartsAt, DateTime.utc(2027, 1, 10, 1, 0));
      expect(ann.publishEndsAt, DateTime.utc(2027, 1, 19, 12, 0));
    });

    test('formats execution schedule range deterministically in WIB', () {
      expect(
        formatCommunityExecutionScheduleRange(
          DateTime.utc(2027, 1, 20, 2, 0),
          DateTime.utc(2027, 1, 20, 8, 0),
        ),
        '20 Januari 2027, 09.00 – 20 Januari 2027, 15.00 WIB',
      );
      expect(
        formatCommunityExecutionScheduleRange(
          DateTime.utc(2027, 1, 20, 2, 0),
          null,
        ),
        '20 Januari 2027, 09.00 WIB',
      );
    });

    testWidgets('CommunityCopyScheduleButton copies execution range and shows feedback, and warns when empty', (tester) async {
      final copied = <String>[];
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Column(
              children: [
                CommunityCopyScheduleButton(
                  startsAt: DateTime.utc(2027, 1, 20, 2, 0),
                  endsAt: DateTime.utc(2027, 1, 20, 8, 0),
                  onCopyText: (value) async {
                    copied.add(value);
                  },
                ),
              ],
            ),
          ),
        ),
      );

      expect(find.text('Copy Jadwal Kegiatan'), findsOneWidget);
      await tester.tap(find.byKey(const Key('community-copy-schedule-btn')));
      await tester.pumpAndSettle();

      expect(copied, ['20 Januari 2027, 09.00 – 20 Januari 2027, 15.00 WIB']);
      expect(find.text('Jadwal berhasil disalin'), findsOneWidget);

      // Empty schedule: must not copy empty text, shows informative feedback
      copied.clear();
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: CommunityCopyScheduleButton(
              startsAt: null,
              endsAt: null,
              onCopyText: (value) async {
                copied.add(value);
              },
            ),
          ),
        ),
      );
      await tester.tap(find.byKey(const Key('community-copy-schedule-btn')));
      await tester.pumpAndSettle();

      expect(copied, isEmpty);
      expect(find.text('Jadwal kegiatan belum diisi'), findsOneWidget);
    });

    testWidgets('detail display orders Kontak -> Link -> Lokasi & Peta (bottom) with GoogleMapsPinIcon and label Link', (tester) async {
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: SingleChildScrollView(
              child: CommunityLocationAndLinksDisplay(
                latitude: -6.2088,
                longitude: 106.8456,
                address: 'Balai Warga',
                tileProvider: _FakeTileProvider(),
                contacts: const [
                  CommunityOrganizerContact(
                    name: 'Ketua Panitia',
                    type: 'phone',
                    value: '081234567890',
                  ),
                ],
                links: const [
                  CommunityAdditionalLink(
                    title: 'Daftar',
                    url: 'https://example.com/daftar',
                  ),
                ],
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.text('Link'), findsOneWidget);
      expect(find.text('Link Tambahan'), findsNothing);
      expect(find.byKey(const Key('google-maps-pin-icon')), findsOneWidget);

      final contactsY = tester
          .getTopLeft(find.byKey(const Key('community-detail-contacts-section')))
          .dy;
      final linksY = tester
          .getTopLeft(find.byKey(const Key('community-detail-links-section')))
          .dy;
      final locationY = tester
          .getTopLeft(find.byKey(const Key('community-detail-location-section')))
          .dy;

      expect(contactsY, lessThan(linksY));
      expect(linksY, lessThan(locationY));
    });
  });
}
