package community

import (
	"encoding/json"
	"fmt"
	"math"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const TestCommunityCode = "test-community"

var communityCodePattern = regexp.MustCompile(`^[a-z0-9]+([a-z0-9-]*[a-z0-9])?$`)
var hexColorRegex = regexp.MustCompile(`^#([A-Fa-f0-9]{6}|[A-Fa-f0-9]{3})$`)

// CropRect defines normalized crop coordinates (0.0 to 1.0).
type CropRect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// FocalPoint defines normalized focus point coordinates (0.0 to 1.0).
type FocalPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// ImageTransform defines aspect-ratio-preserving zoom & normalized focal position
// shared identically between Web (CSS object-fit: cover + object-position + scale)
// and Mobile (Flutter BoxFit.cover + Alignment + Transform.scale).
type ImageTransform struct {
	Scale     float64 `json:"scale"`      // 1.0 to 3.0
	PositionX float64 `json:"position_x"` // 0.0 to 100.0 (50.0 = center)
	PositionY float64 `json:"position_y"` // 0.0 to 100.0 (50.0 = center)
}

// DefaultImageTransform returns the safe default transform (1.0x, centered).
func DefaultImageTransform() *ImageTransform {
	return &ImageTransform{
		Scale:     1.0,
		PositionX: 50.0,
		PositionY: 50.0,
	}
}

// ImageConfig defines image background properties and crop/transform metadata.
type ImageConfig struct {
	URL        *string         `json:"url,omitempty"`
	Crop       *CropRect       `json:"crop,omitempty"`
	FocalPoint *FocalPoint     `json:"focal_point,omitempty"`
	Zoom       float64         `json:"zoom"`
	Transform  *ImageTransform `json:"transform,omitempty"`
}

// GradientConfig defines the smooth neon gradient properties.
type GradientConfig struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Angle int    `json:"angle"`
	Glow  bool   `json:"glow"`
}

// BannerStyleConfig defines customizable background style for banners.
type BannerStyleConfig struct {
	Version         int             `json:"version"`
	BackgroundType  string          `json:"background_type"` // "color" or "image"
	BackgroundColor string          `json:"background_color,omitempty"`
	Gradient        *GradientConfig `json:"gradient,omitempty"`
	Image           *ImageConfig    `json:"image,omitempty"`
	OverlayOpacity  float64         `json:"overlay_opacity"`
	ShowDetail      bool            `json:"show_detail"`
}

// NormalizeHexColor normalizes #RGB to #RRGGBB in uppercase.
func NormalizeHexColor(hex string) string {
	hex = strings.TrimSpace(strings.ToUpper(hex))
	if !strings.HasPrefix(hex, "#") {
		hex = "#" + hex
	}
	if len(hex) == 4 {
		// #RGB -> #RRGGBB
		r := string(hex[1])
		g := string(hex[2])
		b := string(hex[3])
		hex = "#" + r + r + g + g + b + b
	}
	return hex
}

func isValidHexColor(hex string) bool {
	return hexColorRegex.MatchString(hex)
}

func parseHexColor(hex string) (r, g, b int, err error) {
	norm := NormalizeHexColor(hex)
	if !isValidHexColor(norm) {
		return 0, 0, 0, fmt.Errorf("invalid hex color: %s", hex)
	}
	rgb, err := strconv.ParseUint(norm[1:], 16, 32)
	if err != nil {
		return 0, 0, 0, err
	}
	return int((rgb >> 16) & 0xFF), int((rgb >> 8) & 0xFF), int(rgb & 0xFF), nil
}

// ComputeNeonGradient creates a sleek neon smooth gradient/glow based on primary color.
func ComputeNeonGradient(hexColor string) GradientConfig {
	hexColor = NormalizeHexColor(hexColor)
	r, g, b, err := parseHexColor(hexColor)
	if err != nil {
		return GradientConfig{
			From:  "#A970FF",
			To:    "#1A0B2E",
			Angle: 135,
			Glow:  true,
		}
	}
	// Darker tone blended with dark base (#0F172A)
	toR := int(float64(r)*0.25 + 15*0.75)
	toG := int(float64(g)*0.25 + 23*0.75)
	toB := int(float64(b)*0.25 + 42*0.75)
	if toR > 255 {
		toR = 255
	}
	if toG > 255 {
		toG = 255
	}
	if toB > 255 {
		toB = 255
	}

	toHex := fmt.Sprintf("#%02X%02X%02X", toR, toG, toB)
	return GradientConfig{
		From:  hexColor,
		To:    toHex,
		Angle: 135,
		Glow:  true,
	}
}

