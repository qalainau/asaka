package asaka

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/signintech/gopdf"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

const (
	pdfMaxRows = 1000

	pdfLandscapeW = 841.89
	pdfLandscapeH = 595.28
	pdfPortraitW  = 595.28
	pdfPortraitH  = 841.89
)

type pdfRGB struct {
	r, g, b float64
}

func (c pdfRGB) uint8s() (uint8, uint8, uint8) {
	return uint8(math.Round(c.r * 255)), uint8(math.Round(c.g * 255)), uint8(math.Round(c.b * 255))
}

var (
	pdfColorDarkSlate  = pdfRGB{0.059, 0.090, 0.165} // #0f172a
	pdfColorSlate      = pdfRGB{0.118, 0.161, 0.231} // #1e293b
	pdfColorMedSlate   = pdfRGB{0.200, 0.255, 0.333} // #334155
	pdfColorMutedSlate = pdfRGB{0.392, 0.455, 0.545} // #64748b
	pdfColorLightSlate = pdfRGB{0.796, 0.835, 0.882} // #cbd5e1
	pdfColorSoftSlate  = pdfRGB{0.580, 0.639, 0.722} // #94a3b8
	pdfColorDivider    = pdfRGB{0.886, 0.910, 0.941} // #e2e8f0
	pdfColorZebra      = pdfRGB{0.973, 0.980, 0.988} // #f8fafc
	pdfColorWhite      = pdfRGB{1.000, 1.000, 1.000} // #ffffff
	pdfColorEmerald    = pdfRGB{0.063, 0.725, 0.506} // #10b981
)

func pdfAccentColor(primary string) pdfRGB {
	switch strings.ToLower(strings.TrimSpace(primary)) {
	case "indigo":
		return pdfRGB{0.388, 0.400, 0.945} // #6366f1
	case "emerald":
		return pdfColorEmerald
	case "amber":
		return pdfRGB{0.961, 0.620, 0.043} // #f59e0b
	case "rose":
		return pdfRGB{0.957, 0.247, 0.369} // #f43f5e
	case "violet":
		return pdfRGB{0.545, 0.361, 0.965} // #8b5cf6
	case "slate":
		return pdfColorMedSlate
	default: // cyan
		return pdfRGB{0.024, 0.714, 0.831} // #06b6d4
	}
}

// pdfDoc builds a zero-dependency PDF 1.4 document using standard Type1 Helvetica fonts.
type pdfDoc struct {
	width  float64
	height float64
	pages  []*pdfPage
}

type pdfPage struct {
	width  float64
	height float64
	buf    bytes.Buffer
}

func newPDFDoc(width, height float64) *pdfDoc {
	return &pdfDoc{
		width:  width,
		height: height,
	}
}

func (d *pdfDoc) addPage() *pdfPage {
	pg := &pdfPage{
		width:  d.width,
		height: d.height,
	}
	d.pages = append(d.pages, pg)
	return pg
}

func (pg *pdfPage) fillRect(x, topY, w, h float64, c pdfRGB) {
	pdfY := pg.height - topY - h
	fmt.Fprintf(&pg.buf, "%.3f %.3f %.3f rg %.2f %.2f %.2f %.2f re f\n", c.r, c.g, c.b, x, pdfY, w, h)
}

func (pg *pdfPage) strokeRect(x, topY, w, h, lineWidth float64, c pdfRGB) {
	pdfY := pg.height - topY - h
	fmt.Fprintf(&pg.buf, "%.2f w %.3f %.3f %.3f RG %.2f %.2f %.2f %.2f re S\n", lineWidth, c.r, c.g, c.b, x, pdfY, w, h)
}

func (pg *pdfPage) strokeLine(x1, topY1, x2, topY2, lineWidth float64, c pdfRGB) {
	y1 := pg.height - topY1
	y2 := pg.height - topY2
	fmt.Fprintf(&pg.buf, "%.2f w %.3f %.3f %.3f RG %.2f %.2f m %.2f %.2f l S\n", lineWidth, c.r, c.g, c.b, x1, y1, x2, y2)
}

func (pg *pdfPage) drawText(text string, x, baselineTopY, fontSize float64, bold bool, c pdfRGB) {
	font := "/F1"
	if bold {
		font = "/F2"
	}
	pdfY := pg.height - baselineTopY
	escaped := pdfEscapeString(text)
	fmt.Fprintf(&pg.buf, "BT %s %.2f Tf %.3f %.3f %.3f rg %.2f %.2f Td (%s) Tj ET\n",
		font, fontSize, c.r, c.g, c.b, x, pdfY, escaped)
}

func (pg *pdfPage) drawTextRight(text string, rightX, baselineTopY, fontSize float64, bold bool, c pdfRGB) {
	w := pdfMeasureText(text, fontSize, bold)
	pg.drawText(text, rightX-w, baselineTopY, fontSize, bold, c)
}

func (pg *pdfPage) drawTextCenter(text string, centerX, baselineTopY, fontSize float64, bold bool, c pdfRGB) {
	w := pdfMeasureText(text, fontSize, bold)
	pg.drawText(text, centerX-w/2, baselineTopY, fontSize, bold, c)
}

// bytes serializes the document into a valid PDF 1.4 byte slice with xref table and trailer.
func (d *pdfDoc) bytes() []byte {
	if len(d.pages) == 0 {
		d.addPage()
	}

	var out bytes.Buffer
	// Header with recommended binary comment marker for PDF 1.4
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")

	totalObjs := 4 + len(d.pages)*2
	offsets := make([]int, totalObjs+1)

	writeObj := func(id int, body string) {
		offsets[id] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", id, body)
	}

	// Object 1: Catalog
	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")

	// Object 2: Pages
	var kids strings.Builder
	for i := range d.pages {
		pageObjID := 5 + i*2 + 1
		if i > 0 {
			kids.WriteByte(' ')
		}
		fmt.Fprintf(&kids, "%d 0 R", pageObjID)
	}
	writeObj(2, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), len(d.pages)))

	// Object 3: Helvetica (Regular) with WinAnsiEncoding
	writeObj(3, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")

	// Object 4: Helvetica-Bold with WinAnsiEncoding
	writeObj(4, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")

	// Page content streams & Page objects
	for i, pg := range d.pages {
		contentObjID := 5 + i*2
		pageObjID := contentObjID + 1
		streamBytes := pg.buf.Bytes()

		offsets[contentObjID] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n<< /Length %d >>\nstream\n", contentObjID, len(streamBytes))
		out.Write(streamBytes)
		out.WriteString("endstream\nendobj\n")

		writeObj(pageObjID, fmt.Sprintf(
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>",
			pg.width, pg.height, contentObjID,
		))
	}

	// Cross-reference table
	xrefOffset := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n", totalObjs+1)
	out.WriteString("0000000000 65535 f \n")
	for id := 1; id <= totalObjs; id++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[id])
	}

	// Trailer
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", totalObjs+1, xrefOffset)

	return out.Bytes()
}

// pdfEscapeString escapes a string for a PDF literal string (...) using WinAnsiEncoding.
// Special PDF delimiters and control characters are escaped or sanitized, and non-WinAnsi
// Unicode characters fall back safely to '?' so PDF readers never break.
func pdfEscapeString(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '(':
			b.WriteString(`\(`)
		case ')':
			b.WriteString(`\)`)
		case '\r', '\n', '\t':
			b.WriteByte(' ')
		case '\u2022': // bullet •
			b.WriteString(`\225`)
		case '\u2013': // en-dash –
			b.WriteString(`\226`)
		case '\u2014': // em-dash —
			b.WriteString(`\227`)
		case '\u20AC': // euro €
			b.WriteString(`\200`)
		case '\u2018', '\u2019': // curly single quotes
			b.WriteByte('\'')
		case '\u201C', '\u201D': // curly double quotes
			b.WriteByte('"')
		case '\u2026': // horizontal ellipsis
			b.WriteString("...")
		default:
			if r < 0x20 || r == 0x7F {
				continue
			}
			if r <= 0x7E {
				b.WriteByte(byte(r))
			} else if r >= 0xA0 && r <= 0xFF {
				fmt.Fprintf(&b, `\%03o`, r)
			} else {
				b.WriteByte('?')
			}
		}
	}
	return b.String()
}

