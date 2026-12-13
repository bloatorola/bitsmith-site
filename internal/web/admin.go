package web

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bitsmith.cc/internal/media"
	"bitsmith.cc/internal/store"
)

func (s *Server) admin(w http.ResponseWriter, r *http.Request) {
	v := s.page(r, "The bench · bitsmith", "Private admin for photos, feeds, projects, and apps.", "/admin")
	v.NoIndex = true
	if !v.Authed {
		s.render(w, "admin.html", http.StatusOK, v)
		return
	}
	if err := s.fillAdmin(r, v); err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, "admin.html", http.StatusOK, v)
}

func (s *Server) fillAdmin(r *http.Request, v *view) error {
	var err error
	if v.Apps, err = s.db.ListApps(r.Context(), false); err != nil {
		return err
	}
	if v.Projects, err = s.db.ListProjects(r.Context(), false); err != nil {
		return err
	}
	if v.Photos, err = s.db.ListPhotos(r.Context()); err != nil {
		return err
	}
	if v.Feeds, err = s.db.ListFeeds(r.Context()); err != nil {
		return err
	}
	if v.Messages, err = s.db.ListMessages(r.Context()); err != nil {
		return err
	}
	return nil
}

func (s *Server) adminError(w http.ResponseWriter, r *http.Request, msg string) {
	v := s.page(r, "The bench · bitsmith", "Private admin.", "/admin")
	v.NoIndex = true
	v.Error = msg
	if v.Authed {
		if err := s.fillAdmin(r, v); err != nil {
			s.fail(w, err)
			return
		}
	}
	s.render(w, "admin.html", http.StatusBadRequest, v)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "Bad origin", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Could not read that form.", http.StatusBadRequest)
		return
	}
	key := "login:" + s.clientIP(r)
	limited, err := s.db.RateLimited(r.Context(), key, 15*time.Minute, 5)
	if err != nil {
		s.fail(w, err)
		return
	}
	if limited {
		s.loginPage(w, r, http.StatusTooManyRequests, "Too many attempts. Try again in a few minutes.")
		return
	}
	if !s.guard.Match(r.FormValue("password")) {
		if err := s.db.MarkAttempt(r.Context(), key); err != nil {
			s.fail(w, err)
			return
		}
		s.loginPage(w, r, http.StatusUnauthorized, "Wrong password.")
		return
	}
	if err := s.db.ClearAttempts(r.Context(), key); err != nil {
		s.fail(w, err)
		return
	}
	raw, err := newSecret()
	if err != nil {
		s.fail(w, err)
		return
	}
	csrf, err := newSecret()
	if err != nil {
		s.fail(w, err)
		return
	}
	exp := time.Now().Add(14 * 24 * time.Hour)
	if err := s.db.CreateSession(r.Context(), hashSecret(raw), csrf, s.guard.Fingerprint(), exp); err != nil {
		s.fail(w, err)
		return
	}
	s.setSessionCookie(w, raw, exp)
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request, status int, msg string) {
	v := s.page(r, "The bench · bitsmith", "Private admin.", "/admin")
	v.NoIndex = true
	v.Error = msg
	v.Authed = false
	v.CSRF = ""
	s.render(w, "admin.html", status, v)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.beginPost(w, r, false); !ok {
		return
	}
	if c, err := r.Cookie("bitsmith_session"); err == nil && c.Value != "" {
		_ = s.db.DeleteSession(r.Context(), hashSecret(c.Value))
	}
	s.clearSessionCookie(w)
	http.Redirect(w, r, "/admin?notice=logout", http.StatusSeeOther)
}