// VioletTransparencyGradient provides smooth violet gradient for transparent PNG/WebP images.
func VioletTransparencyGradient() GradientConfig {
	return GradientConfig{
		From:  "#2A124D",
		To:    "#130924",
		Angle: 135,
		Glow:  true,
	}
}

// ValidateAndNormalizeStyleConfig validates and normalizes BannerStyleConfig.
func ValidateAndNormalizeStyleConfig(cfg *BannerStyleConfig) (*BannerStyleConfig, error) {
	if cfg == nil {
		return nil, nil
	}
	norm := *cfg
	if norm.Version <= 0 {
		norm.Version = 1
	}

	if norm.BackgroundType != "color" && norm.BackgroundType != "image" {
		return nil, fmt.Errorf("%w: invalid background_type (must be 'color' or 'image')", ErrValidation)
	}

	if norm.OverlayOpacity < 0 {
		norm.OverlayOpacity = 0
	} else if norm.OverlayOpacity > 1.0 {
		norm.OverlayOpacity = 1.0
	}
	if norm.OverlayOpacity == 0 && cfg.OverlayOpacity == 0 {
		norm.OverlayOpacity = 0.35
	}

	if norm.BackgroundType == "color" {
		if strings.TrimSpace(norm.BackgroundColor) == "" {
			return nil, fmt.Errorf("%w: background_color is required when background_type is color", ErrValidation)
		}
		hex := NormalizeHexColor(norm.BackgroundColor)
		if !isValidHexColor(hex) {
			return nil, fmt.Errorf("%w: invalid background_color hex format", ErrValidation)
		}
		norm.BackgroundColor = hex
		grad := ComputeNeonGradient(norm.BackgroundColor)
		norm.Gradient = &grad
		norm.Image = nil // Mutually exclusive: clear image in color mode
	} else {
		// Image background mode
		if norm.Image == nil || norm.Image.URL == nil || strings.TrimSpace(*norm.Image.URL) == "" {
			return nil, fmt.Errorf("%w: image url is required for image background", ErrValidation)
		}
		imgCopy := *norm.Image
		norm.Image = &imgCopy
		cleanURL := strings.TrimSpace(*norm.Image.URL)
		norm.Image.URL = &cleanURL

		if norm.Image.Transform != nil {
			tr := *norm.Image.Transform
			if tr.Scale < 1.0 || tr.Scale > 12.0 {
				return nil, fmt.Errorf("%w: image transform scale must be between 1.0 and 12.0", ErrValidation)
			}
			if tr.PositionX < 0 || tr.PositionX > 100 || tr.PositionY < 0 || tr.PositionY > 100 {
				return nil, fmt.Errorf("%w: image transform position_x and position_y must be between 0 and 100", ErrValidation)
			}
			norm.Image.Transform = &tr
			norm.Image.Zoom = tr.Scale
			norm.Image.FocalPoint = &FocalPoint{
				X: tr.PositionX / 100.0,
				Y: tr.PositionY / 100.0,
			}
		} else {
			if norm.Image.Zoom < 1.0 {
				norm.Image.Zoom = 1.0
			} else if norm.Image.Zoom > 12.0 {
				norm.Image.Zoom = 12.0
			}

			if norm.Image.FocalPoint == nil {
				norm.Image.FocalPoint = &FocalPoint{X: 0.5, Y: 0.5}
			} else {
				fp := norm.Image.FocalPoint
				if fp.X < 0 || fp.X > 1 || fp.Y < 0 || fp.Y > 1 {
					return nil, fmt.Errorf("%w: focal point coordinates must be normalized within [0, 1]", ErrValidation)
				}
			}

			norm.Image.Transform = &ImageTransform{
				Scale:     norm.Image.Zoom,
				PositionX: norm.Image.FocalPoint.X * 100.0,
				PositionY: norm.Image.FocalPoint.Y * 100.0,
			}
		}

		if norm.Image.Crop == nil {
			norm.Image.Crop = &CropRect{X: 0, Y: 0, Width: 1, Height: 1}
		} else {
			c := norm.Image.Crop
			if c.X < 0 || c.Y < 0 || c.Width <= 0 || c.Height <= 0 || c.X+c.Width > 1.0001 || c.Y+c.Height > 1.0001 {
				return nil, fmt.Errorf("%w: crop coordinates must be normalized within [0, 1]", ErrValidation)
			}
		}

		// Under transparent PNG/WebP, show smooth violet gradient
		grad := VioletTransparencyGradient()
		norm.Gradient = &grad
	}

	return &norm, nil
}

