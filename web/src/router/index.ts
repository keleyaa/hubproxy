import { createRouter, createWebHistory } from 'vue-router'
import HomePage from '@/pages/HomePage.vue'
import ImagesPage from '@/pages/ImagesPage.vue'
import SearchPage from '@/pages/SearchPage.vue'

const siteTitle = document.title
const description = document.querySelector<HTMLMetaElement>('meta[name="description"]')
const siteDescription = description?.content ?? ''

const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: '/',
      component: HomePage,
    },
    {
      path: '/images',
      component: ImagesPage,
      meta: { title: '离线镜像下载', description: '按目标架构下载 Docker 镜像，将单个或多个镜像打包为 tar，在离线设备上用 docker load 导入。' },
    },
    {
      path: '/search',
      component: SearchPage,
      meta: { title: '镜像搜索', description: '按关键词搜索 Docker Hub 镜像，查看标签和架构，复制拉取命令或下载离线包。' },
    },
    {
      path: '/releases',
      component: () => import('@/pages/ReleasesPage.vue'),
      meta: { title: 'GitHub Release 下载', description: '按公开 GitHub 仓库查询 Release 版本，筛选并下载附件，或复制附件加速链接。' },
    },
    {
      path: '/status',
      component: () => import('@/pages/StatusPage.vue'),
      meta: { title: '服务状态', description: '查看 HubProxy 的服务状态和近期上游请求观测。' },
    },
  ],
  scrollBehavior(to, from, savedPosition) {
    if (savedPosition) return savedPosition
    if (to.path !== from.path) return { top: 0, left: 0 }
    return false
  },
})

router.afterEach((to, _from, failure) => {
  if (failure) return
  const title = to.meta.title
  document.title = typeof title === 'string' ? `${title} · HubProxy` : siteTitle
  if (description) {
    const pageDescription = to.meta.description
    description.content = typeof pageDescription === 'string' ? pageDescription : siteDescription
  }
})

export default router
