package asaka

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPanelWithContract_ManifestAndProductionGuard(t *testing.T) {
	newPanel := func(cfg *ContractConfig) *Panel {
		p := New("Admin", "/admin").
			WithoutAuth().
			WithRTL(true).
			Register(&Resource{
				Slug:  "orders",
				Table: "orders",
				Columns: []Column{
					TextColumn("order_number", "Order #"),
					MoneyColumn("amount", "Amount"),
				},
				Fields: []Field{
					TextInput("order_number", "Order Number").MakeRequired(),
					NumberInput("amount", "Amount"),
				},
			}).
			RegisterPages(&Page{Slug: "reports", Title: "Reports"})
		if cfg != nil {
			p.WithContract(*cfg)
		}
		return p
	}

	// 1. Disabled by default -> 404
	{
		h := mountTestKernel(t, newPanel(nil))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/_contract/manifest.json", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 when Contract disabled, got %d", rec.Code)
		}
	}

	// 2. Refused automatically when APP_ENV=production unless AllowInProduction is true
	{
		t.Setenv("APP_ENV", "production")
		h := mountTestKernel(t, newPanel(&ContractConfig{Enabled: true}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/_contract/manifest.json", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 in production without AllowInProduction, got %d", rec.Code)
		}
	}

	// 3. Enabled in local/testing -> returns full Asaka manifest
	{
		t.Setenv("APP_ENV", "testing")
		h := mountTestKernel(t, newPanel(&ContractConfig{
			Enabled:             true,
			IncludeInteractions: true,
			Personas: []ContractPersona{
				{Name: "admin", Headers: map[string]string{"X-Test-Role": "admin"}},
			},
		}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/_contract/manifest.json", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for manifest, got %d: %s", rec.Code, rec.Body.String())
		}

		var got contractManifest
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal manifest: %v", err)
		}
		if got.Framework != "asaka" || got.Version != "2" || !got.RTLSupported {
			t.Fatalf("unexpected manifest header: %+v", got)
		}
		if len(got.Personas) != 1 || got.Personas[0].Name != "admin" {
			t.Fatalf("expected admin persona, got %+v", got.Personas)
		}
		// Expect dashboard + orders-index + orders-create + page-reports (4 routes without DB)
		if len(got.Routes) != 4 {
			t.Fatalf("expected 4 routes, got %d: %+v", len(got.Routes), got.Routes)
		}
		if got.Routes[1].Name != "orders-index" || len(got.Routes[1].ExpectColumns) != 2 {
			t.Fatalf("unexpected orders-index route: %+v", got.Routes[1])
		}
		if got.Routes[2].Name != "orders-create" || len(got.Routes[2].ExpectFields) != 2 {
			t.Fatalf("unexpected orders-create route: %+v", got.Routes[2])
		}
	}
}
