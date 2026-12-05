<script setup lang="ts">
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
  <div class="mx-auto max-w-3xl">
    <PageHero eyebrow="Service Status" title="服务状态" subtitle="上游状态来自近 10 分钟的实际请求，不是实时探测。" compact />
    <section class="surface-panel field-block" aria-live="polite">
      <p v-if="error" role="alert" class="text-destructive">{{ error }}</p>
      <template v-if="data">
        <p>HubProxy {{ data.version }} · 已运行 {{ Math.floor(data.uptime_sec / 60) }} 分钟</p>
        <dl class="divide-y divide-border">
          <div v-for="(name, key) in sources" :key="key" class="flex justify-between gap-2 py-3">
            <dt>{{ name }}</dt>
            <dd class="text-muted-foreground">{{ labels[data.upstreams[key] ?? 'unknown'] }}</dd>
          </div>
        </dl>
      </template>
      <Button variant="outline" :disabled="loading" @click="load">{{ loading ? '获取中…' : '刷新状态' }}</Button>
    </section>
  </div>
</template>
