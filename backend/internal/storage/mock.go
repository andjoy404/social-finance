package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type MockStorage struct {
	mu          sync.RWMutex
	objects     map[string][]byte
	metadata    map[string]*ObjectMetadata
	MaxFileSize int64
	InitErr     error
	UploadErr   error
	GetErr      error
	DeleteErr   error
}

func NewMockStorage() *MockStorage {
	return &MockStorage{
		objects:     make(map[string][]byte),
		metadata:    make(map[string]*ObjectMetadata),
		MaxFileSize: DefaultMaxFileSize,
	}
}

func (m *MockStorage) InitBucket(ctx context.Context) error {
	if m.InitErr != nil {
		return m.InitErr
	}
	return nil
}

func (m *MockStorage) UploadProof(ctx context.Context, rtID, paymentID, filename string, r io.Reader, size int64) (*ObjectMetadata, error) {
	if m.UploadErr != nil {
		return nil, m.UploadErr
	}
	if size <= 0 {
		return nil, ErrEmptyFile
	}
	limit := m.MaxFileSize
	if limit <= 0 {
		limit = DefaultMaxFileSize
	}
	if size > limit {
		return nil, ErrFileTooLarge
	}

	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) == 0 {
		return nil, ErrEmptyFile
	}

	contentType := http.DetectContentType(data)
	if contentType == "application/octet-stream" && len(data) >= 12 {
		if string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
			contentType = "image/webp"
		}
	}

	ext, ok := allowedMimeTypes[contentType]
	if !ok {
		return nil, ErrInvalidFormat
	}

	sanitizedName := filepath.Base(filename)
	randomBytes := make([]byte, 8)
	_, _ = rand.Read(randomBytes)
	randomHex := hex.EncodeToString(randomBytes)

	now := time.Now()
	key := fmt.Sprintf("proofs/%s/%s_%d_%s%s", rtID, paymentID, now.UnixNano(), randomHex, ext)

	meta := &ObjectMetadata{
		Key:          key,
		OriginalName: sanitizedName,
		ContentType:  contentType,
		Size:         int64(len(data)),
		UploadedAt:   now,
	}

	m.mu.Lock()
	m.objects[key] = data
	m.metadata[key] = meta
	m.mu.Unlock()

	return meta, nil
}

func (m *MockStorage) GetProof(ctx context.Context, key string) (*ObjectReader, error) {
	if m.GetErr != nil {
		return nil, m.GetErr
	}
	if strings.Contains(key, "..") || !strings.HasPrefix(key, "proofs/") {
		return nil, ErrNotFound
	}

	m.mu.RLock()
	data, ok := m.objects[key]
	meta := m.metadata[key]
	m.mu.RUnlock()

	if !ok {
		return nil, ErrNotFound
	}

	ct := "application/octet-stream"
	if meta != nil && meta.ContentType != "" {
		ct = meta.ContentType
	}

	return &ObjectReader{
		Body:        io.NopCloser(bytes.NewReader(data)),
		ContentType: ct,
		Size:        int64(len(data)),
	}, nil
}

