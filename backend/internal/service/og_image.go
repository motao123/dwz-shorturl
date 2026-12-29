package service

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"
	"time"

	"dwz-admin/internal/model"

	"gorm.io/gorm"
)

// Open Graph image uploads (v1.20): small preview images are validated and
// stored in the og_images table, then served read-only from
// /public/og-images/:token. Keeping the bytes in the database avoids adding a
// shared uploads volume, so the feature works unchanged on multi-instance and
// ephemeral-container deployments.

const (
	// OGImageMaxBytes bounds the decoded image size (512 KiB). Social preview
	// images are normally well under this; the limit keeps rows small.
	OGImageMaxBytes = 512 * 1024
	// OGImageMaxPerWorkspace caps stored images per tenant. Orphan cleanup runs
	// daily, so old unreferenced uploads do not accumulate forever.
	OGImageMaxPerWorkspace = 200
	// OGImageMaxPerMember caps images uploaded from the member console (v1.24)
	// so one member cannot exhaust the shared admin workspace quota.
	OGImageMaxPerMember = 50
	OGImageMaxDimension = 4096
	ogImageTokenBytes   = 24
)

var allowedOGImageMimes = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
}

// DecodeOGImageDataURL validates a base64 data URL image and returns the raw
// bytes, detected MIME type and size. SVG/data URLs with markup are rejected
// on purpose: an uploaded SVG could carry script and is never needed for OG
// previews.
func DecodeOGImageDataURL(raw string) ([]byte, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "", errors.New("缺少图片数据")
	}
	if !strings.HasPrefix(raw, "data:image/") {
		return nil, "", errors.New("仅支持 data:image/...;base64 格式的图片")
	}
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return nil, "", errors.New("图片数据格式不正确")
	}
	header := raw[:comma]
	payload := raw[comma+1:]
	if !strings.HasSuffix(header, ";base64") {
		return nil, "", errors.New("图片必须使用 base64 编码")
	}
	mime := strings.ToLower(strings.TrimPrefix(strings.TrimSuffix(header, ";base64"), "data:"))
	if mime == "image/jpg" {
		mime = "image/jpeg"
	}
	if !allowedOGImageMimes[mime] {
		return nil, "", errors.New("仅支持 PNG / JPEG / WebP / GIF 图片")
	}
	// Reject oversized payloads before decoding to avoid allocating huge buffers.
	if base64.StdEncoding.DecodedLen(len(payload)) > OGImageMaxBytes+16 {
		return nil, "", fmt.Errorf("图片不能超过 %d KB", OGImageMaxBytes/1024)
	}
	data, err := base64.StdEncoding.DecodeString(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, payload))
	if err != nil {
		return nil, "", errors.New("图片 base64 解码失败")
	}
	if len(data) == 0 {
		return nil, "", errors.New("图片内容为空")
	}
	if len(data) > OGImageMaxBytes {
		return nil, "", fmt.Errorf("图片不能超过 %d KB", OGImageMaxBytes/1024)
	}
	// Verify magic bytes independently of the declared MIME so a renamed
	// file cannot smuggle another content type through the public endpoint.
	detected := detectImageMime(data)
	if detected == "" || detected != mime {
		return nil, "", errors.New("图片内容与声明的类型不一致")
	}
	if detected == "image/webp" {
		if !validWebP(data) {
			return nil, "", errors.New("WebP 图片格式无效")
		}
	} else {
		cfg, _, decErr := image.DecodeConfig(bytes.NewReader(data))
		if decErr != nil {
			return nil, "", errors.New("无法解析图片内容")
		}
		if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > OGImageMaxDimension || cfg.Height > OGImageMaxDimension {
			return nil, "", fmt.Errorf("图片尺寸需在 1–%d 像素之间", OGImageMaxDimension)
		}
	}
	return data, mime, nil
}

func detectImageMime(data []byte) string {
	if len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n" {
		return "image/png"
	}
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "image/jpeg"
	}
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return "image/gif"
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	return ""
}

func validWebP(data []byte) bool {
	return len(data) >= 16 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP"
}

// NewOGImageToken returns a fresh unguessable public token.
func NewOGImageToken() (string, error) {
	buf := make([]byte, ogImageTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// IsOGImageToken reports whether s looks like a token issued by NewOGImageToken.
func IsOGImageToken(s string) bool {
	if len(s) != ogImageTokenBytes*2 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// CleanupOrphanOGImages removes uploaded images older than cutoff that are not
// referenced by any short_urls.og_image value (including soft-deleted links, so
// restoring a link from the trash never leaves a broken preview image) nor by a
// bio_pages.avatar_url value. Bio avatars are served from the same og_images
// store, so checking short URLs alone silently deleted avatars after 24 hours.
func CleanupOrphanOGImages(db *gorm.DB, cutoff time.Time, batch int) (int, error) {
	if db == nil {
		return 0, nil
	}
	if batch <= 0 || batch > 1000 {
		batch = 500
	}
	var rows []model.OGImage
	if err := db.Select("id", "token").Where("created_at < ?", cutoff).Order("id ASC").Limit(batch).Find(&rows).Error; err != nil {
		return 0, err
	}
	hasBioPages := db.Migrator().HasTable(&model.BioPage{})
	removed := 0
	for _, row := range rows {
		var refs int64
		if err := db.Unscoped().Model(&model.ShortUrl{}).Where("og_image LIKE ?", "%"+row.Token+"%").Count(&refs).Error; err != nil {
			return removed, err
		}
		if refs > 0 {
			continue
		}
		if hasBioPages {
			if err := db.Model(&model.BioPage{}).Where("avatar_url LIKE ?", "%"+row.Token+"%").Count(&refs).Error; err != nil {
				return removed, err
			}
			if refs > 0 {
				continue
			}
		}
		res := db.Where("id = ?", row.ID).Delete(&model.OGImage{})
		if res.Error != nil {
			return removed, res.Error
		}
		if res.RowsAffected > 0 {
			removed++
		}
	}
	return removed, nil
}
