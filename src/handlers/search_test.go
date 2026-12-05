package handlers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestNormalizeRepository(t *testing.T) {
	official := &Repository{Name: "nginx", IsOfficial: true}
	normalizeRepository(official)
	if official.Namespace != "library" || official.Name != "library/nginx" {
		t.Fatalf("official normalized to %#v", official)
	}

	userRepo := &Repository{Name: "owner/app", RepoOwner: "owner"}
	normalizeRepository(userRepo)
	if userRepo.Namespace != "owner" || userRepo.Name != "app" {
		t.Fatalf("user repo normalized to %#v", userRepo)
	}
}

func TestParsePaginationParams(t *testing.T) {
	gin.SetMode(gin.TestMode)
	req := httptest.NewRequest(http.MethodGet, "/?page=3&page_size=50", nil)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = req

	page, pageSize := parsePaginationParams(c, 25)
	if page != 3 || pageSize != 50 {
		t.Fatalf("pagination = %d %d", page, pageSize)
	}
}

func TestParsePaginationParamsClampsInvalidValues(t *testing.T) {
	gin.SetMode(gin.TestMode)
	req := httptest.NewRequest(http.MethodGet, "/?page=-3&page_size=1000", nil)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = req

	page, pageSize := parsePaginationParams(c, 25)
	if page != 1 || pageSize != maxPageSize {
		t.Fatalf("pagination = %d %d, want 1 %d", page, pageSize, maxPageSize)
	}
}

func TestSearchCacheExpires(t *testing.T) {
	cache := &Cache{data: make(map[string]cacheEntry), maxSize: 10}
	cache.SetWithTTL("k", "v", -time.Second)

	if got, ok := cache.Get("k"); ok || got != nil {
		t.Fatalf("expired cache returned: %#v", got)
	}
}

func TestBuildTagsCacheKeyIncludesPageSize(t *testing.T) {
	first := buildTagsCacheKey("library", "nginx", 1, 25)
	second := buildTagsCacheKey("library", "nginx", 1, 100)
	if first == second {
		t.Fatalf("cache keys for different page sizes collide: %q", first)
	}
}

func TestCacheEnforcesMaximumSize(t *testing.T) {
	cache := &Cache{data: make(map[string]cacheEntry), maxSize: 2}
	cache.Set("one", "1")
	cache.Set("two", "2")
	cache.Set("three", "3")

	cache.mu.RLock()
	defer cache.mu.RUnlock()
	if len(cache.data) > cache.maxSize {
		t.Fatalf("cache size = %d, want <= %d", len(cache.data), cache.maxSize)
	}
}

func TestSearchDockerHubExactRepository(t *testing.T) {
	for _, tc := range []struct {
		query, path, body string
		status, count     int
	}{
		{"sampleteam/sampleimage", "/v2/repositories/sampleteam/sampleimage/", `{"name":"sampleimage","namespace":"sampleteam","description":"示例镜像","pull_count":2}`, http.StatusOK, 1},
		{"library/alpine", "/v2/repositories/library/alpine/", `{"name":"alpine"}`, http.StatusOK, 1},
		{"sampleteam/missing", "/v2/repositories/sampleteam/missing/", ``, http.StatusNotFound, 0},
	} {
		client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host != "registry.hub.docker.com" || req.URL.Path != tc.path || req.URL.RawQuery != "" {
				t.Fatalf("unexpected request: %s", req.URL)
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body)), Header: http.Header{}}, nil
		})}
		result, err := searchDockerHubWithClient(context.Background(), client, tc.query, 1, 25)
		if err != nil || result.Count != tc.count || len(result.Results) != tc.count {
			t.Fatalf("query %q: got %#v, %v", tc.query, result, err)
		}
		if tc.count == 1 && (result.Results[0].Namespace != strings.Split(tc.query, "/")[0] || result.Results[0].IsOfficial != strings.HasPrefix(tc.query, "library/")) {
			t.Fatalf("normalized repository: %#v", result.Results[0])
		}
	}
}
