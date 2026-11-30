package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

// publicBase is an IP literal in TEST-NET-3 (RFC 5737). checkIP allows it and,
// because it is a literal, validateHost never performs a DNS lookup. All
// traffic is intercepted by stubTransport, so nothing ever leaves the process.
const publicBase = "http://203.0.113.10"

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// stubTransport swaps http.DefaultTransport (used by Fetch's client, whose
// Transport is nil, and by http.DefaultClient in Search) for the duration of
// the test. It returns a pointer to the list of URLs that would have been
// dialed, so tests can assert that blocked targets are never contacted.
func stubTransport(t *testing.T, fn roundTripFunc) *[]string {
	t.Helper()
	var seen []string
	orig := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		seen = append(seen, r.URL.String())
		return fn(r)
	})
	t.Cleanup(func() { http.DefaultTransport = orig })
	return &seen
}

// respond builds a canned response. extra is a flat list of header key/value pairs.
func respond(r *http.Request, status int, ctype, body string, extra ...string) *http.Response {
	h := http.Header{}
	if ctype != "" {
		h.Set("Content-Type", ctype)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		h.Set(extra[i], extra[i+1])
	}
	return &http.Response{
		StatusCode:    status,
		Status:        fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:        h,
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: -1,
		Request:       r,
	}
}

func failTransport(t *testing.T) *[]string {
	t.Helper()
	return stubTransport(t, func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected outbound request to %s", r.URL)
		return nil, errors.New("blocked by test")
	})
}

func TestCheckIP(t *testing.T) {
	blocked := []string{
		// loopback
		"127.0.0.1", "127.255.255.254", "::1",
		// private
		"10.0.0.1", "172.16.0.1", "172.31.255.255", "192.168.1.1", "fd00::1", "fc00::1",
		// link-local, incl. cloud metadata endpoint
		"169.254.169.254", "fe80::1",
		// multicast
		"224.0.0.1", "ff02::1",
		// unspecified
		"0.0.0.0", "::",
		// reserved
		"0.1.2.3", "240.0.0.1", "255.255.255.255",
		// CGNAT
		"100.64.0.1", "100.127.255.255",
		// IPv4-mapped IPv6
		"::ffff:127.0.0.1", "::ffff:10.1.1.1", "::ffff:169.254.169.254",
	}
	for _, s := range blocked {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("bad fixture IP %q", s)
		}
		if err := checkIP(ip); err == nil {
			t.Errorf("checkIP(%s) = nil, want SSRF rejection", s)
		}
	}

	allowed := []string{"8.8.8.8", "1.1.1.1", "172.32.0.1", "100.63.255.255", "100.128.0.1", "203.0.113.10", "2606:4700:4700::1111"}
	for _, s := range allowed {
		if err := checkIP(net.ParseIP(s)); err != nil {
			t.Errorf("checkIP(%s) = %v, want allowed", s, err)
		}
	}
}

func TestFetchRejectsInvalidAndPrivateTargets(t *testing.T) {
	tests := []struct {
		name, url, wantErr string
	}{
		{"empty", "", "empty url"},
		{"whitespace", "   \t", "empty url"},
		{"ftp scheme", "ftp://203.0.113.10/file", "not allowed"},
		{"file scheme", "file:///etc/passwd", "not allowed"},
		{"javascript scheme", "javascript:alert(1)", "not allowed"},
		{"no scheme", "203.0.113.10/path", "not allowed"},
		{"unparseable", "http://[::1", "invalid url"},
		{"missing host", "http:///nohost", "missing host"},
		{"loopback", "http://127.0.0.1/", "refusing to connect"},
		{"loopback with port", "http://127.0.0.1:8080/admin", "refusing to connect"},
		{"private 10/8", "http://10.0.0.5/", "refusing to connect"},
		{"private 192.168", "https://192.168.0.1/", "refusing to connect"},
		{"cloud metadata", "http://169.254.169.254/latest/meta-data/", "refusing to connect"},
		{"ipv6 loopback", "http://[::1]:9000/", "refusing to connect"},
		{"ipv4-mapped loopback", "http://[::ffff:127.0.0.1]/", "refusing to connect"},
		{"ipv6 ULA", "https://[fd00::1]/", "refusing to connect"},
		{"unspecified", "http://0.0.0.0/", "refusing to connect"},
		{"cgnat", "http://100.64.1.1/", "refusing to connect"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			seen := failTransport(t)
			out, err := Fetch(context.Background(), tc.url, 0)
			if err == nil {
				t.Fatalf("Fetch(%q) = %q, want error", tc.url, out)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("Fetch(%q) error = %v, want it to contain %q", tc.url, err, tc.wantErr)
			}
			if len(*seen) != 0 {
				t.Errorf("Fetch(%q) dialed %v; blocked targets must never be contacted", tc.url, *seen)
			}
		})
	}
}