// pdfSanitizeDisplay normalizes a string to the printable WinAnsi character set used by
// Helvetica so width measurement, truncation, and wrapping match the rendered glyphs.
func pdfSanitizeDisplay(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '\r', '\n', '\t':
			b.WriteByte(' ')
		case '\u2018', '\u2019':
			b.WriteByte('\'')
		case '\u201C', '\u201D':
			b.WriteByte('"')
		case '\u2026':
			b.WriteString("...")
		case '\u2022', '\u2013', '\u2014', '\u20AC':
			b.WriteRune(r)
		default:
			if r < 0x20 || r == 0x7F {
				continue
			}
			if r <= 0xFF {
				b.WriteRune(r)
			} else {
				b.WriteByte('?')
			}
		}
	}
	return b.String()
}

// pdfMeasureText estimates rendered text width in points for Helvetica / Helvetica-Bold.
func pdfMeasureText(s string, fontSize float64, bold bool) float64 {
	var units float64
	for _, r := range s {
		switch {
		case r == ' ' || r == '.' || r == ',' || r == ':' || r == ';' || r == '!' || r == '|' || r == '\'' || r == 'i' || r == 'l' || r == 'I' || r == 'j':
			units += 0.28
		case r == 'f' || r == 't' || r == 'r' || r == '-' || r == '/' || r == '(' || r == ')' || r == '[' || r == ']':
			units += 0.34
		case r == 'm' || r == 'w' || r == 'M' || r == 'W' || r == '@' || r == '%' || r == '\u2014':
			units += 0.84
		case r >= 'A' && r <= 'Z':
			units += 0.68
		case r >= '0' && r <= '9':
			units += 0.56
		default:
			units += 0.54
		}
	}
	if bold {
		units *= 1.06
	}
	return units * fontSize
}

func pdfTruncateText(s string, maxWidth, fontSize float64, bold bool) string {
	clean := strings.TrimSpace(pdfSanitizeDisplay(s))
	if maxWidth <= 0 || clean == "" {
		return ""
	}
	if pdfMeasureText(clean, fontSize, bold) <= maxWidth {
		return clean
	}
	ellipsis := "..."
	ellipsisW := pdfMeasureText(ellipsis, fontSize, bold)
	if ellipsisW >= maxWidth {
		return ""
	}
	runes := []rune(clean)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if pdfMeasureText(string(runes[:mid]), fontSize, bold)+ellipsisW <= maxWidth {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		return ellipsis
	}
	return strings.TrimRight(string(runes[:lo]), " ") + ellipsis
}

