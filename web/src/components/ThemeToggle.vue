<script setup lang="ts">
import type { HTMLAttributes } from 'vue'
import { Moon, Sun } from 'lucide-vue-next'
import Button from '@/components/ui/Button.vue'
import { cn } from '@/lib/utils'

defineProps<{
  isDark: boolean
  buttonClass?: HTMLAttributes['class']
}>()

const emit = defineEmits<{ toggle: [] }>()
</script>

<template>
  <Button
    variant="ghost"
    size="icon"
    :aria-label="isDark ? '切换到浅色主题' : '切换到深色主题'"
    :class="cn(buttonClass)"
    @click="emit('toggle')"
  >
    <Sun v-if="isDark" class="size-5" aria-hidden="true" />
    <Moon v-else class="size-5" aria-hidden="true" />
  </Button>
</template>