func TestFetchRedirectToPrivateTargetIsBlocked(t *testing.T) {
	locations := []string{
		"http://127.0.0.1/",
		"http://169.254.169.254/latest/meta-data/iam/",
		"http://[::1]:6379/",
		"//10.0.0.1/internal", // scheme-relative
		"http://[::ffff:192.168.1.1]/",
	}
	for _, loc := range locations {
		t.Run(loc, func(t *testing.T) {
			seen := stubTransport(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "203.0.113.10" {
					t.Errorf("request reached non-public host %s", r.URL)
				}
				return respond(r, http.StatusFound, "", "", "Location", loc), nil
			})
			_, err := Fetch(context.Background(), publicBase+"/start", 0)
			if err == nil || !strings.Contains(err.Error(), "refusing to connect") {
				t.Fatalf("redirect to %s: err = %v, want SSRF rejection", loc, err)
			}
			if len(*seen) != 1 {
				t.Errorf("expected exactly one (public) request, got %v", *seen)
			}
		})
	}
}

func TestFetchFollowsPublicRedirects(t *testing.T) {
	seen := stubTransport(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/start":
			return respond(r, http.StatusMovedPermanently, "", "", "Location", "/middle"), nil
		case "/middle":
			return respond(r, http.StatusTemporaryRedirect, "", "", "Location", publicBase+"/final?x=1"), nil
		case "/final":
			if ua := r.Header.Get("User-Agent"); !strings.Contains(ua, "OpenTMD") {
				t.Errorf("User-Agent = %q", ua)
			}
			return respond(r, http.StatusOK, "text/plain", "hello world"), nil
		}
		return respond(r, http.StatusNotFound, "", ""), nil
	})

	out, err := Fetch(context.Background(), publicBase+"/start", 0)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !strings.HasPrefix(out, "Fetched "+publicBase+"/final?x=1 (11 chars):\n\n") {
		t.Errorf("unexpected header in %q", out)
	}
	if !strings.HasSuffix(out, "hello world") {
		t.Errorf("body missing from %q", out)
	}
	if len(*seen) != 3 {
		t.Errorf("requests = %v, want 3 hops", *seen)
	}
}

