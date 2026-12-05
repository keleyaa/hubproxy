<script setup lang="ts">
import { ref, watch } from 'vue'
import { Loader2 } from 'lucide-vue-next'
import {
  fetchImageInfo,
  prepareBatchDownload,
  prepareSingleDownload,
  triggerDownload,
} from '@/api'
import { errorMessage, formatSize } from '@/lib/utils'
import Button from '@/components/ui/Button.vue'
import Input from '@/components/ui/Input.vue'
import PageHero from '@/components/PageHero.vue'
import Switch from '@/components/ui/Switch.vue'
import Textarea from '@/components/ui/Textarea.vue'

const singleImage = ref('')
const singlePlatform = ref('linux/amd64')
const singleCompressed = ref(true)
const singleStatus = ref('')
const singleError = ref('')
const singleLoading = ref(false)
const previewLoading = ref(false)
const preview = ref<NonNullable<Awaited<ReturnType<typeof fetchImageInfo>>['data']>['preview']>()
watch([singleImage, singlePlatform], () => { preview.value = undefined })

async function onPreview() {
  const image = singleImage.value.trim()
  const platform = singlePlatform.value.trim()
  if (!image) { singleError.value = '请输入镜像名称'; return }
  singleError.value = ''
  singleStatus.value = ''
  previewLoading.value = true
  try {
    const result = await fetchImageInfo(image, platform)
    if (singleImage.value.trim() === image && singlePlatform.value.trim() === platform) preview.value = result.data?.preview
  } catch (err) {
    singleError.value = errorMessage(err, '无法获取镜像预览')
  } finally {
    previewLoading.value = false
  }
}

const batchText = ref('')
const batchPlatform = ref('linux/amd64')
const batchCompressed = ref(true)
const batchStatus = ref('')
const batchError = ref('')
const batchLoading = ref(false)

async function preflight(images: string[]) {
  for (const image of [...new Set(images)]) {
    await fetchImageInfo(image)
  }
}

async function onSingleSubmit() {
  singleError.value = ''
  singleStatus.value = ''
  const image = singleImage.value.trim()
  if (!image) {
    singleError.value = '请输入镜像名称'
    return
  }

  singleLoading.value = true
  singleStatus.value = '正在准备下载...'
  try {
    await preflight([image])
    const data = await prepareSingleDownload({
      image,
      platform: singlePlatform.value,
      compressed: singleCompressed.value,
    })
    if (!data.download_url) throw new Error('下载地址生成失败')
    triggerDownload(data.download_url)
    const platformText = singlePlatform.value.trim()
      ? ` (${singlePlatform.value.trim()})`
      : ''
    singleStatus.value = `已交给浏览器下载 ${image}${platformText}，请在下载列表中查看进度和结果`
  } catch (e) {
    singleStatus.value = ''
    singleError.value = errorMessage(e, '下载失败')
  } finally {
    singleLoading.value = false
  }
}

async function onBatchSubmit() {
  batchError.value = ''
  batchStatus.value = ''
  const images = batchText.value
    .split('\n')
    .map((line) => line.trim())
    .filter((line) => line && !line.startsWith('#'))

  if (images.length === 0) {
    batchError.value = '请输入镜像列表'
    return
  }

  batchLoading.value = true
  batchStatus.value = '正在准备批量下载...'
  try {
    await preflight(images)
    const data = await prepareBatchDownload({
      images,
      platform: batchPlatform.value,
      useCompressedLayers: batchCompressed.value,
    })
    if (!data.download_url) throw new Error('下载地址生成失败')
    triggerDownload(data.download_url)
    batchStatus.value = `已交给浏览器下载 ${images.length} 个镜像，请在下载列表中查看进度和结果`
  } catch (e) {
    batchStatus.value = ''
    batchError.value = errorMessage(e, '下载失败')
  } finally {
    batchLoading.value = false
  }
}
</script>

