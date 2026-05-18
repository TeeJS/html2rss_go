package scrape

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/TeeJS/html2rss_go/internal/config"
)

const (
	defaultTimeout = 30 * time.Second
	userAgent      = "html2rss-go/0.1 (+https://github.com/TeeJS/html2rss_go)"
	maxBody        = 5 * 1024 * 1024
)

var httpClient = &http.Client{Timeout: defaultTimeout}

// Item is one extracted feed entry.
type Item struct {
	Title       string
	Link        string
	Description string
	Date        time.Time
	HasDate     bool
}

// Scrape fetches pageURL and applies sel.Item then per-item sub-selectors.
// Items with neither a title nor a link are dropped (likely false matches).
func Scrape(ctx context.Context, pageURL string, sel *config.Selectors) ([]Item, error) {
	if sel == nil || strings.TrimSpace(sel.Item) == "" {
		return nil, errors.New("selectors.item is required")
	}
	base, err := url.Parse(pageURL)
	if err != nil {
		return nil, fmt.Errorf("parse url: %w", err)
	}
	if base.Scheme != "http" && base.Scheme != "https" {
		return nil, errors.New("url must be http or https")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.5")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("fetch %s: status %d", pageURL, resp.StatusCode)
	}

	doc, err := goquery.NewDocumentFromReader(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("parse html: %w", err)
	}

	var items []Item
	doc.Find(sel.Item).Each(func(_ int, node *goquery.Selection) {
		it := extractItem(node, sel, base)
		if it.Title == "" && it.Link == "" {
			return
		}
		items = append(items, it)
	})
	return items, nil
}

func extractItem(node *goquery.Selection, sel *config.Selectors, base *url.URL) Item {
	var it Item

	if sel.Title != "" {
		it.Title = cleanText(node.Find(sel.Title).First().Text())
	} else {
		// fall back to the matched element's own text (truncated)
		it.Title = cleanText(node.Text())
		if len(it.Title) > 200 {
			it.Title = it.Title[:200] + "…"
		}
	}

	linkSel := node
	if sel.Link != "" {
		linkSel = node.Find(sel.Link).First()
	} else {
		linkSel = node.Find("a").First()
	}
	if href, ok := linkSel.Attr("href"); ok {
		if abs, err := absoluteURL(base, href); err == nil {
			it.Link = abs
		}
	}

	if sel.Description != "" {
		it.Description = cleanText(node.Find(sel.Description).First().Text())
	}

	if sel.Date != "" {
		target := node.Find(sel.Date).First()
		var dateStr string
		if sel.DateAttr != "" {
			if attr, ok := target.Attr(sel.DateAttr); ok {
				dateStr = strings.TrimSpace(attr)
			}
		}
		if dateStr == "" {
			dateStr = cleanText(target.Text())
		}
		if t, ok := parseDate(dateStr); ok {
			it.Date = t
			it.HasDate = true
		}
	}

	return it
}

// dateFormats covers most common patterns seen in the wild. Order doesn't
// matter for correctness; first match wins.
var dateFormats = []string{
	time.RFC3339,
	time.RFC3339Nano,
	"2006-01-02T15:04:05Z",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02",
	time.RFC1123,
	time.RFC1123Z,
	time.RFC822,
	time.RFC822Z,
	"Mon, 02 Jan 2006 15:04:05 MST",
	"Jan 2, 2006",
	"January 2, 2006",
	"2 Jan 2006",
	"02 Jan 2006",
	"2006/01/02",
}

func parseDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range dateFormats {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func cleanText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func absoluteURL(base *url.URL, href string) (string, error) {
	ref, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return "", err
	}
	return base.ResolveReference(ref).String(), nil
}
