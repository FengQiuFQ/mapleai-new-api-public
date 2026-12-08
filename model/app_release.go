package model

import (
	"context"
	"errors"
	"math"
	"net"
	"net/url"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	mysqlerror "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

var (
	ErrAppReleaseInput        = errors.New("Invalid application release")
	ErrAppReleaseConflict     = errors.New("Application release changed; refresh before saving")
	ErrAppReleaseUnconfigured = errors.New("Application release is not configured")
	appReleaseVersion         = regexp.MustCompile(`^v?[0-9]+(?:\.[0-9]+){1,3}$`)
	appReleaseDigest          = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

type AppReleaseAPK struct {
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type AppRelease struct {
	VersionName       string        `json:"version_name"`
	VersionCode       int64         `json:"version_code"`
	PublishedAt       int64         `json:"published_at"`
	Notes             string        `json:"notes"`
	APK               AppReleaseAPK `json:"apk"`
	SigningCertSHA256 string        `json:"signing_cert_sha256"`
}

type AppReleaseConfig struct {
	Enabled                 bool        `json:"enabled"`
	Latest                  *AppRelease `json:"latest"`
	MinSupportedVersionCode int64       `json:"min_supported_version_code"`
	Revision                int64       `json:"revision"`
}

// This table stores only explicitly configured artifact metadata. It never
// discovers local APKs or invents version, digest or signing information.
type AppReleaseSetting struct {
	Slot     string   `gorm:"type:varchar(32);primaryKey"`
	Value    LongText `gorm:"not null"`
	Revision int64    `gorm:"not null"`
}

func AppReleaseSlot(platform, channel string) (string, error) {
	if platform == "" {
		platform = "android"
	}
	if channel == "" {
		channel = "stable"
	}
	if platform != "android" || channel != "stable" && channel != "beta" {
		return "", ErrAppReleaseInput
	}
	return platform + ":" + channel, nil
}

func ValidateAppReleaseConfig(config *AppReleaseConfig) error {
	if config.Revision < 0 || config.Revision == math.MaxInt64 || config.MinSupportedVersionCode < 0 || config.MinSupportedVersionCode > math.MaxInt32 || config.Enabled && config.Latest == nil {
		return ErrAppReleaseInput
	}
	if config.Latest == nil {
		if config.MinSupportedVersionCode != 0 {
			return ErrAppReleaseInput
		}
		return nil
	}
	release := config.Latest
	release.VersionName = strings.TrimPrefix(strings.TrimSpace(release.VersionName), "v")
	release.APK.SHA256 = strings.ToLower(strings.TrimSpace(release.APK.SHA256))
	release.SigningCertSHA256 = strings.ToLower(strings.TrimSpace(release.SigningCertSHA256))
	parsed, err := url.Parse(release.APK.URL)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" || net.ParseIP(parsed.Hostname()) != nil || strings.EqualFold(parsed.Hostname(), "localhost") || strings.HasSuffix(strings.ToLower(parsed.Hostname()), ".local") {
		return ErrAppReleaseInput
	}
	if len(release.VersionName) > 64 || !appReleaseVersion.MatchString(release.VersionName) || release.VersionCode <= 0 || release.VersionCode > math.MaxInt32 || release.PublishedAt <= 0 || release.PublishedAt > common.GetTimestamp()+300 || len(release.Notes) > 16000 || release.APK.Size <= 0 || release.APK.Size > 4<<30 || !appReleaseDigest.MatchString(release.APK.SHA256) || !appReleaseDigest.MatchString(release.SigningCertSHA256) || config.MinSupportedVersionCode > release.VersionCode || len(release.APK.URL) > 2048 {
		return ErrAppReleaseInput
	}
	return nil
}

func LoadAppReleaseConfig(ctx context.Context, slot string) (*AppReleaseConfig, error) {
	var row AppReleaseSetting
	err := DB.WithContext(ctx).Where("slot = ?", slot).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &AppReleaseConfig{}, nil
	}
	if err != nil {
		return nil, err
	}
	var config AppReleaseConfig
	if err := common.Unmarshal([]byte(row.Value), &config); err != nil {
		return nil, err
	}
	config.Revision = row.Revision
	if err := ValidateAppReleaseConfig(&config); err != nil {
		return nil, err
	}
	return &config, nil
}

func SaveAppReleaseConfig(ctx context.Context, slot string, config AppReleaseConfig) (*AppReleaseConfig, error) {
	if slot != "android:stable" && slot != "android:beta" {
		return nil, ErrAppReleaseInput
	}
	if err := ValidateAppReleaseConfig(&config); err != nil {
		return nil, err
	}
	expected := config.Revision
	config.Revision++
	encoded, err := common.Marshal(config)
	if err != nil {
		return nil, err
	}
	if expected == 0 {
		row := AppReleaseSetting{Slot: slot, Value: LongText(encoded), Revision: config.Revision}
		err := DB.WithContext(ctx).Create(&row).Error
		if err != nil {
			var mysqlErr *mysqlerror.MySQLError
			var postgresErr interface{ SQLState() string }
			var sqliteErr interface{ Code() int }
			if errors.Is(err, gorm.ErrDuplicatedKey) || errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 || errors.As(err, &postgresErr) && postgresErr.SQLState() == "23505" || errors.As(err, &sqliteErr) && sqliteErr.Code()&255 == 19 {
				return nil, ErrAppReleaseConflict
			}
			return nil, err
		}
	} else {
		result := DB.WithContext(ctx).Model(&AppReleaseSetting{}).Where("slot = ? AND revision = ?", slot, expected).Updates(map[string]any{"value": string(encoded), "revision": config.Revision})
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected != 1 {
			return nil, ErrAppReleaseConflict
		}
	}
	return &config, nil
}
