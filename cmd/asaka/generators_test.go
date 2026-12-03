package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerators(t *testing.T) {
	tmp := t.TempDir()

	if err := runMakeResource([]string{"--dir=" + tmp, "Invoice"}); err != nil {
		t.Fatalf("make:resource failed: %v", err)
	}
	resBytes, err := os.ReadFile(filepath.Join(tmp, "invoices_resource.go"))
	if err != nil {
		t.Fatalf("read generated resource: %v", err)
	}
	if !strings.Contains(string(resBytes), "func InvoicesResource() *asaka.Resource") {
		t.Fatalf("unexpected resource output: %s", string(resBytes))
	}

	if err := runMakePage([]string{"--dir=" + tmp, "GeneralSettings"}); err != nil {
		t.Fatalf("make:page failed: %v", err)
	}
	pageBytes, err := os.ReadFile(filepath.Join(tmp, "general_settings_page.go"))
	if err != nil {
		t.Fatalf("read generated page: %v", err)
	}
	if !strings.Contains(string(pageBytes), "func GeneralSettingsPage() *asaka.Page") {
		t.Fatalf("unexpected page output: %s", string(pageBytes))
	}

	if err := runMakeWidget([]string{"--dir=" + tmp, "--type=chart", "RevenueTrend"}); err != nil {
		t.Fatalf("make:widget failed: %v", err)
	}
	widBytes, err := os.ReadFile(filepath.Join(tmp, "revenue_trend_widget.go"))
	if err != nil {
		t.Fatalf("read generated widget: %v", err)
	}
	if !strings.Contains(string(widBytes), "asaka.ChartWidget(") {
		t.Fatalf("unexpected widget output: %s", string(widBytes))
	}

	if err := runMakeRelationManager([]string{"--dir=" + tmp, "Customer", "Order"}); err != nil {
		t.Fatalf("make:relation-manager failed: %v", err)
	}
	relBytes, err := os.ReadFile(filepath.Join(tmp, "customer_order_relation.go"))
	if err != nil {
		t.Fatalf("read generated relation: %v", err)
	}
	if !strings.Contains(string(relBytes), "func CustomerOrderRelation() asaka.RelationTab") {
		t.Fatalf("unexpected relation output: %s", string(relBytes))
	}
}
