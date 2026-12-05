package utils

import (
	"crypto/md5"
	"encoding/json"
	"expvar"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"hubproxy/config"
)

var cacheEvents = expvar.NewMap("memory_cache_events")

// CachedItem 通用缓存项
type CachedItem struct {
	Data        []byte
	ContentType string
	Headers     map[string]string
	ExpiresAt   time.Time
}

// UniversalCache 使用容量限制保护服务内存；达到上限时不接纳新条目。
type UniversalCache struct {
	mu    sync.Mutex
	cache map[string]*CachedItem
	bytes int64
}

var GlobalCache = &UniversalCache{}

func (c *UniversalCache) deleteLocked(key string) {
	if item := c.cache[key]; item != nil {
		c.bytes -= int64(len(item.Data))
		delete(c.cache, key)
	}
}

func (c *UniversalCache) Get(key string) *CachedItem {
	c.mu.Lock()
	defer c.mu.Unlock()
	if item := c.cache[key]; item != nil {
		if time.Now().Before(item.ExpiresAt) {
			cacheEvents.Add("hit", 1)
			return item
		}
		c.deleteLocked(key)
	}
	cacheEvents.Add("miss", 1)
	return nil
}

func (c *UniversalCache) Set(key string, data []byte, contentType string, headers map[string]string, ttl time.Duration) {
	limits := config.GetConfig().TokenCache
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deleteLocked(key)
	if ttl <= 0 || int64(len(data)) > limits.MaxBytes || len(c.cache) >= limits.MaxEntries || int64(len(data)) > limits.MaxBytes-c.bytes {
		cacheEvents.Add("rejected", 1)
		return
	}
	if c.cache == nil {
		c.cache = make(map[string]*CachedItem)
	}
	c.cache[key] = &CachedItem{Data: data, ContentType: contentType, Headers: headers, ExpiresAt: time.Now().Add(ttl)}
	c.bytes += int64(len(data))
}

func (c *UniversalCache) cleanup(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, item := range c.cache {
		if !now.Before(item.ExpiresAt) {
			c.deleteLocked(key)
		}
	}
}

func (c *UniversalCache) GetToken(key string) string {
	if item := c.Get(key); item != nil {
		return string(item.Data)
	}
	return ""
}

func (c *UniversalCache) SetToken(key, token string, ttl time.Duration) {
	c.Set(key, []byte(token), "application/json", nil, ttl)
}

// BuildCacheKey 构建稳定的缓存key
func BuildCacheKey(prefix, query string) string {
	return fmt.Sprintf("%s:%x", prefix, md5.Sum([]byte(query)))
}

func BuildTokenCacheKey(query string) string {
	return BuildCacheKey("token", query)
}

func BuildManifestCacheKey(imageRef, reference string) string {
	key := fmt.Sprintf("%s:%s", imageRef, reference)
	return BuildCacheKey("manifest", key)
}

func GetManifestTTL(reference string) time.Duration {
	cfg := config.GetConfig()
	defaultTTL := 30 * time.Minute
	if cfg.TokenCache.DefaultTTL != "" {
		if parsed, err := time.ParseDuration(cfg.TokenCache.DefaultTTL); err == nil {
			defaultTTL = parsed
		}
	}

	if strings.HasPrefix(reference, "sha256:") {
		return 24 * time.Hour
	}

	if reference == "latest" || reference == "main" || reference == "master" ||
		reference == "dev" || reference == "develop" {
		return 10 * time.Minute
	}

	return defaultTTL
}

// ExtractTTLFromResponse 从响应中智能提取TTL
func ExtractTTLFromResponse(responseBody []byte) time.Duration {
	var tokenResp struct {
		ExpiresIn *int `json:"expires_in"`
	}

	defaultTTL := 30 * time.Minute

	if json.Unmarshal(responseBody, &tokenResp) == nil && tokenResp.ExpiresIn != nil {
		safeTTL := time.Duration(*tokenResp.ExpiresIn-300) * time.Second
		if safeTTL > 0 {
			return safeTTL
		}
		return 0
	}

	return defaultTTL
}

func WriteTokenResponse(c *gin.Context, cachedBody string) {
	c.Header("Content-Type", "application/json")
	c.String(200, cachedBody)
}

func WriteCachedResponse(c *gin.Context, item *CachedItem) {
	if item.ContentType != "" {
		c.Header("Content-Type", item.ContentType)
	}

	for key, value := range item.Headers {
		c.Header(key, value)
	}

	c.Data(200, item.ContentType, item.Data)
}

// IsCacheEnabled 检查缓存是否启用
func IsCacheEnabled() bool {
	cfg := config.GetConfig()
	return cfg.TokenCache.Enabled
}

// IsTokenCacheEnabled 检查token缓存是否启用
func IsTokenCacheEnabled() bool {
	return IsCacheEnabled()
}

// 定期清理过期缓存
func init() {
	go func() {
		ticker := time.NewTicker(20 * time.Minute)
		defer ticker.Stop()
		for now := range ticker.C {
			GlobalCache.cleanup(now)
		}
	}()
}
