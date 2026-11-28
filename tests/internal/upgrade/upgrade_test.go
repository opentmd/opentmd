package upgrade

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		cur, lat string
		want     bool
	}{
		{"dev", "v0.1.0", true},
		{"0.1.0", "v0.1.0", false},
		{"0.1.0", "v0.2.0", true},
		{"1.0.0", "v0.9.9", false},
		{"v0.1.9", "v0.1.10", true},
	}
	for _, c := range cases {
		if got := Newer(c.cur, c.lat); got != c.want {
			t.Errorf("Newer(%q,%q)=%v want %v", c.cur, c.lat, got, c.want)
		}
	}
}

func TestRunReplacesBinary(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	payload := []byte("new-binary")
	if err := tw.WriteHeader(&tar.Header{Name: "opentmd", Mode: 0o755, Size: int64(len(payload)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())

	mux := http.NewServeMux()
	mux.HandleFunc("/repos/o/r/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := fmt.Fprint(w, `{"tag_name":"v2.0.0"}`); err != nil {
			t.Errorf("write response: %v", err)
		}
	})
	asset := "/o/r/releases/download/v2.0.0/opentmd_linux_amd64.tar.gz"
	mux.HandleFunc(asset, func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write(buf.Bytes()); err != nil {
			t.Errorf("write asset: %v", err)
		}
	})
	mux.HandleFunc(asset+".sha256", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := fmt.Fprintf(w, "%s  x\n", hex.EncodeToString(sum[:])); err != nil {
			t.Errorf("write response: %v", err)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	exe := filepath.Join(t.TempDir(), "opentmd")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := Options{Repo: "o/r", APIBase: srv.URL, ReleaseURL: srv.URL, Current: "1.0.0", Exe: exe, GOOS: "linux", GOARCH: "amd64"}

	res, err := Run(context.Background(), o, true, false)
	if err != nil || res.Updated || res.Latest != "v2.0.0" {
		t.Fatalf("check: %+v %v", res, err)
	}
	res, err = Run(context.Background(), o, false, false)
	if err != nil || !res.Updated {
		t.Fatalf("run: %+v %v", res, err)
	}
	if got, _ := os.ReadFile(exe); string(got) != "new-binary" {
		t.Fatalf("binary not replaced: %q", got)
	}

	o.Current = "2.0.0"
	if res, _ := Run(context.Background(), o, false, false); res.Updated {
		t.Fatal("should be up to date")
	}
}

func TestLatestForChannel(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/o/r/releases", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := fmt.Fprint(w, `[{"tag_name":"v0.2.0-beta.2","prerelease":true},{"tag_name":"v0.2.0","prerelease":false},{"tag_name":"v0.3.0-beta.1","prerelease":true}]`); err != nil {
			t.Errorf("write response: %v", err)
		}
	})
	mux.HandleFunc("/repos/o/r/releases/latest", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := fmt.Fprint(w, `{"tag_name":"v0.2.0"}`); err != nil {
			t.Errorf("write response: %v", err)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	o := Options{Repo: "o/r", APIBase: srv.URL, Channel: "beta"}
	tag, err := Latest(context.Background(), o)
	if err != nil || tag != "v0.3.0-beta.1" {
		t.Fatalf("beta latest: %q %v", tag, err)
	}
	o.Channel = "stable"
	tag, err = Latest(context.Background(), o)
	if err != nil || tag != "v0.2.0" {
		t.Fatalf("stable latest: %q %v", tag, err)
	}
}
