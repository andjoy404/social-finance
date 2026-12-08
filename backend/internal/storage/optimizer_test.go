package storage

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"social-finance/internal/testutil"
)

func makeOpaqueJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8((x * 7) % 256), G: uint8((y * 13) % 256), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func makeTransparentPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			alpha := uint8(255)
			if x < w/2 {
				alpha = 0
			}
			img.SetNRGBA(x, y, color.NRGBA{R: 169, G: 112, B: 255, A: alpha})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestOptimizeImage_ResizeAspectRatioAndNoUpscale(t *testing.T) {
	ctx := context.Background()

	// Large 2400x1200 image with ProfileAvatar (800x800 + 400x400 thumb)
	raw := makeOpaqueJPEG(t, 2400, 1200)
	opt, err := OptimizeImage(ctx, raw, ProfileAvatar, true)
	if err != nil {
		t.Fatalf("OptimizeImage failed: %v", err)
	}
	if opt.Width != 800 || opt.Height != 400 {
		t.Fatalf("expected 800x400 preserving 2:1 ratio, got %dx%d", opt.Width, opt.Height)
	}
	if opt.ContentType != "image/jpeg" || opt.Ext != ".jpg" {
		t.Fatalf("expected jpeg output for opaque image, got %s (%s)", opt.ContentType, opt.Ext)
	}
	if opt.HasAlpha {
		t.Fatalf("expected HasAlpha=false for opaque image")
	}
	if len(opt.SHA256) != 64 || opt.SHA256 != SHA256Hex(opt.Data) {
		t.Fatalf("checksum mismatch")
	}
	if opt.ThumbWidth != 400 || opt.ThumbHeight != 200 {
		t.Fatalf("expected 400x200 thumbnail, got %dx%d", opt.ThumbWidth, opt.ThumbHeight)
	}
	if len(opt.ThumbSHA256) != 64 || opt.ThumbSHA256 != SHA256Hex(opt.ThumbData) {
		t.Fatalf("thumb checksum mismatch")
	}

	// Small 300x200 image must NOT be upscaled
	small := makeOpaqueJPEG(t, 300, 200)
	optSmall, err := OptimizeImage(ctx, small, ProfileCommunity, false)
	if err != nil {
		t.Fatalf("OptimizeImage small failed: %v", err)
	}
	if optSmall.Width != 300 || optSmall.Height != 200 {
		t.Fatalf("small image must not be upscaled, got %dx%d", optSmall.Width, optSmall.Height)
	}
}

func TestOptimizeImage_PreservesTransparencyInPNGAndThumbnail(t *testing.T) {
	ctx := context.Background()
	raw := makeTransparentPNG(t, 1200, 600)
	opt, err := OptimizeImage(ctx, raw, ProfileAvatar, true)
	if err != nil {
		t.Fatalf("OptimizeImage transparent png failed: %v", err)
	}
	if !opt.HasAlpha {
		t.Fatalf("expected HasAlpha=true")
	}
	if opt.ContentType != "image/png" || opt.Ext != ".png" {
		t.Fatalf("expected png output for transparent image, got %s", opt.ContentType)
	}
	if opt.ThumbType != "image/png" || opt.ThumbExt != ".png" {
		t.Fatalf("expected png thumbnail to preserve transparency, got %s", opt.ThumbType)
	}
	decoded, _, err := image.Decode(bytes.NewReader(opt.Data))
	if err != nil {
		t.Fatalf("decode optimized png: %v", err)
	}
	if !hasTransparency(decoded) {
		t.Fatalf("optimized png lost alpha transparency")
	}
}

