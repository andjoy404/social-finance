import 'dart:async';
import 'dart:math' as math;

import 'package:geolocator/geolocator.dart';
import 'package:social_finance/features/security/data/security_models.dart';

enum GpsFailureKind {
  serviceDisabled,
  permissionDenied,
  permissionDeniedForever,
  timeout,
  unavailable,
  mockLocation,
}

class GpsLocationException implements Exception {
  final GpsFailureKind kind;
  final String message;

  const GpsLocationException(this.kind, this.message);

  @override
  String toString() => message;
}

class GpsPositionSnapshot {
  final double latitude;
  final double longitude;
  final double accuracyMeters;
  final DateTime capturedAt;
  final bool isMocked;

  const GpsPositionSnapshot({
    required this.latitude,
    required this.longitude,
    required this.accuracyMeters,
    required this.capturedAt,
    this.isMocked = false,
  });

  bool get hasValidCoordinates =>
      latitude.isFinite &&
      longitude.isFinite &&
      latitude >= -90.0 &&
      latitude <= 90.0 &&
      longitude >= -180.0 &&
      longitude <= 180.0 &&
      accuracyMeters.isFinite &&
      accuracyMeters > 0;
}

/// Abstract GPS acquisition service so UI & providers remain 100% testable
/// with fake/mock implementations without depending on physical GPS hardware.
abstract class GpsLocationService {
  Future<GpsPositionSnapshot> getCurrentPosition({
    Duration timeout = const Duration(seconds: 15),
  });

  Future<bool> openLocationSettings();
  Future<bool> openAppSettings();
}

/// Optional live-stream extension implemented by production GPS services so
/// coarse initial fixes automatically refine without breaking one-shot test fakes.
abstract class StreamableGpsLocationService implements GpsLocationService {
  Stream<GpsPositionSnapshot> watchPosition({int distanceFilterMeters = 3});
}

/// Production implementation backed by package:geolocator.
class GeolocatorGpsLocationService implements StreamableGpsLocationService {
  Future<void> _ensureReady() async {
    final serviceEnabled = await Geolocator.isLocationServiceEnabled();
    if (!serviceEnabled) {
      throw const GpsLocationException(
        GpsFailureKind.serviceDisabled,
        'Layanan lokasi (GPS) perangkat sedang nonaktif. Aktifkan GPS terlebih dahulu.',
      );
    }

    var permission = await Geolocator.checkPermission();
    if (permission == LocationPermission.denied) {
      permission = await Geolocator.requestPermission();
    }
    if (permission == LocationPermission.denied) {
      throw const GpsLocationException(
        GpsFailureKind.permissionDenied,
        'Izin akses lokasi ditolak. Berikan izin lokasi agar absensi GPS dapat diproses.',
      );
    }
    if (permission == LocationPermission.deniedForever) {
      throw const GpsLocationException(
        GpsFailureKind.permissionDeniedForever,
        'Izin lokasi ditolak permanen. Buka Pengaturan Aplikasi untuk mengaktifkan izin lokasi.',
      );
    }
  }

  @override
  Future<GpsPositionSnapshot> getCurrentPosition({
    Duration timeout = const Duration(seconds: 15),
  }) async {
    await _ensureReady();

    try {
      final pos = await Geolocator.getCurrentPosition(
        locationSettings: const LocationSettings(
          accuracy: LocationAccuracy.best,
        ),
      ).timeout(timeout);

      if (pos.isMocked) {
        throw const GpsLocationException(
          GpsFailureKind.mockLocation,
          'Lokasi palsu/mock terdeteksi pada perangkat. Nonaktifkan aplikasi mock location.',
        );
      }

      return GpsPositionSnapshot(
        latitude: pos.latitude,
        longitude: pos.longitude,
        accuracyMeters: pos.accuracy,
        capturedAt: pos.timestamp.toUtc(),
        isMocked: pos.isMocked,
      );
    } on GpsLocationException {
      rethrow;
    } on TimeoutException {
      throw const GpsLocationException(
        GpsFailureKind.timeout,
        'Waktu pengambilan sinyal GPS habis. Pastikan Anda berada di area dengan sinyal GPS yang baik.',
      );
    } catch (_) {
      throw const GpsLocationException(
        GpsFailureKind.unavailable,
        'Lokasi GPS tidak tersedia saat ini. Silakan coba lagi.',
      );
    }
  }

