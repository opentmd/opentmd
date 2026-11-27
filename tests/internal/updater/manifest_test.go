package updater

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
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
		{"0.1.0-beta", "0.1.0", false},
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
	ep := DefaultEndpoints("opentmd/opentmd-cli", "0.1.0")
	want := "https://github.com/opentmd/opentmd-cli/releases/latest/download/latest.json"
	if ep.ManifestURL != want {
		t.Errorf("ManifestURL = %q, want %q", ep.ManifestURL, want)
	}
}
