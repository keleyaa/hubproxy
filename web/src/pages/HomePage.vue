<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { Check, ChevronDown, Clipboard, Code2, ExternalLink, X } from 'lucide-vue-next'
import RouteArtwork from '@/components/RouteArtwork.vue'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import { copyText } from '@/lib/utils'

const expanded = ref(false)
const launchButton = ref<HTMLButtonElement>()
const input = ref('')
const output = ref('')
const error = ref('')
const copyState = ref<'idle' | 'copied' | 'failed'>('idle')
const urlField = ref<HTMLDivElement | null>(null)
const resultField = ref<HTMLInputElement | null>(null)
const commandStatus = ref('')
const host = computed(() => window.location.host)
const linkStatus = computed(() => {
  if (copyState.value === 'copied') return '加速链接已复制。'
  if (copyState.value === 'failed') return '浏览器未允许复制，已选中链接，可手动复制。'
  return output.value ? '加速链接已生成。' : ''
})

const examples = [
  { label: 'GitHub 安装包', url: 'https://github.com/jqlang/jq/releases/download/jq-1.7.1/jq-linux-amd64' },
  { label: 'Hugging Face 文件', url: 'https://huggingface.co/bert-base-uncased/resolve/main/config.json' },
] as const

const dockerExamples = computed(() => [
  {
    id: 'official',
    label: '官方镜像',
    original: 'docker pull nginx',
    accelerated: `docker pull ${host.value}/nginx`,
  },
  {
    id: 'user',
    label: '用户镜像',
    original: 'docker pull user/app:tag',
    accelerated: `docker pull ${host.value}/user/app:tag`,
  },
  {
    id: 'ghcr',
    label: 'GHCR',
    original: 'docker pull ghcr.io/org/app',
    accelerated: `docker pull ${host.value}/ghcr.io/org/app`,
  },
])

const allowedHosts = new Set([
  'github.com',
  'api.github.com',
  'raw.github.com',
  'raw.githubusercontent.com',
  'gist.githubusercontent.com',
  'gist.github.com',
  'huggingface.co',
  'cdn-lfs.hf.co',
  'github.githubassets.com',
  'opengraph.githubassets.com',
])

function parseSupportedLink(value: string): string | null {
  const candidate = /^https?:\/\//i.test(value) ? value : `https://${value}`
  try {
    const parsed = new URL(candidate)
    const hostname = parsed.hostname.toLowerCase()
    if (
      !/^https?:$/.test(parsed.protocol) ||
      parsed.port || parsed.username || parsed.password ||
      !allowedHosts.has(hostname) ||
      !isSupportedPath(hostname, parsed.pathname)
    ) {
      return null
    }
    parsed.hash = ''
    return parsed.toString()
  } catch {
    return null
  }
}

function isSupportedPath(hostname: string, pathname: string): boolean {
  switch (hostname) {
    case 'github.com':
      return (
        /^\/[^/]+\/[^/]+\/(?:releases|archive)\/.+/.test(pathname) ||
        /^\/[^/]+\/[^/]+\/(?:blob|raw)\/.+/.test(pathname) ||
        /^\/[^/]+\/[^/]+\/(?:info|git-).*/.test(pathname)
      )
    case 'api.github.com':
      return /^\/repos\/[^/]+\/[^/]+\/.+/.test(pathname) || /^\/gists(?:\/[0-9a-f]+)?$/i.test(pathname)
    case 'raw.github.com':
    case 'raw.githubusercontent.com':
      return /^\/[^/]+\/[^/]+\/.+\/.+/.test(pathname)
    case 'gist.githubusercontent.com':
    case 'gist.github.com':
    case 'github.githubassets.com':
    case 'opengraph.githubassets.com':
      return /^\/[^/]+\/.+/.test(pathname)
    case 'huggingface.co':
      return /^(?:\/spaces)?\/[^/]+\/.+/.test(pathname)
    case 'cdn-lfs.hf.co':
      return /^(?:\/spaces)?\/[^/]+\/[^/]+(?:\/.*)?$/.test(pathname)
    default:
      return false
  }
}

watch(input, () => {
  error.value = ''
  output.value = ''
  copyState.value = 'idle'
}, { flush: 'sync' })

function closeComposer() {
  expanded.value = false
  launchButton.value?.focus()
}

function toggleComposer() {
  if (expanded.value) {
    closeComposer()
    return
  }
  copyState.value = 'idle'
  expanded.value = true
  void nextTick(() => urlField.value?.querySelector('input')?.focus())
}

function fillLink(value: string) {
  input.value = value
  urlField.value?.querySelector('input')?.focus()
}

function formatLink() {
  copyState.value = 'idle'
  const link = input.value.trim()
  const source = link && parseSupportedLink(link)
  error.value = source ? '' : link ? '无法生成加速链接。请检查是否为 GitHub 或 Hugging Face 的文件链接。' : '先粘贴原始链接，或试用下方示例。'
  output.value = source ? `${window.location.origin}/${source}` : ''
  if (source) void nextTick(() => resultField.value?.focus())
  else urlField.value?.querySelector('input')?.focus()
}

async function onCopy() {
  const link = output.value
  if (!link) return
  const ok = await copyText(link)
  if (!expanded.value || output.value !== link) return
  copyState.value = ok ? 'copied' : 'failed'
  if (!ok) {
    resultField.value?.focus()
    resultField.value?.select()
  }
}

async function copyCommand(command: string) {
  commandStatus.value = await copyText(command) ? `已复制：${command}` : '复制失败，请手动选中命令。'
}
</script>

