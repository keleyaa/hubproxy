package utils

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"expvar"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var artifactCacheEvents = expvar.NewMap("artifact_cache_events")

const cacheHeaderLimit = 8 << 10

type ArtifactMetadata struct {
	Header  http.Header
	Size    int64
	Expires time.Time
}

type artifactEntry struct {
	meta         ArtifactMetadata
	offset, size int64
	lastAccess   time.Time
	readers      int
}

// ArtifactCache only owns files in its dedicated subdirectory. Use one process per directory.
type ArtifactCache struct {
	dir                      string
	maxBytes, maxObjectBytes int64
	ttl                      time.Duration
	mu                       sync.Mutex
	entries                  map[string]*artifactEntry
	pending                  map[string]bool
	used                     int64
}

func OpenArtifactCache(dir string, maxBytes, maxObjectBytes int64, ttl time.Duration) (*ArtifactCache, error) {
	dir = filepath.Join(dir, "hubproxy-cache-v1")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	c := &ArtifactCache{dir: dir, maxBytes: maxBytes, maxObjectBytes: maxObjectBytes, ttl: ttl,
		entries: make(map[string]*artifactEntry), pending: make(map[string]bool)}
	for _, f := range files {
		name := f.Name()
		if !f.Type().IsRegular() {
			continue
		}
		if strings.HasPrefix(name, ".partial-") {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				return nil, err
			}
			continue
		}
		key, ok := strings.CutSuffix(name, ".bin")
		if !ok || len(key) != 64 {
			continue
		}
		if _, err := hex.DecodeString(key); err != nil {
			continue
		}
		entry, err := readArtifactEntry(filepath.Join(dir, name))
		if err != nil || entry.meta.Size > maxObjectBytes || !time.Now().Before(entry.meta.Expires) {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				return nil, err
			}
			continue
		}
		c.entries[key] = entry
		c.used += entry.size
	}
	if !c.makeRoomLocked(0) {
		return nil, errors.New("could not enforce disk cache quota")
	}
	return c, nil
}

func readArtifactEntry(path string) (*artifactEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	header, err := bufio.NewReaderSize(f, cacheHeaderLimit).ReadSlice('\n')
	if err != nil {
		return nil, err
	}
	var meta ArtifactMetadata
	off := int64(len(header))
	if json.Unmarshal(header, &meta) != nil || meta.Size <= 0 || info.Size()-off-sha256.Size != meta.Size {
		return nil, io.ErrUnexpectedEOF
	}
	sum := sha256.New()
	sum.Write(header)
	if _, err := io.Copy(sum, io.NewSectionReader(f, off, meta.Size)); err != nil {
		return nil, err
	}
	var expected [sha256.Size]byte
	if _, err := f.ReadAt(expected[:], off+meta.Size); err != nil {
		return nil, err
	}
	if !bytes.Equal(sum.Sum(nil), expected[:]) {
		return nil, errors.New("cache checksum mismatch")
	}
	return &artifactEntry{meta: meta, offset: off, size: info.Size(), lastAccess: info.ModTime()}, nil
}

func (c *ArtifactCache) makeRoomLocked(needed int64) bool {
	if needed > c.maxBytes {
		return false
	}
	if c.used <= c.maxBytes-needed {
		return true
	}
	keys := make([]string, 0, len(c.entries))
	for key, e := range c.entries {
		if e.readers == 0 {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return c.entries[keys[i]].lastAccess.Before(c.entries[keys[j]].lastAccess) })
	for _, key := range keys {
		c.removeLocked(key, c.entries[key])
		if c.used <= c.maxBytes-needed {
			return true
		}
	}
	return false
}

func (c *ArtifactCache) removeLocked(key string, e *artifactEntry) {
	if e.readers != 0 {
		return
	}
	if err := os.Remove(filepath.Join(c.dir, key+".bin")); err == nil || os.IsNotExist(err) {
		delete(c.entries, key)
		c.used -= e.size
		artifactCacheEvents.Add("evicted", 1)
	}
}

func artifactKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

type Artifact struct {
	*io.SectionReader
	Header http.Header
	close  func()
}

func (a *Artifact) Close() { a.close() }

