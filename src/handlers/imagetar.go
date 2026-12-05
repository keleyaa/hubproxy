package handlers

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/partial"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/types"
	"hubproxy/config"
	"hubproxy/utils"
)

// DebounceEntry 防抖条目
type DebounceEntry struct {
	LastRequest time.Time
	UserID      string
}

// DownloadDebouncer 下载防抖器
type DownloadDebouncer struct {
	mu          sync.RWMutex
	entries     map[string]*DebounceEntry
	window      time.Duration
	lastCleanup time.Time
}

// NewDownloadDebouncer 创建下载防抖器
func NewDownloadDebouncer(window time.Duration) *DownloadDebouncer {
	return &DownloadDebouncer{
		entries:     make(map[string]*DebounceEntry),
		window:      window,
		lastCleanup: time.Now(),
	}
}

// ShouldAllow 检查是否应该允许请求
func (d *DownloadDebouncer) ShouldAllow(userID, contentKey string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	key := userID + ":" + contentKey
	now := time.Now()

	if entry, exists := d.entries[key]; exists {
		if now.Sub(entry.LastRequest) < d.window {
			return false
		}
	}

	d.entries[key] = &DebounceEntry{
		LastRequest: now,
		UserID:      userID,
	}

	if time.Since(d.lastCleanup) > 5*time.Minute {
		d.cleanup(now)
		d.lastCleanup = now
	}

	return true
}

// cleanup 清理过期条目
func (d *DownloadDebouncer) cleanup(now time.Time) {
	for key, entry := range d.entries {
		if now.Sub(entry.LastRequest) > d.window*2 {
			delete(d.entries, key)
		}
	}
}

// generateContentFingerprint 生成内容指纹
func generateContentFingerprint(images []string, platform string) string {
	sortedImages := make([]string, len(images))
	copy(sortedImages, images)
	sort.Strings(sortedImages)

	content := strings.Join(sortedImages, "|") + ":" + platform

	hash := md5.Sum([]byte(content))
	return hex.EncodeToString(hash[:])
}

// getUserID 获取用户标识
func getUserID(c *gin.Context) string {
	if sessionID, err := c.Cookie("session_id"); err == nil && sessionID != "" {
		return "session:" + sessionID
	}

	ip := c.ClientIP()
	userAgent := c.GetHeader("User-Agent")
	if userAgent == "" {
		userAgent = "unknown"
	}

	combined := ip + ":" + userAgent
	hash := md5.Sum([]byte(combined))
	return "ip:" + hex.EncodeToString(hash[:8])
}

func getClientIdentity(c *gin.Context) (string, string) {
	ip := c.ClientIP()
	userAgent := c.GetHeader("User-Agent")
	if userAgent == "" {
		userAgent = "unknown"
	}
	return ip, userAgent
}

var (
	singleImageDebouncer *DownloadDebouncer
	batchImageDebouncer  *DownloadDebouncer
)

// InitDebouncer 初始化防抖器
func InitDebouncer() {
	singleImageDebouncer = NewDownloadDebouncer(5 * time.Second)
	batchImageDebouncer = NewDownloadDebouncer(60 * time.Second)
}

type BatchDownloadRequest struct {
	Images              []string
	Platform            string
	UseCompressedLayers bool
}

type SingleDownloadRequest struct {
	Image               string
	Platform            string
	UseCompressedLayers bool
}

type tokenEntry[T any] struct {
	Request   T
	ExpiresAt time.Time
	IP        string
	UserAgent string
}

type tokenStore[T any] struct {
	mu      sync.RWMutex
	entries map[string]tokenEntry[T]
}

const downloadTokenTTL = 2 * time.Minute
const downloadTokenMaxEntries = 2000

func newTokenStore[T any]() *tokenStore[T] {
	return &tokenStore[T]{
		entries: make(map[string]tokenEntry[T]),
	}
}

func (s *tokenStore[T]) create(req T, ip, userAgent string) (string, error) {
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	now := time.Now()
	entry := tokenEntry[T]{
		Request:   req,
		ExpiresAt: now.Add(downloadTokenTTL),
		IP:        ip,
		UserAgent: userAgent,
	}

	s.mu.Lock()
	s.cleanup(now)
	if len(s.entries) >= downloadTokenMaxEntries {
		s.mu.Unlock()
		return "", fmt.Errorf("令牌过多，请稍后再试")
	}
	s.entries[token] = entry
	s.mu.Unlock()

	return token, nil
}

