package asaka

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.laravel.com/config"
	"go.laravel.com/storage"
	"go.laravel.com/web"
)

const (
	uploadBaseDir      = "storage/app/private/asaka/uploads"
	uploadDiskDir      = "asaka/uploads" // where WithUploadDisk keeps the files on the disk
	uploadURLLifetime  = 5 * time.Minute
	defaultMaxUploadKB = 10240 // 10 MB
	hardCapMaxUploadKB = 20480 // 20 MB
)

func (p *Panel) uploadURLPrefix() string {
	return strings.TrimRight(p.Prefix, "/") + "/uploads/"
}

func (p *Panel) uploadLocalDir() string {
	return filepath.Join(uploadBaseDir, p.idKey())
}

func (p *Panel) uploadDiskKey(filename string) string {
	return uploadDiskDir + "/" + p.idKey() + "/" + filename
}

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

// uploadForm is what handleUpload reads from the multipart body, which the
// framework has already read when the handler runs.
type uploadForm struct {
	File      *web.Upload `json:"file"`
	MaxSizeKB string      `json:"max_size_kb"`
}

// handleUpload stores the file with an unguessable name: on the disk of
// WithUploadDisk, or else under public/uploads/asaka.
// The name is the only secret: anyone holding the URL can fetch the file, and a
// front web server that serves public/ directly bypasses the panel guard.
func (p *Panel) handleUpload(r *web.Request) *web.Response {
	form, err := r.Bind[uploadForm]()
	if err != nil {
		return web.JSON(map[string]any{"error": "Unable to parse multipart upload."}).WithStatus(http.StatusBadRequest)
	}
	if form.File == nil {
		return web.JSON(map[string]any{"error": "Missing file field in upload request."}).WithStatus(http.StatusBadRequest)
	}
	file, err := form.File.Open()
	if err != nil {
		return web.Fail(err)
	}
	defer file.Close()

	maxKB := defaultMaxUploadKB
	if rawMax := strings.TrimSpace(form.MaxSizeKB); rawMax != "" {
		if parsed, err := strconv.Atoi(rawMax); err == nil && parsed > 0 {
			maxKB = parsed
		}
	}

	ext, safeName, errMsg := validateUploadFile(form.File.Name, form.File.Size, maxKB)
	if errMsg != "" {
		return web.JSON(map[string]any{"error": errMsg}).WithStatus(http.StatusUnprocessableEntity)
	}

	// Read with hard cap to enforce maxKB even when form.File.Size is spoofed/unknown.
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

	storedName := fmt.Sprintf("%d_%s_%s", time.Now().UnixMilli(), randomHex(16), safeName)
	if p.uploadDisk != "" {
		disk, err := p.uploadDiskOf(r)
		if err != nil {
			return web.Fail(err)
		}
		if err := disk.Put(r, p.uploadDiskKey(storedName), data); err != nil {
			return web.Fail(err)
		}
	} else {
		dir := p.uploadLocalDir()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return web.Fail(err)
		}
		if err := os.WriteFile(filepath.Join(dir, storedName), data, 0o600); err != nil {
			return web.Fail(err)
		}
	}

	return web.JSON(map[string]any{
		"url":  p.uploadURLPrefix() + storedName,
		"name": filepath.Base(form.File.Name),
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
		if reason := validateSVGActiveContent(data); reason != "" {
			return "", reason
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

// validateSVGActiveContent rejects SVGs that contain scripts, event handlers,
// foreignObject/animation gadgets, entity declarations, or dangerous URI schemes.
func validateSVGActiveContent(data []byte) string {
	lower := strings.ToLower(string(data))
	if strings.Contains(lower, "<script") {
		return "SVG files containing <script> tags are not allowed."
	}
	if strings.Contains(lower, "<!entity") || strings.Contains(lower, "<!doctype") {
		return "SVG files containing DOCTYPE or ENTITY declarations are not allowed."
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return ""
		}
		if err != nil {
			return "SVG file is not valid XML."
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		tag := strings.ToLower(se.Name.Local)
		switch tag {
		case "script", "foreignobject", "iframe", "object", "embed", "animate", "set", "animatetransform", "animatemotion", "handler", "listener":
			return fmt.Sprintf("SVG files containing <%s> elements are not allowed.", tag)
		}
		for _, attr := range se.Attr {
			name := strings.ToLower(attr.Name.Local)
			if strings.HasPrefix(name, "on") {
				return fmt.Sprintf("SVG files containing event handler attribute %q are not allowed.", name)
			}
			if name == "href" || name == "src" || name == "action" || name == "formaction" || name == "from" || name == "to" || name == "values" {
				val := strings.ToLower(strings.Map(func(r rune) rune {
					if r <= 0x20 || unicode.IsSpace(r) {
						return -1
					}
					return r
				}, attr.Value))
				if strings.HasPrefix(val, "javascript:") || strings.HasPrefix(val, "vbscript:") || strings.HasPrefix(val, "data:") {
					return "SVG files containing active URI schemes are not allowed."
				}
			}
		}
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

// uploadDiskPolicy says how the files of the disk called name are served. A
// local disk is streamed by the app: its mount would serve a redirect target
// with a sandbox that stops a PDF from showing. A bucket may redirect. A
// public local disk is refused, because its mount serves the files with no
// guard and no signature, which is what the guarded route is for. A read-through
// disk redirects only if every disk behind it can.
func uploadDiskPolicy(cfg *config.Config, name string) (redirect bool, err error) {
	redirect, err = diskPolicy(cfg.Filesystems.Disks, name, 0)
	if err != nil {
		return false, fmt.Errorf("asaka: WithUploadDisk(%q): %w", name, err)
	}
	return redirect, nil
}

func diskPolicy(disks map[string]config.Disk, name string, depth int) (bool, error) {
	disk, ok := disks[name]
	if !ok || depth > 8 {
		return false, fmt.Errorf("config.Filesystems.Disks does not have a disk named %q; add the disk or use the name of one that it has", name)
	}
	switch d := disk.(type) {
	case config.LocalDisk:
		if d.Public {
			return false, fmt.Errorf("the disk %q is public, so its mount (%s) would serve the files with no guard and no signature; use a private disk (Public: false)", name, d.Mount)
		}
		return false, nil
	case config.ReadThroughDisk:
		primary, err := diskPolicy(disks, d.Primary, depth+1)
		if err != nil {
			return false, err
		}
		fallback, err := diskPolicy(disks, d.Fallback, depth+1)
		return primary && fallback, err
	}
	return true, nil
}

// uploadDiskOf is the disk of WithUploadDisk. A name that the config lacks is
// an error here, not a panic: asaka.Package refuses it at startup, but a panel
// that is mounted by hand has no config to check against.
func (p *Panel) uploadDiskOf(r *web.Request) (disk *storage.Disk, err error) {
	if _, err := uploadDiskPolicy(config.From(r), p.uploadDisk); err != nil {
		return nil, err
	}
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("asaka: WithUploadDisk(%q): %v", p.uploadDisk, rec)
		}
	}()
	return storage.From(r).Disk(p.uploadDisk), nil
}

func (p *Panel) handleServeUpload(r *web.Request) *web.Response {
	filename := strings.TrimSpace(r.PathValue("filename"))
	if filename == "" || strings.Contains(filename, "..") || strings.ContainsAny(filename, `/\`) || filepath.Base(filename) != filename {
		return web.Abort(http.StatusNotFound)
	}

	var diskErr error
	if p.uploadDisk != "" {
		resp, err := p.serveUploadFromDisk(r, filename)
		if resp != nil {
			return resp
		}
		diskErr = err
	}

	// Files that were uploaded before WithUploadDisk are still in the panel's local folder.
	fullPath, err := filepath.Abs(filepath.Join(p.uploadLocalDir(), filename))
	if err == nil {
		if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
			return applyUploadServeHeaders(web.File(fullPath), filename)
		}
	}
	// A name that the disk refuses is no file, as it is for the local folder.
	if diskErr != nil && !errors.Is(diskErr, fs.ErrInvalid) && !errors.Is(diskErr, fs.ErrNotExist) {
		return web.Fail(diskErr)
	}
	return web.Abort(http.StatusNotFound)
}

// serveUploadFromDisk answers for a file on the disk of WithUploadDisk. It
// returns no response when the disk does not have the file, and the error when
// the disk cannot say (S3 answers 403 to a key that may not list the bucket),
// so the caller can still look in the local folder. Images and PDFs of a
// bucket go to a temporary URL, so the bytes do not pass through the app.
// Everything else is streamed with the headers of a local file: the bucket
// could not send attachment, sandbox and nosniff, and an SVG that it served
// inline would run its script on the bucket's origin.
func (p *Panel) serveUploadFromDisk(r *web.Request, filename string) (*web.Response, error) {
	disk, err := p.uploadDiskOf(r)
	if err != nil {
		return nil, err
	}
	path := p.uploadDiskKey(filename)
	if ok, err := disk.Exists(r, path); err != nil || !ok {
		return nil, err
	}

	ext := strings.ToLower(filepath.Ext(filename))
	if isSafeInlineUploadExt(ext) {
		if redirect, _ := uploadDiskPolicy(config.From(r), p.uploadDisk); redirect {
			// A disk that cannot sign a URL is streamed like the rest.
			if link, err := disk.TemporaryURL(r, path, uploadURLLifetime); err == nil {
				return web.Redirect(link), nil
			}
		}
	}

	contentType := mime.TypeByExtension(ext)
	if contentType == "" {
		contentType = allowedUploadExtensions[ext]
	}
	return web.DiskFile(disk, path).
		WithHeader("Content-Type", contentType).
		Then(func(_ *web.Request, res *web.Response) error {
			// DiskFile puts its own sandbox on everything, which would stop a PDF from showing.
			res.Header.Del("Content-Security-Policy")
			applyUploadServeHeaders(res, filename)
			return nil
		}), nil
}
