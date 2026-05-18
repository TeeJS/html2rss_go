package scrape

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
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
		it.Title = cleanText(findSel(node, sel.Title).First().Text())
	} else {
		// fall back to the matched element's own text (truncated)
		it.Title = cleanText(node.Text())
		if len(it.Title) > 200 {
			it.Title = it.Title[:200] + "…"
		}
	}

	var linkSel *goquery.Selection
	if sel.Link != "" {
		linkSel = findSel(node, sel.Link).First()
	} else {
		linkSel = node.Find("a").First()
	}
	if href, ok := linkSel.Attr("href"); ok {
		if abs, err := absoluteURL(base, href); err == nil {
			it.Link = abs
		}
	}

	if sel.Description != "" {
		it.Description = cleanText(findSel(node, sel.Description).First().Text())
	}

	if sel.Date != "" {
		target := findSel(node, sel.Date).First()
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

// findSel matches descendants of node by default, but if sel starts with
// ">" it restricts to direct children only (using ChildrenFiltered).
// Useful when a tag would otherwise pick up nested duplicates (e.g. <p>
// inside <time> shadowing the article-level <p>).
func findSel(node *goquery.Selection, sel string) *goquery.Selection {
	sel = strings.TrimSpace(sel)
	if strings.HasPrefix(sel, ">") {
		rest := strings.TrimSpace(sel[1:])
		if rest == "" {
			return node.Children()
		}
		return node.ChildrenFiltered(rest)
	}
	return node.Find(sel)
}

// dateFormats covers common explicit-year patterns. Order doesn't matter
// for correctness; first match wins.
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
	"Jan 2, 2006 3:04 PM",
	"January 2, 2006 3:04 PM",
	"2 Jan 2006",
	"02 Jan 2006",
	"2006/01/02",
}

// dateFormatsNoYear handles patterns where the year is implicit (common on
// news listing pages). After parsing, the current year is filled in; if
// that produces a future date by more than a day, we swing back a year.
var dateFormatsNoYear = []string{
	"Jan 2 3:04 PM",
	"January 2 3:04 PM",
	"Jan 2 3:04PM",
	"Jan 2 15:04",
	"January 2 15:04",
	"Jan 2",
	"January 2",
	"01/02 15:04",
	"01/02",
	"1/2 15:04",
	"1/2",
}

var (
	ampmRe = regexp.MustCompile(`(?i)\b([ap])\.\s*m\.?`)
	dashRe = regexp.MustCompile(`\s+[\p{Pd}]\s+`)
)

// normalizeDateString cleans up common cosmetic irregularities so the
// layouts above have a fighting chance: "a.m."/"p.m." (with dots) → AM/PM;
// any kind of dash separator with surrounding spaces → single space;
// trailing pipe / dash / colon / bullet junk trimmed.
func normalizeDateString(s string) string {
	s = ampmRe.ReplaceAllStringFunc(s, func(m string) string {
		if strings.ToLower(m)[:1] == "a" {
			return "AM"
		}
		return "PM"
	})
	s = dashRe.ReplaceAllString(s, " ")
	s = strings.Trim(s, " |-:•·")
	return strings.TrimSpace(s)
}

func parseDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	candidates := []string{s}
	if norm := normalizeDateString(s); norm != s && norm != "" {
		candidates = append(candidates, norm)
	}

	now := time.Now()
	for _, c := range candidates {
		if t, ok := tryFormats(c, dateFormats); ok {
			return t, true
		}
		if t, ok := tryFormats(c, dateFormatsNoYear); ok {
			t = time.Date(now.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
			if t.After(now.Add(24 * time.Hour)) {
				t = t.AddDate(-1, 0, 0)
			}
			return t, true
		}
	}
	return time.Time{}, false
}

func tryFormats(s string, layouts []string) (time.Time, bool) {
	for _, layout := range layouts {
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