func (s *Server) adminCreatePhoto(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.beginPost(w, r, true); !ok {
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		s.adminError(w, r, "Choose a photo to upload.")
		return
	}
	defer file.Close()
	data, err := media.Drain(file, 25<<20)
	if err != nil {
		s.adminError(w, r, "That photo is too large. Keep it under 25MB.")
		return
	}
	processed, err := media.Process(data)
	if err != nil {
		s.adminError(w, r, "That file isn't a photo I can use. Try a JPEG, PNG, WebP, or GIF under 25MB.")
		return
	}
	title, caption, alt, ok := s.photoFields(w, r)
	if !ok {
		return
	}
	id, err := s.db.CreatePhoto(r.Context(), store.Photo{
		Title: title, Caption: caption, Alt: alt, Format: processed.Format,
		Width: processed.Width, Height: processed.Height,
		ThumbW: processed.ThumbW, ThumbH: processed.ThumbH, TakenAt: processed.TakenAt,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	display, thumb := s.db.PhotoPaths(id, processed.Format)
	if err := media.WriteAtomic(display, processed.Display); err != nil {
		_ = s.db.DeletePhoto(r.Context(), id)
		s.fail(w, err)
		return
	}
	if err := media.WriteAtomic(thumb, processed.Thumb); err != nil {
		_ = s.db.DeletePhoto(r.Context(), id)
		s.fail(w, err)
		return
	}
	s.back(w, r, "uploaded", "photos")
}

func (s *Server) photoFields(w http.ResponseWriter, r *http.Request) (title, caption, alt string, ok bool) {
	var err error
	title, err = clean(r.FormValue("title"), 140, false)
	if err != nil {
		s.adminError(w, r, "The title is too long.")
		return "", "", "", false
	}
	caption, err = clean(r.FormValue("caption"), 500, true)
	if err != nil {
		s.adminError(w, r, "The caption is too long.")
		return "", "", "", false
	}
	alt, err = clean(r.FormValue("alt"), 200, false)
	if err != nil {
		s.adminError(w, r, "The description is too long.")
		return "", "", "", false
	}
	if alt == "" {
		alt = title
	}
	if alt == "" {
		alt = "Photograph"
	}
	return title, caption, alt, true
}

func (s *Server) adminUpdatePhoto(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.beginPost(w, r, false); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		s.adminError(w, r, "That photo isn't here.")
		return
	}
	title, caption, alt, ok := s.photoFields(w, r)
	if !ok {
		return
	}
	err := s.db.UpdatePhoto(r.Context(), store.Photo{ID: id, Title: title, Caption: caption, Alt: alt})
	if errors.Is(err, store.ErrNotFound) {
		s.adminError(w, r, "That photo isn't here.")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.back(w, r, "saved", "photos")
}

func (s *Server) adminDeletePhoto(w http.ResponseWriter, r *http.Request) {
	s.deleteRow(w, r, "photos", func(id int64) error {
		return s.db.DeletePhoto(r.Context(), id)
	})
}

func (s *Server) adminMovePhoto(w http.ResponseWriter, r *http.Request) {
	s.moveRow(w, r, "photos")
}

func (s *Server) adminCreateFeed(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.beginPost(w, r, false); !ok {
		return
	}
	f, ok := s.feedFields(w, r)
	if !ok {
		return
	}
	id, err := s.db.CreateFeed(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.feeds.RefreshOne(r.Context(), id)
	saved, err := s.db.GetFeed(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if saved.LastError != "" {
		s.back(w, r, "feed-error", "feeds")
		return
	}
	s.back(w, r, "saved", "feeds")
}

func (s *Server) adminUpdateFeed(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.beginPost(w, r, false); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		s.adminError(w, r, "That feed isn't here.")
		return
	}
	old, err := s.db.GetFeed(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.adminError(w, r, "That feed isn't here.")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	f, ok := s.feedFields(w, r)
	if !ok {
		return
	}
	f.ID = id
	clear := old.URL != f.URL
	if err := s.db.UpdateFeed(r.Context(), f, clear); err != nil {
		s.fail(w, err)
		return
	}
	if clear {
		s.feeds.RefreshOne(r.Context(), id)
		saved, err := s.db.GetFeed(r.Context(), id)
		if err == nil && saved.LastError != "" {
			s.back(w, r, "feed-error", "feeds")
			return
		}
	}
	s.back(w, r, "saved", "feeds")
}

func (s *Server) feedFields(w http.ResponseWriter, r *http.Request) (store.Feed, bool) {
	name, err := clean(r.FormValue("name"), 80, false)
	if err != nil || name == "" {
		s.adminError(w, r, "A feed needs a name.")
		return store.Feed{}, false
	}
	raw, err := httpURL(r.FormValue("url"), true)
	if err != nil {
		s.adminError(w, r, "The feed URL has to be http or https, with no password in it.")
		return store.Feed{}, false
	}
	return store.Feed{Name: name, URL: raw, Enabled: r.FormValue("enabled") == "on"}, true
}

func (s *Server) adminDeleteFeed(w http.ResponseWriter, r *http.Request) {
	s.deleteRow(w, r, "feeds", func(id int64) error {
		return s.db.DeleteFeed(r.Context(), id)
	})
}

func (s *Server) adminRefreshFeed(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.beginPost(w, r, false); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		s.adminError(w, r, "That feed isn't here.")
		return
	}
	s.feeds.RefreshOne(r.Context(), id)
	saved, err := s.db.GetFeed(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.adminError(w, r, "That feed isn't here.")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	if saved.LastError != "" {
		s.back(w, r, "feed-error", "feeds")
		return
	}
	s.back(w, r, "refreshed", "feeds")
}

func (s *Server) adminMoveFeed(w http.ResponseWriter, r *http.Request) {
	s.moveRow(w, r, "feeds")
}

func (s *Server) adminCreateProject(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.beginPost(w, r, false); !ok {
		return
	}
	p, ok := s.projectFields(w, r)
	if !ok {
		return
	}
	if _, err := s.db.CreateProject(r.Context(), p); err != nil {
		s.fail(w, err)
		return
	}
	s.back(w, r, "saved", "projects")
}

func (s *Server) adminUpdateProject(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.beginPost(w, r, false); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		s.adminError(w, r, "That project isn't here.")
		return
	}
	p, ok := s.projectFields(w, r)
	if !ok {
		return
	}
	p.ID = id
	err := s.db.UpdateProject(r.Context(), p)
	if errors.Is(err, store.ErrNotFound) {
		s.adminError(w, r, "That project isn't here.")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.back(w, r, "saved", "projects")
}

func (s *Server) projectFields(w http.ResponseWriter, r *http.Request) (store.Project, bool) {
	title, err := clean(r.FormValue("title"), 140, false)
	if err != nil || title == "" {
		s.adminError(w, r, "A project needs a title.")
		return store.Project{}, false
	}
	summary, err := clean(r.FormValue("summary"), 2000, true)
	if err != nil {
		s.adminError(w, r, "The summary is too long.")
		return store.Project{}, false
	}
	raw, err := httpURL(r.FormValue("url"), false)
	if err != nil {
		s.adminError(w, r, "The project link has to be http or https, or empty.")
		return store.Project{}, false
	}
	status, err := clean(r.FormValue("status"), 24, false)
	if err != nil {
		s.adminError(w, r, "The status is too long.")
		return store.Project{}, false
	}
	year, err := clean(r.FormValue("year"), 20, false)
	if err != nil {
		s.adminError(w, r, "The year is too long.")
		return store.Project{}, false
	}
	return store.Project{
		Title: title, Summary: summary, URL: raw, Status: status, Year: year,
		Visible: r.FormValue("visible") == "on",
	}, true
}

func (s *Server) adminDeleteProject(w http.ResponseWriter, r *http.Request) {
	s.deleteRow(w, r, "projects", func(id int64) error {
		return s.db.DeleteProject(r.Context(), id)
	})
}

func (s *Server) adminMoveProject(w http.ResponseWriter, r *http.Request) {
	s.moveRow(w, r, "projects")
}

func (s *Server) adminCreateApp(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.beginPost(w, r, true); !ok {
		return
	}
	a, ok := s.appFields(w, r, "")
	if !ok {
		return
	}
	if _, err := s.db.CreateApp(r.Context(), a); err != nil {
		s.fail(w, err)
		return
	}
	s.gcIcons(r)
	s.back(w, r, "saved", "apps")
}

func (s *Server) adminUpdateApp(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.beginPost(w, r, true); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		s.adminError(w, r, "That app isn't here.")
		return
	}
	a, ok := s.appFields(w, r, r.FormValue("icon"))
	if !ok {
		return
	}
	a.ID = id
	err := s.db.UpdateApp(r.Context(), a)
	if errors.Is(err, store.ErrNotFound) {
		s.adminError(w, r, "That app isn't here.")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.gcIcons(r)
	s.back(w, r, "saved", "apps")
}

func (s *Server) appFields(w http.ResponseWriter, r *http.Request, fallbackIcon string) (store.App, bool) {
	name, err := clean(r.FormValue("name"), 80, false)
	if err != nil || name == "" {
		s.adminError(w, r, "An app needs a name.")
		return store.App{}, false
	}
	raw, err := httpURL(r.FormValue("url"), true)
	if err != nil {
		s.adminError(w, r, "The app URL has to be http or https.")
		return store.App{}, false
	}
	tag, err := clean(r.FormValue("tag"), 40, false)
	if err != nil {
		s.adminError(w, r, "The tag is too long.")
		return store.App{}, false
	}
	blurb, err := clean(r.FormValue("blurb"), 280, false)
	if err != nil {
		s.adminError(w, r, "The blurb is too long.")
		return store.App{}, false
	}
	icon := strings.TrimSpace(r.FormValue("icon"))
	if f, _, ferr := r.FormFile("iconfile"); ferr == nil {
		defer f.Close()
		saved, serr := s.saveIcon(f)
		if serr != nil {
			s.adminError(w, r, "That icon needs to be a small SVG, PNG, JPEG, or WebP without scripts.")
			return store.App{}, false
		}
		icon = saved
	}
	if !s.validIcon(icon) {
		if s.validIcon(fallbackIcon) {
			icon = fallbackIcon
		} else if len(s.icons) > 0 {
			icon = s.icons[0]
		} else {
			s.adminError(w, r, "Pick an icon.")
			return store.App{}, false
		}
	}
	return store.App{
		Name: name, URL: raw, Tag: tag, Blurb: blurb, Icon: icon,
		Visible: r.FormValue("visible") == "on",
	}, true
}

func (s *Server) validIcon(icon string) bool {
	if strings.HasPrefix(icon, "custom:") {
		name := strings.TrimPrefix(icon, "custom:")
		if !safeIconFile(name) {
			return false
		}
		_, err := os.Stat(filepath.Join(s.db.IconDir(), name))
		return err == nil
	}
	for _, known := range s.icons {
		if icon == known {
			return true
		}
	}
	return false
}

func (s *Server) saveIcon(f io.Reader) (string, error) {
	data, err := media.Drain(f, 200<<10)
	if err != nil {
		return "", err
	}
	out, ext, err := media.NormalizeIcon(data)
	if err != nil {
		return "", err
	}
	secret, err := newSecret()
	if err != nil {
		return "", err
	}
	name := "icon-" + strings.ToLower(secret[:12]) + "." + ext
	if err := media.WriteAtomic(filepath.Join(s.db.IconDir(), name), out); err != nil {
		return "", err
	}
	return "custom:" + name, nil
}

func (s *Server) gcIcons(r *http.Request) {
	apps, err := s.db.ListApps(r.Context(), false)
	if err != nil {
		return
	}
	used := map[string]bool{}
	for _, a := range apps {
		if strings.HasPrefix(a.Icon, "custom:") {
			used[strings.TrimPrefix(a.Icon, "custom:")] = true
		}
	}
	entries, err := os.ReadDir(s.db.IconDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || used[e.Name()] || !safeIconFile(e.Name()) {
			continue
		}
		_ = os.Remove(filepath.Join(s.db.IconDir(), e.Name()))
	}
}

func (s *Server) adminDeleteApp(w http.ResponseWriter, r *http.Request) {
	s.deleteRow(w, r, "apps", func(id int64) error {
		err := s.db.DeleteApp(r.Context(), id)
		s.gcIcons(r)
		return err
	})
}

func (s *Server) adminMoveApp(w http.ResponseWriter, r *http.Request) {
	s.moveRow(w, r, "apps")
}

func (s *Server) adminDeleteMessage(w http.ResponseWriter, r *http.Request) {
	s.deleteRow(w, r, "messages", func(id int64) error {
		return s.db.DeleteMessage(r.Context(), id)
	})
}

func (s *Server) deleteRow(w http.ResponseWriter, r *http.Request, anchor string, fn func(int64) error) {
	if _, ok := s.beginPost(w, r, false); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		s.adminError(w, r, "That item isn't here.")
		return
	}
	err := fn(id)
	if errors.Is(err, store.ErrNotFound) {
		s.adminError(w, r, "That item isn't here.")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.back(w, r, "deleted", anchor)
}

func (s *Server) moveRow(w http.ResponseWriter, r *http.Request, table string) {
	if _, ok := s.beginPost(w, r, false); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		s.adminError(w, r, "That item isn't here.")
		return
	}
	dir := 1
	if r.FormValue("dir") == "up" {
		dir = -1
	}
	if err := s.db.Move(r.Context(), table, id, dir); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	s.back(w, r, "saved", table)
}
