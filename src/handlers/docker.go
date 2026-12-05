package handlers

import (
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	registryTransport "github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"hubproxy/config"
	"hubproxy/utils"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DockerProxy Docker代理配置
type DockerProxy struct {
	registry name.Registry
	options  []remote.Option
}

var dockerProxy *DockerProxy

// RegistryDetector Registry检测器
type RegistryDetector struct{}

// detectRegistryDomain 检测Registry域名并返回域名和剩余路径
func (rd *RegistryDetector) detectRegistryDomain(c *gin.Context, path string) (string, string) {
	cfg := config.GetConfig()

	// 兼容Containerd的ns参数。已配置的禁用 Registry 也必须被识别，
	// 这样请求不会错误地回退到 Docker Hub。
	if ns := c.Query("ns"); ns != "" {
		if _, exists := cfg.Registries[ns]; exists {
			return ns, path
		}
	}

	for domain := range cfg.Registries {
		if strings.HasPrefix(path, domain+"/") {
			remainingPath := strings.TrimPrefix(path, domain+"/")
			return domain, remainingPath
		}
	}

	return "", path
}

// isRegistryEnabled 检查Registry是否启用
func (rd *RegistryDetector) isRegistryEnabled(domain string) bool {
	cfg := config.GetConfig()
	if mapping, exists := cfg.Registries[domain]; exists {
		return mapping.Enabled
	}
	return false
}

// getRegistryMapping 获取Registry映射配置
func (rd *RegistryDetector) getRegistryMapping(domain string) (config.RegistryMapping, bool) {
	cfg := config.GetConfig()
	mapping, exists := cfg.Registries[domain]
	return mapping, exists && mapping.Enabled
}

var registryDetector = &RegistryDetector{}

// InitDockerProxy 初始化Docker代理
func InitDockerProxy() {
	registry, err := name.NewRegistry("registry-1.docker.io")
	if err != nil {
		fmt.Printf("创建Docker registry失败: %v\n", err)
		return
	}

	options := []remote.Option{
		remote.WithAuth(authn.Anonymous),
		remote.WithUserAgent("hubproxy/go-containerregistry"),
		remote.WithTransport(utils.GetGlobalHTTPClient().Transport),
	}

	dockerProxy = &DockerProxy{
		registry: registry,
		options:  options,
	}
}

func ProxyDockerRegistryGin(c *gin.Context) {
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		c.Header("Allow", "GET, HEAD")
		c.Status(http.StatusMethodNotAllowed)
		return
	}

	path := c.Request.URL.Path
	if path == "/v2/" {
		c.JSON(http.StatusOK, gin.H{})
		return
	}

	if strings.HasPrefix(path, "/v2/") {
		handleRegistryRequest(c, path)
	} else {
		c.String(http.StatusNotFound, "Docker Registry API v2 only")
	}
}

// handleRegistryRequest 处理Registry请求
func handleRegistryRequest(c *gin.Context, path string) {
	pathWithoutV2 := strings.TrimPrefix(path, "/v2/")

	if registryDomain, remainingPath := registryDetector.detectRegistryDomain(c, pathWithoutV2); registryDomain != "" {
		if !registryDetector.isRegistryEnabled(registryDomain) {
			c.String(http.StatusNotFound, "Registry is disabled")
			return
		}
		handleMultiRegistryRequest(c, registryDomain, remainingPath)
		return
	}

	imageName, apiType, reference := parseRegistryPath(pathWithoutV2)
	if imageName == "" || apiType == "" {
		c.String(http.StatusBadRequest, "Invalid path format")
		return
	}

	if !strings.Contains(imageName, "/") {
		imageName = "library/" + imageName
	}

	if allowed, reason := utils.GlobalAccessController.CheckDockerAccess(dockerProxy.registry.Name() + "/" + imageName); !allowed {
		fmt.Printf("Docker镜像 %s 访问被拒绝: %s\n", imageName, reason)
		c.String(http.StatusForbidden, "镜像访问被限制")
		return
	}

	imageRef := fmt.Sprintf("%s/%s", dockerProxy.registry.Name(), imageName)

	switch apiType {
	case "manifests":
		handleManifestRequest(c, imageRef, reference)
	case "blobs":
		handleRegistryBlob(c, imageRef, reference, slices.Clone(dockerProxy.options))
	case "tags":
		handleTagsRequest(c, imageRef)
	default:
		c.String(http.StatusNotFound, "API endpoint not found")
	}
}

