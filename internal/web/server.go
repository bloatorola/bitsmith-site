package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"bitsmith.cc/internal/auth"
	"bitsmith.cc/internal/config"
	"bitsmith.cc/internal/feedsync"
	"bitsmith.cc/internal/store"
)

//go:embed templates static
var embedded embed.FS

type Server struct {
	cfg    config.Config
	db     *store.Store
	guard  *auth.Guard
	feeds  *feedsync.Sync
	pages  map[string]*template.Template
	static fs.FS
	asset  string
	icons  []string
	loc    *time.Location
	files  http.Handler
}

type view struct {
	Title           string
	Description     string
	Path            string
	Next            string
	Theme           string
	SiteURL         string
	Canonical       string
	Year            int
	Asset           string
	NoIndex         bool
	Notice          string
	Error           string
	CSRF            string
	Authed          bool
	ContactEmail    string
	ContactLocation string
	ContactPhone    string
	ContactForm     bool
	Apps            []store.App
	Projects        []store.Project
	Photos          []store.Photo
	Feeds           []store.Feed
	Items           []store.Item
	Source          int64
	ActiveFeed      *store.Feed
	FeedNote        string
	Messages        []store.Message
	Icons           []string
}

func (v view) IsCurrent(href string) bool {
	if href == "/" {
		return v.Path == "/"
	}
	return v.Path == href
}

func New(cfg config.Config, db *store.Store, guard *auth.Guard, feeds *feedsync.Sync) (*Server, error) {
	sub, err := fs.Sub(embedded, "static")
	if err != nil {
		return nil, err
	}
	css, err := fs.ReadFile(sub, "css/site.css")
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(css)
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		loc = time.UTC
	}
	s := &Server{
		cfg:    cfg,
		db:     db,
		guard:  guard,
		feeds:  feeds,
		static: sub,
		asset:  hex.EncodeToString(sum[:4]),
		loc:    loc,
		pages:  map[string]*template.Template{},
		files:  http.StripPrefix("/static/", http.FileServer(http.FS(sub))),
	}
	entries, err := fs.ReadDir(sub, "icons")
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".svg")
		if name != "" && name != e.Name() {
			s.icons = append(s.icons, name)
		}
	}
	if len(s.icons) == 0 {
		return nil, errors.New("no app icons embedded")
	}
	funcs := template.FuncMap{
		"date": func(t time.Time) string {
			if t.IsZero() {
				return ""
			}
			return t.In(s.loc).Format("Jan 2, 2006")
		},
		"iso": func(t time.Time) string {
			if t.IsZero() {
				return ""
			}
			return t.UTC().Format(time.RFC3339)
		},
		"taken": func(raw string) string {
			if raw == "" {
				return ""
			}
			t, err := time.Parse("2006-01-02T15:04:05", raw)
			if err != nil {
				return ""
			}
			return t.Format("Jan 2, 2006")
		},
		"host": func(raw string) string {
			u, err := url.Parse(raw)
			if err != nil || u.Host == "" {
				return raw
			}
			return u.Hostname()
		},
		"iconURL": func(icon string) string {
			if strings.HasPrefix(icon, "custom:") {
				return "/media/icons/" + url.PathEscape(strings.TrimPrefix(icon, "custom:"))
			}
			return "/static/icons/" + icon + ".svg"
		},
		"hasPrefix": strings.HasPrefix,
		"asset": func(p string) string {
			return "/static/" + p + "?v=" + s.asset
		},
	}
	base, err := template.New("base").Funcs(funcs).ParseFS(embedded, "templates/layout.html")
	if err != nil {
		return nil, err
	}
	for _, name := range []string{
		"home.html", "about.html", "projects.html", "apps.html",
		"photos.html", "news.html", "contact.html", "admin.html", "notfound.html",
	} {
		clone, err := base.Clone()
		if err != nil {
			return nil, err
		}
		if _, err := clone.ParseFS(embedded, "templates/"+name); err != nil {
			return nil, err
		}
		s.pages[name] = clone
	}
	return s, nil
}

