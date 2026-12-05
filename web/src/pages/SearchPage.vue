<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { ChevronLeft, ChevronRight, Copy, Download, Loader2, Search, Star } from 'lucide-vue-next'
import {
  fetchTags,
  searchImages,
  type Repository,
  type TagInfo,
} from '@/api'
import { copyText, errorMessage, formatArchs, formatNumber, formatSize, formatTimeAgo } from '@/lib/utils'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import PageHero from '@/components/PageHero.vue'

interface RepoView {
  raw: Repository
  displayName: string
  namespace: string
  name: string
  fullRepoName: string
}

const route = useRoute()
const router = useRouter()

const query = ref('')
const resultPanel = ref<HTMLDivElement>()
const tagHeading = ref<HTMLHeadingElement>()
const searching = ref(false)
const searchError = ref('')
const results = ref<RepoView[]>([])
const resultCount = ref(0)
const resultsPage = ref(1)
const pageSize = 25

const selected = ref<RepoView | null>(null)
const tagsLoading = ref(false)
const tagsError = ref('')
const failedTagsPage = ref<number | null>(null)
const tags = ref<TagInfo[]>([])
const tagFilter = ref('')
const tagsPage = ref(1)
const tagsHasMore = ref(false)
const copyHint = ref('')
let searchRequest = 0
let tagRequest = 0

const host = computed(() => window.location.host)

const hasResults = computed(() => results.value.length > 0)
const totalPages = computed(() => Math.max(1, Math.ceil(resultCount.value / pageSize)))
const hasMoreResults = computed(() => resultsPage.value < totalPages.value)

const filteredTags = computed(() => {
  const q = tagFilter.value.trim().toLowerCase()
  if (!q) return tags.value
  const exact: TagInfo[] = []
  const starts: TagInfo[] = []
  const includes: TagInfo[] = []
  for (const tag of tags.value) {
    const name = tag.name.toLowerCase()
    if (name === q) exact.push(tag)
    else if (name.startsWith(q)) starts.push(tag)
    else if (name.includes(q)) includes.push(tag)
  }
  return [...exact, ...starts, ...includes]
})

const displayTags = computed(() =>
  filteredTags.value.map((tag) => ({
    tag,
    archs: formatArchs(tag.images),
    size: formatSize(tag.full_size),
  })),
)

