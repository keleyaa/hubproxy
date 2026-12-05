<script setup lang="ts">
import { ref, watch } from 'vue'
import { ArrowDownToLine, Layers, Loader2, Package, Terminal } from 'lucide-vue-next'
import { useRoute } from 'vue-router'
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

const route = useRoute()
const singleImage = ref('')
const singlePlatform = ref('linux/amd64')
const singleCompressed = ref(true)
const singleStatus = ref('')
const singleError = ref('')
const singleLoading = ref(false)
const previewLoading = ref(false)
const preview = ref<NonNullable<Awaited<ReturnType<typeof fetchImageInfo>>['data']>['preview']>()
watch([singleImage, singlePlatform], () => {
  preview.value = undefined
  singleStatus.value = ''
  singleError.value = ''
})
watch(() => [route.query.image, route.query.platform], ([image, platform]) => {
  if (typeof image !== 'string' || !image.trim()) return
  singleImage.value = image.trim()
  singlePlatform.value = typeof platform === 'string' ? platform : 'linux/amd64'
}, { immediate: true })

async function onPreview() {
  const image = singleImage.value.trim()
  const platform = singlePlatform.value.trim()
  if (!image) { singleError.value = '请输入镜像名称'; return }
  singleError.value = ''
  singleStatus.value = ''
  previewLoading.value = true
  try {
    const result = await fetchImageInfo(image, platform)
    if (singleImage.value.trim() === image && singlePlatform.value.trim() === platform) {
      preview.value = result.data?.preview
      if (!preview.value) singleError.value = '未能读取平台和大小，可以直接尝试下载。'
    }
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
  <div class="tool-page">
    <PageHero
      :icon="ArrowDownToLine"
      title="离线镜像"
      subtitle="选择镜像和目标平台，下载 tar 包后在目标设备上用 docker load 导入。"
    />

    <div class="image-grid">
      <form class="surface-panel image-panel field-block" @submit.prevent="onSingleSubmit">
        <header class="tool-panel-header">
          <span class="tile-mark"><Package class="size-5" aria-hidden="true" /></span>
          <div><h2>单镜像下载</h2><p>选择一个镜像，可先看平台和大小。</p></div>
        </header>

        <Transition name="fade" mode="out-in">
          <p v-if="singleError" key="error" class="feedback-error" role="alert">{{ singleError }}</p>
          <p v-else-if="singleStatus" key="status" class="feedback-status" role="status">
            <Loader2 v-if="singleLoading" class="size-4 animate-spin" />
            {{ singleStatus }}
          </p>
        </Transition>

        <fieldset :disabled="singleLoading || previewLoading" class="grid min-w-0 gap-4">
          <label for="single-image" class="block space-y-1.5">
            <span>镜像名称</span>
            <Input id="single-image" name="single-image" autocomplete="off" spellcheck="false" v-model="singleImage" placeholder="nginx 或 user/app:tag" />
          </label>
          <label for="single-platform" class="block space-y-1.5">
            <span>目标架构（可选）</span>
            <Input id="single-platform" name="single-platform" autocomplete="off" spellcheck="false" v-model="singlePlatform" placeholder="linux/amd64" />
          </label>
        </fieldset>
        <div class="flex items-center justify-between gap-4 border-t border-border pt-3">
          <label for="single-compressed">压缩层</label>
          <Switch id="single-compressed" v-model:checked="singleCompressed" :disabled="singleLoading" />
        </div>
        <div v-if="preview" class="inline-info space-y-1" role="status">
          <p>实际平台：{{ preview.platform || '未知' }} · 压缩层总大小：{{ formatSize(preview.compressed_layer_bytes) || '0 B' }}</p>
          <p class="break-all">镜像 Manifest：<code>{{ preview.manifest_digest }}</code></p>
          <p>大小不含打包开销，未压缩下载可能更大；Manifest 摘要不是 tar 校验值。</p>
        </div>
        <div class="panel-actions">
          <Button variant="outline" :disabled="previewLoading || singleLoading" @click="onPreview">
            <Loader2 v-if="previewLoading" class="size-4 animate-spin" aria-hidden="true" />
            {{ previewLoading ? '读取中…' : '预览平台和大小' }}
          </Button>
          <Button type="submit" :disabled="singleLoading || previewLoading">
            <Loader2 v-if="singleLoading" class="size-4 animate-spin" aria-hidden="true" />
            <ArrowDownToLine v-else class="size-4" aria-hidden="true" />
            {{ singleLoading ? '正在准备…' : '下载单镜像' }}
          </Button>
        </div>
      </form>

      <form class="surface-panel image-panel field-block" @submit.prevent="onBatchSubmit">
        <header class="tool-panel-header">
          <span class="tile-mark"><Layers class="size-5" aria-hidden="true" /></span>
          <div><h2>批量下载</h2><p>每行一个镜像，打包为同一个 tar 文件。</p></div>
        </header>

        <Transition name="fade" mode="out-in">
          <p v-if="batchError" key="error" class="feedback-error" role="alert">{{ batchError }}</p>
          <p v-else-if="batchStatus" key="status" class="feedback-status" role="status">
            <Loader2 v-if="batchLoading" class="size-4 animate-spin" />
            {{ batchStatus }}
          </p>
        </Transition>

        <fieldset :disabled="batchLoading" class="grid min-w-0 gap-4">
          <label for="batch-images" class="block space-y-1.5">
            <span>镜像列表</span>
            <Textarea
              id="batch-images"
              name="batch-images" autocomplete="off" spellcheck="false"
              v-model="batchText"
              placeholder="alpine&#10;redis:alpine&#10;user/app:1.0"
            />
          </label>
          <label for="batch-platform" class="block space-y-1.5">
            <span>目标架构（可选）</span>
            <Input id="batch-platform" name="batch-platform" autocomplete="off" spellcheck="false" v-model="batchPlatform" placeholder="linux/amd64" />
          </label>
        </fieldset>
        <div class="flex items-center justify-between gap-4 border-t border-border pt-3">
          <label for="batch-compressed">压缩层</label>
          <Switch id="batch-compressed" v-model:checked="batchCompressed" :disabled="batchLoading" />
        </div>
        <div class="panel-actions">
          <Button type="submit" :disabled="batchLoading">
            <Loader2 v-if="batchLoading" class="size-4 animate-spin" aria-hidden="true" />
            <ArrowDownToLine v-else class="size-4" aria-hidden="true" />
            {{ batchLoading ? '正在准备…' : '下载批量镜像' }}
          </Button>
        </div>
      </form>
    </div>
    <aside class="install-note">
      <Terminal class="size-5 shrink-0" aria-hidden="true" />
      <div><h2>在目标设备导入</h2><p>下载完成后，把 tar 文件传到目标设备，再运行：</p></div>
      <code translate="no">docker load -i image.tar</code>
    </aside>
  </div>
</template>
