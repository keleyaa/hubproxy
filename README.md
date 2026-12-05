<img src="./assets/readme/hero.svg" width="100%" alt="HubProxy：GitHub、Hugging Face 与 Docker 的自托管加速代理">

# 自托管下载加速

在自己的服务器上运行 HubProxy：拉取公开 Docker 镜像，转发 GitHub 和 Hugging Face 文件，或把镜像打包成可离线导入的 tar。自带 Web 界面，也可直接用命令行。

[CI 状态](https://github.com/keleyaa/hubproxy/actions/workflows/ci.yml) · [下载发行版](https://github.com/keleyaa/hubproxy/releases) · [中文文档](https://docs.52013120.xyz/) · [English docs](https://docs.52013120.xyz/en/) · [MIT](./LICENSE)

## 快速开始

在仓库根目录用 Docker Compose 启动，再检查服务是否就绪：

```bash
docker compose up -d
curl -fsS \
  http://127.0.0.1:5000/ready
```

打开 <http://127.0.0.1:5000/>。Compose 使用 `ghcr.io/keleyaa/hubproxy`（Linux amd64 / arm64），只读挂载 [`src/config.toml`](./src/config.toml)，已配置日志轮转。默认端口映射会监听宿主机所有地址；若由宿主机反代，在 Compose 中改为 `127.0.0.1:5000:5000`；若反代也在同一容器网络，可移除宿主机端口映射。生产环境建议使用 HTTPS，详见[反向代理指南](./docs/src/content/docs/deployment/reverse-proxy.mdx)。

> 不用 Docker？[发行版](https://github.com/keleyaa/hubproxy/releases)提供二进制压缩包与 `.deb`、`.rpm`、`.apk`。安装方法见[系统安装指南](./docs/src/content/docs/getting-started/install.mdx)。

## 开始下载

把 `example.com` 换成你的 HubProxy 域名。Docker 镜像名前加代理域名；文件下载则把完整原始 URL 接在代理地址后面。

```bash
# Docker Hub 及已启用的其他公开 Registry
docker pull example.com/nginx
docker pull example.com/ghcr.io/owner/image:tag

# GitHub Release 附件
curl -fL -o jq-linux-amd64 'https://example.com/https://github.com/jqlang/jq/releases/download/jq-1.7.1/jq-linux-amd64'

# Hugging Face 文件
curl -fL -o config.json 'https://example.com/https://huggingface.co/bert-base-uncased/resolve/main/config.json'
```

| 在 Web 界面里 | 可以做什么 |
| --- | --- |
| **链接加速** | 粘贴 GitHub 或 Hugging Face 文件地址，生成可复制的链接 |
| **Release 下载** | 按公开仓库找版本、筛选附件并查看可用校验摘要 |
| **镜像搜索** | 搜索 Docker Hub，查看标签、架构和 `docker pull` 命令 |
| **离线镜像** | 选平台并下载单镜像或批量 tar；到目标机器用 `docker load -i image.tar` 导入 |

<img src="./.github/demo/demo.png" width="100%" alt="HubProxy 实际首页：彩色路线围绕下载加速入口">

## 部署前要知道

- **Docker 拉取**：常规 Registry 代理面向公开镜像，不支持私有仓库认证。开启磁盘缓存后，已命中的 Docker Blob 才支持层内 Range；未命中时返回 `416`。
- **文件代理**：GitHub / Hugging Face 续传依赖上游支持 Range；完整文件大小默认上限为 2 GiB，可通过 `[server].fileSize` 调整。
- **离线 tar**：不支持断点续传。批量默认最多 10 个镜像；下载令牌一次性有效、期限 2 分钟，并绑定客户端 IP 和 User-Agent。成功下载可通过 `Content-Digest` trailer 校验（客户端和反代需支持 trailer）。
- **可选功能**：磁盘缓存、公开状态页、Prometheus 指标及 Sub-Store 的已认证 Gist 同步默认关闭。仅在可信实例启用 Gist 同步；磁盘缓存需单独挂载可写目录。

[配置参考](./docs/src/content/docs/configuration/reference.mdx) · [环境变量](./docs/src/content/docs/configuration/environment.mdx) · [离线镜像 API](./docs/src/content/docs/guides/offline-images.mdx) · [部署架构](./docs/src/content/docs/deployment/architecture.mdx)

## 开发与验证

使用 Node.js 24+ 和 `src/go.mod` 声明的 Go 工具链，从仓库根目录运行：

```bash
make test   # 构建嵌入式前端并运行 Go 测试
make vet    # 构建嵌入式前端并运行 go vet
```

[`src/`](./src/) 为 Go 服务，[`web/`](./web/) 为 Vue 前端，[`docs/`](./docs/) 为 Astro Starlight 文档，[`packaging/`](./packaging/) 为 Linux 安装包配置。

本仓库基于 [sky22333/hubproxy](https://github.com/sky22333/hubproxy) Fork，独立维护，不会自动同步上游。许可证为 [MIT](./LICENSE)。