// parseRegistryPath 解析Registry路径
func parseRegistryPath(path string) (imageName, apiType, reference string) {
	if idx := strings.Index(path, "/manifests/"); idx != -1 {
		imageName = path[:idx]
		apiType = "manifests"
		reference = path[idx+len("/manifests/"):]
		return
	}

	if idx := strings.Index(path, "/blobs/"); idx != -1 {
		imageName = path[:idx]
		apiType = "blobs"
		reference = path[idx+len("/blobs/"):]
		return
	}

	if idx := strings.Index(path, "/tags/list"); idx != -1 {
		imageName = path[:idx]
		apiType = "tags"
		reference = "list"
		return
	}

	return "", "", ""
}

// handleManifestRequest 处理manifest请求
func handleManifestRequest(c *gin.Context, imageRef, reference string) {
	if utils.IsCacheEnabled() && c.Request.Method == http.MethodGet {
		cacheKey := utils.BuildManifestCacheKey(imageRef, reference)

		if cachedItem := utils.GlobalCache.Get(cacheKey); cachedItem != nil {
			utils.WriteCachedResponse(c, cachedItem)
			return
		}
	}

	var ref name.Reference
	var err error

	if strings.HasPrefix(reference, "sha256:") {
		ref, err = name.NewDigest(fmt.Sprintf("%s@%s", imageRef, reference))
	} else {
		ref, err = name.NewTag(fmt.Sprintf("%s:%s", imageRef, reference))
	}

	if err != nil {
		fmt.Printf("解析镜像引用失败: %v\n", err)
		c.String(http.StatusBadRequest, "Invalid reference")
		return
	}

	if c.Request.Method == http.MethodHead {
		desc, err := remote.Head(ref, append(slices.Clone(dockerProxy.options), remote.WithContext(c.Request.Context()))...)
		if err != nil {
			fmt.Printf("HEAD请求失败: %v\n", err)
			c.String(http.StatusNotFound, "Manifest not found")
			return
		}

		c.Header("Content-Type", string(desc.MediaType))
		c.Header("Docker-Content-Digest", desc.Digest.String())
		c.Header("Content-Length", fmt.Sprintf("%d", desc.Size))
		c.Status(http.StatusOK)
	} else {
		desc, err := remote.Get(ref, append(slices.Clone(dockerProxy.options), remote.WithContext(c.Request.Context()))...)
		if err != nil {
			fmt.Printf("GET请求失败: %v\n", err)
			c.String(http.StatusNotFound, "Manifest not found")
			return
		}

		headers := map[string]string{
			"Docker-Content-Digest": desc.Digest.String(),
			"Content-Length":        fmt.Sprintf("%d", len(desc.Manifest)),
		}

		if utils.IsCacheEnabled() {
			cacheKey := utils.BuildManifestCacheKey(imageRef, reference)
			ttl := utils.GetManifestTTL(reference)
			utils.GlobalCache.Set(cacheKey, desc.Manifest, string(desc.MediaType), headers, ttl)
		}

		c.Header("Content-Type", string(desc.MediaType))
		for key, value := range headers {
			c.Header(key, value)
		}

		c.Data(http.StatusOK, string(desc.MediaType), desc.Manifest)
	}
}

