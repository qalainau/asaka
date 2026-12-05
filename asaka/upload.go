package asaka

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.laravel.com/web"
)

const (
	uploadBaseDir      = "public/uploads/asaka"
	defaultMaxUploadKB = 10240 // 10 MB
	hardCapMaxUploadKB = 20480 // 20 MB
)

var allowedUploadExtensions = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
	".pdf":  "application/pdf",
	".csv":  "text/csv",
	".txt":  "text/plain",
	".json": "application/json",
}

// validateUploadFile validates file extension, size limit, and sanitizes the filename.
func validateUploadFile(filename string, size int64, maxSizeKB int) (ext string, safeBase string, errMsg string) {
	base := filepath.Base(strings.TrimSpace(filename))
	if base == "" || base == "." || base == "/" {
		return "", "", "Invalid file name."
	}

	ext = strings.ToLower(filepath.Ext(base))
	if _, ok := allowedUploadExtensions[ext]; !ok {
		return "", "", fmt.Sprintf("File type %q is not allowed. Allowed: png, jpg, jpeg, gif, webp, svg, pdf, csv, txt, json.", ext)
	}

	if maxSizeKB <= 0 {
		maxSizeKB = defaultMaxUploadKB
	}
	if maxSizeKB > hardCapMaxUploadKB {
		maxSizeKB = hardCapMaxUploadKB
	}

	if size > int64(maxSizeKB)*1024 {
		return "", "", fmt.Sprintf("File exceeds maximum allowed size of %d KB.", maxSizeKB)
	}

	stem := strings.TrimSuffix(base, filepath.Ext(base))
	var b strings.Builder
	for _, r := range stem {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
		case r == '-' || r == '_':
			b.WriteRune(r)
		case unicode.IsSpace(r) || r == '.':
			b.WriteByte('_')
		}
		if b.Len() >= 60 {
			break
		}
	}
	cleaned := strings.Trim(b.String(), "_-")
	if cleaned == "" {
		cleaned = "file"
	}

	return ext, cleaned + ext, ""
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

// handleUpload stores the file under public/uploads/asaka with an unguessable name.
// The name is the only secret: anyone holding the URL can fetch the file, and a
// front web server that serves public/ directly bypasses the panel guard.
func (p *Panel) handleUpload(r *web.Request) *web.Response {
	if err := r.ParseMultipartForm(int64(hardCapMaxUploadKB) * 1024); err != nil {
		return web.JSON(map[string]any{"error": "Unable to parse multipart upload."}).WithStatus(http.StatusBadRequest)
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		return web.JSON(map[string]any{"error": "Missing file field in upload request."}).WithStatus(http.StatusBadRequest)
	}
	defer file.Close()

	maxKB := defaultMaxUploadKB
	if rawMax := strings.TrimSpace(r.FormValue("max_size_kb")); rawMax != "" {
		if parsed, err := strconv.Atoi(rawMax); err == nil && parsed > 0 {
			maxKB = parsed
		}
	}

	ext, safeName, errMsg := validateUploadFile(header.Filename, header.Size, maxKB)
	if errMsg != "" {
		return web.JSON(map[string]any{"error": errMsg}).WithStatus(http.StatusUnprocessableEntity)
	}

	// Read with hard cap to enforce maxKB even when header.Size is spoofed/unknown.
	limitBytes := int64(maxKB) * 1024
	if limitBytes > int64(hardCapMaxUploadKB)*1024 {
		limitBytes = int64(hardCapMaxUploadKB) * 1024
	}
	limited := io.LimitReader(file, limitBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return web.Fail(err)
	}
	if int64(len(data)) > limitBytes {
		return web.JSON(map[string]any{
			"error": fmt.Sprintf("File exceeds maximum allowed size of %d KB.", maxKB),
		}).WithStatus(http.StatusUnprocessableEntity)
	}

	mimeType, contentErr := validateUploadContent(ext, data)
	if contentErr != "" {
		return web.JSON(map[string]any{"error": contentErr}).WithStatus(http.StatusUnprocessableEntity)
	}

	if err := os.MkdirAll(uploadBaseDir, 0o755); err != nil {
		return web.Fail(err)
	}

	storedName := fmt.Sprintf("%d_%s_%s", time.Now().UnixMilli(), randomHex(16), safeName)
	destPath := filepath.Join(uploadBaseDir, storedName)

	if err := os.WriteFile(destPath, data, 0o644); err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{
		"url":  "/uploads/asaka/" + storedName,
		"name": filepath.Base(header.Filename),
		"size": len(data),
		"mime": mimeType,
	})
}

// validateUploadContent verifies that the sniffed MIME type matches the uploaded
// file extension and rejects HTML/script payloads disguised as images or docs.
func validateUploadContent(ext string, data []byte) (string, string) {
	expected, ok := allowedUploadExtensions[ext]
	if !ok {
		return "", fmt.Sprintf("File type %q is not allowed.", ext)
	}
	if len(data) == 0 {
		return "", "Uploaded file is empty."
	}

	detectedFull := http.DetectContentType(data)
	detected := strings.ToLower(strings.TrimSpace(strings.SplitN(detectedFull, ";", 2)[0]))

	if detected == "text/html" || detected == "application/javascript" || detected == "text/javascript" {
		return "", fmt.Sprintf("File content (%s) is not allowed for %s uploads.", detected, ext)
	}

	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".pdf":
		if detected != expected {
			return "", fmt.Sprintf("File content (%s) does not match %s extension.", detected, ext)
		}
		return expected, ""
	case ".svg":
		if detected != "text/xml" && detected != "application/xml" && detected != "text/plain" && detected != "image/svg+xml" {
			return "", fmt.Sprintf("File content (%s) does not match .svg extension.", detected)
		}
		if strings.Contains(strings.ToLower(string(data)), "<script") {
			return "", "SVG files containing <script> tags are not allowed."
		}
		return expected, ""
	case ".csv", ".txt", ".json":
		if detected != "text/plain" && detected != expected {
			return "", fmt.Sprintf("File content (%s) does not match %s extension.", detected, ext)
		}
		return expected, ""
	default:
		return "", fmt.Sprintf("File type %q is not allowed.", ext)
	}
}

// isSafeInlineUploadExt returns true only for raster images and PDFs that may be
// rendered inline safely. SVG and text/data formats must be served as attachments.
func isSafeInlineUploadExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".pdf":
		return true
	default:
		return false
	}
}

func applyUploadServeHeaders(resp *web.Response, filename string) *web.Response {
	resp = resp.WithHeader("X-Content-Type-Options", "nosniff")
	ext := strings.ToLower(filepath.Ext(filename))
	if !isSafeInlineUploadExt(ext) {
		safeDisp := strings.ReplaceAll(filepath.Base(filename), `"`, "")
		resp = resp.
			WithHeader("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, safeDisp)).
			WithHeader("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	return resp
}

func (p *Panel) handleServeUpload(r *web.Request) *web.Response {
	filename := strings.TrimSpace(r.PathValue("filename"))
	if filename == "" || strings.Contains(filename, "..") || strings.ContainsAny(filename, `/\`) || filepath.Base(filename) != filename {
		return web.Abort(http.StatusNotFound)
	}

	fullPath := filepath.Join(uploadBaseDir, filename)
	info, err := os.Stat(fullPath)
	if err != nil || info.IsDir() {
		return web.Abort(http.StatusNotFound)
	}

	return applyUploadServeHeaders(web.File(fullPath), filename)
}