func (s *tokenStore[T]) consume(token, ip, userAgent string) (T, bool) {
	var empty T
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, exists := s.entries[token]
	if !exists {
		return empty, false
	}
	if now.After(entry.ExpiresAt) {
		delete(s.entries, token)
		return empty, false
	}
	if entry.IP != ip || entry.UserAgent != userAgent {
		delete(s.entries, token)
		return empty, false
	}
	delete(s.entries, token)
	return entry.Request, true
}

func (s *tokenStore[T]) cleanup(now time.Time) {
	for token, entry := range s.entries {
		if now.After(entry.ExpiresAt) {
			delete(s.entries, token)
		}
	}
}

var batchDownloadTokens = newTokenStore[BatchDownloadRequest]()
var singleDownloadTokens = newTokenStore[SingleDownloadRequest]()

// ImageStreamer 镜像流式下载器
type ImageStreamer struct {
	concurrency   int
	remoteOptions []remote.Option
}

// ImageStreamerConfig 下载器配置
type ImageStreamerConfig struct {
	Concurrency int
}

// NewImageStreamer 创建镜像下载器
func NewImageStreamer(cfg *ImageStreamerConfig) *ImageStreamer {
	if cfg == nil {
		cfg = &ImageStreamerConfig{}
	}

	concurrency := cfg.Concurrency
	if concurrency <= 0 {
		appCfg := config.GetConfig()
		concurrency = appCfg.Download.MaxImages
		if concurrency <= 0 {
			concurrency = 10
		}
	}

	remoteOptions := []remote.Option{
		remote.WithAuth(authn.Anonymous),
		remote.WithTransport(utils.GetGlobalHTTPClient().Transport),
	}

	return &ImageStreamer{
		concurrency:   concurrency,
		remoteOptions: remoteOptions,
	}
}

// StreamOptions 下载选项
type StreamOptions struct {
	Platform            string
	Compression         bool
	UseCompressedLayers bool
}

// StreamImageToWriter 流式下载镜像到Writer
func (is *ImageStreamer) StreamImageToWriter(ctx context.Context, imageRef string, writer io.Writer, options *StreamOptions) error {
	if options == nil {
		options = &StreamOptions{UseCompressedLayers: true}
	}

	ref, err := resolveOfflineReference(imageRef)
	if err != nil {
		return fmt.Errorf("解析镜像引用失败: %w", err)
	}

	log.Printf("开始下载镜像: %s", ref.String())

	contextOptions := append(slices.Clone(is.remoteOptions), remote.WithContext(ctx))

	desc, err := is.getImageDescriptor(ref, contextOptions)
	if err != nil {
		return fmt.Errorf("获取镜像描述失败: %w", err)
	}
	switch desc.MediaType {
	case types.OCIImageIndex, types.DockerManifestList:
		return is.streamMultiArchImage(ctx, desc, writer, options, imageRef)
	case types.OCIManifestSchema1, types.DockerManifestSchema2:
		return is.streamSingleImage(ctx, desc, writer, options, imageRef)
	default:
		return is.streamSingleImage(ctx, desc, writer, options, imageRef)
	}
}

// getImageDescriptor 获取镜像描述符
func (is *ImageStreamer) getImageDescriptor(ref name.Reference, options []remote.Option) (*remote.Descriptor, error) {
	return remote.Get(ref, options...)
}

func setDownloadHeaders(c *gin.Context, filename string, compressed bool) {
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")
	if compressed {
		c.Header("Content-Encoding", "gzip")
	}
}

// writeDownloadError 在流已经开始后中止响应，让客户端识别不完整的 tar。
func writeDownloadError(c *gin.Context, err error, message string) {
	if c.Request.Context().Err() != nil {
		return
	}
	if c.Writer.Written() {
		log.Printf("%s: %v", message, err)
		panic(http.ErrAbortHandler)
	}
	c.Writer.Header().Del("Content-Type")
	c.JSON(http.StatusInternalServerError, gin.H{"error": message + ": " + err.Error()})
}