  @override
  Stream<GpsPositionSnapshot> watchPosition({int distanceFilterMeters = 3}) {
    return Geolocator.getPositionStream(
      locationSettings: LocationSettings(
        accuracy: LocationAccuracy.best,
        distanceFilter: distanceFilterMeters,
      ),
    ).map((pos) {
      if (pos.isMocked) {
        throw const GpsLocationException(
          GpsFailureKind.mockLocation,
          'Lokasi palsu/mock terdeteksi pada perangkat. Nonaktifkan aplikasi mock location.',
        );
      }
      return GpsPositionSnapshot(
        latitude: pos.latitude,
        longitude: pos.longitude,
        accuracyMeters: pos.accuracy,
        capturedAt: pos.timestamp.toUtc(),
        isMocked: pos.isMocked,
      );
    });
  }

  @override
  Future<bool> openLocationSettings() => Geolocator.openLocationSettings();

  @override
  Future<bool> openAppSettings() => Geolocator.openAppSettings();
}

/// Returns true iff [incoming] should replace [current] without letting an older
/// GPS fix overwrite a newer fix (guards against out-of-order async GPS callbacks).
bool isAcceptableGpsUpdate(
  GpsPositionSnapshot? current,
  GpsPositionSnapshot incoming,
) {
  if (!incoming.hasValidCoordinates || incoming.isMocked) {
    return false;
  }
  if (current == null) {
    return true;
  }
  final curUtc = current.capturedAt.toUtc();
  final incUtc = incoming.capturedAt.toUtc();
  if (incUtc.isBefore(curUtc)) {
    return false;
  }
  if (incUtc.isAtSameMomentAs(curUtc) &&
      incoming.accuracyMeters > current.accuracyMeters) {
    return false;
  }
  return true;
}

enum GpsRadiusState {
  acquiring,
  noLocations,
  invalidFix,
  stale,
  inside,
  accuracyTooLow,
  outside,
}

/// Deterministic client-side radius evaluation mirroring backend `gps_validation.go`:
///   EXISTS active location WHERE distance <= loc.radiusMeters
///     AND accuracy <= MAX(rtMaxAccuracyMeters, loc.radiusMeters).
class GpsRadiusEvaluation {
  final GpsRadiusState state;
  final SecurityGpsLocation? matchedLocation;
  final double? matchedDistanceMeters;
  final SecurityGpsLocation? accuracyFailedLocation;
  final double? accuracyFailedDistanceMeters;
  final int? accuracyFailedLimitMeters;
  final SecurityGpsLocation? nearestLocation;
  final double? nearestDistanceMeters;
  final int effectiveAccuracyLimitMeters;

  const GpsRadiusEvaluation({
    required this.state,
    this.matchedLocation,
    this.matchedDistanceMeters,
    this.accuracyFailedLocation,
    this.accuracyFailedDistanceMeters,
    this.accuracyFailedLimitMeters,
    this.nearestLocation,
    this.nearestDistanceMeters,
    required this.effectiveAccuracyLimitMeters,
  });

  bool get isInsideValidRadius => state == GpsRadiusState.inside;

  SecurityGpsLocation? get displayLocation =>
      matchedLocation ?? accuracyFailedLocation ?? nearestLocation;

  double? get displayDistanceMeters =>
      matchedDistanceMeters ??
      accuracyFailedDistanceMeters ??
      nearestDistanceMeters;
}

