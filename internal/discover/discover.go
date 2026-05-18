package discover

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
)

const (
	defaultTimeout = 30 * time.Second
	userAgent      = "html2rss-go/0.1 (+https://github.com/TeeJS/html2rss_go)"
	maxBody        = 5 * 1024 * 1024
)

var httpClient = &http.Client{Timeout: defaultTimeout}

// Result is what auto-discovery returns for a page URL.
type Result struct {
	PageURL string
	Title   string
	RSSURL  string // empty if no feed link found (V2: heuristic + manual selectors)
}

// Discover fetches pageURL and looks for hints to build a feed.
// V1 scope: just looks for <link rel="alternate" type="application/rss+xml"> (or atom+xml).
func Discover(ctx context.Context, pageURL string) (*Result, error) {
	u, err := url.Parse(pageURL)
	if err != nil {
		return nil, fmt.Errorf("parse url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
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

	res := &Result{PageURL: pageURL}
	res.Title = strings.TrimSpace(doc.Find("title").First().Text())
	if og := strings.TrimSpace(doc.Find(`meta[property="og:site_name"]`).AttrOr("content", "")); og != "" {
		res.Title = og
	}

	doc.Find(`link[rel~="alternate"]`).EachWithBreak(func(_ int, sel *goquery.Selection) bool {
		typ := strings.ToLower(strings.TrimSpace(sel.AttrOr("type", "")))
		if typ != "application/rss+xml" && typ != "application/atom+xml" {
			return true
		}
		href, ok := sel.Attr("href")
		if !ok || strings.TrimSpace(href) == "" {
			return true
		}
		abs, err := absoluteURL(u, href)
		if err != nil {
			return true
		}
		res.RSSURL = abs
		return false
	})

	return res, nil
}

func absoluteURL(base *url.URL, href string) (string, error) {
	ref, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return "", err
	}
	return base.ResolveReference(ref).String(), nil
}