func (c *ArtifactCache) Get(key string, sizeLimit int64) *Artifact {
	key = artifactKey(key)
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	if e != nil {
		if !time.Now().Before(e.meta.Expires) {
			c.removeLocked(key, e)
		} else if sizeLimit == 0 || e.meta.Size <= sizeLimit {
			f, err := os.Open(filepath.Join(c.dir, key+".bin"))
			if err == nil {
				e.readers++
				e.lastAccess = time.Now()
				artifactCacheEvents.Add("hit", 1)
				return &Artifact{SectionReader: io.NewSectionReader(f, e.offset, e.meta.Size), Header: e.meta.Header.Clone(), close: sync.OnceFunc(func() {
					f.Close()
					c.mu.Lock()
					e.readers--
					c.mu.Unlock()
				})}
			}
			c.removeLocked(key, e)
		}
	}
	artifactCacheEvents.Add("miss", 1)
	return nil
}

// Fill tees a known-length response to disk, without failing the client if caching fails.
// Only the first transfer for a key writes a temp file; other requests still go upstream.
func (c *ArtifactCache) Fill(src io.Reader, key string, meta ArtifactMetadata, digest string) (io.Reader, func(bool)) {
	noop := func(bool) {}
	if meta.Size <= 0 || meta.Size > c.maxObjectBytes {
		return src, noop
	}
	now := time.Now()
	if ttl := now.Add(c.ttl); meta.Expires.IsZero() || ttl.Before(meta.Expires) {
		meta.Expires = ttl
	}
	if !meta.Expires.After(now) {
		return src, noop
	}
	header, err := json.Marshal(meta)
	if err != nil || len(header)+1 > cacheHeaderLimit {
		return src, noop
	}
	header = append(header, '\n')
	if int64(len(header))+sha256.Size > c.maxBytes-meta.Size {
		return src, noop
	}
	needed := int64(len(header)) + meta.Size + sha256.Size
	key = artifactKey(key)
	c.mu.Lock()
	if c.pending[key] || c.entries[key] != nil || !c.makeRoomLocked(needed) {
		c.mu.Unlock()
		return src, noop
	}
	c.pending[key] = true
	c.used += needed
	c.mu.Unlock()
	f, err := os.CreateTemp(c.dir, ".partial-*")
	if err == nil {
		_, err = f.Write(header)
	}
	if err != nil {
		if f != nil {
			f.Close()
			c.discardFill(key, needed, f.Name())
		} else {
			c.endFill(key, needed, nil)
		}
		artifactCacheEvents.Add("write_error", 1)
		return src, noop
	}
	fill := &artifactFill{file: f, remaining: meta.Size, hash: sha256.New(), fileHash: sha256.New()}
	fill.fileHash.Write(header)
	finish := func(success bool) {
		valid := success && !fill.failed && fill.remaining == 0 && time.Now().Before(meta.Expires) &&
			(digest == "" || "sha256:"+hex.EncodeToString(fill.hash.Sum(nil)) == digest)
		if valid {
			_, err = f.Write(fill.fileHash.Sum(nil))
			valid = err == nil
		}
		if closeErr := f.Close(); closeErr != nil {
			valid = false
		}
		if valid {
			if err := os.Rename(f.Name(), filepath.Join(c.dir, key+".bin")); err == nil {
				c.endFill(key, needed, &artifactEntry{meta: meta, offset: int64(len(header)), size: needed, lastAccess: time.Now()})
				artifactCacheEvents.Add("stored", 1)
				return
			}
		}
		c.discardFill(key, needed, f.Name())
		artifactCacheEvents.Add("discarded", 1)
	}
	return io.TeeReader(src, fill), finish
}

func (c *ArtifactCache) discardFill(key string, size int64, path string) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		// 文件仍在磁盘上时不能释放配额；下次启动会重试删除。
		artifactCacheEvents.Add("cleanup_error", 1)
		size = 0
	}
	c.endFill(key, size, nil)
}

func (c *ArtifactCache) endFill(key string, size int64, e *artifactEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.pending, key)
	if e == nil {
		c.used -= size
	} else {
		c.entries[key] = e
	}
}

type artifactFill struct {
	file      *os.File
	remaining int64
	hash      hash.Hash
	fileHash  hash.Hash
	failed    bool
}

func (w *artifactFill) Write(p []byte) (int, error) {
	if !w.failed {
		if int64(len(p)) > w.remaining {
			w.failed = true
		} else if _, err := w.file.Write(p); err != nil {
			w.failed = true
		} else {
			w.remaining -= int64(len(p))
			w.hash.Write(p)
			w.fileHash.Write(p)
		}
	}
	return len(p), nil
}

func (c *ArtifactCache) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			c.mu.Lock()
			for key, e := range c.entries {
				if !now.Before(e.meta.Expires) {
					c.removeLocked(key, e)
				}
			}
			c.mu.Unlock()
		}
	}
}
