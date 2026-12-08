import 'package:flutter_test/flutter_test.dart';
import 'package:social_finance/features/dashboard/presentation/widgets/google_maps_parser.dart';

void main() {
  group('parseGoogleMapsUrl', () {
    test('parses ?q=lat,lng on www.google.com and maps.google.com', () {
      final r1 = parseGoogleMapsUrl('https://www.google.com/maps?q=-6.200000,106.816666');
      expect(r1.ok, isTrue);
      expect(r1.latitude, -6.2);
      expect(r1.longitude, 106.816666);

      final r2 = parseGoogleMapsUrl('https://maps.google.com/?q=-6.200000,106.816666');
      expect(r2.ok, isTrue);
      expect(r2.latitude, -6.2);
      expect(r2.longitude, 106.816666);
    });

    test('parses ?query=lat,lng and ?destination=lat,lng', () {
      final r1 = parseGoogleMapsUrl('https://www.google.com/maps/search/?api=1&query=-6.200000,106.816666');
      expect(r1.ok, isTrue);
      expect(r1.latitude, -6.2);
      expect(r1.longitude, 106.816666);

      final r2 = parseGoogleMapsUrl('https://www.google.com/maps/dir/?api=1&destination=-6.175392,106.827153');
      expect(r2.ok, isTrue);
      expect(r2.latitude, -6.175392);
      expect(r2.longitude, 106.827153);
    });

    test('parses /maps/@lat,lng,zoom without reading zoom as coordinate', () {
      final res = parseGoogleMapsUrl('https://www.google.com/maps/@-6.200000,106.816666,17z');
      expect(res.ok, isTrue);
      expect(res.latitude, -6.2);
      expect(res.longitude, 106.816666);
    });

    test('parses URL-encoded coordinates and long decimal precision', () {
      final res = parseGoogleMapsUrl('https://www.google.com/maps?q=-6.208812345678%2C106.845678901234');
      expect(res.ok, isTrue);
      expect(res.latitude, -6.208812345678);
      expect(res.longitude, 106.845678901234);
    });

    test('parses negative latitude and negative longitude', () {
      final res = parseGoogleMapsUrl('https://www.google.com/maps/@-33.86882,-151.20929,15z');
      expect(res.ok, isTrue);
      expect(res.latitude, -33.86882);
      expect(res.longitude, -151.20929);
    });

    test('rejects out-of-range latitude and longitude', () {
      expect(parseGoogleMapsUrl('https://www.google.com/maps?q=95.5,106.816666').ok, isFalse);
      expect(parseGoogleMapsUrl('https://www.google.com/maps?q=-6.2,185.123').ok, isFalse);
    });

    test('rejects non-Google Maps domains', () {
      expect(parseGoogleMapsUrl('https://evil.example.com/maps?q=-6.2,106.8').ok, isFalse);
    });

    test('rejects Google Maps URLs without coordinates', () {
      expect(parseGoogleMapsUrl('https://www.google.com/maps?q=Monas+Jakarta').ok, isFalse);
    });

    test('handles Google Maps short URLs safely with informative message', () {
      final s1 = parseGoogleMapsUrl('https://maps.app.goo.gl/abc123XYZ');
      expect(s1.ok, isFalse);
      expect(s1.isShortUrl, isTrue);
      expect(s1.error, contains('Link pendek Google Maps'));

      final s2 = parseGoogleMapsUrl('https://goo.gl/maps/xyz789');
      expect(s2.ok, isFalse);
      expect(s2.isShortUrl, isTrue);
    });

    test('rejects malformed URLs and invalid numeric strings', () {
      expect(parseGoogleMapsUrl('not-a-url').ok, isFalse);
      expect(parseGoogleMapsUrl('   ').ok, isFalse);
      expect(parseGoogleMapsUrl('javascript:alert(1)').ok, isFalse);
      expect(parseCoordinateNumber('abc'), isNull);
      expect(parseCoordinateNumber('-6.'), isNull);
      expect(parseCoordinateNumber('-6.2088123456'), -6.2088123456);
      expect(isValidLatLngRange(-90, 180), isTrue);
      expect(isValidLatLngRange(-90.1, 0), isFalse);
    });
  });
}