// pdfWrapText splits text into lines that fit within maxWidth points, preserving explicit newlines.
func pdfWrapText(s string, maxWidth, fontSize float64, bold bool) []string {
	if maxWidth <= 0 {
		return []string{""}
	}
	normalized := strings.ReplaceAll(s, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	paragraphs := strings.Split(normalized, "\n")

	var lines []string
	for _, para := range paragraphs {
		cleanPara := strings.TrimSpace(pdfSanitizeDisplay(para))
		if cleanPara == "" {
			lines = append(lines, "")
			continue
		}
		words := strings.Fields(cleanPara)
		current := ""
		for _, word := range words {
			candidate := word
			if current != "" {
				candidate = current + " " + word
			}
			if pdfMeasureText(candidate, fontSize, bold) <= maxWidth {
				current = candidate
				continue
			}
			if current != "" {
				lines = append(lines, current)
				current = ""
			}
			// Break an overlong single token across lines
			if pdfMeasureText(word, fontSize, bold) <= maxWidth {
				current = word
			} else {
				runes := []rune(word)
				start := 0
				for start < len(runes) {
					end := start + 1
					for end < len(runes) && pdfMeasureText(string(runes[start:end+1]), fontSize, bold) <= maxWidth {
						end++
					}
					chunk := string(runes[start:end])
					if end < len(runes) {
						lines = append(lines, chunk)
					} else {
						current = chunk
					}
					start = end
				}
			}
		}
		if current != "" {
			lines = append(lines, current)
		}
	}
	if len(lines) == 0 {
		return []string{"-"}
	}
	return lines
}

type pdfTableColumn struct {
	key        string
	label      string
	colType    string
	alignRight bool
	col        *Column
	// t writes the cell values in the language of the report.
	t translator
}

// pdfVisibleColumns are the columns of the table report; t writes the labels and values.
func pdfVisibleColumns(res *Resource, t translator) []pdfTableColumn {
	cols := make([]pdfTableColumn, 0, len(res.Columns)+1)
	cols = append(cols, pdfTableColumn{
		key:        "id",
		label:      "ID",
		t:          t,
		colType:    "id",
		alignRight: true,
	})

	visibleCount := 0
	for _, c := range res.Columns {
		if !c.ToggledHiddenByDefault {
			visibleCount++
		}
	}

	for i := range res.Columns {
		c := &res.Columns[i]
		if visibleCount > 0 && c.ToggledHiddenByDefault {
			continue
		}
		alignRight := strings.EqualFold(c.Align, "right") || c.Type == "money"
		cols = append(cols, pdfTableColumn{
			key:        c.Name,
			label:      t.L(c.Label),
			t:          t,
			colType:    c.Type,
			alignRight: alignRight,
			col:        c,
		})
	}
	return cols
}

// pdfMoney writes n in the currency of a money column: the symbol and the
// digits grouped by commas. No currency is USD, as it always was.
func pdfMoney(currency string, n int64) string {
	switch strings.ToUpper(currency) {
	case "", "USD":
		return "$" + formatCommas(n)
	case "JPY":
		return "\u00a5" + formatCommas(n)
	case "EUR":
		return "\u20ac" + formatCommas(n)
	case "GBP":
		return "\u00a3" + formatCommas(n)
	}
	return strings.ToUpper(currency) + " " + formatCommas(n)
}

// pdfTranslator is the translator of a report. The built-in PDF fonts hold no
// Japanese or Arabic, so without a font of the app (WithPDFFont) such a report
// keeps its fixed texts in English instead of printing question marks. The PDF
// writer does no shaping and no bidi, so a right-to-left language keeps them in
// English even with a font: its letters would come out unjoined and reversed.
func (p *Panel) pdfTranslator(r *web.Request, hasFont bool) translator {
	t := p.tr(r)
	if pdfRTLLocale(t.loc) || (!hasFont && !pdfLatinLocale(t.loc)) {
		return translator{p: p, loc: "en"}
	}
	return t
}

func pdfRTLLocale(loc string) bool {
	switch strings.SplitN(strings.ToLower(strings.TrimSpace(loc)), "-", 2)[0] {
	case "ar", "he", "fa", "ur":
		return true
	}
	return false
}

func pdfLatinLocale(loc string) bool {
	switch strings.SplitN(strings.ToLower(strings.TrimSpace(loc)), "-", 2)[0] {
	case "ja", "zh", "ko", "ar", "he", "fa", "ur", "th", "hi", "ru", "uk", "el", "bg", "sr":
		return false
	}
	return true
}

func formatPDFCellValue(col *Column, raw any) string {
	return formatPDFCellValueIn(translator{}, col, raw)
}

// formatPDFCellValueIn is formatPDFCellValue in the language of t: its Yes and
// No, its date layout and the symbol of the currency of a money column.
func formatPDFCellValueIn(t translator, col *Column, raw any) string {
	if raw == nil {
		return "-"
	}
	if col != nil {
		switch col.Type {
		case "money":
			if n, ok := parseNumericValue(raw); ok {
				s := pdfMoney(col.Currency, n)
				if col.Prefix != "" || col.Suffix != "" {
					s = col.Prefix + formatCommas(n) + col.Suffix
				}
				return s
			}
		case "badge", "select":
			key := strings.TrimSpace(fmt.Sprint(raw))
			if key == "" {
				return "-"
			}
			if lbl, ok := col.Labels[key]; ok && lbl != "" {
				return lbl
			}
			for _, o := range col.Options {
				if o.Value == key && o.Label != "" {
					return o.Label
				}
			}
			return key
		case "boolean", "toggle", "checkbox":
			if b, ok := parseBoolValue(raw); ok {
				if b {
					return t.T("pdfYes")
				}
				return t.T("pdfNo")
			}
		}
	}

	var str string
	switch v := raw.(type) {
	case time.Time:
		if v.Hour() == 0 && v.Minute() == 0 && v.Second() == 0 {
			str = v.Format(t.T("pdfDateLayout"))
		} else {
			str = v.Format(t.T("pdfDateTimeLayout"))
		}
	case []any, map[string]any:
		if encoded, err := json.Marshal(v); err == nil {
			str = string(encoded)
		} else {
			str = fmt.Sprint(v)
		}
	default:
		str = strings.TrimSpace(fmt.Sprint(v))
	}

	if str == "" {
		return "-"
	}
	if col != nil {
		if col.Prefix != "" {
			str = col.Prefix + str
		}
		if col.Suffix != "" {
			str = str + col.Suffix
		}
	}
	return str
}

func extractPDFColumnValue(tc pdfTableColumn, row map[string]any) string {
	if tc.key == "id" {
		if v, ok := row["id"]; ok && v != nil {
			return fmt.Sprint(v)
		}
		return "-"
	}
	var raw any
	if tc.col != nil && tc.col.RelationTable != "" {
		if lbl, ok := row[tc.key+"__label"]; ok && lbl != nil && strings.TrimSpace(fmt.Sprint(lbl)) != "" {
			raw = lbl
		} else {
			raw = row[tc.key]
		}
	} else {
		raw = row[tc.key]
	}
	return formatPDFCellValueIn(tc.t, tc.col, raw)
}

func computePDFColumnWidths(cols []pdfTableColumn, records []map[string]any, totalWidth float64) []float64 {
	n := len(cols)
	if n == 0 {
		return nil
	}
	weights := make([]float64, n)
	sampleLimit := len(records)
	if sampleLimit > 50 {
		sampleLimit = 50
	}

	for i, tc := range cols {
		if tc.colType == "id" {
			weights[i] = 44
			continue
		}
		maxW := pdfMeasureText(tc.label, 8.5, true) + 16
		for r := 0; r < sampleLimit; r++ {
			val := extractPDFColumnValue(tc, records[r])
			w := pdfMeasureText(pdfSanitizeDisplay(val), 8.5, false) + 16
			if w > maxW {
				maxW = w
			}
		}
		if maxW < 52 {
			maxW = 52
		}
		if maxW > 220 {
			maxW = 220
		}
		weights[i] = maxW
	}

	var sum float64
	for _, w := range weights {
		sum += w
	}
	if sum <= 0 {
		each := totalWidth / float64(n)
		for i := range weights {
			weights[i] = each
		}
		return weights
	}

	widths := make([]float64, n)
	scale := totalWidth / sum
	var allocated float64
	for i := 0; i < n; i++ {
		if i == n-1 {
			widths[i] = math.Max(20, totalWidth-allocated)
		} else {
			widths[i] = weights[i] * scale
			allocated += widths[i]
		}
	}
	return widths
}

// RenderTablePDF renders a multi-page A4 Landscape table report PDF with crisp typography,
// alternating zebra rows, auto-sized columns, and page footers.
func RenderTablePDF(panelTitle, primaryColor string, res *Resource, records []map[string]any, truncated bool, generatedAt time.Time) []byte {
	return renderTablePDF(translator{}, panelTitle, primaryColor, res, records, truncated, generatedAt)
}

func renderTablePDF(t translator, panelTitle, primaryColor string, res *Resource, records []map[string]any, truncated bool, generatedAt time.Time) []byte {
	if strings.TrimSpace(panelTitle) == "" {
		panelTitle = "Asaka"
	}
	if generatedAt.IsZero() {
		generatedAt = time.Now().UTC()
	}
	label := res.Label
	if label == "" {
		label = res.Slug
	}
	label = t.L(label)

	doc := newPDFDoc(pdfLandscapeW, pdfLandscapeH)
	accent := pdfAccentColor(primaryColor)

	const (
		marginL     = 32.0
		marginR     = 32.0
		marginTop   = 26.0
		marginBot   = 34.0
		headerBlock = 42.0
		thHeight    = 22.0
		rowHeight   = 19.5
		cellPadX    = 6.0
	)
	contentW := pdfLandscapeW - marginL - marginR
	maxBodyY := pdfLandscapeH - marginBot - 18.0

	cols := pdfVisibleColumns(res, t)
	colWidths := computePDFColumnWidths(cols, records, contentW)

	timestampStr := t.T("pdfGenerated", "time", generatedAt.UTC().Format(t.T("pdfTimeLayout")))
	countStr := t.T("pdfRecords", "count", formatCommas(int64(len(records))))
	if len(records) == 1 {
		countStr = t.T("pdfOneRecord")
	}
	if truncated {
		countStr = t.T("pdfTruncated", "count", formatCommas(int64(len(records))))
	}
	titleStr := fmt.Sprintf("%s \u2014 %s", panelTitle, label)

	startPage := func() (*pdfPage, float64) {
		pg := doc.addPage()

		// Top accent strip
		pg.fillRect(marginL, marginTop, contentW, 3.5, accent)

		// Title & metadata header
		pg.drawText(pdfTruncateText(titleStr, contentW*0.62, 14, true), marginL, marginTop+22, 14, true, pdfColorDarkSlate)
		pg.drawTextRight(timestampStr, marginL+contentW, marginTop+17, 8.5, false, pdfColorMutedSlate)
		pg.drawTextRight(countStr, marginL+contentW, marginTop+29, 8.5, true, pdfColorMedSlate)

		// Table header row
		tableTop := marginTop + headerBlock
		pg.fillRect(marginL, tableTop, contentW, thHeight, pdfColorDarkSlate)
		x := marginL
		for i, tc := range cols {
			w := colWidths[i]
			hdrText := pdfTruncateText(tc.label, w-cellPadX*2, 8.5, true)
			baseline := tableTop + 14.0
			if tc.alignRight {
				pg.drawTextRight(hdrText, x+w-cellPadX, baseline, 8.5, true, pdfColorWhite)
			} else {
				pg.drawText(hdrText, x+cellPadX, baseline, 8.5, true, pdfColorWhite)
			}
			x += w
		}

		return pg, tableTop + thHeight
	}

	pg, y := startPage()

	if len(records) == 0 {
		pg.fillRect(marginL, y, contentW, 28, pdfColorZebra)
		pg.strokeLine(marginL, y+28, marginL+contentW, y+28, 0.5, pdfColorDivider)
		pg.drawTextCenter(t.T("pdfNoRecords"), marginL+contentW/2, y+17, 9.5, false, pdfColorMutedSlate)
	} else {
		for rowIdx, row := range records {
			if y+rowHeight > maxBodyY {
				pg, y = startPage()
			}

			if rowIdx%2 == 1 {
				pg.fillRect(marginL, y, contentW, rowHeight, pdfColorZebra)
			} else {
				pg.fillRect(marginL, y, contentW, rowHeight, pdfColorWhite)
			}
			pg.strokeLine(marginL, y+rowHeight, marginL+contentW, y+rowHeight, 0.5, pdfColorDivider)

			x := marginL
			baseline := y + 13.0
			for i, tc := range cols {
				w := colWidths[i]
				val := extractPDFColumnValue(tc, row)
				cellText := pdfTruncateText(val, w-cellPadX*2, 8.5, false)
				if tc.alignRight {
					pg.drawTextRight(cellText, x+w-cellPadX, baseline, 8.5, false, pdfColorSlate)
				} else {
					pg.drawText(cellText, x+cellPadX, baseline, 8.5, false, pdfColorSlate)
				}
				x += w
			}
			y += rowHeight
		}
	}

	// Stamp footer on every page now that total page count N is known
	totalPages := len(doc.pages)
	footerLineY := pdfLandscapeH - marginBot - 4
	footerTextY := pdfLandscapeH - marginBot + 10
	for i, page := range doc.pages {
		page.strokeLine(marginL, footerLineY, marginL+contentW, footerLineY, 0.5, pdfColorLightSlate)
		footer := t.T("pdfFooter", "page", i+1, "pages", totalPages)
		page.drawText(footer, marginL, footerTextY, 8.0, false, pdfColorMutedSlate)
	}

	return doc.bytes()
}

type pdfDetailEntry struct {
	label string
	value string
}

func collectPDFRecordEntries(t translator, res *Resource, record map[string]any) []pdfDetailEntry {
	entries := make([]pdfDetailEntry, 0, len(res.Columns)+4)
	seen := map[string]bool{"id": true}

	if idVal, ok := record["id"]; ok && idVal != nil {
		entries = append(entries, pdfDetailEntry{
			label: "ID",
			value: fmt.Sprint(idVal),
		})
	}

	for i := range res.Columns {
		c := &res.Columns[i]
		seen[c.Name] = true
		var raw any
		if c.RelationTable != "" {
			if lbl, ok := record[c.Name+"__label"]; ok && lbl != nil && strings.TrimSpace(fmt.Sprint(lbl)) != "" {
				raw = lbl
			} else {
				raw = record[c.Name]
			}
		} else {
			raw = record[c.Name]
		}
		entries = append(entries, pdfDetailEntry{
			label: t.L(c.Label),
			value: formatPDFCellValueIn(t, c, raw),
		})
	}

	// Include extra non-sensitive fields (e.g. notes, descriptions) present in the record
	for _, f := range res.EffectiveFields() {
		if seen[f.Name] || f.Type == "password" {
			continue
		}
		raw, exists := record[f.Name]
		if !exists {
			continue
		}
		seen[f.Name] = true
		entries = append(entries, pdfDetailEntry{
			label: t.L(f.Label),
			value: formatPDFCellValueIn(t, nil, raw),
		})
	}

	return entries
}

func pdfRecordTitleSubtitle(res *Resource, record map[string]any) string {
	for i := range res.Columns {
		c := res.Columns[i]
		if c.Type == "text" || c.Type == "text_input" {
			if v, ok := record[c.Name]; ok && v != nil {
				s := strings.TrimSpace(fmt.Sprint(v))
				if s != "" {
					return s
				}
			}
		}
	}
	return ""
}

// RenderRecordPDF renders a clean A4 Portrait document/invoice-style detail sheet PDF
// for a single record, with automatic word-wrapping and pagination.
func RenderRecordPDF(panelTitle, primaryColor string, res *Resource, record map[string]any, generatedAt time.Time) []byte {
	return renderRecordPDF(translator{}, panelTitle, primaryColor, res, record, generatedAt)
}

func renderRecordPDF(t translator, panelTitle, primaryColor string, res *Resource, record map[string]any, generatedAt time.Time) []byte {
	if strings.TrimSpace(panelTitle) == "" {
		panelTitle = "Asaka"
	}
	if generatedAt.IsZero() {
		generatedAt = time.Now().UTC()
	}

	singular := res.SingularLabel
	if singular == "" {
		singular = res.Label
	}
	if singular == "" {
		singular = res.Slug
	}
	singular = t.L(singular)

	idStr := fmt.Sprint(record["id"])
	if idStr == "" || idStr == "<nil>" {
		idStr = "0"
	}

	doc := newPDFDoc(pdfPortraitW, pdfPortraitH)
	accent := pdfAccentColor(primaryColor)
	if strings.TrimSpace(primaryColor) == "" {
		accent = pdfColorEmerald
	}

	const (
		marginL     = 40.0
		marginR     = 40.0
		marginTop   = 34.0
		marginBot   = 38.0
		bannerH     = 64.0
		labelColW   = 155.0
		cellPadX    = 10.0
		cellPadY    = 8.0
		lineHeight  = 13.5
		valueFontSz = 9.5
		labelFontSz = 9.0
	)
	contentW := pdfPortraitW - marginL - marginR
	valueColW := contentW - labelColW
	maxBodyY := pdfPortraitH - marginBot - 22.0

	heading := fmt.Sprintf("%s #%s", singular, idStr)
	if sub := pdfRecordTitleSubtitle(res, record); sub != "" {
		heading = fmt.Sprintf("%s #%s \u2014 %s", singular, idStr, sub)
	}
	timestampStr := generatedAt.UTC().Format(t.T("pdfTimeLayout"))

	startFirstPage := func() (*pdfPage, float64) {
		pg := doc.addPage()

		// Slate banner with accent top bar
		pg.fillRect(marginL, marginTop, contentW, bannerH, pdfColorDarkSlate)
		pg.fillRect(marginL, marginTop, contentW, 4.0, accent)

		pg.drawText(strings.ToUpper(pdfTruncateText(panelTitle, contentW*0.65, 8.5, true)), marginL+16, marginTop+22, 8.5, true, pdfColorSoftSlate)
		pg.drawText(pdfTruncateText(heading, contentW-130, 15, true), marginL+16, marginTop+44, 15, true, pdfColorWhite)
		pg.drawTextRight(t.T("pdfGeneratedLabel"), marginL+contentW-16, marginTop+26, 8.0, false, pdfColorSoftSlate)
		pg.drawTextRight(timestampStr, marginL+contentW-16, marginTop+40, 8.5, true, pdfColorLightSlate)

		y := marginTop + bannerH + 18.0
		// Table top rule
		pg.strokeLine(marginL, y, marginL+contentW, y, 0.8, pdfColorLightSlate)
		return pg, y
	}

	startContinuationPage := func() (*pdfPage, float64) {
		pg := doc.addPage()
		pg.fillRect(marginL, marginTop, contentW, 3.0, accent)
		pg.drawText(pdfTruncateText(t.T("pdfContinued", "title", panelTitle, "heading", heading), contentW-110, 10.5, true), marginL, marginTop+18, 10.5, true, pdfColorDarkSlate)
		pg.drawTextRight(timestampStr, marginL+contentW, marginTop+18, 8.0, false, pdfColorMutedSlate)
		y := marginTop + 30.0
		pg.strokeLine(marginL, y, marginL+contentW, y, 0.8, pdfColorLightSlate)
		return pg, y
	}

	pg, y := startFirstPage()
	entries := collectPDFRecordEntries(t, res, record)

	for idx, entry := range entries {
		wrapped := pdfWrapText(entry.value, valueColW-cellPadX*2, valueFontSz, false)
		lineOffset := 0

		for lineOffset < len(wrapped) {
			availableH := maxBodyY - y
			maxLinesHere := int((availableH - cellPadY*2) / lineHeight)
			if maxLinesHere < 1 {
				pg, y = startContinuationPage()
				availableH = maxBodyY - y
				maxLinesHere = int((availableH - cellPadY*2) / lineHeight)
				if maxLinesHere < 1 {
					maxLinesHere = 1
				}
			}

			remaining := len(wrapped) - lineOffset
			// If the entire entry fits on a fresh page and won't fit on the current page, move it cleanly
			if lineOffset == 0 && remaining > maxLinesHere && float64(remaining)*lineHeight+cellPadY*2 <= (maxBodyY-(marginTop+30.0)) {
				pg, y = startContinuationPage()
				availableH = maxBodyY - y
				maxLinesHere = int((availableH - cellPadY*2) / lineHeight)
			}

			take := remaining
			if take > maxLinesHere {
				take = maxLinesHere
			}
			chunk := wrapped[lineOffset : lineOffset+take]
			rowH := float64(len(chunk))*lineHeight + cellPadY*2

			// Subtle label column background + alternating value tint
			pg.fillRect(marginL, y, labelColW, rowH, pdfColorZebra)
			if idx%2 == 1 {
				pg.fillRect(marginL+labelColW, y, valueColW, rowH, pdfRGB{0.992, 0.994, 0.998})
			} else {
				pg.fillRect(marginL+labelColW, y, valueColW, rowH, pdfColorWhite)
			}

			// Vertical separator between label & value columns
			pg.strokeLine(marginL+labelColW, y, marginL+labelColW, y+rowH, 0.5, pdfColorDivider)
			// Outer left/right & bottom borders
			pg.strokeLine(marginL, y, marginL, y+rowH, 0.5, pdfColorDivider)
			pg.strokeLine(marginL+contentW, y, marginL+contentW, y+rowH, 0.5, pdfColorDivider)
			pg.strokeLine(marginL, y+rowH, marginL+contentW, y+rowH, 0.5, pdfColorDivider)

			// Label (only on first chunk of entry)
			if lineOffset == 0 {
				lbl := pdfTruncateText(entry.label, labelColW-cellPadX*2, labelFontSz, true)
				pg.drawText(lbl, marginL+cellPadX, y+cellPadY+9.5, labelFontSz, true, pdfColorMedSlate)
			}

			// Wrapped value lines
			for li, line := range chunk {
				baseline := y + cellPadY + 9.5 + float64(li)*lineHeight
				pg.drawText(line, marginL+labelColW+cellPadX, baseline, valueFontSz, false, pdfColorDarkSlate)
			}

			y += rowH
			lineOffset += take
		}
	}

	// Footer on every page
	totalPages := len(doc.pages)
	footerLineY := pdfPortraitH - marginBot - 4
	footerTextY := pdfPortraitH - marginBot + 10
	for i, page := range doc.pages {
		page.strokeLine(marginL, footerLineY, marginL+contentW, footerLineY, 0.5, pdfColorLightSlate)
		footer := t.T("pdfFooter", "page", i+1, "pages", totalPages)
		page.drawText(footer, marginL, footerTextY, 8.0, false, pdfColorMutedSlate)
	}

	return doc.bytes()
}

func (p *Panel) handleExportPDF(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}

	q := r.URL.Query()
	search := strings.TrimSpace(q.Get("search"))
	sortCol := q.Get("sort")
	sortDir := strings.ToLower(q.Get("dir"))

	validSort := res.DefaultSort
	if validSort == "" {
		validSort = "id"
	}
	if sortCol == "id" {
		validSort = "id"
	} else {
		for _, c := range res.Columns {
			if c.Sortable && c.Name == sortCol {
				validSort = c.Name
				break
			}
		}
	}
	if sortDir != "asc" && sortDir != "desc" {
		sortDir = res.DefaultDir
	}
	if sortDir != "asc" && sortDir != "desc" {
		sortDir = "desc"
	}

	joins, joinMap := res.relationJoins()
	joinSQL, args := p.joinSQLFor(r, res, joins)
	selectCols := res.selectColumnsAliased(joins)
	if res.Policy.CanViewRecord != nil {
		selectCols = res.selectColumnsForPolicy(joins)
	}

	whereParts := []string{"1=1"}
	argIdx := len(args) + 1

	// Multi-tenant scoping
	whereParts, args, argIdx = p.appendReadWhere(r, res, "base", whereParts, args, argIdx)

	// Filters (select, date_range, number_range, ternary, custom, trashed/SoftDeletes, query_builder)
	_, whereParts, args, argIdx = buildFilterWhereFor(p.Dialect, res, q, whereParts, args, argIdx)

	// Active List Page Tab
	activeTab := strings.TrimSpace(q.Get("tab"))
	if activeTab != "" {
		for _, tab := range res.Tabs {
			if tab.Key == activeTab && strings.TrimSpace(tab.WhereSQL) != "" {
				rebased := rebaseSQLFor(p.Dialect, tab.WhereSQL, argIdx)
				whereParts = append(whereParts, "("+rebased+")")
				args = append(args, tab.WhereArgs...)
				argIdx += len(tab.WhereArgs)
				break
			}
		}
	}

	// Search across searchable columns
	if search != "" {
		var searchCols []string
		for _, c := range res.Columns {
			if c.Searchable {
				if rj, ok := joinMap[c.Name]; ok {
					searchCols = append(searchCols, p.Dialect.ILIKE(fmt.Sprintf("%s.%s", rj.alias, quoteIdent(rj.labelCol)), fmt.Sprintf("$%d", argIdx)))
				} else {
					searchCols = append(searchCols, p.Dialect.ILIKE(fmt.Sprintf("base.%s", quoteIdent(c.Name)), fmt.Sprintf("$%d", argIdx)))
				}
			}
		}
		if len(searchCols) > 0 {
			whereParts = append(whereParts, "("+strings.Join(searchCols, " OR ")+")")
			args = append(args, "%"+escapeLike(search)+"%")
			argIdx++
		}
	}

	orderExpr := fmt.Sprintf(`base.%s %s, base."id" DESC`, quoteIdent(validSort), strings.ToUpper(sortDir))
	if rj, ok := joinMap[validSort]; ok {
		orderExpr = p.Dialect.OrderNullsLast(fmt.Sprintf(`%s.%s`, rj.alias, quoteIdent(rj.labelCol)), strings.ToUpper(sortDir)) + `, base."id" DESC`
	}

	whereClause := " WHERE " + strings.Join(whereParts, " AND ")
	sqlStr := fmt.Sprintf(
		`SELECT %s FROM %s AS base%s%s ORDER BY %s LIMIT %d`,
		strings.Join(selectCols, ", "), quoteIdent(res.Table), joinSQL, whereClause, orderExpr, pdfMaxRows+1,
	)

	sqlStr, args = p.Dialect.RewriteSQLWithArgs(sqlStr, args...)
	qctx, cancel := p.queryCtx(r)
	defer cancel()
	rows, err := queryRowsAsMaps(qctx, db.From(r), sqlStr, args...)
	if err != nil {
		return web.Fail(err)
	}
	if res.Policy.CanViewRecord != nil {
		filtered := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			if res.Policy.AllowsViewRecord(r, row) {
				filtered = append(filtered, row)
			}
		}
		rows = filtered
	}

	truncated := false
	if len(rows) > pdfMaxRows {
		truncated = true
		rows = rows[:pdfMaxRows]
	}

	var pdfBytes []byte
	if p.PDFRenderer != nil {
		pdfBytes, err = p.PDFRenderer(r, res, rows, false)
		if err != nil {
			return web.Fail(err)
		}
	} else if regFont, boldFont, hasFont, fErr := p.resolvePDFFonts(); fErr != nil {
		return web.Fail(fErr)
	} else if hasFont {
		pdfBytes, err = renderTablePDFWithFont(p.pdfTranslator(r, true), p.Title, p.PrimaryColor, res, rows, truncated, time.Now().UTC(), regFont, boldFont)
		if err != nil {
			return web.Fail(err)
		}
	} else {
		pdfBytes = renderTablePDF(p.pdfTranslator(r, false), p.Title, p.PrimaryColor, res, rows, truncated, time.Now().UTC())
	}

	filename := fmt.Sprintf("%s.pdf", sanitizeExportSlug(res.Slug))
	return servePDFResponse(r, filename, pdfBytes)
}

