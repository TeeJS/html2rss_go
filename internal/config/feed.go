package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// SourceType identifies how a Feed gets its content.
type SourceType string

const (
	SourceRSSProxy SourceType = "rss_proxy" // fetch + re-emit upstream RSS/Atom as RSS 2.0
	SourceScrape   SourceType = "scrape"    // V2: scrape HTML with CSS selectors
)

// Feed is the on-disk YAML config for one feed.
type Feed struct {
	Slug       string     `yaml:"slug"`
	Title      string     `yaml:"title"`
	PageURL    string     `yaml:"page_url"`
	SourceType SourceType `yaml:"source_type"`
	SourceURL  string     `yaml:"source_url,omitempty"` // rss_proxy: upstream feed URL
	Selectors  *Selectors `yaml:"selectors,omitempty"`  // scrape: CSS selectors
	TTL        Duration   `yaml:"ttl,omitempty"`
	CreatedAt  time.Time  `yaml:"created_at"`
}

// Selectors describes how to extract feed items from an HTML page when
// SourceType == SourceScrape. Item is required; the rest are optional and
// applied relative to each matched Item element.
type Selectors struct {
	Item        string `yaml:"item"`
	Title       string `yaml:"title,omitempty"`
	Link        string `yaml:"link,omitempty"`        // element whose href is the link
	Description string `yaml:"description,omitempty"`
	Date        string `yaml:"date,omitempty"`
	DateAttr    string `yaml:"date_attr,omitempty"`   // attr to read on the Date element (e.g. "datetime")
}

// Duration is a YAML-friendly wrapper around time.Duration ("30m", "2h").
type Duration time.Duration

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}
	if s == "" {
		*d = 0
		return nil
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) MarshalYAML() (any, error) {
	if d == 0 {
		return "", nil
	}
	return time.Duration(d).String(), nil
}

// Store persists Feeds as one YAML file per feed under a directory.
type Store struct {
	dir string
	mu  sync.RWMutex
}

func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create feeds dir %q: %w", dir, err)
	}
	return &Store{dir: dir}, nil
}

var slugRE = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$`)

func ValidateSlug(s string) error {
	if !slugRE.MatchString(s) {
		return errors.New("slug must be 1-64 chars of lowercase letters, digits, or hyphens (no leading/trailing hyphen)")
	}
	return nil
}

// Slugify converts arbitrary text into a slug that satisfies ValidateSlug,
// or returns "" if no valid slug can be produced.
func Slugify(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	lastHyphen := true
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastHyphen = false
		default:
			if !lastHyphen {
				b.WriteByte('-')
				lastHyphen = true
			}
		}
	}
	out := strings.TrimRight(b.String(), "-")
	if len(out) > 64 {
		out = strings.TrimRight(out[:64], "-")
	}
	return out
}

func (s *Store) path(slug string) string {
	return filepath.Join(s.dir, slug+".yml")
}

func (s *Store) Save(f *Feed) error {
	if err := ValidateSlug(f.Slug); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := yaml.Marshal(f)
	if err != nil {
		return err
	}
	tmp := s.path(f.Slug) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path(f.Slug))
}

func (s *Store) Load(slug string) (*Feed, error) {
	if err := ValidateSlug(slug); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadLocked(slug)
}

func (s *Store) loadLocked(slug string) (*Feed, error) {
	data, err := os.ReadFile(s.path(slug))
	if err != nil {
		return nil, err
	}
	f := &Feed{}
	if err := yaml.Unmarshal(data, f); err != nil {
		return nil, fmt.Errorf("parse %s: %w", slug, err)
	}
	return f, nil
}

func (s *Store) Delete(slug string) error {
	if err := ValidateSlug(slug); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(s.path(slug))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (s *Store) Exists(slug string) bool {
	if err := ValidateSlug(slug); err != nil {
		return false
	}
	_, err := os.Stat(s.path(slug))
	return err == nil
}

func (s *Store) List() ([]*Feed, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	out := make([]*Feed, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yml") {
			continue
		}
		slug := strings.TrimSuffix(e.Name(), ".yml")
		f, err := s.loadLocked(slug)
		if err != nil {
			continue // skip malformed files; UI surfaces nothing
		}
		out = append(out, f)
	}
	return out, nil
}
