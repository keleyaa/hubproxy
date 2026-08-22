package handlers

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"hubproxy/config"
	"hubproxy/utils"
)

var (
	// GitHub URL匹配正则表达式
	githubExps = []*regexp.Regexp{
		regexp.MustCompile(`^(?:https?://)?github\.com/([^/]+)/([^/]+)/(?:releases|archive)/.*`),
		regexp.MustCompile(`^(?:https?://)?github\.com/([^/]+)/([^/]+)/(?:blob|raw)/.*`),
		regexp.MustCompile(`^(?:https?://)?github\.com/([^/]+)/([^/]+)/(?:info|git-).*`),
		regexp.MustCompile(`^(?:https?://)?raw\.github(?:usercontent|)\.com/([^/]+)/([^/]+)/.+?/.+`),
		regexp.MustCompile(`^(?:https?://)?gist\.(?:githubusercontent|github)\.com/([^/]+)/([^/]+).*`),
		regexp.MustCompile(`^(?:https?://)?api\.github\.com/repos/([^/]+)/([^/]+)/.*`),
		regexp.MustCompile(`^(?:https?://)?huggingface\.co(?:/spaces)?/([^/]+)/(.+)`),
		regexp.MustCompile(`^(?:https?://)?cdn-lfs\.hf\.co(?:/spaces)?/([^/]+)/([^/]+)(?:/(.*))?`),
		regexp.MustCompile(`^(?:https?://)?(github|opengraph)\.githubassets\.com/([^/]+)/.+?`),
	}
)

const maxGistAPIRequestBodyBytes int64 = 10 << 20

type gistAPIRequestKind uint8

const (
	gistAPINotTarget gistAPIRequestKind = iota
	gistAPIUnsupported
	gistAPIAllowed
)

var gistIDExp = regexp.MustCompile(`^[0-9a-fA-F]{1,64}$`)

// 全局变量：被阻止的内容类型
var blockedContentTypes = map[string]bool{
	"text/html":             true,
	"application/xhtml+xml": true,
	"text/xml":              true,
	"application/xml":       true,
}

// GitHubProxyHandler GitHub代理处理器
func GitHubProxyHandler(c *gin.Context) {
	rawPath := strings.TrimPrefix(c.Request.URL.RequestURI(), "/")

	for strings.HasPrefix(rawPath, "/") {
		rawPath = strings.TrimPrefix(rawPath, "/")
	}

	// 自动补全协议头
	if !strings.HasPrefix(rawPath, "https://") {
		if strings.HasPrefix(rawPath, "http:/") || strings.HasPrefix(rawPath, "https:/") {
			rawPath = strings.Replace(rawPath, "http:/", "", 1)
			rawPath = strings.Replace(rawPath, "https:/", "", 1)
		} else if strings.HasPrefix(rawPath, "http://") {
			rawPath = strings.TrimPrefix(rawPath, "http://")
		}
		rawPath = "https://" + rawPath
	}

	switch classifyGistAPIRequest(rawPath, c.Request.Method) {
	case gistAPIAllowed:
		if !config.GetConfig().Access.EnableGistAPI {
			c.String(http.StatusForbidden, "Gist API proxy is disabled")
			return
		}
		if strings.TrimSpace(c.GetHeader("Authorization")) == "" {
			c.String(http.StatusUnauthorized, "Gist API requests require GitHub authorization")
			return
		}
		if !prepareGistAPIRequestBody(c) {
			return
		}
		ProxyGitHubRequest(c, rawPath)
		return
	case gistAPIUnsupported:
		c.Header("Allow", "GET, POST, PATCH")
		c.String(http.StatusMethodNotAllowed, "unsupported Gist API operation")
		return
	}

	matches := CheckGitHubURL(rawPath)
	if matches != nil {
		if allowed, reason := utils.GlobalAccessController.CheckGitHubAccess(matches); !allowed {
			var repoPath string
			if len(matches) >= 2 {
				username := matches[0]
				repoName := strings.TrimSuffix(matches[1], ".git")
				repoPath = username + "/" + repoName
			}
			fmt.Printf("GitHub仓库 %s 访问被拒绝: %s\n", repoPath, reason)
			c.String(http.StatusForbidden, reason)
			return
		}
	} else {
		c.String(http.StatusForbidden, "无效输入")
		return
	}

	// 将blob链接转换为raw链接
	if githubExps[1].MatchString(rawPath) {
		rawPath = strings.Replace(rawPath, "/blob/", "/raw/", 1)
	}

	ProxyGitHubRequest(c, rawPath)
}

