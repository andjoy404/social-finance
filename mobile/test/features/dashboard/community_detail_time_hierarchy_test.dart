import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/features/dashboard/data/models/community_models.dart';
import 'package:social_finance/features/dashboard/presentation/widgets/community_form_extras.dart';
import 'package:social_finance/features/kegiatan/presentation/screens/kegiatan_detail_screen.dart';
import 'package:social_finance/features/pengumuman/presentation/screens/announcement_detail_screen.dart';
import 'package:social_finance/features/pengumuman/presentation/screens/announcement_ui.dart';

CommunityActivity _buildActivity({DateTime? endDate}) {
  final start = DateTime(2027, 1, 20, 9, 0);
  return CommunityActivity(
    id: 'act-1',
    rtId: 'rt-002',
    title: 'Kerja Bakti Lingkungan RT 002',
    description: 'Pembersihan saluran air dan taman bermain warga.',
    location: 'Balai Warga RT 002 RW 016 Urena',
    locationLatitude: -6.424235,
    locationLongitude: 107.009564,
    locationAddress: 'Jl. Urena Raya No. 12, Bekasi',
    additionalLinks: const [
      CommunityAdditionalLink(
        title: 'Form Pendaftaran Relawan',
        url: 'https://urena0216.id/relawan',
      ),
    ],
    organizerContacts: const [
      CommunityOrganizerContact(
        name: 'Pak Budi (Ketua Panitia)',
        type: 'phone',
        value: '081234567890',
      ),
    ],
    status: 'upcoming',
    publicationStatus: 'published',
    startDate: start,
    endDate: endDate,
    organizer: 'Pengurus RT 002',
    createdAt: DateTime(2027, 1, 1, 8, 0),
    updatedAt: DateTime(2027, 1, 1, 8, 0),
  );
}

CommunityAnnouncement _buildAnnouncement({
  DateTime? scheduledStart,
  DateTime? scheduledEnd,
}) {
  return CommunityAnnouncement(
    id: 'ann-1',
    rtId: 'rt-002',
    title: 'Jadwal Pemadaman Listrik Sementara',
    body: 'Mohon warga mempersiapkan kebutuhan daya selama pemeliharaan gardu.',
    deepLink: '/iuran',
    locationLatitude: -6.424235,
    locationLongitude: 107.009564,
    locationAddress: 'Gardu Induk Urena Blok B',
    additionalLinks: const [
      CommunityAdditionalLink(
        title: 'Info Resmi PLN',
        url: 'https://pln.co.id/info',
      ),
    ],
    organizerContacts: const [
      CommunityOrganizerContact(
        name: 'Sekretariat RT 002',
        type: 'email',
        value: 'sekretariat@urena0216.id',
      ),
    ],
    scheduledStart: scheduledStart,
    scheduledEnd: scheduledEnd,
    priority: 10,
    displayOrder: 1,
    status: 'active',
    publishedAt: DateTime(2027, 1, 18, 10, 0),
    createdAt: DateTime(2027, 1, 18, 8, 0),
    updatedAt: DateTime(2027, 1, 18, 8, 0),
  );
}

