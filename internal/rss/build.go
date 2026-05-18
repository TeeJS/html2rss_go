package rss

import (
	"fmt"
	"time"

	"github.com/gorilla/feeds"

	"github.com/TeeJS/html2rss_go/internal/scrape"
)

// BuildFromScrape produces RSS 2.0 XML from scraped items.
// title and pageURL are the channel-level metadata.
func BuildFromScrape(items []scrape.Item, title, pageURL, description string) ([]byte, error) {
	rss := &feeds.Feed{
		Title:       title,
		Link:        &feeds.Link{Href: pageURL},
		Description: description,
		Created:     time.Now(),
	}
	for _, it := range items {
		item := &feeds.Item{
			Title:       it.Title,
			Link:        &feeds.Link{Href: it.Link},
			Description: it.Description,
			Id:          it.Link, // GUID = link absent a better identifier
		}
		if it.HasDate {
			item.Created = it.Date
		}
		rss.Items = append(rss.Items, item)
	}
	out, err := rss.ToRss()
	if err != nil {
		return nil, fmt.Errorf("serialize rss: %w", err)
	}
	return []byte(out), nil
}
