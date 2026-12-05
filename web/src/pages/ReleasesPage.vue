<script setup lang="ts">
import { computed, ref } from 'vue'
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
  copyStatus.value = await copyText(`${window.location.origin}${url}`) ? '已复制加速链接' : '复制失败，可右键复制下载链接。'
}
</script>

<template>
  <div class="mx-auto max-w-3xl">
    <PageHero eyebrow="GitHub Releases" title="Release 下载" subtitle="查看公开发布版本、文件大小和校验值，一键获取加速链接。" compact />
    <form class="surface-panel field-block" @submit.prevent="load(1, true)">
      <label for="release-repo" class="block space-y-1.5">
        <span>GitHub 仓库</span>
        <Input id="release-repo" v-model="input" placeholder="owner/repo" :disabled="loading" />
      </label>
      <Button type="submit" :disabled="loading">{{ loading ? '查询中…' : '查询发布版本' }}</Button>
      <p v-if="error" role="alert" class="text-destructive">{{ error }}</p>
    </form>
    <div v-if="activeRepo" class="mt-6 space-y-4">
      <p class="text-muted-foreground" aria-live="polite">{{ activeRepo }} · 第 {{ page }} 页</p>
      <label for="asset-filter" class="block space-y-1.5">
        <span>按文件名筛选</span>
        <Input id="asset-filter" v-model="filter" placeholder="例如 linux、arm64 或 sha256" />
      </label>
      <p v-if="copyStatus" class="text-muted-foreground" role="status">{{ copyStatus }}</p>
      <p v-if="!items.length" class="text-muted-foreground">没有找到公开 Release。</p>
      <section v-for="item in visibleItems" :key="item.tag" class="surface-panel field-block">
        <h2 class="break-all font-semibold">{{ item.name || item.tag }}</h2>
        <p class="text-sm text-muted-foreground">{{ item.tag }} · {{ item.published_at.slice(0, 10) }}{{ item.prerelease ? ' · 预发布' : '' }}</p>
        <p v-if="!item.assets.length" class="text-sm text-muted-foreground">没有匹配的文件。</p>
        <ul v-else class="divide-y divide-border">
          <li v-for="asset in item.assets" :key="asset.url" class="flex flex-wrap items-center justify-between gap-2 py-3">
            <div class="min-w-0">
              <a :href="asset.url" download class="break-all text-primary underline underline-offset-4">{{ asset.name }}</a>
              <p class="text-xs text-muted-foreground">{{ formatSize(asset.size) }}</p>
              <code v-if="asset.digest" class="break-all text-xs text-muted-foreground" :title="asset.digest">{{ asset.digest }}</code>
            </div>
            <Button size="sm" variant="outline" :aria-label="`复制 ${asset.name} 的加速链接`" @click="copy(asset.url)">复制链接</Button>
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