func (m *MockStorage) DeleteProof(ctx context.Context, key string) error {
	if m.DeleteErr != nil {
		return m.DeleteErr
	}
	if strings.Contains(key, "..") || !strings.HasPrefix(key, "proofs/") {
		return ErrNotFound
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.objects[key]; !ok {
		return ErrNotFound
	}
	delete(m.objects, key)
	delete(m.metadata, key)
	return nil
}

func (m *MockStorage) UploadNotificationImage(ctx context.Context, rtID, eventType, filename string, r io.Reader, size int64) (*ObjectMetadata, error) {
	if m.UploadErr != nil {
		return nil, m.UploadErr
	}
	if eventType != "waste_truck_arrival" && eventType != "manual_push" && eventType != "manual_push_rt_perangkat" && eventType != "rw_cash_in" && eventType != "rw_cash_out" && eventType != "rw_manual" {
		return nil, errors.New("storage: images only allowed for waste_truck_arrival, manual_push, manual_push_rt_perangkat, rw_cash_in, rw_cash_out, or rw_manual")
	}
	if size <= 0 {
		return nil, ErrEmptyFile
	}
	limit := m.MaxFileSize
	if limit <= 0 {
		limit = DefaultMaxFileSize
	}
	if size > limit {
		return nil, ErrFileTooLarge
	}

	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) == 0 {
		return nil, ErrEmptyFile
	}

	contentType := http.DetectContentType(data)
	if contentType == "application/octet-stream" && len(data) >= 12 {
		if string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
			contentType = "image/webp"
		}
	}

	ext, ok := allowedMimeTypes[contentType]
	if !ok {
		return nil, ErrInvalidFormat
	}

	sanitizedName := filepath.Base(filename)
	randomBytes := make([]byte, 8)
	_, _ = rand.Read(randomBytes)
	randomHex := hex.EncodeToString(randomBytes)

	now := time.Now()
	var category string
	if eventType == "waste_truck_arrival" {
		category = "waste-truck"
	} else if eventType == "rw_cash_in" || eventType == "rw_cash_out" {
		category = "rw-kas"
	} else if eventType == "rw_manual" {
		category = "rw-manual"
	} else {
		category = "manual"
	}
	key := fmt.Sprintf("notifications/%s/%s/%d_%s%s", category, rtID, now.UnixNano(), randomHex, ext)

	meta := &ObjectMetadata{
		Key:          key,
		OriginalName: sanitizedName,
		ContentType:  contentType,
		Size:         int64(len(data)),
		UploadedAt:   now,
	}

	m.mu.Lock()
	m.objects[key] = data
	m.metadata[key] = meta
	m.mu.Unlock()

	return meta, nil
}

