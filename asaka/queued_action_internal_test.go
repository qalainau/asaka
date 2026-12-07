package asaka

import (
	"context"
	"go.laravel.com/auth"
	"go.laravel.com/session"
	"go.laravel.com/web"
	"go.laravel.com/workflow"
	"net/http"
	"strings"
	"testing"
)

func TestQueuedActionConfiguration(t *testing.T) {
	each := func(context.Context, map[string]any, map[string]any) error { return nil }
	cases := []struct {
		name         string
		action       Action
		header, page bool
	}{
		{name: "missing Each", action: NewAction("q", "Q").WithQueue()},
		{name: "header", action: NewAction("q", "Q").WithEach(each).WithQueue(), header: true},
		{name: "page header", action: NewAction("q", "Q").WithEach(each).WithQueue(), page: true},
		{name: "replicate", action: ReplicateAction().WithEach(each).WithQueue()},
		{name: "resume", action: ResumeAction("approve", "Approve", func(map[string]any) workflow.Token[string] { return "decision" }, "yes").WithEach(each).WithQueue()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := New("Test", "/admin").WithoutAuth()
			res := &Resource{Slug: "docs", Table: "docs", RowActions: []Action{tc.action}}
			if tc.header {
				res.RowActions = nil
				res.HeaderActions = []Action{tc.action}
			}
			if tc.page {
				p.Pages = []*Page{{Slug: "test", HeaderActions: []Action{tc.action}}}
			} else {
				p.Resources = []*Resource{res}
			}
			if err := (&asakaPackage{panels: []*Panel{p}}).validate(); err == nil || !strings.Contains(err.Error(), "WithQueue") {
				t.Fatal(err)
			}
		})
	}
	p := New("Test", "/admin").WithoutAuth().Register(&Resource{Slug: "docs", Table: "docs", BulkActions: []Action{NewAction("q", "Q").WithEach(each).WithQueue()}})
	if err := (&asakaPackage{panels: []*Panel{p}}).validate(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		v := recover()
		if v == nil || !strings.Contains(v.(string), "WithQueue needs asaka.Package") {
			t.Fatalf("Mount: %v", v)
		}
	}()
	p.Mount(nil)
}

func TestActionRunMigrationDialects(t *testing.T) {
	for _, d := range []Dialect{DialectSQLite, DialectMySQL, DialectPostgres} {
		q := actionRunsDDL(d)[0]
		if !strings.Contains(q, "asaka_action_runs") {
			t.Fatal(q)
		}
		if d == DialectMySQL && (!strings.Contains(q, "LONGTEXT") || strings.Contains(q, "TIMESTAMPTZ")) {
			t.Fatal(q)
		}
	}
}

func TestQueuedReviewOwnerFallback(t *testing.T) {
	type user struct{ ID int64 }
	hr, _ := http.NewRequest("GET", "/admin", nil)
	r := web.NewRequest(hr).WithContext(auth.WithUser(context.Background(), &user{ID: 42}))
	r.SetSession(&session.Session{})
	for _, accounts := range []bool{false, true} {
		p := New("Test", "/admin").WithoutAuth()
		if accounts {
			p.Auth = &AuthConfig{Enabled: true}
		}
		want := "42"
		if accounts {
			want = ""
		}
		if got := p.requestOwner(r); got != want {
			t.Errorf("accounts=%v owner=%q want=%q", accounts, got, want)
		}
	}
}

func TestQueuedReviewReservedNames(t *testing.T) {
	p := New("Test", "/admin").WithoutAuth()
	p.Resources = []*Resource{{Slug: "action_runs", Table: "docs", API: true}}
	if err := p.toolError(); err != nil {
		t.Fatal(err)
	}
}
