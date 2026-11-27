package updater

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	// DefaultRepo is the GitHub repository that publishes releases.
	DefaultRepo = "opentmd/opentmd-cli"

	// defaultTimeout bounds the manifest fetch. Downloads use a longer budget
	// scaled by size (see downloadTimeout).
	defaultTimeout = 30 * time.Second

	// maxManifestBytes caps how much of latest.json we are willing to buffer.
	maxManifestBytes = 1 << 20
)

// Endpoints describes where the manifest and assets live. Both are
// overridable so internal mirrors (and tests) can point elsewhere.
type Endpoints struct {
	// ManifestURL is the absolute URL of latest.json.
	ManifestURL string
	// ReleaseBase is the prefix for release assets:
	//   <ReleaseBase>/<tag>/<asset>
	ReleaseBase string
	// UserAgent is sent with every request. Kept lowercase on purpose:
	// some gateways reject capitalized agent names.
	UserAgent string
}

// DefaultEndpoints resolves endpoints from the environment, falling back to
// GitHub Releases:
//
//	OPENTMD_UPGRADE_MANIFEST_URL  override the manifest URL
//	OPENTMD_UPGRADE_RELEASE_BASE  override the asset base URL
//	OPENTMD_REPO                  override the GitHub repository
func DefaultEndpoints(repo, version string) Endpoints {
	if repo == "" {
		repo = strings.TrimSpace(os.Getenv("OPENTMD_REPO"))
	}
	if repo == "" {
		repo = DefaultRepo
	}
	ep := Endpoints{
		ManifestURL: fmt.Sprintf("https://github.com/%s/releases/latest/download/latest.json", repo),
		ReleaseBase: fmt.Sprintf("https://github.com/%s/releases/download", repo),
		UserAgent:   "opentmd/" + NormalizeVersion(version),
	}
	if v := strings.TrimSpace(os.Getenv("OPENTMD_UPGRADE_MANIFEST_URL")); v != "" {
		ep.ManifestURL = v
	}
	if v := strings.TrimSpace(os.Getenv("OPENTMD_UPGRADE_RELEASE_BASE")); v != "" {
		ep.ReleaseBase = strings.TrimPrefix(v, "/")
		ep.ReleaseBase = strings.TrimSuffix(ep.ReleaseBase, "/")
		// keep a full URL if the caller passed one through the env var
		if !strings.HasPrefix(ep.ReleaseBase, "http://") && !strings.HasPrefix(ep.ReleaseBase, "https://") {
			ep.ReleaseBase = "https://" + ep.ReleaseBase
		}
	}
	return ep
}

// AssetURL builds the download URL for a version tag and asset filename.
func (e Endpoints) AssetURL(tag, asset string) string {
	return fmt.Sprintf("%s/%s/%s", e.ReleaseBase, tag, asset)
}

// Client performs the network side of an upgrade. Zero value is usable via
// NewClient; tests inject their own HTTPClient and Endpoints.
type Client struct {
	Endpoints  Endpoints
	HTTPClient *http.Client
}

// NewClient returns a Client with a sane default timeout.
func NewClient(version string) *Client {
	return &Client{
		Endpoints:  DefaultEndpoints("", version),
		HTTPClient: &http.Client{Timeout: defaultTimeout},
	}
}

// FetchManifest downloads and validates latest.json.
func (c *Client) FetchManifest(ctx context.Context) (*Manifest, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Endpoints.ManifestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build manifest request: %w", err)
	}
	req.Header.Set("User-Agent", c.Endpoints.UserAgent)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch manifest: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch manifest: unexpected status %s from %s", resp.Status, c.Endpoints.ManifestURL)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes))
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	if len(body) > 0 && body[0] == '<' {
		return nil, fmt.Errorf("manifest at %s returned HTML, not JSON", c.Endpoints.ManifestURL)
	}
	return ParseManifest(body)
}

// Download fetches assetURL into dest.
//
// dest must be in the same directory as the target executable so the later
// rename stays atomic. When expectedSize > 0 the size is checked before the
// checksum, giving a cheaper failure for truncated downloads.
func (c *Client) Download(ctx context.Context, assetURL, dest string, expectedSize int64) error {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout(expectedSize))
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return fmt.Errorf("build download request: %w", err)
	}
	req.Header.Set("User-Agent", c.Endpoints.UserAgent)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", assetURL, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: unexpected status %s", assetURL, resp.Status)
	}

	f, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return fmt.Errorf("create %s: %w", dest, err)
	}

	written, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(dest)
		return fmt.Errorf("write %s: %w", dest, copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(dest)
		return fmt.Errorf("close %s: %w", dest, closeErr)
	}
	if expectedSize > 0 && written != expectedSize {
		_ = os.Remove(dest)
		return fmt.Errorf("download %s: size mismatch (got %d, want %d)", assetURL, written, expectedSize)
	}
	return nil
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: defaultTimeout}
}

// downloadTimeout scales the download budget with the artifact size so slow
// links are not cut off, while still bounding a stuck connection.
func downloadTimeout(size int64) time.Duration {
	const floor = 2 * time.Minute
	if size <= 0 {
		return floor
	}
	// assume a pessimistic 200 KiB/s
	estimated := time.Duration(size/(200*1024)) * time.Second
	if estimated < floor {
		return floor
	}
	return estimated + time.Minute
}

// extractBinary pulls the "opentmd" binary out of a .tar.gz asset.
// Bare (non-archive) assets are handled by the caller via isGzip.
func extractBinary(archivePath, dest string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("read archive: %w", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return fmt.Errorf("archive %s does not contain an %s binary", archivePath, binaryName)
		}
		if err != nil {
			return fmt.Errorf("read archive entry: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		if strings.Contains(name, "/") && baseName(name) != binaryName {
			continue
		}
		if baseName(name) != binaryName && baseName(name) != binaryName+".exe" {
			continue
		}

		out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return fmt.Errorf("create %s: %w", dest, err)
		}
		if _, err := io.Copy(out, tr); err != nil {
			_ = out.Close()
			return fmt.Errorf("extract binary: %w", err)
		}
		if err := out.Close(); err != nil {
			return fmt.Errorf("close %s: %w", dest, err)
		}
		return nil
	}
}

const binaryName = "opentmd"

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}