// preserveOrResetImageTransform preserves the existing saved ImageTransform when
// updating an entity whose image URL has not changed and no explicit transform
// was supplied. If the image URL changed and no explicit transform was supplied,
// it resets to the safe default transform (scale 1.0, centered 50/50).
func preserveOrResetImageTransform(existingRaw json.RawMessage, incoming *BannerStyleConfig) *BannerStyleConfig {
	if incoming == nil || incoming.BackgroundType != "image" || incoming.Image == nil || incoming.Image.URL == nil {
		return incoming
	}
	if incoming.Image.Transform != nil {
		return incoming
	}
	clone := *incoming
	imgClone := *incoming.Image
	clone.Image = &imgClone

	if len(existingRaw) > 0 {
		var prev BannerStyleConfig
		if err := json.Unmarshal(existingRaw, &prev); err == nil &&
			prev.BackgroundType == "image" &&
			prev.Image != nil &&
			prev.Image.URL != nil &&
			strings.TrimSpace(*prev.Image.URL) == strings.TrimSpace(*incoming.Image.URL) {
			if prev.Image.Transform != nil {
				tr := *prev.Image.Transform
				clone.Image.Transform = &tr
				return &clone
			}
		}
	}
	// Image changed or no prior transform: default transform if caller also didn't send legacy zoom/focal_point
	if clone.Image.Zoom == 0 && clone.Image.FocalPoint == nil {
		clone.Image.Transform = DefaultImageTransform()
	}
	return &clone
}

func ValidCode(code string) bool {
	return len(code) >= 1 && len(code) <= 63 && communityCodePattern.MatchString(code)
}

type Community struct {
	ID       string `json:"id"`
	Code     string `json:"code"`
	Name     string `json:"name"`
	IsActive bool   `json:"is_active"`
}

// AdditionalLink represents a customizable external link attached to an activity or announcement.
type AdditionalLink struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// OrganizerContact represents a single contact entry (phone or email) for an activity or announcement organizer.
type OrganizerContact struct {
	Name  string `json:"name"`
	Type  string `json:"type"`  // "phone" or "email"
	Value string `json:"value"` // stored as string to preserve leading zeros and '+' prefix
}

const (
	maxAdditionalLinks   = 50
	maxOrganizerContacts = 50
)

var (
	organizerPhonePattern = regexp.MustCompile(`^\+?[0-9][0-9\s\-()]{5,24}$`)
	organizerEmailPattern = regexp.MustCompile(`^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$`)
)