func handleRegistryBlob(c *gin.Context, imageRef, digest string, options []remote.Option) {
	cache := dockerBlobCache
	key := "blob:" + imageRef + "@" + digest
	if !anonymousCacheRequest(c.Request) || !strings.HasPrefix(digest, "sha256:") {
		cache = nil
	}
	var hit *utils.Artifact
	if cache != nil {
		hit = cache.Get(key, 0)
	}
	if hit != nil {
		defer hit.Close()
	} else if rejectUnsupportedBlobRange(c) {
		return
	}

	digestRef, err := name.NewDigest(fmt.Sprintf("%s@%s", imageRef, digest))
	if err != nil {
		fmt.Printf("解析digest引用失败: %v\n", err)
		c.String(http.StatusBadRequest, "Invalid digest reference")
		return
	}

	layer, err := remote.Layer(digestRef, append(options, remote.WithContext(c.Request.Context()))...)
	if err != nil {
		writeBlobUpstreamError(c, err)
		return
	}

	size, err := layer.Size()
	if err != nil {
		writeBlobUpstreamError(c, err)
		return
	}
	if hit != nil {
		// 每次校验匿名访问仍被允许；仅从缓存中复用通过摘要校验的正文。
		if size >= 0 && size != hit.Size() {
			c.String(http.StatusBadGateway, "unexpected blob length")
			return
		}
		serveArtifact(c, hit)
		return
	}

	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Length", fmt.Sprintf("%d", size))
	c.Header("Docker-Content-Digest", digest)
	c.Header("Accept-Ranges", "none")
	if c.Request.Method == http.MethodHead {
		c.Status(http.StatusOK)
		return
	}

	reader, err := layer.Compressed()
	if err != nil {
		c.Writer.Header().Del("Content-Length")
		writeBlobUpstreamError(c, err)
		return
	}
	defer reader.Close()

	c.Status(http.StatusOK)
	var source io.Reader = reader
	finish := func(bool) {}
	if cache != nil {
		header := http.Header{}
		header.Set("Content-Type", "application/octet-stream")
		header.Set("Docker-Content-Digest", digest)
		header.Set("ETag", strconv.Quote(digest))
		source, finish = cache.Fill(reader, key, utils.ArtifactMetadata{Header: header, Size: size}, digest)
	}
	success := false
	defer func() { finish(success) }()
	n, err := io.Copy(c.Writer, source)
	success = err == nil && n == size && c.Request.Context().Err() == nil
	if err != nil && c.Request.Context().Err() == nil {
		fmt.Printf("复制layer内容失败: %v\n", err)
	}
}

func writeBlobUpstreamError(c *gin.Context, err error) {
	if c.Request.Context().Err() != nil {
		return
	}
	var upstream *registryTransport.Error
	if errors.As(err, &upstream) {
		switch upstream.StatusCode {
		case http.StatusNotFound:
			c.String(http.StatusNotFound, "Layer not found")
			return
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
			c.String(upstream.StatusCode, "Upstream registry refused the blob request")
			return
		}
	}
	c.String(http.StatusBadGateway, "Failed to get upstream blob")
}

// handleTagsRequest 处理tags列表请求
func handleTagsRequest(c *gin.Context, imageRef string) {
	repo, err := name.NewRepository(imageRef)
	if err != nil {
		fmt.Printf("解析repository失败: %v\n", err)
		c.String(http.StatusBadRequest, "Invalid repository")
		return
	}

	tags, err := remote.List(repo, append(slices.Clone(dockerProxy.options), remote.WithContext(c.Request.Context()))...)
	if err != nil {
		fmt.Printf("获取tags失败: %v\n", err)
		c.String(http.StatusNotFound, "Tags not found")
		return
	}

	writeTagListResponse(c, strings.TrimPrefix(imageRef, dockerProxy.registry.Name()+"/"), tags)
}

func rejectUnsupportedBlobRange(c *gin.Context) bool {
	if c.Request.Header.Get("Range") == "" {
		return false
	}
	c.Header("Accept-Ranges", "none")
	c.Status(http.StatusRequestedRangeNotSatisfiable)
	return true
}

