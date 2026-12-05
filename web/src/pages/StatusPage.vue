<script setup lang="ts">
import { Activity, Loader2, RefreshCw } from 'lucide-vue-next'
import { onMounted, ref } from 'vue'
import { fetchServiceStatus } from '@/api'
import PageHero from '@/components/PageHero.vue'
import Button from '@/components/ui/Button.vue'

const data = ref<Awaited<ReturnType<typeof fetchServiceStatus>>>()
const loading = ref(false)
const error = ref('')
const sources = { github: 'GitHub', docker_hub: 'Docker Hub', ghcr: 'GHCR' }
const labels: Record<string, string> = { reachable: '已收到响应', error: '近期出现错误', limited: '近期出现限流', unknown: '暂无近期观测' }

async function load() {
  loading.value = true
  error.value = ''
  try {
    data.value = await fetchServiceStatus()
  } catch {
    data.value = undefined
    error.value = '无法读取状态，站点可能未开启公开状态页。'
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="tool-page status-page">
    <PageHero :icon="Activity" title="服务状态" subtitle="上游状态来自近 10 分钟的实际请求，不是实时探测。" />
    <section class="surface-panel release-panel" aria-labelledby="upstreams-title">
      <header class="release-header">
        <div>
          <h2 id="upstreams-title">上游服务</h2>
          <p v-if="data" class="text-sm text-muted-foreground">HubProxy {{ data.version }} · 已运行 {{ Math.floor(data.uptime_sec / 60) }} 分钟</p>
          <p v-else-if="loading" role="status" class="text-sm text-muted-foreground">正在读取服务状态…</p>
        </div>
        <Button variant="outline" size="sm" :disabled="loading" @click="load">
          <Loader2 v-if="loading" class="size-4 animate-spin" aria-hidden="true" />
          <RefreshCw v-else class="size-4" aria-hidden="true" />
          {{ loading ? '获取中…' : '刷新状态' }}
        </Button>
      </header>
      <p v-if="error" role="alert" class="feedback-error m-4">{{ error }}</p>
      <dl v-if="data" class="divide-y divide-border" aria-live="polite">
        <div v-for="(name, key) in sources" :key="key" class="asset-row">
          <dt class="font-medium">{{ name }}</dt>
          <dd class="status-chip" :data-state="data.upstreams[key] ?? 'unknown'"><span aria-hidden="true" />{{ labels[data.upstreams[key] ?? 'unknown'] ?? labels.unknown }}</dd>
        </div>
      </dl>
    </section>
  </div>
</template>