// ValidateAndNormalizeOrganizerContacts validates and normalizes optional organizer contacts.
// Completely blank rows (empty name and empty value) are skipped.
func ValidateAndNormalizeOrganizerContacts(contacts []OrganizerContact) ([]OrganizerContact, error) {
	out := make([]OrganizerContact, 0, len(contacts))
	for i, item := range contacts {
		name := strings.TrimSpace(item.Name)
		contactType := strings.ToLower(strings.TrimSpace(item.Type))
		val := strings.TrimSpace(item.Value)

		if name == "" && val == "" {
			continue
		}
		if name == "" {
			return nil, fmt.Errorf("%w: organizer_contacts[%d].name is required", ErrValidation, i)
		}
		if len(name) > 120 {
			return nil, fmt.Errorf("%w: organizer_contacts[%d].name exceeds 120 characters", ErrValidation, i)
		}
		if val == "" {
			return nil, fmt.Errorf("%w: organizer_contacts[%d].value is required", ErrValidation, i)
		}
		if len(val) > 200 {
			return nil, fmt.Errorf("%w: organizer_contacts[%d].value exceeds 200 characters", ErrValidation, i)
		}

		switch contactType {
		case "phone":
			if !organizerPhonePattern.MatchString(val) {
				return nil, fmt.Errorf("%w: organizer_contacts[%d].value must be a valid phone number", ErrValidation, i)
			}
			digits := 0
			for _, ch := range val {
				if ch >= '0' && ch <= '9' {
					digits++
				}
			}
			if digits < 6 || digits > 20 {
				return nil, fmt.Errorf("%w: organizer_contacts[%d].value must contain 6 to 20 digits", ErrValidation, i)
			}
		case "email":
			if !organizerEmailPattern.MatchString(val) {
				return nil, fmt.Errorf("%w: organizer_contacts[%d].value must be a valid email address", ErrValidation, i)
			}
			addr, err := mail.ParseAddress(val)
			if err != nil || addr.Address != val {
				return nil, fmt.Errorf("%w: organizer_contacts[%d].value must be a valid email address", ErrValidation, i)
			}
		default:
			return nil, fmt.Errorf("%w: organizer_contacts[%d].type must be 'phone' or 'email'", ErrValidation, i)
		}

		out = append(out, OrganizerContact{
			Name:  name,
			Type:  contactType,
			Value: val,
		})
	}
	if len(out) > maxOrganizerContacts {
		return nil, fmt.Errorf("%w: organizer_contacts cannot exceed %d items", ErrValidation, maxOrganizerContacts)
	}
	return out, nil
}

// ValidateAndNormalizeCoordinates validates optional GPS coordinates and address metadata.
// Both latitude and longitude must be provided together or both omitted.
func ValidateAndNormalizeCoordinates(lat, lng *float64, addr *string) (*float64, *float64, *string, error) {
	if lat == nil && lng == nil {
		return nil, nil, nil, nil
	}
	if lat == nil || lng == nil {
		return nil, nil, nil, fmt.Errorf("%w: location_latitude and location_longitude must both be provided", ErrValidation)
	}
	if math.IsNaN(*lat) || math.IsInf(*lat, 0) || *lat < -90 || *lat > 90 {
		return nil, nil, nil, fmt.Errorf("%w: location_latitude must be between -90 and 90", ErrValidation)
	}
	if math.IsNaN(*lng) || math.IsInf(*lng, 0) || *lng < -180 || *lng > 180 {
		return nil, nil, nil, fmt.Errorf("%w: location_longitude must be between -180 and 180", ErrValidation)
	}
	latVal := *lat
	lngVal := *lng
	var cleanAddr *string
	if addr != nil {
		trimmed := strings.TrimSpace(*addr)
		if trimmed != "" {
			if len(trimmed) > 500 {
				trimmed = trimmed[:500]
			}
			cleanAddr = &trimmed
		}
	}
	return &latVal, &lngVal, cleanAddr, nil
}

// ValidateAndNormalizeAdditionalLinks validates and normalizes optional external links.
// Completely blank items are dropped; partial items or non-HTTP(S) URLs are rejected.
func ValidateAndNormalizeAdditionalLinks(links []AdditionalLink) ([]AdditionalLink, error) {
	out := make([]AdditionalLink, 0, len(links))
	for i, item := range links {
		title := strings.TrimSpace(item.Title)
		rawURL := strings.TrimSpace(item.URL)
		if title == "" && rawURL == "" {
			continue
		}
		if title == "" {
			return nil, fmt.Errorf("%w: additional_links[%d].title is required when url is provided", ErrValidation, i)
		}
		if rawURL == "" {
			return nil, fmt.Errorf("%w: additional_links[%d].url is required when title is provided", ErrValidation, i)
		}
		if len(title) > 200 {
			return nil, fmt.Errorf("%w: additional_links[%d].title exceeds 200 characters", ErrValidation, i)
		}
		if len(rawURL) > 2048 {
			return nil, fmt.Errorf("%w: additional_links[%d].url exceeds 2048 characters", ErrValidation, i)
		}
		parsed, err := url.ParseRequestURI(rawURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
			return nil, fmt.Errorf("%w: additional_links[%d].url must be a valid http or https URL", ErrValidation, i)
		}
		out = append(out, AdditionalLink{
			Title: title,
			URL:   rawURL,
		})
	}
	if len(out) > maxAdditionalLinks {
		return nil, fmt.Errorf("%w: additional_links cannot exceed %d items", ErrValidation, maxAdditionalLinks)
	}
	return out, nil
}

