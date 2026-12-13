package asaka

// ThemeConfig configures form-field, table, and grid spacing, padding, typography,
// and border radius tokens emitted to the admin layout as CSS custom properties.
// Zero values fall back to the panel defaults (use FieldRadiusNone / TableRadiusNone
// for 0px radius). Omitted table and grid fields inherit the corresponding form field tokens.
type ThemeConfig struct {
	FieldGapPx      int  `json:"field_gap_px,omitempty"`
	FieldPaddingXPx int  `json:"field_padding_x_px,omitempty"`
	FieldPaddingYPx int  `json:"field_padding_y_px,omitempty"`
	FieldFontSizePx int  `json:"field_font_size_px,omitempty"`
	LabelFontSizePx int  `json:"label_font_size_px,omitempty"`
	FieldRadiusPx   int  `json:"field_radius_px,omitempty"`
	FieldRadiusNone bool `json:"field_radius_none,omitempty"`

	TableCellPaddingXPx   int  `json:"table_cell_padding_x_px,omitempty"`
	TableCellPaddingYPx   int  `json:"table_cell_padding_y_px,omitempty"`
	TableFontSizePx       int  `json:"table_font_size_px,omitempty"`
	TableHeaderFontSizePx int  `json:"table_header_font_size_px,omitempty"`
	TableRadiusPx         int  `json:"table_radius_px,omitempty"`
	TableRadiusNone       bool `json:"table_radius_none,omitempty"`

	GridGapXPx int `json:"grid_gap_x_px,omitempty"`
	GridGapYPx int `json:"grid_gap_y_px,omitempty"`
}

// ThemeCompact returns a denser form-field theme preset.
func ThemeCompact() ThemeConfig {
	return ThemeConfig{
		FieldGapPx:      10,
		FieldPaddingXPx: 10,
		FieldPaddingYPx: 5,
		FieldFontSizePx: 13,
		LabelFontSizePx: 11,
		FieldRadiusPx:   6,
	}
}

// ThemeDefault returns the standard Asaka form-field theme preset.
func ThemeDefault() ThemeConfig {
	return ThemeConfig{
		FieldGapPx:      16,
		FieldPaddingXPx: 12,
		FieldPaddingYPx: 8,
		FieldFontSizePx: 14,
		LabelFontSizePx: 12,
		FieldRadiusPx:   8,
	}
}

// ThemeComfortable returns a roomier form-field theme preset.
func ThemeComfortable() ThemeConfig {
	return ThemeConfig{
		FieldGapPx:      22,
		FieldPaddingXPx: 16,
		FieldPaddingYPx: 11,
		FieldFontSizePx: 15,
		LabelFontSizePx: 13,
		FieldRadiusPx:   12,
	}
}

func clampThemeInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func (c ThemeConfig) metaMap() map[string]any {
	out := map[string]any{}
	if c.FieldGapPx > 0 {
		out["field_gap_px"] = clampThemeInt(c.FieldGapPx, 4, 48)
	}
	if c.FieldPaddingXPx > 0 {
		out["field_padding_x_px"] = clampThemeInt(c.FieldPaddingXPx, 4, 24)
	}
	if c.FieldPaddingYPx > 0 {
		out["field_padding_y_px"] = clampThemeInt(c.FieldPaddingYPx, 2, 18)
	}
	if c.FieldFontSizePx > 0 {
		out["field_font_size_px"] = clampThemeInt(c.FieldFontSizePx, 11, 20)
	}
	if c.LabelFontSizePx > 0 {
		out["label_font_size_px"] = clampThemeInt(c.LabelFontSizePx, 10, 16)
	}
	if c.FieldRadiusNone {
		out["field_radius_px"] = 0
	} else if c.FieldRadiusPx > 0 {
		out["field_radius_px"] = clampThemeInt(c.FieldRadiusPx, 0, 20)
	}
	if c.TableCellPaddingXPx > 0 {
		out["table_cell_padding_x_px"] = clampThemeInt(c.TableCellPaddingXPx, 4, 24)
	}
	if c.TableCellPaddingYPx > 0 {
		out["table_cell_padding_y_px"] = clampThemeInt(c.TableCellPaddingYPx, 2, 18)
	}
	if c.TableFontSizePx > 0 {
		out["table_font_size_px"] = clampThemeInt(c.TableFontSizePx, 11, 20)
	}
	if c.TableHeaderFontSizePx > 0 {
		out["table_header_font_size_px"] = clampThemeInt(c.TableHeaderFontSizePx, 10, 16)
	}
	if c.TableRadiusNone {
		out["table_radius_px"] = 0
	} else if c.TableRadiusPx > 0 {
		out["table_radius_px"] = clampThemeInt(c.TableRadiusPx, 0, 20)
	}
	if c.GridGapXPx > 0 {
		out["grid_gap_x_px"] = clampThemeInt(c.GridGapXPx, 4, 48)
	}
	if c.GridGapYPx > 0 {
		out["grid_gap_y_px"] = clampThemeInt(c.GridGapYPx, 4, 48)
	}
	return out
}