func TestFetchRedirectFailures(t *testing.T) {
	t.Run("missing location", func(t *testing.T) {
		stubTransport(t, func(r *http.Request) (*http.Response, error) {
			return respond(r, http.StatusFound, "", ""), nil
		})
		_, err := Fetch(context.Background(), publicBase+"/", 0)
		if err == nil || !strings.Contains(err.Error(), "missing Location") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("loop is capped", func(t *testing.T) {
		seen := stubTransport(t, func(r *http.Request) (*http.Response, error) {
			return respond(r, http.StatusFound, "", "", "Location", "/loop"), nil
		})
		_, err := Fetch(context.Background(), publicBase+"/loop", 0)
		if err == nil || !strings.Contains(err.Error(), "redirect loop") {
			t.Fatalf("err = %v", err)
		}
		if len(*seen) != maxRedirects+1 {
			t.Errorf("requests = %d, want %d", len(*seen), maxRedirects+1)
		}
	})

	t.Run("unparseable location", func(t *testing.T) {
		// net/http rejects the Location before CheckRedirect runs, so this
		// surfaces as a fetch error rather than Fetch's own "bad redirect".
		seen := stubTransport(t, func(r *http.Request) (*http.Response, error) {
			return respond(r, http.StatusFound, "", "", "Location", "http://[::1"), nil
		})
		if _, err := Fetch(context.Background(), publicBase+"/", 0); err == nil {
			t.Fatal("expected error for unparseable Location")
		}
		if len(*seen) != 1 {
			t.Errorf("requests = %v", *seen)
		}
	})

	t.Run("redirect to file scheme", func(t *testing.T) {
		seen := stubTransport(t, func(r *http.Request) (*http.Response, error) {
			return respond(r, http.StatusFound, "", "", "Location", "file:///etc/passwd"), nil
		})
		if _, err := Fetch(context.Background(), publicBase+"/", 0); err == nil {
			t.Fatal("redirect to file:// must fail")
		}
		if len(*seen) != 1 {
			t.Errorf("requests = %v", *seen)
		}
	})
}

func TestFetchResponseErrors(t *testing.T) {
	tests := []struct {
		name    string
		fn      roundTripFunc
		wantErr string
	}{
		{"404", func(r *http.Request) (*http.Response, error) {
			return respond(r, http.StatusNotFound, "text/html", "<p>nope</p>"), nil
		}, "HTTP 404"},
		{"500", func(r *http.Request) (*http.Response, error) {
			return respond(r, http.StatusInternalServerError, "", "boom"), nil
		}, "HTTP 500"},
		{"empty body", func(r *http.Request) (*http.Response, error) {
			return respond(r, http.StatusOK, "text/plain", ""), nil
		}, "empty response"},
		{"transport error", func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("connection reset")
		}, "connection reset"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubTransport(t, tc.fn)
			_, err := Fetch(context.Background(), publicBase+"/x", 0)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestFetchContentTypeHandling(t *testing.T) {
	const page = "<html><head><style>p{color:red}</style><script>alert(1)</script></head>" +
		"<body><p>Hello &amp; welcome</p><div>second</div></body></html>"
	tests := []struct {
		name, ctype, body string
		want, notWant     []string
	}{
		{"html", "text/html; charset=utf-8", page, []string{"Hello & welcome\nsecond"}, []string{"alert", "color:red", "<p>"}},
		{"xhtml", "application/xhtml+xml", page, []string{"Hello & welcome"}, []string{"<body>"}},
		{"sniffed markup without content type", "", page, []string{"Hello & welcome"}, []string{"<html>"}},
		{"plain text keeps markup", "text/plain", "<b>raw</b> &amp;", []string{"<b>raw</b> &amp;"}, nil},
		{"json untouched", "application/json", `{"a":"<b>"}`, []string{`{"a":"<b>"}`}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubTransport(t, func(r *http.Request) (*http.Response, error) {
				return respond(r, http.StatusOK, tc.ctype, tc.body), nil
			})
			out, err := Fetch(context.Background(), publicBase+"/page", 0)
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("output %q missing %q", out, w)
				}
			}
			for _, nw := range tc.notWant {
				if strings.Contains(out, nw) {
					t.Errorf("output %q should not contain %q", out, nw)
				}
			}
		})
	}
}

func TestFetchTruncation(t *testing.T) {
	const suffix = "\n… (truncated)"
	tests := []struct {
		name            string
		max, body, kept int
		trunc           bool
	}{
		{"under limit", 10, 10, 10, false},
		{"explicit limit", 10, 100, 10, true},
		{"default limit", 0, defaultMaxChars + 1, defaultMaxChars, true},
		{"negative uses default", -5, defaultMaxChars + 1, defaultMaxChars, true},
		{"clamped to 50000", 100000, 60000, 50000, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.Repeat("a", tc.body)
			stubTransport(t, func(r *http.Request) (*http.Response, error) {
				return respond(r, http.StatusOK, "text/plain", body), nil
			})
			out, err := Fetch(context.Background(), publicBase+"/big", tc.max)
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			idx := strings.Index(out, "\n\n")
			if idx < 0 {
				t.Fatalf("no header separator in output")
			}
			got := out[idx+2:]
			want := strings.Repeat("a", tc.kept)
			if tc.trunc {
				want += suffix
			}
			if got != want {
				t.Errorf("body len = %d (truncated=%v), want kept=%d truncated=%v",
					len(got), strings.HasSuffix(got, suffix), tc.kept, tc.trunc)
			}
		})
	}
}

