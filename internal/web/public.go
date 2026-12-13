package web

import (
	"fmt"
	"html"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"bitsmith.cc/internal/store"
)

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	v := s.page(r, "Devon Smith", "Devon Smith of Chattanooga. A small home server, a long list of hobbies, and the public door to both.", "/")
	s.render(w, "home.html", http.StatusOK, v)
}

func (s *Server) about(w http.ResponseWriter, r *http.Request) {
	v := s.page(r, "About · Devon Smith", "This is what happens when Devon doesn't have a garage. Self-hosted, late at night, in Chattanooga.", "/about")
	s.render(w, "about.html", http.StatusOK, v)
}

func (s *Server) projects(w http.ResponseWriter, r *http.Request) {
	v := s.page(r, "Projects · Devon Smith", "Projects Devon has started, shipped, or quietly walked away from.", "/projects")
	list, err := s.db.ListProjects(r.Context(), true)
	if err != nil {
		s.fail(w, err)
		return
	}
	v.Projects = list
	s.render(w, "projects.html", http.StatusOK, v)
}

func (s *Server) apps(w http.ResponseWriter, r *http.Request) {
	v := s.page(r, "Apps · Devon Smith", "The self-hosted apps running on Devon's server: notes, music, documents, photos, recipes, and audiobooks.", "/apps")
	list, err := s.db.ListApps(r.Context(), true)
	if err != nil {
		s.fail(w, err)
		return
	}
	v.Apps = list
	s.render(w, "apps.html", http.StatusOK, v)
}

func (s *Server) photos(w http.ResponseWriter, r *http.Request) {
	v := s.page(r, "Photos · Devon Smith", "Photographs Devon likes enough to put on the wall. The rest of the camera roll stays in Immich.", "/photos")
	list, err := s.db.ListPhotos(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	v.Photos = list
	s.render(w, "photos.html", http.StatusOK, v)
}

func (s *Server) photoThumb(w http.ResponseWriter, r *http.Request) {
	s.servePhoto(w, r, true)
}

func (s *Server) photoDisplay(w http.ResponseWriter, r *http.Request) {
	s.servePhoto(w, r, false)
}

func (s *Server) servePhoto(w http.ResponseWriter, r *http.Request, thumb bool) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	photo, err := s.db.GetPhoto(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	display, thumbPath := s.db.PhotoPaths(photo.ID, photo.Format)
	path := display
	if thumb {
		path = thumbPath
	}
	w.Header().Set("Cache-Control", "public, max-age=604800")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, path)
}

func (s *Server) news(w http.ResponseWriter, r *http.Request) {
	v := s.page(r, "News · Devon Smith", "A reading list of RSS and Atom feeds, fetched on the server and sorted by date.", "/news")
	feeds, err := s.db.ListFeeds(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	enabled := []store.Feed{}
	for _, f := range feeds {
		if f.Enabled {
			enabled = append(enabled, f)
		}
	}
	source, _ := strconv.ParseInt(r.URL.Query().Get("source"), 10, 64)
	if source < 0 {
		source = 0
	}
	var active *store.Feed
	if source > 0 {
		for i := range enabled {
			if enabled[i].ID == source {
				f := enabled[i]
				active = &f
				break
			}
		}
		if active == nil {
			source = 0
		}
	}
	items, err := s.db.ListItems(r.Context(), source, 60)
	if err != nil {
		s.fail(w, err)
		return
	}
	n, err := s.db.CountFeedErrors(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	v.Feeds = enabled
	v.Items = items
	v.Source = source
	v.ActiveFeed = active
	if source == 0 && n == 1 {
		v.FeedNote = "One feed didn't answer on the last check. Older items are still listed."
	} else if source == 0 && n > 1 {
		v.FeedNote = fmt.Sprintf("%d feeds didn't answer on the last check. Older items are still listed.", n)
	}
	if source != 0 {
		v.Canonical = s.cfg.SiteURL + "/news?source=" + strconv.FormatInt(source, 10)
	}
	s.render(w, "news.html", http.StatusOK, v)
}

func (s *Server) contact(w http.ResponseWriter, r *http.Request) {
	v := s.page(r, "Contact · Devon Smith", "Email Devon Smith in Chattanooga.", "/contact")
	s.render(w, "contact.html", http.StatusOK, v)
}

func (s *Server) contactPost(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.ContactForm {
		http.NotFound(w, r)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "Bad origin", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Could not read that form.", http.StatusBadRequest)
		return
	}
	ip := s.clientIP(r)
	key := "contact:" + ip
	limited, err := s.db.RateLimited(r.Context(), key, time.Hour, 5)
	if err != nil {
		s.fail(w, err)
		return
	}
	if limited {
		s.contactError(w, r, "Too many messages from this network. Email instead.")
		return
	}
	if err := s.db.MarkAttempt(r.Context(), key); err != nil {
		s.fail(w, err)
		return
	}
	if strings.TrimSpace(r.FormValue("website")) != "" {
		http.Redirect(w, r, "/contact?notice=sent", http.StatusSeeOther)
		return
	}
	name, err1 := clean(r.FormValue("name"), 80, false)
	email := strings.TrimSpace(r.FormValue("email"))
	body, err2 := clean(r.FormValue("message"), 4000, true)
	if err1 != nil || err2 != nil || name == "" || body == "" || !validEmail(email) {
		s.contactError(w, r, "Name, a real email, and a message are required.")
		return
	}
	if err := s.db.AddMessage(r.Context(), name, email, body); err != nil {
		s.fail(w, err)
		return
	}
	http.Redirect(w, r, "/contact?notice=sent", http.StatusSeeOther)
}

func (s *Server) contactError(w http.ResponseWriter, r *http.Request, msg string) {
	v := s.page(r, "Contact · Devon Smith", "Email Devon Smith in Chattanooga.", "/contact")
	v.Error = msg
	s.render(w, "contact.html", http.StatusBadRequest, v)
}

func (s *Server) theme(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "Bad origin", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Could not read that form.", http.StatusBadRequest)
		return
	}
	to := r.FormValue("to")
	if to != "light" && to != "dark" {
		to = "dark"
	}
	next := r.FormValue("next")
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.Contains(next, `\`) {
		next = "/"
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "bitsmith_theme",
		Value:    to,
		Path:     "/",
		MaxAge:   86400 * 400,
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	v := s.page(r, "Not found · Devon Smith", "That page isn't here.", r.URL.Path)
	v.NoIndex = true
	s.render(w, "notfound.html", http.StatusNotFound, v)
}

func (s *Server) robots(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	fmt.Fprintf(w, "User-agent: *\nAllow: /\nDisallow: /admin\nDisallow: /healthz\nSitemap: %s/sitemap.xml\n", s.cfg.SiteURL)
}

func (s *Server) sitemap(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	fmt.Fprint(w, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	fmt.Fprint(w, "<urlset xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\">\n")
	for _, p := range []string{"/", "/about", "/projects", "/apps", "/photos", "/news", "/contact"} {
		loc := s.cfg.SiteURL + p
		fmt.Fprintf(w, "<url><loc>%s</loc></url>\n", html.EscapeString(loc))
	}
	fmt.Fprint(w, "</urlset>\n")
}

func (s *Server) customIcon(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !safeIconFile(name) {
		http.NotFound(w, r)
		return
	}
	path := filepath.Join(s.db.IconDir(), name)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, path)
}
