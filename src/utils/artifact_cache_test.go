package utils

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fillArtifact(t *testing.T, c *ArtifactCache, key, content, digest string, size int64, success bool) {
	t.Helper()
	r, finish := c.Fill(strings.NewReader(content), key, ArtifactMetadata{Size: size}, digest)
	_, err := io.Copy(io.Discard, r)
	finish(success && err == nil)
	if err != nil {
		t.Fatal(err)
	}
}

func TestArtifactCachePersistenceAndIntegrity(t *testing.T) {
	dir := t.TempDir()
	c, err := OpenArtifactCache(dir, 1024, 512, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	const content = "hello"
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(content)))
	fillArtifact(t, c, "good", content, digest, 5, true)
	fillArtifact(t, c, "wrong-digest", "other", digest, 5, true)
	fillArtifact(t, c, "truncated", content, "", 6, true)
	fillArtifact(t, c, "overflow", content, "", 4, true)
	fillArtifact(t, c, "canceled", content, "", 5, false)
	c, err = OpenArtifactCache(dir, 1024, 512, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"wrong-digest", "truncated", "overflow", "canceled"} {
		if a := c.Get(key, 0); a != nil {
			a.Close()
			t.Fatalf("invalid entry stored: %s", key)
		}
	}
	a := c.Get("good", 5)
	if a == nil {
		t.Fatal("valid entry lost on reopen")
	}
	defer a.Close()
	if body, err := io.ReadAll(a); err != nil || string(body) != content {
		t.Fatalf("cached body = %q, err = %v", body, err)
	}
}

func TestArtifactCacheBudgetAndActiveReader(t *testing.T) {
	c, err := OpenArtifactCache(t.TempDir(), 320, 180, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("x", 170)
	fillArtifact(t, c, "a", body, "", 170, true)
	a := c.Get("a", 0)
	if a == nil {
		t.Fatal("expected entry")
	}
	defer a.Close()
	fillArtifact(t, c, "b", body, "", 170, true)
	if b := c.Get("b", 0); b != nil {
		b.Close()
		t.Fatal("cache exceeded quota while a reader was open")
	}
	a.Close()
	fillArtifact(t, c, "b", body, "", 170, true)
	if replaced := c.Get("a", 0); replaced != nil {
		replaced.Close()
		t.Fatal("old entry was not evicted")
	}
	b := c.Get("b", 0)
	if b == nil {
		t.Fatal("expected replacement")
	}
	b.Close()
}

func TestArtifactCacheRejectsSameSizeCorruptionOnReopen(t *testing.T) {
	dir := t.TempDir()
	c, err := OpenArtifactCache(dir, 1024, 512, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	fillArtifact(t, c, "test", "hello", "", 5, true)
	key := artifactKey("test")
	e := c.entries[key]
	if e == nil {
		t.Fatal("entry not cached")
	}
	f, err := os.OpenFile(filepath.Join(c.dir, key+".bin"), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("j"), e.offset); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	c, err = OpenArtifactCache(dir, 1024, 512, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if a := c.Get("test", 0); a != nil {
		a.Close()
		t.Fatal("corrupt cache was accepted")
	}
}