func writeTagListResponse(c *gin.Context, imageName string, tags []string) {
	page, nextLast, err := paginateRegistryTags(c, tags)
	if err != nil {
		c.String(http.StatusBadRequest, err.Error())
		return
	}

	if nextLast != "" {
		nextURL := *c.Request.URL
		query := nextURL.Query()
		query.Set("last", nextLast)
		nextURL.RawQuery = query.Encode()
		c.Header("Link", fmt.Sprintf("<%s>; rel=\"next\"", nextURL.String()))
	}
	c.JSON(http.StatusOK, gin.H{"name": imageName, "tags": page})
}

func paginateRegistryTags(c *gin.Context, tags []string) ([]string, string, error) {
	pageSize := len(tags)
	if requestedSize := c.Query("n"); requestedSize != "" {
		parsedSize, err := strconv.Atoi(requestedSize)
		if err != nil || parsedSize < 1 {
			return nil, "", fmt.Errorf("invalid tag page size")
		}
		pageSize = parsedSize
	}

	start := 0
	if last := c.Query("last"); last != "" {
		found := false
		for index, tag := range tags {
			if tag == last {
				start = index + 1
				found = true
				break
			}
		}
		if !found {
			return nil, "", fmt.Errorf("tag cursor not found")
		}
	}

	end := len(tags)
	if pageSize < len(tags)-start {
		end = start + pageSize
	}
	page := tags[start:end]
	if end == len(tags) {
		return page, "", nil
	}
	return page, page[len(page)-1], nil
}

func ProxyDockerAuthGin(c *gin.Context) {
	if c.Request.Method != http.MethodGet {
		c.Header("Allow", http.MethodGet)
		c.Status(http.StatusMethodNotAllowed)
		return
	}
	if isRegistryServiceDisabled(c.Query("service")) {
		c.String(http.StatusNotFound, "Registry is disabled")
		return
	}
	if utils.IsTokenCacheEnabled() && isCacheableTokenRequest(c.Request) {
		proxyDockerAuthWithCache(c)
		return
	}
	proxyDockerAuthOriginal(c)
}

func isCacheableTokenRequest(request *http.Request) bool {
	if request.Method != http.MethodGet {
		return false
	}

	for header := range request.Header {
		switch http.CanonicalHeaderKey(header) {
		case "Accept", "User-Agent", "Accept-Encoding", "Connection", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip":
			continue
		default:
			return false
		}
	}
	return true
}

func isRegistryServiceDisabled(service string) bool {
	if service == "" {
		return false
	}
	for domain, mapping := range config.GetConfig().Registries {
		if (service == domain || service == mapping.Upstream) && !mapping.Enabled {
			return true
		}
	}
	return false
}

// proxyDockerAuthWithCache 带缓存的认证代理
func proxyDockerAuthWithCache(c *gin.Context) {
	cacheKey := utils.BuildTokenCacheKey(c.Request.URL.RawQuery)

	if cachedToken := utils.GlobalCache.GetToken(cacheKey); cachedToken != "" {
		utils.WriteTokenResponse(c, cachedToken)
		return
	}

	recorder := &ResponseRecorder{
		ResponseWriter: c.Writer,
		statusCode:     200,
	}
	c.Writer = recorder

	proxyDockerAuthOriginal(c)

	if recorder.statusCode == 200 && len(recorder.body) > 0 {
		ttl := utils.ExtractTTLFromResponse(recorder.body)
		if ttl > 0 {
			utils.GlobalCache.SetToken(cacheKey, string(recorder.body), ttl)
		}
	}

	c.Writer = recorder.ResponseWriter
	c.Data(recorder.statusCode, "application/json", recorder.body)
}

// ResponseRecorder HTTP响应记录器
type ResponseRecorder struct {
	gin.ResponseWriter
	statusCode int
	body       []byte
}

func (r *ResponseRecorder) WriteHeader(code int) {
	r.statusCode = code
}

func (r *ResponseRecorder) Write(data []byte) (int, error) {
	r.body = append(r.body, data...)
	return len(data), nil
}

