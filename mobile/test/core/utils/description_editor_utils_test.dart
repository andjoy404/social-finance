import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:social_finance/core/utils/description_editor_utils.dart';
import 'package:social_finance/features/dashboard/presentation/widgets/community_form_extras.dart';

void main() {
  group('Description Editor — RTL/BiDi & Auto Lists (Mobile)', () {
    test('detects LTR for Indonesian/English and RTL for Arabic + numbers/punctuation', () {
      expect(detectParagraphTextDirection('Rapat warga RT 02'), TextDirection.ltr);
      expect(detectParagraphTextDirection('السلام عليكم ورحمة الله'), TextDirection.rtl);
      expect(detectParagraphTextDirection('1447 هـ - السلام عليكم (19:30)!'), TextDirection.rtl);
      expect(detectParagraphTextDirection('• قراءة القرآن 2026'), TextDirection.rtl);
      expect(detectParagraphTextDirection('1. Kerja bakti 07:00 WIB'), TextDirection.ltr);
      expect(
        detectParagraphTextDirection('Pengajian rutin (بسم الله) jam 20:00'),
        TextDirection.ltr,
      );
      expect(
        detectParagraphTextDirection('مرحباً بكم di RT 002 (2026)!'),
        TextDirection.rtl,
      );
    });

    test('converts `- ` to `• `, continues bullets & numbers on Enter, exits on double Enter & Backspace', () {
      const formatter = DescriptionListFormatter();

      // 1. `- ` -> `• `
      final bulletStart = formatter.formatEditUpdate(
        const TextEditingValue(text: '-', selection: TextSelection.collapsed(offset: 1)),
        const TextEditingValue(text: '- ', selection: TextSelection.collapsed(offset: 2)),
      );
      expect(bulletStart.text, '• ');

      // 2. Enter on bullet item -> continues bullet
      final bulletCont = formatter.formatEditUpdate(
        const TextEditingValue(text: '• بسم الله', selection: TextSelection.collapsed(offset: 10)),
        const TextEditingValue(text: '• بسم الله\n', selection: TextSelection.collapsed(offset: 11)),
      );
      expect(bulletCont.text, '• بسم الله\n• ');

      // 3. Second Enter on empty bullet -> exits list
      final bulletExit = formatter.formatEditUpdate(
        const TextEditingValue(text: '• بسم الله\n• ', selection: TextSelection.collapsed(offset: 13)),
        const TextEditingValue(text: '• بسم الله\n• \n', selection: TextSelection.collapsed(offset: 14)),
      );
      expect(bulletExit.text, '• بسم الله\n');

      // 4. Numbered list continuation `1. ` -> `2. `
      final numCont = formatter.formatEditUpdate(
        const TextEditingValue(text: '1. Pembukaan', selection: TextSelection.collapsed(offset: 12)),
        const TextEditingValue(text: '1. Pembukaan\n', selection: TextSelection.collapsed(offset: 13)),
      );
      expect(numCont.text, '1. Pembukaan\n2. ');

      // 5. Backspace on empty numbered item -> exits list
      final numBs = formatter.formatEditUpdate(
        const TextEditingValue(text: '1. Pembukaan\n2. ', selection: TextSelection.collapsed(offset: 16)),
        const TextEditingValue(text: '1. Pembukaan\n2.', selection: TextSelection.collapsed(offset: 15)),
      );
      expect(numBs.text, '1. Pembukaan\n');

      // 6. Paste multi-char text does NOT trigger auto-list
      const pasted = '- baris 1\n- baris 2';
      final pasteRes = formatter.formatEditUpdate(
        const TextEditingValue(text: '', selection: TextSelection.collapsed(offset: 0)),
        const TextEditingValue(text: pasted, selection: TextSelection.collapsed(offset: pasted.length)),
      );
      expect(pasteRes.text, pasted);
    });

    testWidgets('CommunityDescriptionText renders mixed LTR/RTL paragraphs and legacy bullets', (tester) async {
      const content = 'Halo warga RT 02\nالسلام عليكم ورحمة الله\n- Item lama\n1. بسم الله 2026';
      await tester.pumpWidget(
        const MaterialApp(
          home: Scaffold(
            body: CommunityDescriptionText(text: content),
          ),
        ),
      );

      expect(find.text('Halo warga RT 02'), findsOneWidget);
      expect(find.text('السلام عليكم ورحمة الله'), findsOneWidget);
      expect(find.text('Item lama'), findsOneWidget);
      expect(find.text('بسم الله 2026'), findsOneWidget);

      final directionalities = tester.widgetList<Directionality>(
        find.descendant(
          of: find.byType(CommunityDescriptionText),
          matching: find.byType(Directionality),
        ),
      ).toList();
      expect(directionalities.length, 4);
      expect(directionalities[0].textDirection, TextDirection.ltr);
      expect(directionalities[1].textDirection, TextDirection.rtl);
      expect(directionalities[2].textDirection, TextDirection.ltr);
      expect(directionalities[3].textDirection, TextDirection.rtl);
    });
  });
}