// Activity represents a community event/activity in the RT.
type Activity struct {
	ID                string           `json:"id"`
	RTID              string           `json:"rt_id"`
	Title             string           `json:"title"`
	Description       *string          `json:"description,omitempty"`
	PosterURL         *string          `json:"poster_url,omitempty"`
	StartsAt          time.Time        `json:"starts_at"`
	EndsAt            *time.Time       `json:"ends_at,omitempty"`
	PublishStartsAt   *time.Time       `json:"publish_starts_at,omitempty"`
	PublishEndsAt     *time.Time       `json:"publish_ends_at,omitempty"`
	Location          *string          `json:"location,omitempty"`
	LocationLatitude  *float64         `json:"location_latitude,omitempty"`
	LocationLongitude *float64         `json:"location_longitude,omitempty"`
	LocationAddress   *string          `json:"location_address,omitempty"`
	AdditionalLinks   []AdditionalLink   `json:"additional_links"`
	Organizer         *string            `json:"organizer,omitempty"`
	OrganizerContacts []OrganizerContact `json:"organizer_contacts"`
	Status            string             `json:"status"`             // 'upcoming', 'ongoing', 'completed', 'cancelled'
	PublicationStatus string           `json:"publication_status"` // 'draft', 'published'
	ShowOnBanner      bool             `json:"show_on_banner"`
	ArchivedAt        *time.Time       `json:"archived_at,omitempty"`
	StyleConfig       json.RawMessage  `json:"style_config,omitempty"`
	CreatedBy         *string          `json:"created_by,omitempty"`
	UpdatedBy         *string          `json:"updated_by,omitempty"`
	CreatedAt         time.Time        `json:"created_at"`
	UpdatedAt         time.Time        `json:"updated_at"`
}

// CreateActivityRequest defines input for creating an activity.
type CreateActivityRequest struct {
	Title             string             `json:"title"`
	Description       *string            `json:"description"`
	PosterURL         *string            `json:"poster_url"`
	StartsAt          string             `json:"starts_at"` // ISO8601
	EndsAt            *string            `json:"ends_at"`   // ISO8601
	PublishStartsAt   *string            `json:"publish_starts_at"`
	PublishEndsAt     *string            `json:"publish_ends_at"`
	Location          *string            `json:"location"`
	LocationLatitude  *float64           `json:"location_latitude"`
	LocationLongitude *float64           `json:"location_longitude"`
	LocationAddress   *string            `json:"location_address"`
	AdditionalLinks   []AdditionalLink   `json:"additional_links"`
	Organizer         *string            `json:"organizer"`
	OrganizerContacts []OrganizerContact `json:"organizer_contacts"`
	ShowOnBanner      bool               `json:"show_on_banner"`
	PublishNow        bool               `json:"publish_now"`
	StyleConfig       *BannerStyleConfig `json:"style_config,omitempty"`
}

// UpdateActivityRequest defines input for updating an activity.
type UpdateActivityRequest struct {
	Title             string             `json:"title"`
	Description       *string            `json:"description"`
	PosterURL         *string            `json:"poster_url"`
	StartsAt          string             `json:"starts_at"` // ISO8601
	EndsAt            *string            `json:"ends_at"`   // ISO8601
	PublishStartsAt   *string            `json:"publish_starts_at"`
	PublishEndsAt     *string            `json:"publish_ends_at"`
	Location          *string            `json:"location"`
	LocationLatitude  *float64           `json:"location_latitude"`
	LocationLongitude *float64           `json:"location_longitude"`
	LocationAddress   *string            `json:"location_address"`
	AdditionalLinks   []AdditionalLink   `json:"additional_links"`
	Organizer         *string            `json:"organizer"`
	OrganizerContacts []OrganizerContact `json:"organizer_contacts"`
	ShowOnBanner      bool               `json:"show_on_banner"`
	StyleConfig       *BannerStyleConfig `json:"style_config,omitempty"`
}

