package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/disintegration/imaging"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	_ "golang.org/x/image/webp"
)

const (
	DefaultBucketName  = "social-finance-payment-proofs"
	DefaultMaxFileSize = 5 * 1024 * 1024 // 5 MB

	// Image decode safety limits (checked before full decode to mitigate
	// decompression bombs and excessive memory use).
	//
	// Limits are chosen conservatively for profile/community photos:
	//   - 12 MP max => decoded RGBA image ~48 MB worst case (w*h*4), plus the
	//     original compressed buffer (<= 5 MB) and thumbnail output (~<1 MB).
	//   - 4096 px max dimension covers high-resolution photos while preventing
	//     extreme aspect-ratio/pixel-bomb inputs.
	// Combined with a bounded concurrency semaphore below, concurrent uploads do
	// not allocate unbounded decode memory.
	MaxImageDimension = 4096
	MaxImagePixels    = 12 * 1024 * 1024 // 12 megapixels

	// maxConcurrentImageDecodes bounds parallel decode+thumbnail work to cap
	// peak memory when multiple uploads run concurrently.
	maxConcurrentImageDecodes = 2

	thumbnailSize        = 200
	thumbnailJPEGQuality = 82
)

var imageDecodeSem = make(chan struct{}, maxConcurrentImageDecodes)

var (
	ErrNotFound         = errors.New("storage: object not found")
	ErrFileTooLarge     = errors.New("storage: file exceeds maximum allowed size (5MB)")
	ErrInvalidFormat    = errors.New("storage: unsupported image format, only JPEG, PNG, and WebP are allowed")
	ErrEmptyFile        = errors.New("storage: file is empty")
	ErrImageTooLarge    = errors.New("storage: image dimensions exceed allowed limits")
	ErrImageDecode      = errors.New("storage: unable to decode image")
	ErrImageCorrupted   = errors.New("storage: image data is invalid or corrupted")
	ErrBackupInProgress = errors.New("storage: system backup is in progress")
)

var allowedMimeTypes = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
}

type ObjectMetadata struct {
	Key          string
	OriginalName string
	ContentType  string
	Size         int64
	OriginalSize int64
	Width        int
	Height       int
	HasAlpha     bool
	SHA256       string
	IsOptimized  bool
	UploadedAt   time.Time
}

type ObjectReader struct {
	Body        io.ReadCloser
	ContentType string
	Size        int64
}

type Service interface {
	UploadProof(ctx context.Context, rtID, paymentID, filename string, r io.Reader, size int64) (*ObjectMetadata, error)
	GetProof(ctx context.Context, key string) (*ObjectReader, error)
	DeleteProof(ctx context.Context, key string) error
	UploadNotificationImage(ctx context.Context, rtID, eventType, filename string, r io.Reader, size int64) (*ObjectMetadata, error)
	GetNotificationImage(ctx context.Context, key string) (*ObjectReader, error)
	DeleteNotificationImage(ctx context.Context, key string) error
	UploadCommunityImage(ctx context.Context, rtID, category, filename string, r io.Reader, size int64) (*ObjectMetadata, error)
	UploadCommunityImageWithThumb(ctx context.Context, rtID, category, filename string, r io.Reader, size int64, makeThumb bool) (*ImageUploadResult, error)
	GetCommunityImage(ctx context.Context, key string) (*ObjectReader, error)
	DeleteCommunityImage(ctx context.Context, key string) error
	InitBucket(ctx context.Context) error
}

type S3Config struct {
	Endpoint          string
	AccessKeyID       string
	SecretAccessKey   string
	BucketName        string
	ArchiveBucketName string
	BackupBucketName  string
	UseSSL            bool
	Region            string
	MaxFileSize       int64
}

type S3Storage struct {
	client        *minio.Client
	bucketName    string
	archiveBucket string
	backupBucket  string
	maxFileSize   int64
	registry      *Registry
}

