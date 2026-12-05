package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchReleasesReturnsOnlyPublicRepositoryAssets(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/releases/org/repo", nil)
	req.Header.Set("Authorization", "Bearer not-forwarded")
	client := &http.Client{Transport: githubRoundTripper(func(upstream *http.Request) (*http.Response, error) {
		if upstream.URL.String() != "https://api.github.com/repos/org/repo/releases?per_page=10&page=1" || upstream.Header.Get("Authorization") != "" {
			t.Fatal("unexpected upstream request")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Link": {"<https://api.github.com/repos/org/repo/releases?page=2>; rel=\"next\""}}, Body: io.NopCloser(strings.NewReader(`[
   {"tag_name":"v1","assets":[
    {"name":"file.bin","state":"uploaded","size":12,"browser_download_url":"https://github.com/org/repo/releases/download/v1/file.bin"},
    {"name":"other.bin","state":"uploaded","size":11,"browser_download_url":"https://github.com/org/other/releases/download/v1/other.bin"}]},
   {"tag_name":"draft","draft":true}
  ]`))}, nil
	})}
	data, status := fetchReleases(req, client, "org", "repo", 1)
	if status != 200 || !data.HasMore || len(data.Releases) != 1 || len(data.Releases[0].Assets) != 1 || data.Releases[0].Assets[0].URL != "/https://github.com/org/repo/releases/download/v1/file.bin" {
		t.Fatalf("status=%d, result=%+v", status, data)
	}
}
