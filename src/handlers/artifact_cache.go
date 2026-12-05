package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"hubproxy/config"
	"hubproxy/utils"
)

var dockerBlobCache, releaseAssetCache *utils.ArtifactCache

func InitArtifactCache(ctx context.Context, cfg config.ArtifactCacheConfig) error {
	if !cfg.DockerBlobs && !cfg.GitHubReleases {
		return nil
	}
	ttl, err := time.ParseDuration(cfg.TTL)
	if err != nil {
		return err
	}
	cache, err := utils.OpenArtifactCache(cfg.Dir, cfg.MaxBytes, cfg.MaxObjectBytes, ttl)
	if err != nil {
		return err
	}
	if cfg.DockerBlobs {
		dockerBlobCache = cache
	}
	if cfg.GitHubReleases {
		releaseAssetCache = cache
	}
	go cache.Run(ctx)
	return nil
}

func anonymousCacheRequest(req *http.Request) bool {
	for _, h := range []string{"Authorization", "Proxy-Authorization", "Cookie", "Cookie2"} {
		if len(req.Header.Values(h)) != 0 {
			return false
		}
	}
	return true
}

func serveArtifact(c *gin.Context, a *utils.Artifact) {
	defer a.Close()
	for key, values := range a.Header {
		c.Writer.Header()[key] = values
	}
	modtime, _ := http.ParseTime(a.Header.Get("Last-Modified"))
	http.ServeContent(c.Writer, c.Request, "", modtime, a)
}
