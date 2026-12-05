<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { RouterLink, useRoute } from 'vue-router'
import { Activity, Container, Github, Menu, PackageOpen, Link2, Search, X } from 'lucide-vue-next'
import { fetchServiceInfo } from '@/api'
import Button from '@/components/ui/Button.vue'
import ThemeToggle from '@/components/ThemeToggle.vue'

const logoURL = '/hubproxy-logo.svg?v=4'
const STORAGE_KEY = 'theme'
const route = useRoute()
const isDark = ref(false)
const menuOpen = ref(false)
let systemTheme: MediaQueryList | undefined
let followsSystemTheme = true

const showStatus = ref(false)

const links = computed(() => [
  { to: '/', label: '链接加速', icon: Link2 },
  { to: '/images', label: '离线镜像', icon: Container },
  { to: '/search', label: '镜像搜索', icon: Search },
  { to: '/releases', label: 'Release 下载', icon: PackageOpen },
  ...(showStatus.value ? [{ to: '/status', label: '服务状态', icon: Activity }] : []),
])

const currentPath = computed(() => route.path)
const isHome = computed(() => currentPath.value === '/')
function applyTheme(dark: boolean) {
  isDark.value = dark
  document.documentElement.classList.toggle('dark', dark)
  const color = getComputedStyle(document.documentElement).getPropertyValue('--background').trim()
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', color)
}

function updateSystemTheme(event: MediaQueryListEvent) {
  if (followsSystemTheme) applyTheme(event.matches)
}

function toggleTheme() {
  followsSystemTheme = false
  applyTheme(!isDark.value)
  localStorage.setItem(STORAGE_KEY, isDark.value ? 'dark' : 'light')
}

function closeMenu() {
  menuOpen.value = false
}

function closeMenuFromKeyboard(event: KeyboardEvent) {
  if (!menuOpen.value) return
  event.preventDefault()
  closeMenu()
  document.getElementById('main-menu-toggle')?.focus()
}

onMounted(() => {
  void fetchServiceInfo().then((data) => { showStatus.value = data.status_enabled }).catch(() => {})
  const saved = localStorage.getItem(STORAGE_KEY)
  systemTheme = window.matchMedia('(prefers-color-scheme: dark)')
  followsSystemTheme = saved !== 'dark' && saved !== 'light'
  applyTheme(followsSystemTheme ? systemTheme.matches : saved === 'dark')
  systemTheme.addEventListener('change', updateSystemTheme)
})

onUnmounted(() => systemTheme?.removeEventListener('change', updateSystemTheme))
</script>

<template>
  <div class="site-shell" :class="{ 'home-shell': isHome }">
    <a href="#main-content" class="skip-link">跳到主要内容</a>
    <header class="site-header" @keydown.esc="closeMenuFromKeyboard">
      <div class="site-bar">
        <RouterLink to="/" class="site-brand" @click="closeMenu">
          <img :src="logoURL" alt="" width="34" height="34" />
          <span translate="no">HubProxy</span>
        </RouterLink>
        <nav aria-label="主导航" class="desktop-nav">
          <RouterLink v-for="link in links" :key="link.to" :to="link.to" class="nav-link" :class="{ 'nav-link--active': currentPath === link.to }">
            <component :is="link.icon" class="size-4" aria-hidden="true" />{{ link.label }}
          </RouterLink>
        </nav>
        <div class="nav-actions">
          <ThemeToggle :is-dark="isDark" @toggle="toggleTheme" />
          <Button id="main-menu-toggle" variant="ghost" size="icon" class="lg:hidden"
            :aria-label="menuOpen ? '关闭菜单' : '打开菜单'" aria-controls="mobile-navigation" :aria-expanded="menuOpen"
            @click="menuOpen = !menuOpen">
            <X v-if="menuOpen" class="size-5" aria-hidden="true" />
            <Menu v-else class="size-5" aria-hidden="true" />
          </Button>
        </div>
      </div>
      <div class="mobile-nav-reveal route-reveal" :inert="!menuOpen">
        <div class="route-reveal__clip">
          <nav id="mobile-navigation" aria-label="移动端主导航" class="mobile-nav">
            <RouterLink v-for="link in links" :key="link.to" :to="link.to" class="nav-link" :class="{ 'nav-link--active': currentPath === link.to }" @click="closeMenu">
              <component :is="link.icon" class="size-4" aria-hidden="true" />{{ link.label }}
            </RouterLink>
          </nav>
        </div>
      </div>
    </header>
    <main id="main-content" tabindex="-1" class="site-main">
      <slot />
    </main>
    <footer class="site-footer">
      <span>HubProxy<span class="footer-detail"> 开源下载工具</span></span>
      <a href="https://github.com/keleyaa/hubproxy" target="_blank" rel="noopener noreferrer"><Github class="size-4" aria-hidden="true" /> 源代码</a>
    </footer>
  </div>
</template>