func proxyDockerAuthOriginal(c *gin.Context) {
	authURL := buildDockerAuthURL(c)

	client := &http.Client{
		Timeout:   30 * time.Second,
		Transport: utils.GetGlobalHTTPClient().Transport,
	}

	req, err := http.NewRequestWithContext(
		c.Request.Context(),
		c.Request.Method,
		authURL,
		c.Request.Body,
	)
	if err != nil {
		c.String(http.StatusInternalServerError, "Failed to create request")
		return
	}

	copyTokenRequestHeaders(req.Header, c.Request.Header)

	resp, err := client.Do(req)
	if err != nil {
		c.String(http.StatusBadGateway, "Auth request failed")
		return
	}
	defer resp.Body.Close()

	copyTokenResponseHeaders(c, resp.Header)

	c.Status(resp.StatusCode)
	if _, err := io.Copy(c.Writer, resp.Body); err != nil {
		fmt.Printf("复制认证响应失败: %v\n", err)
	}
}

func copyTokenResponseHeaders(c *gin.Context, headers http.Header) {
	hopByHop := connectionHeaderSet(headers)
	for key, values := range headers {
		canonicalKey := http.CanonicalHeaderKey(key)
		if _, skip := hopByHop[canonicalKey]; skip || canonicalKey == "Set-Cookie" || canonicalKey == "Set-Cookie2" {
			continue
		}
		for _, value := range values {
			c.Header(canonicalKey, value)
		}
	}
}

func copyTokenRequestHeaders(destination, source http.Header) {
	for _, header := range []string{"Accept", "User-Agent"} {
		for _, value := range source.Values(header) {
			destination.Add(header, value)
		}
	}
}

// buildDockerAuthURL 根据 token 请求的 service 参数选择上游认证地址。
// AuthHost 已包含路径（如 ghcr.io/token、quay.io/v2/auth），不再拼接本机 Path，避免 /token/token。
func buildDockerAuthURL(c *gin.Context) string {
	authHost := resolveAuthHost(c.Query("service"))
	var authURL string
	if authHost != "" {
		authURL = "https://" + authHost
	} else {
		authURL = "https://auth.docker.io" + c.Request.URL.Path
	}
	if c.Request.URL.RawQuery != "" {
		authURL += "?" + c.Request.URL.RawQuery
	}
	return authURL
}

// resolveAuthHost 用 service 匹配已启用 Registry 的 AuthHost；Docker Hub 返回空串走默认路径。
func resolveAuthHost(service string) string {
	if service == "" || service == "registry.docker.io" || service == "docker.io" {
		return ""
	}

	cfg := config.GetConfig()
	for domain, mapping := range cfg.Registries {
		if !mapping.Enabled || mapping.AuthHost == "" {
			continue
		}
		if service == domain || service == mapping.Upstream {
			return mapping.AuthHost
		}
	}
	return ""
}

// Authentication challenges are returned unchanged. Registry pull handlers use
// anonymous upstream auth and do not expose a transparent private-registry flow.

// handleMultiRegistryRequest 处理多Registry请求
func handleMultiRegistryRequest(c *gin.Context, registryDomain, remainingPath string) {
	mapping, exists := registryDetector.getRegistryMapping(registryDomain)
	if !exists {
		c.String(http.StatusBadRequest, "Registry not configured")
		return
	}

	imageName, apiType, reference := parseRegistryPath(remainingPath)
	if imageName == "" || apiType == "" {
		c.String(http.StatusBadRequest, "Invalid path format")
		return
	}

	fullImageName := registryDomain + "/" + imageName
	if allowed, reason := utils.GlobalAccessController.CheckDockerAccess(fullImageName); !allowed {
		fmt.Printf("镜像 %s 访问被拒绝: %s\n", fullImageName, reason)
		c.String(http.StatusForbidden, "镜像访问被限制")
		return
	}

	upstreamImageRef := fmt.Sprintf("%s/%s", mapping.Upstream, imageName)

	switch apiType {
	case "manifests":
		handleUpstreamManifestRequest(c, upstreamImageRef, reference, mapping)
	case "blobs":
		handleRegistryBlob(c, upstreamImageRef, reference, createUpstreamOptions(mapping))
	case "tags":
		handleUpstreamTagsRequest(c, upstreamImageRef, mapping)
	default:
		c.String(http.StatusNotFound, "API endpoint not found")
	}
}

