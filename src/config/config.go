package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// RegistryMapping Registry映射配置
type RegistryMapping struct {
	Upstream string `toml:"upstream"`
	AuthHost string `toml:"authHost"`
	AuthType string `toml:"authType"`
	Enabled  bool   `toml:"enabled"`
}

type ArtifactCacheConfig struct {
	Dir            string `toml:"dir"`
	DockerBlobs    bool   `toml:"dockerBlobs"`
	GitHubReleases bool   `toml:"githubReleases"`
	MaxBytes       int64  `toml:"maxBytes"`
	MaxObjectBytes int64  `toml:"maxObjectBytes"`
	TTL            string `toml:"ttl"`
}

// AppConfig 应用配置结构体
type AppConfig struct {
	Server struct {
		Host             string   `toml:"host"`
		Port             int      `toml:"port"`
		FileSize         int64    `toml:"fileSize"`
		EnableH2C        bool     `toml:"enableH2C"`
		EnableFrontend   bool     `toml:"enableFrontend"`
		EnableStatus     bool     `toml:"enableStatus"`
		EnablePrometheus bool     `toml:"enablePrometheus"`
		TrustedProxies   []string `toml:"trustedProxies"`
	} `toml:"server"`

	RateLimit struct {
		RequestLimit int     `toml:"requestLimit"`
		PeriodHours  float64 `toml:"periodHours"`
	} `toml:"rateLimit"`

	Security struct {
		WhiteList []string `toml:"whiteList"`
		BlackList []string `toml:"blackList"`
	} `toml:"security"`

	Access struct {
		WhiteList     []string `toml:"whiteList"`
		BlackList     []string `toml:"blackList"`
		Proxy         string   `toml:"proxy"`
		EnableGistAPI bool     `toml:"enableGistAPI"`
	} `toml:"access"`

	Download struct {
		MaxImages     int    `toml:"maxImages"`
		MaxConcurrent int    `toml:"maxConcurrent"`
		IdleTimeout   string `toml:"idleTimeout"`
	} `toml:"download"`

	Registries map[string]RegistryMapping `toml:"registries"`

	ArtifactCache ArtifactCacheConfig `toml:"artifactCache"`

	TokenCache struct {
		Enabled    bool   `toml:"enabled"`
		DefaultTTL string `toml:"defaultTTL"`
		MaxEntries int    `toml:"maxEntries"`
		MaxBytes   int64  `toml:"maxBytes"`
	} `toml:"tokenCache"`
}

var (
	appConfig     *AppConfig
	appConfigLock sync.RWMutex

	cachedConfig     *AppConfig
	configCacheTime  time.Time
	configCacheTTL   = 5 * time.Second
	configCacheMutex sync.RWMutex
)

