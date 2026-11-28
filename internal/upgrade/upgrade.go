// Package upgrade implements self-update from GitHub release assets.
package upgrade

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/opentmd/opentmd-cli/internal/version"
)

const DefaultRepo = "opentmd/opentmd"

type Options struct {
	Repo       string // owner/name, default OPENTMD_REPO or DefaultRepo
	APIBase    string // default https://api.github.com
	ReleaseURL string // default https://github.com
	Version    string // target tag; empty = latest for channel
	Current    string // running version
	Channel    string // stable|beta|nightly; empty = InferChannel(Current) or OPENTMD_CHANNEL
	Exe        string // binary to replace; default os.Executable
	GOOS       string
	GOARCH     string
	Client     *http.Client
}

type Result struct {
	Current string
	Latest  string
	Updated bool
}

func (o *Options) defaults() {
	if o.Repo == "" {
		o.Repo = os.Getenv("OPENTMD_REPO")
	}
	if o.Repo == "" {
		o.Repo = DefaultRepo
	}
	if o.APIBase == "" {
		o.APIBase = "https://api.github.com"
	}
	if o.ReleaseURL == "" {
		o.ReleaseURL = "https://github.com"
	}
	if o.GOOS == "" {
		o.GOOS = runtime.GOOS
	}
	if o.GOARCH == "" {
		o.GOARCH = runtime.GOARCH
	}
	if o.Client == nil {
		o.Client = &http.Client{Timeout: 5 * time.Minute}
	}
	if o.Channel == "" {
		o.Channel = strings.TrimSpace(os.Getenv("OPENTMD_CHANNEL"))
	}
	if o.Channel == "" {
		o.Channel = version.InferChannel(o.Current)
	}
}

// Latest returns the tag of the newest release for the configured channel.
// stable → GitHub /releases/latest (non-prerelease).
// beta/nightly → newest matching prerelease from /releases.
func Latest(ctx context.Context, o Options) (string, error) {
	o.defaults()
	switch strings.ToLower(o.Channel) {
	case version.ChannelBeta, version.ChannelNightly:
		return latestForChannel(ctx, o)
	default:
		return latestStable(ctx, o)
	}
}

func latestStable(ctx context.Context, o Options) (string, error) {
	url := fmt.Sprintf("%s/repos/%s/releases/latest", o.APIBase, o.Repo)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := o.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("query latest release: HTTP %d", resp.StatusCode)
	}
	var body struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", err
	}
	if body.Tag == "" {
		return "", fmt.Errorf("latest release has no tag")
	}
	return body.Tag, nil
}

func latestForChannel(ctx context.Context, o Options) (string, error) {
	url := fmt.Sprintf("%s/repos/%s/releases?per_page=30", o.APIBase, o.Repo)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := o.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("query releases: HTTP %d", resp.StatusCode)
	}
	var body []struct {
		Tag   string `json:"tag_name"`
		Draft bool   `json:"draft"`
		Pre   bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", err
	}
	want := strings.ToLower(o.Channel)
	var best string
	for _, r := range body {
		if r.Draft || r.Tag == "" {
			continue
		}
		ch := version.InferChannel(r.Tag)
		if ch != want && !(want == version.ChannelBeta && ch == version.ChannelBeta) {
			continue
		}
		if best == "" || version.Newer(best, r.Tag) {
			best = r.Tag
		}
	}
	if best == "" {
		return "", fmt.Errorf("no %s release found", o.Channel)
	}
	return best, nil
}

// Newer reports whether latest is a higher version than current.
func Newer(current, latest string) bool {
	return version.Newer(current, latest)
}

func assetName(goos, goarch string) string {
	if goos == "windows" {
		return fmt.Sprintf("opentmd_%s_%s.exe", goos, goarch)
	}
	return fmt.Sprintf("opentmd_%s_%s.tar.gz", goos, goarch)
}

func fetch(ctx context.Context, c *http.Client, url string) ([]byte, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 512<<20))
}

// Run checks for a newer release and replaces the binary when found.
// With check set it only reports.
func Run(ctx context.Context, o Options, check, force bool) (*Result, error) {
	o.defaults()
	target := o.Version
	if target == "" {
		t, err := Latest(ctx, o)
		if err != nil {
			return nil, err
		}
		target = t
	}
	if !strings.HasPrefix(target, "v") {
		target = "v" + target
	}
	res := &Result{Current: o.Current, Latest: target}
	if !force && o.Version == "" && !Newer(o.Current, target) {
		return res, nil
	}
	if check {
		return res, nil
	}

	name := assetName(o.GOOS, o.GOARCH)
	url := fmt.Sprintf("%s/%s/releases/download/%s/%s", o.ReleaseURL, o.Repo, target, name)
	data, err := fetch(ctx, o.Client, url)
	if err != nil {
		return nil, err
	}
	if sum, err := fetch(ctx, o.Client, url+".sha256"); err == nil {
		fields := strings.Fields(string(sum))
		h := sha256.Sum256(data)
		if len(fields) == 0 || !strings.EqualFold(fields[0], hex.EncodeToString(h[:])) {
			return nil, fmt.Errorf("sha256 mismatch for %s", name)
		}
	}

	bin := data
	if o.GOOS != "windows" {
		if bin, err = extractBinary(data); err != nil {
			return nil, err
		}
	}

	exe := o.Exe
	if exe == "" {
		if exe, err = os.Executable(); err != nil {
			return nil, err
		}
		if r, err := filepath.EvalSymlinks(exe); err == nil {
			exe = r
		}
	}
	if err := replaceFile(exe, bin); err != nil {
		return nil, err
	}
	res.Updated = true
	return res, nil
}

func extractBinary(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("opentmd binary not found in archive")
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && filepath.Base(h.Name) == "opentmd" {
			return io.ReadAll(io.LimitReader(tr, 512<<20))
		}
	}
}

// replaceFile moves the old binary aside before installing the new one, so it
// also works for a running executable and on Windows.
func replaceFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".opentmd-upgrade-*")
	if err != nil {
		return fmt.Errorf("cannot write to %s (try sudo or reinstall): %w", dir, err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, 0o755); err != nil {
		os.Remove(tmpName)
		return err
	}
	old := path + ".old"
	os.Remove(old)
	if err := os.Rename(path, old); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		if rbErr := os.Rename(old, path); rbErr != nil {
			return fmt.Errorf("replace %s: %w (restore failed: %v)", path, err, rbErr)
		}
		os.Remove(tmpName)
		return err
	}
	os.Remove(old)
	return nil
}