// classifyGistAPIRequest identifies the narrow GitHub Gist API surface needed
// by sync clients. It deliberately excludes the rest of api.github.com.
func classifyGistAPIRequest(upstreamURL, method string) gistAPIRequestKind {
	parsed, err := url.Parse(upstreamURL)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" || !strings.EqualFold(parsed.Hostname(), "api.github.com") {
		return gistAPINotTarget
	}

	switch parsed.Path {
	case "/gists":
		switch method {
		case http.MethodGet, http.MethodPost:
			return gistAPIAllowed
		default:
			return gistAPIUnsupported
		}
	}

	if !strings.HasPrefix(parsed.Path, "/gists/") {
		return gistAPINotTarget
	}

	gistID := strings.TrimPrefix(parsed.Path, "/gists/")
	if strings.Contains(gistID, "/") || !gistIDExp.MatchString(gistID) {
		return gistAPIUnsupported
	}

	switch method {
	case http.MethodGet, http.MethodPatch:
		return gistAPIAllowed
	default:
		return gistAPIUnsupported
	}
}

func prepareGistAPIRequestBody(c *gin.Context) bool {
	if c.Request.Method != http.MethodPost && c.Request.Method != http.MethodPatch {
		return true
	}
	if c.Request.ContentLength > maxGistAPIRequestBodyBytes {
		c.String(http.StatusRequestEntityTooLarge, "Gist API request body exceeds 10 MiB")
		return false
	}

	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxGistAPIRequestBodyBytes+1))
	if err != nil {
		c.String(http.StatusBadRequest, "failed to read Gist API request body")
		return false
	}
	if int64(len(body)) > maxGistAPIRequestBodyBytes {
		c.String(http.StatusRequestEntityTooLarge, "Gist API request body exceeds 10 MiB")
		return false
	}

	_ = c.Request.Body.Close()
	c.Request.Body = io.NopCloser(bytes.NewReader(body))
	c.Request.ContentLength = int64(len(body))
	return true
}

// CheckGitHubURL 检查URL是否匹配GitHub模式
func CheckGitHubURL(u string) []string {
	for _, exp := range githubExps {
		if matches := exp.FindStringSubmatch(u); matches != nil {
			return matches[1:]
		}
	}
	return nil
}

// ProxyGitHubRequest 代理GitHub请求
func ProxyGitHubRequest(c *gin.Context, u string) {
	proxyGitHubWithRedirect(c, u, 0)
}

func proxyGitHubWithRedirect(c *gin.Context, upstreamURL string, redirectCount int) {
	const maxRedirects = 20
	if redirectCount > maxRedirects {
		c.String(http.StatusLoopDetected, "重定向次数过多，可能存在循环重定向")
		return
	}

	resp, err := requestGitHubUpstream(c, upstreamURL)
	if err != nil {
		c.String(http.StatusBadGateway, fmt.Sprintf("upstream request failed: %v", err))
		return
	}
	defer resp.Body.Close()

	if isRedirect(resp.StatusCode) && resp.Header.Get("Location") != "" {
		handleGitHubRedirect(c, resp, redirectCount)
		return
	}
	if shouldBlockGitHubContent(c.Request.Method, resp.Header.Get("Content-Type")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Content type not allowed", "message": "检测到网页类型，本服务不支持加速网页，请检查您的链接是否正确。"})
		return
	}

	maxSize := config.GetConfig().Server.FileSize
	if err := validateGitHubResponseSize(resp, maxSize); err != nil {
		c.String(http.StatusRequestEntityTooLarge, "文件过大，限制大小: %d MB", maxSize/(1024*1024))
		return
	}

	stripSecurityResponseHeaders(resp.Header)
	if shouldRewriteScript(c.Request, upstreamURL, resp) {
		proxyRewrittenScript(c, resp, maxSize)
		return
	}

	copyGitHubResponseHeaders(c, resp.Header)
	c.Status(resp.StatusCode)
	streamGitHubResponse(c.Writer, resp.Body, maxSize)
}

var errGitHubResponseTooLarge = fmt.Errorf("GitHub response exceeds configured file size")

type responseSizeLimitedWriter struct {
	writer    io.Writer
	remaining int64
}