// ListIncompleteMultipartUploads exposes a read-only inventory of unfinished
// S3 multipart operations. Callers must scope the prefix to their own staging namespace.
func (s *S3Storage) ListIncompleteMultipartUploads(ctx context.Context, bucket, prefix string) ([]minio.ObjectMultipartInfo, error) {
	if bucket == "" || strings.Contains(prefix, "..") || strings.HasPrefix(prefix, "/") || strings.Contains(prefix, "\\") {
		return nil, ErrNotFound
	}
	var uploads []minio.ObjectMultipartInfo
	for upload := range s.client.ListIncompleteUploads(ctx, bucket, prefix, true) {
		if upload.Err != nil {
			return nil, fmt.Errorf("list incomplete uploads %s/%s: %w", bucket, prefix, upload.Err)
		}
		uploads = append(uploads, upload)
	}
	return uploads, nil
}

// SetRegistry attaches the PostgreSQL storage metadata registry so uploads,
// archived-file checks (410 Gone), and backup-window delete deferral run automatically.
func (s *S3Storage) SetRegistry(reg *Registry) {
	s.registry = reg
}

func NewS3Storage(cfg S3Config) (*S3Storage, error) {
	endpoint := cfg.Endpoint
	endpoint = strings.TrimPrefix(endpoint, "http://")
	endpoint = strings.TrimPrefix(endpoint, "https://")
	endpoint = strings.TrimRight(endpoint, "/")

	client, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
		Secure: cfg.UseSSL,
		Region: cfg.Region,
	})
	if err != nil {
		return nil, fmt.Errorf("create s3 client: %w", err)
	}

	bucketName := cfg.BucketName
	if bucketName == "" {
		bucketName = DefaultBucketName
	}
	archiveBucket := cfg.ArchiveBucketName
	if archiveBucket == "" {
		archiveBucket = DefaultArchiveBucketName
	}
	backupBucket := cfg.BackupBucketName
	if backupBucket == "" {
		backupBucket = DefaultBackupBucketName
	}

	maxSize := cfg.MaxFileSize
	if maxSize <= 0 {
		maxSize = DefaultMaxFileSize
	}

	return &S3Storage{
		client:        client,
		bucketName:    bucketName,
		archiveBucket: archiveBucket,
		backupBucket:  backupBucket,
		maxFileSize:   maxSize,
	}, nil
}

func (s *S3Storage) InitBucket(ctx context.Context) error {
	return s.InitAllBuckets(ctx)
}

func (s *S3Storage) checkArchived(ctx context.Context, key string) error {
	if s.registry == nil {
		return nil
	}
	archived, err := s.registry.IsKeyArchived(ctx, key)
	if err != nil {
		slog.Warn("archived tier lookup failed", "key", key, "error", err)
		return nil
	}
	if archived {
		return ErrFileArchived
	}
	return nil
}

func (s *S3Storage) removeActiveOrDefer(ctx context.Context, key string) error {
	if s.registry != nil {
		release, locked, err := s.registry.TryLockBackupMutation(ctx)
		if err != nil {
			return fmt.Errorf("acquire backup consistency lock: %w", err)
		}
		if locked {
			defer release()
			delCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := s.client.RemoveObject(delCtx, s.bucketName, key, minio.RemoveObjectOptions{}); err != nil {
				return fmt.Errorf("remove object: %w", err)
			}
			if err := s.registry.MarkObjectDeleted(ctx, s.bucketName, key); err != nil {
				return fmt.Errorf("mark removed object in registry: %w", err)
			}
			return nil
		}
		if err := s.registry.QueueDeferredDelete(ctx, s.bucketName, key, "backup_in_progress"); err != nil {
			return fmt.Errorf("defer active object deletion: %w", err)
		}
		slog.Info("deferred active object delete during system backup", "key", key)
		return nil
	}
	delCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.client.RemoveObject(delCtx, s.bucketName, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("remove object: %w", err)
	}
	if s.registry != nil {
		if err := s.registry.MarkObjectDeleted(ctx, s.bucketName, key); err != nil {
			return fmt.Errorf("mark removed object in registry: %w", err)
		}
	}
	return nil
}