// DefaultConfig 返回默认配置
func DefaultConfig() *AppConfig {
	return &AppConfig{
		Server: struct {
			Host             string   `toml:"host"`
			Port             int      `toml:"port"`
			FileSize         int64    `toml:"fileSize"`
			EnableH2C        bool     `toml:"enableH2C"`
			EnableFrontend   bool     `toml:"enableFrontend"`
			EnableStatus     bool     `toml:"enableStatus"`
			EnablePrometheus bool     `toml:"enablePrometheus"`
			TrustedProxies   []string `toml:"trustedProxies"`
		}{
			Host:           "0.0.0.0",
			Port:           5000,
			FileSize:       2 * 1024 * 1024 * 1024,
			EnableH2C:      false,
			EnableFrontend: true,
			TrustedProxies: []string{"127.0.0.0/8", "::1/128"},
		},
		RateLimit: struct {
			RequestLimit int     `toml:"requestLimit"`
			PeriodHours  float64 `toml:"periodHours"`
		}{
			RequestLimit: 500,
			PeriodHours:  3.0,
		},
		Security: struct {
			WhiteList []string `toml:"whiteList"`
			BlackList []string `toml:"blackList"`
		}{
			WhiteList: []string{},
			BlackList: []string{},
		},
		Access: struct {
			WhiteList     []string `toml:"whiteList"`
			BlackList     []string `toml:"blackList"`
			Proxy         string   `toml:"proxy"`
			EnableGistAPI bool     `toml:"enableGistAPI"`
		}{
			WhiteList:     []string{},
			BlackList:     []string{},
			Proxy:         "",
			EnableGistAPI: false,
		},
		Download: struct {
			MaxImages     int    `toml:"maxImages"`
			MaxConcurrent int    `toml:"maxConcurrent"`
			IdleTimeout   string `toml:"idleTimeout"`
		}{
			MaxImages:   10,
			IdleTimeout: "2m",
		},
		Registries: map[string]RegistryMapping{
			"ghcr.io": {
				Upstream: "ghcr.io",
				AuthHost: "ghcr.io/token",
				AuthType: "github",
				Enabled:  true,
			},
			"gcr.io": {
				Upstream: "gcr.io",
				AuthHost: "gcr.io/v2/token",
				AuthType: "google",
				Enabled:  true,
			},
			"quay.io": {
				Upstream: "quay.io",
				AuthHost: "quay.io/v2/auth",
				AuthType: "quay",
				Enabled:  true,
			},
			"registry.k8s.io": {
				Upstream: "registry.k8s.io",
				AuthHost: "registry.k8s.io",
				AuthType: "anonymous",
				Enabled:  true,
			},
		},
		ArtifactCache: ArtifactCacheConfig{MaxBytes: 2 << 30, MaxObjectBytes: 256 << 20, TTL: "24h"},
		TokenCache: struct {
			Enabled    bool   `toml:"enabled"`
			DefaultTTL string `toml:"defaultTTL"`
			MaxEntries int    `toml:"maxEntries"`
			MaxBytes   int64  `toml:"maxBytes"`
		}{
			Enabled:    true,
			DefaultTTL: "20m",
			MaxEntries: 2048,
			MaxBytes:   32 << 20,
		},
	}
}

// GetConfig 安全地获取配置副本
func GetConfig() *AppConfig {
	configCacheMutex.RLock()
	if cachedConfig != nil && time.Since(configCacheTime) < configCacheTTL {
		config := cloneConfig(cachedConfig)
		configCacheMutex.RUnlock()
		return config
	}
	configCacheMutex.RUnlock()

	configCacheMutex.Lock()
	defer configCacheMutex.Unlock()

	if cachedConfig != nil && time.Since(configCacheTime) < configCacheTTL {
		return cloneConfig(cachedConfig)
	}

	appConfigLock.RLock()
	if appConfig == nil {
		appConfigLock.RUnlock()
		cachedConfig = DefaultConfig()
		configCacheTime = time.Now()
		return cloneConfig(cachedConfig)
	}

	configCopy := cloneConfig(appConfig)
	appConfigLock.RUnlock()

	cachedConfig = configCopy
	configCacheTime = time.Now()

	return cloneConfig(cachedConfig)
}

func cloneConfig(cfg *AppConfig) *AppConfig {
	if cfg == nil {
		return nil
	}

	configCopy := *cfg
	configCopy.Server.TrustedProxies = append([]string(nil), cfg.Server.TrustedProxies...)
	configCopy.Security.WhiteList = append([]string(nil), cfg.Security.WhiteList...)
	configCopy.Security.BlackList = append([]string(nil), cfg.Security.BlackList...)
	configCopy.Access.WhiteList = append([]string(nil), cfg.Access.WhiteList...)
	configCopy.Access.BlackList = append([]string(nil), cfg.Access.BlackList...)
	configCopy.Registries = make(map[string]RegistryMapping, len(cfg.Registries))
	for domain, mapping := range cfg.Registries {
		configCopy.Registries[domain] = mapping
	}

	return &configCopy
}

// setConfig 安全地设置配置
func setConfig(cfg *AppConfig) {
	appConfigLock.Lock()
	appConfig = cfg
	appConfigLock.Unlock()

	configCacheMutex.Lock()
	cachedConfig = nil
	configCacheMutex.Unlock()
}

func configFilePath() string {
	if path := strings.TrimSpace(os.Getenv("CONFIG_PATH")); path != "" {
		return path
	}
	return "config.toml"
}

func LoadConfig() error {
	cfg := DefaultConfig()
	path := configFilePath()

	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
		}
		fmt.Printf("未找到配置文件 %s，使用默认配置\n", path)
	} else if err := toml.Unmarshal(data, cfg); err != nil {
		return fmt.Errorf("解析配置文件 %s 失败: %w", path, err)
	}

	overrideFromEnv(cfg)
	if err := validateConfig(cfg); err != nil {
		return err
	}
	setConfig(cfg)

	return nil
}

