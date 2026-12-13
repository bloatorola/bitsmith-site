package config

import "testing"

func TestFromEnvRequiresPassword(t *testing.T) {
	t.Setenv("ADMIN_PASSWORD", "")
	if _, err := FromEnv(); err == nil {
		t.Fatal("expected missing password to fail")
	}
	t.Setenv("ADMIN_PASSWORD", "short")
	if _, err := FromEnv(); err == nil {
		t.Fatal("expected short password to fail")
	}
}

func TestFromEnvDefaults(t *testing.T) {
	t.Setenv("ADMIN_PASSWORD", "correct horse battery")
	t.Setenv("SITE_URL", "https://bitsmith.cc/")
	t.Setenv("CONTACT_PHONE", "")
	t.Setenv("CONTACT_FORM", "")
	t.Setenv("COOKIE_SECURE", "")
	t.Setenv("PORT", "")
	t.Setenv("DATA_DIR", t.TempDir())
	cfg, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SiteURL != "https://bitsmith.cc" {
		t.Fatalf("site url %s", cfg.SiteURL)
	}
	if !cfg.CookieSecure {
		t.Fatal("https site should set secure cookies")
	}
	if cfg.ContactPhone != "" || cfg.ContactForm {
		t.Fatal("phone and form should stay off")
	}
	if cfg.ContactEmail != "Devon@bitsmith.cc" {
		t.Fatalf("email %s", cfg.ContactEmail)
	}
	if cfg.Port != 8080 {
		t.Fatalf("port %d", cfg.Port)
	}
}

func TestFromEnvRejectsBadPhone(t *testing.T) {
	t.Setenv("ADMIN_PASSWORD", "correct horse battery")
	t.Setenv("CONTACT_PHONE", "call me maybe")
	if _, err := FromEnv(); err == nil {
		t.Fatal("expected bad phone to fail")
	}
}
