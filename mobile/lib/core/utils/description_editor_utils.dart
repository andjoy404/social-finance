import 'package:flutter/services.dart';

/// Strong RTL character ranges (Hebrew, Arabic, Syriac, Thaana, NKo, Arabic Presentation Forms).
final RegExp _strongRtlChar = RegExp(r'[\u0590-\u08FF\uFB1D-\uFDFF\uFE70-\uFEFF]');

/// Strong LTR character ranges (Latin, Greek, Cyrillic).
final RegExp _strongLtrChar = RegExp(r'[A-Za-z\u00C0-\u024F\u0370-\u052F\u1E00-\u1EFF]');

/// Detects paragraph base [TextDirection] using the first strong directional character
/// (skipping bullets, numbers, punctuation, and whitespace — matching UAX #9 & HTML `dir="auto"`).
TextDirection detectParagraphTextDirection(String text) {
  for (final rune in text.runes) {
    final ch = String.fromCharCode(rune);
    if (_strongRtlChar.hasMatch(ch)) return TextDirection.rtl;
    if (_strongLtrChar.hasMatch(ch)) return TextDirection.ltr;
  }
  return TextDirection.ltr;
}

/// Detects the active line's [TextDirection] at [cursorOffset] for multiline editors.
TextDirection detectActiveLineTextDirection(String text, int cursorOffset) {
  if (text.isEmpty) return TextDirection.ltr;
  final safeCursor = cursorOffset.clamp(0, text.length);
  final prevNl = safeCursor > 0 ? text.lastIndexOf('\n', safeCursor - 1) : -1;
  final lineStart = prevNl == -1 ? 0 : prevNl + 1;
  final nextNl = text.indexOf('\n', safeCursor);
  final lineEnd = nextNl == -1 ? text.length : nextNl;
  final line = text.substring(lineStart, lineEnd);
  if (line.trim().isNotEmpty) {
    return detectParagraphTextDirection(line);
  }
  return detectParagraphTextDirection(text);
}

final RegExp _dashSpacePrefixRe = RegExp(r'^([ \t]*)- $');
final RegExp _bulletLineRe = RegExp(r'^([ \t]*)• (.*)$');
final RegExp _emptyBulletRe = RegExp(r'^([ \t]*)•[ \t]*$');
final RegExp _numberedLineRe = RegExp(r'^([ \t]*)(\d+)\. (.*)$');
final RegExp _emptyNumberedRe = RegExp(r'^([ \t]*)(\d+)\.[ \t]*$');

/// [TextInputFormatter] that provides auto-bullets (`- ` -> `• `), auto-numbering
/// (`1. ` -> `2. `, ...), double-Enter list exit, Backspace on empty list item,
/// and paste safety (multi-char pastes bypass auto-list triggers).
class DescriptionListFormatter extends TextInputFormatter {
  const DescriptionListFormatter();

