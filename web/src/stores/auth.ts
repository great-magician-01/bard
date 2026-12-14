import { defineStore } from 'pinia'
import { api } from '../api/client'
import type { User } from '../api/types'

export const useAuthStore = defineStore('auth', {
  state: () => ({
    user: null as User | null,
    loaded: false,
  }),
  getters: {
    isAdmin: (s) => !!s.user && s.user.role === 'admin',
  },
  actions: {
    setUser(u: User | null) {
      this.user = u
      this.loaded = true
    },
    async fetchMe(): Promise<User | null> {
      try {
        const res = await api.get<{ user: User | null }>('/auth/me')
        this.user = res.user
      } catch {
        this.user = null
      }
      this.loaded = true
      return this.user
    },
    async login(username: string, password: string): Promise<User> {
      const res = await api.post<{ user: User }>('/auth/login', { username, password })
      this.user = res.user
      this.loaded = true
      return res.user
    },
    async register(username: string, displayName: string, password: string): Promise<User> {
      const res = await api.post<{ user: User }>('/auth/register', {
        username,
        display_name: displayName,
        password,
      })
      return res.user
    },
    async logout() {
      try {
        await api.post('/auth/logout')
      } catch {
        // ignore
      }
      this.user = null
    },
    async changePassword(currentPassword: string, newPassword: string) {
      await api.post('/auth/password', { current_password: currentPassword, new_password: newPassword })
      if (this.user) this.user.must_change_password = false
    },
  },
})
