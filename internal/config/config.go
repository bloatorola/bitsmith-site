package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Config is the process environment. The admin password is never logged.
type Config struct {
	Port            int
	DataDir         string
	SiteURL         string
	AdminPassword   string
	ContactEmail    string
	ContactLocation string
	ContactPhone    string
	ContactForm     bool
	FeedRefresh     time.Duration
	TrustProxy      bool
	CookieSecure    bool
}

func FromEnv() (Config, error) {
	var cfg Config
	var err error

	cfg.Port, err = envInt("PORT", 8080)
	if err != nil {
		return cfg, err
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return cfg, fmt.Errorf("PORT must be between 1 and 65535")
	}

	cfg.DataDir = strings.TrimSpace(os.Getenv("DATA_DIR"))
	if cfg.DataDir == "" {
		cfg.DataDir = "data"
	}

	cfg.AdminPassword = os.Getenv("ADMIN_PASSWORD")
	if strings.TrimSpace(cfg.AdminPassword) == "" {
		return cfg, fmt.Errorf("ADMIN_PASSWORD is required")
	}
	n := utf8.RuneCountInString(cfg.AdminPassword)
	if n < 12 {
		return cfg, fmt.Errorf("ADMIN_PASSWORD must be at least 12 characters")
	}
	if n > 200 {
		return cfg, fmt.Errorf("ADMIN_PASSWORD must be at most 200 characters")
	}
	if strings.ContainsAny(cfg.AdminPassword, "\r\n\x00") {
		return cfg, fmt.Errorf("ADMIN_PASSWORD contains a character that is not allowed")
	}

	site := strings.TrimSpace(os.Getenv("SITE_URL"))
	if site == "" {
		site = "http://localhost:8080"
	}
	u, err := url.Parse(site)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return cfg, fmt.Errorf("SITE_URL must be an absolute http or https URL")
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.Path = strings.TrimRight(u.Path, "/")
	cfg.SiteURL = u.String()

	cfg.ContactEmail = strings.TrimSpace(os.Getenv("CONTACT_EMAIL"))
	if cfg.ContactEmail == "" {
		cfg.ContactEmail = "Devon@bitsmith.cc"
	}
	if !validEmail(cfg.ContactEmail) {
		return cfg, fmt.Errorf("CONTACT_EMAIL is not a usable email address")
	}

	cfg.ContactLocation = strings.TrimSpace(os.Getenv("CONTACT_LOCATION"))
	if cfg.ContactLocation == "" {
		cfg.ContactLocation = "Chattanooga, TN"
	}
	if utf8.RuneCountInString(cfg.ContactLocation) > 80 {
		return cfg, fmt.Errorf("CONTACT_LOCATION is too long")
	}

	cfg.ContactPhone = strings.TrimSpace(os.Getenv("CONTACT_PHONE"))
	if cfg.ContactPhone != "" {
		if utf8.RuneCountInString(cfg.ContactPhone) > 40 || !validPhone(cfg.ContactPhone) {
			return cfg, fmt.Errorf("CONTACT_PHONE may only contain digits, spaces, and + ( ) -")
		}
	}

	cfg.ContactForm, err = envBool("CONTACT_FORM", false)
	if err != nil {
		return cfg, err
	}

	mins, err := envInt("FEED_REFRESH_MINUTES", 30)
	if err != nil {
		return cfg, err
	}
	if mins < 5 {
		mins = 5
	}
	if mins > 24*60 {
		mins = 24 * 60
	}
	cfg.FeedRefresh = time.Duration(mins) * time.Minute

	cfg.TrustProxy, err = envBool("TRUST_PROXY", false)
	if err != nil {
		return cfg, err
	}

	if raw, ok := os.LookupEnv("COOKIE_SECURE"); ok && strings.TrimSpace(raw) != "" {
		cfg.CookieSecure, err = envBool("COOKIE_SECURE", false)
		if err != nil {
			return cfg, err
		}
	} else {
		cfg.CookieSecure = u.Scheme == "https"
	}

	return cfg, nil
}

func envInt(key string, def int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be a number", key)
	}
	return n, nil
}

func envBool(key string, def bool) (bool, error) {
	raw, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return def, nil
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be true or false", key)
	}
}

func validEmail(s string) bool {
	if len(s) > 200 || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	parts := strings.Split(s, "@")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}
	return strings.Contains(parts[1], ".")
}

func validPhone(s string) bool {
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
		case r == '+' || r == '-' || r == '(' || r == ')' || r == ' ' || r == '.':
		default:
			return false
		}
	}
	digits := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	return digits >= 7
}
