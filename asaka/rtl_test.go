package asaka

import "testing"

func TestPanelWithRTL(t *testing.T) {
	p := New("Admin", "/admin")
	if got := p.panelMeta(nil)["dir"]; got != "ltr" {
		t.Fatalf("expected default dir to be ltr, got %v", got)
	}

	p.WithRTL(true)
	if got := p.panelMeta(nil)["dir"]; got != "rtl" {
		t.Fatalf("expected dir to be rtl after WithRTL(true), got %v", got)
	}

	p.WithRTL(false)
	if got := p.panelMeta(nil)["dir"]; got != "ltr" {
		t.Fatalf("expected dir to be ltr after WithRTL(false), got %v", got)
	}
}