// Announcement represents a bulletin announcement in the RT.
type Announcement struct {
	ID                string           `json:"id"`
	RTID              string           `json:"rt_id"`
	Title             string           `json:"title"`
	Body              string           `json:"body"`
	ImageURL          *string          `json:"image_url,omitempty"`
	DeepLink          *string          `json:"deep_link,omitempty"`
	LocationLatitude  *float64         `json:"location_latitude,omitempty"`
	LocationLongitude *float64         `json:"location_longitude,omitempty"`
	LocationAddress   *string          `json:"location_address,omitempty"`
	AdditionalLinks   []AdditionalLink   `json:"additional_links"`
	OrganizerContacts []OrganizerContact `json:"organizer_contacts"`
	TemplateID        *string            `json:"template_id,omitempty"`
	ScheduledStart    *time.Time       `json:"scheduled_start,omitempty"`
	ScheduledEnd      *time.Time       `json:"scheduled_end,omitempty"`
	PublishStartsAt   *time.Time       `json:"publish_starts_at,omitempty"`
	PublishEndsAt     *time.Time       `json:"publish_ends_at,omitempty"`
	Priority          int              `json:"priority"`
	DisplayOrder      int              `json:"display_order"`
	Status            string           `json:"status"` // 'draft', 'scheduled', 'active', 'expired', 'archived'
	PublishedAt       *time.Time       `json:"published_at,omitempty"`
	SnapshotContent   json.RawMessage  `json:"snapshot_content,omitempty"`
	IsPermanent       bool             `json:"is_permanent"`
	StyleConfig       json.RawMessage  `json:"style_config,omitempty"`
	CreatedBy         *string          `json:"created_by,omitempty"`
	UpdatedBy         *string          `json:"updated_by,omitempty"`
	CreatedAt         time.Time        `json:"created_at"`
	UpdatedAt         time.Time        `json:"updated_at"`
}

// CreateAnnouncementRequest defines input for creating an announcement.
type CreateAnnouncementRequest struct {
	Title             string             `json:"title"`
	Body              string             `json:"body"`
	ImageURL          *string            `json:"image_url"`
	DeepLink          *string            `json:"deep_link"`
	LocationLatitude  *float64           `json:"location_latitude"`
	LocationLongitude *float64           `json:"location_longitude"`
	LocationAddress   *string            `json:"location_address"`
	AdditionalLinks   []AdditionalLink   `json:"additional_links"`
	OrganizerContacts []OrganizerContact `json:"organizer_contacts"`
	TemplateID        *string            `json:"template_id"`
	ScheduledStart    *string            `json:"scheduled_start"` // ISO8601
	ScheduledEnd      *string            `json:"scheduled_end"`   // ISO8601
	PublishStartsAt   *string            `json:"publish_starts_at"`
	PublishEndsAt     *string            `json:"publish_ends_at"`
	Priority          int                `json:"priority"`
	DisplayOrder      int                `json:"display_order"`
	PublishNow        bool               `json:"publish_now"`
	StyleConfig       *BannerStyleConfig `json:"style_config,omitempty"`
}

// UpdateAnnouncementRequest defines input for updating an announcement.
type UpdateAnnouncementRequest struct {
	Title             string             `json:"title"`
	Body              string             `json:"body"`
	ImageURL          *string            `json:"image_url"`
	DeepLink          *string            `json:"deep_link"`
	LocationLatitude  *float64           `json:"location_latitude"`
	LocationLongitude *float64           `json:"location_longitude"`
	LocationAddress   *string            `json:"location_address"`
	AdditionalLinks   []AdditionalLink   `json:"additional_links"`
	OrganizerContacts []OrganizerContact `json:"organizer_contacts"`
	TemplateID        *string            `json:"template_id"`
	ScheduledStart    *string            `json:"scheduled_start"` // ISO8601
	ScheduledEnd      *string            `json:"scheduled_end"`   // ISO8601
	PublishStartsAt   *string            `json:"publish_starts_at"`
	PublishEndsAt     *string            `json:"publish_ends_at"`
	Priority          int                `json:"priority"`
	DisplayOrder      int                `json:"display_order"`
	StyleConfig       *BannerStyleConfig `json:"style_config,omitempty"`
}