GpsRadiusEvaluation evaluateGpsRadiusStatus({
  required GpsPositionSnapshot? snapshot,
  required List<SecurityGpsLocation> locations,
  required int maxGpsAccuracyMeters,
  DateTime? now,
  Duration maxFixAge = const Duration(seconds: 30),
}) {
  final rtMaxAcc = maxGpsAccuracyMeters > 0 ? maxGpsAccuracyMeters : 10;
  final activeLocs = locations.where((l) => l.isActive).toList(growable: false);

  if (snapshot == null) {
    return GpsRadiusEvaluation(
      state: GpsRadiusState.acquiring,
      effectiveAccuracyLimitMeters: rtMaxAcc,
    );
  }
  if (!snapshot.hasValidCoordinates || snapshot.isMocked) {
    return GpsRadiusEvaluation(
      state: GpsRadiusState.invalidFix,
      effectiveAccuracyLimitMeters: rtMaxAcc,
    );
  }
  final nowUtc = (now ?? DateTime.now()).toUtc();
  if (nowUtc.difference(snapshot.capturedAt.toUtc()) > maxFixAge) {
    return GpsRadiusEvaluation(
      state: GpsRadiusState.stale,
      effectiveAccuracyLimitMeters: rtMaxAcc,
    );
  }
  if (activeLocs.isEmpty) {
    return GpsRadiusEvaluation(
      state: GpsRadiusState.noLocations,
      effectiveAccuracyLimitMeters: rtMaxAcc,
    );
  }

  SecurityGpsLocation? matchedLoc;
  double? matchedDist;
  int? matchedLimit;
  SecurityGpsLocation? accFailedLoc;
  double? accFailedDist;
  int? accFailedLimit;
  SecurityGpsLocation? nearestLoc;
  double? nearestDist;

  for (final loc in activeLocs) {
    final d = haversineDistanceMeters(
      snapshot.latitude,
      snapshot.longitude,
      loc.latitude,
      loc.longitude,
    );
    if (nearestDist == null || d < nearestDist) {
      nearestDist = d;
      nearestLoc = loc;
    }
    if (d <= loc.radiusMeters) {
      final effectiveMaxAcc = loc.radiusMeters > rtMaxAcc
          ? loc.radiusMeters
          : rtMaxAcc;
      if (snapshot.accuracyMeters <= effectiveMaxAcc) {
        if (matchedDist == null || d < matchedDist) {
          matchedDist = d;
          matchedLoc = loc;
          matchedLimit = effectiveMaxAcc;
        }
      } else if (accFailedDist == null || d < accFailedDist) {
        accFailedDist = d;
        accFailedLoc = loc;
        accFailedLimit = effectiveMaxAcc;
      }
    }
  }

  if (matchedLoc != null) {
    return GpsRadiusEvaluation(
      state: GpsRadiusState.inside,
      matchedLocation: matchedLoc,
      matchedDistanceMeters: matchedDist,
      nearestLocation: nearestLoc,
      nearestDistanceMeters: nearestDist,
      effectiveAccuracyLimitMeters: matchedLimit!,
    );
  }
  if (accFailedLoc != null) {
    return GpsRadiusEvaluation(
      state: GpsRadiusState.accuracyTooLow,
      accuracyFailedLocation: accFailedLoc,
      accuracyFailedDistanceMeters: accFailedDist,
      accuracyFailedLimitMeters: accFailedLimit,
      nearestLocation: nearestLoc,
      nearestDistanceMeters: nearestDist,
      effectiveAccuracyLimitMeters: accFailedLimit!,
    );
  }

  final fallbackLimit = nearestLoc != null && nearestLoc.radiusMeters > rtMaxAcc
      ? nearestLoc.radiusMeters
      : rtMaxAcc;
  return GpsRadiusEvaluation(
    state: GpsRadiusState.outside,
    nearestLocation: nearestLoc,
    nearestDistanceMeters: nearestDist,
    effectiveAccuracyLimitMeters: fallbackLimit,
  );
}

/// Client-side Haversine distance in meters for UI preview indicator ONLY.
/// Backend remains the sole authoritative validator for official attendance.
double haversineDistanceMeters(
  double lat1,
  double lon1,
  double lat2,
  double lon2,
) {
  const earthRadius = 6371000.0;
  final phi1 = lat1 * math.pi / 180.0;
  final phi2 = lat2 * math.pi / 180.0;
  final dPhi = (lat2 - lat1) * math.pi / 180.0;
  final dLambda = (lon2 - lon1) * math.pi / 180.0;

  final sinHalfPhi = math.sin(dPhi / 2.0);
  final sinHalfLambda = math.sin(dLambda / 2.0);

  final a =
      (sinHalfPhi * sinHalfPhi) +
      math.cos(phi1) * math.cos(phi2) * (sinHalfLambda * sinHalfLambda);
  final clamped = a.clamp(0.0, 1.0);
  final c = 2.0 * math.atan2(math.sqrt(clamped), math.sqrt(1.0 - clamped));
  return earthRadius * c;
}
