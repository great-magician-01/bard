import { createRouter, createWebHistory } from 'vue-router'
import { useAuthStore } from '../stores/auth'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/login', name: 'auth', component: () => import('../views/AuthView.vue'), meta: { public: true } },
    { path: '/', redirect: '/projects' },
    { path: '/projects', name: 'projects', component: () => import('../views/ProjectsView.vue') },
    { path: '/projects/:id', name: 'workspace', component: () => import('../views/WorkspaceView.vue') },
    { path: '/projects/:id/plot', name: 'plot', component: () => import('../views/PlotView.vue') },
    { path: '/projects/:id/entities', name: 'entities', component: () => import('../views/EntitiesView.vue') },
    { path: '/projects/:id/foreshadowing', name: 'foreshadow', component: () => import('../views/ForeshadowView.vue') },
    { path: '/projects/:id/numeric', name: 'numeric', component: () => import('../views/NumericView.vue') },
    { path: '/projects/:id/assets', name: 'assets', component: () => import('../views/AssetsView.vue') },
    { path: '/projects/:id/settings', name: 'settings', component: () => import('../views/SettingsView.vue') },
    { path: '/admin', name: 'admin', component: () => import('../views/AdminView.vue'), meta: { admin: true } },
    { path: '/account', name: 'account', component: () => import('../views/AccountView.vue') },
    { path: '/:pathMatch(.*)*', redirect: '/projects' },
  ],
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()
  if (!auth.loaded) await auth.fetchMe()
  if (to.meta.public) {
    if (auth.user && to.name === 'auth') return auth.user.must_change_password ? '/account' : '/projects'
    return true
  }
  if (!auth.user) return { name: 'auth', query: { redirect: to.fullPath } }
  if (auth.user.must_change_password && to.name !== 'account') return { name: 'account' }
  if (to.meta.admin && auth.user.role !== 'admin') return '/projects'
  return true
})

export default router
