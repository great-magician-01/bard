export function formatClock(input: string | number | Date | null | undefined): string {
  if (!input) return ''
  const d = input instanceof Date ? input : new Date(input)
  if (Number.isNaN(d.getTime())) return ''
  const h = String(d.getHours()).padStart(2, '0')
  const m = String(d.getMinutes()).padStart(2, '0')
  return h + ':' + m
}

export function formatDateTime(input: string | null | undefined): string {
  if (!input) return ''
  const d = new Date(input)
  if (Number.isNaN(d.getTime())) return ''
  const p = (n: number) => String(n).padStart(2, '0')
  return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes())
}

export function formatRelative(input: string | null | undefined): string {
  if (!input) return ''
  const d = new Date(input)
  if (Number.isNaN(d.getTime())) return ''
  const now = new Date()
  const startToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
  const day = 24 * 3600 * 1000
  const t = d.getTime()
  if (t >= startToday) return '今天 ' + formatClock(d)
  if (t >= startToday - day) return '昨天 ' + formatClock(d)
  const days = Math.floor((startToday - t) / day)
  if (days < 7) return days + ' 天前'
  if (days < 14) return '上周'
  return formatDateTime(input).slice(0, 10)
}

export function formatNumber(n: number | null | undefined): string {
  if (n === null || n === undefined || Number.isNaN(n)) return '0'
  return Math.round(n).toLocaleString('en-US')
}

export function shortText(n: number): string {
  if (n >= 10000) return (n / 10000).toFixed(1).replace(/\.0$/, '') + ' 万'
  return formatNumber(n)
}

export const categoryLabels: Record<string, string> = {
  continuity: '前后矛盾',
  ooc: '角色 OOC',
  foreshadow: '伏笔',
  setting: '设定冲突',
  numeric: '数值与剧情',
  branch: '剧情分支',
  speaker: '台词说话人',
  variable: '变量',
  prose: '文笔节奏',
}

export function categoryLabel(cat: string): string {
  return categoryLabels[cat] || cat
}

export function severityLabel(s: string): string {
  if (s === 'error') return '严重'
  if (s === 'warn') return '警告'
  return '提示'
}

export function findingStatusLabel(s: string): string {
  const map: Record<string, string> = {
    open: '待处理', accepted: '已接受', dismissed: '已忽略', resolved: '已解决', stale: '已过期',
  }
  return map[s] || s
}

export function analysisLabel(s: string): string {
  const map: Record<string, string> = { idle: '', queued: '分析中', running: '分析中', failed: '分析失败' }
  return map[s] || ''
}

export function assetStatusLabel(s: string): string {
  const map: Record<string, string> = { draft: '草稿', ready: '就绪', generated: '已生成', archived: '归档' }
  return map[s] || s
}

export function foreshadowStatusLabel(s: string): string {
  const map: Record<string, string> = { candidate: '候选', open: '未回收', resolved: '已回收', dropped: '已放弃' }
  return map[s] || s
}

export function jobStatusLabel(s: string): string {
  const map: Record<string, string> = { queued: '排队中', running: '运行中', succeeded: '已完成', failed: '失败', canceled: '已取消' }
  return map[s] || s
}

export function userStatusLabel(s: string): string {
  const map: Record<string, string> = { pending: '待审核', active: '正常', disabled: '已禁用' }
  return map[s] || s
}

export function auditActionLabel(a: string): string {
  const map: Record<string, string> = {
    'user.approve': '通过注册', 'user.disable': '禁用账号', 'user.enable': '启用账号',
    'user.reset_password': '重置密码', 'model_profile.create': '新建模型档案',
    'model_profile.update': '修改模型档案', 'model_profile.delete': '删除模型档案',
    'ai_bindings.update': '更新用途绑定',
  }
  return map[a] || a
}
