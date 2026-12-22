package updater

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Run with GO_RELEASE_BUNDLE pointing at the unmodified output of package.sh.
func TestPackagedReleaseUpdatesWithOriginalAssets(t *testing.T) {
	bundle := os.Getenv("GO_RELEASE_BUNDLE")
	if bundle == "" {
		t.Skip("set GO_RELEASE_BUNDLE to a package.sh output directory")
	}
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("package.sh integration test runs on linux/amd64")
	}
	asset := "9router-go-linux-amd64"
	for _, name := range []string{asset, "9router-go-linux-arm64", checksumsAssetName} {
		if _, err := os.Stat(filepath.Join(bundle, name)); err != nil {
			t.Fatal(err)
		}
	}
	var base string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/release":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"tag_name":"v9.9.9","assets":[{"name":%q,"browser_download_url":%q},{"name":"SHA256SUMS","browser_download_url":%q}]}`, asset, base+"/"+asset, base+"/SHA256SUMS")
		case "/" + asset, "/SHA256SUMS":
			http.ServeFile(w, r, filepath.Join(bundle, filepath.Base(r.URL.Path)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	base = server.URL
	info, err := checkGitHubReleases(context.Background(), base+"/release")
	if err != nil || info.DownloadURL != base+"/"+asset {
		t.Fatalf("release check: info=%+v err=%v", info, err)
	}
	original, err := os.ReadFile(filepath.Join(bundle, asset))
	if err != nil {
		t.Fatal(err)
	}
	if info.SHA256 != ComputeSHA256(original) {
		t.Fatalf("digest %q does not match packaged binary", info.SHA256)
	}
	installed := filepath.Join(t.TempDir(), "9router-go")
	if err := os.WriteFile(installed, []byte("old binary"), 0755); err != nil {
		t.Fatal(err)
	}
	previous := selfExecutable
	selfExecutable = func() (string, error) { return installed, nil }
	t.Cleanup(func() { selfExecutable = previous })
	if err := PerformSelfUpdate(info.DownloadURL, strings.Repeat("0", 64)); err == nil || !strings.Contains(err.Error(), "SHA256 mismatch") {
		t.Fatalf("corrupt digest was accepted: %v", err)
	}
	if got, _ := os.ReadFile(installed); string(got) != "old binary" {
		t.Fatal("hash failure changed installed binary")
	}
	if err := PerformSelfUpdate(info.DownloadURL, info.SHA256); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(installed); ComputeSHA256(got) != info.SHA256 {
		t.Fatal("installed binary differs from packaged asset")
	}
}
