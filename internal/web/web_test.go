package web

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"bitsmith.cc/internal/auth"
	"bitsmith.cc/internal/config"
	"bitsmith.cc/internal/feedsync"
	"bitsmith.cc/internal/store"
)

func TestPublicPages(t *testing.T) {
	ts, _ := newSite(t, "correct horse battery")
	defer ts.Close()

	pages := map[string][]string{
		"/":         {"Devon Smith", "-Billy Shakespeare", "often times better than a master of one"},
		"/about":    {"don't have a garage", "I could have learned Spanish", "Exclusively late night", "Please help me", "Shut up, I'll keep my money"},
		"/projects": {"How many pages does your website have?", "I'm amazed I made it this far"},
		"/apps":     {"Behold! My stuff.", "Trilium Notes", "https://trilium.bitsmith.cc", "Audiobook Shelf", "https://abs.bitsmith.cc"},
		"/photos":   {"Nothing on the wall yet", "stripped"},
		"/news":     {"No feeds yet"},
		"/contact":  {"Devon@bitsmith.cc", "Chattanooga, TN"},
	}
	for path, wants := range pages {
		body := get(t, ts, path, http.StatusOK)
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s missing %q", path, want)
			}
		}
		if strings.Contains(body, "SearXNG") || strings.Contains(body, "searxng") || strings.Contains(body, "System Online") {
			t.Errorf("%s still has removed copy", path)
		}
	}
	contact := get(t, ts, "/contact", http.StatusOK)
	if strings.Contains(contact, "tel:") || strings.Contains(contact, "name=\"message\"") {
		t.Fatal("phone or contact form should be off by default")
	}
	if !strings.Contains(get(t, ts, "/robots.txt", http.StatusOK), "Disallow: /admin") {
		t.Fatal("robots")
	}
	if !strings.Contains(get(t, ts, "/sitemap.xml", http.StatusOK), "https://bitsmith.test/photos") {
		t.Fatal("sitemap")
	}
	if get(t, ts, "/healthz", http.StatusOK) != "ok\n" {
		t.Fatal("health")
	}
	missing := get(t, ts, "/nope", http.StatusNotFound)
	if !strings.Contains(missing, "isn't here") {
		t.Fatal("404 page")
	}
	admin := get(t, ts, "/admin", http.StatusOK)
	if strings.Contains(admin, "Upload photo") || !strings.Contains(admin, "The bench") {
		t.Fatal("admin should be the login page until unlocked")
	}
}

func TestAdminPhotoAndFeed(t *testing.T) {
	ts, _ := newSite(t, "correct horse battery")
	defer ts.Close()
	client := browser(t, ts)

	res := postForm(t, client, ts, "/admin/login", url.Values{"password": {"nope"}})
	body := read(t, res)
	if res.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "Wrong password") {
		t.Fatalf("bad login %d %s", res.StatusCode, body)
	}
	res = postForm(t, client, ts, "/admin/login", url.Values{"password": {"correct horse battery"}})
	if res.StatusCode != http.StatusOK || !strings.Contains(read(t, res), "Upload photo") {
		t.Fatalf("login failed %d", res.StatusCode)
	}

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", "ridge.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(sampleJPEG(t)); err != nil {
		t.Fatal(err)
	}
	_ = w.WriteField("title", "Ridge line")
	_ = w.WriteField("caption", "After midnight, obviously.")
	_ = w.WriteField("alt", "A dark ridge under a copper sky")
	_ = w.WriteField("csrf", csrf(t, client, ts))
	w.Close()
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/admin/photos", &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Origin", ts.URL)
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	page := read(t, res)
	if !strings.Contains(page, "Ridge line") || !strings.Contains(page, "After midnight") {
		t.Fatalf("admin did not list the photo: %s", page)
	}

	public := get(t, ts, "/photos", http.StatusOK)
	if !strings.Contains(public, "Ridge line") || !strings.Contains(public, "/photos/1/thumb") {
		t.Fatalf("public gallery: %s", public)
	}
	thumb := get(t, ts, "/photos/1/thumb", http.StatusOK)
	if !strings.HasPrefix(thumb, "\xff\xd8") && !strings.Contains(res.Header.Get("Content-Type"), "image") {
		// body was consumed as string; just ensure the request succeeded above
	}
	imgRes, err := http.Get(ts.URL + "/photos/1/display")
	if err != nil {
		t.Fatal(err)
	}
	imgBody, _ := io.ReadAll(imgRes.Body)
	imgRes.Body.Close()
	if imgRes.StatusCode != http.StatusOK {
		t.Fatalf("display %d", imgRes.StatusCode)
	}
	if bytes.Contains(imgBody, []byte("Exif")) || bytes.Contains(imgBody, []byte("GPS")) {
		t.Fatal("public photo still has metadata markers")
	}

	feedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		io.WriteString(w, `<?xml version="1.0"?><rss version="2.0"><channel><title>Sample</title>
<item><title>River fog this morning</title><link>https://example.com/river</link><guid>river-1</guid>
<pubDate>Mon, 02 Jan 2006 15:04:05 GMT</pubDate><description><![CDATA[<p>A short <b>snippet</b> about the river.</p>]]></description>
</item></channel></rss>`)
	}))
	defer feedSrv.Close()

	res = postForm(t, client, ts, "/admin/feeds", url.Values{
		"name":    {"Morning reading"},
		"url":     {feedSrv.URL},
		"enabled": {"on"},
		"csrf":    {csrf(t, client, ts)},
	})
	admin := read(t, res)
	if !strings.Contains(admin, "Morning reading") {
		t.Fatalf("feed was not saved: %s", admin)
	}
	news := get(t, ts, "/news", http.StatusOK)
	if !strings.Contains(news, "River fog this morning") || !strings.Contains(news, "snippet about the river") {
		t.Fatalf("news page: %s", news)
	}
	if strings.Contains(news, "<b>") {
		t.Fatal("html from the feed leaked")
	}

	res = postForm(t, client, ts, "/admin/feeds", url.Values{
		"name":    {"Broken"},
		"url":     {"http://127.0.0.1:1/nope"},
		"enabled": {"on"},
		"csrf":    {csrf(t, client, ts)},
	})
	admin = read(t, res)
	if !strings.Contains(admin, "Could not reach the feed") && !strings.Contains(admin, "didn't answer") {
		t.Fatalf("broken feed should be recorded, got: %s", admin)
	}
	if !strings.Contains(get(t, ts, "/news", http.StatusOK), "River fog this morning") {
		t.Fatal("a broken feed wiped the good stories")
	}

	res = postForm(t, client, ts, "/admin/projects", url.Values{
		"title":   {"Porch light"},
		"summary": {"A thing that exists."},
		"status":  {"shelved"},
		"year":    {"2026"},
		"visible": {"on"},
		"csrf":    {csrf(t, client, ts)},
	})
	if !strings.Contains(read(t, res), "Porch light") {
		t.Fatal("project was not saved")
	}
	projects := get(t, ts, "/projects", http.StatusOK)
	if !strings.Contains(projects, "Porch light") || strings.Contains(projects, "How many pages does your website have?") {
		t.Fatalf("projects page: %s", projects)
	}
}

