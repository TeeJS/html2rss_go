package cache

import (
	"sync"
	"time"
)

// Entry is a cached response body for one feed.
type Entry struct {
	Data        []byte
	ContentType string
	StoredAt    time.Time
	ExpiresAt   time.Time
}

// Cache is a simple in-memory TTL cache keyed by feed slug. Safe for concurrent use.
type Cache struct {
	mu         sync.RWMutex
	items      map[string]*Entry
	defaultTTL time.Duration
}

func New(defaultTTL time.Duration) *Cache {
	return &Cache{items: make(map[string]*Entry), defaultTTL: defaultTTL}
}

func (c *Cache) Get(key string) (*Entry, bool) {
	c.mu.RLock()
	e, ok := c.items[key]
	c.mu.RUnlock()
	if !ok || time.Now().After(e.ExpiresAt) {
		return nil, false
	}
	return e, true
}

func (c *Cache) Set(key string, data []byte, contentType string, ttl time.Duration) {
	if ttl <= 0 {
		ttl = c.defaultTTL
	}
	now := time.Now()
	c.mu.Lock()
	c.items[key] = &Entry{
		Data: data, ContentType: contentType,
		StoredAt: now, ExpiresAt: now.Add(ttl),
	}
	c.mu.Unlock()
}

func (c *Cache) Invalidate(key string) {
	c.mu.Lock()
	delete(c.items, key)
	c.mu.Unlock()
}
