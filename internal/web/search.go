package web

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const searchTimeout = 20 * time.Second

var (
	ddgLinkRe    = regexp.MustCompile(`class="result__a"[^>]*href="([^"]+)"[^>]*>([\s\S]*?)</a>`)
	ddgSnippetRe = regexp.MustCompile(`class="result__snippet"[^>]*>([\s\S]*?)</a>`)
	tagRe        = regexp.MustCompile(`<[^>]+>`)
)

type SearchResult struct {
	Title   string
	URL     string
	Snippet string
}

func Search(ctx context.Context, query string, maxResults int) (string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return "", fmt.Errorf("empty search query")
	}
	if maxResults <= 0 {
		maxResults = 8
	}
	if maxResults > 20 {
		maxResults = 20
	}

	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()

	form := url.Values{"q": {query}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://html.duckduckgo.com/html/", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; OpenTMD/1.0)")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("search request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("search HTTP %d (the search provider may be rate limiting; retry later)", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", fmt.Errorf("read search response: %w", err)
	}
	html := string(body)
	if len(html) == 0 {
		return "", fmt.Errorf("empty response for %q", query)
	}

	results := parseDDGResults(html, maxResults)
	if len(results) == 0 {
		return "", fmt.Errorf("no results for %q", query)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "Search results for %q:\n\n", query)
	for i, r := range results {
		fmt.Fprintf(&sb, "%d. %s\n   %s\n   %s\n\n", i+1, r.Title, r.URL, r.Snippet)
	}
	return strings.TrimSpace(sb.String()), nil
}

func parseDDGResults(html string, max int) []SearchResult {
	links := ddgLinkRe.FindAllStringSubmatchIndex(html, max)
	if len(links) == 0 {
		return nil
	}
	var out []SearchResult
	for i, m := range links {
		if len(m) < 6 {
			continue
		}
		title := stripTags(html[m[4]:m[5]])
		link := decodeDDGURL(html[m[2]:m[3]])
		// Pair each result with the snippet inside its own block so a result
		// without a snippet does not shift the rest.
		end := len(html)
		if i+1 < len(links) {
			end = links[i+1][0]
		}
		snippet := ""
		if sm := ddgSnippetRe.FindStringSubmatch(html[m[1]:end]); len(sm) > 1 {
			snippet = stripTags(sm[1])
		}
		out = append(out, SearchResult{Title: title, URL: link, Snippet: snippet})
	}
	return out
}

func decodeDDGURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	if strings.Contains(raw, "uddg=") {
		if u, err := url.Parse(raw); err == nil {
			// Query().Get already percent-decodes; decoding again would
			// corrupt targets containing %25 or '+'.
			if v := u.Query().Get("uddg"); v != "" {
				return v
			}
		}
	}
	return raw
}

func stripTags(s string) string {
	s = tagRe.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "&lt;", "<")
	s = strings.ReplaceAll(s, "&gt;", ">")
	s = strings.ReplaceAll(s, "&quot;", `"`)
	s = strings.ReplaceAll(s, "&amp;", "&")
	return strings.Join(strings.Fields(s), " ")
}