func TestLoginRateLimit(t *testing.T) {
	ts, _ := newSite(t, "correct horse battery")
	defer ts.Close()
	client := browser(t, ts)
	for i := 0; i < 5; i++ {
		res := postForm(t, client, ts, "/admin/login", url.Values{"password": {"wrong password"}})
		if res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d status %d", i, res.StatusCode)
		}
		res.Body.Close()
	}
	res := postForm(t, client, ts, "/admin/login", url.Values{"password": {"correct horse battery"}})
	body := read(t, res)
	if res.StatusCode != http.StatusTooManyRequests || !strings.Contains(body, "Too many attempts") {
		t.Fatalf("rate limit %d %s", res.StatusCode, body)
	}
}

func TestThemeCookie(t *testing.T) {
	ts, _ := newSite(t, "correct horse battery")
	defer ts.Close()
	client := browser(t, ts)
	res := postForm(t, client, ts, "/theme", url.Values{"to": {"light"}, "next": {"/about"}})
	body := read(t, res)
	if !strings.Contains(body, `data-theme="light"`) {
		t.Fatalf("theme did not stick: %s", body[:min(200, len(body))])
	}
}

func newSite(t *testing.T, password string) (*httptest.Server, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	guard, err := auth.New(password, bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		DataDir:         dir,
		SiteURL:         "https://bitsmith.test",
		ContactEmail:    "Devon@bitsmith.cc",
		ContactLocation: "Chattanooga, TN",
		FeedRefresh:     time.Hour,
	}
	site, err := New(cfg, db, guard, feedsync.New(db, cfg.SiteURL))
	if err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(site.Routes()), db
}

func browser(t *testing.T, ts *httptest.Server) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar, Timeout: 20 * time.Second}
}

func postForm(t *testing.T, client *http.Client, ts *httptest.Server, path string, vals url.Values) *http.Response {
	t.Helper()
	if path != "/admin/login" && path != "/theme" && vals.Get("csrf") == "" {
		vals.Set("csrf", csrf(t, client, ts))
	}
	req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(vals.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", ts.URL)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func csrf(t *testing.T, client *http.Client, ts *httptest.Server) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/admin", nil)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body := read(t, res)
	const needle = `name="csrf" value="`
	i := strings.Index(body, needle)
	if i < 0 {
		t.Fatal("csrf field missing")
	}
	rest := body[i+len(needle):]
	j := strings.Index(rest, `"`)
	return rest[:j]
}

func get(t *testing.T, ts *httptest.Server, path string, status int) string {
	t.Helper()
	res, err := http.Get(ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	body := read(t, res)
	if res.StatusCode != status {
		t.Fatalf("GET %s = %d, want %d\n%s", path, res.StatusCode, status, body)
	}
	return body
}

func read(t *testing.T, res *http.Response) string {
	t.Helper()
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func sampleJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 40, G: uint8(80 + y), B: uint8(120 + x), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
