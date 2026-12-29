package asaka

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

const (
	mediaLocalDir         = "storage/app/private/asaka/media"
	mediaThumbMaxDim      = 320
	mediaPreviewMaxDim    = 1280
	mediaMaxDecodeBytes   = 192 << 20 // 192 MiB shared decode memory budget
	mediaMaxDecodePixels  = 50_000_000
	mediaMaxFileForResize = 40 << 20
)

// mediaDecodeBudget serializes large image decodes so concurrent uploads cannot
// exhaust server RAM.
var (
	mediaDecodeMu   sync.Mutex
	mediaDecodeUsed int64
	mediaDecodeCond = sync.NewCond(&mediaDecodeMu)
)

func acquireDecodeBudget(bytesNeeded int64) bool {
	if bytesNeeded <= 0 || bytesNeeded > mediaMaxDecodeBytes {
		return false
	}
	mediaDecodeMu.Lock()
	defer mediaDecodeMu.Unlock()
	for mediaDecodeUsed+bytesNeeded > mediaMaxDecodeBytes {
		mediaDecodeCond.Wait()
	}
	mediaDecodeUsed += bytesNeeded
	return true
}

func releaseDecodeBudget(bytesNeeded int64) {
	mediaDecodeMu.Lock()
	mediaDecodeUsed -= bytesNeeded
	if mediaDecodeUsed < 0 {
		mediaDecodeUsed = 0
	}
	mediaDecodeCond.Broadcast()
	mediaDecodeMu.Unlock()
}