void main() {
  group('Detail Kegiatan & Detail Pengumuman — Time Hierarchy & Icon Colors', () {
    testWidgets(
      'Detail Kegiatan displays Waktu -> Mulai -> Selesai, removes Berakhir, and applies exact icon colors',
      (tester) async {
        final activity = _buildActivity(endDate: DateTime(2027, 1, 20, 15, 30));

        await tester.pumpWidget(
          ProviderScope(
            child: MaterialApp(
              home: KegiatanDetailScreen(
                activityId: activity.id,
                initialActivity: activity,
              ),
            ),
          ),
        );
        await tester.pumpAndSettle();

        // Hierarchy labels
        expect(find.byKey(const Key('community-time-hierarchy-section')), findsOneWidget);
        expect(find.text('Waktu'), findsOneWidget);
        expect(find.text('Mulai'), findsOneWidget);
        expect(find.text('Selesai'), findsOneWidget);
        expect(find.text('Berakhir'), findsNothing);

        // Source dates/times preserved (dd MMM yyyy, HH:mm)
        expect(find.text('20 Jan 2027, 09:00'), findsOneWidget);
        expect(find.text('20 Jan 2027, 15:30'), findsOneWidget);

        // Icon colors
        final waktuIcon = tester.widget<Icon>(
          find.byKey(const Key('community-time-header-icon')),
        );
        expect(waktuIcon.icon, Icons.schedule);
        expect(waktuIcon.color, CommunityIconColors.schedule);

        final mulaiIcon = tester.widget<Icon>(
          find.byKey(const Key('community-time-start-icon')),
        );
        expect(mulaiIcon.color, CommunityIconColors.startTime);
        expect(mulaiIcon.color, const Color(0xFF22C55E));

        final selesaiIcon = tester.widget<Icon>(
          find.byKey(const Key('community-time-end-icon')),
        );
        expect(selesaiIcon.color, CommunityIconColors.endTime);
        expect(selesaiIcon.color, const Color(0xFFF2495C));

        // Lokasi icon is light gray
        final lokasiIcon = tester.widget<Icon>(
          find.byIcon(Icons.location_on_outlined).first,
        );
        expect(lokasiIcon.color, CommunityIconColors.location);
        expect(lokasiIcon.color, const Color(0xFFB0B8C4));

        // Kontak Penyelenggara & Link colors are swapped, labels/icons/positions unchanged
        final contactHeaderIcon = tester.widget<Icon>(
          find.byIcon(Icons.contact_phone_outlined),
        );
        expect(contactHeaderIcon.color, CommunityIconColors.contact);
        expect(contactHeaderIcon.color, const Color(0xFFA970FF));

        final linkHeaderIcon = tester.widget<Icon>(find.byIcon(Icons.link));
        expect(linkHeaderIcon.color, CommunityIconColors.link);
        expect(linkHeaderIcon.color, const Color(0xFF5794F2));

        // Vertical ordering: Waktu < Mulai < Selesai, Kontak Penyelenggara < Link
        final waktuY = tester.getTopLeft(find.text('Waktu')).dy;
        final mulaiY = tester.getTopLeft(find.text('Mulai')).dy;
        final selesaiY = tester.getTopLeft(find.text('Selesai')).dy;
        expect(waktuY, lessThan(mulaiY));
        expect(mulaiY, lessThan(selesaiY));

        final contactsY = tester
            .getTopLeft(find.byKey(const Key('community-detail-contacts-section')))
            .dy;
        final linksY = tester
            .getTopLeft(find.byKey(const Key('community-detail-links-section')))
            .dy;
        expect(contactsY, lessThan(linksY));
      },
    );

    testWidgets(
      'Detail Pengumuman displays identical Waktu -> Mulai -> Selesai hierarchy, removes Berakhir, and applies exact icon colors',
      (tester) async {
        final ann = _buildAnnouncement(
          scheduledStart: DateTime(2027, 1, 20, 9, 0),
          scheduledEnd: DateTime(2027, 1, 20, 15, 0),
        );

        await tester.pumpWidget(
          ProviderScope(
            child: MaterialApp(
              home: AnnouncementDetailScreen(
                announcementId: ann.id,
                initialAnnouncement: ann,
              ),
            ),
          ),
        );
        await tester.pumpAndSettle();

        expect(find.byKey(const Key('community-time-hierarchy-section')), findsOneWidget);
        expect(find.text('Waktu'), findsOneWidget);
        expect(find.text('Mulai'), findsOneWidget);
        expect(find.text('Selesai'), findsOneWidget);
        expect(find.text('Berakhir'), findsNothing);

        // Source dates/times preserved (formatAnnouncementDateTime)
        expect(find.text('20 Jan 2027, 09:00'), findsOneWidget);
        expect(find.text('20 Jan 2027, 15:00'), findsOneWidget);

        // Icon colors match specification
        expect(
          tester.widget<Icon>(find.byKey(const Key('community-time-header-icon'))).color,
          CommunityIconColors.schedule,
        );
        expect(
          tester.widget<Icon>(find.byKey(const Key('community-time-start-icon'))).color,
          const Color(0xFF22C55E),
        );
        expect(
          tester.widget<Icon>(find.byKey(const Key('community-time-end-icon'))).color,
          const Color(0xFFF2495C),
        );

        // Scroll down to verify Kontak Penyelenggara & Link section colors
        await tester.drag(find.byType(ListView), const Offset(0, -400));
        await tester.pumpAndSettle();

        expect(
          tester.widget<Icon>(find.byIcon(Icons.contact_phone_outlined)).color,
          const Color(0xFFA970FF),
        );
        expect(
          tester.widget<Icon>(find.byIcon(Icons.link).last).color,
          const Color(0xFF5794F2),
        );
      },
    );

    testWidgets(
      'Empty date/time conditions are handled safely on both screens',
      (tester) async {
        // Detail Kegiatan without endDate: shows Waktu + Mulai only
        final actNoEnd = _buildActivity(endDate: null);
        await tester.pumpWidget(
          ProviderScope(
            child: MaterialApp(
              home: KegiatanDetailScreen(
                activityId: actNoEnd.id,
                initialActivity: actNoEnd,
              ),
            ),
          ),
        );
        await tester.pumpAndSettle();
        expect(find.text('Waktu'), findsOneWidget);
        expect(find.text('Mulai'), findsOneWidget);
        expect(find.text('Selesai'), findsNothing);

        // Detail Pengumuman without scheduledStart & scheduledEnd: hides Waktu section
        final annNoTime = _buildAnnouncement(
          scheduledStart: null,
          scheduledEnd: null,
        );
        await tester.pumpWidget(
          ProviderScope(
            child: MaterialApp(
              home: AnnouncementDetailScreen(
                announcementId: annNoTime.id,
                initialAnnouncement: annNoTime,
              ),
            ),
          ),
        );
        await tester.pumpAndSettle();
        expect(
          find.byKey(const Key('community-time-hierarchy-section')),
          findsNothing,
        );
      },
    );

    for (final width in [320.0, 360.0, 375.0, 414.0]) {
      testWidgets(
        'Zero overflow at ${width.toInt()}dp width on both Detail Kegiatan & Detail Pengumuman',
        (tester) async {
          tester.view.physicalSize = Size(width, 900);
          tester.view.devicePixelRatio = 1.0;
          addTearDown(() {
            tester.view.resetPhysicalSize();
            tester.view.resetDevicePixelRatio();
          });

          final act = _buildActivity(endDate: DateTime(2027, 1, 20, 15, 30));
          await tester.pumpWidget(
            ProviderScope(
              child: MaterialApp(
                home: KegiatanDetailScreen(
                  activityId: act.id,
                  initialActivity: act,
                ),
              ),
            ),
          );
          await tester.pump(const Duration(milliseconds: 200));
          expect(tester.takeException(), isNull);

          final ann = _buildAnnouncement(
            scheduledStart: DateTime(2027, 1, 20, 9, 0),
            scheduledEnd: DateTime(2027, 1, 20, 15, 0),
          );
          await tester.pumpWidget(
            ProviderScope(
              child: MaterialApp(
                home: AnnouncementDetailScreen(
                  announcementId: ann.id,
                  initialAnnouncement: ann,
                ),
              ),
            ),
          );
          await tester.pump(const Duration(milliseconds: 200));
          expect(tester.takeException(), isNull);
        },
      );
    }

    test('scheduleWindowLabel & formatCommunityExecutionScheduleRange remain unchanged', () {
      final start = DateTime(2027, 1, 20, 9, 0);
      final end = DateTime(2027, 1, 20, 15, 0);
      expect(
        scheduleWindowLabel(start, end),
        'Tayang 20 Jan 2027, 09:00 — 20 Jan 2027, 15:00',
      );
      expect(
        formatCommunityExecutionScheduleRange(start, end),
        '20 Januari 2027, 09.00 – 20 Januari 2027, 15.00 WIB',
      );
    });
  });
}