// overrideFromEnv 从环境变量覆盖配置
func overrideFromEnv(cfg *AppConfig) {
	if val := os.Getenv("SERVER_HOST"); val != "" {
		cfg.Server.Host = val
	}
	if val := os.Getenv("SERVER_PORT"); val != "" {
		if port, err := strconv.Atoi(val); err == nil && port > 0 {
			cfg.Server.Port = port
		}
	}
	if val := os.Getenv("ENABLE_H2C"); val != "" {
		if enable, err := strconv.ParseBool(val); err == nil {
			cfg.Server.EnableH2C = enable
		}
	}
	if val := os.Getenv("ENABLE_FRONTEND"); val != "" {
		if enable, err := strconv.ParseBool(val); err == nil {
			cfg.Server.EnableFrontend = enable
		}
	}
	if val := os.Getenv("MAX_FILE_SIZE"); val != "" {
		if size, err := strconv.ParseInt(val, 10, 64); err == nil && size > 0 {
			cfg.Server.FileSize = size
		}
	}
	if val, ok := os.LookupEnv("TRUSTED_PROXIES"); ok {
		cfg.Server.TrustedProxies = splitCommaSeparated(val)
	}

	if val := os.Getenv("RATE_LIMIT"); val != "" {
		if limit, err := strconv.Atoi(val); err == nil && limit > 0 {
			cfg.RateLimit.RequestLimit = limit
		}
	}
	if val := os.Getenv("RATE_PERIOD_HOURS"); val != "" {
		if period, err := strconv.ParseFloat(val, 64); err == nil && period > 0 {
			cfg.RateLimit.PeriodHours = period
		}
	}

	if val := os.Getenv("IP_WHITELIST"); val != "" {
		cfg.Security.WhiteList = append(cfg.Security.WhiteList, strings.Split(val, ",")...)
	}
	if val := os.Getenv("IP_BLACKLIST"); val != "" {
		cfg.Security.BlackList = append(cfg.Security.BlackList, strings.Split(val, ",")...)
	}

	if val, ok := os.LookupEnv("ACCESS_PROXY"); ok {
		cfg.Access.Proxy = strings.TrimSpace(val)
	}
	if val := os.Getenv("ENABLE_GIST_API"); val != "" {
		if enable, err := strconv.ParseBool(val); err == nil {
			cfg.Access.EnableGistAPI = enable
		}
	}

	if val := os.Getenv("MAX_IMAGES"); val != "" {
		if maxImages, err := strconv.Atoi(val); err == nil && maxImages > 0 {
			cfg.Download.MaxImages = maxImages
		}
	}
}

func validateConfig(cfg *AppConfig) error {
	cache := cfg.ArtifactCache
	if cache.DockerBlobs || cache.GitHubReleases {
		ttl, err := time.ParseDuration(cache.TTL)
		if strings.TrimSpace(cache.Dir) == "" || cache.MaxBytes <= 0 || cache.MaxObjectBytes <= 0 || cache.MaxObjectBytes > cache.MaxBytes || err != nil || ttl <= 0 {
			return fmt.Errorf("invalid artifactCache directory, size limits or TTL")
		}
	}
	if d, err := time.ParseDuration(cfg.Download.IdleTimeout); err != nil || d < 0 {
		return fmt.Errorf("invalid download.idleTimeout")
	}
	if cfg.Download.MaxConcurrent < 0 || cfg.TokenCache.MaxEntries < 1 || cfg.TokenCache.MaxBytes < 1 {
		return fmt.Errorf("download.maxConcurrent must be nonnegative, tokenCache limits must be positive")
	}
	for _, proxy := range cfg.Server.TrustedProxies {
		proxy = strings.TrimSpace(proxy)
		if proxy == "" {
			return fmt.Errorf("server.trustedProxies contains an empty entry")
		}
		if net.ParseIP(proxy) != nil {
			continue
		}
		if _, _, err := net.ParseCIDR(proxy); err != nil {
			return fmt.Errorf("invalid server.trustedProxies entry %q: %w", proxy, err)
		}
	}
	return nil
}

func splitCommaSeparated(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}

	entries := strings.Split(value, ",")
	for index := range entries {
		entries[index] = strings.TrimSpace(entries[index])
	}
	return entries
}