func (p *Panel) handleRecordPDF(r *web.Request, res *Resource) *web.Response {
	if !res.Policy.AllowsView(r) {
		return web.Abort(http.StatusForbidden)
	}

	id, ok := res.routeKey(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}

	record, err := p.fetchRecordByID(r, res, id, res.SoftDeletes)
	if err != nil {
		return web.Fail(err)
	}
	if record == nil {
		return web.Abort(http.StatusNotFound)
	}
	if !res.Policy.AllowsViewRecord(r, record) {
		return res.denied(record)
	}
	res.stripPolicyColumns(record)

	var pdfBytes []byte
	if p.PDFRenderer != nil {
		pdfBytes, err = p.PDFRenderer(r, res, []map[string]any{record}, true)
		if err != nil {
			return web.Fail(err)
		}
	} else if regFont, boldFont, hasFont, fErr := p.resolvePDFFonts(); fErr != nil {
		return web.Fail(fErr)
	} else if hasFont {
		pdfBytes, err = renderRecordPDFWithFont(p.pdfTranslator(r, true), p.Title, p.PrimaryColor, res, record, time.Now().UTC(), regFont, boldFont)
		if err != nil {
			return web.Fail(err)
		}
	} else {
		pdfBytes = renderRecordPDF(p.pdfTranslator(r, false), p.Title, p.PrimaryColor, res, record, time.Now().UTC())
	}

	filename := fmt.Sprintf("%s-%v.pdf", sanitizeExportSlug(res.Slug), id)
	return servePDFResponse(r, filename, pdfBytes)
}