func (s *Server) RunFeedLoop(ctx context.Context) {
	_ = s.db.Sweep(ctx)
	s.feeds.RefreshAll(ctx)
	refresh := time.NewTicker(s.cfg.FeedRefresh)
	sweep := time.NewTicker(time.Hour)
	defer refresh.Stop()
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-refresh.C:
			s.feeds.RefreshAll(ctx)
		case <-sweep.C:
			_ = s.db.Sweep(ctx)
		}
	}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /about", s.about)
	mux.HandleFunc("GET /projects", s.projects)
	mux.HandleFunc("GET /apps", s.apps)
	mux.HandleFunc("GET /photos", s.photos)
	mux.HandleFunc("GET /photos/{id}/thumb", s.photoThumb)
	mux.HandleFunc("GET /photos/{id}/display", s.photoDisplay)
	mux.HandleFunc("GET /news", s.news)
	mux.HandleFunc("GET /contact", s.contact)
	mux.HandleFunc("POST /contact", s.contactPost)
	mux.HandleFunc("POST /theme", s.theme)

	mux.HandleFunc("GET /admin", s.admin)
	mux.HandleFunc("GET /admin/login", s.admin)
	mux.HandleFunc("POST /admin/login", s.login)
	mux.HandleFunc("POST /admin/logout", s.logout)

	mux.HandleFunc("POST /admin/photos", s.adminCreatePhoto)
	mux.HandleFunc("POST /admin/photos/{id}", s.adminUpdatePhoto)
	mux.HandleFunc("POST /admin/photos/{id}/delete", s.adminDeletePhoto)
	mux.HandleFunc("POST /admin/photos/{id}/move", s.adminMovePhoto)

	mux.HandleFunc("POST /admin/feeds", s.adminCreateFeed)
	mux.HandleFunc("POST /admin/feeds/{id}", s.adminUpdateFeed)
	mux.HandleFunc("POST /admin/feeds/{id}/delete", s.adminDeleteFeed)
	mux.HandleFunc("POST /admin/feeds/{id}/refresh", s.adminRefreshFeed)
	mux.HandleFunc("POST /admin/feeds/{id}/move", s.adminMoveFeed)

	mux.HandleFunc("POST /admin/projects", s.adminCreateProject)
	mux.HandleFunc("POST /admin/projects/{id}", s.adminUpdateProject)
	mux.HandleFunc("POST /admin/projects/{id}/delete", s.adminDeleteProject)
	mux.HandleFunc("POST /admin/projects/{id}/move", s.adminMoveProject)

	mux.HandleFunc("POST /admin/apps", s.adminCreateApp)
	mux.HandleFunc("POST /admin/apps/{id}", s.adminUpdateApp)
	mux.HandleFunc("POST /admin/apps/{id}/delete", s.adminDeleteApp)
	mux.HandleFunc("POST /admin/apps/{id}/move", s.adminMoveApp)

	mux.HandleFunc("POST /admin/messages/{id}/delete", s.adminDeleteMessage)

	mux.HandleFunc("GET /robots.txt", s.robots)
	mux.HandleFunc("GET /sitemap.xml", s.sitemap)
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /static/", s.staticFiles)
	mux.HandleFunc("GET /media/icons/{name}", s.customIcon)

	for _, p := range []string{
		"/favicon.svg", "/favicon.ico", "/favicon-16.png", "/favicon-32.png",
		"/apple-touch-icon.png", "/favicon-192.png", "/favicon-512.png", "/site.webmanifest",
	} {
		mux.HandleFunc("GET "+p, s.rootFile)
	}
	mux.HandleFunc("/", s.notFound)
	return s.middleware(mux)
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self'; style-src 'self'; script-src 'self'; font-src 'self'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'; object-src 'none'")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		max := int64(1 << 20)
		if strings.HasPrefix(r.URL.Path, "/admin") {
			max = 28 << 20
		}
		r.Body = http.MaxBytesReader(w, r.Body, max)
		start := time.Now()
		ww := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(ww, r)
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			log.Printf("%s %s %d %s", r.Method, r.URL.Path, ww.code, time.Since(start).Truncate(time.Millisecond))
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