func (writer *responseSizeLimitedWriter) Write(data []byte) (int, error) {
	if writer.remaining <= 0 {
		return 0, errGitHubResponseTooLarge
	}

	if int64(len(data)) > writer.remaining {
		allowed := int(writer.remaining)
		n, err := writer.writer.Write(data[:allowed])
		writer.remaining -= int64(n)
		if err != nil {
			return n, err
		}
		return n, errGitHubResponseTooLarge
	}

	n, err := writer.writer.Write(data)
	writer.remaining -= int64(n)
	return n, err
}

func requestGitHubUpstream(c *gin.Context, upstreamURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(c.Request.Context(), c.Request.Method, upstreamURL, c.Request.Body)
	if err != nil {
		return nil, err
	}
	copyGitHubRequestHeaders(req.Header, c.Request.Header, classifyGistAPIRequest(upstreamURL, c.Request.Method) == gistAPIAllowed)
	req.ContentLength = c.Request.ContentLength

	client := &http.Client{
		Transport: utils.GetGlobalHTTPClient().Transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client.Do(req)
}

func copyGitHubRequestHeaders(destination, source http.Header, forwardGistAuthorization bool) {
	hopByHop := connectionHeaderSet(source)
	for key, values := range source {
		canonicalKey := http.CanonicalHeaderKey(key)
		if _, skip := hopByHop[canonicalKey]; skip || shouldDropGitHubRequestHeader(canonicalKey, forwardGistAuthorization) {
			continue
		}
		for _, value := range values {
			destination.Add(canonicalKey, value)
		}
	}
}

func shouldDropGitHubRequestHeader(header string, forwardGistAuthorization bool) bool {
	switch header {
	case "Authorization":
		return !forwardGistAuthorization
	case "Proxy-Authorization", "Cookie", "Cookie2", "Host", "Content-Length", "Accept-Encoding", "Forwarded":
		return true
	}

	lowerHeader := strings.ToLower(header)
	if strings.HasPrefix(lowerHeader, "x-forwarded-") {
		return true
	}
	for _, marker := range []string{"auth", "token", "cookie", "key", "secret"} {
		if strings.Contains(lowerHeader, marker) {
			return true
		}
	}
	return false
}

func connectionHeaderSet(headers http.Header) map[string]struct{} {
	hopByHop := map[string]struct{}{
		"Connection": {}, "Keep-Alive": {}, "Proxy-Authenticate": {}, "Proxy-Authorization": {},
		"Te": {}, "Trailer": {}, "Transfer-Encoding": {}, "Upgrade": {},
	}
	for _, value := range headers.Values("Connection") {
		for _, header := range strings.Split(value, ",") {
			hopByHop[http.CanonicalHeaderKey(strings.TrimSpace(header))] = struct{}{}
		}
	}
	return hopByHop
}

func isRedirect(status int) bool {
	return status >= http.StatusMultipleChoices && status < http.StatusMultipleChoices+100
}

func handleGitHubRedirect(c *gin.Context, resp *http.Response, redirectCount int) {
	nextURL, err := resp.Location()
	if err != nil || nextURL.Scheme != "https" {
		c.String(http.StatusBadGateway, "upstream returned an invalid redirect")
		return
	}

	if CheckGitHubURL(nextURL.String()) != nil {
		c.Header("Location", "/"+nextURL.String())
		c.Status(resp.StatusCode)
		return
	}
	if !isApprovedGitHubRedirectHost(nextURL.Hostname()) {
		c.String(http.StatusBadGateway, "upstream redirect target is not allowed")
		return
	}
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		c.String(http.StatusBadGateway, "redirects for streaming request bodies are not supported")
		return
	}

	proxyGitHubWithRedirect(c, nextURL.String(), redirectCount+1)
}

