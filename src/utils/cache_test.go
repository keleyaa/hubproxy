package utils

import (
	"hubproxy/config"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUniversalCacheSetGetAndExpire(t *testing.T) {
	cache := &UniversalCache{}

	cache.Set("k", []byte("v"), "text/plain", map[string]string{"X-Test": "1"}, time.Minute)
	if got := cache.Get("k"); got == nil || string(got.Data) != "v" || got.Headers["X-Test"] != "1" {
		t.Fatalf("cache hit mismatch: %#v", got)
	}

	cache.Set("expired", []byte("v"), "", nil, -time.Second)
	if got := cache.Get("expired"); got != nil {
		t.Fatalf("expired item returned: %#v", got)
	}
}

func TestTokenCacheHelpers(t *testing.T) {
	cache := &UniversalCache{}
	cache.SetToken("token", `{"token":"abc"}`, time.Minute)

	if got := cache.GetToken("token"); got != `{"token":"abc"}` {
		t.Fatalf("GetToken = %q", got)
	}
}

func TestExtractTTLFromResponse(t *testing.T) {
	ttl := ExtractTTLFromResponse([]byte(`{"expires_in":3600}`))
	if ttl != 55*time.Minute {
		t.Fatalf("TTL = %s, want 55m", ttl)
	}

	if ttl := ExtractTTLFromResponse([]byte(`{}`)); ttl != 30*time.Minute {
		t.Fatalf("default TTL = %s", ttl)
	}
	if ttl := ExtractTTLFromResponse([]byte(`{"expires_in":300}`)); ttl != 0 {
		t.Fatalf("short-lived token TTL = %s, want 0", ttl)
	}
	if ttl := ExtractTTLFromResponse([]byte(`{"expires_in":0}`)); ttl != 0 {
		t.Fatalf("expired token TTL = %s, want 0", ttl)
	}
	if ttl := ExtractTTLFromResponse([]byte(`{"expires_in":600}`)); ttl != 5*time.Minute {
		t.Fatalf("token TTL = %s, want 5m", ttl)
	}
}

func TestBuildCacheKeyStable(t *testing.T) {
	a := BuildCacheKey("p", "query")
	b := BuildCacheKey("p", "query")
	c := BuildCacheKey("p", "other")
	if a != b || a == c {
		t.Fatalf("unexpected keys: %q %q %q", a, b, c)
	}
}

func TestCacheBounds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[tokenCache]\nmaxEntries = 2\nmaxBytes = 4\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := config.LoadConfig(); err != nil {
			t.Error(err)
		}
	})
	t.Setenv("CONFIG_PATH", path)
	if err := config.LoadConfig(); err != nil {
		t.Fatal(err)
	}

	c := &UniversalCache{}
	c.Set("a", []byte("abc"), "", nil, time.Minute)
	c.Set("b", []byte("xx"), "", nil, time.Minute)
	if c.Get("b") != nil {
		t.Fatal("cache exceeded byte limit")
	}
	c.Set("b", []byte("x"), "", nil, time.Minute)
	c.Set("c", nil, "", nil, time.Minute)
	if c.Get("c") != nil {
		t.Fatal("cache exceeded entry limit")
	}
	c.cleanup(time.Now().Add(2 * time.Minute))
	c.Set("c", []byte("abcd"), "", nil, time.Minute)
	if c.Get("c") == nil {
		t.Fatal("expired data did not release capacity")
	}
}
