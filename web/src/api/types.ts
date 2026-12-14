export interface User {
  id: string
  username: string
  display_name: string
  role: 'admin' | 'user'
  status: 'pending' | 'active' | 'disabled'
  must_change_password: boolean
  approved_at?: string | null
  last_login_at?: string | null
  created_at: string
  updated_at: string
}

export interface ProjectSettings {
  daily_goal: number
  art_style_anchor: string
  ai_monthly_token_limit: number
  count_punctuation: boolean
  review_prose: boolean
}

export interface ProjectStats {
  units: number
  word_count: number
  open_findings: number
  today_words: number
  daily_goal: number
  endings: number
  rule_findings: number
}

export interface Project {
  id: string
  name: string
  kind: 'novel' | 'game'
  settings: ProjectSettings
  stats: ProjectStats
  created_at: string
  updated_at: string
}

export interface DocNode {
  type: string
  attrs?: Record<string, any>
  content?: DocNode[]
  text?: string
  marks?: any[]
  version?: number
}

export interface Doc {
  id: string
  project_id: string
  parent_id: string | null
  kind: string
  title: string
  sort_key: string
  path: string
  word_count: number
  meta: Record<string, any>
  current_rev: number
  analyzed_rev: number
  analysis_state: string
  updated_at: string
  created_at: string
  content?: DocNode
}

export interface TreeNode extends Doc {
  open_findings: number
  deleted_at?: string | null
  children: TreeNode[]
}

export interface Entity {
  id: string
  project_id: string
  kind: string
  name: string
  aliases: string[]
  summary: string
  attributes: Record<string, any>
  source: string
  status: string
  verified: boolean
  confidence?: number | null
  merged_into_id?: string | null
  origin_document_id?: string | null
  mention_docs: number
  created_at: string
  updated_at: string
}

export interface EntityFact {
  id: string
  entity_id: string
  document_id: string
  document_title: string
  rev: number
  block_id: string
  block_ord: number
  fact_type: string
  content: string
  quote: string
  target_entity_id?: string | null
  confidence?: number | null
  verified: boolean
  created_at: string
}

export interface EntityRelation {
  id: string
  from_entity_id: string
  from_name: string
  to_entity_id: string
  to_name: string
  kind: string
  description: string
  source: string
  verified: boolean
  document_id?: string | null
  block_id: string
  quote: string
  created_at: string
}

export interface EntityDetail extends Entity {
  facts: EntityFact[]
  relations: EntityRelation[]
  mentions: { document_id: string; title: string; count: number }[]
}

export interface Finding {
  id: string
  project_id: string
  document_id: string
  base_rev: number
  source: 'rule' | 'ai'
  category: string
  severity: 'info' | 'warn' | 'error'
  block_id: string
  quote: string
  title: string
  message: string
  evidence: { type: string; id?: string; note: string }[]
  suggestion: string
  fingerprint: string
  status: 'open' | 'accepted' | 'dismissed' | 'resolved' | 'stale'
  status_note: string
  created_at: string
  updated_at: string
}

export interface Foreshadowing {
  id: string
  project_id: string
  title: string
  description: string
  status: 'candidate' | 'open' | 'resolved' | 'dropped'
  source: 'user' | 'ai'
  verified: boolean
  setup_document_id?: string | null
  setup_title: string
  setup_block_id: string
  setup_quote: string
  expected_payoff: string
  payoff_document_id?: string | null
  payoff_title: string
  payoff_block_id: string
  payoff_quote: string
  payoff_detected: boolean
  resolved_at?: string | null
  created_at: string
  updated_at: string
}

export interface Suggestion {
  id: string
  project_id: string
  document_id: string
  base_rev: number
  kind: string
  selection: Record<string, any>
  original: string
  generated: string
  status: string
  created_at: string
}

export interface AssetPrompt {
  id: string
  project_id: string
  entity_id?: string | null
  entity_name: string
  asset_type: string
  title: string
  prompt_zh: string
  prompt_en: string
  negative_prompt: string
  params: Record<string, any>
  status: 'draft' | 'ready' | 'generated' | 'archived'
  result_path: string
  created_at: string
  updated_at: string
}

export interface AIJob {
  id: string
  project_id?: string | null
  document_id?: string | null
  kind: string
  payload: any
  status: string
  attempts: number
  max_attempts: number
  result: any
  error?: string | null
  tokens_in: number
  tokens_out: number
  created_at: string
  updated_at: string
}

export interface Revision {
  id: string
  document_id: string
  rev: number
  content?: DocNode
  content_text?: string
  content_hash: string
  word_count: number
  source: string
  label?: string | null
  created_by?: string | null
  created_at: string
}

export interface ModelProfile {
  id: string
  name: string
  base_url: string
  model: string
  capabilities: { stream?: boolean; json_schema?: boolean; max_context?: number; max_output?: number; concurrency?: number }
  enabled: boolean
  has_api_key: boolean
  created_at: string
  updated_at: string
}

export interface DocKindSpec {
  kind: string
  label: string
  group: string
  children: string[] | null
  auto_extract: boolean
}

export interface EntityKindSpec {
  kind: string
  label: string
  fields: { key: string; label: string }[]
}

export interface KindSpec {
  kind: 'novel' | 'game'
  label: string
  doc_kinds: DocKindSpec[]
  entity_kinds: EntityKindSpec[]
  review_items: { key: string; label: string }[]
  asset_types: { type: string; label: string }[]
}

export interface PlotNode {
  id: string
  title: string
  path: string
  order: number
  is_start: boolean
  is_ending: boolean
  unreachable: boolean
  dead_end: boolean
  preview: string
  dialogue_count: number
  option_count: number
  finding_count: number
  x?: number
  y?: number
}

export interface PlotEdge {
  id: string
  source: string
  target: string
  label: string
  condition: string
  block_id: string
}

export interface PlotFinding {
  id: string
  document_id: string
  document_title: string
  category: string
  severity: string
  block_id: string
  title: string
  message: string
}

export interface PlotView {
  project_id: string
  nodes: PlotNode[]
  edges: PlotEdge[]
  variables: { id: string; name: string; type: string; default: string; description: string }[]
  findings: PlotFinding[]
  stats: { scenes: number; edges: number; branches: number; endings: number; unreachable: number; dead_ends: number; findings: number }
}
