<script setup lang="ts">
import { computed, ref } from 'vue'
import { ArrowDownToLine, Copy, FileArchive, Loader2, PackageOpen } from 'lucide-vue-next'
import { fetchReleases, type GitHubRelease } from '@/api'
import { copyText, errorMessage, formatSize } from '@/lib/utils'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import PageHero from '@/components/PageHero.vue'

const input = ref('')
const filter = ref('')
const loading = ref(false)
const error = ref('')
const copyStatus = ref('')
const copiedAsset = ref('')
const items = ref<GitHubRelease[]>([])
const activeRepo = ref('')
const page = ref(1)
const hasMore = ref(false)
const visibleItems = computed(() => items.value.map((item) => ({
  ...item,
  assets: item.assets.filter((asset) => asset.name.toLowerCase().includes(filter.value.trim().toLowerCase())),
})))

async function load(targetPage: number, fromInput = false) {
  if (loading.value) return
  error.value = ''
  copyStatus.value = ''
  copiedAsset.value = ''
  const repo = fromInput
    ? input.value.trim().replace(/^https:\/\/github\.com\//i, '').replace(/\/$/, '').replace(/\.git$/, '')
    : activeRepo.value
  const match = /^([a-zA-Z0-9][a-zA-Z0-9-]{0,38})\/([a-zA-Z0-9_.-]{1,100})$/.exec(repo)
  if (!match?.[1] || !match[2] || ['.', '..'].includes(match[2])) {
    error.value = '请输入 owner/repo 或 GitHub 仓库地址。'
    return
  }
  loading.value = true
  try {
    const result = await fetchReleases(match[1], match[2], targetPage)
    items.value = result.releases
    page.value = targetPage
    hasMore.value = result.has_more
    activeRepo.value = repo
  } catch (err) {
    error.value = errorMessage(err, '无法获取 Release。')
  } finally {
    loading.value = false
  }
}

async function copy(url: string) {
  const ok = await copyText(`${window.location.origin}${url}`)
  copiedAsset.value = ok ? url : ''
  copyStatus.value = ok ? '加速链接已复制' : '复制失败，可从该文件的下载按钮手动复制链接。'
}
</script>

<template>
  <div class="tool-page">
    <PageHero :icon="PackageOpen" title="Release 下载" subtitle="输入公开仓库，按版本和文件名找到所需附件，再下载或复制加速链接。" />
    <form class="surface-panel query-panel" @submit.prevent="load(1, true)">
      <div class="query-form">
        <label for="release-repo" class="field-label">GitHub 仓库</label>
        <div class="control-row">
          <Input id="release-repo" name="release-repo" v-model="input" class="min-w-0 sm:flex-1" placeholder="owner/repo"
            autocomplete="off" spellcheck="false" :disabled="loading" />
          <Button type="submit" :disabled="loading">
            <Loader2 v-if="loading" class="size-4 animate-spin" aria-hidden="true" />
            {{ loading ? '查询中…' : '查询发布版本' }}
          </Button>
        </div>
      </div>
      <p v-if="error" role="alert" class="feedback-error">{{ error }}</p>
      <div v-else-if="!activeRepo && !loading" class="empty-state">
        <FileArchive class="size-5" aria-hidden="true" />
        <div><h2>从公开仓库查找附件</h2><p>支持仓库地址，也可以输入 owner/repo。</p></div>
      </div>
    </form>
    <div v-if="activeRepo" class="result-stack">
      <p class="list-caption break-all" aria-live="polite">{{ activeRepo }} · 第 {{ page }} 页</p>
      <label for="asset-filter" class="block space-y-1.5">
        <span>按文件名筛选</span>
        <Input id="asset-filter" name="asset-filter" v-model="filter" autocomplete="off" spellcheck="false" placeholder="例如 linux、arm64 或 sha256" />
      </label>
      <p v-if="copyStatus" class="text-muted-foreground" role="status">{{ copyStatus }}</p>
      <p v-if="!items.length" class="text-muted-foreground">没有找到公开 Release。</p>
      <section v-for="item in visibleItems" :key="item.tag" class="surface-panel release-panel">
        <header class="release-header">
          <div><h2 class="break-all font-semibold">{{ item.name || item.tag }}</h2>
            <p class="break-all text-sm text-muted-foreground">{{ item.tag }} · {{ item.published_at.slice(0, 10) }}</p></div>
          <span v-if="item.prerelease" class="status-chip">预发布</span>
        </header>
        <p v-if="!item.assets.length" class="asset-row text-sm text-muted-foreground">没有匹配的文件。</p>
        <ul v-else class="divide-y divide-border">
          <li v-for="asset in item.assets" :key="asset.url" class="asset-row">
            <div class="min-w-0">
              <p class="break-all font-medium">{{ asset.name }}</p>
              <p class="text-xs text-muted-foreground">{{ formatSize(asset.size) }}</p>
              <code v-if="asset.digest" class="break-all text-xs text-muted-foreground" :title="asset.digest">{{ asset.digest }}</code>
            </div>
            <div class="flex shrink-0 flex-wrap gap-2">
              <Button size="sm" variant="outline" class="min-w-[6.75rem]" :aria-label="`复制 ${asset.name} 的加速链接`" @click="copy(asset.url)">
                <Copy class="size-4" aria-hidden="true" /> {{ copiedAsset === asset.url ? '已复制' : '复制链接' }}
              </Button>
              <a :href="asset.url" download class="action-link action-link--primary" :aria-label="`下载 ${asset.name}`">
                <ArrowDownToLine class="size-4" aria-hidden="true" /> 下载
              </a>
            </div>
          </li>
        </ul>
      </section>
      <div class="flex justify-between gap-2">
        <Button variant="outline" :disabled="loading || page <= 1" @click="load(page - 1)">上一页</Button>
        <Button variant="outline" :disabled="loading || !hasMore" @click="load(page + 1)">下一页</Button>
      </div>
    </div>
  </div>
</template>
