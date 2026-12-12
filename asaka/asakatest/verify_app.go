package asakatest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
)

const contractOtherBrowserHeader = "X-Asaka-Contract-Other-Browser"

// WithoutDoctor disables the automatic Panel.Doctor database schema check
// inside VerifyApp.
func WithoutDoctor() ContractOption {
	return func(o *contractOptions) { o.skipDoctor = true }
}

// ContractSavedViewsBrowser checks saved-view privacy and ownership inside
// VerifyApp using an isolated second browser session (client.NewBrowser()).
func ContractSavedViewsBrowser() ContractOption {
	return ContractSavedViews(func(req *http.Request) {
		req.Header.Set(contractOtherBrowserHeader, "1")
	})
}

// VerifyApp runs a full one-line verification of panel against a Laravel for Go
// application test client (tests.New(t)):
//  1. Temporarily enables the panel's form contract manifest and restores its
//     previous ContractConfig on test cleanup.
//  2. Validates all registered resources, columns, fields, filters, and
//     relations against the live test database schema (PostgreSQL, MySQL, or
//     SQLite) via panel.Doctor(client.Context()), unless WithoutDoctor() is passed.
//  3. Runs CheckContract against client.WithoutRedirects(), automatically
//     supporting ContractSavedViewsBrowser() (or ContractSavedViews(nil)) via a
//     second browser session and cleaning up any *_contract.<ext> test upload
//     files created during ContractWrites().
func VerifyApp(t testing.TB, panel *asaka.Panel, client *laraveltest.Client, opts ...ContractOption) {
	t.Helper()
	if panel == nil {
		t.Fatal("asakatest.VerifyApp: panel is nil")
	}
	if client == nil {
		t.Fatal("asakatest.VerifyApp: client is nil")
	}

	var parsed contractOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&parsed)
		}
	}

	// 1. Temporarily enable the contract manifest if not already enabled.
	prevContract := panel.Contract
	if prevContract == nil || !prevContract.Enabled {
		cfg := asaka.ContractConfig{Enabled: true, FormScenarios: true}
		if prevContract != nil {
			cfg = *prevContract
			cfg.Enabled = true
		}
		panel.WithContract(cfg)
		t.Cleanup(func() {
			panel.Contract = prevContract
		})
	}

	// 2. Run live DB schema Doctor check unless opted out.
	ctx := client.Context()
	if !parsed.skipDoctor && ctx != nil {
		issues, err := panel.Doctor(ctx)
		if err != nil {
			t.Fatalf("asakatest.VerifyApp: panel.Doctor failed: %v", err)
		}
		var errs []asaka.DoctorIssue
		for _, issue := range issues {
			if strings.EqualFold(issue.Severity, "error") {
				errs = append(errs, issue)
			}
		}
		if len(errs) > 0 {
			t.Fatalf("asakatest.VerifyApp: database schema mismatch:\n%s", asaka.FormatDoctorReport(errs))
		}
	}

	// 3. Snapshot upload directories before ContractWrites so newly uploaded
	// *_contract.<ext> files are removed on cleanup.
	if parsed.writes {
		registerContractUploadCleanup(t, ctx)
	}

	// 4. Support ContractSavedViews(nil) or ContractSavedViewsBrowser() automatically.
	effectiveOpts := make([]ContractOption, 0, len(opts)+1)
	effectiveOpts = append(effectiveOpts, opts...)
	var otherBrowser *laraveltest.Client
	if parsed.savedViews {
		otherBrowser = client.NewBrowser().WithoutRedirects()
		if parsed.other == nil {
			effectiveOpts = append(effectiveOpts, ContractSavedViewsBrowser())
		}
	}

	primary := client.WithoutRedirects()
	serve := func(req *http.Request) *httptest.ResponseRecorder {
		browser := primary
		if req.Header.Get(contractOtherBrowserHeader) == "1" {
			if otherBrowser == nil {
				otherBrowser = client.NewBrowser().WithoutRedirects()
			}
			browser = otherBrowser
			req.Header.Del(contractOtherBrowserHeader)
		}
		res := browser.Do(req)
		rec := httptest.NewRecorder()
		for k, vals := range res.Header {
			rec.Header()[k] = append([]string(nil), vals...)
		}
		rec.WriteHeader(res.Status)
		_, _ = rec.WriteString(res.Body)
		return rec
	}

	CheckContract(t, panel, serve, effectiveOpts...)
}

func registerContractUploadCleanup(t testing.TB, ctx context.Context) {
	t.Helper()
	candidates := candidateUploadDirs(ctx)
	snapshots := make(map[string]map[string]bool, len(candidates))
	for _, dir := range candidates {
		entries, err := os.ReadDir(dir)
		if err != nil {
			snapshots[dir] = map[string]bool{}
			continue
		}
		existing := make(map[string]bool, len(entries))
		for _, e := range entries {
			existing[e.Name()] = true
		}
		snapshots[dir] = existing
	}

	t.Cleanup(func() {
		for _, dir := range candidates {
			after, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			before := snapshots[dir]
			for _, e := range after {
				if e.IsDir() || before[e.Name()] {
					continue
				}
				if isContractUploadFilename(e.Name()) {
					_ = os.Remove(filepath.Join(dir, e.Name()))
				}
			}
		}
	})
}

func isContractUploadFilename(name string) bool {
	for _, ext := range []string{"png", "txt", "csv", "pdf"} {
		if strings.HasSuffix(name, "_contract."+ext) {
			return true
		}
	}
	return false
}

func candidateUploadDirs(ctx context.Context) []string {
	seen := map[string]bool{}
	var dirs []string
	add := func(relOrAbs string) {
		if relOrAbs == "" {
			return
		}
		for _, prefix := range []string{"", "..", filepath.Join("..", ".."), filepath.Join("..", "..", "..")} {
			p := relOrAbs
			if prefix != "" && !filepath.IsAbs(relOrAbs) {
				p = filepath.Join(prefix, relOrAbs)
			}
			clean := filepath.Clean(p)
			if !seen[clean] {
				seen[clean] = true
				dirs = append(dirs, clean)
			}
			if filepath.IsAbs(relOrAbs) {
				break
			}
		}
	}

	add(filepath.Join("public", "uploads", "asaka"))
	add(filepath.Join("storage", "app", "private", "asaka", "uploads"))
	add(filepath.Join("storage", "app", "asaka", "uploads"))

	if ctx != nil {
		func() {
			defer func() { _ = recover() }()
			cfg := config.From(ctx)
			if cfg == nil {
				return
			}
			for _, disk := range cfg.Filesystems.Disks {
				if local, ok := disk.(config.LocalDisk); ok && local.Root != "" {
					add(filepath.Join(local.Root, "asaka", "uploads"))
				}
			}
		}()
	}
	return dirs
}
