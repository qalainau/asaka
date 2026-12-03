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
	uploadBaseDir       = "public/uploads/asaka"
	defaultMaxUploadKB  = 10240 // 10 MB
	hardCapMaxUploadKB  = 20480 // 20 MB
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

	if err := os.MkdirAll(uploadBaseDir, 0o755); err != nil {
		return web.Fail(err)
	}

	storedName := fmt.Sprintf("%d_%s_%s", time.Now().UnixMilli(), randomHex(4), safeName)
	destPath := filepath.Join(uploadBaseDir, storedName)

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

	if err := os.WriteFile(destPath, data, 0o644); err != nil {
		return web.Fail(err)
	}

	mimeType := allowedUploadExtensions[ext]
	if len(data) > 0 && ext != ".svg" && ext != ".csv" && ext != ".json" {
		detected := http.DetectContentType(data)
		if detected != "" && detected != "application/octet-stream" {
			mimeType = detected
		}
	}

	return web.JSON(map[string]any{
		"url":  "/uploads/asaka/" + storedName,
		"name": filepath.Base(header.Filename),
		"size": len(data),
		"mime": mimeType,
	})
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

	return web.File(fullPath)
}
