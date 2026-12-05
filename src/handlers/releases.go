package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"hubproxy/utils"
)

var releaseOwner = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{0,38}$`)
var releaseRepo = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,100}$`)

const releasePageSize = 10

type releaseAsset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest,omitempty"`
	URL    string `json:"url"`
}

type releaseItem struct {
	Tag         string         `json:"tag"`
	Name        string         `json:"name"`
	PublishedAt time.Time      `json:"published_at"`
	Prerelease  bool           `json:"prerelease"`
	Assets      []releaseAsset `json:"assets"`
}

type releaseList struct {
	Releases []releaseItem `json:"releases"`
	HasMore  bool          `json:"has_more"`
}

func RegisterReleaseRoute(router *gin.Engine) {
	router.GET("/api/releases/:owner/:repo", func(c *gin.Context) {
		owner, repo := c.Param("owner"), c.Param("repo")
		page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
		if !releaseOwner.MatchString(owner) || !releaseRepo.MatchString(repo) || repo == "." || repo == ".." || err != nil || page < 1 || page > 100 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请输入有效的 GitHub 仓库与页码"})
			return
		}
		if allowed, reason := utils.GlobalAccessController.CheckGitHubAccess([]string{owner, repo}); !allowed {
			c.JSON(http.StatusForbidden, gin.H{"error": reason})
			return
		}
		key := utils.BuildCacheKey("releases", strings.ToLower(owner+"/"+repo)+":"+strconv.Itoa(page))
		if utils.IsCacheEnabled() {
			if entry := utils.GlobalCache.Get(key); entry != nil {
				utils.WriteCachedResponse(c, entry)
				return
			}
		}
		result, status := fetchReleases(c.Request, utils.GetSearchHTTPClient(), owner, repo, page)
		if status != http.StatusOK {
			msg := "暂时无法获取 GitHub Release，稍后重试"
			if status == http.StatusNotFound {
				msg = "仓库不存在或未公开"
			}
			if status == http.StatusTooManyRequests {
				msg = "GitHub API 请求受限，请稍后重试"
			}
			c.JSON(status, gin.H{"error": msg})
			return
		}
		data, err := json.Marshal(result)
		if err != nil {
			c.Status(http.StatusBadGateway)
			return
		}
		if utils.IsCacheEnabled() {
			utils.GlobalCache.Set(key, data, "application/json", nil, 5*time.Minute)
		}
		c.Data(http.StatusOK, "application/json", data)
	})
}

func fetchReleases(req *http.Request, originalClient *http.Client, owner, repo string, page int) (releaseList, int) {
	var result releaseList
	upstream := fmt.Sprintf("https://api.github.com/repos/%s/%s/releases?per_page=%d&page=%d", url.PathEscape(owner), url.PathEscape(repo), releasePageSize, page)
	proxyReq, err := http.NewRequestWithContext(req.Context(), http.MethodGet, upstream, nil)
	if err != nil {
		return result, http.StatusBadGateway
	}
	proxyReq.Header.Set("Accept", "application/vnd.github+json")
	proxyReq.Header.Set("User-Agent", "HubProxy")
	client := &http.Client{Transport: originalClient.Transport, Timeout: originalClient.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(proxyReq)
	if err != nil {
		return result, http.StatusBadGateway
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return result, http.StatusNotFound
	case http.StatusForbidden, http.StatusTooManyRequests:
		return result, http.StatusTooManyRequests
	case http.StatusOK:
	default:
		return result, http.StatusBadGateway
	}
	const maxResponse = 2 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(data) > maxResponse {
		return result, http.StatusBadGateway
	}
	var releases []struct {
		Tag         string    `json:"tag_name"`
		Name        string    `json:"name"`
		PublishedAt time.Time `json:"published_at"`
		Prerelease  bool      `json:"prerelease"`
		Draft       bool      `json:"draft"`
		Assets      []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
			State  string `json:"state"`
			Size   int64  `json:"size"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(data, &releases); err != nil {
		return result, http.StatusBadGateway
	}
	result.Releases = make([]releaseItem, 0, len(releases))
	for _, release := range releases {
		if release.Draft {
			continue
		}
		item := releaseItem{Tag: release.Tag, Name: release.Name, PublishedAt: release.PublishedAt, Prerelease: release.Prerelease, Assets: []releaseAsset{}}
		for _, asset := range release.Assets {
			if asset.State != "uploaded" || !isGitHubReleaseURL(asset.URL) || asset.Size < 0 {
				continue
			}
			u, _ := url.Parse(asset.URL)
			parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
			if !strings.EqualFold(parts[0], owner) || !strings.EqualFold(parts[1], repo) {
				continue
			}
			item.Assets = append(item.Assets, releaseAsset{Name: asset.Name, Size: asset.Size, Digest: asset.Digest, URL: "/" + asset.URL})
		}
		result.Releases = append(result.Releases, item)
	}
	for _, link := range resp.Header.Values("Link") {
		if strings.Contains(link, `rel="next"`) && page < 100 {
			result.HasMore = true
		}
	}
	return result, http.StatusOK
}