// StreamImageToGin 流式响应到Gin
func (is *ImageStreamer) StreamImageToGin(ctx context.Context, imageRef string, c *gin.Context, options *StreamOptions) error {
	if options == nil {
		options = &StreamOptions{UseCompressedLayers: true}
	}

	ref, err := resolveOfflineReference(imageRef)
	if err != nil {
		return fmt.Errorf("解析镜像引用失败: %w", err)
	}

	contextOptions := append(slices.Clone(is.remoteOptions), remote.WithContext(ctx))
	desc, err := is.getImageDescriptor(ref, contextOptions)
	if err != nil {
		return fmt.Errorf("获取镜像描述失败: %w", err)
	}

	filename := strings.ReplaceAll(imageRef, "/", "_") + ".tar"
	setDownloadHeaders(c, filename, options.Compression)

	return writeArchiveWithDigest(c, func(w io.Writer) error {
		if desc.MediaType == types.OCIImageIndex || desc.MediaType == types.DockerManifestList {
			return is.streamMultiArchImage(ctx, desc, w, options, imageRef)
		}
		return is.streamSingleImage(ctx, desc, w, options, imageRef)
	})
}

// Content-Digest 是传输完成后的提示，只在客户端或反代保留 HTTP trailers 时可读。
func writeArchiveWithDigest(c *gin.Context, stream func(io.Writer) error) error {
	c.Writer.Header().Add("Trailer", "Content-Digest")
	digest := sha256.New()
	if err := stream(io.MultiWriter(c.Writer, digest)); err != nil {
		if !c.Writer.Written() {
			for _, name := range []string{"Trailer", "Content-Disposition", "Content-Encoding"} {
				c.Writer.Header().Del(name)
			}
		}
		return err
	}
	c.Header("Content-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(digest.Sum(nil))+":")
	return nil
}

// streamMultiArchImage 处理多架构镜像
func (is *ImageStreamer) streamMultiArchImage(ctx context.Context, desc *remote.Descriptor, writer io.Writer, options *StreamOptions, imageRef string) error {
	img, err := is.selectPlatformImage(desc, options)
	if err != nil {
		return err
	}

	return is.streamImageLayers(ctx, img, writer, options, imageRef)
}

// streamSingleImage 处理单架构镜像
func (is *ImageStreamer) streamSingleImage(ctx context.Context, desc *remote.Descriptor, writer io.Writer, options *StreamOptions, imageRef string) error {
	img, err := desc.Image()
	if err != nil {
		return fmt.Errorf("获取镜像失败: %w", err)
	}

	return is.streamImageLayers(ctx, img, writer, options, imageRef)
}

// streamImageLayers 处理镜像层
func (is *ImageStreamer) streamImageLayers(ctx context.Context, img v1.Image, writer io.Writer, options *StreamOptions, imageRef string) (err error) {
	var finalWriter io.Writer = writer

	if options.Compression {
		gzWriter := gzip.NewWriter(writer)
		defer func() {
			if err == nil {
				err = gzWriter.Close()
			}
		}()
		finalWriter = gzWriter
	}

	tarWriter := tar.NewWriter(finalWriter)
	defer func() {
		if err == nil {
			err = tarWriter.Close()
		}
	}()

	configFile, err := img.ConfigFile()
	if err != nil {
		return fmt.Errorf("获取镜像配置失败: %w", err)
	}

	layers, err := img.Layers()
	if err != nil {
		return fmt.Errorf("获取镜像层失败: %w", err)
	}

	log.Printf("镜像包含 %d 层", len(layers))

	return is.streamDockerFormat(ctx, tarWriter, img, layers, configFile, imageRef, options)
}

// streamDockerFormat 生成Docker格式
func (is *ImageStreamer) streamDockerFormat(ctx context.Context, tarWriter *tar.Writer, img v1.Image, layers []v1.Layer, configFile *v1.ConfigFile, imageRef string, options *StreamOptions) error {
	return is.streamDockerFormatWithReturn(ctx, tarWriter, img, layers, configFile, imageRef, nil, nil, options, nil)
}

// streamDockerFormatWithReturn 生成Docker格式并返回manifest和repositories信息
func (is *ImageStreamer) streamDockerFormatWithReturn(ctx context.Context, tarWriter *tar.Writer, img v1.Image, layers []v1.Layer, configFile *v1.ConfigFile, imageRef string, manifestOut *map[string]interface{}, repositoriesOut *map[string]map[string]string, options *StreamOptions, written map[string]bool) error {
	configDigest, err := img.ConfigName()
	if err != nil {
		return err
	}

	configData, err := json.Marshal(configFile)
	if err != nil {
		return err
	}

	configHeader := &tar.Header{
		Name: configDigest.String() + ".json",
		Size: int64(len(configData)),
		Mode: 0644,
	}

	if !written[configHeader.Name] {
		if err := tarWriter.WriteHeader(configHeader); err != nil {
			return err
		}
		if _, err := tarWriter.Write(configData); err != nil {
			return err
		}
		if written != nil {
			written[configHeader.Name] = true
		}
	}

	layerDigests := make([]string, len(layers))
	for i, layer := range layers {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if err := func() error {
			digest, err := layer.Digest()
			if err != nil {
				return err
			}
			layerDigests[i] = digest.String()

			layerDir := digest.String()
			if written[layerDir] {
				return nil
			}
			layerHeader := &tar.Header{
				Name:     layerDir + "/",
				Typeflag: tar.TypeDir,
				Mode:     0755,
			}

			if err := tarWriter.WriteHeader(layerHeader); err != nil {
				return err
			}

			var layerSize int64
			var layerReader io.ReadCloser

			if options != nil && options.UseCompressedLayers {
				layerSize, err = layer.Size()
				if err != nil {
					return err
				}
				layerReader, err = layer.Compressed()
			} else {
				layerSize, err = partial.UncompressedSize(layer)
				if err != nil {
					return err
				}
				layerReader, err = layer.Uncompressed()
			}

			if err != nil {
				return err
			}
			defer layerReader.Close()

			layerTarHeader := &tar.Header{
				Name: layerDir + "/layer.tar",
				Size: layerSize,
				Mode: 0644,
			}

			if err := tarWriter.WriteHeader(layerTarHeader); err != nil {
				return err
			}

			if _, err := io.Copy(tarWriter, layerReader); err != nil {
				return err
			}
			if written != nil {
				written[layerDir] = true
			}
			return nil
		}(); err != nil {
			return err
		}

		log.Printf("已处理层 %d/%d", i+1, len(layers))
	}

	singleManifest := map[string]interface{}{
		"Config":   configDigest.String() + ".json",
		"RepoTags": []string{imageRef},
		"Layers": func() []string {
			var layers []string
			for _, digest := range layerDigests {
				layers = append(layers, digest+"/layer.tar")
			}
			return layers
		}(),
	}

	repositories := make(map[string]map[string]string)
	parts := strings.Split(imageRef, ":")
	if len(parts) == 2 {
		repoName := parts[0]
		tag := parts[1]
		repositories[repoName] = map[string]string{tag: configDigest.String()}
	}

	if manifestOut != nil && repositoriesOut != nil {
		*manifestOut = singleManifest
		*repositoriesOut = repositories
		return nil
	}

	manifest := []map[string]interface{}{singleManifest}

	manifestData, err := json.Marshal(manifest)
	if err != nil {
		return err
	}

	manifestHeader := &tar.Header{
		Name: "manifest.json",
		Size: int64(len(manifestData)),
		Mode: 0644,
	}

	if err := tarWriter.WriteHeader(manifestHeader); err != nil {
		return err
	}

	if _, err := tarWriter.Write(manifestData); err != nil {
		return err
	}

	repositoriesData, err := json.Marshal(repositories)
	if err != nil {
		return err
	}

	repositoriesHeader := &tar.Header{
		Name: "repositories",
		Size: int64(len(repositoriesData)),
		Mode: 0644,
	}

	if err := tarWriter.WriteHeader(repositoriesHeader); err != nil {
		return err
	}

	_, err = tarWriter.Write(repositoriesData)
	return err
}

// processImageForBatch 处理镜像的公共逻辑
func (is *ImageStreamer) processImageForBatch(ctx context.Context, img v1.Image, tarWriter *tar.Writer, imageRef string, options *StreamOptions, written map[string]bool) (map[string]interface{}, map[string]map[string]string, error) {
	layers, err := img.Layers()
	if err != nil {
		return nil, nil, fmt.Errorf("获取镜像层失败: %w", err)
	}

	configFile, err := img.ConfigFile()
	if err != nil {
		return nil, nil, fmt.Errorf("获取镜像配置失败: %w", err)
	}

	log.Printf("镜像包含 %d 层", len(layers))

	var manifest map[string]interface{}
	var repositories map[string]map[string]string

	err = is.streamDockerFormatWithReturn(ctx, tarWriter, img, layers, configFile, imageRef, &manifest, &repositories, options, written)
	if err != nil {
		return nil, nil, err
	}

	return manifest, repositories, nil
}

func (is *ImageStreamer) streamSingleImageForBatch(ctx context.Context, tarWriter *tar.Writer, imageRef string, options *StreamOptions, written map[string]bool) (map[string]interface{}, map[string]map[string]string, error) {
	ref, err := resolveOfflineReference(imageRef)
	if err != nil {
		return nil, nil, fmt.Errorf("解析镜像引用失败: %w", err)
	}

	contextOptions := append(slices.Clone(is.remoteOptions), remote.WithContext(ctx))

	desc, err := is.getImageDescriptor(ref, contextOptions)
	if err != nil {
		return nil, nil, fmt.Errorf("获取镜像描述失败: %w", err)
	}

	var img v1.Image

	switch desc.MediaType {
	case types.OCIImageIndex, types.DockerManifestList:
		img, err = is.selectPlatformImage(desc, options)
		if err != nil {
			return nil, nil, fmt.Errorf("选择平台镜像失败: %w", err)
		}
	case types.OCIManifestSchema1, types.DockerManifestSchema2:
		img, err = desc.Image()
		if err != nil {
			return nil, nil, fmt.Errorf("获取镜像失败: %w", err)
		}
	default:
		img, err = desc.Image()
		if err != nil {
			return nil, nil, fmt.Errorf("获取镜像失败: %w", err)
		}
	}

	return is.processImageForBatch(ctx, img, tarWriter, imageRef, options, written)
}

// selectPlatformImage 从多架构镜像中选择合适的平台镜像
func (is *ImageStreamer) selectPlatformImage(desc *remote.Descriptor, options *StreamOptions) (v1.Image, error) {
	index, err := desc.ImageIndex()
	if err != nil {
		return nil, fmt.Errorf("获取镜像索引失败: %w", err)
	}

	manifest, err := index.IndexManifest()
	if err != nil {
		return nil, fmt.Errorf("获取索引清单失败: %w", err)
	}

	var selectedDesc *v1.Descriptor
	for _, m := range manifest.Manifests {
		if m.Platform == nil {
			continue
		}

		if options.Platform != "" {
			platformParts := strings.Split(options.Platform, "/")
			if len(platformParts) >= 2 {
				targetOS := platformParts[0]
				targetArch := platformParts[1]
				targetVariant := ""
				if len(platformParts) >= 3 {
					targetVariant = platformParts[2]
				}

				if m.Platform.OS == targetOS &&
					m.Platform.Architecture == targetArch &&
					m.Platform.Variant == targetVariant {
					selectedDesc = &m
					break
				}
			}
		} else if m.Platform.OS == "linux" && m.Platform.Architecture == "amd64" {
			selectedDesc = &m
			break
		}
	}

	if selectedDesc == nil && len(manifest.Manifests) > 0 {
		selectedDesc = &manifest.Manifests[0]
	}

	if selectedDesc == nil {
		return nil, fmt.Errorf("未找到合适的平台镜像")
	}

	img, err := index.Image(selectedDesc.Digest)
	if err != nil {
		return nil, fmt.Errorf("获取选中镜像失败: %w", err)
	}

	return img, nil
}

var globalImageStreamer *ImageStreamer

// InitImageStreamer 初始化镜像下载器
func InitImageStreamer() {
	globalImageStreamer = NewImageStreamer(nil)
}

// formatPlatformText 格式化平台文本
func formatPlatformText(platform string) string {
	if platform == "" {
		return "自动选择"
	}
	return platform
}

// InitImageTarRoutes 初始化镜像下载路由
func InitImageTarRoutes(router *gin.Engine) {
	imageAPI := router.Group("/api/image")
	{
		imageAPI.GET("/download", handleDirectImageDownload)
		imageAPI.GET("/info", handleImageInfo)
		imageAPI.GET("/batch", handleSimpleBatchDownload)
		imageAPI.POST("/batch", handleSimpleBatchDownload)
	}
}

// resolveImageRef 从 query image 读取镜像引用，避免 path 段用 _ 代替 / 导致下划线歧义。
func resolveImageRef(c *gin.Context) string {
	return strings.TrimSpace(c.Query("image"))
}

var errOfflineRegistryNotAllowed = errors.New("镜像 Registry 未配置或已禁用")

// 离线镜像与 Registry 代理共用启用名单，并只使用配置中的上游地址。
func resolveOfflineReference(image string) (name.Reference, error) {
	ref, err := name.ParseReference(image)
	if err != nil {
		return nil, err
	}
	registry := ref.Context().RegistryStr()
	if registry == name.DefaultRegistry {
		return ref, nil
	}
	upstreamHost := name.DefaultRegistry
	if registry != "registry-1.docker.io" {
		mapping, ok := registryDetector.getRegistryMapping(registry)
		if !ok {
			return nil, errOfflineRegistryNotAllowed
		}
		upstreamHost = mapping.Upstream
	}
	upstream := upstreamHost + "/" + ref.Context().RepositoryStr()
	if _, ok := ref.(name.Digest); ok {
		return name.NewDigest(upstream + "@" + ref.Identifier())
	}
	return name.NewTag(upstream + ":" + ref.Identifier())
}

func validateOfflineImage(c *gin.Context, image string) (name.Reference, bool) {
	ref, err := resolveOfflineReference(image)
	if errors.Is(err, errOfflineRegistryNotAllowed) {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return nil, false
	}
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "镜像引用格式错误: " + err.Error()})
		return nil, false
	}
	if allowed, reason := utils.GlobalAccessController.CheckDockerAccess(image); !allowed {
		c.JSON(http.StatusForbidden, gin.H{"error": reason})
		return nil, false
	}
	return ref, true
}

