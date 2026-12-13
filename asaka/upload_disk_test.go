package asaka_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/qalainau/asaka/asaka"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
)

const udLocalDir = "storage/app/private/asaka/uploads/admin"

var (
	udPNG = append([]byte("\x89PNG\r\n\x1a\n"), []byte("not really an image")...)
	udPDF = []byte("%PDF-1.4\n%fake\n")
	udSVG = []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"></svg>`)
	udCSV = []byte("id,name\n1,Acme\n")
)

// udPanel is a panel whose guard lets in only the requests that carry X-User.
func udPanel(dialect asaka.Dialect, prefix, disk string) *asaka.Panel {
	return pkPanel(dialect, prefix, func(p *asaka.Panel) {
		p.Resources[0].Fields = append(p.Resources[0].Fields, asaka.FileUploadInput("photo", "Photo"))
		p.Guard = func(r *web.Request) *web.Response {
			if r.Header.Get("X-User") == "" {
				return web.Abort(http.StatusUnauthorized)
			}
			return nil
		}
		if disk != "" {
			p.WithUploadDisk(disk)
		}
	})
}

// udCleanLocal removes, when the test ends, what the test put in the local
// upload folder, and the folders left empty.
func udCleanLocal(t *testing.T) {
	t.Helper()
	had := map[string]bool{}
	entries, _ := os.ReadDir(udLocalDir)
	for _, f := range entries {
		had[f.Name()] = true
	}
	t.Cleanup(func() {
		entries, _ := os.ReadDir(udLocalDir)
		for _, f := range entries {
			if !had[f.Name()] {
				_ = os.Remove(filepath.Join(udLocalDir, f.Name()))
			}
		}
		for d := udLocalDir; d != "."; d = filepath.Dir(d) {
			_ = os.Remove(d) // only while empty
		}
	})
}

// udDisks adds the disks of these tests: "private" has a mount that needs a
// signature, "vault" has no mount, and "unreachable" is a bucket that nothing
// answers for, as S3 does when the key may not list the bucket.
func udDisks(t *testing.T, cfg *config.Config) {
	cfg.Filesystems.Disks["private"] = config.LocalDisk{Root: t.TempDir(), Mount: "/private-files"}
	cfg.Filesystems.Disks["vault"] = config.LocalDisk{Root: t.TempDir()}
	cfg.Filesystems.Disks["unreachable"] = config.S3Disk{
		Bucket: "asaka-test", Region: "us-east-1", Endpoint: "http://127.0.0.1:1", PathStyle: true,
		Credentials: config.AWSCredentials{AccessKeyID: "x", SecretAccessKey: "y"},
	}
}

func udSetup(t *testing.T, disk string, fake ...string) *laraveltest.Client {
	t.Helper()
	udCleanLocal(t)
	_, dsn, dialect := mbDriver(t)
	opts := []laraveltest.Option{laraveltest.RefreshDatabase, laraveltest.Env(pkEnv(dsn))}
	if len(fake) > 0 {
		opts = append(opts, laraveltest.FakeDisk(fake...))
	}
	options := pkOptions(udPanel(dialect, "/admin", disk))
	options.Configure = func(cfg *config.Config, _ *config.Env) { udDisks(t, cfg) }
	return laraveltest.New(t, options, opts...).WithHeader("X-User", "u1")
}

var udURL = regexp.MustCompile(`^/admin/uploads/(\d+_[0-9a-f]{32}_[a-z0-9_.-]+)$`)

// udUpload sends a file through the panel's upload route and returns the name
// the file was stored under.
func udUpload(t *testing.T, c *laraveltest.Client, name string, content []byte) string {
	t.Helper()
	res := c.Upload("/admin/upload", nil, webtest.File{Field: "file", Name: name, Content: content})
	if res.Status != http.StatusOK {
		t.Fatalf("upload %s: status %d: %s", name, res.Status, res.Body)
	}
	var out struct{ URL string }
	if err := json.Unmarshal([]byte(res.Body), &out); err != nil {
		t.Fatalf("upload %s: %v: %s", name, err, res.Body)
	}
	m := udURL.FindStringSubmatch(out.URL)
	if m == nil {
		t.Fatalf("upload %s returned url %q, want /admin/uploads/<ms>_<hex32>_<name>", name, out.URL)
	}
	return m[1]
}

func udLocalFiles() []string {
	var out []string
	entries, _ := os.ReadDir(udLocalDir)
	for _, f := range entries {
		out = append(out, f.Name())
	}
	return out
}

func TestUploadDiskStoresOnTheDiskNotLocally(t *testing.T) {
	c := udSetup(t, "private", "private")
	before := udLocalFiles()

	name := udUpload(t, c, "Logo.PNG", udPNG)

	c.Disk("private").AssertExists("asaka/uploads/admin/"+name).AssertContents("asaka/uploads/admin/"+name, string(udPNG))
	if after := udLocalFiles(); len(after) != len(before) {
		t.Fatalf("the local folder changed: before %v, after %v", before, after)
	}
}

