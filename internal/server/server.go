package server

import (
	"context"
	"embed"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/TeeJS/html2rss_go/internal/cache"
	"github.com/TeeJS/html2rss_go/internal/config"
	"github.com/TeeJS/html2rss_go/internal/discover"
	"github.com/TeeJS/html2rss_go/internal/rss"
)

//go:embed templates/*.html
var templateFS embed.FS

const defaultCacheTTL = 30 * time.Minute

// Server wires routes onto an *http.ServeMux. It is safe for concurrent use.
type Server struct {
	store     *config.Store
	cache     *cache.Cache
	logger    *slog.Logger
	templates *template.Template
	mux       *http.ServeMux
}

func New(store *config.Store, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	tpls := template.Must(template.ParseFS(templateFS, "templates/*.html"))
	s := &Server{
		store:     store,
		cache:     cache.New(defaultCacheTTL),
		logger:    logger,
		templates: tpls,
		mux:       http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /{$}", s.handleHome)
	s.mux.HandleFunc("POST /feeds/discover", s.handleDiscover)
	s.mux.HandleFunc("POST /feeds", s.handleCreate)
	s.mux.HandleFunc("POST /feeds/{slug}/delete", s.handleDelete)
	s.mux.HandleFunc("GET /feed/{name}", s.handleFeed)
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	feeds, err := s.store.List()
	if err != nil {
		s.serverError(w, "list feeds", err)
		return
	}
	s.render(w, "home.html", map[string]any{"Feeds": feeds})
}

type discoverViewData struct {
	PageURL    string
	Discovered *discover.Result
	Slug       string
	Title      string
	NoRSS      bool
	Error      string
}

func (s *Server) handleDiscover(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.badRequest(w, err.Error())
		return
	}
	pageURL := strings.TrimSpace(r.FormValue("page_url"))
	if pageURL == "" {
		s.badRequest(w, "page_url required")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	result, err := discover.Discover(ctx, pageURL)
	if err != nil {
		s.logger.Info("discover failed", "page_url", pageURL, "err", err)
		s.render(w, "discover.html", &discoverViewData{PageURL: pageURL, Error: err.Error()})
		return
	}

	base := config.Slugify(result.Title)
	if base == "" {
		base = config.Slugify(pageURL)
	}
	slug := base
	i := 2
	for slug != "" && s.store.Exists(slug) {
		slug = fmt.Sprintf("%s-%d", base, i)
		i++
	}

	data := &discoverViewData{
		PageURL:    pageURL,
		Discovered: result,
		Slug:       slug,
		Title:      result.Title,
		NoRSS:      result.RSSURL == "",
	}
	s.render(w, "discover.html", data)
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.badRequest(w, err.Error())
		return
	}
	slug := strings.TrimSpace(r.FormValue("slug"))
	title := strings.TrimSpace(r.FormValue("title"))
	pageURL := strings.TrimSpace(r.FormValue("page_url"))
	sourceURL := strings.TrimSpace(r.FormValue("source_url"))
	if slug == "" || sourceURL == "" {
		s.badRequest(w, "slug and source_url required")
		return
	}
	if err := config.ValidateSlug(slug); err != nil {
		s.badRequest(w, err.Error())
		return
	}
	if s.store.Exists(slug) {
		s.badRequest(w, "slug already exists")
		return
	}
	feed := &config.Feed{
		Slug:       slug,
		Title:      title,
		PageURL:    pageURL,
		SourceType: config.SourceRSSProxy,
		SourceURL:  sourceURL,
		CreatedAt:  time.Now().UTC(),
	}
	if err := s.store.Save(feed); err != nil {
		s.serverError(w, "save feed", err)
		return
	}
	s.logger.Info("feed created", "slug", slug, "source", sourceURL)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := s.store.Delete(slug); err != nil {
		s.serverError(w, "delete feed", err)
		return
	}
	s.cache.Invalidate(slug)
	s.logger.Info("feed deleted", "slug", slug)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleFeed(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	slug, ok := strings.CutSuffix(name, ".xml")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := config.ValidateSlug(slug); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if entry, ok := s.cache.Get(slug); ok {
		w.Header().Set("Content-Type", entry.ContentType)
		w.Header().Set("X-Cache", "HIT")
		_, _ = w.Write(entry.Data)
		return
	}

	feed, err := s.store.Load(slug)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if feed.SourceType != config.SourceRSSProxy {
		http.Error(w, "source type not yet supported (V2)", http.StatusNotImplemented)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	data, err := rss.FetchAndConvert(ctx, feed.SourceURL, feed.Title, feed.PageURL)
	if err != nil {
		s.serverError(w, "fetch upstream", err)
		return
	}

	s.cache.Set(slug, data, "application/rss+xml; charset=utf-8", time.Duration(feed.TTL))
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	w.Header().Set("X-Cache", "MISS")
	_, _ = w.Write(data)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}` + "\n"))
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.templates.ExecuteTemplate(w, name, data); err != nil {
		s.logger.Error("template execute", "name", name, "err", err)
	}
}

func (s *Server) serverError(w http.ResponseWriter, op string, err error) {
	s.logger.Error("server error", "op", op, "err", err)
	http.Error(w, "internal error: "+err.Error(), http.StatusInternalServerError)
}

func (s *Server) badRequest(w http.ResponseWriter, msg string) {
	http.Error(w, msg, http.StatusBadRequest)
}
