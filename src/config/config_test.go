package config

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestLoadConfigUsesConfigPathAndEnvOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.toml")
	data := []byte(`
[server]
host = "127.0.0.1"
port = 5999

[access]
proxy = "socks5://127.0.0.1:1080"
enableGistAPI = false
`)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CONFIG_PATH", path)
	t.Setenv("SERVER_PORT", "6001")
	t.Setenv("ACCESS_PROXY", "")
	t.Setenv("ENABLE_GIST_API", "true")

	if err := LoadConfig(); err != nil {
		t.Fatal(err)
	}

	cfg := GetConfig()
	if cfg.Server.Host != "127.0.0.1" {
		t.Fatalf("Server.Host = %q", cfg.Server.Host)
	}
	if cfg.Server.Port != 6001 {
		t.Fatalf("Server.Port = %d, want 6001", cfg.Server.Port)
	}
	if cfg.Access.Proxy != "" {
		t.Fatalf("Access.Proxy = %q, want empty override", cfg.Access.Proxy)
	}
	if !cfg.Access.EnableGistAPI {
		t.Fatal("Access.EnableGistAPI = false, want true environment override")
	}
}

func TestGetConfigReturnsIndependentCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[server]\ntrustedProxies = [\"127.0.0.1/32\"]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", path)
	if err := LoadConfig(); err != nil {
		t.Fatal(err)
	}

	first := GetConfig()
	first.Server.TrustedProxies[0] = "10.0.0.0/8"
	delete(first.Registries, "ghcr.io")

	second := GetConfig()
	if got := second.Server.TrustedProxies[0]; got != "127.0.0.1/32" {
		t.Fatalf("cached trusted proxy mutated through returned config: %q", got)
	}
	if _, ok := second.Registries["ghcr.io"]; !ok {
		t.Fatal("cached registry map mutated through returned config")
	}
}

func TestConfigConcurrentReadWriteDoesNotDeadlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[server]\nport = 5000\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", path)
	if err := LoadConfig(); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_ = GetConfig()
			}
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				if err := LoadConfig(); err != nil {
					t.Errorf("LoadConfig() error: %v", err)
					return
				}
			}
		}()
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("concurrent config access deadlocked")
	}
}

func TestLoadConfigReturnsReadErrors(t *testing.T) {
	path := t.TempDir()
	t.Setenv("CONFIG_PATH", path)

	if err := LoadConfig(); err == nil {
		t.Fatal("LoadConfig() succeeded for a directory path")
	}
}

func TestLoadConfigRejectsInvalidTrustedProxy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[server]\ntrustedProxies = [\"not-an-ip\"]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONFIG_PATH", path)

	if err := LoadConfig(); err == nil {
		t.Fatal("LoadConfig() accepted an invalid trusted proxy")
	}
}
