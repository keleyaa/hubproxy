<script setup lang="ts">
import type { Component } from 'vue'

defineProps<{ title: string; subtitle: string; icon: Component }>()
</script>

<template>
  <header class="page-hero">
    <div class="page-hero__heading">
      <span class="page-mark"><component :is="icon" class="size-5 sm:size-6" aria-hidden="true" /></span>
      <div>
        <h1>{{ title }}</h1>
        <p>{{ subtitle }}</p>
      </div>
    </div>
    <svg class="page-hero__route" viewBox="0 0 128 112" preserveAspectRatio="xMaxYMid slice" aria-hidden="true" fill="none">
      <path d="M70 121V98a23 23 0 0 1 23-23h45" stroke="var(--route-yellow)" stroke-width="12" />
      <path d="M30 121V80a28 28 0 0 1 28-28h28a23 23 0 0 0 23-23V-10" stroke="var(--route-blue)" stroke-width="22" />
      <path d="M30 121V80a28 28 0 0 1 28-28h28a23 23 0 0 0 23-23V-10" stroke="white" stroke-width="1.5" stroke-opacity=".88" stroke-dasharray="6 5" />
    </svg>
  </header>
</template>
