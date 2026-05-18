package rss

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/feeds"
	"github.com/mmcdole/gofeed"
)

const (
	fetchTimeout = 30 * time.Second
	userAgent    = "html2rss-go/0.1 (+https://github.com/TeeJS/html2rss_go)"
	maxBody      = 10 * 1024 * 1024
)

var client = &http.Client{Timeout: fetchTimeout}

// FetchAndConvert pulls an upstream RSS/Atom feed and re-emits it as RSS 2.0 XML.
// title and pageURL override the channel title/link if non-empty.
func FetchAndConvert(ctx context.Context, upstreamURL, title, pageURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, upstreamURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml;q=0.9, */*;q=0.5")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch upstream: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("upstream %s: status %d", upstreamURL, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}

	parsed, err := gofeed.NewParser().ParseString(string(body))
	if err != nil {
		return nil, fmt.Errorf("parse upstream feed: %w", err)
	}

	out := &feeds.Feed{
		Title:       firstNonEmpty(title, parsed.Title),
		Link:        &feeds.Link{Href: firstNonEmpty(pageURL, parsed.Link)},
		Description: parsed.Description,
		Created:     time.Now(),
	}
	if parsed.UpdatedParsed != nil {
		out.Updated = *parsed.UpdatedParsed
	} else if parsed.PublishedParsed != nil {
		out.Updated = *parsed.PublishedParsed
	}

	for _, it := range parsed.Items {
		item := &feeds.Item{
			Title:       it.Title,
			Link:        &feeds.Link{Href: it.Link},
			Description: firstNonEmpty(it.Description, it.Content),
			Id:          firstNonEmpty(it.GUID, it.Link),
		}
		switch {
		case it.PublishedParsed != nil:
			item.Created = *it.PublishedParsed
		case it.UpdatedParsed != nil:
			item.Created = *it.UpdatedParsed
		}
		if it.Author != nil {
			item.Author = &feeds.Author{Name: it.Author.Name, Email: it.Author.Email}
		}
		out.Items = append(out.Items, item)
	}

	rssXML, err := out.ToRss()
	if err != nil {
		return nil, fmt.Errorf("serialize rss: %w", err)
	}
	return []byte(rssXML), nil
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