  @override
  TextEditingValue formatEditUpdate(
    TextEditingValue oldValue,
    TextEditingValue newValue,
  ) {
    if (!newValue.selection.isValid || !newValue.selection.isCollapsed) {
      return newValue;
    }
    final oldText = oldValue.text;
    final newText = newValue.text;
    final cursor = newValue.selection.baseOffset;

    // 1. Single-character insertion: `- ` -> `• ` OR Enter continuation / double-Enter exit.
    if (newText.length == oldText.length + 1 && cursor > 0) {
      final inserted = newText[cursor - 1];

      // Case A: User typed space after `-` at start of line.
      if (inserted == ' ') {
        final prevNl = cursor > 1 ? newText.lastIndexOf('\n', cursor - 2) : -1;
        final lineStart = prevNl == -1 ? 0 : prevNl + 1;
        final beforeCursor = newText.substring(lineStart, cursor);
        final m = _dashSpacePrefixRe.firstMatch(beforeCursor);
        if (m != null) {
          final replacement = '${m.group(1)!}• ';
          final updated =
              newText.substring(0, lineStart) + replacement + newText.substring(cursor);
          return TextEditingValue(
            text: updated,
            selection: TextSelection.collapsed(offset: lineStart + replacement.length),
          );
        }
      }

      // Case B: User pressed Enter (`\n`).
      if (inserted == '\n') {
        final nlPos = cursor - 1;
        final prevNl = nlPos > 0 ? newText.lastIndexOf('\n', nlPos - 1) : -1;
        final lineStart = prevNl == -1 ? 0 : prevNl + 1;
        final prevLine = newText.substring(lineStart, nlPos);

        // Empty bullet or empty numbered item -> exit list (remove marker + newline).
        if (_emptyBulletRe.hasMatch(prevLine) || _emptyNumberedRe.hasMatch(prevLine)) {
          final updated = newText.substring(0, lineStart) + newText.substring(cursor);
          return TextEditingValue(
            text: updated,
            selection: TextSelection.collapsed(offset: lineStart),
          );
        }

        // Non-empty bullet item -> continue bullet on new line.
        final bMatch = _bulletLineRe.firstMatch(prevLine);
        if (bMatch != null) {
          final prefix = '${bMatch.group(1)!}• ';
          final updated = newText.substring(0, cursor) + prefix + newText.substring(cursor);
          return TextEditingValue(
            text: updated,
            selection: TextSelection.collapsed(offset: cursor + prefix.length),
          );
        }

        // Non-empty numbered item -> continue with incremented number on new line.
        final nMatch = _numberedLineRe.firstMatch(prevLine);
        if (nMatch != null) {
          final nextNum = int.tryParse(nMatch.group(2)!);
          if (nextNum != null) {
            final prefix = '${nMatch.group(1)!}${nextNum + 1}. ';
            final updated =
                newText.substring(0, cursor) + prefix + newText.substring(cursor);
            return TextEditingValue(
              text: updated,
              selection: TextSelection.collapsed(offset: cursor + prefix.length),
            );
          }
        }
      }
    }

    // 2. Single-character Backspace on an empty list prefix (`• ` -> `•`, `1. ` -> `1.`).
    if (newText.length == oldText.length - 1 &&
        oldValue.selection.isValid &&
        oldValue.selection.isCollapsed) {
      final oldCursor = oldValue.selection.baseOffset;
      final prevNl = oldCursor > 0 ? oldText.lastIndexOf('\n', oldCursor - 1) : -1;
      final lineStart = prevNl == -1 ? 0 : prevNl + 1;
      final nextNl = oldText.indexOf('\n', oldCursor);
      final lineEnd = nextNl == -1 ? oldText.length : nextNl;
      final oldLine = oldText.substring(lineStart, lineEnd);
      if (oldCursor == lineEnd &&
          (_emptyBulletRe.hasMatch(oldLine) || _emptyNumberedRe.hasMatch(oldLine))) {
        final updated = oldText.substring(0, lineStart) + oldText.substring(lineEnd);
        return TextEditingValue(
          text: updated,
          selection: TextSelection.collapsed(offset: lineStart),
        );
      }
    }

    return newValue;
  }
}

enum DescriptionBlockKind { empty, bullet, numbered, paragraph }

class DescriptionLineBlock {
  final DescriptionBlockKind kind;
  final String text;
  final String? marker;
  final TextDirection direction;

  const DescriptionLineBlock({
    required this.kind,
    required this.text,
    this.marker,
    this.direction = TextDirection.ltr,
  });
}

/// Parses plain-text descriptions into display blocks matching Web's `parseDescriptionLines`.
List<DescriptionLineBlock> parseDescriptionLines(String raw) {
  final normalized = raw.replaceAll('\r\n', '\n');
  final bulletDisplayRe = RegExp(r'^[ \t]*(?:•|-)[ \t]+(.+)$');
  final numberedDisplayRe = RegExp(r'^[ \t]*(\d+\.)[ \t]+(.+)$');

  return normalized.split('\n').map((line) {
    if (line.trim().isEmpty) {
      return const DescriptionLineBlock(
        kind: DescriptionBlockKind.empty,
        text: '',
      );
    }
    final bMatch = bulletDisplayRe.firstMatch(line);
    if (bMatch != null) {
      final content = bMatch.group(1)!;
      return DescriptionLineBlock(
        kind: DescriptionBlockKind.bullet,
        text: content,
        marker: '•',
        direction: detectParagraphTextDirection(content),
      );
    }
    final nMatch = numberedDisplayRe.firstMatch(line);
    if (nMatch != null) {
      final marker = nMatch.group(1)!;
      final content = nMatch.group(2)!;
      return DescriptionLineBlock(
        kind: DescriptionBlockKind.numbered,
        text: content,
        marker: marker,
        direction: detectParagraphTextDirection(content),
      );
    }
    return DescriptionLineBlock(
      kind: DescriptionBlockKind.paragraph,
      text: line,
      direction: detectParagraphTextDirection(line),
    );
  }).toList();
}
