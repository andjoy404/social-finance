package security

import (
	"fmt"
	"math"
	"strings"
	"time"
)

const earthRadiusMeters = 6371000.0

// GPSMatchResult holds the server-validated location match for a GPS attendance request.
type GPSMatchResult struct {
	Location       SecurityGPSLocation
	DistanceMeters float64
	CapturedAt     time.Time
}

// HaversineMeters calculates the great-circle distance in meters between two
// WGS84 coordinates (lat1, lon1) and (lat2, lon2).
func HaversineMeters(lat1, lon1, lat2, lon2 float64) float64 {
	phi1 := lat1 * math.Pi / 180.0
	phi2 := lat2 * math.Pi / 180.0
	dPhi := (lat2 - lat1) * math.Pi / 180.0
	dLambda := (lon2 - lon1) * math.Pi / 180.0

	sinHalfPhi := math.Sin(dPhi / 2.0)
	sinHalfLambda := math.Sin(dLambda / 2.0)

	a := sinHalfPhi*sinHalfPhi + math.Cos(phi1)*math.Cos(phi2)*sinHalfLambda*sinHalfLambda
	if a < 0 {
		a = 0
	} else if a > 1 {
		a = 1
	}
	c := 2.0 * math.Atan2(math.Sqrt(a), math.Sqrt(1.0-a))
	return earthRadiusMeters * c
}

// ValidateCoordinates validates that latitude and longitude are finite numbers within WGS84 bounds.
func ValidateCoordinates(lat, lon float64) error {
	if math.IsNaN(lat) || math.IsInf(lat, 0) || lat < -90.0 || lat > 90.0 {
		return newAppError(400, "invalid_gps_coordinates", "latitude must be a finite number between -90 and 90", ErrValidation)
	}
	if math.IsNaN(lon) || math.IsInf(lon, 0) || lon < -180.0 || lon > 180.0 {
		return newAppError(400, "invalid_gps_coordinates", "longitude must be a finite number between -180 and 180", ErrValidation)
	}
	return nil
}

// EffectiveGPSAccuracyLimitMeters returns the effective GPS accuracy tolerance
// for a specific guard post location: MAX(rtMaxAccuracyMeters, locationRadiusMeters).
func EffectiveGPSAccuracyLimitMeters(rtMaxAccuracyMeters, locationRadiusMeters int) int {
	if rtMaxAccuracyMeters <= 0 {
		rtMaxAccuracyMeters = DefaultMaxGPSAccuracyMeters
	}
	if locationRadiusMeters > rtMaxAccuracyMeters {
		return locationRadiusMeters
	}
	return rtMaxAccuracyMeters
}

