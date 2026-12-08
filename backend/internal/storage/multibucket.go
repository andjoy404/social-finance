package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
)

const (
	DefaultArchiveBucketName = "social-finance-archive"
	DefaultBackupBucketName  = "social-finance-backups"
)

// BucketObjectInfo describes an object returned by ListBucketObjects.
type BucketObjectInfo struct {
	Key          string
	Size         int64
	ContentType  string
	LastModified time.Time
	ETag         string
}

// BucketStat describes object metadata returned by StatBucketObject.
type BucketStat struct {
	Key          string
	Size         int64
	ContentType  string
	LastModified time.Time
	ETag         string
	UserMetadata map[string]string
}

// CompletedPart identifies a single uploaded part for S3 Multipart completion.
type CompletedPart struct {
	PartNumber int
	ETag       string
}

// MultiBucketService extends Service with explicit multi-bucket, archive,
// system backup, and streaming S3 multipart capabilities.
type MultiBucketService interface {
	Service
	Ping(ctx context.Context) error
	ActiveBucketName() string
	ArchiveBucketName() string
	BackupBucketName() string
	InitAllBuckets(ctx context.Context) error
	BucketExists(ctx context.Context, bucket string) (bool, error)
	PutBucketObject(ctx context.Context, bucket, key, contentType string, r io.Reader, size int64, meta map[string]string) error
	GetBucketObject(ctx context.Context, bucket, key string) (*ObjectReader, error)
	StatBucketObject(ctx context.Context, bucket, key string) (*BucketStat, error)
	RemoveBucketObject(ctx context.Context, bucket, key string) error
	ListBucketObjects(ctx context.Context, bucket, prefix string) ([]BucketObjectInfo, error)
	// Streaming S3 multipart primitives for large chunked backup imports.
	NewMultipartUpload(ctx context.Context, bucket, key, contentType string) (string, error)
	PutObjectPart(ctx context.Context, bucket, key, uploadID string, partNumber int, r io.Reader, size int64) (string, error)
	CompleteMultipartUpload(ctx context.Context, bucket, key, uploadID string, parts []CompletedPart) error
	AbortMultipartUpload(ctx context.Context, bucket, key, uploadID string) error
}

