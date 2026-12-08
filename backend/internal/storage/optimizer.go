package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"strings"
	"time"

	"github.com/disintegration/imaging"
	_ "golang.org/x/image/webp"
)

var (
	// ErrImageProcessorBusy is returned when the bounded decode semaphore cannot
	// be acquired within the request deadline on memory-constrained VPS hosts.
	ErrImageProcessorBusy = errors.New("storage: image processor busy, please retry")
	// ErrNonImageNotAllowed is returned when a non-image document (PDF, XLSX, CSV, etc.)
	// is mistakenly routed into the image optimization pipeline.
	ErrNonImageNotAllowed = errors.New("storage: non-image files must bypass image optimization pipeline")
)

func IsUploadValidationError(err error) bool {
	for _, target := range []error{
		ErrEmptyFile, ErrFileTooLarge, ErrInvalidFormat, ErrImageTooLarge,
		ErrImageDecode, ErrImageCorrupted, ErrNonImageNotAllowed,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

func IsUploadTemporaryError(err error) bool {
	return errors.Is(err, ErrImageProcessorBusy)
}

// OptimizationProfile defines dimension and encoding bounds per media category.
type OptimizationProfile struct {
	Name        string
	MaxWidth    int
	MaxHeight   int
	JPEGQuality int
	ThumbMaxDim int // 0 means no thumbnail
}

var (
	ProfileAvatar = OptimizationProfile{
		Name:        "profile",
		MaxWidth:    800,
		MaxHeight:   800,
		JPEGQuality: 82,
		ThumbMaxDim: 400,
	}
	ProfileCommunity = OptimizationProfile{
		Name:        "community",
		MaxWidth:    1600,
		MaxHeight:   1600,
		JPEGQuality: 82,
	}
	ProfileProof = OptimizationProfile{
		Name:        "proof",
		MaxWidth:    1600,
		MaxHeight:   1600,
		JPEGQuality: 85,
	}
	ProfileOperational = OptimizationProfile{
		Name:        "operational",
		MaxWidth:    1280,
		MaxHeight:   1280,
		JPEGQuality: 80,
	}
)

// ProfileForCategory selects the approved optimization profile for a category.
func ProfileForCategory(category string) OptimizationProfile {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "profile", "avatar", "resident":
		return ProfileAvatar
	case "activity", "announcement", "banner", "banner_template":
		return ProfileCommunity
	case "payment_proof", "rw_kas_proof", "proof":
		return ProfileProof
	case "patrol", "paket", "guest_book", "guest-book", "notification", "waste_truck", "waste-truck", "manual", "rw-kas", "rw-manual":
		return ProfileOperational
	default:
		return ProfileOperational
	}
}

// OptimizedImage holds the result of image optimization ready for S3 persistence.
type OptimizedImage struct {
	Data         []byte
	ContentType  string
	Ext          string
	Width        int
	Height       int
	HasAlpha     bool
	Size         int64
	OriginalSize int64
	SHA256       string
	ThumbData    []byte
	ThumbType    string
	ThumbExt     string
	ThumbWidth   int
	ThumbHeight  int
	ThumbSize    int64
	ThumbSHA256  string
	IsOptimized  bool
}

const imageDecodeAcquireTimeout = 15 * time.Second

// DetectImageMIME inspects magic bytes (first 512 bytes) and strictly allows
// JPEG, PNG, and WebP. Non-image documents (PDF, ZIP/XLSX, CSV/text, etc.)
// are explicitly rejected so they never enter the image pipeline.
func DetectImageMIME(data []byte) (string, error) {
	if len(data) == 0 {
		return "", ErrEmptyFile
	}

	// Explicitly detect common non-image document magic bytes first for clear errors.
	if len(data) >= 4 {
		if string(data[:4]) == "%PDF" {
			return "", ErrNonImageNotAllowed
		}
		// ZIP / XLSX / DOCX / ODT magic bytes (PK\x03\x04)
		if data[0] == 0x50 && data[1] == 0x4B && data[2] == 0x03 && data[3] == 0x04 {
			return "", ErrNonImageNotAllowed
		}
	}

	head := data
	if len(head) > 512 {
		head = head[:512]
	}
	contentType := http.DetectContentType(head)
	if contentType == "application/octet-stream" && len(data) >= 12 {
		if string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
			contentType = "image/webp"
		}
	}

	if strings.HasPrefix(contentType, "text/") || contentType == "application/pdf" || contentType == "application/zip" {
		return "", ErrNonImageNotAllowed
	}

	if _, ok := allowedMimeTypes[contentType]; !ok {
		return "", ErrInvalidFormat
	}
	return contentType, nil
}