// handleUpstreamManifestRequest 处理上游Registry的manifest请求
func handleUpstreamManifestRequest(c *gin.Context, imageRef, reference string, mapping config.RegistryMapping) {
	if utils.IsCacheEnabled() && c.Request.Method == http.MethodGet {
		cacheKey := utils.BuildManifestCacheKey(imageRef, reference)

		if cachedItem := utils.GlobalCache.Get(cacheKey); cachedItem != nil {
			utils.WriteCachedResponse(c, cachedItem)
			return
		}
	}

	var ref name.Reference
	var err error

	if strings.HasPrefix(reference, "sha256:") {
		ref, err = name.NewDigest(fmt.Sprintf("%s@%s", imageRef, reference))
	} else {
		ref, err = name.NewTag(fmt.Sprintf("%s:%s", imageRef, reference))
	}

	if err != nil {
		fmt.Printf("解析镜像引用失败: %v\n", err)
		c.String(http.StatusBadRequest, "Invalid reference")
		return
	}

	options := append(createUpstreamOptions(mapping), remote.WithContext(c.Request.Context()))

	if c.Request.Method == http.MethodHead {
		desc, err := remote.Head(ref, options...)
		if err != nil {
			fmt.Printf("HEAD请求失败: %v\n", err)
			c.String(http.StatusNotFound, "Manifest not found")
			return
		}

		c.Header("Content-Type", string(desc.MediaType))
		c.Header("Docker-Content-Digest", desc.Digest.String())
		c.Header("Content-Length", fmt.Sprintf("%d", desc.Size))
		c.Status(http.StatusOK)
	} else {
		desc, err := remote.Get(ref, options...)
		if err != nil {
			fmt.Printf("GET请求失败: %v\n", err)
			c.String(http.StatusNotFound, "Manifest not found")
			return
		}

		headers := map[string]string{
			"Docker-Content-Digest": desc.Digest.String(),
			"Content-Length":        fmt.Sprintf("%d", len(desc.Manifest)),
		}

		if utils.IsCacheEnabled() {
			cacheKey := utils.BuildManifestCacheKey(imageRef, reference)
			ttl := utils.GetManifestTTL(reference)
			utils.GlobalCache.Set(cacheKey, desc.Manifest, string(desc.MediaType), headers, ttl)
		}

		c.Header("Content-Type", string(desc.MediaType))
		for key, value := range headers {
			c.Header(key, value)
		}

		c.Data(http.StatusOK, string(desc.MediaType), desc.Manifest)
	}
}

// handleUpstreamTagsRequest 处理上游Registry的tags请求
func handleUpstreamTagsRequest(c *gin.Context, imageRef string, mapping config.RegistryMapping) {
	repo, err := name.NewRepository(imageRef)
	if err != nil {
		fmt.Printf("解析repository失败: %v\n", err)
		c.String(http.StatusBadRequest, "Invalid repository")
		return
	}

	options := append(createUpstreamOptions(mapping), remote.WithContext(c.Request.Context()))
	tags, err := remote.List(repo, options...)
	if err != nil {
		fmt.Printf("获取tags失败: %v\n", err)
		c.String(http.StatusNotFound, "Tags not found")
		return
	}

	writeTagListResponse(c, strings.TrimPrefix(imageRef, mapping.Upstream+"/"), tags)
}

// createUpstreamOptions creates anonymous upstream Registry options.
func createUpstreamOptions(_ config.RegistryMapping) []remote.Option {
	return []remote.Option{
		remote.WithAuth(authn.Anonymous),
		remote.WithUserAgent("hubproxy/go-containerregistry"),
		remote.WithTransport(utils.GetGlobalHTTPClient().Transport),
	}
}
