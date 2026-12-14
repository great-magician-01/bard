import { defineStore } from 'pinia'

export type Theme = 'paper' | 'night' | 'sepia'
export interface ToastItem {
  id: number
  text: string
  type: 'info' | 'success' | 'error'
}

let toastSeq = 0

export const useUiStore = defineStore('ui', {
  state: () => ({
    toasts: [] as ToastItem[],
    theme: (typeof localStorage !== 'undefined' ? (localStorage.getItem('bard_theme') as Theme) : null) || 'paper',
    focusMode: false,
    typewriter: false,
    paletteOpen: false,
    searchOpen: false,
    autoSaveOn: true,
  }),
  actions: {
    applyTheme() {
      document.documentElement.dataset.theme = this.theme
    },
    toggleTheme() {
      const order: Theme[] = ['paper', 'night', 'sepia']
      const idx = order.indexOf(this.theme)
      this.setTheme(order[(idx + 1) % order.length])
    },
    setTheme(t: Theme) {
      this.theme = t
      try {
        localStorage.setItem('bard_theme', t)
      } catch {
        // ignore
      }
      this.applyTheme()
    },
    toast(text: string, type: ToastItem['type'] = 'info', ms = 3200) {
      const id = ++toastSeq
      this.toasts.push({ id, text, type })
      window.setTimeout(() => this.removeToast(id), ms)
    },
    removeToast(id: number) {
      this.toasts = this.toasts.filter((t) => t.id !== id)
    },
  },
})