func isApprovedGitHubRedirectHost(host string) bool {
	host = strings.ToLower(host)
	if host == "github.com" || host == "huggingface.co" {
		return true
	}
	for _, suffix := range []string{".github.com", ".githubusercontent.com", ".githubassets.com", ".hf.co", ".huggingface.co"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func shouldBlockGitHubContent(method, contentType string) bool {
	if method != http.MethodGet {
		return false
	}
	contentType = strings.ToLower(strings.Split(contentType, ";")[0])
	return blockedContentTypes[contentType]
}

func validateGitHubResponseSize(resp *http.Response, maxSize int64) error {
	if maxSize <= 0 {
		return fmt.Errorf("invalid file size limit %d", maxSize)
	}
	if contentLength := resp.Header.Get("Content-Length"); contentLength != "" {
		if size, err := strconv.ParseInt(contentLength, 10, 64); err == nil && size > maxSize {
			return errGitHubResponseTooLarge
		}
	}
	if total, ok := contentRangeTotal(resp.Header.Get("Content-Range")); ok && total > maxSize {
		return errGitHubResponseTooLarge
	}
	return nil
}

func contentRangeTotal(contentRange string) (int64, bool) {
	contentRange = strings.TrimSpace(contentRange)
	if !strings.HasPrefix(strings.ToLower(contentRange), "bytes ") {
		return 0, false
	}
	separator := strings.LastIndex(contentRange, "/")
	if separator == -1 {
		return 0, false
	}
	total := contentRange[separator+1:]
	if total == "*" {
		return 0, false
	}
	size, err := strconv.ParseInt(total, 10, 64)
	return size, err == nil && size >= 0
}

func stripSecurityResponseHeaders(headers http.Header) {
	for _, header := range []string{"Content-Security-Policy", "Referrer-Policy", "Strict-Transport-Security", "Set-Cookie", "Set-Cookie2"} {
		headers.Del(header)
	}
}

func shouldRewriteScript(request *http.Request, upstreamURL string, resp *http.Response) bool {
	if request.Method != http.MethodGet {
		return false
	}
	lowerURL := strings.ToLower(upstreamURL)
	if !strings.HasSuffix(lowerURL, ".sh") && !strings.HasSuffix(lowerURL, ".ps1") {
		return false
	}
	if request.Header.Get("Range") != "" || resp.StatusCode == http.StatusPartialContent || resp.Header.Get("Content-Range") != "" {
		return false
	}

	encoding := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
	return encoding == "" || encoding == "identity" || encoding == "gzip"
}

func proxyRewrittenScript(c *gin.Context, resp *http.Response, maxSize int64) {
	isGzip := strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "gzip")
	processedBody, processedSize, err := utils.ProcessSmartWithLimit(resp.Body, isGzip, proxyPublicURL(c), maxSize)
	if err != nil {
		c.String(http.StatusRequestEntityTooLarge, "Script processing failed: %v", err)
		return
	}
	if processedSize > maxSize {
		c.String(http.StatusRequestEntityTooLarge, "文件过大，限制大小: %d MB", maxSize/(1024*1024))
		return
	}

	for _, header := range []string{"Content-Length", "Content-Encoding", "Content-Range", "Accept-Ranges", "ETag", "Content-MD5", "Digest", "Transfer-Encoding"} {
		resp.Header.Del(header)
	}
	copyGitHubResponseHeaders(c, resp.Header)
	c.Status(resp.StatusCode)
	streamGitHubResponse(c.Writer, processedBody, maxSize)
}

func proxyPublicURL(c *gin.Context) string {
	trustedProxy := utils.IsTrustedProxyAddress(c.Request.RemoteAddr)
	host := c.Request.Host
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}

	if trustedProxy {
		if forwardedHost := strings.TrimSpace(strings.Split(c.Request.Header.Get("X-Forwarded-Host"), ",")[0]); forwardedHost != "" {
			host = forwardedHost
		}
		if forwardedProto := strings.ToLower(strings.TrimSpace(strings.Split(c.Request.Header.Get("X-Forwarded-Proto"), ",")[0])); forwardedProto == "http" || forwardedProto == "https" {
			scheme = forwardedProto
		}
	}

	if host == "" {
		cfg := config.GetConfig()
		host = fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)
		if cfg.Server.Host == "0.0.0.0" {
			host = fmt.Sprintf("localhost:%d", cfg.Server.Port)
		}
	}
	host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(host, "http://"), "https://"), "/")
	return scheme + "://" + host
}

func copyGitHubResponseHeaders(c *gin.Context, headers http.Header) {
	hopByHop := connectionHeaderSet(headers)
	for key, values := range headers {
		canonicalKey := http.CanonicalHeaderKey(key)
		if _, skip := hopByHop[canonicalKey]; skip {
			continue
		}
		for _, value := range values {
			c.Writer.Header().Add(canonicalKey, value)
		}
	}
}

func streamGitHubResponse(destination io.Writer, source io.Reader, maxSize int64) {
	writer := &responseSizeLimitedWriter{writer: destination, remaining: maxSize}
	if _, err := io.Copy(writer, source); err != nil {
		if err == errGitHubResponseTooLarge {
			fmt.Printf("GitHub响应超过文件大小限制，已中止传输\n")
			return
		}
		fmt.Printf("转发响应体失败: %v\n", err)
	}
}
