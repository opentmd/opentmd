package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestNormalizeVersion(t *testing.T) {
	cases := map[string]string{
		"v0.1.0":  "0.1.0",
		"0.1.0":   "0.1.0",
		" v1.2.3": "1.2.3",
	}
	for in, want := range cases {
		if got := NormalizeVersion(in); got != want {
			t.Errorf("NormalizeVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsNewer(t *testing.T) {
	tests := []struct {
		current, candidate string
		want               bool
	}{
		{"0.1.0", "0.1.1", true},
		{"0.1.0", "0.2.0", true},
		{"0.9.0", "1.0.0", true},
		{"v0.1.0", "0.1.1", true},
		{"0.1.1", "0.1.0", false},
		{"0.1.0", "0.1.0", false},
		{"0.1.0", "v0.1.0", false},
		{"1.0.0", "1.0", false},
		{"dev", "0.1.0", true},
		{"", "0.1.0", true},
		{"0.1.0", "", false},
		{"0.1.0-beta", "0.1.0", true},
		{"0.1.0", "0.1.0-beta", false},
		{"0.1.0-beta.1", "0.1.0-beta.2", true},
	}
	for _, tc := range tests {
		if got := IsNewer(tc.current, tc.candidate); got != tc.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tc.current, tc.candidate, got, tc.want)
		}
	}
}

func TestParseManifest(t *testing.T) {
	data := []byte(`{"version":"v0.2.0","released_at":"2026-01-01T00:00:00Z",
		"binaries":{"linux_amd64":{"sha256":"abc","size":10},"windows_amd64":{"sha256":"def","size":20}}}`)
	m, err := ParseManifest(data)
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	if m.Version != "0.2.0" {
		t.Errorf("version = %q, want 0.2.0", m.Version)
	}
	entry, err := m.LookupTarget("linux_amd64")
	if err != nil {
		t.Fatalf("LookupTarget: %v", err)
	}
	if entry.SHA256 != "abc" || entry.Size != 10 {
		t.Errorf("entry = %+v", entry)
	}
	if got := m.Targets(); len(got) != 2 || got[0] != "linux_amd64" || got[1] != "windows_amd64" {
		t.Errorf("Targets() = %v", got)
	}
}

func TestParseManifestRejectsBadInput(t *testing.T) {
	for _, data := range []string{
		`not json`,
		`{"binaries":{"linux_amd64":{"sha256":"x"}}}`,
		`{"version":"1.0.0","binaries":{}}`,
	} {
		if _, err := ParseManifest([]byte(data)); err == nil {
			t.Errorf("ParseManifest(%s) should fail", data)
		}
	}
}

func TestLookupTargetMissing(t *testing.T) {
	m := &Manifest{Version: "1.0.0", Binaries: map[string]BinaryEntry{
		"linux_amd64": {SHA256: "x"},
	}}
	if _, err := m.LookupTarget("windows_arm64"); err == nil {
		t.Fatal("expected error for missing target")
	}
}

func TestAssetName(t *testing.T) {
	if got := AssetName("linux_amd64"); got != "opentmd_linux_amd64.tar.gz" {
		t.Errorf("linux asset = %q", got)
	}
	if got := AssetName("windows_amd64"); got != "opentmd_windows_amd64.exe" {
		t.Errorf("windows asset = %q", got)
	}
}

func TestVerifyChecksum(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("hello"))
	good := hex.EncodeToString(sum[:])

	if err := VerifyChecksum(p, good); err != nil {
		t.Errorf("VerifyChecksum(good) = %v", err)
	}
	if err := VerifyChecksum(p, "deadbeef"); err == nil {
		t.Error("VerifyChecksum(bad) should fail")
	}
	if err := VerifyChecksum(p, ""); err == nil {
		t.Error("VerifyChecksum(empty) should fail")
	}
}

func TestEndpointsAssetURLAndEnvOverride(t *testing.T) {
	t.Setenv("OPENTMD_UPGRADE_MANIFEST_URL", "https://mirror.test/latest.json")
	t.Setenv("OPENTMD_UPGRADE_RELEASE_BASE", "mirror.test/releases")
	ep := DefaultEndpoints("owner/repo", "v1.2.3")

	if ep.ManifestURL != "https://mirror.test/latest.json" {
		t.Errorf("ManifestURL = %q", ep.ManifestURL)
	}
	if ep.ReleaseBase != "https://mirror.test/releases" {
		t.Errorf("ReleaseBase = %q", ep.ReleaseBase)
	}
	if ep.UserAgent != "opentmd/1.2.3" {
		t.Errorf("UserAgent = %q", ep.UserAgent)
	}
	want := "https://mirror.test/releases/v1.2.3/opentmd_linux_amd64.tar.gz"
	if got := ep.AssetURL("v1.2.3", "opentmd_linux_amd64.tar.gz"); got != want {
		t.Errorf("AssetURL = %q, want %q", got, want)
	}
}