func (p *Panel) resolvePDFFonts() (regular, bold []byte, hasFont bool, err error) {
	if len(p.PDFFontBytes) > 0 {
		regular = p.PDFFontBytes
	} else if path := strings.TrimSpace(p.PDFFontPath); path != "" {
		regular, err = os.ReadFile(path)
		if err != nil {
			return nil, nil, false, fmt.Errorf("asaka: read PDF font %q: %w", path, err)
		}
	}
	if len(regular) == 0 {
		return nil, nil, false, nil
	}

	if len(p.PDFFontBoldBytes) > 0 {
		bold = p.PDFFontBoldBytes
	} else if path := strings.TrimSpace(p.PDFFontBoldPath); path != "" {
		bold, err = os.ReadFile(path)
		if err != nil {
			return nil, nil, false, fmt.Errorf("asaka: read PDF bold font %q: %w", path, err)
		}
	}
	return regular, bold, true, nil
}

func newGoPDF(width, height float64, regularTTF, boldTTF []byte) (*gopdf.GoPdf, string, string, error) {
	if len(regularTTF) == 0 {
		return nil, "", "", fmt.Errorf("asaka: PDF TTF font data is empty")
	}
	pdf := &gopdf.GoPdf{}
	pdf.Start(gopdf.Config{
		PageSize: gopdf.Rect{W: width, H: height},
	})
	if err := pdf.AddTTFFontData("regular", regularTTF); err != nil {
		return nil, "", "", fmt.Errorf("asaka: load PDF regular TTF font: %w", err)
	}
	boldFamily := "regular"
	if len(boldTTF) > 0 {
		if err := pdf.AddTTFFontData("bold", boldTTF); err != nil {
			return nil, "", "", fmt.Errorf("asaka: load PDF bold TTF font: %w", err)
		}
		boldFamily = "bold"
	}
	return pdf, "regular", boldFamily, nil
}