func TestOptimizeImage_RejectsNonImagesAndCorruptInputs(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name string
		data []byte
		want error
	}{
		{"pdf", []byte("%PDF-1.7 fake document content"), ErrNonImageNotAllowed},
		{"xlsx_zip", []byte{0x50, 0x4B, 0x03, 0x04, 0x14, 0x00, 0x00, 0x00}, ErrNonImageNotAllowed},
		{"csv_text", []byte("nama,nik,rt\nBudi,1234567890123456,002\n"), ErrNonImageNotAllowed},
		{"empty", []byte{}, ErrEmptyFile},
		{"corrupt_jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 0x4A, 0x46, 0x49, 0x46, 0x00}, ErrImageDecode},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := OptimizeImage(ctx, tc.data, ProfileProof, false)
			if !errors.Is(err, tc.want) {
				t.Fatalf("expected error %v, got %v", tc.want, err)
			}
		})
	}
}

func TestOptimizeImage_ProfilesMatchApprovedDimensions(t *testing.T) {
	if ProfileAvatar.MaxWidth != 800 || ProfileAvatar.ThumbMaxDim != 400 {
		t.Fatalf("unexpected avatar profile: %+v", ProfileAvatar)
	}
	if ProfileCommunity.MaxWidth != 1600 || ProfileCommunity.JPEGQuality != 82 {
		t.Fatalf("unexpected community profile: %+v", ProfileCommunity)
	}
	if ProfileProof.MaxWidth != 1600 || ProfileProof.JPEGQuality != 85 {
		t.Fatalf("unexpected proof profile: %+v", ProfileProof)
	}
	if ProfileOperational.MaxWidth != 1280 || ProfileOperational.JPEGQuality != 80 {
		t.Fatalf("unexpected operational profile: %+v", ProfileOperational)
	}
	if normalizeCommunityCategory("patrol") != "patrol" || normalizeCommunityCategory("paket") != "paket" || normalizeCommunityCategory("guest-book") != "guest-book" {
		t.Fatalf("security categories must not be coerced to general")
	}
}

func TestPrepareImagePreservesInputWhenOptimizationIsDisabled(t *testing.T) {
	pool := testutil.GetTestPool(t)
	reg := NewRegistry(pool)
	var previous bool
	if err := pool.Raw().QueryRowContext(context.Background(), `
		SELECT image_optimization_enabled FROM storage_retention_configs WHERE scope = 'global'
	`).Scan(&previous); err != nil {
		t.Fatalf("read current optimization setting: %v", err)
	}
	if _, err := pool.Raw().ExecContext(context.Background(), `
		UPDATE storage_retention_configs SET image_optimization_enabled = false WHERE scope = 'global'
	`); err != nil {
		t.Fatalf("disable image optimization: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Raw().ExecContext(context.Background(), `
			UPDATE storage_retention_configs SET image_optimization_enabled = $1 WHERE scope = 'global'
		`, previous)
	})

	raw := makeOpaqueJPEG(t, 1000, 800)
	store := &S3Storage{registry: reg}
	prepared, err := store.prepareImage(context.Background(), raw, ProfileProof, true)
	if err != nil {
		t.Fatalf("prepare image with optimization disabled: %v", err)
	}
	if !bytes.Equal(prepared.Data, raw) || prepared.IsOptimized || len(prepared.ThumbData) != 0 {
		t.Fatalf("disabled optimization must preserve validated source bytes without thumbnail generation")
	}
	if prepared.Width != 1000 || prepared.Height != 800 || prepared.Size != int64(len(raw)) {
		t.Fatalf("unoptimized metadata mismatch: %+v", prepared)
	}
}

func TestUploadErrorClassificationCoversOptimizerFailures(t *testing.T) {
	if !IsUploadValidationError(ErrImageCorrupted) || !IsUploadValidationError(ErrImageDecode) {
		t.Fatal("corrupt and undecodable images must map to client validation errors")
	}
	if !IsUploadTemporaryError(ErrImageProcessorBusy) {
		t.Fatal("bounded image processor saturation must map to a temporary service error")
	}
	if IsUploadValidationError(errors.New("RustFS unavailable")) || IsUploadTemporaryError(errors.New("RustFS unavailable")) {
		t.Fatal("storage infrastructure failures must not be mislabeled as client validation or processor saturation")
	}
}
