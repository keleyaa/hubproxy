<p align="center">
  <img src="./web/public/hubproxy-logo.svg" width="72" alt="HubProxy">
</p>

<h1 align="center">HubProxy</h1>

<p align="center">
  <strong>自托管的 Docker、GitHub 与 Hugging Face 加速代理</strong><br>
  把原始地址变成可直接使用的路径，部署在你自己的网络里。
</p>

<p align="center">
  <a href="https://github.com/keleyaa/hubproxy/actions/workflows/ci.yml"><img src="https://github.com/keleyaa/hubproxy/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/keleyaa/hubproxy/blob/main/LICENSE"><img src="https://img.shields.io/github/license/keleyaa/hubproxy?style=flat-square" alt="MIT License"></a>
  <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.26"></a>
  <a href="https://www.docker.com/"><img src="https://img.shields.io/badge/Docker-multi--arch-2496ED?style=flat-square&logo=docker&logoColor=white" alt="Docker multi-arch"></a>
</p>

<p align="center">
  <img src="./assets/readme/hero.svg" width="100%" alt="HubProxy 请求路径：来源经过 HubProxy 中继后变成可用结果">
</p>

HubProxy 是一个 Go 单二进制服务，统一处理三类常见的受限网络请求：Docker Registry 拉取、GitHub / Hugging Face 文件下载，以及离线镜像打包。它不依赖第三方免费代理，配置、带宽和访问边界都由你自己控制。