func withImageTag(image, tag string) string {
	if tag == "" {
		tag = "latest"
	}
	last := image[strings.LastIndex(image, "/")+1:]
	if !strings.ContainsAny(last, ":@") {
		return image + ":" + tag
	}
	return image
}

// handleDirectImageDownload 处理单镜像下载
func handleDirectImageDownload(c *gin.Context) {
	imageRef := resolveImageRef(c)
	if imageRef == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少镜像参数"})
		return
	}

	platform := c.Query("platform")
	imageRef = withImageTag(imageRef, c.Query("tag"))
	useCompressed := c.DefaultQuery("compressed", "true") == "true"

	if _, ok := validateOfflineImage(c, imageRef); !ok {
		return
	}

	if c.Query("mode") == "prepare" {
		userID := getUserID(c)
		contentKey := generateContentFingerprint([]string{imageRef}, platform)

		if !singleImageDebouncer.ShouldAllow(userID, contentKey) {
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error":       "请求过于频繁，请稍后再试",
				"retry_after": 5,
			})
			return
		}

		ip, userAgent := getClientIdentity(c)
		token, err := singleDownloadTokens.create(SingleDownloadRequest{
			Image:               imageRef,
			Platform:            platform,
			UseCompressedLayers: useCompressed,
		}, ip, userAgent)
		if err != nil {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": err.Error()})
			return
		}

		q := url.Values{}
		q.Set("image", imageRef)
		q.Set("token", token)
		c.JSON(http.StatusOK, gin.H{"download_url": "/api/image/download?" + q.Encode()})
		return
	}

	token := c.Query("token")
	if token == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少下载令牌"})
		return
	}

	ip, userAgent := getClientIdentity(c)
	req, ok := singleDownloadTokens.consume(token, ip, userAgent)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效或过期的下载令牌"})
		return
	}
	if req.Image != imageRef {
		c.JSON(http.StatusBadRequest, gin.H{"error": "下载令牌与镜像不匹配"})
		return
	}

	options := &StreamOptions{
		Platform:            req.Platform,
		Compression:         false,
		UseCompressedLayers: req.UseCompressedLayers,
	}

	ctx := c.Request.Context()
	log.Printf("下载镜像: %s (平台: %s)", req.Image, formatPlatformText(req.Platform))

	if err := globalImageStreamer.StreamImageToGin(ctx, req.Image, c, options); err != nil {
		writeDownloadError(c, err, "镜像下载失败")
		return
	}
}

