package asaka

import (
	"testing"
)

func TestPanelWithThemeMeta(t *testing.T) {
	p := New("Admin", "/admin")
	meta := p.panelMeta(nil)
	if _, ok := meta["theme"]; ok {
		t.Fatalf("expected no theme key when WithTheme is not called, got %v", meta["theme"])
	}

	p.WithTheme(ThemeConfig{
		FieldGapPx:      20,
		FieldPaddingXPx: 14,
		FieldPaddingYPx: 10,
		FieldFontSizePx: 15,
		LabelFontSizePx: 13,
		FieldRadiusPx:   12,
	})
	meta = p.panelMeta(nil)
	theme, ok := meta["theme"].(map[string]any)
	if !ok {
		t.Fatalf("expected theme map in panelMeta, got %T", meta["theme"])
	}
	want := map[string]int{
		"field_gap_px":       20,
		"field_padding_x_px": 14,
		"field_padding_y_px": 10,
		"field_font_size_px": 15,
		"label_font_size_px": 13,
		"field_radius_px":    12,
	}
	for k, w := range want {
		if got, _ := theme[k].(int); got != w {
			t.Errorf("theme[%q] = %v, want %d", k, theme[k], w)
		}
	}
}

func TestThemeConfigClampsAndZeroRadius(t *testing.T) {
	p := New("Admin", "/admin").WithTheme(ThemeConfig{
		FieldGapPx:      1,
		FieldPaddingXPx: 99,
		FieldPaddingYPx: 1,
		FieldFontSizePx: 99,
		LabelFontSizePx: 1,
		FieldRadiusNone: true,
	})
	theme, ok := p.panelMeta(nil)["theme"].(map[string]any)
	if !ok {
		t.Fatalf("expected theme map in panelMeta")
	}
	if got := theme["field_gap_px"]; got != 4 {
		t.Errorf("field_gap_px = %v, want 4", got)
	}
	if got := theme["field_padding_x_px"]; got != 24 {
		t.Errorf("field_padding_x_px = %v, want 24", got)
	}
	if got := theme["field_padding_y_px"]; got != 2 {
		t.Errorf("field_padding_y_px = %v, want 2", got)
	}
	if got := theme["field_font_size_px"]; got != 20 {
		t.Errorf("field_font_size_px = %v, want 20", got)
	}
	if got := theme["label_font_size_px"]; got != 10 {
		t.Errorf("label_font_size_px = %v, want 10", got)
	}
	if got := theme["field_radius_px"]; got != 0 {
		t.Errorf("field_radius_px = %v, want 0", got)
	}
}

func TestThemePresets(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  ThemeConfig
	}{
		{"compact", ThemeCompact()},
		{"default", ThemeDefault()},
		{"comfortable", ThemeComfortable()},
	} {
		m := tc.cfg.metaMap()
		if len(m) != 6 {
			t.Errorf("preset %s produced %d keys, want 6: %v", tc.name, len(m), m)
		}
	}
}
