package asaka

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRuntimeWidgetReturnsTelemetryStats(t *testing.T) {
	w := RuntimeWidget()
	if w.ID != "go-runtime-pulse" || w.Type != "stats" {
		t.Fatalf("unexpected widget meta: %+v", w)
	}
	payloads := resolveWidgets(context.Background(), []Widget{w}, nil)
	if len(payloads) != 1 || len(payloads[0].Stats) != 4 {
		t.Fatalf("expected 4 runtime stats, got %+v", payloads)
	}
	if !strings.Contains(payloads[0].Stats[0].Value, "MB") {
		t.Errorf("expected Heap In-Use in MB, got %q", payloads[0].Stats[0].Value)
	}
	if !strings.Contains(payloads[0].Stats[2].Value, "ms") {
		t.Errorf("expected GC pause in ms, got %q", payloads[0].Stats[2].Value)
	}
	if got := formatRuntimeUptime(25*time.Hour + 5*time.Minute); got != "1d 1h" {
		t.Errorf("formatRuntimeUptime(25h5m) = %q, want 1d 1h", got)
	}
}

func TestResolveWidgetsRunsConcurrentlyAndPreservesOrder(t *testing.T) {
	makeSlow := func(id string, delay time.Duration) Widget {
		return StatsWidget(id, id, func(_ context.Context, _ map[string]string) ([]WidgetStat, error) {
			time.Sleep(delay)
			return []WidgetStat{{Label: id, Value: "ok"}}, nil
		})
	}
	widgets := []Widget{
		makeSlow("w1", 40*time.Millisecond),
		makeSlow("w2", 40*time.Millisecond),
		makeSlow("w3", 40*time.Millisecond),
		makeSlow("w4", 40*time.Millisecond),
	}

	started := time.Now()
	out := resolveWidgets(context.Background(), widgets, nil)
	elapsed := time.Since(started)

	if len(out) != 4 {
		t.Fatalf("len(out) = %d, want 4", len(out))
	}
	for i, wantID := range []string{"w1", "w2", "w3", "w4"} {
		if out[i].ID != wantID {
			t.Errorf("out[%d].ID = %q, want %q", i, out[i].ID, wantID)
		}
	}
	// Serial execution would take >= 160ms; concurrent execution should finish well under 130ms.
	if elapsed >= 130*time.Millisecond {
		t.Errorf("expected concurrent widget resolution (<130ms), took %v", elapsed)
	}
}

func TestFormatCSVScanVal(t *testing.T) {
	if got := formatCSVScanVal([]byte("hello")); got != "hello" {
		t.Errorf("[]byte = %q", got)
	}
	ts := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	if got := formatCSVScanVal(ts); got != "2026-12-04T08:00:00Z" {
		t.Errorf("time.Time = %q", got)
	}
}

func TestCompactTableRepeaterSchema(t *testing.T) {
	f := Repeater("line_items", "Line Items",
		TextInput("sku", "SKU").WithWidth("7rem").MakeRequired(),
		NumberInput("qty", "Qty").WithWidth("5rem").WithDefault(1),
	).AsTable().WithAddLabel("Add Line")

	if !f.Compact {
		t.Fatal("expected AsTable() to set Compact=true")
	}
	if len(f.SubFields) != 2 || f.SubFields[0].ColumnWidth != "7rem" || f.SubFields[1].ColumnWidth != "5rem" {
		t.Fatalf("unexpected sub_fields widths: %+v", f.SubFields)
	}
	if !Repeater("items", "Items").MakeCompact().Compact {
		t.Fatal("expected MakeCompact() to set Compact=true")
	}
}