> **Fork 维护说明**：本仓库基于 [上游项目 `sky22333/hubproxy`](https://github.com/sky22333/hubproxy) Fork，并由 `keleyaa/hubproxy` 独立维护。上游更新不会自动覆盖本仓库；需要的功能会经过筛选后再移植和适配。

## 能做什么

| 场景 | 解决的问题 | 关键能力 |
| --- | --- | --- |
| Docker 镜像 | 拉取 Docker Hub 或第三方 Registry 镜像 | Registry API v2、Manifest / Token 缓存、GHCR / GCR / Quay / K8s Registry |
| GitHub / Hugging Face | Release、Raw、Clone 或模型文件下载慢 | 流式转发、HTTP Range 续传、受控重定向、脚本 URL 改写 |
| 离线镜像 | 没有本地 Docker 时准备可导入的镜像包 | 单镜像 / 批量 tar、`docker load` 兼容、目标架构选择 |
| Web 工作台 | 不想记住 API 参数或镜像标签 | 链接生成、镜像搜索、标签与架构浏览 |

## 工作路径

<p align="center">
  <img src="./assets/readme/workflow.svg" width="100%" alt="GitHub、Hugging Face 和 Docker 请求经过 HubProxy 后得到可用结果">
</p>

## 快速开始

### Docker（推荐）

```bash
docker run -d \
  --name hubproxy \
  -p 5000:5000 \
  --restart always \
  -v "$PWD/config.toml:/app/config.toml:ro" \
  ghcr.io/keleyaa/hubproxy
```

验证服务：

```bash
curl http://127.0.0.1:5000/ready
```

不需要自定义配置时，可以省略 volume 挂载。生产环境建议使用自有域名、反向代理和 HTTPS。

### Sub-Store Gist 同步（环境变量）

不挂载配置文件时，可直接用环境变量显式开启私有 Gist 同步：

```bash
docker run -d \
  --name hubproxy \
  -p 5000:5000 \
  --restart always \
  -e ENABLE_GIST_API=true \
  ghcr.io/keleyaa/hubproxy
```

若已挂载 `config.toml`，该环境变量会覆盖其中的 `[access].enableGistAPI`。只应在可信的自托管实例中开启。

### 安装脚本

脚本会识别 `amd64` / `arm64` 以及 `apt`、`dnf`、`apk`，并从 GitHub Releases 安装对应包：

```bash
curl -fsSL https://raw.githubusercontent.com/keleyaa/hubproxy/main/install.sh | sh
```

安装后配置文件位于 `/etc/hubproxy/config.toml`，服务会自动启动。

## 第一次使用

把下面的 `example.com` 替换为你的 HubProxy 地址。

```bash
# Docker Hub 官方镜像
docker pull example.com/nginx

# Docker Hub 用户镜像
docker pull example.com/user/app:tag

# GitHub Release / Raw / Clone
wget -O app.tar.gz "https://example.com/https://github.com/owner/repo/releases/download/v1.0.0/app.tar.gz"
git clone "https://example.com/https://github.com/owner/repo.git"

# Hugging Face 文件
curl -L -O "https://example.com/https://huggingface.co/bert-base-uncased/resolve/main/config.json"
```

完整原始 URL 是推荐写法。HubProxy 也支持省略内部地址的 `https://`，但不支持把 GitHub 域名改成任意路径前缀。

## Web 界面

开启配置中的 `enableFrontend = true` 后，访问 `http://127.0.0.1:5000/`：

<p align="center">
  <img src="./.github/demo/demo.png" width="100%" alt="HubProxy Web 界面：链接加速、Docker 镜像和镜像搜索">
</p>

Web 界面包含：

- 加速链接生成与复制，GitHub Release 浏览、附件筛选和摘要查看
- 单镜像平台和压缩层大小预览，单镜像 / 批量离线下载
- Docker Hub 镜像搜索、标签、架构和拉取命令
- 可选公开状态页

## 能力边界

这些限制会直接影响部署和使用方式：

- Docker Registry 当前使用匿名拉取，无法代理需要认证的私有镜像。
- Docker Blob 已命中磁盘缓存时支持 HTTP Range；磁盘缓存默认关闭，冷缓存不支持 layer 内 Range。
- GitHub / Hugging Face 文件支持 HTTP Range 和断点续传。开启 Release 缓存后仍需要向上游确认文件版本。
- Sub-Store 的私有 Gist 同步需显式开启 `[access].enableGistAPI`；该路径会将客户端 GitHub 令牌仅转发给 `api.github.com`，应只用于可信的自托管实例。
- 单文件大小默认上限为 2 GiB，可通过 `[server].fileSize` 调整。
- 批量离线镜像默认最多 10 个，可通过 `[download].maxImages` 调整；同一归档内相同层只写一次。
- 离线镜像 prepare token 有效期为 2 分钟，并绑定客户端 IP 与 User-Agent。成功传输附带 `Content-Digest` trailer，客户端和反代须支持透传才能读取。

磁盘缓存、下载限制及监控选项见[配置参考](docs/src/content/docs/configuration/reference.mdx)。

## 配置与文档

配置文件示例位于 [`src/config.toml`](./src/config.toml)。常用配置包括：

```toml
[server]
port = 5000
fileSize = 2147483648

[rateLimit]
requestLimit = 500
periodHours = 3.0

[access]
whiteList = []
blackList = ["*/malicious-repo"]
```

更多内容请查看官方文档：

- [中文文档](https://docs.52013120.xyz/)
- [English documentation](https://docs.52013120.xyz/en/)
- [推荐部署架构](https://docs.52013120.xyz/deployment/architecture/)
- [Docker 镜像源配置](https://docs.52013120.xyz/guides/docker-mirror-sources/)
- [GitHub / Hugging Face 加速](https://docs.52013120.xyz/guides/github-proxy/)
- [离线镜像包](https://docs.52013120.xyz/guides/offline-images/)

## 开发与验证

```bash
# 构建前端并嵌入 Go 服务
make web-build

# 运行 Go 测试
make test

# 运行静态检查
make vet
```

项目结构：

```text
src/       Go 服务、代理处理器、配置和测试
web/       Vue 3 + Vite 前端
docs/      Astro 文档站
packaging/ deb / rpm / apk / OpenRC / systemd 打包文件
```

## License

[MIT](./LICENSE)
