package asaka

import (
	"net/http"
	"testing"

	"go.laravel.com/config"
)

func TestUploadDiskPolicy(t *testing.T) {
	cfg := config.Default()
	cfg.Filesystems.Disks["bucket"] = config.S3Disk{Bucket: "b"}
	cfg.Filesystems.Disks["private"] = config.LocalDisk{Root: "x", Mount: "/p"}
	cfg.Filesystems.Disks["moving"] = config.ReadThroughDisk{Primary: "private", Fallback: "bucket"}
	cfg.Filesystems.Disks["moving-out"] = config.ReadThroughDisk{Primary: "bucket", Fallback: "public"}

	for _, tc := range []struct {
		disk     string
		redirect bool
		refused  bool
	}{
		{"bucket", true, false},
		{"private", false, false},
		{"local", false, false},
		{"moving", false, false},
		{"public", false, true},
		{"moving-out", false, true},
		{"nope", false, true},
	} {
		redirect, err := uploadDiskPolicy(cfg, tc.disk)
		if (err != nil) != tc.refused || redirect != tc.redirect {
			t.Errorf("%s: redirect %v, err %v; want redirect %v, refused %v", tc.disk, redirect, err, tc.redirect, tc.refused)
		}
	}
}

// Mount has no config at startup, so a bad disk is found by the first request.
func TestUploadDiskIsCheckedOnTheFirstRequestOfAMountedPanel(t *testing.T) {
	for _, disk := range []string{"nope", "public"} {
		p := New("Mounted", "/admin").WithUploadDisk(disk)
		h := mountTestKernel(t, p)
		if rec := doReq(h, http.MethodGet, "/uploads/asaka/1_logo.png", nil); rec.Code != http.StatusInternalServerError {
			t.Errorf("%s: status %d, want an error (500)", disk, rec.Code)
		}
	}
}
