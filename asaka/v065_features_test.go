package asaka

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestContentLocalesUnit(t *testing.T) {
	// Plain text requires no data migration.
	if got := Translation("Plain Title", "ja", "en"); got != "Plain Title" {
		t.Fatalf("plain translation = %q", got)
	}
	raw := `{"en":"Green Tea","ja":"緑茶"}`
	if got := Translation(raw, "ja", "en"); got != "緑茶" {
		t.Fatalf("ja translation = %q", got)
	}
	if got := Translation(raw, "fr", "en"); got != "Green Tea" {
		t.Fatalf("fallback translation = %q", got)
	}

	merged := MergeTranslation(raw, "fr", "en", "Thé vert")
	if got := Translation(merged, "fr", "en"); got != "Thé vert" {
		t.Fatalf("merged fr = %q", got)
	}
	if got := Translation(merged, "ja", "en"); got != "緑茶" {
		t.Fatalf("merged preserved ja = %q", got)
	}

	// Startup validation checks.
	badNoLocales := New("Admin", "/admin").WithoutAuth().Register(&Resource{
		Slug:  "products",
		Table: "products",
		Fields: []Field{
			TextInput("name", "Name").MakeTranslatable(),
		},
	})
	if errs := badNoLocales.definitionErrors(); len(errs) == 0 {
		t.Fatal("expected error when MakeTranslatable is used without WithContentLocales")
	}

	badUnique := New("Admin", "/admin").WithoutAuth().WithContentLocales("en", "ja").Register(&Resource{
		Slug:  "products",
		Table: "products",
		Fields: []Field{
			TextInput("name", "Name").MakeTranslatable().MakeUnique(),
		},
	})
	if errs := badUnique.definitionErrors(); len(errs) == 0 {
		t.Fatal("expected error when MakeTranslatable is combined with MakeUnique")
	}

	// Validation: required checks default locale only; max length checks all locales.
	maxLen := int64(5)
	f := TextInput("name", "Name").MakeRequired().MakeTranslatable().WithMax(maxLen)
	if _, msg := validateTranslatableValue(f, map[string]any{"ja": "お茶"}, []string{"en", "ja"}); msg == "" {
		t.Fatal("expected required error when default locale is missing")
	}
	if _, msg := validateTranslatableValue(f, map[string]any{"en": "Tea", "ja": "長すぎるテキスト"}, []string{"en", "ja"}); msg == "" {
		t.Fatal("expected max length error on non-default locale")
	}
	val, msg := validateTranslatableValue(f, map[string]any{"en": "Tea", "ja": "お茶"}, []string{"en", "ja"})
	if msg != "" {
		t.Fatalf("unexpected validation error: %s", msg)
	}
	if Translation(val, "ja", "en") != "お茶" || Translation(val, "en", "en") != "Tea" {
		t.Fatalf("unexpected encoded value: %v", val)
	}
}

func TestNormalizeTagUnit(t *testing.T) {
	d, c, ok := NormalizeTag("  Vegan   Food ")
	if !ok || d != "Vegan Food" || c != "vegan food" {
		t.Fatalf("NormalizeTag = (%q, %q, %v)", d, c, ok)
	}
	_, c1, _ := NormalizeTag("C++")
	_, c2, _ := NormalizeTag("C#")
	if c1 == c2 {
		t.Fatalf("expected C++ and C# to remain distinct: %q vs %q", c1, c2)
	}
}

func makeSamplePNG(w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 12, G: 180, B: 220, A: 200})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestMediaLibraryVariantsAndSignatureUnit(t *testing.T) {
	// Reject scripts/HTML/SVG regardless of extension.
	for _, bad := range [][]byte{
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		[]byte(`<!DOCTYPE html><html><body>hi</body></html>`),
		[]byte(`<?php echo 1; ?>`),
		[]byte(`#!/bin/sh`),
	} {
		if _, _, err := sniffSafeMediaMime(bad, "photo.png", false); err == nil {
			t.Fatalf("expected rejection for %q", string(bad))
		}
	}

	// Generate 320px thumb and 1280px preview from a 1600x800 PNG (preserving PNG alpha).
	raw := makeSamplePNG(1600, 800)
	mimeType, ext, err := sniffSafeMediaMime(raw, "banner.png", true)
	if err != nil || mimeType != "image/png" || ext != ".png" {
		t.Fatalf("sniffSafeMediaMime = (%q, %q, %v)", mimeType, ext, err)
	}
	w, h, thumb, thumbExt, preview, previewExt := generateImageVariants(raw, mimeType)
	if w != 1600 || h != 800 {
		t.Fatalf("dims = %dx%d", w, h)
	}
	if len(thumb) == 0 || thumbExt != ".png" {
		t.Fatalf("expected PNG thumb, got len=%d ext=%q", len(thumb), thumbExt)
	}
	if len(preview) == 0 || previewExt != ".png" {
		t.Fatalf("expected PNG preview, got len=%d ext=%q", len(preview), previewExt)
	}
	tCfg, _, err := image.DecodeConfig(bytes.NewReader(thumb))
	if err != nil || tCfg.Width != 320 || tCfg.Height != 160 {
		t.Fatalf("thumb dims = %dx%d err=%v", tCfg.Width, tCfg.Height, err)
	}
	pCfg, _, err := image.DecodeConfig(bytes.NewReader(preview))
	if err != nil || pCfg.Width != 1280 || pCfg.Height != 640 {
		t.Fatalf("preview dims = %dx%d err=%v", pCfg.Width, pCfg.Height, err)
	}

	p := New("Admin", "/admin").WithoutAuth()
	tok := p.signMediaUpload(nil, "products", "photos", "admin/products/a.png")
	if !p.verifyMediaUpload(nil, "products", "photos", "admin/products/a.png", tok) {
		t.Fatal("expected valid media token")
	}
	if p.verifyMediaUpload(nil, "orders", "photos", "admin/products/a.png", tok) {
		t.Fatal("expected token bound to products to be rejected for orders")
	}
}
