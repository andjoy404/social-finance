import 'dart:async';
import 'dart:math' as math;

import 'package:geolocator/geolocator.dart';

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

/// Production implementation backed by package:geolocator.
class GeolocatorGpsLocationService implements GpsLocationService {
  @override
  Future<GpsPositionSnapshot> getCurrentPosition({
    Duration timeout = const Duration(seconds: 15),
  }) async {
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
  Future<bool> openLocationSettings() => Geolocator.openLocationSettings();

  @override
  Future<bool> openAppSettings() => Geolocator.openAppSettings();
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