// StreamSHA256 reads all bytes from an object in bucket and returns (size, sha256Hex).
func StreamBucketObjectSHA256(ctx context.Context, mb MultiBucketService, bucket, key string) (int64, string, error) {
	rd, err := mb.GetBucketObject(ctx, bucket, key)
	if err != nil {
		return 0, "", err
	}
	defer rd.Body.Close()

	h := sha256.New()
	n, err := io.Copy(h, rd.Body)
	if err != nil {
		return 0, "", fmt.Errorf("hash object %s/%s: %w", bucket, key, err)
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// --- S3Storage MultiBucketService implementation ---

func (s *S3Storage) ActiveBucketName() string {
	return s.bucketName
}

func (s *S3Storage) ArchiveBucketName() string {
	if s.archiveBucket == "" {
		return DefaultArchiveBucketName
	}
	return s.archiveBucket
}

func (s *S3Storage) BackupBucketName() string {
	if s.backupBucket == "" {
		return DefaultBackupBucketName
	}
	return s.backupBucket
}

func (s *S3Storage) Ping(ctx context.Context) error {
	pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := s.client.BucketExists(pCtx, s.ActiveBucketName())
	if err != nil {
		return fmt.Errorf("storage ping: %w", err)
	}
	return nil
}

func (s *S3Storage) BucketExists(ctx context.Context, bucket string) (bool, error) {
	cCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return s.client.BucketExists(cCtx, bucket)
}

func (s *S3Storage) InitAllBuckets(ctx context.Context) error {
	buckets := []string{s.ActiveBucketName(), s.ArchiveBucketName(), s.BackupBucketName()}
	for _, b := range buckets {
		if b == "" {
			continue
		}
		bCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		exists, err := s.client.BucketExists(bCtx, b)
		if err != nil {
			cancel()
			return fmt.Errorf("check bucket %s: %w", b, err)
		}
		if !exists {
			if err := s.client.MakeBucket(bCtx, b, minio.MakeBucketOptions{}); err != nil {
				cancel()
				return fmt.Errorf("make bucket %s: %w", b, err)
			}
		}
		cancel()
	}
	return nil
}

func validateSafeObjectKey(key string) error {
	if key == "" || strings.Contains(key, "..") || strings.HasPrefix(key, "/") || strings.Contains(key, "\\") || strings.ContainsRune(key, 0) {
		return ErrNotFound
	}
	return nil
}

func (s *S3Storage) PutBucketObject(ctx context.Context, bucket, key, contentType string, r io.Reader, size int64, meta map[string]string) error {
	if err := validateSafeObjectKey(key); err != nil {
		return err
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	_, err := s.client.PutObject(ctx, bucket, key, r, size, minio.PutObjectOptions{
		ContentType:  contentType,
		UserMetadata: meta,
	})
	if err != nil {
		return fmt.Errorf("put object %s/%s: %w", bucket, key, err)
	}
	return nil
}

func (s *S3Storage) GetBucketObject(ctx context.Context, bucket, key string) (*ObjectReader, error) {
	if err := validateSafeObjectKey(key); err != nil {
		return nil, err
	}
	statCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	stat, err := s.client.StatObject(statCtx, bucket, key, minio.StatObjectOptions{})
	if err != nil {
		var errResp minio.ErrorResponse
		if errors.As(err, &errResp) && (errResp.Code == "NoSuchKey" || errResp.StatusCode == http.StatusNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("stat object %s/%s: %w", bucket, key, err)
	}
	obj, err := s.client.GetObject(ctx, bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("get object %s/%s: %w", bucket, key, err)
	}
	return &ObjectReader{
		Body:        obj,
		ContentType: stat.ContentType,
		Size:        stat.Size,
	}, nil
}

func (s *S3Storage) StatBucketObject(ctx context.Context, bucket, key string) (*BucketStat, error) {
	if err := validateSafeObjectKey(key); err != nil {
		return nil, err
	}
	statCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	stat, err := s.client.StatObject(statCtx, bucket, key, minio.StatObjectOptions{})
	if err != nil {
		var errResp minio.ErrorResponse
		if errors.As(err, &errResp) && (errResp.Code == "NoSuchKey" || errResp.StatusCode == http.StatusNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("stat object %s/%s: %w", bucket, key, err)
	}
	return &BucketStat{
		Key:          stat.Key,
		Size:         stat.Size,
		ContentType:  stat.ContentType,
		LastModified: stat.LastModified,
		ETag:         stat.ETag,
		UserMetadata: stat.UserMetadata,
	}, nil
}

func (s *S3Storage) RemoveBucketObject(ctx context.Context, bucket, key string) error {
	if err := validateSafeObjectKey(key); err != nil {
		return err
	}
	delCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := s.client.RemoveObject(delCtx, bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("remove object %s/%s: %w", bucket, key, err)
	}
	return nil
}

func (s *S3Storage) ListBucketObjects(ctx context.Context, bucket, prefix string) ([]BucketObjectInfo, error) {
	var out []BucketObjectInfo
	ch := s.client.ListObjects(ctx, bucket, minio.ListObjectsOptions{
		Prefix:    prefix,
		Recursive: true,
	})
	for obj := range ch {
		if obj.Err != nil {
			return nil, fmt.Errorf("list objects %s/%s: %w", bucket, prefix, obj.Err)
		}
		out = append(out, BucketObjectInfo{
			Key:          obj.Key,
			Size:         obj.Size,
			ContentType:  obj.ContentType,
			LastModified: obj.LastModified,
			ETag:         obj.ETag,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (s *S3Storage) NewMultipartUpload(ctx context.Context, bucket, key, contentType string) (string, error) {
	if err := validateSafeObjectKey(key); err != nil {
		return "", err
	}
	core := minio.Core{Client: s.client}
	return core.NewMultipartUpload(ctx, bucket, key, minio.PutObjectOptions{ContentType: contentType})
}

func (s *S3Storage) PutObjectPart(ctx context.Context, bucket, key, uploadID string, partNumber int, r io.Reader, size int64) (string, error) {
	if err := validateSafeObjectKey(key); err != nil {
		return "", err
	}
	return s.putObjectPart(ctx, bucket, key, uploadID, partNumber, r, size)
}

// putObjectPart permits the disposable process-kill child test to exercise the
// exact S3 multipart request while streaming an intentionally slow source.
func (s *S3Storage) putObjectPart(ctx context.Context, bucket, key, uploadID string, partNumber int, r io.Reader, size int64) (string, error) {
	core := minio.Core{Client: s.client}
	part, err := core.PutObjectPart(ctx, bucket, key, uploadID, partNumber, r, size, minio.PutObjectPartOptions{})
	if err != nil {
		return "", fmt.Errorf("put object part %d: %w", partNumber, err)
	}
	return part.ETag, nil
}

func (s *S3Storage) CompleteMultipartUpload(ctx context.Context, bucket, key, uploadID string, parts []CompletedPart) error {
	if err := validateSafeObjectKey(key); err != nil {
		return err
	}
	core := minio.Core{Client: s.client}
	mParts := make([]minio.CompletePart, len(parts))
	for i, p := range parts {
		mParts[i] = minio.CompletePart{PartNumber: p.PartNumber, ETag: p.ETag}
	}
	sort.Slice(mParts, func(i, j int) bool { return mParts[i].PartNumber < mParts[j].PartNumber })
	_, err := core.CompleteMultipartUpload(ctx, bucket, key, uploadID, mParts, minio.PutObjectOptions{})
	return err
}

func (s *S3Storage) AbortMultipartUpload(ctx context.Context, bucket, key, uploadID string) error {
	if err := validateSafeObjectKey(key); err != nil {
		return err
	}
	core := minio.Core{Client: s.client}
	return core.AbortMultipartUpload(ctx, bucket, key, uploadID)
}

// --- MockStorage MultiBucketService implementation (in-memory for isolated tests) ---

type mockMultipart struct {
	bucket      string
	key         string
	contentType string
	parts       map[int][]byte
}

func (m *MockStorage) ensureMultiInitLocked() {
	if m.extraBuckets == nil {
		m.extraBuckets = make(map[string]map[string][]byte)
	}
	if m.extraMeta == nil {
		m.extraMeta = make(map[string]map[string]*BucketStat)
	}
	if m.multiparts == nil {
		m.multiparts = make(map[string]*mockMultipart)
	}
}

func (m *MockStorage) ActiveBucketName() string  { return DefaultBucketName }
func (m *MockStorage) ArchiveBucketName() string { return DefaultArchiveBucketName }
func (m *MockStorage) BackupBucketName() string  { return DefaultBackupBucketName }

func (m *MockStorage) Ping(ctx context.Context) error {
	return m.InitErr
}

func (m *MockStorage) InitAllBuckets(ctx context.Context) error {
	return m.InitErr
}

func (m *MockStorage) BucketExists(ctx context.Context, bucket string) (bool, error) {
	if m.InitErr != nil {
		return false, m.InitErr
	}
	return true, nil
}

func (m *MockStorage) PutBucketObject(ctx context.Context, bucket, key, contentType string, r io.Reader, size int64, meta map[string]string) error {
	if m.UploadErr != nil {
		return m.UploadErr
	}
	if err := validateSafeObjectKey(key); err != nil {
		return err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureMultiInitLocked()
	if bucket == m.ActiveBucketName() {
		m.objects[key] = data
		m.metadata[key] = &ObjectMetadata{
			Key:         key,
			ContentType: contentType,
			Size:        int64(len(data)),
			UploadedAt:  time.Now(),
			SHA256:      SHA256Hex(data),
		}
		return nil
	}
	if m.extraBuckets[bucket] == nil {
		m.extraBuckets[bucket] = make(map[string][]byte)
		m.extraMeta[bucket] = make(map[string]*BucketStat)
	}
	m.extraBuckets[bucket][key] = data
	m.extraMeta[bucket][key] = &BucketStat{
		Key:          key,
		Size:         int64(len(data)),
		ContentType:  contentType,
		LastModified: time.Now(),
		ETag:         SHA256Hex(data)[:32],
		UserMetadata: meta,
	}
	return nil
}

func (m *MockStorage) GetBucketObject(ctx context.Context, bucket, key string) (*ObjectReader, error) {
	if m.GetErr != nil {
		return nil, m.GetErr
	}
	if err := validateSafeObjectKey(key); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if bucket == m.ActiveBucketName() {
		data, ok := m.objects[key]
		if !ok {
			return nil, ErrNotFound
		}
		ct := "application/octet-stream"
		if meta := m.metadata[key]; meta != nil && meta.ContentType != "" {
			ct = meta.ContentType
		}
		return &ObjectReader{
			Body:        io.NopCloser(bytes.NewReader(append([]byte(nil), data...))),
			ContentType: ct,
			Size:        int64(len(data)),
		}, nil
	}
	if m.extraBuckets == nil || m.extraBuckets[bucket] == nil {
		return nil, ErrNotFound
	}
	data, ok := m.extraBuckets[bucket][key]
	if !ok {
		return nil, ErrNotFound
	}
	ct := "application/octet-stream"
	if stat := m.extraMeta[bucket][key]; stat != nil && stat.ContentType != "" {
		ct = stat.ContentType
	}
	return &ObjectReader{
		Body:        io.NopCloser(bytes.NewReader(append([]byte(nil), data...))),
		ContentType: ct,
		Size:        int64(len(data)),
	}, nil
}

func (m *MockStorage) StatBucketObject(ctx context.Context, bucket, key string) (*BucketStat, error) {
	if m.GetErr != nil {
		return nil, m.GetErr
	}
	if err := validateSafeObjectKey(key); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if bucket == m.ActiveBucketName() {
		data, ok := m.objects[key]
		if !ok {
			return nil, ErrNotFound
		}
		ct := "application/octet-stream"
		var lm time.Time
		if meta := m.metadata[key]; meta != nil {
			ct = meta.ContentType
			lm = meta.UploadedAt
		}
		return &BucketStat{Key: key, Size: int64(len(data)), ContentType: ct, LastModified: lm}, nil
	}
	if m.extraBuckets == nil || m.extraBuckets[bucket] == nil {
		return nil, ErrNotFound
	}
	if _, ok := m.extraBuckets[bucket][key]; !ok {
		return nil, ErrNotFound
	}
	st := m.extraMeta[bucket][key]
	cp := *st
	return &cp, nil
}

func (m *MockStorage) RemoveBucketObject(ctx context.Context, bucket, key string) error {
	if m.DeleteErr != nil {
		return m.DeleteErr
	}
	if err := validateSafeObjectKey(key); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if bucket == m.ActiveBucketName() {
		delete(m.objects, key)
		delete(m.metadata, key)
		return nil
	}
	if m.extraBuckets != nil && m.extraBuckets[bucket] != nil {
		delete(m.extraBuckets[bucket], key)
		delete(m.extraMeta[bucket], key)
	}
	return nil
}

func (m *MockStorage) ListBucketObjects(ctx context.Context, bucket, prefix string) ([]BucketObjectInfo, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []BucketObjectInfo
	if bucket == m.ActiveBucketName() {
		for k, v := range m.objects {
			if strings.HasPrefix(k, prefix) {
				ct := "application/octet-stream"
				var lm time.Time
				if meta := m.metadata[k]; meta != nil {
					ct = meta.ContentType
					lm = meta.UploadedAt
				}
				out = append(out, BucketObjectInfo{Key: k, Size: int64(len(v)), ContentType: ct, LastModified: lm})
			}
		}
	} else if m.extraBuckets != nil && m.extraBuckets[bucket] != nil {
		for k, v := range m.extraBuckets[bucket] {
			if strings.HasPrefix(k, prefix) {
				ct := "application/octet-stream"
				var lm time.Time
				if st := m.extraMeta[bucket][k]; st != nil {
					ct = st.ContentType
					lm = st.LastModified
				}
				out = append(out, BucketObjectInfo{Key: k, Size: int64(len(v)), ContentType: ct, LastModified: lm})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (m *MockStorage) NewMultipartUpload(ctx context.Context, bucket, key, contentType string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureMultiInitLocked()
	id := fmt.Sprintf("mock-mp-%d", time.Now().UnixNano())
	m.multiparts[id] = &mockMultipart{bucket: bucket, key: key, contentType: contentType, parts: make(map[int][]byte)}
	return id, nil
}

func (m *MockStorage) PutObjectPart(ctx context.Context, bucket, key, uploadID string, partNumber int, r io.Reader, size int64) (string, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	mp, ok := m.multiparts[uploadID]
	if !ok {
		return "", errors.New("mock multipart upload not found")
	}
	mp.parts[partNumber] = data
	return SHA256Hex(data)[:32], nil
}

func (m *MockStorage) CompleteMultipartUpload(ctx context.Context, bucket, key, uploadID string, parts []CompletedPart) error {
	m.mu.Lock()
	mp, ok := m.multiparts[uploadID]
	if !ok {
		m.mu.Unlock()
		return errors.New("mock multipart upload not found")
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].PartNumber < parts[j].PartNumber })
	var combined bytes.Buffer
	for _, p := range parts {
		combined.Write(mp.parts[p.PartNumber])
	}
	ct := mp.contentType
	delete(m.multiparts, uploadID)
	m.mu.Unlock()
	return m.PutBucketObject(ctx, bucket, key, ct, bytes.NewReader(combined.Bytes()), int64(combined.Len()), nil)
}

func (m *MockStorage) AbortMultipartUpload(ctx context.Context, bucket, key, uploadID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.multiparts, uploadID)
	return nil
}
