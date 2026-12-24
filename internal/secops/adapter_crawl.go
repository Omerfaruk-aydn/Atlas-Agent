package secops

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const (
	crawlMaxDepth    = 2
	crawlMaxPages    = 40
	crawlMaxFindings = 80
	crawlMaxBody     = 256 << 10
)

type crawlAdapter struct {
	client *http.Client
}

func (crawlAdapter) Info() ToolInfo {
	return ToolInfo{
		ID:          "crawl",
		Name:        "Atlas Crawl",
		Description: "Built-in bounded same-origin crawler without external binaries: follows links, scripts, images and form actions to depth 2 (max 40 pages) and records discovered URLs.",
		Category:    "web",
		Binary:      "built-in",
		Active:      true,
		Native:      true,
	}
}

// SupportsRequestHeaders reports that crawl applies custom headers and cookies.
func (crawlAdapter) SupportsRequestHeaders() bool { return true }

func (crawlAdapter) BuildArgs(Request, string) ([]string, error) { return nil, nil }

func (crawlAdapter) Parse(context.Context, Request, string, []byte, []byte) (Result, error) {
	return Result{}, fmt.Errorf("crawl is a built-in adapter and does not accept command output")
}

type crawlItem struct {
	url   string
	depth int
}

func (a crawlAdapter) Execute(ctx context.Context, req Request, authorize func(string) error) (Result, error) {
	start, err := webStartURL(req.Target)
	if err != nil {
		return Result{}, err
	}
	start.Fragment = ""
	origin := strings.ToLower(start.Scheme + "://" + start.Host)
	client := webHTTPClient(a.client, false)
	var (
		result      Result
		queue       = []crawlItem{{url: start.String(), depth: 0}}
		visited     = map[string]bool{}
		seenFinding = map[string]bool{}
		pages       = 0
		startOK     = false
		rateDelay   time.Duration
	)
	if req.RateLimit > 0 {
		rateDelay = time.Second / time.Duration(req.RateLimit)
		if rateDelay < time.Millisecond {
			rateDelay = time.Millisecond
		}
	}
	addFinding := func(pageURL string, status int, title, source string) {
		if seenFinding[pageURL] || len(result.Findings) >= crawlMaxFindings {
			return
		}
		seenFinding[pageURL] = true
		records := map[string]any{"url": pageURL, "status": status, "title": title, "source": source, "host": start.Hostname()}
		excerpt, _ := json.MarshalIndent(records, "", "  ")
		ev := newEvidence("crawl-url", "crawl", "Crawled URL "+pageURL, string(excerpt))
		result.Evidence = append(result.Evidence, ev)
		result.Findings = append(result.Findings, Finding{
			Title:       "Discovered URL",
			Severity:    SeverityInfo,
			Status:      StatusUnconfirmed,
			Category:    "asset",
			Tool:        "crawl",
			Template:    "crawl:url",
			Target:      req.Target,
			MatchedAt:   pageURL,
			Description: fmt.Sprintf("URL %s responded with HTTP %d during bounded same-origin crawling.", pageURL, status),
			Tags:        []string{"crawl", "url", "asset"},
			EvidenceIDs: []string{ev.ID},
		})
	}
	for len(queue) > 0 && pages < crawlMaxPages && len(result.Findings) < crawlMaxFindings {
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		item := queue[0]
		queue = queue[1:]
		if visited[item.url] {
			continue
		}
		visited[item.url] = true
		if authorize != nil {
			if err := authorize(item.url); err != nil {
				if pages == 0 {
					return Result{}, err
				}
				continue
			}
		}
		if rateDelay > 0 && pages > 0 {
			timer := time.NewTimer(rateDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return Result{}, ctx.Err()
			case <-timer.C:
			}
		}
		httpReq, reqErr := newWebRequest(ctx, http.MethodGet, item.url, req)
		if reqErr != nil {
			if pages == 0 {
				return Result{}, reqErr
			}
			continue
		}
		pages++
		resp, doErr := client.Do(httpReq)
		if doErr != nil {
			if pages == 1 && !startOK {
				return Result{}, fmt.Errorf("request %s: %w", RedactSecrets(item.url), doErr)
			}
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, crawlMaxBody))
		_ = resp.Body.Close()
		if readErr != nil && pages == 1 && !startOK {
			return Result{}, fmt.Errorf("reading %s: %w", RedactSecrets(item.url), readErr)
		}
		if item.depth == 0 {
			startOK = true
		}
		doc, _ := html.Parse(strings.NewReader(string(body)))
		title := strings.TrimSpace(extractHTMLTitle(doc))
		addFinding(item.url, resp.StatusCode, title, "")
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			if location := strings.TrimSpace(resp.Header.Get("Location")); location != "" {
				if next := resolveCrawlURL(item.url, location, origin); next != "" && !visited[next] {
					queue = append(queue, crawlItem{url: next, depth: item.depth})
				}
			}
			continue
		}
		if item.depth >= crawlMaxDepth || doc == nil {
			continue
		}
		if !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "html") && len(body) > 0 {
			// Only parse responses that look like HTML.
			head := strings.ToLower(string(body[:min(len(body), 512)]))
			if !strings.Contains(head, "<html") && !strings.Contains(head, "<!doctype") && !strings.Contains(head, "<a ") && !strings.Contains(head, "<form") {
				continue
			}
		}
		for _, link := range extractCrawlLinks(doc) {
			if len(queue)+pages >= crawlMaxPages*3 {
				break
			}
			next := resolveCrawlURL(item.url, link, origin)
			if next == "" || visited[next] {
				continue
			}
			queue = append(queue, crawlItem{url: next, depth: item.depth + 1})
		}
	}
	if !startOK && len(result.Findings) == 0 {
		return Result{}, fmt.Errorf("crawl could not fetch the start URL")
	}
	return result, nil
}

func extractHTMLTitle(doc *html.Node) string {
	if doc == nil {
		return ""
	}
	var walk func(*html.Node) string
	walk = func(n *html.Node) string {
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "title") {
			var b strings.Builder
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				if child.Type == html.TextNode {
					b.WriteString(child.Data)
				}
			}
			return strings.TrimSpace(b.String())
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			if found := walk(child); found != "" {
				return found
			}
		}
		return ""
	}
	return truncateText(walk(doc), 200)
}

func extractCrawlLinks(doc *html.Node) []string {
	if doc == nil {
		return nil
	}
	var links []string
	seen := map[string]bool{}
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			return
		}
		seen[value] = true
		links = append(links, value)
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			for _, attr := range n.Attr {
				name := strings.ToLower(attr.Key)
				switch strings.ToLower(n.Data) {
				case "a", "link":
					if name == "href" {
						add(attr.Val)
					}
				case "script", "img", "iframe":
					if name == "src" {
						add(attr.Val)
					}
				case "form":
					if name == "action" {
						add(attr.Val)
					}
				}
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(doc)
	return links
}

// resolveCrawlURL resolves raw against base and keeps only http(s) URLs on the
// same origin as the crawl start.
func resolveCrawlURL(baseRaw, raw, origin string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "#") {
		return ""
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "tel:") {
		return ""
	}
	base, err := url.Parse(baseRaw)
	if err != nil {
		return ""
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	resolved := base.ResolveReference(ref)
	if resolved.Scheme != "http" && resolved.Scheme != "https" {
		return ""
	}
	if strings.ToLower(resolved.Scheme+"://"+resolved.Host) != origin {
		return ""
	}
	resolved.Fragment = ""
	if len(resolved.String()) > 2048 {
		return ""
	}
	return resolved.String()
}