func (s *Server) render(w http.ResponseWriter, name string, status int, v *view) {
	t, ok := s.pages[name]
	if !ok {
		http.Error(w, "Missing page", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if v.NoIndex || strings.HasPrefix(v.Path, "/admin") {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		v.NoIndex = true
	} else {
		w.Header().Set("Cache-Control", "private, no-cache")
	}
	w.WriteHeader(status)
	if err := t.ExecuteTemplate(w, "layout", v); err != nil {
		log.Printf("render %s: %v", name, err)
	}
}

func (s *Server) page(r *http.Request, title, desc, path string) *view {
	theme := "dark"
	if c, err := r.Cookie("bitsmith_theme"); err == nil && (c.Value == "light" || c.Value == "dark") {
		theme = c.Value
	}
	next := r.URL.RequestURI()
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		next = path
	}
	v := &view{
		Title:           title,
		Description:     desc,
		Path:            path,
		Next:            next,
		Theme:           theme,
		SiteURL:         s.cfg.SiteURL,
		Canonical:       s.cfg.SiteURL + path,
		Year:            time.Now().Year(),
		Asset:           s.asset,
		ContactEmail:    s.cfg.ContactEmail,
		ContactLocation: s.cfg.ContactLocation,
		ContactPhone:    s.cfg.ContactPhone,
		ContactForm:     s.cfg.ContactForm,
		Icons:           s.icons,
	}
	if path == "/" {
		v.Canonical = s.cfg.SiteURL + "/"
	}
	if sess, ok := s.session(r); ok {
		v.Authed = true
		v.CSRF = sess.CSRF
	}
	if msg, ok := noticeText[r.URL.Query().Get("notice")]; ok {
		v.Notice = msg
	}
	if msg, ok := errorText[r.URL.Query().Get("error")]; ok {
		v.Error = msg
	}
	return v
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	log.Printf("error: %v", err)
	http.Error(w, "Something broke on my side.", http.StatusInternalServerError)
}

func (s *Server) session(r *http.Request) (store.Session, bool) {
	c, err := r.Cookie("bitsmith_session")
	if err != nil || c.Value == "" {
		return store.Session{}, false
	}
	sess, err := s.db.GetSession(r.Context(), hashSecret(c.Value))
	if err != nil {
		return store.Session{}, false
	}
	if sess.PassFP != s.guard.Fingerprint() {
		_ = s.db.DeleteSession(r.Context(), sess.TokenHash)
		return store.Session{}, false
	}
	return sess, true
}

func (s *Server) beginPost(w http.ResponseWriter, r *http.Request, multipart bool) (store.Session, bool) {
	if !sameOrigin(r) {
		http.Error(w, "Bad origin", http.StatusForbidden)
		return store.Session{}, false
	}
	var err error
	if multipart {
		err = r.ParseMultipartForm(8 << 20)
	} else {
		err = r.ParseForm()
	}
	if err != nil {
		http.Error(w, "Could not read that form.", http.StatusBadRequest)
		return store.Session{}, false
	}
	sess, ok := s.session(r)
	if !ok {
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return store.Session{}, false
	}
	if !auth.Equal(r.FormValue("csrf"), sess.CSRF) {
		http.Error(w, "That form expired. Reload the page and try again.", http.StatusBadRequest)
		return store.Session{}, false
	}
	return sess, true
}

func (s *Server) back(w http.ResponseWriter, r *http.Request, notice, anchor string) {
	u := url.URL{Path: "/admin", Fragment: anchor}
	if notice != "" {
		u.RawQuery = "notice=" + url.QueryEscape(notice)
	}
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

func (s *Server) setSessionCookie(w http.ResponseWriter, raw string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     "bitsmith_session",
		Value:    raw,
		Path:     "/",
		Expires:  exp,
		MaxAge:   int(time.Until(exp).Seconds()),
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     "bitsmith_session",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clientIP(r *http.Request) string {
	remote := r.RemoteAddr
	if h, _, err := net.SplitHostPort(remote); err == nil {
		remote = h
	}
	if !s.cfg.TrustProxy {
		return remote
	}
	candidates := []string{
		strings.TrimSpace(r.Header.Get("CF-Connecting-IP")),
		strings.TrimSpace(r.Header.Get("X-Real-IP")),
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		candidates = append(candidates, strings.TrimSpace(strings.Split(xff, ",")[0]))
	}
	for _, c := range candidates {
		if ip := net.ParseIP(c); ip != nil {
			return ip.String()
		}
	}
	return remote
}

func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		origin = r.Referer()
	}
	if origin == "" || strings.EqualFold(origin, "null") {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func newSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashSecret(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (s *Server) staticFiles(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	s.files.ServeHTTP(w, r)
}

func (s *Server) rootFile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	b, err := fs.ReadFile(s.static, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch {
	case strings.HasSuffix(name, ".svg"):
		w.Header().Set("Content-Type", "image/svg+xml")
	case strings.HasSuffix(name, ".png"):
		w.Header().Set("Content-Type", "image/png")
	case strings.HasSuffix(name, ".ico"):
		w.Header().Set("Content-Type", "image/x-icon")
	case strings.HasSuffix(name, ".webmanifest"):
		w.Header().Set("Content-Type", "application/manifest+json")
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(b)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.db.Ping(r.Context()); err != nil {
		http.Error(w, "not ok", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, "ok\n")
}

var noticeText = map[string]string{
	"saved":      "Saved.",
	"deleted":    "Deleted.",
	"uploaded":   "Photo added.",
	"refreshed":  "Feed refreshed.",
	"feed-error": "Saved. The feed didn't answer — the reason is on its row.",
	"logout":     "Logged out.",
	"sent":       "Got it. I'll read it.",
}

var errorText = map[string]string{
	"input": "Check the form and try again.",
}