func TestUploadDiskStreamsEverythingFromALocalDisk(t *testing.T) {
	c := udSetup(t, "private", "private")
	png := udUpload(t, c, "logo.png", udPNG)
	pdf := udUpload(t, c, "bill.pdf", udPDF)
	svg := udUpload(t, c, "icon.svg", udSVG)
	csv := udUpload(t, c, "report.csv", udCSV)
	c = c.WithoutRedirects()

	// The mount of a local disk would serve a redirect target with a sandbox that stops a PDF from showing.
	for name, body := range map[string][]byte{png: udPNG, pdf: udPDF} {
		res := c.Get("/admin/uploads/" + name)
		if res.Status != http.StatusOK || res.Header.Get("Location") != "" || res.Body != string(body) {
			t.Errorf("%s: status %d, Location %q, want 200 streamed", name, res.Status, res.Header.Get("Location"))
		}
		if got := res.Header.Get("Content-Security-Policy"); got != "" {
			t.Errorf("%s: Content-Security-Policy %q, an inline image or PDF has none", name, got)
		}
		if got := res.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options %q", name, got)
		}
	}

	for name, body := range map[string][]byte{svg: udSVG, csv: udCSV} {
		res := c.Get("/admin/uploads/" + name)
		if res.Status != http.StatusOK || res.Header.Get("Location") != "" {
			t.Fatalf("%s: status %d, Location %q, want 200 and no redirect", name, res.Status, res.Header.Get("Location"))
		}
		if res.Body != string(body) {
			t.Errorf("%s: body %q", name, res.Body)
		}
		if got := res.Header.Get("Content-Disposition"); !strings.HasPrefix(got, "attachment") {
			t.Errorf("%s: Content-Disposition %q", name, got)
		}
		if got := res.Header.Get("Content-Security-Policy"); !strings.Contains(got, "sandbox") {
			t.Errorf("%s: Content-Security-Policy %q", name, got)
		}
		if got := res.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options %q", name, got)
		}
	}
}

func TestUploadDiskOwnMountRefusesAnUnsignedRequest(t *testing.T) {
	c := udSetup(t, "private", "private")
	name := udUpload(t, c, "logo.png", udPNG)

	// Not even the logged-in user reaches the file through the disk's own URL without a signature.
	res := c.WithoutRedirects().Get("/private-files/asaka/uploads/admin/" + name)
	if res.Status != http.StatusNotFound && res.Status != http.StatusForbidden || strings.Contains(res.Body, "not really an image") {
		t.Fatalf("the mount answered %d to an unsigned request, want 403 or 404", res.Status)
	}
}

func TestUploadDiskFallsBackToStreamingWhenTheDiskHasNoTemporaryURL(t *testing.T) {
	c := udSetup(t, "vault", "vault")
	name := udUpload(t, c, "logo.png", udPNG)

	res := c.WithoutRedirects().Get("/admin/uploads/" + name)
	if res.Status != http.StatusOK || res.Header.Get("Location") != "" || res.Body != string(udPNG) {
		t.Fatalf("status %d, Location %q, body %q, want the image streamed", res.Status, res.Header.Get("Location"), res.Body)
	}
	if got := res.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options %q", got)
	}
	if got := res.Header.Get("Content-Security-Policy"); got != "" {
		t.Errorf("Content-Security-Policy %q, an inline image has none today", got)
	}
}

func TestUploadDiskServesNobodyWhoIsNotLoggedIn(t *testing.T) {
	c := udSetup(t, "private", "private")
	png := udUpload(t, c, "logo.png", udPNG)
	csv := udUpload(t, c, "report.csv", udCSV)

	guest := c.WithHeader("X-User", "").WithoutRedirects()
	for _, name := range []string{png, csv} {
		res := guest.Get("/admin/uploads/" + name)
		if res.Status != http.StatusUnauthorized || res.Header.Get("Location") != "" || strings.Contains(res.Body, "Acme") {
			t.Errorf("%s: status %d, Location %q, want 401 with nothing to follow", name, res.Status, res.Header.Get("Location"))
		}
	}
}

func TestUploadDiskStillServesOldLocalFilesAndRefusesPathTricks(t *testing.T) {
	c := udSetup(t, "private", "private")
	if err := os.MkdirAll(udLocalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(udLocalDir, "1_old_logo.png"), udPNG, 0o644); err != nil {
		t.Fatal(err)
	}
	// A file whose name has two dots is on the disk: the check of the name, not the disk, refuses it.
	c.Disk("private").Put(c.Context(), "asaka/uploads/admin/a..b.png", udPNG)
	c = c.WithoutRedirects()

	res := c.Get("/admin/uploads/1_old_logo.png")
	if res.Status != http.StatusOK || res.Body != string(udPNG) {
		t.Fatalf("old local file: status %d, body %q, want 200 from the local folder", res.Status, res.Body)
	}
	for _, p := range []string{"a..b.png", "..%2Fsecret.png", "a%2Fb.png", "a%5Cb.png"} {
		if res := c.Get("/admin/uploads/" + p); res.Status != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", p, res.Status)
		}
	}
}