// MediaItem represents an attached media record returned to Go callers and the UI.
type MediaItem struct {
	ID          int64  `json:"id"`
	Resource    string `json:"resource,omitempty"`
	RecordID    string `json:"record_id,omitempty"`
	Collection  string `json:"collection,omitempty"`
	Disk        string `json:"disk,omitempty"`
	Path        string `json:"path,omitempty"`
	Filename    string `json:"filename"`
	MimeType    string `json:"mime_type"`
	SizeBytes   int64  `json:"size_bytes"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	Alt         string `json:"alt,omitempty"`
	SortOrder   int    `json:"sort_order"`
	URL         string `json:"url"`
	Thumb       string `json:"thumb,omitempty"`
	Preview     string `json:"preview,omitempty"`
	UploadToken string `json:"upload_token,omitempty"`
}

// NewMedia describes a media file attached programmatically via AddMedia.
type NewMedia struct {
	TenantKey  string
	PanelID    string
	Resource   string
	RecordID   any
	Collection string
	Disk       string
	Path       string
	Filename   string
	MimeType   string
	SizeBytes  int64
	Width      int
	Height     int
	Alt        string
	SortOrder  int
}

func mediaDDL(d Dialect) []string {
	switch d.Normalized() {
	case DialectMySQL:
		return []string{
			`CREATE TABLE IF NOT EXISTS asaka_media (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				tenant_key VARCHAR(120) NOT NULL DEFAULT '',
				panel_id VARCHAR(120) NOT NULL DEFAULT '',
				resource VARCHAR(120) NOT NULL,
				record_id VARCHAR(120) NOT NULL,
				collection VARCHAR(120) NOT NULL,
				disk VARCHAR(64) NOT NULL DEFAULT 'local',
				path VARCHAR(512) NOT NULL,
				thumb_path VARCHAR(512) NOT NULL DEFAULT '',
				preview_path VARCHAR(512) NOT NULL DEFAULT '',
				filename VARCHAR(255) NOT NULL,
				mime_type VARCHAR(120) NOT NULL DEFAULT '',
				size_bytes BIGINT NOT NULL DEFAULT 0,
				width INT NOT NULL DEFAULT 0,
				height INT NOT NULL DEFAULT 0,
				alt VARCHAR(500) NOT NULL DEFAULT '',
				sort_order INT NOT NULL DEFAULT 0,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				INDEX idx_asaka_media_record (tenant_key, resource, record_id, collection, sort_order),
				UNIQUE KEY uq_asaka_media_path (path)
			)`,
		}
	case DialectSQLite:
		return []string{
			`CREATE TABLE IF NOT EXISTS asaka_media (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				tenant_key TEXT NOT NULL DEFAULT '',
				panel_id TEXT NOT NULL DEFAULT '',
				resource TEXT NOT NULL,
				record_id TEXT NOT NULL,
				collection TEXT NOT NULL,
				disk TEXT NOT NULL DEFAULT 'local',
				path TEXT NOT NULL UNIQUE,
				thumb_path TEXT NOT NULL DEFAULT '',
				preview_path TEXT NOT NULL DEFAULT '',
				filename TEXT NOT NULL,
				mime_type TEXT NOT NULL DEFAULT '',
				size_bytes INTEGER NOT NULL DEFAULT 0,
				width INTEGER NOT NULL DEFAULT 0,
				height INTEGER NOT NULL DEFAULT 0,
				alt TEXT NOT NULL DEFAULT '',
				sort_order INTEGER NOT NULL DEFAULT 0,
				created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
			)`,
			`CREATE INDEX IF NOT EXISTS idx_asaka_media_record ON asaka_media (tenant_key, resource, record_id, collection, sort_order)`,
		}
	default:
		return []string{
			`CREATE TABLE IF NOT EXISTS asaka_media (
				id BIGSERIAL PRIMARY KEY,
				tenant_key TEXT NOT NULL DEFAULT '',
				panel_id TEXT NOT NULL DEFAULT '',
				resource TEXT NOT NULL,
				record_id TEXT NOT NULL,
				collection TEXT NOT NULL,
				disk TEXT NOT NULL DEFAULT 'local',
				path TEXT NOT NULL UNIQUE,
				thumb_path TEXT NOT NULL DEFAULT '',
				preview_path TEXT NOT NULL DEFAULT '',
				filename TEXT NOT NULL,
				mime_type TEXT NOT NULL DEFAULT '',
				size_bytes BIGINT NOT NULL DEFAULT 0,
				width INTEGER NOT NULL DEFAULT 0,
				height INTEGER NOT NULL DEFAULT 0,
				alt TEXT NOT NULL DEFAULT '',
				sort_order INTEGER NOT NULL DEFAULT 0,
				created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
			)`,
			`CREATE INDEX IF NOT EXISTS idx_asaka_media_record ON asaka_media (tenant_key, resource, record_id, collection, sort_order)`,
		}
	}
}

func ensureMediaTable(ctx context.Context, conn *db.DB, d Dialect) error {
	if conn == nil {
		return nil
	}
	for _, stmt := range mediaDDL(d) {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// allowedMediaMimes defines the safe sniffed MIME types accepted by MediaField.
// HTML, SVG, XML, and executable scripts are explicitly rejected.
var allowedMediaMimes = map[string]string{
	"image/jpeg":      ".jpg",
	"image/png":       ".png",
	"image/gif":       ".gif",
	"image/webp":      ".webp",
	"application/pdf": ".pdf",
	"text/plain":      ".txt",
	"text/csv":        ".csv",
	"application/zip": ".zip",
	"audio/mpeg":      ".mp3",
	"video/mp4":       ".mp4",
}

func sniffSafeMediaMime(data []byte, filename string, imageOnly bool) (mimeType, ext string, err error) {
	if len(data) == 0 {
		return "", "", errors.New("uploaded file is empty")
	}
	// Reject scripts and HTML/SVG/XML headers regardless of filename.
	head := bytes.TrimSpace(data)
	if len(head) > 256 {
		head = head[:256]
	}
	lower := strings.ToLower(string(head))
	for _, bad := range []string{"<!doctype html", "<html", "<script", "<svg", "<?xml", "<?php", "#!/"} {
		if strings.HasPrefix(lower, bad) || strings.Contains(lower, "<script") {
			return "", "", fmt.Errorf("file content type is not allowed")
		}
	}

	detected := http.DetectContentType(data)
	if idx := strings.Index(detected, ";"); idx >= 0 {
		detected = strings.TrimSpace(detected[:idx])
	}
	if detected == "text/plain" && strings.EqualFold(filepath.Ext(filename), ".csv") {
		detected = "text/csv"
	}

	if imageOnly && !strings.HasPrefix(detected, "image/") {
		return "", "", fmt.Errorf("image file required (detected %s)", detected)
	}
	ext, ok := allowedMediaMimes[detected]
	if !ok {
		return "", "", fmt.Errorf("file type %q is not allowed", detected)
	}
	return detected, ext, nil
}

// resizeImageBilinear produces a proportional thumbnail fitting within maxDim
// using Go's standard image package with zero external dependencies.
func resizeImageBilinear(src image.Image, maxDim int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 || (sw <= maxDim && sh <= maxDim) {
		return src
	}
	var dw, dh int
	if sw >= sh {
		dw = maxDim
		dh = max(1, (sh*maxDim+sw/2)/sw)
	} else {
		dh = maxDim
		dw = max(1, (sw*maxDim+sh/2)/sh)
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	scaleX := float64(sw) / float64(dw)
	scaleY := float64(sh) / float64(dh)
	for y := 0; y < dh; y++ {
		fy := (float64(y)+0.5)*scaleY - 0.5
		y0 := int(fy)
		if y0 < 0 {
			y0 = 0
		}
		y1 := y0 + 1
		if y1 >= sh {
			y1 = sh - 1
		}
		wy := fy - float64(y0)
		if wy < 0 {
			wy = 0
		}
		for x := 0; x < dw; x++ {
			fx := (float64(x)+0.5)*scaleX - 0.5
			x0 := int(fx)
			if x0 < 0 {
				x0 = 0
			}
			x1 := x0 + 1
			if x1 >= sw {
				x1 = sw - 1
			}
			wx := fx - float64(x0)
			if wx < 0 {
				wx = 0
			}
			c00 := color.NRGBAModel.Convert(src.At(b.Min.X+x0, b.Min.Y+y0)).(color.NRGBA)
			c10 := color.NRGBAModel.Convert(src.At(b.Min.X+x1, b.Min.Y+y0)).(color.NRGBA)
			c01 := color.NRGBAModel.Convert(src.At(b.Min.X+x0, b.Min.Y+y1)).(color.NRGBA)
			c11 := color.NRGBAModel.Convert(src.At(b.Min.X+x1, b.Min.Y+y1)).(color.NRGBA)
			lerp := func(a00, a10, a01, a11 uint8) uint8 {
				top := float64(a00)*(1-wx) + float64(a10)*wx
				bot := float64(a01)*(1-wx) + float64(a11)*wx
				v := top*(1-wy) + bot*wy + 0.5
				if v < 0 {
					return 0
				}
				if v > 255 {
					return 255
				}
				return uint8(v)
			}
			dst.SetNRGBA(x, y, color.NRGBA{
				R: lerp(c00.R, c10.R, c01.R, c11.R),
				G: lerp(c00.G, c10.G, c01.G, c11.G),
				B: lerp(c00.B, c10.B, c01.B, c11.B),
				A: lerp(c00.A, c10.A, c01.A, c11.A),
			})
		}
	}
	return dst
}

func encodeVariant(img image.Image, keepAlpha bool) ([]byte, string, error) {
	var buf bytes.Buffer
	if keepAlpha {
		if err := png.Encode(&buf, img); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), ".png", nil
	}
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 82}); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), ".jpg", nil
}

// generateImageVariants decodes JPEG/PNG/GIF outside any DB transaction and
// returns dimensions plus optional thumb (320px) and preview (1280px) bytes.
func generateImageVariants(data []byte, mimeType string) (width, height int, thumbBytes []byte, thumbExt string, previewBytes []byte, previewExt string) {
	if int64(len(data)) > mediaMaxFileForResize {
		return 0, 0, nil, "", nil, ""
	}
	if mimeType != "image/jpeg" && mimeType != "image/png" && mimeType != "image/gif" {
		return 0, 0, nil, "", nil, ""
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, nil, "", nil, ""
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	if pixels > mediaMaxDecodePixels {
		return cfg.Width, cfg.Height, nil, "", nil, ""
	}
	needed := pixels * 4
	if !acquireDecodeBudget(needed) {
		return cfg.Width, cfg.Height, nil, "", nil, ""
	}
	defer releaseDecodeBudget(needed)

	var img image.Image
	switch format {
	case "jpeg":
		img, err = jpeg.Decode(bytes.NewReader(data))
	case "png":
		img, err = png.Decode(bytes.NewReader(data))
	case "gif":
		img, err = gif.Decode(bytes.NewReader(data))
	default:
		img, _, err = image.Decode(bytes.NewReader(data))
	}
	if err != nil || img == nil {
		return cfg.Width, cfg.Height, nil, "", nil, ""
	}

	keepAlpha := format == "png" || format == "gif"
	maxSide := max(cfg.Width, cfg.Height)
	if maxSide > mediaThumbMaxDim {
		if b, ext, err := encodeVariant(resizeImageBilinear(img, mediaThumbMaxDim), keepAlpha); err == nil {
			thumbBytes, thumbExt = b, ext
		}
	}
	if maxSide > mediaPreviewMaxDim {
		if b, ext, err := encodeVariant(resizeImageBilinear(img, mediaPreviewMaxDim), keepAlpha); err == nil {
			previewBytes, previewExt = b, ext
		}
	}
	return cfg.Width, cfg.Height, thumbBytes, thumbExt, previewBytes, previewExt
}

func (p *Panel) mediaSecret(r *web.Request) []byte {
	if r != nil {
		if k := strings.TrimSpace(os.Getenv("APP_KEY")); k != "" {
			return []byte(k)
		}
	}
	return []byte("asaka-media-key-" + p.idKey())
}

func (p *Panel) mediaCallerKey(r *web.Request) string {
	if r == nil {
		return ""
	}
	if id := auth.ID(r); id != "" {
		return id
	}
	if p.NotificationRecipient != nil {
		return p.NotificationRecipient(r)
	}
	return "anon"
}

func (p *Panel) signMediaUpload(r *web.Request, resource, field, relPath string) string {
	mac := hmac.New(sha256.New, p.mediaSecret(r))
	fmt.Fprintf(mac, "%s|%s|%s|%s|%s", p.idKey(), p.mediaCallerKey(r), resource, field, relPath)
	return hex.EncodeToString(mac.Sum(nil))
}

func (p *Panel) verifyMediaUpload(r *web.Request, resource, field, relPath, token string) bool {
	expected := p.signMediaUpload(r, resource, field, relPath)
	return hmac.Equal([]byte(expected), []byte(token))
}

func mediaFileRoot() string {
	return mediaLocalDir
}

func (p *Panel) mediaURL(id int64, variant string) string {
	base := fmt.Sprintf("%s/_media/%d", strings.TrimRight(p.Prefix, "/"), id)
	if variant != "" && variant != "orig" {
		return base + "?variant=" + variant
	}
	return base
}

// MediaOf returns the media items attached to (resource, recordID, collection)
// in sort order.
func MediaOf(ctx context.Context, resource string, recordID any, collection string) ([]MediaItem, error) {
	return MediaOfInTenant(ctx, "", resource, recordID, collection)
}

// MediaOfInTenant returns media items scoped to a tenant.
func MediaOfInTenant(ctx context.Context, tenantKey, resource string, recordID any, collection string) ([]MediaItem, error) {
	byID, err := mediaOfMany(ctx, tenantKey, "", resource, []string{fmt.Sprint(recordID)}, collection)
	if err != nil {
		return nil, err
	}
	return byID[fmt.Sprint(recordID)], nil
}

// MediaOfMany fetches a collection for multiple record IDs in a single query,
// keyed by stringified record ID.
func MediaOfMany(ctx context.Context, resource string, recordIDs []any, collection string) (map[string][]MediaItem, error) {
	ids := make([]string, 0, len(recordIDs))
	for _, id := range recordIDs {
		ids = append(ids, fmt.Sprint(id))
	}
	return mediaOfMany(ctx, "", "", resource, ids, collection)
}

func mediaOfMany(ctx context.Context, tenantKey, prefix, resource string, recordIDs []string, collection string) (map[string][]MediaItem, error) {
	out := make(map[string][]MediaItem, len(recordIDs))
	conn := db.From(ctx)
	if conn == nil || len(recordIDs) == 0 {
		return out, nil
	}
	d := dialectOf(conn)
	if err := ensureMediaTable(ctx, conn, d); err != nil {
		return nil, err
	}
	ph := make([]string, len(recordIDs))
	args := make([]any, 0, len(recordIDs)+3)
	args = append(args, tenantKey, resource, collection)
	for i, id := range recordIDs {
		ph[i] = fmt.Sprintf("$%d", i+4)
		args = append(args, id)
	}
	q, rargs := d.RewriteSQLWithArgs(
		fmt.Sprintf(`SELECT "id", "record_id", "disk", "path", "thumb_path", "preview_path", "filename", "mime_type", "size_bytes", "width", "height", "alt", "sort_order" FROM asaka_media WHERE "tenant_key" = $1 AND "resource" = $2 AND "collection" = $3 AND "record_id" IN (%s) ORDER BY "sort_order" ASC, "id" ASC`, strings.Join(ph, ", ")),
		args...,
	)
	rows, err := conn.QueryContext(ctx, q, rargs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var it MediaItem
		var thumbPath, previewPath string
		if err := rows.Scan(&it.ID, &it.RecordID, &it.Disk, &it.Path, &thumbPath, &previewPath, &it.Filename, &it.MimeType, &it.SizeBytes, &it.Width, &it.Height, &it.Alt, &it.SortOrder); err != nil {
			return nil, err
		}
		it.Resource = resource
		it.Collection = collection
		if prefix != "" {
			base := fmt.Sprintf("%s/_media/%d", strings.TrimRight(prefix, "/"), it.ID)
			it.URL = base
			if strings.HasPrefix(it.MimeType, "image/") {
				if thumbPath != "" {
					it.Thumb = base + "?variant=thumb"
				} else {
					it.Thumb = base
				}
				if previewPath != "" {
					it.Preview = base + "?variant=preview"
				} else {
					it.Preview = base
				}
			}
		}
		out[it.RecordID] = append(out[it.RecordID], it)
	}
	return out, rows.Err()
}

// AddMedia inserts a media record for an existing file path (for seeders or imports).
func AddMedia(ctx context.Context, m NewMedia) (int64, error) {
	conn := db.From(ctx)
	if conn == nil {
		return 0, errors.New("asaka: no database connection in context")
	}
	d := dialectOf(conn)
	if err := ensureMediaTable(ctx, conn, d); err != nil {
		return 0, err
	}
	disk := m.Disk
	if disk == "" {
		disk = "local"
	}
	filename := m.Filename
	if filename == "" {
		filename = filepath.Base(m.Path)
	}
	ins := `INSERT INTO asaka_media ("tenant_key", "panel_id", "resource", "record_id", "collection", "disk", "path", "thumb_path", "preview_path", "filename", "mime_type", "size_bytes", "width", "height", "alt", "sort_order", "created_at") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`
	return insertReturningID(ctx, conn, d, ins,
		m.TenantKey, m.PanelID, m.Resource, fmt.Sprint(m.RecordID), m.Collection,
		disk, m.Path, "", "", filename, m.MimeType, m.SizeBytes, m.Width, m.Height, m.Alt, m.SortOrder, time.Now(),
	)
}

// handleMediaUpload receives a file for a MediaField, sniffs its bytes, creates
// 320px/1280px thumbnails outside any DB transaction, and returns an HMAC-signed
// upload token bound to (panel, caller, resource, field, path).
func (p *Panel) handleMediaUpload(r *web.Request) *web.Response {
	resSlug := strings.TrimSpace(r.URL.Query().Get("resource"))
	fieldName := strings.TrimSpace(r.URL.Query().Get("field"))
	res := p.findResource(resSlug)
	if res == nil {
		return web.JSON(map[string]any{"message": "Unknown resource"}).WithStatus(http.StatusNotFound)
	}
	res = p.requestResource(r, res)
	if !res.Policy.AllowsCreate(r) && !res.Policy.AllowsUpdate(r) {
		return web.Abort(http.StatusForbidden)
	}
	var field *Field
	for _, f := range res.EffectiveFields() {
		if f.Name == fieldName && f.Type == "media" {
			fCopy := f
			field = &fCopy
			break
		}
	}
	if field == nil {
		return web.JSON(map[string]any{"message": "Unknown media field"}).WithStatus(http.StatusBadRequest)
	}

	type mediaUploadForm struct {
		File *web.Upload `json:"file"`
	}
	form, err := r.Bind[mediaUploadForm]()
	if err != nil || form.File == nil {
		return web.JSON(map[string]any{"message": "No file uploaded"}).WithStatus(http.StatusUnprocessableEntity)
	}
	maxKB := field.MaxSizeKB
	if maxKB <= 0 {
		maxKB = defaultMaxUploadKB
	}
	if maxKB > hardCapMaxUploadKB {
		maxKB = hardCapMaxUploadKB
	}
	rc, err := form.File.Open()
	if err != nil {
		return web.Fail(err)
	}
	defer rc.Close()

	data, err := io.ReadAll(io.LimitReader(rc, int64(maxKB)*1024+1))
	if err != nil {
		return web.Fail(err)
	}
	if int64(len(data)) > int64(maxKB)*1024 {
		return web.JSON(map[string]any{"message": fmt.Sprintf("File exceeds maximum allowed size of %d KB.", maxKB)}).WithStatus(http.StatusUnprocessableEntity)
	}

	mimeType, ext, err := sniffSafeMediaMime(data, form.File.Name, field.MediaImage)
	if err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(http.StatusUnprocessableEntity)
	}

	w, h, thumbBytes, thumbExt, previewBytes, previewExt := generateImageVariants(data, mimeType)

	tokenDir := filepath.Join(mediaFileRoot(), p.idKey(), res.Slug)
	if err := os.MkdirAll(tokenDir, 0o750); err != nil {
		return web.Fail(err)
	}
	baseHex := randomHex(16)
	relPath := filepath.ToSlash(filepath.Join(p.idKey(), res.Slug, baseHex+ext))
	if err := os.WriteFile(filepath.Join(mediaFileRoot(), filepath.FromSlash(relPath)), data, 0o640); err != nil {
		return web.Fail(err)
	}
	var thumbRel, previewRel string
	if len(thumbBytes) > 0 {
		thumbRel = filepath.ToSlash(filepath.Join(p.idKey(), res.Slug, baseHex+"_thumb"+thumbExt))
		_ = os.WriteFile(filepath.Join(mediaFileRoot(), filepath.FromSlash(thumbRel)), thumbBytes, 0o640)
	}
	if len(previewBytes) > 0 {
		previewRel = filepath.ToSlash(filepath.Join(p.idKey(), res.Slug, baseHex+"_preview"+previewExt))
		_ = os.WriteFile(filepath.Join(mediaFileRoot(), filepath.FromSlash(previewRel)), previewBytes, 0o640)
	}

	sig := p.signMediaUpload(r, res.Slug, field.Name, relPath)
	return web.JSON(map[string]any{
		"path":         relPath,
		"thumb_path":   thumbRel,
		"preview_path": previewRel,
		"filename":     filepath.Base(form.File.Name),
		"mime_type":    mimeType,
		"size_bytes":   len(data),
		"width":        w,
		"height":       h,
		"upload_token": sig,
	})
}

type submittedMediaItem struct {
	ID          int64  `json:"id"`
	Path        string `json:"path"`
	ThumbPath   string `json:"thumb_path"`
	PreviewPath string `json:"preview_path"`
	Filename    string `json:"filename"`
	MimeType    string `json:"mime_type"`
	SizeBytes   int64  `json:"size_bytes"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	Alt         string `json:"alt"`
	UploadToken string `json:"upload_token"`
}