func gopdfFillRect(pdf *gopdf.GoPdf, x, y, w, h float64, c pdfRGB) {
	r, g, b := c.uint8s()
	pdf.SetFillColor(r, g, b)
	pdf.RectFromUpperLeftWithStyle(x, y, w, h, "F")
}

func gopdfStrokeLine(pdf *gopdf.GoPdf, x1, y1, x2, y2, width float64, c pdfRGB) {
	r, g, b := c.uint8s()
	pdf.SetStrokeColor(r, g, b)
	pdf.SetLineWidth(width)
	pdf.Line(x1, y1, x2, y2)
}

func gopdfDrawText(pdf *gopdf.GoPdf, family string, size float64, c pdfRGB, x, y float64, text string) {
	if text == "" {
		return
	}
	_ = pdf.SetFont(family, "", size)
	r, g, b := c.uint8s()
	pdf.SetTextColor(r, g, b)
	pdf.SetXY(x, y)
	_ = pdf.Cell(nil, text)
}

func gopdfDrawTextRight(pdf *gopdf.GoPdf, family string, size float64, c pdfRGB, rightX, y float64, text string) {
	if text == "" {
		return
	}
	_ = pdf.SetFont(family, "", size)
	w, _ := pdf.MeasureTextWidth(text)
	r, g, b := c.uint8s()
	pdf.SetTextColor(r, g, b)
	pdf.SetXY(rightX-w, y)
	_ = pdf.Cell(nil, text)
}

func gopdfDrawTextCenter(pdf *gopdf.GoPdf, family string, size float64, c pdfRGB, centerX, y float64, text string) {
	if text == "" {
		return
	}
	_ = pdf.SetFont(family, "", size)
	w, _ := pdf.MeasureTextWidth(text)
	r, g, b := c.uint8s()
	pdf.SetTextColor(r, g, b)
	pdf.SetXY(centerX-w/2, y)
	_ = pdf.Cell(nil, text)
}

func gopdfSanitizeSingleLine(s string) string {
	s = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ").Replace(s)
	return strings.TrimSpace(s)
}

func gopdfTruncateText(pdf *gopdf.GoPdf, family string, size, maxWidth float64, s string) string {
	clean := gopdfSanitizeSingleLine(s)
	if maxWidth <= 0 || clean == "" {
		return ""
	}
	_ = pdf.SetFont(family, "", size)
	if w, err := pdf.MeasureTextWidth(clean); err == nil && w <= maxWidth {
		return clean
	}
	ellipsis := "..."
	ellipsisW, _ := pdf.MeasureTextWidth(ellipsis)
	if ellipsisW >= maxWidth {
		return ""
	}
	runes := []rune(clean)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if w, err := pdf.MeasureTextWidth(string(runes[:mid])); err == nil && w+ellipsisW <= maxWidth {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		return ellipsis
	}
	return strings.TrimRight(string(runes[:lo]), " ") + ellipsis
}

// gopdfWrapText wraps UTF-8 text (including space-less CJK/Japanese strings) cleanly within maxWidth.
func gopdfWrapText(pdf *gopdf.GoPdf, family string, size, maxWidth float64, s string) []string {
	if maxWidth <= 0 {
		return []string{""}
	}
	_ = pdf.SetFont(family, "", size)
	normalized := strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	paragraphs := strings.Split(normalized, "\n")

	var lines []string
	for _, para := range paragraphs {
		cleanPara := strings.TrimSpace(strings.ReplaceAll(para, "\t", " "))
		if cleanPara == "" {
			lines = append(lines, "")
			continue
		}
		words := strings.Fields(cleanPara)
		current := ""
		for _, word := range words {
			candidate := word
			if current != "" {
				candidate = current + " " + word
			}
			if w, err := pdf.MeasureTextWidth(candidate); err == nil && w <= maxWidth {
				current = candidate
				continue
			}
			if current != "" {
				lines = append(lines, current)
				current = ""
			}
			if w, err := pdf.MeasureTextWidth(word); err == nil && w <= maxWidth {
				current = word
				continue
			}
			// Rune-level split for CJK text or long unbroken tokens
			runes := []rune(word)
			start := 0
			for start < len(runes) {
				end := start + 1
				for end < len(runes) {
					if w, err := pdf.MeasureTextWidth(string(runes[start : end+1])); err == nil && w <= maxWidth {
						end++
					} else {
						break
					}
				}
				chunk := string(runes[start:end])
				if end < len(runes) {
					lines = append(lines, chunk)
				} else {
					current = chunk
				}
				start = end
			}
		}
		if current != "" {
			lines = append(lines, current)
		}
	}
	if len(lines) == 0 {
		return []string{"-"}
	}
	return lines
}

