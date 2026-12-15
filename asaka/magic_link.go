package asaka

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"go.laravel.com/web"
)

// MagicLinkConfig enables time-limited, HMAC-signed single-record URLs for
// external partners or clients (view allowed fields, download PDF, or confirm/approve)
// without requiring a panel account.
type MagicLinkConfig struct {
	Enabled bool
	// TTL is the default expiration duration for generated links (default 7 days).
	TTL time.Duration
	// Fields is the explicit allowlist of columns exposed to external viewers.
	// Columns not listed here are never sent on GET {prefix}/magic/{token}.
	Fields []string
	// AllowPDF exposes GET {prefix}/magic/{token}/pdf for single-record PDF download.
	AllowPDF bool
	// AllowActions lists external action names permitted on POST {prefix}/magic/{token}/action
	// (e.g. "confirm", "approve", "reject").
	AllowActions []string
	// OnAction handles an external partner action submitted via POST {prefix}/magic/{token}/action.
	OnAction func(ctx context.Context, recordKey any, action string, data map[string]any) (string, error)
	// Now optionally overrides the clock (useful in tests).
	Now func() time.Time
}

type magicLinkClaims struct {
	Panel    string `json:"p"`
	Resource string `json:"r"`
	Key      string `json:"k"`
	Tenant   string `json:"t,omitempty"`
	Exp      int64  `json:"e"`
	Nonce    string `json:"n"`
}

func magicLinkSigningKey(ctx context.Context) []byte {
	if k := appKey(ctx); len(k) > 0 {
		return append([]byte("asaka:magic-link:"), k...)
	}
	if raw := strings.TrimSpace(os.Getenv("APP_KEY")); raw != "" {
		if strings.HasPrefix(raw, "base64:") {
			if decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(raw, "base64:")); err == nil && len(decoded) > 0 {
				return append([]byte("asaka:magic-link:"), decoded...)
			}
		}
		return append([]byte("asaka:magic-link:"), []byte(raw)...)
	}
	return []byte("asaka:magic-link:dev-fallback")
}

// CreateMagicLinkToken signs a stateless HMAC-SHA256 token granting scoped
// single-record access to res/recordKey under tenantKey for ttl (default 7d).
func (p *Panel) CreateMagicLinkToken(ctx context.Context, res *Resource, recordKey any, tenantKey string, ttl time.Duration) (string, error) {
	if res == nil || res.MagicLink == nil || !res.MagicLink.Enabled {
		return "", errors.New("asaka: MagicLink is not enabled on this resource")
	}
	if ttl <= 0 {
		ttl = res.MagicLink.TTL
		if ttl <= 0 {
			ttl = 7 * 24 * time.Hour
		}
	}
	now := time.Now()
	if res.MagicLink.Now != nil {
		now = res.MagicLink.Now()
	}
	var nonceBytes [8]byte
	_, _ = rand.Read(nonceBytes[:])
	claims := magicLinkClaims{
		Panel:    p.idKey(),
		Resource: res.Slug,
		Key:      fmt.Sprint(sqlKey(recordKey)),
		Tenant:   tenantKey,
		Exp:      now.Add(ttl).Unix(),
		Nonce:    hex.EncodeToString(nonceBytes[:]),
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, magicLinkSigningKey(ctx))
	mac.Write([]byte(payloadB64))
	sigB64 := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return payloadB64 + "." + sigB64, nil
}

// CreateMagicLinkURL returns the full path "{prefix}/magic/{token}" for a single record.
func (p *Panel) CreateMagicLinkURL(ctx context.Context, res *Resource, recordKey any, tenantKey string, ttl time.Duration) (string, error) {
	tok, err := p.CreateMagicLinkToken(ctx, res, recordKey, tenantKey, ttl)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/magic/%s", p.Prefix, tok), nil
}

func (p *Panel) verifyMagicLinkToken(ctx context.Context, token string) (*Resource, any, *magicLinkClaims, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, nil, nil, errors.New("invalid token")
	}
	mac := hmac.New(sha256.New, magicLinkSigningKey(ctx))
	mac.Write([]byte(parts[0]))
	expectedSig := mac.Sum(nil)
	gotSig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(expectedSig, gotSig) {
		return nil, nil, nil, errors.New("invalid signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, nil, nil, errors.New("invalid payload")
	}
	var claims magicLinkClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, nil, nil, errors.New("invalid claims")
	}
	if claims.Panel != p.idKey() {
		return nil, nil, nil, errors.New("panel mismatch")
	}
	var res *Resource
	for _, candidate := range p.Resources {
		if candidate != nil && candidate.Slug == claims.Resource {
			res = candidate
			break
		}
	}
	if res == nil || res.MagicLink == nil || !res.MagicLink.Enabled {
		return nil, nil, nil, errors.New("magic link disabled")
	}
	now := time.Now()
	if res.MagicLink.Now != nil {
		now = res.MagicLink.Now()
	}
	if now.Unix() > claims.Exp {
		return nil, nil, nil, errors.New("token expired")
	}
	key, ok := res.routeKey(claims.Key)
	if !ok {
		return nil, nil, nil, errors.New("invalid key")
	}
	return res, key, &claims, nil
}

func (p *Panel) fetchMagicRecord(r *web.Request, res *Resource, key any, claims *magicLinkClaims) (map[string]any, error) {
	tc := tenantCond{}
	if p.TenantColumn != "" && !res.SkipTenant {
		if claims.Tenant == "" {
			tc.deny = true
		} else {
			tc.column = p.TenantColumn
			tc.value = claims.Tenant
			tc.ok = true
		}
	}
	row, err := p.readRecordRow(r, tc, res, key, false)
	if err != nil || row == nil {
		return nil, err
	}
	if len(res.HasManySyncs) > 0 {
		_ = p.hydrateHasManySyncs(r, res, key, row)
	}
	return row, nil
}