func TestDefaultEndpointsGitHub(t *testing.T) {
	ep := DefaultEndpoints("opentmd/opentmd", "0.1.0")
	want := "https://github.com/opentmd/opentmd/releases/latest/download/latest.json"
	if ep.ManifestURL != want {
		t.Errorf("ManifestURL = %q, want %q", ep.ManifestURL, want)
	}
}

// ---------------------------------------------------------------------------
// helpers

type tarEntry struct {
	name, body string
	dir        bool
}

func makeTarGz(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: 0o755, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if e.dir {
			hdr.Typeflag = tar.TypeDir
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar header: %v", err)
		}
		if !e.dir {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatalf("tar write: %v", err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir %s: %v", dir, err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// startRelease serves a manifest advertising one target plus the matching
// asset under <base>/releases/v<version>/<asset>, mirroring GitHub Releases.
func startRelease(t *testing.T, version, target string, asset []byte, sum string) *Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/latest.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"version":%q,"binaries":{%q:{"sha256":%q,"size":%d}}}`, version, target, sum, len(asset))
	})
	mux.HandleFunc("/releases/v"+NormalizeVersion(version)+"/"+AssetName(target), func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(asset)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &Client{
		Endpoints:  Endpoints{ManifestURL: srv.URL + "/latest.json", ReleaseBase: srv.URL + "/releases", UserAgent: "opentmd/test"},
		HTTPClient: srv.Client(),
	}
}

func resolvedPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatalf("eval symlinks %s: %v", p, err)
	}
	return r
}

// ---------------------------------------------------------------------------
// version logic

func TestCompareSemver(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.2.3", "1.2.3", 0},
		{"1.2.3", "1.2.10", -1},
		{"1.10.0", "1.9.9", 1},
		{"2.0.0", "10.0.0", -1},
		{"1.0.0-rc1", "1.0.0", -1},
		{"1.0.0", "1.0.0-rc1", 1},
		{"1.0.0+build5", "1.0.0", 0},
		{"1.0.0-beta.2", "1.0.0-beta.10", -1},
		{"1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"1.0.0-alpha.beta", "1.0.0-alpha.1", 1},
		{"1.0.0-rc.1+b1", "1.0.0-rc.1+b2", 0},
		{"1.0", "1.0.0", 0},
		{"1.0", "1.0.1", -1},
		{"1.0.a", "1.0.b", -1},
		{"1.0.b", "1.0.a", 1},
	}
	for _, tc := range tests {
		if got := compareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("compareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestAtoi(t *testing.T) {
	tests := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{"0", 0, false},
		{"42", 42, false},
		{"007", 7, false},
		{"", 0, true},
		{"1a", 0, true},
		{"-1", 0, true},
	}
	for _, tc := range tests {
		got, err := atoi(tc.in)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("atoi(%q) = %d, %v; want %d, err=%v", tc.in, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestPlan(t *testing.T) {
	m := &Manifest{Version: "2.0.0", Binaries: map[string]BinaryEntry{Target(): {SHA256: "abc", Size: 3}}}

	entry, need, err := Plan("1.9.9", m)
	if err != nil || !need || entry.SHA256 != "abc" {
		t.Errorf("Plan(older) = %+v, %v, %v", entry, need, err)
	}
	if _, need, err := Plan("v2.0.0", m); err != nil || need {
		t.Errorf("Plan(same) need=%v err=%v", need, err)
	}
	if _, need, err := Plan("dev", m); err != nil || !need {
		t.Errorf("Plan(dev) need=%v err=%v", need, err)
	}

	other := &Manifest{Version: "2.0.0", Binaries: map[string]BinaryEntry{"plan9_mips": {SHA256: "x"}}}
	if _, _, err := Plan("1.0.0", other); err == nil {
		t.Error("Plan should fail when this platform is not published")
	}
}

func TestLookupTargetEdgeCases(t *testing.T) {
	var nilManifest *Manifest
	if _, err := nilManifest.LookupTarget("linux_amd64"); err == nil {
		t.Error("nil manifest should error")
	}
	if got := nilManifest.Targets(); got != nil {
		t.Errorf("nil manifest Targets() = %v", got)
	}

	m := &Manifest{Version: "1.0.0", Binaries: map[string]BinaryEntry{
		"linux_amd64":  {SHA256: ""},
		"darwin_arm64": {SHA256: "x"},
	}}
	_, err := m.LookupTarget("linux_amd64")
	if err == nil || !strings.Contains(err.Error(), "no sha256") {
		t.Errorf("entry without sha256: err = %v", err)
	}
	_, err = m.LookupTarget("windows_amd64")
	if err == nil || !strings.Contains(err.Error(), "darwin_arm64, linux_amd64") {
		t.Errorf("missing target error should list sorted targets, got %v", err)
	}
}

func TestExeSuffix(t *testing.T) {
	orig := isWindows
	t.Cleanup(func() { isWindows = orig })

	isWindows = func() bool { return true }
	if got := exeSuffix(); got != ".exe" {
		t.Errorf("windows exeSuffix = %q", got)
	}
	isWindows = func() bool { return false }
	if got := exeSuffix(); got != "" {
		t.Errorf("unix exeSuffix = %q", got)
	}
}

// ---------------------------------------------------------------------------
// endpoints / client

func TestNewClientDefaults(t *testing.T) {
	t.Setenv("OPENTMD_REPO", "")
	t.Setenv("OPENTMD_UPGRADE_MANIFEST_URL", "")
	t.Setenv("OPENTMD_UPGRADE_RELEASE_BASE", "")

	c := NewClient("v0.3.0")
	if c.HTTPClient == nil || c.HTTPClient.Timeout != defaultTimeout {
		t.Errorf("HTTPClient = %+v", c.HTTPClient)
	}
	if c.Endpoints.UserAgent != "opentmd/0.3.0" {
		t.Errorf("UserAgent = %q", c.Endpoints.UserAgent)
	}
	if want := "https://github.com/" + DefaultRepo + "/releases/download"; c.Endpoints.ReleaseBase != want {
		t.Errorf("ReleaseBase = %q, want %q", c.Endpoints.ReleaseBase, want)
	}
}

func TestDefaultEndpointsEnv(t *testing.T) {
	t.Setenv("OPENTMD_REPO", "acme/tool")
	t.Setenv("OPENTMD_UPGRADE_MANIFEST_URL", "")
	t.Setenv("OPENTMD_UPGRADE_RELEASE_BASE", "http://mirror.local/rel/")

	ep := DefaultEndpoints("", "1.0.0")
	if want := "https://github.com/acme/tool/releases/latest/download/latest.json"; ep.ManifestURL != want {
		t.Errorf("ManifestURL = %q, want %q", ep.ManifestURL, want)
	}
	if ep.ReleaseBase != "http://mirror.local/rel" {
		t.Errorf("ReleaseBase = %q (http scheme must be kept, trailing slash trimmed)", ep.ReleaseBase)
	}

	// An explicit repo argument wins over OPENTMD_REPO.
	ep = DefaultEndpoints("explicit/repo", "1.0.0")
	if !strings.Contains(ep.ManifestURL, "explicit/repo") {
		t.Errorf("explicit repo ignored: %q", ep.ManifestURL)
	}
}

func TestFetchManifest(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		_, _ = w.Write([]byte(`{"version":"v3.1.4","binaries":{"linux_amd64":{"sha256":"aa","size":1}}}`))
	}))
	t.Cleanup(srv.Close)

	// HTTPClient nil exercises the fallback client.
	c := &Client{Endpoints: Endpoints{ManifestURL: srv.URL, UserAgent: "opentmd/9.9.9"}}
	m, err := c.FetchManifest(context.Background())
	if err != nil {
		t.Fatalf("FetchManifest: %v", err)
	}
	if m.Version != "3.1.4" {
		t.Errorf("version = %q", m.Version)
	}
	if gotUA != "opentmd/9.9.9" {
		t.Errorf("User-Agent = %q", gotUA)
	}
}

func TestFetchManifestErrors(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()

	tests := []struct {
		name    string
		status  int
		body    string
		url     string
		wantErr string
	}{
		{"not found", http.StatusNotFound, "missing", "", "unexpected status"},
		{"html instead of json", http.StatusOK, "<!DOCTYPE html><html></html>", "", "returned HTML"},
		{"invalid json", http.StatusOK, "{nope", "", "parse manifest"},
		{"no binaries", http.StatusOK, `{"version":"1.0.0","binaries":{}}`, "", "no binaries"},
		{"bad url", 0, "", "://bad", "build manifest request"},
		{"connection refused", 0, "", closedURL, "fetch manifest"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			url := tc.url
			if url == "" {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				}))
				t.Cleanup(srv.Close)
				url = srv.URL
			}
			c := &Client{Endpoints: Endpoints{ManifestURL: url}, HTTPClient: &http.Client{Timeout: 5 * time.Second}}
			_, err := c.FetchManifest(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestDownload(t *testing.T) {
	payload := []byte("binary-payload")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/asset" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(payload)
	}))
	t.Cleanup(srv.Close)
	c := &Client{HTTPClient: srv.Client()}
	dir := t.TempDir()

	t.Run("ok with size", func(t *testing.T) {
		dest := filepath.Join(dir, "ok")
		if err := c.Download(context.Background(), srv.URL+"/asset", dest, int64(len(payload))); err != nil {
			t.Fatalf("Download: %v", err)
		}
		if got := readFile(t, dest); got != string(payload) {
			t.Errorf("content = %q", got)
		}
	})

	t.Run("ok without size", func(t *testing.T) {
		dest := filepath.Join(dir, "nosize")
		if err := c.Download(context.Background(), srv.URL+"/asset", dest, 0); err != nil {
			t.Fatalf("Download: %v", err)
		}
	})

	t.Run("size mismatch removes file", func(t *testing.T) {
		dest := filepath.Join(dir, "short")
		err := c.Download(context.Background(), srv.URL+"/asset", dest, 999)
		if err == nil || !strings.Contains(err.Error(), "size mismatch") {
			t.Fatalf("err = %v", err)
		}
		if exists(dest) {
			t.Error("truncated download must be removed")
		}
	})

	t.Run("http error creates nothing", func(t *testing.T) {
		dest := filepath.Join(dir, "missing")
		err := c.Download(context.Background(), srv.URL+"/nope", dest, 0)
		if err == nil || !strings.Contains(err.Error(), "unexpected status") {
			t.Fatalf("err = %v", err)
		}
		if exists(dest) {
			t.Error("no file should be created for a failed response")
		}
	})

	t.Run("unwritable destination", func(t *testing.T) {
		dest := filepath.Join(dir, "no", "such", "dir", "f")
		if err := c.Download(context.Background(), srv.URL+"/asset", dest, 0); err == nil {
			t.Fatal("expected error for missing parent dir")
		}
	})

	t.Run("bad url", func(t *testing.T) {
		if err := c.Download(context.Background(), "://bad", filepath.Join(dir, "x"), 0); err == nil {
			t.Fatal("expected error for bad url")
		}
	})
}

func TestDownloadTimeout(t *testing.T) {
	const kib200 = 200 * 1024
	tests := []struct {
		size int64
		want time.Duration
	}{
		{-1, 2 * time.Minute},
		{0, 2 * time.Minute},
		{1 << 20, 2 * time.Minute},
		{kib200 * 120, 3 * time.Minute},
		{kib200 * 600, 11 * time.Minute},
	}
	for _, tc := range tests {
		if got := downloadTimeout(tc.size); got != tc.want {
			t.Errorf("downloadTimeout(%d) = %v, want %v", tc.size, got, tc.want)
		}
	}
}

// ---------------------------------------------------------------------------
// archive handling

func TestExtractBinary(t *testing.T) {
	tests := []struct {
		name    string
		entries []tarEntry
		want    string
	}{
		{"dot-slash prefix", []tarEntry{{name: "./opentmd", body: "bin1"}}, "bin1"},
		{"nested dir", []tarEntry{{name: "dist/", dir: true}, {name: "dist/opentmd", body: "bin2"}}, "bin2"},
		{"windows name", []tarEntry{{name: "opentmd.exe", body: "bin3"}}, "bin3"},
		{"skips unrelated files", []tarEntry{
			{name: "README.md", body: "docs"},
			{name: "dist/opentmd-helper", body: "helper"},
			{name: "opentmd", body: "bin4"},
		}, "bin4"},
		{"skips directory named like binary", []tarEntry{{name: "opentmd", dir: true}, {name: "opentmd", body: "bin5"}}, "bin5"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			archive := filepath.Join(dir, "a.tar.gz")
			if err := os.WriteFile(archive, makeTarGz(t, tc.entries...), 0o644); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(dir, "out")
			if err := extractBinary(archive, dest); err != nil {
				t.Fatalf("extractBinary: %v", err)
			}
			if got := readFile(t, dest); got != tc.want {
				t.Errorf("extracted %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExtractBinaryErrors(t *testing.T) {
	dir := t.TempDir()

	noBin := filepath.Join(dir, "nobin.tar.gz")
	if err := os.WriteFile(noBin, makeTarGz(t, tarEntry{name: "README", body: "x"}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := extractBinary(noBin, filepath.Join(dir, "o1")); err == nil || !strings.Contains(err.Error(), "does not contain") {
		t.Errorf("archive without binary: err = %v", err)
	}

	plain := filepath.Join(dir, "plain")
	writeFile(t, plain, "not gzip")
	if err := extractBinary(plain, filepath.Join(dir, "o2")); err == nil || !strings.Contains(err.Error(), "read archive") {
		t.Errorf("non-gzip: err = %v", err)
	}

	if err := extractBinary(filepath.Join(dir, "missing"), filepath.Join(dir, "o3")); err == nil || !strings.Contains(err.Error(), "open archive") {
		t.Errorf("missing archive: err = %v", err)
	}

	good := filepath.Join(dir, "good.tar.gz")
	if err := os.WriteFile(good, makeTarGz(t, tarEntry{name: "opentmd", body: "b"}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := extractBinary(good, filepath.Join(dir, "no", "dir", "out")); err == nil {
		t.Error("expected error when destination dir is missing")
	}
}

func TestIsGzip(t *testing.T) {
	dir := t.TempDir()
	gz := filepath.Join(dir, "a.gz")
	if err := os.WriteFile(gz, makeTarGz(t, tarEntry{name: "x", body: "y"}), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "a.exe")
	writeFile(t, exe, "MZ\x90\x00")
	empty := filepath.Join(dir, "empty")
	writeFile(t, empty, "")

	tests := []struct {
		path string
		want bool
	}{
		{gz, true},
		{exe, false},
		{empty, false},
		{filepath.Join(dir, "missing"), false},
	}
	for _, tc := range tests {
		if got := isGzip(tc.path); got != tc.want {
			t.Errorf("isGzip(%s) = %v, want %v", filepath.Base(tc.path), got, tc.want)
		}
	}
}

func TestVerifyChecksumNormalizesAndReportsMissingFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	writeFile(t, p, "hello")
	upper := "  " + strings.ToUpper(sha256Hex([]byte("hello"))) + "\n"
	if err := VerifyChecksum(p, upper); err != nil {
		t.Errorf("checksum should be case/space-insensitive: %v", err)
	}
	if err := VerifyChecksum(p+".missing", sha256Hex([]byte("hello"))); err == nil {
		t.Error("missing file should error")
	}
}

// ---------------------------------------------------------------------------
// swap / rollback

func TestSwapBinary(t *testing.T) {
	t.Run("success keeps backup and clears stale rolling", func(t *testing.T) {
		dir := t.TempDir()
		exe := filepath.Join(dir, "opentmd")
		incoming := filepath.Join(dir, "incoming")
		writeFile(t, exe, "old")
		writeFile(t, incoming, "new")
		writeFile(t, exe+rollingSuffix, "stale")
		writeFile(t, exe+bakSuffix, "older-backup")

		backup, err := SwapBinary(exe, incoming)
		if err != nil {
			t.Fatalf("SwapBinary: %v", err)
		}
		if backup != exe+bakSuffix {
			t.Errorf("backup = %q", backup)
		}
		if readFile(t, exe) != "new" || readFile(t, backup) != "old" {
			t.Errorf("exe=%q bak=%q", readFile(t, exe), readFile(t, backup))
		}
		if exists(exe+rollingSuffix) || exists(incoming) {
			t.Error("rolling slot / incoming file should be gone")
		}
	})

	t.Run("missing executable", func(t *testing.T) {
		dir := t.TempDir()
		incoming := filepath.Join(dir, "incoming")
		writeFile(t, incoming, "new")
		if _, err := SwapBinary(filepath.Join(dir, "opentmd"), incoming); err == nil {
			t.Fatal("expected error")
		}
		if readFile(t, incoming) != "new" {
			t.Error("incoming must be left untouched")
		}
	})

	t.Run("missing incoming restores original", func(t *testing.T) {
		dir := t.TempDir()
		exe := filepath.Join(dir, "opentmd")
		writeFile(t, exe, "old")
		backup, err := SwapBinary(exe, filepath.Join(dir, "nope"))
		if err == nil || !strings.Contains(err.Error(), "install new binary") {
			t.Fatalf("err = %v", err)
		}
		if backup != "" {
			t.Errorf("backup = %q, want empty after successful restore", backup)
		}
		if readFile(t, exe) != "old" {
			t.Error("original binary must be restored")
		}
		if exists(exe + bakSuffix) {
			t.Error("backup should have been moved back")
		}
	})
}

func TestRollbackToggles(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "opentmd")
	writeFile(t, exe, "current")

	if _, err := Rollback(exe); err == nil || !strings.Contains(err.Error(), "no backup") {
		t.Fatalf("rollback without backup: err = %v", err)
	}

	writeFile(t, exe+bakSuffix, "previous")
	got, err := RollbackToPrevious(exe)
	if err != nil {
		t.Fatalf("RollbackToPrevious: %v", err)
	}
	if got != resolvedPath(t, exe) {
		t.Errorf("returned %q", got)
	}
	if readFile(t, exe) != "previous" || readFile(t, exe+bakSuffix) != "current" {
		t.Errorf("after rollback exe=%q bak=%q", readFile(t, exe), readFile(t, exe+bakSuffix))
	}
	if exists(exe + rollingSuffix) {
		t.Error("rolling slot should not remain")
	}

	// Rolling back again undoes the rollback.
	if _, err := Rollback(exe); err != nil {
		t.Fatalf("second Rollback: %v", err)
	}
	if readFile(t, exe) != "current" {
		t.Errorf("toggle back: exe=%q", readFile(t, exe))
	}
}

func TestResolveExe(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real")
	writeFile(t, target, "x")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	got, err := resolveExe(link)
	if err != nil || got != resolvedPath(t, target) {
		t.Errorf("resolveExe(link) = %q, %v", got, err)
	}

	missing := filepath.Join(dir, "missing")
	got, err = resolveExe(missing)
	if err != nil || got != missing {
		t.Errorf("resolveExe(missing) = %q, %v; want the absolute path unchanged", got, err)
	}

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	got, err = resolveExe("relative-does-not-exist")
	if err != nil || got != filepath.Join(wd, "relative-does-not-exist") {
		t.Errorf("resolveExe(relative) = %q, %v", got, err)
	}

	got, err = resolveExe("")
	if err != nil || !filepath.IsAbs(got) {
		t.Errorf("resolveExe(\"\") = %q, %v; want running test binary", got, err)
	}
}

// ---------------------------------------------------------------------------
// end-to-end Run against httptest

func TestRunImmediateUpgradeFromTarGz(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "opentmd")
	writeFile(t, exe, "old-binary")

	archive := makeTarGz(t,
		tarEntry{name: "./", dir: true},
		tarEntry{name: "./LICENSE", body: "MIT"},
		tarEntry{name: "./opentmd", body: "new-binary"},
	)
	c := startRelease(t, "v1.2.0", "linux_amd64", archive, sha256Hex(archive))

	var steps []string
	res, err := Run(context.Background(), c, Options{
		CurrentVersion: "1.1.0",
		ConfigDir:      filepath.Join(dir, "cfg"),
		Exe:            exe,
		Target:         "linux_amd64",
		Progress:       func(s string) { steps = append(steps, s) },
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if res.From != "1.1.0" || res.Version != "1.2.0" || res.Deferred {
		t.Errorf("result = %+v", res)
	}
	if want := resolvedPath(t, exe); res.Exe != want || res.Backup != want+bakSuffix {
		t.Errorf("exe/backup = %q / %q", res.Exe, res.Backup)
	}
	if got := readFile(t, exe); got != "new-binary" {
		t.Errorf("exe content = %q", got)
	}
	if got := readFile(t, exe+bakSuffix); got != "old-binary" {
		t.Errorf("backup content = %q", got)
	}
	info, err := os.Stat(exe)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Errorf("new binary is not executable: %v", info.Mode())
	}
	if got := dirNames(t, dir); strings.Join(got, ",") != "opentmd,opentmd.bak" {
		t.Errorf("leftover files next to exe: %v", got)
	}
	joined := strings.Join(steps, "|")
	for _, want := range []string{"fetching manifest", "latest version: 1.2.0", "downloading opentmd_linux_amd64.tar.gz", "verifying sha256", "replacing "} {
		if !strings.Contains(joined, want) {
			t.Errorf("progress missing %q: %v", want, steps)
		}
	}
}

func TestRunBareWindowsAsset(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "opentmd")
	writeFile(t, exe, "MZ-old")
	asset := []byte("MZ-new")
	c := startRelease(t, "2.0.0", "windows_amd64", asset, sha256Hex(asset))

	// nil Progress must be tolerated.
	res, err := Run(context.Background(), c, Options{CurrentVersion: "dev", Exe: exe, Target: "windows_amd64", ConfigDir: filepath.Join(dir, "cfg")})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Version != "2.0.0" {
		t.Errorf("version = %q", res.Version)
	}
	if readFile(t, exe) != "MZ-new" || readFile(t, exe+bakSuffix) != "MZ-old" {
		t.Errorf("exe=%q bak=%q", readFile(t, exe), readFile(t, exe+bakSuffix))
	}
}

func TestRunAlreadyLatestAndForce(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "opentmd")
	writeFile(t, exe, "same")
	asset := []byte("rebuilt")
	c := startRelease(t, "v1.2.0", "windows_amd64", asset, sha256Hex(asset))
	opts := Options{CurrentVersion: "v1.2.0", Exe: exe, Target: "windows_amd64", ConfigDir: filepath.Join(dir, "cfg")}

	res, err := Run(context.Background(), c, opts)
	if !errors.Is(err, ErrAlreadyLatest) {
		t.Fatalf("err = %v, want ErrAlreadyLatest", err)
	}
	if res == nil || res.Version != "1.2.0" || res.From != "v1.2.0" {
		t.Errorf("result = %+v", res)
	}
	if readFile(t, exe) != "same" || exists(exe+bakSuffix) {
		t.Error("exe must not be touched when already latest")
	}

	opts.Force = true
	if _, err := Run(context.Background(), c, opts); err != nil {
		t.Fatalf("forced Run: %v", err)
	}
	if readFile(t, exe) != "rebuilt" {
		t.Error("Force should reinstall")
	}
}

func TestRunChecksumMismatchLeavesExeUntouched(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "opentmd")
	writeFile(t, exe, "trusted-old")
	archive := makeTarGz(t, tarEntry{name: "opentmd", body: "tampered"})
	c := startRelease(t, "9.0.0", "linux_amd64", archive, sha256Hex([]byte("something else")))

	_, err := Run(context.Background(), c, Options{CurrentVersion: "1.0.0", Exe: exe, Target: "linux_amd64", ConfigDir: filepath.Join(dir, "cfg")})
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("err = %v", err)
	}
	if readFile(t, exe) != "trusted-old" {
		t.Error("live binary must not change on checksum failure")
	}
	if got := dirNames(t, dir); strings.Join(got, ",") != "opentmd" {
		t.Errorf("download leftovers: %v", got)
	}
}

func TestRunErrors(t *testing.T) {
	asset := []byte("x")
	c := startRelease(t, "1.0.0", "linux_amd64", asset, sha256Hex(asset))
	exe := filepath.Join(t.TempDir(), "opentmd")
	writeFile(t, exe, "old")

	_, err := Run(context.Background(), c, Options{CurrentVersion: "0.1.0", Exe: exe, Target: "plan9_386"})
	if err == nil || !strings.Contains(err.Error(), "no binary published for plan9_386") {
		t.Errorf("missing target: err = %v", err)
	}

	bad := &Client{Endpoints: Endpoints{ManifestURL: c.Endpoints.ManifestURL + ".missing"}, HTTPClient: c.HTTPClient}
	if _, err := Run(context.Background(), bad, Options{CurrentVersion: "0.1.0", Exe: exe, Target: "linux_amd64"}); err == nil {
		t.Error("manifest 404 should fail")
	}

	// Manifest advertises the target but the asset is not served.
	broken := &Client{Endpoints: Endpoints{ManifestURL: c.Endpoints.ManifestURL, ReleaseBase: c.Endpoints.ReleaseBase + "/elsewhere"}, HTTPClient: c.HTTPClient}
	if _, err := Run(context.Background(), broken, Options{CurrentVersion: "0.1.0", Exe: exe, Target: "linux_amd64"}); err == nil {
		t.Error("asset 404 should fail")
	}
	if readFile(t, exe) != "old" {
		t.Error("exe must be untouched after failed runs")
	}
}

func TestRunDeferredStagesUpgrade(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "opentmd")
	writeFile(t, exe, "running")
	cfg := filepath.Join(dir, "cfg")
	// Bare asset: the staged file is byte-identical to the published artifact.
	asset := []byte("staged-new")
	c := startRelease(t, "3.0.0", "windows_amd64", asset, sha256Hex(asset))

	res, err := Run(context.Background(), c, Options{CurrentVersion: "2.0.0", Exe: exe, Target: "windows_amd64", ConfigDir: cfg, Defer: true})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.Deferred {
		t.Error("expected deferred result")
	}
	if readFile(t, exe) != "running" {
		t.Error("deferred upgrade must not touch the live binary")
	}

	p, err := ReadPending(cfg)
	if err != nil {
		t.Fatalf("ReadPending: %v", err)
	}
	if p.Version != "3.0.0" || p.Size != int64(len(asset)) || p.Attempts != 0 || p.CreatedAt == "" {
		t.Errorf("pending = %+v", p)
	}
	if p.Staged != filepath.Join(StagedDir(cfg), binaryName+exeSuffix()) {
		t.Errorf("staged path = %q", p.Staged)
	}
	if err := VerifyChecksum(p.Staged, p.SHA256); err != nil {
		t.Errorf("staged binary must match the recorded checksum: %v", err)
	}
	if got := dirNames(t, StagedDir(cfg)); strings.Join(got, ",") != "opentmd,pending.json" {
		t.Errorf("staged dir contents = %v", got)
	}
}

// ---------------------------------------------------------------------------
// deferred upgrades (never reaches the os.Executable swap)

func TestPendingRoundTripAndClear(t *testing.T) {
	cfg := t.TempDir()
	if _, err := ReadPending(cfg); !os.IsNotExist(err) {
		t.Fatalf("ReadPending on empty dir: err = %v, want not-exist", err)
	}

	staged := filepath.Join(StagedDir(cfg), "opentmd")
	if err := Stage(cfg, PendingUpgrade{Version: "1.0.0", Staged: staged, SHA256: "aa", Size: 2, Attempts: 1}); err != nil {
		t.Fatalf("Stage: %v", err)
	}
	writeFile(t, staged, "bin")

	p, err := ReadPending(cfg)
	if err != nil {
		t.Fatalf("ReadPending: %v", err)
	}
	if p.Version != "1.0.0" || p.Staged != staged || p.Attempts != 1 {
		t.Errorf("pending = %+v", p)
	}
	if _, err := time.Parse(time.RFC3339, p.CreatedAt); err != nil {
		t.Errorf("CreatedAt %q not RFC3339: %v", p.CreatedAt, err)
	}
	if raw := readFile(t, pendingPath(cfg)); !strings.Contains(raw, `"staged_path"`) {
		t.Errorf("pending.json should use snake_case keys: %s", raw)
	}
	if exists(pendingPath(cfg) + ".tmp") {
		t.Error("temp file should be renamed away")
	}

	ClearPending(cfg)
	if exists(pendingPath(cfg)) || exists(staged) {
		t.Error("ClearPending should remove record and staged binary")
	}
	ClearPending(cfg) // idempotent
}

func TestReadPendingCorrupt(t *testing.T) {
	cfg := t.TempDir()
	if err := os.MkdirAll(StagedDir(cfg), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, pendingPath(cfg), "{corrupt")
	if _, err := ReadPending(cfg); err == nil || !strings.Contains(err.Error(), "parse pending") {
		t.Errorf("ReadPending err = %v", err)
	}
	if _, err := ApplyPending(cfg); err == nil {
		t.Error("ApplyPending should surface the parse error")
	}
}

func TestApplyPendingSafetyPaths(t *testing.T) {
	t.Run("nothing staged", func(t *testing.T) {
		p, err := ApplyPending(t.TempDir())
		if p != nil || err != nil {
			t.Errorf("ApplyPending = %+v, %v", p, err)
		}
	})

	t.Run("circuit breaker discards after max attempts", func(t *testing.T) {
		cfg := t.TempDir()
		staged := filepath.Join(StagedDir(cfg), "opentmd")
		if err := WritePending(cfg, PendingUpgrade{Version: "4.0.0", Staged: staged, SHA256: sha256Hex([]byte("b")), Attempts: MaxApplyAttempts}); err != nil {
			t.Fatal(err)
		}
		writeFile(t, staged, "b")
		p, err := ApplyPending(cfg)
		if p != nil || err == nil || !strings.Contains(err.Error(), "discarded staged upgrade to 4.0.0") {
			t.Fatalf("ApplyPending = %+v, %v", p, err)
		}
		if exists(pendingPath(cfg)) || exists(staged) {
			t.Error("exhausted upgrade should be cleared")
		}
	})

	t.Run("vanished download is cleared silently", func(t *testing.T) {
		cfg := t.TempDir()
		if err := WritePending(cfg, PendingUpgrade{Version: "4.0.0", Staged: filepath.Join(cfg, "gone"), SHA256: "aa"}); err != nil {
			t.Fatal(err)
		}
		p, err := ApplyPending(cfg)
		if p != nil || err != nil {
			t.Fatalf("ApplyPending = %+v, %v", p, err)
		}
		if exists(pendingPath(cfg)) {
			t.Error("pending record should be cleared")
		}
	})

	t.Run("tampered staged binary is rejected", func(t *testing.T) {
		cfg := t.TempDir()
		staged := filepath.Join(StagedDir(cfg), "opentmd")
		if err := WritePending(cfg, PendingUpgrade{Version: "4.0.0", Staged: staged, SHA256: sha256Hex([]byte("genuine"))}); err != nil {
			t.Fatal(err)
		}
		writeFile(t, staged, "tampered")
		p, err := ApplyPending(cfg)
		if p != nil || err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
			t.Fatalf("ApplyPending = %+v, %v", p, err)
		}
		if exists(pendingPath(cfg)) || exists(staged) {
			t.Error("tampered upgrade should be cleared")
		}
	})
}

func TestIsLockedError(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errors.New("open /usr/bin/opentmd: text file busy"), true},
		{errors.New("The process cannot access the file because it is being used by another process."), true},
		{errors.New("rename: Access is denied."), true},
		{errors.New("rename a b: OPERATION NOT PERMITTED"), true},
		{fmt.Errorf("swap: %w", errors.New("text file busy")), true},
		{errors.New("no such file or directory"), false},
		{errors.New("busy"), false},
	}
	for _, tc := range tests {
		if got := IsLockedError(tc.err); got != tc.want {
			t.Errorf("IsLockedError(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestCopyFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	writeFile(t, src, "payload")
	dst := filepath.Join(dir, "dst")
	if err := copyFile(src, dst); err != nil {
		t.Fatalf("copyFile: %v", err)
	}
	if readFile(t, dst) != "payload" {
		t.Error("content mismatch")
	}
	if err := copyFile(filepath.Join(dir, "missing"), dst); err == nil {
		t.Error("missing source should error")
	}
	if err := copyFile(src, filepath.Join(dir, "no", "dir", "dst")); err == nil {
		t.Error("missing destination dir should error")
	}
}

// Regression: staging a tar.gz upgrade used to record the archive digest, so
// ApplyPending always rejected the extracted binary as tampered.
func TestRunDeferredTarGzRecordsBinaryDigest(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "opentmd")
	writeFile(t, exe, "running")
	cfg := filepath.Join(dir, "cfg")
	archive := makeTarGz(t, tarEntry{name: "./opentmd", body: "new-binary"})
	c := startRelease(t, "3.0.0", "linux_amd64", archive, sha256Hex(archive))

	if _, err := Run(context.Background(), c, Options{CurrentVersion: "2.0.0", Exe: exe, Target: "linux_amd64", ConfigDir: cfg, Defer: true}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	p, err := ReadPending(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if readFile(t, p.Staged) != "new-binary" {
		t.Fatalf("staged content = %q", readFile(t, p.Staged))
	}
	if err := VerifyChecksum(p.Staged, p.SHA256); err != nil {
		t.Fatalf("staged binary must verify against the recorded digest: %v", err)
	}
	if p.Size != int64(len("new-binary")) {
		t.Fatalf("size = %d", p.Size)
	}
}