func computeGoPDFColumnWidths(pdf *gopdf.GoPdf, regFamily, boldFamily string, cols []pdfTableColumn, records []map[string]any, totalWidth float64) []float64 {
	n := len(cols)
	if n == 0 {
		return nil
	}
	weights := make([]float64, n)
	sampleLimit := len(records)
	if sampleLimit > 50 {
		sampleLimit = 50
	}

	for i, tc := range cols {
		if tc.colType == "id" {
			weights[i] = 44
			continue
		}
		_ = pdf.SetFont(boldFamily, "", 8.5)
		hdrW, _ := pdf.MeasureTextWidth(tc.label)
		maxW := hdrW + 16

		_ = pdf.SetFont(regFamily, "", 8.5)
		for r := 0; r < sampleLimit; r++ {
			val := gopdfSanitizeSingleLine(extractPDFColumnValue(tc, records[r]))
			w, _ := pdf.MeasureTextWidth(val)
			if w+16 > maxW {
				maxW = w + 16
			}
		}
		if maxW < 52 {
			maxW = 52
		}
		if maxW > 220 {
			maxW = 220
		}
		weights[i] = maxW
	}

	var sum float64
	for _, w := range weights {
		sum += w
	}
	if sum <= 0 {
		each := totalWidth / float64(n)
		for i := range weights {
			weights[i] = each
		}
		return weights
	}

	widths := make([]float64, n)
	scale := totalWidth / sum
	var allocated float64
	for i := 0; i < n; i++ {
		if i == n-1 {
			widths[i] = math.Max(20, totalWidth-allocated)
		} else {
			widths[i] = weights[i] * scale
			allocated += widths[i]
		}
	}
	return widths
}

// RenderTablePDFWithFont renders a full UTF-8 multilingual (Japanese/CJK/Latin) A4 Landscape
// table report PDF using the supplied TrueType font bytes (boldTTF is optional).
func RenderTablePDFWithFont(panelTitle, primaryColor string, res *Resource, records []map[string]any, truncated bool, generatedAt time.Time, regularTTF, boldTTF []byte) ([]byte, error) {
	return renderTablePDFWithFont(translator{}, panelTitle, primaryColor, res, records, truncated, generatedAt, regularTTF, boldTTF)
}

func renderTablePDFWithFont(t translator, panelTitle, primaryColor string, res *Resource, records []map[string]any, truncated bool, generatedAt time.Time, regularTTF, boldTTF []byte) ([]byte, error) {
	if strings.TrimSpace(panelTitle) == "" {
		panelTitle = "Asaka"
	}
	if generatedAt.IsZero() {
		generatedAt = time.Now().UTC()
	}
	label := res.Label
	if label == "" {
		label = res.Slug
	}
	label = t.L(label)

	pdf, regFamily, boldFamily, err := newGoPDF(pdfLandscapeW, pdfLandscapeH, regularTTF, boldTTF)
	if err != nil {
		return nil, err
	}
	accent := pdfAccentColor(primaryColor)

	const (
		marginL     = 32.0
		marginR     = 32.0
		marginTop   = 26.0
		marginBot   = 34.0
		headerBlock = 42.0
		thHeight    = 22.0
		rowHeight   = 19.5
		cellPadX    = 6.0
	)
	contentW := pdfLandscapeW - marginL - marginR
	maxBodyY := pdfLandscapeH - marginBot - 18.0

	cols := pdfVisibleColumns(res, t)
	colWidths := computeGoPDFColumnWidths(pdf, regFamily, boldFamily, cols, records, contentW)

	timestampStr := t.T("pdfGenerated", "time", generatedAt.UTC().Format(t.T("pdfTimeLayout")))
	countStr := t.T("pdfRecords", "count", formatCommas(int64(len(records))))
	if len(records) == 1 {
		countStr = t.T("pdfOneRecord")
	}
	if truncated {
		countStr = t.T("pdfTruncated", "count", formatCommas(int64(len(records))))
	}
	titleStr := fmt.Sprintf("%s \u2014 %s", panelTitle, label)

	startPage := func() float64 {
		pdf.AddPage()

		// Top accent strip
		gopdfFillRect(pdf, marginL, marginTop, contentW, 3.5, accent)

		// Title & metadata header
		gopdfDrawText(pdf, boldFamily, 14, pdfColorDarkSlate, marginL, marginTop+10, gopdfTruncateText(pdf, boldFamily, 14, contentW*0.62, titleStr))
		gopdfDrawTextRight(pdf, regFamily, 8.5, pdfColorMutedSlate, marginL+contentW, marginTop+9, timestampStr)
		gopdfDrawTextRight(pdf, boldFamily, 8.5, pdfColorMedSlate, marginL+contentW, marginTop+21, countStr)

		// Table header row
		tableTop := marginTop + headerBlock
		gopdfFillRect(pdf, marginL, tableTop, contentW, thHeight, pdfColorDarkSlate)
		x := marginL
		for i, tc := range cols {
			w := colWidths[i]
			hdrText := gopdfTruncateText(pdf, boldFamily, 8.5, w-cellPadX*2, tc.label)
			textY := tableTop + 6.5
			if tc.alignRight {
				gopdfDrawTextRight(pdf, boldFamily, 8.5, pdfColorWhite, x+w-cellPadX, textY, hdrText)
			} else {
				gopdfDrawText(pdf, boldFamily, 8.5, pdfColorWhite, x+cellPadX, textY, hdrText)
			}
			x += w
		}

		return tableTop + thHeight
	}

	y := startPage()

	if len(records) == 0 {
		gopdfFillRect(pdf, marginL, y, contentW, 28, pdfColorZebra)
		gopdfStrokeLine(pdf, marginL, y+28, marginL+contentW, y+28, 0.5, pdfColorDivider)
		gopdfDrawTextCenter(pdf, regFamily, 9.5, pdfColorMutedSlate, marginL+contentW/2, y+9, t.T("pdfNoRecords"))
	} else {
		for rowIdx, row := range records {
			if y+rowHeight > maxBodyY {
				y = startPage()
			}
			if rowIdx%2 == 1 {
				gopdfFillRect(pdf, marginL, y, contentW, rowHeight, pdfColorZebra)
			} else {
				gopdfFillRect(pdf, marginL, y, contentW, rowHeight, pdfColorWhite)
			}
			gopdfStrokeLine(pdf, marginL, y+rowHeight, marginL+contentW, y+rowHeight, 0.5, pdfColorDivider)

			x := marginL
			textY := y + 5.5
			for i, tc := range cols {
				w := colWidths[i]
				val := extractPDFColumnValue(tc, row)
				cellText := gopdfTruncateText(pdf, regFamily, 8.5, w-cellPadX*2, val)
				if tc.alignRight {
					gopdfDrawTextRight(pdf, regFamily, 8.5, pdfColorSlate, x+w-cellPadX, textY, cellText)
				} else {
					gopdfDrawText(pdf, regFamily, 8.5, pdfColorSlate, x+cellPadX, textY, cellText)
				}
				x += w
			}
			y += rowHeight
		}
	}

	// Stamp footer on every page
	totalPages := pdf.GetNumberOfPages()
	footerLineY := pdfLandscapeH - marginBot - 4
	footerTextY := pdfLandscapeH - marginBot + 3
	for pageNo := 1; pageNo <= totalPages; pageNo++ {
		_ = pdf.SetPage(pageNo)
		gopdfStrokeLine(pdf, marginL, footerLineY, marginL+contentW, footerLineY, 0.5, pdfColorLightSlate)
		footer := t.T("pdfFooter", "page", pageNo, "pages", totalPages)
		gopdfDrawText(pdf, regFamily, 8.0, pdfColorMutedSlate, marginL, footerTextY, footer)
	}

	return pdf.GetBytesPdfReturnErr()
}

// RenderRecordPDFWithFont renders a full UTF-8 multilingual (Japanese/CJK/Latin) A4 Portrait
// single-record detail sheet PDF using the supplied TrueType font bytes (boldTTF is optional).
func RenderRecordPDFWithFont(panelTitle, primaryColor string, res *Resource, record map[string]any, generatedAt time.Time, regularTTF, boldTTF []byte) ([]byte, error) {
	return renderRecordPDFWithFont(translator{}, panelTitle, primaryColor, res, record, generatedAt, regularTTF, boldTTF)
}

