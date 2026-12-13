// Package feedsync fetches RSS and Atom feeds on the server and caches them.
package feedsync

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mmcdole/gofeed"
	"golang.org/x/net/html"

	"bitsmith.cc/internal/store"
)

type Sync struct {
	mu     sync.Mutex
	client *http.Client
	db     *store.Store
	ua     string
}

func New(db *store.Store, siteURL string) *Sync {
	return &Sync{
		db: db,
		ua: "bitsmith/1.0 (+" + siteURL + ")",
		client: &http.Client{
			Timeout: 20 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}
				if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
					return errors.New("bad redirect")
				}
				return nil
			},
		},
	}
}

func (s *Sync) RefreshAll(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	feeds, err := s.db.ListFeeds(ctx)
	if err != nil {
		log.Printf("feeds: list: %v", err)
		return
	}
	for _, f := range feeds {
		if !f.Enabled {
			continue
		}
		s.refreshLocked(ctx, f)
	}
}

func (s *Sync) RefreshOne(ctx context.Context, id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.db.GetFeed(ctx, id)
	if err != nil {
		log.Printf("feeds: get %d: %v", id, err)
		return
	}
	s.refreshLocked(ctx, f)
}

func (s *Sync) refreshLocked(ctx context.Context, f store.Feed) {
	items, errMsg := s.fetch(ctx, f.URL)
	if err := s.db.MarkFeedResult(ctx, f.ID, errMsg, items); err != nil {
		log.Printf("feeds: save %q: %v", f.Name, err)
		return
	}
	if errMsg != "" {
		log.Printf("feeds: %q: %s", f.Name, errMsg)
		return
	}
	log.Printf("feeds: %q: %d items", f.Name, len(items))
}

func (s *Sync) fetch(ctx context.Context, rawURL string) ([]store.IncomingItem, string) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, "Feed URL is not http or https"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "Could not fetch the feed"
	}
	req.Header.Set("User-Agent", s.ua)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, text/xml;q=0.9, */*;q=0.1")
	resp, err := s.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return nil, "Timed out"
		}
		return nil, "Could not reach the feed"
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "Returned status " + resp.Status
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20+1))
	if err != nil {
		return nil, "Could not read the feed"
	}
	if len(body) > 2<<20 {
		return nil, "Feed is too large"
	}
	parser := gofeed.NewParser()
	parsed, err := parser.Parse(bytes.NewReader(body))
	if err != nil || parsed == nil {
		return nil, "Could not parse the feed"
	}
	return normalize(parsed), ""
}

func normalize(parsed *gofeed.Feed) []store.IncomingItem {
	items := make([]store.IncomingItem, 0, len(parsed.Items))
	for _, it := range parsed.Items {
		if it == nil {
			continue
		}
		link := strings.TrimSpace(it.Link)
		lu, err := url.Parse(link)
		if err != nil || (lu.Scheme != "http" && lu.Scheme != "https") || lu.Host == "" {
			continue
		}
		guid := strings.TrimSpace(it.GUID)
		if guid == "" {
			guid = link
		}
		title := strings.TrimSpace(it.Title)
		if title == "" {
			title = "(untitled)"
		}
		title = truncate(collapse(title), 300)
		raw := it.Description
		if strings.TrimSpace(raw) == "" {
			raw = it.Content
		}
		snippet := truncate(collapse(htmlText(raw)), 240)
		var published time.Time
		if it.PublishedParsed != nil {
			published = it.PublishedParsed.UTC()
		} else if it.UpdatedParsed != nil {
			published = it.UpdatedParsed.UTC()
		}
		items = append(items, store.IncomingItem{
			GUID:        truncate(guid, 500),
			Title:       title,
			Link:        link,
			Snippet:     snippet,
			PublishedAt: published,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].PublishedAt.After(items[j].PublishedAt)
	})
	if len(items) > 40 {
		items = items[:40]
	}
	return items
}

func htmlText(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	node, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return s
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			b.WriteByte(' ')
		}
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style") {
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(node)
	return b.String()
}

func collapse(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	if n > 1 {
		return string(r[:n-1]) + "…"
	}
	return string(r[:n])
}