func (m *MockStorage) GetNotificationImage(ctx context.Context, key string) (*ObjectReader, error) {
	if m.GetErr != nil {
		return nil, m.GetErr
	}
	if strings.Contains(key, "..") || !strings.HasPrefix(key, "notifications/") {
		return nil, ErrNotFound
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	data, ok := m.objects[key]
	if !ok {
		return nil, ErrNotFound
	}

	meta := m.metadata[key]
	ct := "application/octet-stream"
	if meta != nil && meta.ContentType != "" {
		ct = meta.ContentType
	}

	return &ObjectReader{
		Body:        io.NopCloser(bytes.NewReader(data)),
		ContentType: ct,
		Size:        int64(len(data)),
	}, nil
}

func (m *MockStorage) DeleteNotificationImage(ctx context.Context, key string) error {
	if m.DeleteErr != nil {
		return m.DeleteErr
	}
	if strings.Contains(key, "..") || !strings.HasPrefix(key, "notifications/") {
		return ErrNotFound
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.objects[key]; !ok {
		return ErrNotFound
	}
	delete(m.objects, key)
	delete(m.metadata, key)
	return nil
}

func (m *MockStorage) UploadCommunityImage(ctx context.Context, rtID, category, filename string, r io.Reader, size int64) (*ObjectMetadata, error) {
	if m.UploadErr != nil {
		return nil, m.UploadErr
	}
	if size <= 0 {
		return nil, ErrEmptyFile
	}
	if size > m.MaxFileSize {
		return nil, ErrFileTooLarge
	}

	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if len(data) == 0 {
		return nil, ErrEmptyFile
	}

	headerLen := len(data)
	if headerLen > 512 {
		headerLen = 512
	}
	contentType := http.DetectContentType(data[:headerLen])
	if contentType == "application/octet-stream" && len(data) >= 12 {
		if string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
			contentType = "image/webp"
		}
	}

	ext, ok := allowedMimeTypes[contentType]
	if !ok {
		return nil, ErrInvalidFormat
	}

	sanitizedName := filepath.Base(filename)
	randomBytes := make([]byte, 8)
	_, _ = rand.Read(randomBytes)
	randomHex := hex.EncodeToString(randomBytes)

	now := time.Now()
	if category != "activity" && category != "announcement" && category != "banner" && category != "profile" && category != "avatar" && category != "resident" {
		category = "general"
	}
	key := fmt.Sprintf("community/%s/%s/%d_%s%s", rtID, category, now.UnixNano(), randomHex, ext)

	meta := &ObjectMetadata{
		Key:          key,
		OriginalName: sanitizedName,
		ContentType:  contentType,
		Size:         int64(len(data)),
		UploadedAt:   now,
	}

	m.mu.Lock()
	m.objects[key] = data
	m.metadata[key] = meta
	m.mu.Unlock()

	return meta, nil
}

func (m *MockStorage) UploadCommunityImageWithThumb(ctx context.Context, rtID, category, filename string, r io.Reader, size int64, makeThumb bool) (*ImageUploadResult, error) {
	if m.UploadErr != nil {
		return nil, m.UploadErr
	}
	if category != "activity" && category != "announcement" && category != "banner" && category != "profile" && category != "avatar" && category != "resident" {
		category = "general"
	}
	if size <= 0 {
		return nil, ErrEmptyFile
	}
	limit := m.MaxFileSize
	if limit <= 0 {
		limit = DefaultMaxFileSize
	}
	if size > limit {
		return nil, ErrFileTooLarge
	}

	data, err := io.ReadAll(io.LimitReader(r, size+1))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if int64(len(data)) != size {
		return nil, fmt.Errorf("read body: expected %d bytes, got %d", size, len(data))
	}

	headerLen := len(data)
	if headerLen > 512 {
		headerLen = 512
	}
	contentType := http.DetectContentType(data[:headerLen])
	if contentType == "application/octet-stream" && len(data) >= 12 {
		if string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
			contentType = "image/webp"
		}
	}

	ext, ok := allowedMimeTypes[contentType]
	if !ok {
		return nil, ErrInvalidFormat
	}

	sanitizedName := filepath.Base(filename)
	randomBytes := make([]byte, 16)
	_, _ = rand.Read(randomBytes)
	randomHex := hex.EncodeToString(randomBytes)

	now := time.Now()
	baseKey := fmt.Sprintf("community/%s/%s/%d_%s", rtID, category, now.UnixNano(), randomHex)
	origKey := baseKey + ext

	imageDecodeSem <- struct{}{}
	defer func() { <-imageDecodeSem }()
	img, err := decodeAndValidateImage(data)
	if err != nil {
		return nil, err
	}

	origMeta := &ObjectMetadata{
		Key:          origKey,
		OriginalName: sanitizedName,
		ContentType:  contentType,
		Size:         int64(len(data)),
		UploadedAt:   now,
	}

	m.mu.Lock()
	m.objects[origKey] = append([]byte(nil), data...)
	m.metadata[origKey] = origMeta
	m.mu.Unlock()

	res := &ImageUploadResult{OriginalKey: origKey, Original: *origMeta}
	if makeThumb {
		thumbBytes, err := makeThumbnailJPEG(img)
		if err != nil {
			m.mu.Lock()
			delete(m.objects, origKey)
			delete(m.metadata, origKey)
			m.mu.Unlock()
			return nil, err
		}
		thumbKey := baseKey + "_thumb.jpg"
		thumbMeta := &ObjectMetadata{
			Key:          thumbKey,
			OriginalName: sanitizedName,
			ContentType:  "image/jpeg",
			Size:         int64(len(thumbBytes)),
			UploadedAt:   now,
		}
		m.mu.Lock()
		m.objects[thumbKey] = thumbBytes
		m.metadata[thumbKey] = thumbMeta
		m.mu.Unlock()
		res.ThumbKey = thumbKey
	}
	return res, nil
}

func (m *MockStorage) GetCommunityImage(ctx context.Context, key string) (*ObjectReader, error) {
	if m.GetErr != nil {
		return nil, m.GetErr
	}
	if strings.Contains(key, "..") || !strings.HasPrefix(key, "community/") {
		return nil, ErrNotFound
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	data, ok := m.objects[key]
	if !ok {
		return nil, ErrNotFound
	}

	meta := m.metadata[key]
	ct := "application/octet-stream"
	if meta != nil && meta.ContentType != "" {
		ct = meta.ContentType
	}

	return &ObjectReader{
		Body:        io.NopCloser(bytes.NewReader(data)),
		ContentType: ct,
		Size:        int64(len(data)),
	}, nil
}

func (m *MockStorage) DeleteCommunityImage(ctx context.Context, key string) error {
	if m.DeleteErr != nil {
		return m.DeleteErr
	}
	if strings.Contains(key, "..") || !strings.HasPrefix(key, "community/") {
		return ErrNotFound
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.objects[key]; !ok {
		return ErrNotFound
	}
	delete(m.objects, key)
	delete(m.metadata, key)
	return nil
}