func TestFetchHonoursCanceledContext(t *testing.T) {
	stubTransport(t, func(r *http.Request) (*http.Response, error) {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		return respond(r, http.StatusOK, "text/plain", "late"), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Fetch(ctx, publicBase+"/", 0); err == nil {
		t.Fatal("expected error for canceled context")
	}
}

func TestHTMLToText(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"paragraphs", "<p>one</p><p>two</p>", "one\ntwo"},
		{"br variants", "a<br>b<br/>c<br />d", "a\nb\nc\nd"},
		{"divs", "<div>x</div><div>y</div>", "x\ny"},
		{"uppercase script", `<SCRIPT type="text/javascript">evil()</SCRIPT>ok`, "ok"},
		{"multiline script", "<script>\nvar a = 1;\n</script>after", "after"},
		{"style", "<style media=\"x\">.a{b:c}</style>visible", "visible"},
		{"entities", "&lt;tag&gt; &amp; &nbsp;x", "<tag> &  x"},
		{"blank lines trimmed", "   \n\n  <span> spaced </span>  \n\n", "spaced"},
		{"nested tags", `<a href="/x"><b>bold</b> link</a>`, "bold link"},
		{"empty", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := htmlToText(tc.in); got != tc.want {
				t.Errorf("htmlToText(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestTruncateRunes(t *testing.T) {
	tests := []struct {
		in   string
		max  int
		want string
	}{
		{"abc", 5, "abc"},
		{"abc", 3, "abc"},
		{"abcdef", 3, "abc"},
		{"héllo", 3, "hél"},
		{"日本語テキスト", 2, "日本"},
		{"", 0, ""},
	}
	for _, tc := range tests {
		if got := truncateRunes(tc.in, tc.max); got != tc.want {
			t.Errorf("truncateRunes(%q, %d) = %q, want %q", tc.in, tc.max, got, tc.want)
		}
	}
}

// ddgFixture mimics the structure of html.duckduckgo.com/html/ results.
const ddgFixture = `<!DOCTYPE html><html><body>
<div class="result results_links results_links_deep web-result">
  <h2 class="result__title">
    <a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fgo.dev%2Fdoc%2F&amp;rut=abc">The <b>Go</b> Programming
      Language</a>
  </h2>
  <a class="result__snippet" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fgo.dev%2Fdoc%2F">Documentation for <b>Go</b> &amp; its &quot;tools&quot;.</a>
</div>
<div class="result">
  <h2 class="result__title"><a rel="nofollow" class="result__a" href="https://pkg.go.dev/net/http">http package - net/http</a></h2>
  <a class="result__snippet" href="https://pkg.go.dev/net/http">Package http provides HTTP client &lt;and&gt; server.</a>
</div>
<div class="result">
  <h2 class="result__title"><a rel="nofollow" class="result__a" href="https://example.org/third">Third</a></h2>
</div>
</body></html>`

func TestParseDDGResults(t *testing.T) {
	got := parseDDGResults(ddgFixture, 10)
	want := []SearchResult{
		{Title: "The Go Programming Language", URL: "https://go.dev/doc/", Snippet: `Documentation for Go & its "tools".`},
		{Title: "http package - net/http", URL: "https://pkg.go.dev/net/http", Snippet: "Package http provides HTTP client <and> server."},
		{Title: "Third", URL: "https://example.org/third", Snippet: ""},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d results, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("result %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	if limited := parseDDGResults(ddgFixture, 2); len(limited) != 2 {
		t.Errorf("max=2 returned %d results", len(limited))
	}
	if none := parseDDGResults("<html><body>No results.</body></html>", 5); none != nil {
		t.Errorf("expected nil for page without results, got %+v", none)
	}
}

func TestDecodeDDGURL(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"//duckduckgo.com/l/?uddg=https%3A%2F%2Fgo.dev%2Fdoc%2F&rut=x", "https://go.dev/doc/"},
		{"https://duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2F%3Fq%3D1", "https://example.com/?q=1"},
		{"https://example.com/page", "https://example.com/page"},
		{"  https://example.com/x  ", "https://example.com/x"},
		{"//example.com/a", "https://example.com/a"},
		{"//duckduckgo.com/l/?foo=1&uddg=", "https://duckduckgo.com/l/?foo=1&uddg="},
	}
	for _, tc := range tests {
		if got := decodeDDGURL(tc.in); got != tc.want {
			t.Errorf("decodeDDGURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestStripTags(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"<b>bold</b> text", "bold text"},
		{"a &amp; b &lt;c&gt; &quot;d&quot;", `a & b <c> "d"`},
		{"  lots\n\tof   whitespace  ", "lots of whitespace"},
		{"", ""},
	}
	for _, tc := range tests {
		if got := stripTags(tc.in); got != tc.want {
			t.Errorf("stripTags(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSearchSendsFormAndFormatsResults(t *testing.T) {
	seen := stubTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		if r.URL.Host != "html.duckduckgo.com" {
			t.Errorf("host = %s", r.URL.Host)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
			t.Errorf("content-type = %q", ct)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		if q := r.PostForm.Get("q"); q != "golang http" {
			t.Errorf("q = %q", q)
		}
		return respond(r, http.StatusOK, "text/html", ddgFixture), nil
	})

	out, err := Search(context.Background(), "  golang http  ", 0)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(*seen) != 1 {
		t.Errorf("requests = %v", *seen)
	}
	for _, want := range []string{
		`Search results for "golang http":`,
		"1. The Go Programming Language\n   https://go.dev/doc/\n   Documentation for Go & its \"tools\".",
		"2. http package - net/http\n   https://pkg.go.dev/net/http",
		"3. Third\n   https://example.org/third",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if out != strings.TrimSpace(out) {
		t.Errorf("output should be trimmed: %q", out)
	}
}

func TestSearchMaxResultsClamp(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= 25; i++ {
		fmt.Fprintf(&sb, `<a class="result__a" href="https://example.com/%d">R%d</a><a class="result__snippet" href="#">S%d</a>`+"\n", i, i, i)
	}
	page := sb.String()
	tests := []struct {
		limit        int
		last, absent string
	}{
		{0, "8. R8\n", "9. R9\n"},
		{-1, "8. R8\n", "9. R9\n"},
		{3, "3. R3\n", "4. R4\n"},
		{100, "20. R20\n", "21. R21\n"},
	}
	for _, tc := range tests {
		t.Run(fmt.Sprint(tc.limit), func(t *testing.T) {
			stubTransport(t, func(r *http.Request) (*http.Response, error) {
				return respond(r, http.StatusOK, "text/html", page), nil
			})
			out, err := Search(context.Background(), "q", tc.limit)
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			if !strings.Contains(out, tc.last) {
				t.Errorf("missing %q", tc.last)
			}
			if strings.Contains(out, tc.absent) {
				t.Errorf("unexpected %q", tc.absent)
			}
		})
	}
}

func TestSearchErrors(t *testing.T) {
	t.Run("empty query", func(t *testing.T) {
		seen := failTransport(t)
		if _, err := Search(context.Background(), "  ", 5); err == nil || !strings.Contains(err.Error(), "empty search query") {
			t.Fatalf("err = %v", err)
		}
		if len(*seen) != 0 {
			t.Errorf("no request expected, got %v", *seen)
		}
	})

	tests := []struct {
		name    string
		fn      roundTripFunc
		wantErr string
	}{
		{"transport error", func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("dial failed")
		}, "search request"},
		{"empty body", func(r *http.Request) (*http.Response, error) {
			return respond(r, http.StatusOK, "text/html", ""), nil
		}, "empty response"},
		{"no results", func(r *http.Request) (*http.Response, error) {
			return respond(r, http.StatusOK, "text/html", "<html><body>No results.</body></html>"), nil
		}, "no results"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubTransport(t, tc.fn)
			_, err := Search(context.Background(), "anything", 5)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

// Regression: the dialer must re-check the connected IP so a hostname that
// resolves to a public address during validation and then rebinds to a private
// one is still refused.
func TestGuardedTransportRefusesPrivateDial(t *testing.T) {
	tr := guardedTransport()
	if tr == nil {
		t.Skip("default transport replaced")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no loopback listener")
	}
	defer ln.Close()
	req, _ := http.NewRequest(http.MethodGet, "http://"+ln.Addr().String()+"/", nil)
	_, err = tr.RoundTrip(req)
	if err == nil || !strings.Contains(err.Error(), "refusing to connect") {
		t.Fatalf("err = %v, want SSRF refusal", err)
	}
	if tr.Proxy != nil {
		t.Error("guarded transport must not route through a proxy")
	}
}

func TestFetchTruncationCountsRunes(t *testing.T) {
	body := strings.Repeat("中", 10)
	stubTransport(t, func(r *http.Request) (*http.Response, error) {
		return respond(r, http.StatusOK, "text/plain", body), nil
	})
	out, err := Fetch(context.Background(), publicBase+"/cjk", 10)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "truncated") || !strings.Contains(out, "(10 chars)") {
		t.Fatalf("10 runes within a 10-char limit must not be truncated: %q", out)
	}
}

func TestDecodeDDGURLDecodesOnce(t *testing.T) {
	got := decodeDDGURL("//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fa%2520b%3Fq%3Dx%2By")
	if want := "https://example.com/a%20b?q=x+y"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestParseDDGResultsPairsSnippetsPerResult(t *testing.T) {
	html := `<a class="result__a" href="https://a.example">A</a>
<a class="result__a" href="https://b.example">B</a><a class="result__snippet" href="#">snippet B</a>`
	res := parseDDGResults(html, 10)
	if len(res) != 2 {
		t.Fatalf("results = %+v", res)
	}
	if res[0].Snippet != "" || res[1].Snippet != "snippet B" {
		t.Fatalf("snippets misaligned: %+v", res)
	}
}

func TestHTMLToTextEntityOrderAndBreaks(t *testing.T) {
	got := htmlToText("a<BR>b<Br />&amp;lt;tag&amp;gt; &quot;q&quot;")
	if want := "a\nb\n&lt;tag&gt; \"q\""; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := stripTags("&amp;lt;x&amp;gt;"); got != "&lt;x&gt;" {
		t.Fatalf("stripTags = %q", got)
	}
}

func TestSearchRejectsHTTPError(t *testing.T) {
	stubTransport(t, func(r *http.Request) (*http.Response, error) {
		return respond(r, http.StatusTooManyRequests, "text/html", `<a class="result__a" href="https://x">X</a>`), nil
	})
	if _, err := Search(context.Background(), "q", 5); err == nil || !strings.Contains(err.Error(), "HTTP 429") {
		t.Fatalf("err = %v", err)
	}
}
