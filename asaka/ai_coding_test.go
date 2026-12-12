package asaka_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
)

func TestConsumerSkillEmbedAndCommand(t *testing.T) {
	md := asaka.ConsumerSkill()
	for _, want := range []string{
		"asaka.Package(",
		"WithBundledUI()",
		"asaka.Model[",
		"asakatest.VerifyApp(",
		"asaka.OpEq",
		"--from-model",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("ConsumerSkill() missing %q", want)
		}
	}

	tmp := t.TempDir()
	dst := filepath.Join(tmp, ".agents", "skills", "asaka", "SKILL.md")
	created, err := asaka.WriteConsumerSkill(dst, false)
	if err != nil || !created {
		t.Fatalf("first WriteConsumerSkill: created=%v err=%v", created, err)
	}
	if _, err := asaka.WriteConsumerSkill(dst, false); err == nil {
		t.Fatal("expected error when skill exists and force=false")
	}
	created, err = asaka.WriteConsumerSkill(dst, true)
	if err != nil || created {
		t.Fatalf("overwrite WriteConsumerSkill: created=%v err=%v", created, err)
	}

	// Verify `laravel asaka:skill` command registered by asaka.Package.
	c := pkApp(t, pkOne("/admin"))
	cmdDst := filepath.Join(tmp, "cmd-skill", "SKILL.md")
	c.Command("asaka:skill --path=" + cmdDst).AssertSuccessful()
	b, err := os.ReadFile(cmdDst)
	if err != nil || string(b) != md {
		t.Fatalf("asaka:skill wrote unexpected content (err=%v)", err)
	}
}

func TestStartupDefinitionValidationCatchesOperatorAndEnumTypos(t *testing.T) {
	t.Run("condition operator = instead of ==", func(t *testing.T) {
		p := asaka.New("Admin", "/admin").WithoutAuth().Register(&asaka.Resource{
			Slug:  "orders",
			Table: "orders",
			FormSchema: asaka.Schema(
				asaka.TextInput("status", "Status").Node(),
				asaka.TextInput("reason", "Reason").Node().VisibleWhen("status", "=", "cancelled"),
			),
		})
		_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(p)}})
		if err == nil || !strings.Contains(err.Error(), `unknown condition operator "="`) || !strings.Contains(err.Error(), `asaka.OpEq`) {
			t.Fatalf("expected helpful operator hint, got %v", err)
		}
	})

	t.Run("unknown PageMode, TableLayout, and RelationTab.Type", func(t *testing.T) {
		p := asaka.New("Admin", "/admin").WithoutAuth().Register(&asaka.Resource{
			Slug:        "orders",
			Table:       "orders",
			PageMode:    "drawer",
			TableLayout: "cards",
			Relations: []asaka.RelationTab{
				{Slug: "items", Table: "order_items", Type: "many_to_many"},
			},
		})
		_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(p)}})
		if err == nil {
			t.Fatal("expected startup error for invalid enum values")
		}
		for _, want := range []string{`unknown PageMode "drawer"`, `unknown TableLayout "cards"`, `unknown Type "many_to_many"`} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("startup error missing %q:\n%v", want, err)
			}
		}
	})
}

func TestValidateModelsAndStrictModelColumns(t *testing.T) {
	p := asaka.New("Admin", "/admin").
		WithoutAuth().
		WithStrictModelColumns(true).
		Register(&asaka.Resource{
			Slug:          "items",
			Model:         asaka.Model[PkItem](),
			SkipTenant:    true,
			DefaultSort:   "nmae", // typo for "name"
			ReorderColumn: "missing_order",
			Columns: []asaka.Column{
				asaka.TextColumn("nmae", "Name"),
			},
			Fields: []asaka.Field{
				asaka.TextInput("tennt_id", "Tenant"),
				asaka.TextInput("virtual_only", "Virtual").MakeDehydrated(false), // SkipSave -> allowed
			},
			Filters: []asaka.Filter{
				asaka.SelectFilter("bad_filter", "Bad", nil),
			},
		})

	issues := p.ValidateModels()
	if len(issues) != 5 {
		t.Fatalf("expected 5 model column issues (SkipSave excluded), got %d: %+v", len(issues), issues)
	}
	// Check edit-distance suggestion ("nmae" -> "name", "tennt_id" -> "tenant_id")
	if !strings.Contains(issues[0].Message, `did you mean "name"`) {
		t.Errorf("expected typo suggestion for nmae, got %q", issues[0].Message)
	}

	_, err := pkBuild(laravel.Options{Drivers: pkDrivers, Packages: []laravel.Package{asaka.Package(p)}})
	if err == nil || !strings.Contains(err.Error(), `did you mean "name"`) || !strings.Contains(err.Error(), `did you mean "tenant_id"`) {
		t.Fatalf("expected WithStrictModelColumns startup error with suggestions, got %v", err)
	}
}
