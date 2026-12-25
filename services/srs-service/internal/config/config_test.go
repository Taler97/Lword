package config

import "testing"

func requiredEnv(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"SRS_DATABASE_URL":          "postgres://test",
		"SRS_AUTH_BASE_URL":         "http://127.0.0.1:8001",
		"SRS_SERVICE_CLIENT_ID":     "srs-test",
		"SRS_SERVICE_CLIENT_SECRET": "test-secret",
	} {
		t.Setenv(k, v)
	}
}

func TestDefaultServiceAddressesAreCanonical(t *testing.T) {
	requiredEnv(t)
	for _, k := range []string{"SRS_LISTEN_ADDR", "SRS_USER_SERVICE_URL", "SRS_WORD_SERVICE_URL", "SRS_TRAIN_SERVICE_URL"} {
		t.Setenv(k, "")
	}
	c, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if c.ListenAddr != ":8003" {
		t.Fatalf("ListenAddr = %q, want :8003 (user-service owns 8002)", c.ListenAddr)
	}
	if c.UserServiceURL != "http://127.0.0.1:8002" {
		t.Errorf("UserServiceURL = %q, want http://127.0.0.1:8002", c.UserServiceURL)
	}
	if c.WordServiceURL != "http://127.0.0.1:3002" {
		t.Errorf("WordServiceURL = %q, want http://127.0.0.1:3002", c.WordServiceURL)
	}
	if c.TrainServiceURL != "http://127.0.0.1:8005" {
		t.Errorf("TrainServiceURL = %q, want http://127.0.0.1:8005", c.TrainServiceURL)
	}
	if c.JWKSURL != "http://127.0.0.1:8001/auth/.well-known/jwks.json" {
		t.Errorf("JWKSURL = %q, want auth-service derived JWKS", c.JWKSURL)
	}
}

func TestAddressOverrides(t *testing.T) {
	requiredEnv(t)
	t.Setenv("SRS_LISTEN_ADDR", "127.0.0.1:18003")
	t.Setenv("SRS_USER_SERVICE_URL", "http://127.0.0.1:18002")
	t.Setenv("SRS_WORD_SERVICE_URL", "http://127.0.0.1:13002")
	t.Setenv("SRS_TRAIN_SERVICE_URL", "http://127.0.0.1:18005")
	c, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if c.ListenAddr != "127.0.0.1:18003" || c.UserServiceURL != "http://127.0.0.1:18002" || c.WordServiceURL != "http://127.0.0.1:13002" || c.TrainServiceURL != "http://127.0.0.1:18005" {
		t.Fatalf("overrides not applied: %+v", c)
	}
}

func TestBookSwitchResetFlagDefaultsOffAndReadsBoolean(t *testing.T) {
	requiredEnv(t)
	t.Setenv("SRS_BOOK_SWITCH_RESET_ENABLED", "")
	c, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if c.BookSwitchResetEnabled {
		t.Fatal("SRS_BOOK_SWITCH_RESET_ENABLED must default to false")
	}
	t.Setenv("SRS_BOOK_SWITCH_RESET_ENABLED", "true")
	c, err = Load()
	if err != nil {
		t.Fatalf("Load() with flag error = %v", err)
	}
	if !c.BookSwitchResetEnabled {
		t.Fatal("SRS_BOOK_SWITCH_RESET_ENABLED=true did not enable the feature")
	}
}