// ValidateGPSFix validates untrusted client GPS payload against fix freshness,
// mock-location mitigation flag, and active RT GPS locations using OR logic:
//
//	EXISTS active location WHERE
//	  distance <= location.radius_meters
//	  AND accuracy <= MAX(rt.max_gps_accuracy_meters, location.radius_meters)
func ValidateGPSFix(
	req GPSAttendanceRequest,
	maxAccuracyMeters int,
	maxAge time.Duration,
	futureTolerance time.Duration,
	serverNow time.Time,
	activeLocations []SecurityGPSLocation,
) (*GPSMatchResult, error) {
	if err := ValidateCoordinates(req.Latitude, req.Longitude); err != nil {
		return nil, err
	}

	if math.IsNaN(req.AccuracyMeters) || math.IsInf(req.AccuracyMeters, 0) || req.AccuracyMeters <= 0 {
		return nil, newAppError(422, "invalid_gps_accuracy", "GPS accuracy must be a positive finite number", ErrValidation)
	}
	if maxAccuracyMeters <= 0 {
		maxAccuracyMeters = DefaultMaxGPSAccuracyMeters
	}

	// Mitigation layer only; does not claim absolute anti-spoofing protection.
	if req.IsMockLocation {
		return nil, newAppError(422, "gps_mock_location_detected", "lokasi mock/palsu terdeteksi, absensi GPS ditolak", ErrValidation)
	}

	rawCaptured := strings.TrimSpace(req.CapturedAt)
	if rawCaptured == "" {
		return nil, newAppError(400, "invalid_gps_timestamp", "captured_at timestamp is required", ErrValidation)
	}
	capturedAt, err := time.Parse(time.RFC3339Nano, rawCaptured)
	if err != nil {
		capturedAt, err = time.Parse(time.RFC3339, rawCaptured)
		if err != nil {
			return nil, newAppError(400, "invalid_gps_timestamp", "captured_at must be a valid RFC3339 timestamp", ErrValidation)
		}
	}

	if maxAge <= 0 {
		maxAge = DefaultGPSFixMaxAge
	}
	if futureTolerance < 0 {
		futureTolerance = DefaultGPSFutureTolerance
	}

	age := serverNow.Sub(capturedAt)
	if age > maxAge {
		return nil, newAppError(422, "gps_fix_stale", "data lokasi GPS sudah kedaluwarsa, silakan ambil ulang lokasi terbaru", ErrValidation)
	}
	if age < -futureTolerance {
		return nil, newAppError(422, "gps_future_timestamp", "timestamp lokasi GPS tidak valid (berada di masa depan)", ErrValidation)
	}

	// Filter defensively for active locations only, then evaluate OR logic across all active locations.
	// A location matches iff distance <= loc.RadiusMeters AND accuracy <= MAX(rtMaxAccuracy, loc.RadiusMeters).
	var matched *GPSMatchResult
	var inRadiusAccFailedLoc *SecurityGPSLocation
	var inRadiusAccFailedDist = math.MaxFloat64
	var inRadiusAccFailedLimit int
	var closestDistance = math.MaxFloat64
	activeCount := 0
	for _, loc := range activeLocations {
		if !loc.IsActive {
			continue
		}
		activeCount++
		dist := HaversineMeters(req.Latitude, req.Longitude, loc.Latitude, loc.Longitude)
		if dist < closestDistance {
			closestDistance = dist
		}
		if dist <= float64(loc.RadiusMeters) {
			effectiveMaxAcc := EffectiveGPSAccuracyLimitMeters(maxAccuracyMeters, loc.RadiusMeters)
			if req.AccuracyMeters <= float64(effectiveMaxAcc) {
				if matched == nil || dist < matched.DistanceMeters {
					locCopy := loc
					matched = &GPSMatchResult{
						Location:       locCopy,
						DistanceMeters: math.Round(dist*100) / 100,
						CapturedAt:     capturedAt,
					}
				}
			} else if dist < inRadiusAccFailedDist {
				locCopy := loc
				inRadiusAccFailedLoc = &locCopy
				inRadiusAccFailedDist = dist
				inRadiusAccFailedLimit = effectiveMaxAcc
			}
		}
	}

	if activeCount == 0 {
		return nil, newAppError(422, "gps_no_active_locations", "RT belum memiliki lokasi GPS aktif untuk absensi", ErrValidation)
	}
	if matched != nil {
		return matched, nil
	}
	if inRadiusAccFailedLoc != nil {
		return nil, newAppError(
			422,
			"gps_accuracy_too_low",
			fmt.Sprintf(
				"akurasi sinyal GPS terlalu rendah (%.1fm, batas maksimal untuk %s adalah %dm)",
				req.AccuracyMeters,
				inRadiusAccFailedLoc.Name,
				inRadiusAccFailedLimit,
			),
			ErrValidation,
		)
	}

	return nil, newAppError(
		422,
		"gps_outside_radius",
		fmt.Sprintf("posisi Anda berada di luar radius seluruh lokasi absensi aktif (jarak terdekat %.1fm)", closestDistance),
		ErrValidation,
	)
}