<template>
  <div class="mx-auto max-w-3xl">
    <PageHero
      eyebrow="Offline Image"
      title="离线镜像"
      subtitle="流式下载，兼容 docker load，支持多架构。"
      compact
    />

    <section class="surface-panel field-block">
      <h2 class="section-kicker text-center">
        单镜像
      </h2>

      <Transition name="fade" mode="out-in">
        <p v-if="singleError" key="error" class="text-center text-destructive">{{ singleError }}</p>
        <p v-else-if="singleStatus" key="status" class="flex items-center justify-center gap-2 text-muted-foreground" aria-live="polite">
          <Loader2 v-if="singleLoading" class="size-4 animate-spin" />
          {{ singleStatus }}
        </p>
      </Transition>

      <div class="grid gap-4 sm:grid-cols-2">
        <label for="single-image" class="block space-y-1.5">
          <span>镜像名称</span>
          <Input id="single-image" name="single-image" v-model="singleImage" placeholder="nginx 或 user/app:tag" />
        </label>
        <label for="single-platform" class="block space-y-1.5">
          <span>目标架构（可选）</span>
          <Input id="single-platform" name="single-platform" v-model="singlePlatform" placeholder="linux/amd64" />
        </label>
      </div>
      <div class="flex items-center justify-between py-1">
        <label for="single-compressed">压缩层</label>
        <Switch id="single-compressed" v-model:checked="singleCompressed" />
      </div>
      <div v-if="preview" class="space-y-1 text-sm text-muted-foreground" role="status">
        <p>实际平台：{{ preview.platform || '未知' }} · 压缩层总大小：{{ formatSize(preview.compressed_layer_bytes) || '0 B' }}</p>
        <p class="break-all">镜像 Manifest：<code>{{ preview.manifest_digest }}</code></p>
        <p>大小不含打包开销，未压缩下载可能更大；Manifest 摘要不是 tar 校验值。</p>
      </div>
      <Button class="w-full" variant="outline" :disabled="previewLoading || singleLoading" @click="onPreview">
        {{ previewLoading ? '读取中…' : '预览平台和大小' }}
      </Button>
      <Button class="w-full" :disabled="singleLoading || previewLoading" @click="onSingleSubmit">
        <Loader2 v-if="singleLoading" class="size-4 animate-spin" />
        {{ singleLoading ? '准备中...' : '立即下载' }}
      </Button>
    </section>

    <section class="surface-panel field-block mt-6">
      <h2 class="section-kicker text-center">
        批量下载
      </h2>

      <Transition name="fade" mode="out-in">
        <p v-if="batchError" key="error" class="text-center text-destructive">{{ batchError }}</p>
        <p v-else-if="batchStatus" key="status" class="flex items-center justify-center gap-2 text-muted-foreground" aria-live="polite">
          <Loader2 v-if="batchLoading" class="size-4 animate-spin" />
          {{ batchStatus }}
        </p>
      </Transition>

      <div class="grid gap-4 sm:grid-cols-2">
        <label for="batch-images" class="block space-y-1.5 sm:col-span-2">
          <span>镜像列表</span>
          <Textarea
            id="batch-images"
            name="batch-images"
            v-model="batchText"
            placeholder="alpine&#10;redis:alpine&#10;user/app:1.0"
          />
        </label>
        <label for="batch-platform" class="block space-y-1.5 sm:col-span-2">
          <span>目标架构（可选）</span>
          <Input id="batch-platform" name="batch-platform" v-model="batchPlatform" placeholder="linux/amd64" />
        </label>
      </div>
      <div class="flex items-center justify-between py-1">
        <label for="batch-compressed">压缩层</label>
        <Switch id="batch-compressed" v-model:checked="batchCompressed" />
      </div>
      <Button class="w-full" :disabled="batchLoading" @click="onBatchSubmit">
        <Loader2 v-if="batchLoading" class="size-4 animate-spin" />
        {{ batchLoading ? '准备中...' : '批量下载' }}
      </Button>
    </section>
  </div>
</template>