<template>
  <div class="route-home">
    <section class="route-hero" aria-labelledby="home-title">
      <RouteArtwork />
      <header class="route-intro">
        <h1 id="home-title">下载加速</h1>
        <p>粘贴 GitHub 或 Hugging Face 文件地址，生成可直接打开的加速链接。</p>
        <button ref="launchButton" class="route-launch pressable" type="button" aria-controls="link-composer" :aria-expanded="expanded" @click="toggleComposer">
          {{ expanded ? '收起加速表单' : '加速链接' }}<ChevronDown class="size-5" aria-hidden="true" />
        </button>
      </header>

      <div id="link-composer" class="route-reveal" :inert="!expanded">
        <div class="route-reveal__clip">
          <section class="route-composer" aria-labelledby="composer-title" @keydown.esc.stop.prevent="closeComposer">
            <header class="route-composer-heading">
              <h2 id="composer-title">加速链接</h2>
              <Button size="icon" variant="secondary" class="rounded-full" aria-label="关闭加速表单" @click="closeComposer">
                <X class="size-5" aria-hidden="true" />
              </Button>
            </header>
            <form novalidate @submit.prevent="formatLink">
              <label for="proxy-url" class="field-label mb-2">原始文件链接</label>
              <div ref="urlField" class="relative min-w-0">
                <Input id="proxy-url" v-model="input" name="proxy-url" class="h-12 pr-12" placeholder="https://github.com/…"
                  autocomplete="off" autocapitalize="off" spellcheck="false" inputmode="url"
                  :aria-invalid="!!error" :aria-describedby="error ? 'proxy-error' : 'proxy-hint'" />
                <button v-if="input" type="button" class="input-clear pressable" aria-label="清空原始链接" @click="fillLink('')">
                  <X class="size-4" aria-hidden="true" />
                </button>
              </div>
              <p v-if="error" id="proxy-error" class="mt-2 text-sm text-destructive" role="alert">{{ error }}</p>
              <p v-else id="proxy-hint" class="mt-2 text-sm text-muted-foreground">支持 Release 附件、Raw 文件和 Hugging Face 文件。</p>
              <div class="route-form-actions">
                <div class="flex flex-wrap gap-2">
                  <Button v-for="example in examples" :key="example.url" size="sm" variant="secondary" @click="fillLink(example.url)">{{ example.label }}</Button>
                </div>
                <Button type="submit" size="sm">生成链接</Button>
              </div>
            </form>
            <p class="sr-only" role="status">{{ linkStatus }}</p>
            <div class="route-reveal" :inert="!output">
              <div class="route-reveal__clip">
                <section class="route-result" aria-labelledby="proxy-result-label">
                  <label id="proxy-result-label" for="proxy-result" class="field-label mb-2">加速地址</label>
                  <input id="proxy-result" ref="resultField" :value="output" readonly name="proxy-result" class="result-url" translate="no" />
                  <div class="mt-3 flex flex-wrap justify-end gap-2">
                    <Button size="sm" variant="outline" class="route-copy" :data-copied="copyState === 'copied'"
                      :aria-label="copyState === 'copied' ? '已复制' : '复制链接'" @click="onCopy">
                      <span class="route-copy__labels" aria-hidden="true">
                        <span><Clipboard class="size-4" />复制链接</span>
                        <span><Check class="size-4" />已复制</span>
                      </span>
                    </Button>
                    <a :href="output || undefined" target="_blank" rel="noopener noreferrer" class="action-link" aria-label="在新标签页打开加速链接">
                      打开 <ExternalLink class="size-4" aria-hidden="true" />
                    </a>
                  </div>
                  <p v-if="copyState === 'failed'" class="mt-2 text-sm text-muted-foreground">{{ linkStatus }}</p>
                </section>
              </div>
            </div>
          </section>
        </div>
      </div>
    </section>

    <section class="home-download-guide" aria-labelledby="download-guide-title">
      <h2 id="download-guide-title" class="text-lg font-semibold">GitHub 与 Hugging Face 下载指南</h2>
      <p>在 GitHub Release 中复制附件地址，或打开仓库文件的 Raw 链接；在 Hugging Face 的文件列表中，复制模型权重或配置文件的下载链接。把文件链接粘贴到上方，即可生成加速地址。</p>
      <p>手里只有 GitHub 仓库地址？先<RouterLink to="/releases">查找 GitHub Release 附件</RouterLink>，不用逐个版本翻找。</p>
    </section>

    <details class="home-command-guide">
      <summary class="font-semibold"><Code2 class="mr-2 inline size-5 align-text-bottom text-primary" aria-hidden="true" />Docker 拉取命令示例</summary>
      <p class="mb-3 text-sm text-muted-foreground">在镜像名前加上本站域名，再用 <code translate="no">docker pull</code> 拉取。也可以<RouterLink to="/search" class="text-primary underline underline-offset-2">搜索 Docker Hub 镜像</RouterLink>，或<RouterLink to="/images" class="text-primary underline underline-offset-2">下载 Docker 离线镜像</RouterLink>。</p>
      <div class="divide-y divide-border border-t">
        <div v-for="item in dockerExamples" :key="item.id" class="flex flex-wrap items-center justify-between gap-2 py-3">
          <div class="min-w-0 flex-1">
            <p class="text-xs text-muted-foreground">{{ item.label }} · {{ item.original }}</p>
            <code class="break-all text-sm">{{ item.accelerated }}</code>
          </div>
          <Button size="sm" variant="outline" :aria-label="`复制${item.label}拉取命令`" @click="copyCommand(item.accelerated)">复制命令</Button>
        </div>
      </div>
      <p role="status" class="text-sm text-muted-foreground">{{ commandStatus }}</p>
    </details>
  </div>
</template>