func renderRecordPDFWithFont(t translator, panelTitle, primaryColor string, res *Resource, record map[string]any, generatedAt time.Time, regularTTF, boldTTF []byte) ([]byte, error) {
	if strings.TrimSpace(panelTitle) == "" {
		panelTitle = "Asaka"
	}
	if generatedAt.IsZero() {
		generatedAt = time.Now().UTC()
	}

	singular := res.SingularLabel
	if singular == "" {
		singular = res.Label
	}
	if singular == "" {
		singular = res.Slug
	}
	singular = t.L(singular)

	idStr := fmt.Sprint(record["id"])
	if idStr == "" || idStr == "<nil>" {
		idStr = "0"
	}

	pdf, regFamily, boldFamily, err := newGoPDF(pdfPortraitW, pdfPortraitH, regularTTF, boldTTF)
	if err != nil {
		return nil, err
	}
	accent := pdfAccentColor(primaryColor)
	if strings.TrimSpace(primaryColor) == "" {
		accent = pdfColorEmerald
	}

	const (
		marginL     = 40.0
		marginR     = 40.0
		marginTop   = 34.0
		marginBot   = 38.0
		bannerH     = 64.0
		labelColW   = 155.0
		cellPadX    = 10.0
		cellPadY    = 8.0
		lineHeight  = 13.5
		valueFontSz = 9.5
		labelFontSz = 9.0
	)
	contentW := pdfPortraitW - marginL - marginR
	valueColW := contentW - labelColW
	maxBodyY := pdfPortraitH - marginBot - 22.0

	heading := fmt.Sprintf("%s #%s", singular, idStr)
	if sub := pdfRecordTitleSubtitle(res, record); sub != "" {
		heading = fmt.Sprintf("%s #%s \u2014 %s", singular, idStr, sub)
	}
	timestampStr := generatedAt.UTC().Format(t.T("pdfTimeLayout"))

	startFirstPage := func() float64 {
		pdf.AddPage()

		gopdfFillRect(pdf, marginL, marginTop, contentW, bannerH, pdfColorDarkSlate)
		gopdfFillRect(pdf, marginL, marginTop, contentW, 4.0, accent)

		gopdfDrawText(pdf, boldFamily, 8.5, pdfColorSoftSlate, marginL+16, marginTop+13, strings.ToUpper(gopdfTruncateText(pdf, boldFamily, 8.5, contentW*0.65, panelTitle)))
		gopdfDrawText(pdf, boldFamily, 14.5, pdfColorWhite, marginL+16, marginTop+30, gopdfTruncateText(pdf, boldFamily, 14.5, contentW-130, heading))
		gopdfDrawTextRight(pdf, regFamily, 8.0, pdfColorSoftSlate, marginL+contentW-16, marginTop+18, t.T("pdfGeneratedLabel"))
		gopdfDrawTextRight(pdf, boldFamily, 8.5, pdfColorLightSlate, marginL+contentW-16, marginTop+31, timestampStr)

		y := marginTop + bannerH + 18.0
		gopdfStrokeLine(pdf, marginL, y, marginL+contentW, y, 0.8, pdfColorLightSlate)
		return y
	}

	startContinuationPage := func() float64 {
		pdf.AddPage()
		gopdfFillRect(pdf, marginL, marginTop, contentW, 3.0, accent)
		gopdfDrawText(pdf, boldFamily, 10.5, pdfColorDarkSlate, marginL, marginTop+9, gopdfTruncateText(pdf, boldFamily, 10.5, contentW-110, t.T("pdfContinued", "title", panelTitle, "heading", heading)))
		gopdfDrawTextRight(pdf, regFamily, 8.0, pdfColorMutedSlate, marginL+contentW, marginTop+10, timestampStr)
		y := marginTop + 30.0
		gopdfStrokeLine(pdf, marginL, y, marginL+contentW, y, 0.8, pdfColorLightSlate)
		return y
	}

	y := startFirstPage()
	entries := collectPDFRecordEntries(t, res, record)

	for idx, entry := range entries {
		wrapped := gopdfWrapText(pdf, regFamily, valueFontSz, valueColW-cellPadX*2, entry.value)
		lineOffset := 0

		for lineOffset < len(wrapped) {
			availableH := maxBodyY - y
			maxLinesHere := int((availableH - cellPadY*2) / lineHeight)
			if maxLinesHere < 1 {
				y = startContinuationPage()
				availableH = maxBodyY - y
				maxLinesHere = int((availableH - cellPadY*2) / lineHeight)
				if maxLinesHere < 1 {
					maxLinesHere = 1
				}
			}

			remaining := len(wrapped) - lineOffset
			if lineOffset == 0 && remaining > maxLinesHere && float64(remaining)*lineHeight+cellPadY*2 <= (maxBodyY-(marginTop+30.0)) {
				y = startContinuationPage()
				availableH = maxBodyY - y
				maxLinesHere = int((availableH - cellPadY*2) / lineHeight)
			}

			take := remaining
			if take > maxLinesHere {
				take = maxLinesHere
			}
			chunk := wrapped[lineOffset : lineOffset+take]
			rowH := float64(len(chunk))*lineHeight + cellPadY*2

			gopdfFillRect(pdf, marginL, y, labelColW, rowH, pdfColorZebra)
			if idx%2 == 1 {
				gopdfFillRect(pdf, marginL+labelColW, y, valueColW, rowH, pdfRGB{0.992, 0.994, 0.998})
			} else {
				gopdfFillRect(pdf, marginL+labelColW, y, valueColW, rowH, pdfColorWhite)
			}

			gopdfStrokeLine(pdf, marginL+labelColW, y, marginL+labelColW, y+rowH, 0.5, pdfColorDivider)
			gopdfStrokeLine(pdf, marginL, y, marginL, y+rowH, 0.5, pdfColorDivider)
			gopdfStrokeLine(pdf, marginL+contentW, y, marginL+contentW, y+rowH, 0.5, pdfColorDivider)
			gopdfStrokeLine(pdf, marginL, y+rowH, marginL+contentW, y+rowH, 0.5, pdfColorDivider)

			if lineOffset == 0 {
				lbl := gopdfTruncateText(pdf, boldFamily, labelFontSz, labelColW-cellPadX*2, entry.label)
				gopdfDrawText(pdf, boldFamily, labelFontSz, pdfColorMedSlate, marginL+cellPadX, y+cellPadY+1.0, lbl)
			}

			for li, line := range chunk {
				textY := y + cellPadY + 1.0 + float64(li)*lineHeight
				gopdfDrawText(pdf, regFamily, valueFontSz, pdfColorDarkSlate, marginL+labelColW+cellPadX, textY, line)
			}

			y += rowH
			lineOffset += take
		}
	}

	// Footer on every page
	totalPages := pdf.GetNumberOfPages()
	footerLineY := pdfPortraitH - marginBot - 4
	footerTextY := pdfPortraitH - marginBot + 3
	for pageNo := 1; pageNo <= totalPages; pageNo++ {
		_ = pdf.SetPage(pageNo)
		gopdfStrokeLine(pdf, marginL, footerLineY, marginL+contentW, footerLineY, 0.5, pdfColorLightSlate)
		footer := t.T("pdfFooter", "page", pageNo, "pages", totalPages)
		gopdfDrawText(pdf, regFamily, 8.0, pdfColorMutedSlate, marginL, footerTextY, footer)
	}

	return pdf.GetBytesPdfReturnErr()
}

func servePDFResponse(r *web.Request, filename string, pdfBytes []byte) *web.Response {
	dispType := "inline"
	dl := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("download")))
	if dl == "1" || dl == "true" || dl == "yes" {
		dispType = "attachment"
	}
	safeName := strings.NewReplacer(`"`, "", "\r", "", "\n", "").Replace(filename)
	disposition := fmt.Sprintf(`%s; filename="%s"`, dispType, safeName)

	return web.Stream(func(w io.Writer) error {
		_, err := w.Write(pdfBytes)
		return err
	}).
		WithHeader("Content-Type", "application/pdf").
		WithHeader("Content-Disposition", disposition).
		WithHeader("X-Content-Type-Options", "nosniff")
}