func TestUploadDiskIsCheckedAtStartup(t *testing.T) {
	_, _, dialect := mbDriver(t)
	build := func(panels ...*asaka.Panel) error {
		_, err := pkBuild(laravel.Options{
			Drivers:   pkDrivers,
			Packages:  []laravel.Package{asaka.Package(panels...)},
			Configure: func(cfg *config.Config, _ *config.Env) { udDisks(t, cfg) },
		})
		return err
	}

	err := build(udPanel(dialect, "/admin", "nope"))
	if err == nil || !strings.Contains(err.Error(), `"nope"`) || !strings.Contains(err.Error(), "WithUploadDisk") {
		t.Fatalf("an unknown disk: New returned %v, want an error that names WithUploadDisk and the disk", err)
	}

	// The public disk serves its files at /storage with no guard and no signature.
	err = build(udPanel(dialect, "/admin", "public"))
	if err == nil || !strings.Contains(err.Error(), `"public"`) || !strings.Contains(err.Error(), "public") {
		t.Fatalf("a public disk: New returned %v, want an error", err)
	}

	err = build(udPanel(dialect, "/admin", "local"), udPanel(dialect, "/staff", "private"))
	if err == nil || !strings.Contains(err.Error(), `"local"`) || !strings.Contains(err.Error(), `"private"`) {
		t.Fatalf("two disks: New returned %v, want an error that names both", err)
	}

	for name, panels := range map[string][]*asaka.Panel{
		"one disk for two panels": {udPanel(dialect, "/admin", "private"), udPanel(dialect, "/staff", "private")},
		"no disk":                 {udPanel(dialect, "/admin", "")},
		"a disk with no mount":    {udPanel(dialect, "/admin", "vault")},
		"a bucket":                {udPanel(dialect, "/admin", "unreachable")},
	} {
		if err := build(panels...); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestUploadDiskFallsBackToTheLocalFolderWhenTheDiskCannotSay(t *testing.T) {
	// S3 answers 403 to a key that may not list the bucket, so Exists is an error, not "no".
	c := udSetup(t, "unreachable")
	if err := os.MkdirAll(udLocalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(udLocalDir, "1_old_logo.png"), udPNG, 0o644); err != nil {
		t.Fatal(err)
	}
	c = c.WithoutRedirects()

	if res := c.Get("/admin/uploads/1_old_logo.png"); res.Status != http.StatusOK || res.Body != string(udPNG) {
		t.Fatalf("a local file: status %d, want 200 although the disk errors", res.Status)
	}
	if res := c.Get("/admin/uploads/2_new_logo.png"); res.Status != http.StatusInternalServerError {
		t.Fatalf("a file that is nowhere: status %d, want the disk's error (500)", res.Status)
	}
}

func TestUploadDiskNameThatTheDiskRefusesIsA404(t *testing.T) {
	c := udSetup(t, "private", "private")
	for _, p := range []string{"a%07b.png", "a%00b.png"} {
		if res := c.WithoutRedirects().Get("/admin/uploads/" + p); res.Status != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", p, res.Status)
		}
	}
}

func TestUploadRouteTakesFilesUpToTheHardCap(t *testing.T) {
	c := udSetup(t, "private", "private").WithHeader("Accept", "application/json")
	send := func(size int) *webtest.Response {
		return c.Upload("/admin/upload", url.Values{"max_size_kb": {"20480"}},
			webtest.File{Field: "file", Name: "big.txt", Content: []byte(strings.Repeat("a", size))})
	}

	// 18 MB is over the framework's own 16 MiB for a form with uploads.
	if res := send(18_000_000); res.Status != http.StatusOK || !strings.Contains(res.Body, `"url"`) {
		t.Fatalf("18 MB: status %d: %.200s", res.Status, res.Body)
	}
	// Over Asaka's cap, under the route's limit: Asaka answers.
	res := send(20*1024*1024 + 512*1024)
	if res.Status != http.StatusUnprocessableEntity || !strings.Contains(res.Body, "maximum allowed size") {
		t.Fatalf("20.5 MiB: status %d: %.200s", res.Status, res.Body)
	}
	// Over the route's limit: the framework answers before the handler, in JSON for a client that asks for it.
	res = send(23 * 1024 * 1024)
	if res.Status != http.StatusRequestEntityTooLarge || !strings.HasPrefix(strings.TrimSpace(res.Body), "{") {
		t.Fatalf("23 MiB: status %d: %.200s, want 413 as JSON", res.Status, res.Body)
	}
}

func TestUploadWithoutDiskIsTheLocalFolderAsBefore(t *testing.T) {
	c := udSetup(t, "", "private")
	name := udUpload(t, c, "report.csv", udCSV)

	if _, err := os.Stat(filepath.Join(udLocalDir, name)); err != nil {
		t.Fatalf("the file is not in the local folder: %v", err)
	}
	if ok, _ := c.Disk("private").Exists(c.Context(), "asaka/uploads/admin/"+name); ok {
		t.Fatal("a panel without WithUploadDisk wrote to a disk")
	}
	res := c.WithoutRedirects().Get("/admin/uploads/" + name)
	if res.Status != http.StatusOK || res.Body != string(udCSV) || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("status %d, body %q, Content-Disposition %q", res.Status, res.Body, res.Header.Get("Content-Disposition"))
	}
}