func (s *S3Storage) acquireBackupMutation(ctx context.Context) (func(), error) {
	if s.registry == nil {
		return func() {}, nil
	}
	release, ok, err := s.registry.TryLockBackupMutation(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire backup consistency lock: %w", err)
	}
	if !ok {
		return nil, ErrBackupInProgress
	}
	return release, nil
}

func normalizeCommunityCategory(category string) string {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "activity", "announcement", "banner", "profile", "avatar", "resident", "patrol", "paket", "guest-book", "guest_book":
		if category == "guest_book" {
			return "guest-book"
		}
		return strings.ToLower(strings.TrimSpace(category))
	default:
		return "general"
	}
}

func (s *S3Storage) readLimitedUpload(r io.Reader, size int64) ([]byte, error) {
	if size <= 0 {
		return nil, ErrEmptyFile
	}
	if size > s.maxFileSize {
		return nil, ErrFileTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(r, s.maxFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("read upload body: %w", err)
	}
	if len(data) == 0 {
		return nil, ErrEmptyFile
	}
	if int64(len(data)) > s.maxFileSize {
		return nil, ErrFileTooLarge
	}
	return data, nil
}

func (s *S3Storage) prepareImage(ctx context.Context, raw []byte, profile OptimizationProfile, makeThumb bool) (*OptimizedImage, error) {
	enabled := true
	if s.registry != nil {
		var err error
		enabled, err = s.registry.ImageOptimizationEnabled(ctx)
		if err != nil {
			return nil, err
		}
	}
	if enabled {
		return OptimizeImage(ctx, raw, profile, makeThumb)
	}

	validated, err := OptimizeImage(ctx, raw, profile, false)
	if err != nil {
		return nil, err
	}
	mimeType, err := DetectImageMIME(raw)
	if err != nil {
		return nil, err
	}
	validated.Data = raw
	validated.ContentType = mimeType
	validated.Ext = allowedMimeTypes[mimeType]
	validated.Size = int64(len(raw))
	validated.OriginalSize = int64(len(raw))
	validated.SHA256 = SHA256Hex(raw)
	validated.IsOptimized = false
	validated.ThumbData = nil
	validated.ThumbType = ""
	validated.ThumbExt = ""
	validated.ThumbSize = 0
	validated.ThumbSHA256 = ""
	validated.ThumbWidth = 0
	validated.ThumbHeight = 0
	return validated, nil
}

func (s *S3Storage) UploadProof(ctx context.Context, rtID, paymentID, filename string, r io.Reader, size int64) (*ObjectMetadata, error) {
	raw, err := s.readLimitedUpload(r, size)
	if err != nil {
		return nil, err
	}

	opt, err := s.prepareImage(ctx, raw, ProfileProof, false)
	if err != nil {
		return nil, err
	}

	sanitizedName := filepath.Base(filename)
	sanitizedName = strings.ReplaceAll(sanitizedName, "/", "_")
	sanitizedName = strings.ReplaceAll(sanitizedName, "\\", "_")

	randomBytes := make([]byte, 8)
	_, _ = rand.Read(randomBytes)
	randomHex := hex.EncodeToString(randomBytes)

	now := time.Now().UTC()
	key := fmt.Sprintf("proofs/%s/%s_%d_%s%s", rtID, paymentID, now.UnixNano(), randomHex, opt.Ext)

	uploadCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	release, err := s.acquireBackupMutation(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	_, err = s.client.PutObject(uploadCtx, s.bucketName, key, bytes.NewReader(opt.Data), opt.Size, minio.PutObjectOptions{
		ContentType: opt.ContentType,
		UserMetadata: map[string]string{
			"original-name": sanitizedName,
			"rt-id":         rtID,
			"payment-id":    paymentID,
			"sha256":        opt.SHA256,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("put object: %w", err)
	}

	meta := &ObjectMetadata{
		Key:          key,
		OriginalName: sanitizedName,
		ContentType:  opt.ContentType,
		Size:         opt.Size,
		OriginalSize: opt.OriginalSize,
		Width:        opt.Width,
		Height:       opt.Height,
		HasAlpha:     opt.HasAlpha,
		SHA256:       opt.SHA256,
		IsOptimized:  true,
		UploadedAt:   now,
	}

	if s.registry != nil {
		if regErr := s.registry.RegisterProofObject(ctx, rtID, paymentID, meta, s.bucketName); regErr != nil {
			_ = s.client.RemoveObject(context.Background(), s.bucketName, key, minio.RemoveObjectOptions{})
			return nil, fmt.Errorf("register proof metadata: %w", regErr)
		}
	}

	return meta, nil
}

func (s *S3Storage) GetProof(ctx context.Context, key string) (*ObjectReader, error) {
	// Defense against path traversal or arbitrary keys
	if strings.Contains(key, "..") || !strings.HasPrefix(key, "proofs/") {
		return nil, ErrNotFound
	}
	if err := s.checkArchived(ctx, key); err != nil {
		return nil, err
	}

	getCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	stat, err := s.client.StatObject(getCtx, s.bucketName, key, minio.StatObjectOptions{})
	if err != nil {
		var errResp minio.ErrorResponse
		if errors.As(err, &errResp) && (errResp.Code == "NoSuchKey" || errResp.StatusCode == http.StatusNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("stat object: %w", err)
	}

	obj, err := s.client.GetObject(ctx, s.bucketName, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("get object: %w", err)
	}

	return &ObjectReader{
		Body:        obj,
		ContentType: stat.ContentType,
		Size:        stat.Size,
	}, nil
}

func (s *S3Storage) DeleteProof(ctx context.Context, key string) error {
	if strings.Contains(key, "..") || !strings.HasPrefix(key, "proofs/") {
		return ErrNotFound
	}
	return s.removeActiveOrDefer(ctx, key)
}

func (s *S3Storage) UploadCommunityImage(ctx context.Context, rtID, category, filename string, r io.Reader, size int64) (*ObjectMetadata, error) {
	category = normalizeCommunityCategory(category)
	raw, err := s.readLimitedUpload(r, size)
	if err != nil {
		return nil, err
	}

	opt, err := s.prepareImage(ctx, raw, ProfileForCategory(category), false)
	if err != nil {
		return nil, err
	}

	sanitizedName := filepath.Base(filename)
	sanitizedName = strings.ReplaceAll(sanitizedName, "/", "_")
	sanitizedName = strings.ReplaceAll(sanitizedName, "\\", "_")

	randomBytes := make([]byte, 16)
	if _, err := rand.Read(randomBytes); err != nil {
		return nil, fmt.Errorf("generate object key random component: %w", err)
	}
	randomHex := hex.EncodeToString(randomBytes)

	now := time.Now().UTC()
	key := fmt.Sprintf("community/%s/%s/%d_%s%s", rtID, category, now.UnixNano(), randomHex, opt.Ext)

	uploadCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	release, err := s.acquireBackupMutation(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	_, err = s.client.PutObject(uploadCtx, s.bucketName, key, bytes.NewReader(opt.Data), opt.Size, minio.PutObjectOptions{
		ContentType: opt.ContentType,
		UserMetadata: map[string]string{
			"original-name": sanitizedName,
			"rt-id":         rtID,
			"category":      category,
			"sha256":        opt.SHA256,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("put object: %w", err)
	}

	if s.registry != nil {
		mod, sub, normCat := TaxonomyForCategory(category)
		if _, regErr := s.registry.RegisterObject(ctx, ObjectRecord{
			OwnerScope:        "rt",
			RTID:              rtID,
			ModuleCode:        mod,
			SubmenuCode:       sub,
			Category:          normCat,
			EntityType:        normCat,
			ActiveBucket:      s.bucketName,
			ObjectKey:         key,
			OriginalFilename:  sanitizedName,
			MimeType:          opt.ContentType,
			IsImage:           true,
			Width:             opt.Width,
			Height:            opt.Height,
			HasAlpha:          opt.HasAlpha,
			SizeBytes:         opt.Size,
			OriginalSizeBytes: opt.OriginalSize,
			SHA256Checksum:    opt.SHA256,
			IsOptimized:       true,
			StorageTier:       "active",
			UploadedAt:        now,
		}); regErr != nil {
			_ = s.client.RemoveObject(context.Background(), s.bucketName, key, minio.RemoveObjectOptions{})
			return nil, fmt.Errorf("register uploaded community image: %w", regErr)
		}
	}

	return &ObjectMetadata{
		Key:          key,
		OriginalName: sanitizedName,
		ContentType:  opt.ContentType,
		Size:         opt.Size,
		OriginalSize: opt.OriginalSize,
		Width:        opt.Width,
		Height:       opt.Height,
		HasAlpha:     opt.HasAlpha,
		SHA256:       opt.SHA256,
		IsOptimized:  true,
		UploadedAt:   now,
	}, nil
}

func (s *S3Storage) UploadCommunityImageWithThumb(ctx context.Context, rtID, category, filename string, r io.Reader, size int64, makeThumb bool) (*ImageUploadResult, error) {
	category = normalizeCommunityCategory(category)
	raw, err := s.readLimitedUpload(r, size)
	if err != nil {
		return nil, err
	}

	opt, err := s.prepareImage(ctx, raw, ProfileForCategory(category), makeThumb)
	if err != nil {
		return nil, err
	}

	sanitizedName := filepath.Base(filename)
	sanitizedName = strings.ReplaceAll(sanitizedName, "/", "_")
	sanitizedName = strings.ReplaceAll(sanitizedName, "\\", "_")

	// 128-bit cryptographic random component for unguessable object keys.
	randomBytes := make([]byte, 16)
	if _, err := rand.Read(randomBytes); err != nil {
		return nil, fmt.Errorf("generate object key random component: %w", err)
	}
	randomHex := hex.EncodeToString(randomBytes)

	now := time.Now().UTC()
	baseKey := fmt.Sprintf("community/%s/%s/%d_%s", rtID, category, now.UnixNano(), randomHex)
	origKey := baseKey + opt.Ext

	uploadCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	release, err := s.acquireBackupMutation(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	// Store ONLY the optimized image (original raw image is NOT retained).
	if _, err := s.client.PutObject(uploadCtx, s.bucketName, origKey, bytes.NewReader(opt.Data), opt.Size, minio.PutObjectOptions{
		ContentType: opt.ContentType,
		UserMetadata: map[string]string{
			"original-name": sanitizedName,
			"rt-id":         rtID,
			"category":      category,
			"sha256":        opt.SHA256,
		},
	}); err != nil {
		return nil, fmt.Errorf("upload optimized image: %w", err)
	}

	var thumbKey string
	if makeThumb && len(opt.ThumbData) > 0 {
		thumbKey = baseKey + "_thumb" + opt.ThumbExt
		if _, err := s.client.PutObject(uploadCtx, s.bucketName, thumbKey, bytes.NewReader(opt.ThumbData), opt.ThumbSize, minio.PutObjectOptions{
			ContentType: opt.ThumbType,
			UserMetadata: map[string]string{
				"original-name": sanitizedName,
				"rt-id":         rtID,
				"category":      category,
				"sha256":        opt.ThumbSHA256,
			},
		}); err != nil {
			if remErr := s.client.RemoveObject(context.Background(), s.bucketName, origKey, minio.RemoveObjectOptions{}); remErr != nil {
				slog.Warn("thumbnail cleanup failed", "object_key", origKey, "rt_id", rtID, "error", remErr)
			}
			return nil, fmt.Errorf("upload thumbnail: %w", err)
		}
	}

	if s.registry != nil {
		mod, sub, normCat := TaxonomyForCategory(category)
		isProfile := normCat == "profile"
		if _, regErr := s.registry.RegisterObject(ctx, ObjectRecord{
			OwnerScope:        "rt",
			RTID:              rtID,
			ModuleCode:        mod,
			SubmenuCode:       sub,
			Category:          normCat,
			EntityType:        "resident",
			ActiveBucket:      s.bucketName,
			ObjectKey:         origKey,
			OriginalFilename:  sanitizedName,
			MimeType:          opt.ContentType,
			IsImage:           true,
			Width:             opt.Width,
			Height:            opt.Height,
			HasAlpha:          opt.HasAlpha,
			SizeBytes:         opt.Size,
			OriginalSizeBytes: opt.OriginalSize,
			SHA256Checksum:    opt.SHA256,
			IsOptimized:       true,
			StorageTier:       "active",
			IsArchiveExempt:   isProfile,
			ExemptReason:      "active_resident_profile",
			UploadedAt:        now,
		}); regErr != nil {
			_ = s.client.RemoveObject(context.Background(), s.bucketName, origKey, minio.RemoveObjectOptions{})
			if thumbKey != "" {
				_ = s.client.RemoveObject(context.Background(), s.bucketName, thumbKey, minio.RemoveObjectOptions{})
			}
			return nil, fmt.Errorf("register optimized image metadata: %w", regErr)
		}
		if thumbKey != "" {
			if _, regErr := s.registry.RegisterObject(ctx, ObjectRecord{
				OwnerScope:       "rt",
				RTID:             rtID,
				ModuleCode:       mod,
				SubmenuCode:      sub,
				Category:         "profile_thumb",
				EntityType:       "resident",
				ActiveBucket:     s.bucketName,
				ObjectKey:        thumbKey,
				OriginalFilename: sanitizedName,
				MimeType:         opt.ThumbType,
				IsImage:          true,
				Width:            opt.ThumbWidth,
				Height:           opt.ThumbHeight,
				HasAlpha:         opt.HasAlpha,
				SizeBytes:        opt.ThumbSize,
				SHA256Checksum:   opt.ThumbSHA256,
				IsOptimized:      true,
				StorageTier:      "active",
				IsArchiveExempt:  isProfile,
				ExemptReason:     "active_resident_profile",
				UploadedAt:       now,
			}); regErr != nil {
				_ = s.client.RemoveObject(context.Background(), s.bucketName, origKey, minio.RemoveObjectOptions{})
				_ = s.client.RemoveObject(context.Background(), s.bucketName, thumbKey, minio.RemoveObjectOptions{})
				return nil, fmt.Errorf("register thumbnail metadata: %w", regErr)
			}
		}
	}

	origMetadata := ObjectMetadata{
		Key:          origKey,
		OriginalName: sanitizedName,
		ContentType:  opt.ContentType,
		Size:         opt.Size,
		OriginalSize: opt.OriginalSize,
		Width:        opt.Width,
		Height:       opt.Height,
		HasAlpha:     opt.HasAlpha,
		SHA256:       opt.SHA256,
		IsOptimized:  true,
		UploadedAt:   now,
	}

	return &ImageUploadResult{
		OriginalKey: origKey,
		ThumbKey:    thumbKey,
		Original:    origMetadata,
	}, nil
}

// decodeAndValidateImage checks dimensions/pixel count before full decode to
// mitigate decompression bombs, then fully decodes with EXIF orientation applied.
func decodeAndValidateImage(data []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrImageDecode, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, ErrImageCorrupted
	}
	if cfg.Width > MaxImageDimension || cfg.Height > MaxImageDimension {
		return nil, ErrImageTooLarge
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxImagePixels {
		return nil, ErrImageTooLarge
	}
	img, err := imaging.Decode(bytes.NewReader(data), imaging.AutoOrientation(true))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrImageDecode, err)
	}
	return img, nil
}

// makeThumbnailJPEG produces a 200x200 JPEG thumbnail, handling transparency by
// compositing onto a white background.
//
// Large images are center-cropped to fill 200x200 (imaging.Fill). Images smaller
// than 200x200 in either dimension are not upscaled: they are scaled down only
// to fit within 200x200 preserving aspect ratio, then centered on a 200x200
// white canvas to avoid blur from excessive upscaling.
func makeThumbnailJPEG(img image.Image) ([]byte, error) {
	if !isOpaque(img) {
		bounds := img.Bounds()
		bg := imaging.New(bounds.Dx(), bounds.Dy(), color.White)
		img = imaging.Overlay(bg, img, image.Pt(0, 0), 1.0)
	}

	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	var thumb image.Image
	if w > 0 && h > 0 && (w < thumbnailSize || h < thumbnailSize) {
		fitted := imaging.Fit(img, thumbnailSize, thumbnailSize, imaging.Lanczos)
		canvas := imaging.New(thumbnailSize, thumbnailSize, color.White)
		fb := fitted.Bounds()
		x := (thumbnailSize - fb.Dx()) / 2
		y := (thumbnailSize - fb.Dy()) / 2
		thumb = imaging.Paste(canvas, fitted, image.Pt(x, y))
	} else {
		thumb = imaging.Fill(img, thumbnailSize, thumbnailSize, imaging.Center, imaging.Lanczos)
	}

	var buf bytes.Buffer
	if err := imaging.Encode(&buf, thumb, imaging.JPEG, imaging.JPEGQuality(thumbnailJPEGQuality)); err != nil {
		return nil, fmt.Errorf("encode thumbnail jpeg: %w", err)
	}
	return buf.Bytes(), nil
}

// makeThumbnail produces a 200x200 JPEG thumbnail, handling transparency by
// compositing onto a white background.
func (s *S3Storage) makeThumbnail(img image.Image) ([]byte, error) {
	return makeThumbnailJPEG(img)
}

// isOpaque reports whether the image is fully opaque.
func isOpaque(img image.Image) bool {
	if img == nil {
		return false
	}
	if o, ok := img.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	return false
}

type ImageUploadResult struct {
	OriginalKey string
	ThumbKey    string
	Original    ObjectMetadata
}

func (s *S3Storage) GetCommunityImage(ctx context.Context, key string) (*ObjectReader, error) {
	if strings.Contains(key, "..") || !strings.HasPrefix(key, "community/") {
		return nil, ErrNotFound
	}
	if err := s.checkArchived(ctx, key); err != nil {
		return nil, err
	}

	getCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	stat, err := s.client.StatObject(getCtx, s.bucketName, key, minio.StatObjectOptions{})
	if err != nil {
		var errResp minio.ErrorResponse
		if errors.As(err, &errResp) && (errResp.Code == "NoSuchKey" || errResp.StatusCode == http.StatusNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("stat object: %w", err)
	}

	obj, err := s.client.GetObject(ctx, s.bucketName, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("get object: %w", err)
	}

	return &ObjectReader{
		Body:        obj,
		ContentType: stat.ContentType,
		Size:        stat.Size,
	}, nil
}

func (s *S3Storage) DeleteCommunityImage(ctx context.Context, key string) error {
	if strings.Contains(key, "..") || !strings.HasPrefix(key, "community/") {
		return ErrNotFound
	}
	return s.removeActiveOrDefer(ctx, key)
}

func (s *S3Storage) UploadNotificationImage(ctx context.Context, rtID, eventType, filename string, r io.Reader, size int64) (*ObjectMetadata, error) {
	if eventType != "waste_truck_arrival" && eventType != "manual_push" && eventType != "manual_push_rt_perangkat" && eventType != "rw_cash_in" && eventType != "rw_cash_out" && eventType != "rw_manual" {
		return nil, errors.New("storage: images only allowed for waste_truck_arrival, manual_push, manual_push_rt_perangkat, rw_cash_in, rw_cash_out, or rw_manual")
	}
	raw, err := s.readLimitedUpload(r, size)
	if err != nil {
		return nil, err
	}

	opt, err := s.prepareImage(ctx, raw, ProfileOperational, false)
	if err != nil {
		return nil, err
	}

	sanitizedName := filepath.Base(filename)
	sanitizedName = strings.ReplaceAll(sanitizedName, "/", "_")
	sanitizedName = strings.ReplaceAll(sanitizedName, "\\", "_")

	// 128-bit cryptographic random component for unguessable object keys.
	randomBytes := make([]byte, 16)
	if _, err := rand.Read(randomBytes); err != nil {
		return nil, fmt.Errorf("generate object key random component: %w", err)
	}
	randomHex := hex.EncodeToString(randomBytes)

	now := time.Now().UTC()
	var category string
	isRW := false
	if eventType == "waste_truck_arrival" {
		category = "waste-truck"
	} else if eventType == "rw_cash_in" || eventType == "rw_cash_out" {
		category = "rw-kas"
		isRW = true
	} else if eventType == "rw_manual" {
		category = "rw-manual"
		isRW = true
	} else {
		category = "manual"
	}
	key := fmt.Sprintf("notifications/%s/%s/%d_%s%s", category, rtID, now.UnixNano(), randomHex, opt.Ext)

	uploadCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	release, err := s.acquireBackupMutation(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	_, err = s.client.PutObject(uploadCtx, s.bucketName, key, bytes.NewReader(opt.Data), opt.Size, minio.PutObjectOptions{
		ContentType: opt.ContentType,
		UserMetadata: map[string]string{
			"original-name": sanitizedName,
			"rt-id":         rtID,
			"event-type":    eventType,
			"sha256":        opt.SHA256,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("put object: %w", err)
	}

	if s.registry != nil {
		mod, sub, normCat := TaxonomyForCategory(category)
		rec := ObjectRecord{
			OwnerScope:        "rt",
			RTID:              rtID,
			ModuleCode:        mod,
			SubmenuCode:       sub,
			Category:          normCat,
			EntityType:        "notification_image",
			ActiveBucket:      s.bucketName,
			ObjectKey:         key,
			OriginalFilename:  sanitizedName,
			MimeType:          opt.ContentType,
			IsImage:           true,
			Width:             opt.Width,
			Height:            opt.Height,
			HasAlpha:          opt.HasAlpha,
			SizeBytes:         opt.Size,
			OriginalSizeBytes: opt.OriginalSize,
			SHA256Checksum:    opt.SHA256,
			IsOptimized:       true,
			StorageTier:       "active",
			UploadedAt:        now,
		}
		if isRW {
			rec.OwnerScope = "rw"
			rec.RWID = rtID
			rec.RTID = ""
		}
		if _, regErr := s.registry.RegisterObject(ctx, rec); regErr != nil {
			_ = s.client.RemoveObject(context.Background(), s.bucketName, key, minio.RemoveObjectOptions{})
			return nil, fmt.Errorf("register notification image metadata: %w", regErr)
		}
	}

	return &ObjectMetadata{
		Key:          key,
		OriginalName: sanitizedName,
		ContentType:  opt.ContentType,
		Size:         opt.Size,
		OriginalSize: opt.OriginalSize,
		Width:        opt.Width,
		Height:       opt.Height,
		HasAlpha:     opt.HasAlpha,
		SHA256:       opt.SHA256,
		IsOptimized:  true,
		UploadedAt:   now,
	}, nil
}

func (s *S3Storage) GetNotificationImage(ctx context.Context, key string) (*ObjectReader, error) {
	if strings.Contains(key, "..") || !strings.HasPrefix(key, "notifications/") {
		return nil, ErrNotFound
	}
	if err := s.checkArchived(ctx, key); err != nil {
		return nil, err
	}

	getCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	stat, err := s.client.StatObject(getCtx, s.bucketName, key, minio.StatObjectOptions{})
	if err != nil {
		var errResp minio.ErrorResponse
		if errors.As(err, &errResp) && (errResp.Code == "NoSuchKey" || errResp.StatusCode == http.StatusNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("stat object: %w", err)
	}

	obj, err := s.client.GetObject(ctx, s.bucketName, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("get object: %w", err)
	}

	return &ObjectReader{
		Body:        obj,
		ContentType: stat.ContentType,
		Size:        stat.Size,
	}, nil
}

func (s *S3Storage) DeleteNotificationImage(ctx context.Context, key string) error {
	if strings.Contains(key, "..") || !strings.HasPrefix(key, "notifications/") {
		return ErrNotFound
	}
	return s.removeActiveOrDefer(ctx, key)
}