func (p *Panel) handleMagicLinkView(r *web.Request) *web.Response {
	res, key, claims, err := p.verifyMagicLinkToken(r, r.PathValue("token"))
	if err != nil {
		return web.JSON(map[string]any{"error": err.Error()}).WithStatus(http.StatusForbidden)
	}
	row, err := p.fetchMagicRecord(r, res, key, claims)
	if err != nil {
		return web.Fail(err)
	}
	if row == nil {
		return web.Abort(http.StatusNotFound)
	}

	exposed := map[string]any{"id": row["id"]}
	if len(res.MagicLink.Fields) > 0 {
		for _, f := range res.MagicLink.Fields {
			if val, ok := row[f]; ok {
				exposed[f] = val
			}
		}
	} else {
		for _, c := range res.Columns {
			if val, ok := row[c.Name]; ok {
				exposed[c.Name] = val
			}
		}
	}
	out := map[string]any{
		"resource":      res.Slug,
		"label":         res.SingularLabel,
		"record":        exposed,
		"allow_pdf":     res.MagicLink.AllowPDF,
		"allow_actions": res.MagicLink.AllowActions,
		"expires_at":    time.Unix(claims.Exp, 0).UTC().Format(time.RFC3339),
	}
	if res.MagicLink.AllowPDF {
		out["pdf_url"] = fmt.Sprintf("%s/magic/%s/pdf", p.Prefix, r.PathValue("token"))
	}
	return web.JSON(out)
}

func (p *Panel) handleMagicLinkPDF(r *web.Request) *web.Response {
	res, key, claims, err := p.verifyMagicLinkToken(r, r.PathValue("token"))
	if err != nil {
		return web.JSON(map[string]any{"error": err.Error()}).WithStatus(http.StatusForbidden)
	}
	if !res.MagicLink.AllowPDF {
		return web.Abort(http.StatusForbidden)
	}
	row, err := p.fetchMagicRecord(r, res, key, claims)
	if err != nil {
		return web.Fail(err)
	}
	if row == nil {
		return web.Abort(http.StatusNotFound)
	}

	// Build PDF using only allowlisted fields when configured.
	pdfRes := *res
	if len(res.MagicLink.Fields) > 0 {
		allowed := map[string]bool{}
		for _, f := range res.MagicLink.Fields {
			allowed[f] = true
		}
		var cols []Column
		for _, c := range res.Columns {
			if allowed[c.Name] {
				cols = append(cols, c)
			}
		}
		if len(cols) == 0 {
			for _, f := range res.MagicLink.Fields {
				cols = append(cols, TextColumn(f, f))
			}
		}
		pdfRes.Columns = cols
		pdfRes.Fields = nil
		pdfRes.FormSchema = nil
		pdfRes.InfolistSchema = nil
	}

	var pdfBytes []byte
	if p.PDFRenderer != nil {
		pdfBytes, err = p.PDFRenderer(r, &pdfRes, []map[string]any{row}, true)
		if err != nil {
			return web.Fail(err)
		}
	} else if regFont, boldFont, hasFont, fErr := p.resolvePDFFonts(); fErr != nil {
		return web.Fail(fErr)
	} else if hasFont {
		pdfBytes, err = renderRecordPDFWithFont(p.pdfTranslator(r, true), p.Title, p.PrimaryColor, &pdfRes, row, time.Now().UTC(), regFont, boldFont)
		if err != nil {
			return web.Fail(err)
		}
	} else {
		pdfBytes = renderRecordPDF(p.pdfTranslator(r, false), p.Title, p.PrimaryColor, &pdfRes, row, time.Now().UTC())
	}
	filename := fmt.Sprintf("%s-%v.pdf", sanitizeExportSlug(res.Slug), key)
	return servePDFResponse(r, filename, pdfBytes)
}

func (p *Panel) handleMagicLinkAction(r *web.Request) *web.Response {
	res, key, claims, err := p.verifyMagicLinkToken(r, r.PathValue("token"))
	if err != nil {
		return web.JSON(map[string]any{"error": err.Error()}).WithStatus(http.StatusForbidden)
	}
	if res.MagicLink.OnAction == nil {
		return web.Abort(http.StatusForbidden)
	}
	payload, err := readJSONBody(r)
	if err != nil {
		return web.Fail(err)
	}
	action := strings.TrimSpace(fmt.Sprint(payload["action"]))
	if payload["action"] == nil || action == "" {
		return web.JSON(map[string]any{"error": "action is required"}).WithStatus(http.StatusBadRequest)
	}
	allowed := false
	for _, a := range res.MagicLink.AllowActions {
		if a == action {
			allowed = true
			break
		}
	}
	if !allowed {
		return web.JSON(map[string]any{"error": "action not allowed"}).WithStatus(http.StatusForbidden)
	}
	row, err := p.fetchMagicRecord(r, res, key, claims)
	if err != nil {
		return web.Fail(err)
	}
	if row == nil {
		return web.Abort(http.StatusNotFound)
	}
	data, _ := payload["data"].(map[string]any)
	if data == nil {
		data = map[string]any{}
	}
	msg, err := res.MagicLink.OnAction(r, key, action, data)
	if err != nil {
		return modelFailure(p.tr(r), err, true)
	}
	p.recordActivityKey(r, res.Slug, key, "magic_link:"+action, fmt.Sprintf("External partner executed %q on %s #%v via magic link", action, res.SingularLabel, key), nil)
	return web.JSON(map[string]any{"ok": true, "message": msg})
}
