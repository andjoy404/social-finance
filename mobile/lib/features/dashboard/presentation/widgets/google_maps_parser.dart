class GoogleMapsParseResult {
  final bool ok;
  final double? latitude;
  final double? longitude;
  final bool isShortUrl;
  final String? error;

  const GoogleMapsParseResult.success(this.latitude, this.longitude)
      : ok = true,
        isShortUrl = false,
        error = null;

  const GoogleMapsParseResult.failure(this.error, {this.isShortUrl = false})
      : ok = false,
        latitude = null,
        longitude = null;
}

final RegExp _googleHostRegex = RegExp(
  r'^(?:(?:www|maps|m)\.)?google\.[a-z]{2,3}(?:\.[a-z]{2})?$',
  caseSensitive: false,
);
final RegExp _coordPairRegex = RegExp(
  r'^\s*(?:loc:)?(-?\d+(?:\.\d+)?)\s*,\s*(-?\d+(?:\.\d+)?)(?:\s|$|\(|/)',
);
final RegExp _pathAtCoordRegex = RegExp(
  r'/@(-?\d+(?:\.\d+)?),(-?\d+(?:\.\d+)?)(?:,|/|$)',
);
final RegExp _dataPinCoordRegex = RegExp(
  r'!3d(-?\d+(?:\.\d+)?)!4d(-?\d+(?:\.\d+)?)',
);
final RegExp _strictDecimalRegex = RegExp(r'^-?\d+(?:\.\d+)?$');

bool isValidLatLngRange(double lat, double lng) {
  return lat.isFinite &&
      lng.isFinite &&
      lat >= -90 &&
      lat <= 90 &&
      lng >= -180 &&
      lng <= 180;
}

double? parseCoordinateNumber(String raw) {
  final trimmed = raw.trim();
  if (trimmed.isEmpty) return null;
  if (!_strictDecimalRegex.hasMatch(trimmed)) return null;
  final numVal = double.tryParse(trimmed);
  if (numVal == null || !numVal.isFinite) return null;
  return numVal;
}

GoogleMapsParseResult _validateExtractedPair(String latStr, String lngStr) {
  final lat = double.tryParse(latStr);
  final lng = double.tryParse(lngStr);
  if (lat == null || lng == null || !lat.isFinite || !lng.isFinite) {
    return const GoogleMapsParseResult.failure(
      'Koordinat pada link Google Maps tidak valid.',
    );
  }
  if (!isValidLatLngRange(lat, lng)) {
    return const GoogleMapsParseResult.failure(
      'Koordinat di dalam link berada di luar rentang valid (Latitude -90..90, Longitude -180..180).',
    );
  }
  return GoogleMapsParseResult.success(lat, lng);
}

String _safeDecode(String value) {
  try {
    return Uri.decodeComponent(value);
  } catch (_) {
    return value;
  }
}

bool _isShortGoogleMapsUrl(Uri uri) {
  final host = uri.host.toLowerCase();
  if (host == 'maps.app.goo.gl') return true;
  if (host == 'goo.gl' && uri.path.toLowerCase().startsWith('/maps')) {
    return true;
  }
  return false;
}

bool _isRecognizedGoogleMapsUrl(Uri uri) {
  final host = uri.host.toLowerCase();
  if (!_googleHostRegex.hasMatch(host)) return false;
  if (host.startsWith('maps.')) return true;
  return uri.path.toLowerCase().startsWith('/maps');
}

/// Parses latitude and longitude from recognized Google Maps URLs.
/// Rejects non-Google domains, detects short URLs safely without network calls,
/// ignores zoom parameters, and validates coordinate ranges.
GoogleMapsParseResult parseGoogleMapsUrl(String rawInput) {
  final trimmed = rawInput.trim();
  if (trimmed.isEmpty) {
    return const GoogleMapsParseResult.failure(
      'Masukkan link Google Maps terlebih dahulu.',
    );
  }

  final uri = Uri.tryParse(trimmed);
  if (uri == null || !uri.hasScheme || uri.host.isEmpty) {
    return const GoogleMapsParseResult.failure(
      'Format URL tidak valid. Pastikan link diawali https://',
    );
  }

  final scheme = uri.scheme.toLowerCase();
  if (scheme != 'http' && scheme != 'https') {
    return const GoogleMapsParseResult.failure(
      'Format URL tidak valid. Gunakan link Google Maps http:// atau https://',
    );
  }

  if (_isShortGoogleMapsUrl(uri)) {
    return const GoogleMapsParseResult.failure(
      'Link pendek Google Maps belum dapat dibaca langsung. Buka link di Google Maps, salin URL lengkapnya, atau masukkan Latitude & Longitude secara manual.',
      isShortUrl: true,
    );
  }

  if (!_isRecognizedGoogleMapsUrl(uri)) {
    return const GoogleMapsParseResult.failure(
      'URL bukan link Google Maps yang dikenali. Gunakan link dari google.com/maps atau maps.google.com.',
    );
  }

  // 1. Check query parameters (q, query, destination, ll, center)
  const paramKeys = ['q', 'query', 'destination', 'll', 'center'];
  for (final key in paramKeys) {
    final rawVal = uri.queryParameters[key];
    if (rawVal == null || rawVal.isEmpty) continue;
    for (final candidate in [rawVal, _safeDecode(rawVal)]) {
      final m = _coordPairRegex.firstMatch(candidate);
      if (m != null) {
        return _validateExtractedPair(m.group(1)!, m.group(2)!);
      }
    }
  }

  // 2. Check place pin data (!3d<lat>!4d<lng>) in path or fragment
  final decodedPath = _safeDecode(uri.path);
  final decodedFrag = _safeDecode(uri.fragment);
  final pinMatch =
      _dataPinCoordRegex.firstMatch(decodedPath) ??
      _dataPinCoordRegex.firstMatch(decodedFrag);
  if (pinMatch != null) {
    return _validateExtractedPair(pinMatch.group(1)!, pinMatch.group(2)!);
  }

  // 3. Check viewport coordinates (/@lat,lng,zoomz) — strictly ignores zoom
  final pathAtMatch =
      _pathAtCoordRegex.firstMatch(decodedPath) ??
      _pathAtCoordRegex.firstMatch(decodedFrag);
  if (pathAtMatch != null) {
    return _validateExtractedPair(pathAtMatch.group(1)!, pathAtMatch.group(2)!);
  }

  return const GoogleMapsParseResult.failure(
    'Koordinat tidak ditemukan pada link Google Maps tersebut. Pastikan link memuat titik koordinat atau masukkan manual.',
  );
}