func parseSubmittedMedia(raw any) ([]submittedMediaItem, error) {
	if raw == nil {
		return nil, nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var list []submittedMediaItem
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// syncRecordMedia validates ownership/signatures and synchronizes asaka_media
// rows for every MediaField present in payload. Removed files are deleted from
// disk after DB writes succeed.
func (p *Panel) syncRecordMedia(r *web.Request, res *Resource, recordID any, payload map[string]any) (map[string]string, error) {
	conn := db.From(r)
	if conn == nil {
		return nil, nil
	}
	tKey := p.tenantKeyForRecord(r, res)
	recKey := fmt.Sprint(recordID)
	fieldErrs := map[string]string{}
	var pathsToRemove []string

	for _, f := range res.EffectiveFields() {
		if f.Type != "media" {
			continue
		}
		raw, present := payload[f.Name]
		if !present {
			continue
		}
		items, err := parseSubmittedMedia(raw)
		if err != nil {
			fieldErrs[f.Name] = "Invalid media payload."
			continue
		}
		if f.Required && len(items) == 0 {
			fieldErrs[f.Name] = p.tr(r).T("valRequired", "label", p.tr(r).L(f.Label))
			continue
		}
		maxFiles := f.MediaMaxFiles
		if maxFiles <= 0 {
			maxFiles = 1
		}
		if len(items) > maxFiles {
			fieldErrs[f.Name] = fmt.Sprintf("At most %d file(s) allowed.", maxFiles)
			continue
		}
		if err := ensureMediaTable(r, conn, p.Dialect); err != nil {
			return nil, err
		}

		collection := f.MediaCollection
		if collection == "" {
			collection = f.Name
		}

		// Load existing media rows for this record+collection.
		existingRows := map[int64][3]string{} // id -> [path, thumb, preview]
		selQ, selA := p.Dialect.RewriteSQLWithArgs(
			`SELECT "id", "path", "thumb_path", "preview_path" FROM asaka_media WHERE "tenant_key" = $1 AND "resource" = $2 AND "record_id" = $3 AND "collection" = $4`,
			tKey, res.Slug, recKey, collection,
		)
		rows, err := conn.QueryContext(r, selQ, selA...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var p0, p1, p2 string
			if err := rows.Scan(&id, &p0, &p1, &p2); err == nil {
				existingRows[id] = [3]string{p0, p1, p2}
			}
		}
		rows.Close()

		// Validate every item before writing.
		keepIDs := map[int64]bool{}
		seenNewPaths := map[string]bool{}
		for _, it := range items {
			if it.ID > 0 {
				if _, ok := existingRows[it.ID]; !ok {
					fieldErrs[f.Name] = "Media item does not belong to this record."
					break
				}
				keepIDs[it.ID] = true
				continue
			}
			if it.Path == "" || !p.verifyMediaUpload(r, res.Slug, f.Name, it.Path, it.UploadToken) {
				fieldErrs[f.Name] = "Invalid or unauthorized media upload token."
				break
			}
			if seenNewPaths[it.Path] {
				fieldErrs[f.Name] = "Duplicate media upload cannot be attached twice."
				break
			}
			seenNewPaths[it.Path] = true
			// Ensure the upload is not already attached to another record.
			chkQ, chkA := p.Dialect.RewriteSQLWithArgs(`SELECT COUNT(*) FROM asaka_media WHERE "path" = $1`, it.Path)
			var cnt int
			if err := conn.QueryRowContext(r, chkQ, chkA...).Scan(&cnt); err == nil && cnt > 0 {
				fieldErrs[f.Name] = "This upload is already attached to another record."
				break
			}
		}
		if len(fieldErrs) > 0 {
			continue
		}

		// Delete removed rows first, then update kept rows and insert new ones.
		for id, paths := range existingRows {
			if !keepIDs[id] {
				delQ, delA := p.Dialect.RewriteSQLWithArgs(`DELETE FROM asaka_media WHERE "id" = $1`, id)
				if _, err := conn.ExecContext(r, delQ, delA...); err != nil {
					return nil, err
				}
				for _, rp := range paths {
					if rp != "" {
						pathsToRemove = append(pathsToRemove, rp)
					}
				}
			}
		}
		now := time.Now()
		for idx, it := range items {
			alt := strings.TrimSpace(it.Alt)
			if len(alt) > 500 {
				alt = alt[:500]
			}
			if it.ID > 0 {
				updQ, updA := p.Dialect.RewriteSQLWithArgs(
					`UPDATE asaka_media SET "alt" = $1, "sort_order" = $2 WHERE "id" = $3`,
					alt, idx, it.ID,
				)
				if _, err := conn.ExecContext(r, updQ, updA...); err != nil {
					return nil, err
				}
				continue
			}
			ins := `INSERT INTO asaka_media ("tenant_key", "panel_id", "resource", "record_id", "collection", "disk", "path", "thumb_path", "preview_path", "filename", "mime_type", "size_bytes", "width", "height", "alt", "sort_order", "created_at") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`
			if _, err := insertReturningID(r, conn, p.Dialect, ins,
				tKey, p.idKey(), res.Slug, recKey, collection, "local",
				it.Path, it.ThumbPath, it.PreviewPath, filepath.Base(it.Filename),
				it.MimeType, it.SizeBytes, it.Width, it.Height, alt, idx, now,
			); err != nil {
				return nil, err
			}
		}
	}

	if len(fieldErrs) > 0 {
		return fieldErrs, nil
	}
	for _, rel := range pathsToRemove {
		_ = os.Remove(filepath.Join(mediaFileRoot(), filepath.FromSlash(rel)))
	}
	return nil, nil
}

func (p *Panel) hydrateRecordsMedia(r *web.Request, res *Resource, records []map[string]any) {
	if len(records) == 0 {
		return
	}
	collections := map[string]string{} // field/col name -> collection
	for _, c := range res.Columns {
		if c.Type == "media" {
			col := c.MediaCollection
			if col == "" {
				col = c.Name
			}
			collections[c.Name] = col
		}
	}
	for _, f := range res.EffectiveFields() {
		if f.Type == "media" {
			col := f.MediaCollection
			if col == "" {
				col = f.Name
			}
			collections[f.Name] = col
		}
	}
	if len(collections) == 0 {
		return
	}
	ids := make([]string, 0, len(records))
	for _, rec := range records {
		if rec["id"] != nil {
			ids = append(ids, fmt.Sprint(rec["id"]))
		}
	}
	tKey := p.tenantKeyForRecord(r, res)
	for fieldName, colName := range collections {
		byRec, err := mediaOfMany(r, tKey, p.Prefix, res.Slug, ids, colName)
		if err != nil {
			continue
		}
		for _, rec := range records {
			k := fmt.Sprint(rec["id"])
			if items := byRec[k]; len(items) > 0 {
				rec[fieldName] = items
			} else {
				rec[fieldName] = []MediaItem{}
			}
		}
	}
}

func deleteMediaForRecord(ctx context.Context, d Dialect, tenantKey, resource string, recordID any) error {
	conn := db.From(ctx)
	if conn == nil {
		return nil
	}
	recKey := fmt.Sprint(recordID)
	selQ, selA := d.RewriteSQLWithArgs(
		`SELECT "path", "thumb_path", "preview_path" FROM asaka_media WHERE "tenant_key" = $1 AND "resource" = $2 AND "record_id" = $3`,
		tenantKey, resource, recKey,
	)
	rows, err := conn.QueryContext(ctx, selQ, selA...)
	if err != nil {
		return nil // table may not exist yet
	}
	var toRemove []string
	for rows.Next() {
		var p0, p1, p2 string
		if err := rows.Scan(&p0, &p1, &p2); err == nil {
			for _, rp := range []string{p0, p1, p2} {
				if rp != "" {
					toRemove = append(toRemove, rp)
				}
			}
		}
	}
	rows.Close()
	delQ, delA := d.RewriteSQLWithArgs(
		`DELETE FROM asaka_media WHERE "tenant_key" = $1 AND "resource" = $2 AND "record_id" = $3`,
		tenantKey, resource, recKey,
	)
	if _, err := conn.ExecContext(ctx, delQ, delA...); err != nil {
		return err
	}
	for _, rel := range toRemove {
		_ = os.Remove(filepath.Join(mediaFileRoot(), filepath.FromSlash(rel)))
	}
	return nil
}

// handleServeMedia serves GET {prefix}/_media/{id}?variant=orig|thumb|preview
// after verifying panel auth, tenant scope, and resource view/record access.
func (p *Panel) handleServeMedia(r *web.Request) *web.Response {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return web.Abort(http.StatusNotFound)
	}
	conn := db.From(r)
	if conn == nil {
		return web.Abort(http.StatusNotFound)
	}
	if err := ensureMediaTable(r, conn, p.Dialect); err != nil {
		return web.Fail(err)
	}
	var tenantKey, resSlug, recID, path, thumbPath, previewPath, filename, mimeType string
	q, args := p.Dialect.RewriteSQLWithArgs(
		`SELECT "tenant_key", "resource", "record_id", "path", "thumb_path", "preview_path", "filename", "mime_type" FROM asaka_media WHERE "id" = $1`,
		id,
	)
	if err := conn.QueryRowContext(r, q, args...).Scan(&tenantKey, &resSlug, &recID, &path, &thumbPath, &previewPath, &filename, &mimeType); err != nil {
		return web.Abort(http.StatusNotFound)
	}

	res := p.findResource(resSlug)
	if res == nil {
		return web.Abort(http.StatusNotFound)
	}
	res = p.requestResource(r, res)
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}
	if expectedTenant := p.tenantKeyForRecord(r, res); expectedTenant != tenantKey {
		return web.Abort(http.StatusNotFound)
	}

	targetPath := path
	switch r.URL.Query().Get("variant") {
	case "thumb":
		if thumbPath != "" {
			targetPath = thumbPath
		}
	case "preview":
		if previewPath != "" {
			targetPath = previewPath
		}
	}
	cleanRel := filepath.Clean(filepath.FromSlash(targetPath))
	if strings.HasPrefix(cleanRel, "..") || filepath.IsAbs(cleanRel) {
		return web.Abort(http.StatusNotFound)
	}
	absPath, err := filepath.Abs(filepath.Join(mediaFileRoot(), cleanRel))
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() {
		return web.Abort(http.StatusNotFound)
	}
	ct := mimeType
	if targetPath != path {
		if strings.HasSuffix(targetPath, ".png") {
			ct = "image/png"
		} else if strings.HasSuffix(targetPath, ".jpg") {
			ct = "image/jpeg"
		}
	}
	resp := web.File(absPath).
		WithHeader("X-Content-Type-Options", "nosniff").
		WithHeader("Cache-Control", "private, max-age=3600")
	if ct != "" {
		resp = resp.WithHeader("Content-Type", ct)
	}
	if !strings.HasPrefix(ct, "image/") && !strings.HasPrefix(ct, "audio/") && !strings.HasPrefix(ct, "video/") {
		resp = resp.
			WithHeader("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, filepath.Base(filename))).
			WithHeader("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	return resp
}
