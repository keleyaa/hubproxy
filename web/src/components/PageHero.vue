<script setup lang="ts">
defineProps<{
  eyebrow: string
  title: string
  subtitle: string
  gradient?: boolean
  compact?: boolean
}>()
</script>

<template>
  <header class="page-hero" :class="{ 'page-hero--compact': compact }">
    <p class="eyebrow">{{ eyebrow }}</p>
    <h1 class="display-title" :class="{ 'gradient-text': gradient }">{{ title }}</h1>
    <p class="page-hero__subtitle mx-auto max-w-xl text-lg text-muted-foreground sm:text-xl">
      {{ subtitle }}
    </p>
    <slot />
  </header>
</template>