function toRepoView(item: Repository): RepoView | null {
  const rawName = item.repo_name || ''
  const namespace =
    item.namespace ||
    (item.is_official ? 'library' : rawName.includes('/') ? rawName.split('/')[0] : '')
  const name = rawName.replace(/^library\//, '').includes('/')
    ? rawName.split('/').pop() || ''
    : rawName.replace(/^library\//, '')

  if (!namespace || !name) return null

  const displayName = item.is_official
    ? name
    : item.namespace
      ? `${item.namespace}/${name}`
      : rawName.includes('/')
        ? rawName
        : `${namespace}/${name}`

  return {
    raw: item,
    displayName,
    namespace,
    name,
    fullRepoName: item.is_official ? name : `${namespace}/${name}`,
  }
}

async function runSearch(q: string, page = 1) {
  const trimmed = q.trim()
  if (!trimmed) {
    searchError.value = '请输入搜索关键词'
    return
  }

  const request = ++searchRequest
  searching.value = true
  searchError.value = ''
  results.value = []
  backToResults()

  try {
    const data = await searchImages(trimmed, page, pageSize)
    if (request !== searchRequest) return
    const views = (data.results || [])
      .map(toRepoView)
      .filter((v): v is RepoView => v !== null)

    views.sort((a, b) => {
      if (!!a.raw.is_official !== !!b.raw.is_official) {
        return a.raw.is_official ? -1 : 1
      }
      return (b.raw.pull_count || 0) - (a.raw.pull_count || 0)
    })

    results.value = views
    resultCount.value = data.count ?? views.length
    resultsPage.value = page
    if (views.length === 0) searchError.value = '未找到相关镜像'
  } catch (e) {
    if (request === searchRequest) searchError.value = errorMessage(e, '搜索失败')
  } finally {
    if (request === searchRequest) searching.value = false
  }
}

async function onSearch() {
  const q = query.value.trim()
  if (!q || (q === route.query.q && route.query.page === undefined)) {
    await runSearch(q, 1)
    return
  }
  await router.replace({ path: '/search', query: { q } })
}

async function loadResultsPage(page: number) {
  if (page < 1 || page > totalPages.value || searching.value) return
  const q = route.query.q
  if (typeof q !== 'string' || !q) return
  await router.replace({ path: '/search', query: { q, page: page === 1 ? undefined : String(page) } })
  window.scrollTo(0, 0)
}

async function loadTagPage(repo: RepoView, page: number) {
  const opening = selected.value === null
  const request = ++tagRequest
  selected.value = repo
  copyHint.value = ''
  tagsLoading.value = true
  tagsError.value = ''
  failedTagsPage.value = null
  if (opening) void nextTick(() => {
    if (selected.value === repo) tagHeading.value?.focus()
  })

  try {
    const data = await fetchTags(repo.namespace, repo.name, page, 100)
    if (request !== tagRequest) return
    tags.value = data.tags || []
    tagsPage.value = page
    tagFilter.value = ''
    tagsHasMore.value = !!data.has_more
    if (tags.value.length === 0) tagsError.value = '该镜像暂无可用标签'
  } catch (e) {
    if (request !== tagRequest) return
    failedTagsPage.value = page
    tagsError.value = errorMessage(e, '加载标签失败')
  } finally {
    if (request === tagRequest) tagsLoading.value = false
  }
}

function backToResults() {
  tagRequest++
  tagsLoading.value = false
  copyHint.value = ''
  selected.value = null
  tags.value = []
  tagsError.value = ''
  failedTagsPage.value = null
  tagsPage.value = 1
  tagsHasMore.value = false
  tagFilter.value = ''
}

function returnToSelectedResult() {
  const repo = selected.value?.fullRepoName
  backToResults()
  void nextTick(() => {
    const buttons = resultPanel.value?.querySelectorAll<HTMLButtonElement>('button[data-repo]') ?? []
    const target = Array.from(buttons).find(button => button.dataset.repo === repo)
      ?? resultPanel.value?.querySelector<HTMLInputElement>('#image-search')
    target?.focus()
  })
}

function defaultDownloadPlatform(available: string[]) {
  return available.includes('linux/amd64') ? 'linux/amd64' : available[0] ?? ''
}

async function copyPull(tagName?: string) {
  const repo = selected.value
  if (!repo) return
  const image = tagName
    ? `${host.value}/${repo.fullRepoName}:${tagName}`
    : `${host.value}/${repo.fullRepoName}`
  const refName = `docker pull ${image}`
  const ok = await copyText(refName)
  if (selected.value !== repo) return
  copyHint.value = ok ? `已复制：${refName}` : `复制失败，请手动复制：${refName}`
}

watch(
  () => [route.query.q, route.query.page] as const,
  ([q, rawPage], previous) => {
    const next = typeof q === 'string' ? q : ''
    if (!previous || q !== previous[0]) query.value = next
    if (next) {
      const page = typeof rawPage === 'string' ? Number(rawPage) : 1
      void runSearch(next, Number.isSafeInteger(page) && page > 0 ? page : 1)
    } else {
      searchRequest++
      searching.value = false
      searchError.value = ''
      results.value = []
      resultCount.value = 0
      backToResults()
    }
  },
  { immediate: true },
)
</script>

<template>
  <div class="tool-page">
    <PageHero
      :icon="Search"
      title="镜像搜索"
      subtitle="输入镜像名，挑选标签和架构，再复制拉取命令或下载离线包。"
    />

    <div v-if="!selected" key="search" ref="resultPanel" class="surface-panel query-panel">
      <form class="query-form" @submit.prevent="onSearch">
        <label for="image-search" class="field-label">镜像名称或关键词</label>
        <div class="control-row">
          <Input
            v-model="query"
            id="image-search"
            name="image-search"
            class="min-w-0 sm:flex-1"
            autocomplete="off" spellcheck="false"
            placeholder="例如 nginx、redis、library/ubuntu"
            :aria-invalid="!!searchError"
          />
          <Button type="submit" :disabled="searching">
            <Loader2 v-if="searching" class="size-4 animate-spin" />
            <Search v-else class="size-4" />
            {{ searching ? '搜索中…' : '搜索镜像' }}
          </Button>
        </div>
      </form>

      <p
        v-if="searchError"
        class="text-sm text-destructive"
        role="alert"
      >
        {{ searchError }}
      </p>

      <div v-if="searching" class="space-y-3" role="status">
        <p class="sr-only">正在搜索镜像</p>
        <div v-for="i in 3" :key="i" class="h-16 animate-pulse rounded-xl bg-muted" />
      </div>

      <div v-else-if="hasResults" class="space-y-2">
        <p class="list-caption" aria-live="polite">
          共 {{ resultCount }} 条结果
          <template v-if="totalPages > 1"> · 第 {{ resultsPage }} / {{ totalPages }} 页</template>
        </p>
        <div class="divide-y divide-border border-y border-border">
          <button
            v-for="item in results"
            :key="`${item.namespace}/${item.name}`"
            type="button"
            class="search-result-row"
            :data-repo="item.fullRepoName"
            @click="loadTagPage(item, 1)"
          >
            <div class="search-result-row__header">
              <div class="search-result-row__title">
                <span class="search-result-row__name">{{ item.displayName }}</span>
                <span
                  v-if="item.raw.is_official"
                  class="rounded-full bg-primary/12 px-2 py-0.5 text-[11px] text-primary"
                >官方</span>
              </div>
              <ChevronRight class="search-result-row__chevron" aria-hidden="true" />
            </div>
            <p class="search-result-row__description line-clamp-2">
              {{ item.raw.short_description || '暂无描述' }}
            </p>
            <div class="search-result-row__meta">
              <span v-if="item.raw.star_count"><Star class="size-3.5" /> {{ formatNumber(item.raw.star_count) }} 收藏</span>
              <span v-if="item.raw.pull_count"><Download class="size-3.5" /> {{ formatNumber(item.raw.pull_count) }} 拉取</span>
            </div>
          </button>
        </div>
        <div v-if="totalPages > 1" class="flex items-center justify-center gap-1.5 pt-2">
          <Button
            variant="outline"
            size="sm"
            aria-label="搜索结果上一页"
            :disabled="searching || resultsPage <= 1"
            @click="loadResultsPage(resultsPage - 1)"
          >
            <ChevronLeft class="size-4" />
          </Button>
          <span class="min-w-14 text-center text-muted-foreground">第 {{ resultsPage }} 页</span>
          <Button
            variant="outline"
            size="sm"
            aria-label="搜索结果下一页"
            :disabled="searching || !hasMoreResults"
            @click="loadResultsPage(resultsPage + 1)"
          >
            <ChevronRight class="size-4" />
          </Button>
        </div>
      </div>
      <div v-else-if="!searchError" class="empty-state">
        <Search class="size-5" aria-hidden="true" />
        <div><h2>输入关键词开始搜索</h2><p>支持镜像名称，也可以输入 namespace/repo。</p></div>
      </div>
    </div>

    <div v-else key="tags" class="surface-panel query-panel">
      <button
        type="button"
        class="action-link"
        @click="returnToSelectedResult"
      >
        ← 返回搜索结果
      </button>

      <div class="space-y-2">
        <div class="flex flex-wrap items-center gap-2">
          <h2 ref="tagHeading" tabindex="-1" class="min-w-0 break-all text-2xl font-semibold sm:text-3xl">{{ selected.fullRepoName }}</h2>
          <span
            v-if="selected.raw.is_official"
            class="rounded-full bg-primary/12 px-2 py-0.5 text-[11px] text-primary"
          >官方</span>
        </div>
        <p class="text-base text-muted-foreground">
          {{ selected.raw.short_description || '暂无描述' }}
        </p>
        <Transition name="fade">
          <p v-if="copyHint" class="break-all text-sm text-muted-foreground" role="status">{{ copyHint }}</p>
        </Transition>
      </div>

      <div class="flex flex-col gap-3 sm:flex-row sm:items-center">
        <label for="tag-filter" class="sr-only">筛选当前页标签</label>
        <Input
          v-model="tagFilter"
          id="tag-filter"
          name="tag-filter"
          class="sm:flex-1"
          placeholder="筛选当前页标签…" autocomplete="off" spellcheck="false"
        />
        <div class="flex flex-wrap items-center gap-1.5">
          <Button
            variant="outline"
            size="sm"
            aria-label="镜像标签上一页"
            :disabled="tagsLoading || tagsPage <= 1"
            @click="loadTagPage(selected, tagsPage - 1)"
          >
            <ChevronLeft class="size-4" />
          </Button>
          <span class="min-w-14 text-center text-muted-foreground">第 {{ tagsPage }} 页</span>
          <Button
            variant="outline"
            size="sm"
            aria-label="镜像标签下一页"
            :disabled="tagsLoading || !tagsHasMore"
            @click="loadTagPage(selected, tagsPage + 1)"
          >
            <ChevronRight class="size-4" />
          </Button>
          <Button variant="outline" size="sm" @click="copyPull()">
            <Copy class="size-4" />
            复制默认拉取命令
          </Button>
        </div>
      </div>

      <div v-if="tagsError" class="flex flex-wrap items-center justify-center gap-2">
        <p role="status" class="text-destructive">{{ tagsError }}</p>
        <Button v-if="failedTagsPage !== null" variant="outline" size="sm" @click="loadTagPage(selected, failedTagsPage)">
          重试第 {{ failedTagsPage }} 页
        </Button>
      </div>
      <div v-if="tagsLoading" class="space-y-3" role="status">
        <p class="sr-only">正在读取镜像标签</p>
        <div v-for="i in 5" :key="i" class="h-14 animate-pulse rounded-xl bg-muted" />
      </div>
      <p v-else-if="displayTags.length === 0" class="text-center text-muted-foreground" v-show="!tagsError">
        没有匹配的标签
      </p>
      <div v-else class="divide-y divide-border border-y border-border">
        <div
          v-for="{ tag, archs, size } in displayTags"
          :key="tag.name"
          class="flex flex-col items-start justify-between gap-3 rounded-lg px-2 py-4 transition-colors duration-150 hover:bg-accent/40 sm:flex-row sm:items-start"
        >
          <div class="min-w-0 w-full space-y-1.5">
            <p class="break-all text-base font-medium">{{ tag.name }}</p>
            <p class="text-xs text-muted-foreground">
              <template v-if="size">{{ size }} · </template>
              {{ formatTimeAgo(tag.last_updated) }}
            </p>
            <div v-if="archs.length" class="flex flex-wrap gap-1.5">
              <span
                v-for="arch in archs"
                :key="arch"
                class="rounded-full bg-primary/10 px-2 py-0.5 font-mono text-[11px] text-primary"
              >{{ arch }}</span>
            </div>
          </div>
          <div class="flex shrink-0 flex-wrap gap-2">
            <Button variant="outline" size="sm" @click="copyPull(tag.name)">
              <Copy class="size-4" aria-hidden="true" /> 复制命令
            </Button>
            <RouterLink
              :to="{ path: '/images', query: { image: `${selected.fullRepoName}:${tag.name}`, platform: defaultDownloadPlatform(archs) } }"
              class="action-link action-link--primary"
              :aria-label="`离线下载 ${selected.fullRepoName}:${tag.name}`"
            >
              <Download class="size-4" aria-hidden="true" /> 离线下载
            </RouterLink>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