// handleSimpleBatchDownload 处理批量下载
func handleSimpleBatchDownload(c *gin.Context) {
	if c.Request.Method == http.MethodGet {
		token := c.Query("token")
		if token == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "缺少下载令牌"})
			return
		}

		ip, userAgent := getClientIdentity(c)
		req, ok := batchDownloadTokens.consume(token, ip, userAgent)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效或过期的下载令牌"})
			return
		}

		if len(req.Images) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "镜像列表不能为空"})
			return
		}

		for _, image := range req.Images {
			if _, ok := validateOfflineImage(c, image); !ok {
				return
			}
		}

		options := &StreamOptions{
			Platform:            req.Platform,
			Compression:         false,
			UseCompressedLayers: req.UseCompressedLayers,
		}

		ctx := c.Request.Context()
		log.Printf("批量下载 %d 个镜像 (平台: %s)", len(req.Images), formatPlatformText(req.Platform))

		filename := fmt.Sprintf("batch_%d_images.tar", len(req.Images))
		setDownloadHeaders(c, filename, options.Compression)

		if err := writeArchiveWithDigest(c, func(w io.Writer) error { return globalImageStreamer.StreamMultipleImages(ctx, req.Images, w, options) }); err != nil {
			writeDownloadError(c, err, "批量镜像下载失败")
			return
		}
		return
	}

	if c.Query("mode") != "prepare" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "只支持prepare模式"})
		return
	}

	var req struct {
		Images              []string `json:"images" binding:"required"`
		Platform            string   `json:"platform"`
		UseCompressedLayers *bool    `json:"useCompressedLayers"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	if len(req.Images) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "镜像列表不能为空"})
		return
	}

	cfg := config.GetConfig()
	if len(req.Images) > cfg.Download.MaxImages {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("镜像数量超过限制，最大允许: %d", cfg.Download.MaxImages),
		})
		return
	}

	for i, image := range req.Images {
		req.Images[i] = withImageTag(strings.TrimSpace(image), "latest")
		if _, ok := validateOfflineImage(c, req.Images[i]); !ok {
			return
		}
	}

	userID := getUserID(c)
	contentKey := generateContentFingerprint(req.Images, req.Platform)

	if !batchImageDebouncer.ShouldAllow(userID, contentKey) {
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error":       "批量下载请求过于频繁，请稍后再试",
			"retry_after": 60,
		})
		return
	}

	useCompressed := true
	if req.UseCompressedLayers != nil {
		useCompressed = *req.UseCompressedLayers
	}

	batchReq := BatchDownloadRequest{
		Images:              req.Images,
		Platform:            req.Platform,
		UseCompressedLayers: useCompressed,
	}

	ip, userAgent := getClientIdentity(c)
	token, err := batchDownloadTokens.create(batchReq, ip, userAgent)
	if err != nil {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"download_url": fmt.Sprintf("/api/image/batch?token=%s", token)})
}

// handleImageInfo 处理镜像信息查询
func handleImageInfo(c *gin.Context) {
	imageRef := resolveImageRef(c)
	if imageRef == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少镜像参数"})
		return
	}

	imageRef = withImageTag(imageRef, c.Query("tag"))
	ref, ok := validateOfflineImage(c, imageRef)
	if !ok {
		return
	}

	ctx := c.Request.Context()
	contextOptions := append(slices.Clone(globalImageStreamer.remoteOptions), remote.WithContext(ctx))

	desc, err := globalImageStreamer.getImageDescriptor(ref, contextOptions)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取镜像信息失败: " + err.Error()})
		return
	}

	info := gin.H{
		"name":      imageRef,
		"mediaType": desc.MediaType,
		"digest":    desc.Digest.String(),
		"size":      desc.Size,
	}

	if desc.MediaType == types.OCIImageIndex || desc.MediaType == types.DockerManifestList {
		index, err := desc.ImageIndex()
		if err == nil {
			manifest, err := index.IndexManifest()
			if err == nil {
				var platforms []string
				for _, m := range manifest.Manifests {
					if m.Platform != nil {
						platforms = append(platforms, m.Platform.String())
					}
				}
				info["platforms"] = platforms
				info["multiArch"] = true
			}
		}
	} else {
		info["multiArch"] = false
	}

	if c.Query("preview") == "1" {
		preview, err := globalImageStreamer.previewImage(desc, c.Query("platform"))
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "无法读取镜像平台与大小"})
			return
		}
		info["preview"] = preview
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": info})
}

func (is *ImageStreamer) previewImage(desc *remote.Descriptor, platform string) (gin.H, error) {
	var img v1.Image
	var err error
	if desc.MediaType == types.OCIImageIndex || desc.MediaType == types.DockerManifestList {
		img, err = is.selectPlatformImage(desc, &StreamOptions{Platform: platform})
	} else {
		img, err = desc.Image()
	}
	if err != nil {
		return nil, err
	}
	cfg, err := img.ConfigFile()
	if err != nil {
		return nil, err
	}
	manifest, err := img.Manifest()
	if err != nil {
		return nil, err
	}
	digest, err := img.Digest()
	if err != nil {
		return nil, err
	}
	var size int64
	for _, layer := range manifest.Layers {
		if layer.Size < 0 || layer.Size > math.MaxInt64-size {
			return nil, fmt.Errorf("invalid layer size")
		}
		size += layer.Size
	}
	actual := v1.Platform{OS: cfg.OS, Architecture: cfg.Architecture, Variant: cfg.Variant}
	return gin.H{"platform": actual.String(), "compressed_layer_bytes": size, "manifest_digest": digest.String()}, nil
}

// StreamMultipleImages 批量下载多个镜像
func (is *ImageStreamer) StreamMultipleImages(ctx context.Context, imageRefs []string, writer io.Writer, options *StreamOptions) (resultErr error) {
	if options == nil {
		options = &StreamOptions{UseCompressedLayers: true}
	}

	var finalWriter io.Writer = writer
	if options.Compression {
		gzWriter := gzip.NewWriter(writer)
		defer func() {
			if resultErr == nil {
				resultErr = gzWriter.Close()
			}
		}()
		finalWriter = gzWriter
	}

	tarWriter := tar.NewWriter(finalWriter)
	defer func() {
		if resultErr == nil {
			resultErr = tarWriter.Close()
		}
	}()

	var allManifests []map[string]interface{}
	written := make(map[string]bool)
	var allRepositories = make(map[string]map[string]string)

	for i, imageRef := range imageRefs {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		log.Printf("处理镜像 %d/%d: %s", i+1, len(imageRefs), imageRef)

		timeoutCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		manifest, repositories, err := is.streamSingleImageForBatch(timeoutCtx, tarWriter, imageRef, options, written)
		cancel()

		if err != nil {
			log.Printf("下载镜像 %s 失败: %v", imageRef, err)
			return fmt.Errorf("下载镜像 %s 失败: %w", imageRef, err)
		}

		if manifest == nil {
			return fmt.Errorf("镜像 %s manifest数据为空", imageRef)
		}

		allManifests = append(allManifests, manifest)

		for repo, tags := range repositories {
			if allRepositories[repo] == nil {
				allRepositories[repo] = make(map[string]string)
			}
			for tag, digest := range tags {
				allRepositories[repo][tag] = digest
			}
		}
	}

	manifestData, err := json.Marshal(allManifests)
	if err != nil {
		return fmt.Errorf("序列化manifest失败: %w", err)
	}

	manifestHeader := &tar.Header{
		Name: "manifest.json",
		Size: int64(len(manifestData)),
		Mode: 0644,
	}

	if err := tarWriter.WriteHeader(manifestHeader); err != nil {
		return fmt.Errorf("写入manifest header失败: %w", err)
	}

	if _, err := tarWriter.Write(manifestData); err != nil {
		return fmt.Errorf("写入manifest数据失败: %w", err)
	}

	repositoriesData, err := json.Marshal(allRepositories)
	if err != nil {
		return fmt.Errorf("序列化repositories失败: %w", err)
	}

	repositoriesHeader := &tar.Header{
		Name: "repositories",
		Size: int64(len(repositoriesData)),
		Mode: 0644,
	}

	if err := tarWriter.WriteHeader(repositoriesHeader); err != nil {
		return fmt.Errorf("写入repositories header失败: %w", err)
	}

	if _, err := tarWriter.Write(repositoriesData); err != nil {
		return fmt.Errorf("写入repositories数据失败: %w", err)
	}

	log.Printf("批量下载完成，共处理 %d 个镜像", len(imageRefs))
	return nil
}