// BannerTemplate represents reusable banner templates.
type BannerTemplate struct {
	ID              string    `json:"id"`
	RTID            *string   `json:"rt_id,omitempty"`
	Name            string    `json:"name"`
	Category        string    `json:"category"`
	TitleTemplate   string    `json:"title_template"`
	BodyTemplate    string    `json:"body_template"`
	ImageURL        *string   `json:"image_url,omitempty"`
	DefaultPriority int       `json:"default_priority"`
	IsSystem        bool      `json:"is_system"`
	IsActive        bool      `json:"is_active"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Banner represents an active banner item on the Beranda.
type Banner struct {
	ID              string          `json:"id"`
	RTID            string          `json:"rt_id"`
	SourceType      string          `json:"source_type"` // 'announcement', 'activity', 'iuran_reminder', 'custom'
	SourceID        *string         `json:"source_id,omitempty"`
	TemplateID      *string         `json:"template_id,omitempty"`
	Title           string          `json:"title"`
	Body            *string         `json:"body,omitempty"`
	ImageURL        *string         `json:"image_url,omitempty"`
	DeepLink        *string         `json:"deep_link,omitempty"`
	StartAt         *time.Time      `json:"start_at,omitempty"`
	EndAt           *time.Time      `json:"end_at,omitempty"`
	Priority        int             `json:"priority"`
	DisplayOrder    int             `json:"display_order"`
	IsPinned        bool            `json:"is_pinned"`
	IsActive        bool            `json:"is_active"`
	SnapshotContent json.RawMessage `json:"snapshot_content,omitempty"`
	StyleConfig     json.RawMessage `json:"style_config,omitempty"`
	CreatedBy       *string         `json:"created_by,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

// OrgMember represents a member in the organization structure.
type OrgMember struct {
	UserID       string  `json:"user_id"`
	MembershipID string  `json:"membership_id"`
	FullName     string  `json:"full_name"`
	Jabatan      string  `json:"jabatan"`
	HouseNumber  *string `json:"house_number,omitempty"`
	Phone        *string `json:"phone,omitempty"` // only included if viewer has permission
	AvatarURL    *string `json:"avatar_url,omitempty"`
}

// OrgNode represents a position node in the hierarchy.
type OrgNode struct {
	Position       string      `json:"position"`
	PositionLabel  string      `json:"position_label"`
	Level          int         `json:"level"`
	ParentPosition string      `json:"parent_position,omitempty"`
	Members        []OrgMember `json:"members"`
}

// OrganizationStructure represents the full RT organizational hierarchy.
type OrganizationStructure struct {
	RTID     string    `json:"rt_id"`
	RTName   string    `json:"rt_name"`
	RTNumber string    `json:"rt_number"`
	RWNumber string    `json:"rw_number"`
	Nodes    []OrgNode `json:"nodes"`
}

// SecurityOfficer represents an on-duty security officer (for future Security Module integration).
type SecurityOfficer struct {
	UserID      string  `json:"user_id"`
	FullName    string  `json:"full_name"`
	ShiftName   string  `json:"shift_name"`
	ShiftStart  string  `json:"shift_start"`
	ShiftEnd    string  `json:"shift_end"`
	Status      string  `json:"status"` // 'hadir', 'terlambat', etc.
	PhoneNumber     *string `json:"phone_number,omitempty"`
	AvatarPath      *string `json:"avatar_path,omitempty"`
	AvatarThumbPath *string `json:"avatar_thumb_path,omitempty"`
}

// SecurityOnDutyInfo represents the on-duty security status on the Beranda.
type SecurityOnDutyInfo struct {
	IsAvailable bool              `json:"is_available"`
	Message     string            `json:"message"`
	Officers    []SecurityOfficer `json:"officers"`
}

// HomeDashboardData represents the composite response for Beranda.
type HomeDashboardData struct {
	Greeting           string                `json:"greeting"`
	UserFullName       string                `json:"user_full_name"`
	UserRole           string                `json:"user_role"`
	UserJabatan        string                `json:"user_jabatan"`
	RTName             string                `json:"rt_name"`
	RTNumber           string                `json:"rt_number"`
	RWNumber           string                `json:"rw_number"`
	Banners            []Banner              `json:"banners"`
	UpcomingActivities []Activity            `json:"upcoming_activities"`
	Organization       OrganizationStructure `json:"organization"`
	SecurityOnDuty     SecurityOnDutyInfo    `json:"security_on_duty"`
}
