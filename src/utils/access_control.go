package utils

import (
	"strings"

	"github.com/google/go-containerregistry/pkg/name"

	"hubproxy/config"
)

// ResourceType 资源类型
type ResourceType string

const (
	ResourceTypeGitHub ResourceType = "github"
	ResourceTypeDocker ResourceType = "docker"
)

// AccessController 统一访问控制器
type AccessController struct {
}

// DockerImageInfo Docker镜像信息
type DockerImageInfo struct {
	Registry       string
	RepositoryPath string
	Namespace      string
	Repository     string
	Tag            string
	FullName       string
}

// GlobalAccessController 全局访问控制器实例
var GlobalAccessController = &AccessController{}

// ParseDockerImage 解析Docker镜像名称
func (ac *AccessController) ParseDockerImage(image string) DockerImageInfo {
	ref, err := name.ParseReference(strings.TrimPrefix(image, "docker://"))
	if err != nil {
		return DockerImageInfo{}
	}
	return dockerImageInfo(ref)
}

func dockerImageInfo(ref name.Reference) DockerImageInfo {
	repo := ref.Context()
	registry := canonicalDockerRegistry(repo.RegistryStr())
	path := repo.RepositoryStr()
	if registry == name.DefaultRegistry && !strings.Contains(path, "/") {
		path = "library/" + path
	}
	namespace, repository, ok := strings.Cut(path, "/")
	if !ok {
		namespace, repository = "library", path
	}
	return DockerImageInfo{
		Registry: registry, RepositoryPath: path,
		Namespace: namespace, Repository: repository, Tag: ref.Identifier(), FullName: namespace + "/" + repository,
	}
}

func canonicalDockerRegistry(registry string) string {
	switch registry {
	case "docker.io", "registry-1.docker.io":
		return name.DefaultRegistry
	default:
		return registry
	}
}

// CheckDockerAccess 检查Docker镜像访问权限
func (ac *AccessController) CheckDockerAccess(image string) (allowed bool, reason string) {
	imageInfo := ac.ParseDockerImage(image)
	if imageInfo.Registry == "" {
		return false, "镜像引用格式错误"
	}
	cfg := config.GetConfig()

	if len(cfg.Access.WhiteList) > 0 {
		if !ac.matchImageInList(imageInfo, cfg.Access.WhiteList) {
			return false, "不在Docker镜像白名单内"
		}
	}

	if len(cfg.Access.BlackList) > 0 {
		if ac.matchImageInList(imageInfo, cfg.Access.BlackList) {
			return false, "Docker镜像在黑名单内"
		}
	}

	return true, ""
}

// CheckGitHubAccess 检查GitHub仓库访问权限
func (ac *AccessController) CheckGitHubAccess(matches []string) (allowed bool, reason string) {
	if len(matches) < 2 {
		return false, "无效的GitHub仓库格式"
	}

	cfg := config.GetConfig()

	if len(cfg.Access.WhiteList) > 0 && !ac.checkList(matches, cfg.Access.WhiteList) {
		return false, "不在GitHub仓库白名单内"
	}

	if len(cfg.Access.BlackList) > 0 && ac.checkList(matches, cfg.Access.BlackList) {
		return false, "GitHub仓库在黑名单内"
	}

	return true, ""
}

// matchImageInList 检查Docker镜像是否在指定列表中
func (ac *AccessController) matchImageInList(imageInfo DockerImageInfo, list []string) bool {
	namespace := strings.ToLower(imageInfo.Namespace)
	repository := strings.ToLower(imageInfo.Repository)

	for _, item := range list {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}

		fullName := strings.ToLower(imageInfo.FullName)
		if domain, path, found := strings.Cut(item, "/"); found && strings.ContainsAny(domain, ".:") {
			if canonicalDockerRegistry(domain) != imageInfo.Registry {
				continue
			}
			item, fullName = path, strings.ToLower(imageInfo.RepositoryPath)
		}

		if fullName == item {
			return true
		}

		if item == namespace || item == namespace+"/*" {
			return true
		}

		if strings.HasSuffix(item, "*") {
			prefix := strings.TrimSuffix(item, "*")
			if strings.HasPrefix(fullName, prefix) {
				return true
			}
		}

		if strings.HasPrefix(item, "*/") {
			repoPattern := strings.TrimPrefix(item, "*/")
			if strings.HasSuffix(repoPattern, "*") {
				repoPrefix := strings.TrimSuffix(repoPattern, "*")
				if strings.HasPrefix(repository, repoPrefix) {
					return true
				}
			} else {
				if repository == repoPattern {
					return true
				}
			}
		}

		if strings.HasPrefix(fullName, item+"/") {
			return true
		}
	}
	return false
}

// checkList GitHub仓库检查逻辑
func (ac *AccessController) checkList(matches, list []string) bool {
	if len(matches) < 2 {
		return false
	}

	username := strings.ToLower(strings.TrimSpace(matches[0]))
	repoName := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(matches[1], ".git")))
	fullRepo := username + "/" + repoName

	for _, item := range list {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}

		if fullRepo == item {
			return true
		}

		if item == username || item == username+"/*" {
			return true
		}

		if strings.HasSuffix(item, "*") {
			prefix := strings.TrimSuffix(item, "*")
			if strings.HasPrefix(fullRepo, prefix) {
				return true
			}
		}

		if strings.HasPrefix(fullRepo, item+"/") {
			return true
		}

		if strings.HasPrefix(item, "*/") {
			p := item[2:]
			if p == repoName || (strings.HasSuffix(p, "*") && strings.HasPrefix(repoName, p[:len(p)-1])) {
				return true
			}
		}
	}
	return false
}