// OptimizeImage validates, decodes (with EXIF auto-orientation & metadata strip),
// resizes without upscaling while preserving aspect ratio and transparency,
// encodes to JPEG (opaque) or PNG (transparent), and computes SHA-256 checksums.
// Original bytes are NOT retained in the output.
func OptimizeImage(ctx context.Context, raw []byte, profile OptimizationProfile, generateThumb bool) (*OptimizedImage, error) {
	if len(raw) == 0 {
		return nil, ErrEmptyFile
	}
	if int64(len(raw)) > DefaultMaxFileSize {
		return nil, ErrFileTooLarge
	}

	if _, err := DetectImageMIME(raw); err != nil {
		return nil, err
	}

	// Acquire bounded concurrency semaphore with context cancellation and timeout.
	acquireCtx, cancel := context.WithTimeout(ctx, imageDecodeAcquireTimeout)
	defer cancel()
	select {
	case imageDecodeSem <- struct{}{}:
		defer func() { <-imageDecodeSem }()
	case <-acquireCtx.Done():
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrImageProcessorBusy
	}

	origSize := int64(len(raw))

	// Decode with pre-decode dimension & pixel-count bomb guard + EXIF auto-orientation.
	img, err := decodeAndValidateImage(raw)
	if err != nil {
		return nil, err
	}

	// Release caller reference locally so GC can reclaim raw input early on 4GB VPS.
	raw = nil

	// Check real transparency before resizing.
	hasAlpha := hasTransparency(img)

	// Resize maintaining aspect ratio ONLY when larger than profile bounds (NEVER upscale).
	resized := resizeWithoutUpscale(img, profile.MaxWidth, profile.MaxHeight)
	bounds := resized.Bounds()

	encoded, contentType, ext, err := encodeOptimized(resized, hasAlpha, profile.JPEGQuality)
	if err != nil {
		return nil, err
	}

	sum := sha256.Sum256(encoded)
	res := &OptimizedImage{
		Data:         encoded,
		ContentType:  contentType,
		Ext:          ext,
		Width:        bounds.Dx(),
		Height:       bounds.Dy(),
		HasAlpha:     hasAlpha,
		Size:         int64(len(encoded)),
		OriginalSize: origSize,
		SHA256:       hex.EncodeToString(sum[:]),
		IsOptimized:  true,
	}

	if generateThumb && profile.ThumbMaxDim > 0 {
		thumbImg := resizeWithoutUpscale(resized, profile.ThumbMaxDim, profile.ThumbMaxDim)
		tBounds := thumbImg.Bounds()
		tData, tType, tExt, err := encodeOptimized(thumbImg, hasAlpha, profile.JPEGQuality)
		if err != nil {
			return nil, fmt.Errorf("encode thumbnail: %w", err)
		}
		tSum := sha256.Sum256(tData)
		res.ThumbData = tData
		res.ThumbType = tType
		res.ThumbExt = tExt
		res.ThumbWidth = tBounds.Dx()
		res.ThumbHeight = tBounds.Dy()
		res.ThumbSize = int64(len(tData))
		res.ThumbSHA256 = hex.EncodeToString(tSum[:])
	}

	return res, nil
}

// resizeWithoutUpscale scales img down proportionally to fit within (maxW, maxH).
// If img is already <= maxW and <= maxH, it is returned unchanged.
func resizeWithoutUpscale(img image.Image, maxW, maxH int) image.Image {
	if maxW <= 0 || maxH <= 0 {
		return img
	}
	b := img.Bounds()
	if b.Dx() <= maxW && b.Dy() <= maxH {
		return img
	}
	return imaging.Fit(img, maxW, maxH, imaging.Lanczos)
}

// hasTransparency accurately determines whether an image contains any pixel with
// alpha < 0xFFFF. Opaque PNG/WebP images return false so they can safely be
// compressed as JPEG while preserving visually identical output.
func hasTransparency(img image.Image) bool {
	if img == nil {
		return false
	}
	if o, ok := img.(interface{ Opaque() bool }); ok {
		if o.Opaque() {
			return false
		}
	}
	b := img.Bounds()
	switch m := img.(type) {
	case *image.NRGBA:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			off := m.PixOffset(b.Min.X, y)
			for x := 0; x < b.Dx(); x++ {
				if m.Pix[off+x*4+3] != 0xff {
					return true
				}
			}
		}
		return false
	case *image.RGBA:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			off := m.PixOffset(b.Min.X, y)
			for x := 0; x < b.Dx(); x++ {
				if m.Pix[off+x*4+3] != 0xff {
					return true
				}
			}
		}
		return false
	default:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				_, _, _, a := img.At(x, y).RGBA()
				if a != 0xffff {
					return true
				}
			}
		}
		return false
	}
}

// encodeOptimized encodes transparent images as PNG (BestCompression) and opaque
// images as JPEG at the profile's quality setting. Re-encoding automatically
// strips all EXIF, GPS, ICC, and camera metadata.
func encodeOptimized(img image.Image, hasAlpha bool, jpegQuality int) ([]byte, string, string, error) {
	var buf bytes.Buffer
	if hasAlpha {
		enc := png.Encoder{CompressionLevel: png.BestCompression}
		if err := enc.Encode(&buf, img); err != nil {
			return nil, "", "", fmt.Errorf("encode png: %w", err)
		}
		return buf.Bytes(), "image/png", ".png", nil
	}
	if jpegQuality <= 0 || jpegQuality > 100 {
		jpegQuality = 82
	}
	if err := imaging.Encode(&buf, img, imaging.JPEG, imaging.JPEGQuality(jpegQuality)); err != nil {
		return nil, "", "", fmt.Errorf("encode jpeg: %w", err)
	}
	return buf.Bytes(), "image/jpeg", ".jpg", nil
}

// SHA256Hex computes the lowercase hex SHA-256 checksum of data.
func SHA256Hex(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}
