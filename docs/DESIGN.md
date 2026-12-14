# bard 设计文档

> 状态：草案 v0.1（2026-12-14）
> 本文是实现的依据。实现中偏离本文的决定，要回写本文。

## 0. 决策速览

| 主题 | 决策 |
|---|---|
| 前端 | Vue 3.5 + TypeScript + Vite；编辑器 TipTap（ProseMirror 内核）；剧情图 Vue Flow；状态 Pinia；UI 用 Tailwind CSS + Reka UI |
| 后端 | Go 1.26 + Gin；pgx/v5 + 手写 SQL；goose 迁移；单二进制 |
| 数据库 | 外部 PostgreSQL 13+，直连；schema 由配置指定，应用不创建；只用内置特性，不装扩展 |
| 部署 | 单容器；前端产物由 Go embed 托管；卷存上传与日志 |
| 编辑器 | 语义块模型：输入如纯文本，所见即结构；一章一文档 |
| 保存 | 本地草稿 + 自动保存 + 版本号乐观并发 + 手动快照 |
| 实体 | 设定卡（人写，权威）+ 事实时间线（AI 抽取，观测）；所有 AI 结果锚定稳定块 ID |
| AI | OpenAI 兼容模型档案；PG 表做异步任务队列；保存只入队不阻塞；结构化输出三级降级 |
| 多用户 | 首启生成管理员，密码只打印一次；注册需管理员审批；项目按 owner 隔离 |
| 游戏脚本 | 台词块、出口块；图上的边由出口块派生；变量是实体；数值表结构化解析后校验 |
| 不做 | 实时协同、共享项目、导入导出、移动端、应用内出图、向量检索、富文本排版 |

## 1. 目标与范围

### 1.1 定位

bard 是面向小说和游戏脚本作者的写作工作台，两条主线：

- **写作底座**：完全不用 AI 也能流畅写完长篇。结构可见、参照随手、输入零阻力、保存不丢字。
- **AI 增强**：在底座上做实体抽取、审稿、辅助编写、美术提示词。AI 的产出永远是建议，不自动改稿，不打断输入。

### 1.2 两种项目类型

| | 小说（novel） | 游戏脚本（game） |
|---|---|---|
| 文档类型 | 卷、章、大纲、人物设定、世界观、备忘 | 剧情（容器）、场景、背景设定、角色设定、数值设定、大纲、备忘 |
| 实体类型 | 角色、地点、势力、物品、事件、规则、术语 | 角色、地点、势力、物品、技能、敌人、任务、变量、规则、术语、事件 |
| 审稿项 | 前后矛盾、角色 OOC、伏笔、设定冲突、文笔 | 设定冲突、数值一致性、剧情分支（静态校验）、角色 OOC、伏笔、文笔 |
| 美术 | 角色/场景提示词（可选） | 立绘、头像、场景、道具、CG、图标提示词 |

两者共用项目、文档树、版本、实体库、伏笔库、任务队列和提示词框架。差异由代码里的 `ProjectKindSpec` 表达：可用文档类型、可用实体类型及属性字段、启用的审稿项、默认模板。

### 1.3 不做的事

- 实时协同编辑、多人共享项目
- 导入导出（粘贴清洗承担事实上的导入）
- 移动端适配
- 应用内图片生成（只产出提示词，可回传成品图做参考）
- 向量检索和任何 PG 扩展
- 富文本排版（字体、字号、颜色、对齐）

## 2. 总体架构

### 2.1 组件图

```
┌───────────────────────────── 单容器 bard ──────────────────────────────┐
│                                                                       │
│  浏览器 ──HTTP/SSE──▶ Gin ──▶ 服务层 ──▶ pgx ──▶ PostgreSQL（外部实例） │
│     ▲                  │        ├─▶ AI 客户端 ──▶ OpenAI 兼容接口      │
│     │                  │        ├─▶ 任务队列（PG 表）◀── Worker        │
│     │                  │        └─▶ 事件总线 ──▶ SSE 推送              │
│     └──────────── 静态资源（embed 前端产物，同源） ────────────────────│
└───────────────────────────────────────────────────────────────────────┘
```

### 2.2 技术栈

| 层 | 选型 | 说明 |
|---|---|---|
| 前端 | Vue 3.5 + TypeScript + Vite | 现有脚手架是 Vite 8 / TS 6；依赖不兼容时降到 Vite 7 / TS 5.x |
| 编辑器 | TipTap（ProseMirror 内核，当前主流 v3） | 自定义块 schema 与插件 |
| 图编辑器 | `@vue-flow/core` + `@dagrejs/dagre` | 剧情分支图与自动布局 |
| 状态与路由 | Pinia + Vue Router | |
| UI | Tailwind CSS + Reka UI | 无样式组件，视觉自控 |
| 后端 | Go 1.26 + Gin | |
| 数据访问 | pgx/v5 + 手写 SQL | |
| 迁移 | goose v3，SQL 嵌入二进制 | 版本表名 `bard_migrations` |
| 密码 | argon2id（`x/crypto/argon2`） | |
| 数据库 | PostgreSQL 13+ | 只用内置特性 |

### 2.3 目录结构

```
bard/
├── DESIGN.md
├── Dockerfile
├── docker-compose.yml
├── .dockerignore
├── .env.example
├── go.mod
├── cmd/
│   ├── server/main.go            # 启动入口
│   └── bard/main.go              # CLI：migrate、admin reset-password、eval
├── internal/
│   ├── config/                   # 环境变量解析与校验（支持 .env 文件）
│   ├── logger/                   # 结构化日志（用户内容不入日志）
│   ├── db/                       # pgxpool、search_path、schema 校验、goose 迁移入口
│   ├── migrations/               # goose SQL：00001_accounts … 00004_ai
│   ├── entity/                   # 领域模型、错误类型、项目类型规格与默认设置
│   ├── editor/                   # 块解析、语义哈希、文本序列化、字数、sortkey、Aho-Corasick、文档模板
│   ├── service/
│   │   ├── auth/                 # 注册审批、会话、argon2id、审计、首启管理员
│   │   ├── admin/                # 用户、模型档案（AES-GCM）、用途绑定、用量
│   │   ├── project/              # 项目、文档树、实体/伏笔列表、搜索、剧情图、SSE 事件
│   │   ├── document/             # 保存协议（版本/409）、快照与恢复、派生块与提及
│   │   ├── entity/               # 实体 CRUD/确认/合并/归档、出场与台词、伏笔、搜索
│   │   ├── review/               # 审稿结果指纹、状态、数值规则
│   │   ├── plot/                 # 剧情图派生、静态校验、PlotView 装配
│   │   └── numeric/              # 数值表/公式静态校验与求值
│   ├── ai/                       # provider 抽象、OpenAI 客户端、context/tokens、prompts/、schemas、parse、assist、jobs
│   ├── jobs/                     # PG 任务队列与 worker
│   ├── events/                   # 进程内事件总线
│   ├── handler/                  # auth、admin、system、project、document、entity、ai
│   ├── httputil/                 # JSON 响应、错误包装、请求解析
│   ├── middleware/               # 会话、CSRF（X-Requested-With）、管理员、请求体限制
│   ├── mapper/                   # 实体到 API DTO
│   ├── app/                      # 服务器装配、首启管理员引导、会话清理
│   └── api/                      # 路由（/api/v1）与服务器外壳
└── web/
    ├── embed.go                  # 默认构建嵌入 web/dist
    ├── embed_dev.go              # dev 标签下从磁盘读取 web/dist
    ├── package.json
    └── src/
        ├── api/                  # 请求封装、SSE 客户端、类型
        ├── stores/               # auth、workspace、ui
        ├── editor/               # TipTap 扩展、EditorPane、NumericEditor
        ├── lib/                  # blocks、words、drafts、match、typeset、format
        ├── components/           # 装订器、右面板、命令面板、全局搜索、历史、冲突、AI 助手
        ├── views/                # 登录/注册、项目列表、工作台、剧情图、实体库、伏笔、数值、美术、管理后台、设置、账号
        ├── router/
        └── styles/
```

### 2.4 关键约束

1. 数据库是外部实例：不创建 schema、不装扩展、不管生命周期。schema 不存在或无权限时，启动直接失败并给出明确提示。
2. 单容器：没有 Redis 和消息队列。任务队列用 PG 表，事件用进程内总线。
3. 前端产物由 Go embed 托管，同源部署，不需要 CORS。
4. 用户内容不进日志。日志只记 ID、哈希、字数、token 数、耗时。
5. AI 调用永不阻塞保存和输入。

## 3. 账号与权限

### 3.1 首启管理员

启动时在 `pg_advisory_lock` 保护下检查是否存在 `role = 'admin'` 的账号。没有则创建：

- 用户名 `admin`
- 密码由 `crypto/rand` 生成，24 位，去掉易混淆字符
- `must_change_password = true`
- 密码只通过 `fmt.Println` 打到 stdout 一次，不经过日志框架，不写日志文件，不出现在任何 API 响应里

```
============================================================
bard: 已创建初始管理员账号
  用户名: admin
  密码:   xxxxxxxxxxxxxxxxxxxxxxxx
此密码只显示这一次，请立即登录并修改。
============================================================
```

容器 stdout 会留在 `docker logs` 里，所以必须提示用户登录后立刻改密。后续重启不会再次打印。

### 3.2 注册与审批

- 注册后状态为 `pending`，不能登录，登录接口返回"等待管理员审核"。
- 管理员在后台审批（`active`）、禁用（`disabled`）、重置密码。
- 没有邮件服务，忘记密码只能由管理员重置，或用 `bard admin reset-password` 命令。重置生成的随机密码同样只显示一次。
- 用户名 3–32 位，字符集 `[A-Za-z0-9_-]`，按小写唯一。密码至少 10 位。

### 3.3 会话与安全

- 会话：cookie `bard_session` 存 32 字节随机 token，数据库只存 sha256。HttpOnly、SameSite=Lax、Secure 由配置决定。TTL 7 天，滑动续期。
- 所有非 GET 请求要求自定义头 `X-Requested-With: bard`，配合 SameSite 做 CSRF 防护。
- 登录限流：按 IP + 用户名，10 分钟 10 次，失败递增退避。注册限流：每 IP 每小时 5 次。
- `must_change_password` 为真时，中间件只放行 `/auth/me`、`/auth/password`、`/auth/logout`。
- 管理员只能管账号，不能读取他人项目内容（没有对应接口）。
- 管理员操作写 `audit_logs`。

### 3.4 数据隔离

项目归属 `owner_id`，所有查询带 owner 过滤。多用户不等于协作：每人自己的项目，不做共享和实时协同，并发编辑靠版本冲突检测兜底。

## 4. 写作底座

### 4.1 原则

Word 和 txt 的问题不是不能打字，而是：结构在脑子里、参照在别处、输入要伺候格式、保存要惦记。底座解决这四件事。

1. **输入零阻力**：打开即写；输入法组合期间不做任何程序化改写；排版交给 CSS 和一键工具；粘贴自动清洗；常用操作都有快捷键。
2. **结构可见**：装订器、标签页、章节元信息、卡片视图、面包屑、命令面板、分屏。
3. **参照随手**：正文里的实体自动高亮，悬浮看卡，点击跳转；右侧面板自动列出本章出场实体；`@` 引用。
4. **检查内联**：批注、审稿意见、AI 建议都贴在文字旁边，不弹模态框。

### 4.2 工作台

```
┌──────────────────────────────────────────────────────────┐
│ 项目 · 面包屑 · 搜索 · 命令面板 · 字数 · 保存状态 · 用户   │
├─────────┬──────────────────────────────┬─────────────────┤
│ 装订器   │ 第12章 × │ 人物设定 ×        │ 出场 │ 设定 │ 伏笔│
│ 卷一     │ 梗概 / POV / 地点（可折叠）   │ 审稿 │ AI 助手   │
│  ├第1章  │                              │                 │
│  ├第2章  │        正文编辑区              │                 │
│ 设定     │                              │                 │
│  ├人物   │                              │                 │
│  └世界观 │                              │                 │
├─────────┴──────────────────────────────┴─────────────────┤
│ 本章 3,214 字 · 今日 +1,203 · 目标 2,000 · 已保存 14:32    │
└──────────────────────────────────────────────────────────┘
```

- 左侧装订器：文档树，拖拽排序，右键菜单（新建、重命名、移入回收站）。
- 中间：标签页 + 编辑区。可分屏，左右各一个文档（左设定右正文）。
- 右侧：参照面板，页签为出场、设定、伏笔、审稿、AI 助手。
- 底部状态栏：本章字数、今日增量、目标进度、保存状态。
- 专注模式隐藏两侧面板；打字机模式让光标行保持在视口中部。

### 4.3 文档树与文档类型

文档是带类型的树节点，所有类型共用一张表，类型决定可用的块集合和默认模板。

| 类型 | 小说 | 游戏 | 允许子节点 | 保存时自动抽取 |
|---|---|---|---|---|
| volume 卷 | ✓ | | chapter | |
| chapter 章 | ✓ | | | ✓ |
| outline 大纲 | ✓ | ✓ | | 手动 |
| world 世界观/背景设定 | ✓ | ✓ | | 手动 |
| character 人物/角色设定 | ✓ | ✓ | | 手动 |
| numeric 数值设定 | | ✓ | | 手动 |
| plot 剧情（容器） | | ✓ | scene | |
| scene 场景节点 | | ✓ | | ✓ |
| note 备忘 | ✓ | ✓ | | |

排序用 base62 分数索引（`sort_key`），避免拖拽时重排整棵树。物化路径 `path`（分隔符 `!`，小于所有 key 字符）按字典序即阅读顺序，事实时间线靠它排序。移动节点时更新子树的 `path`。

### 4.4 块模型

文档是块的有序列表。每个块有稳定 ID（创建时生成，存节点属性），批注和 AI 结果都锚在块 ID 上。

| 块 | 节点名 | 用途 | 输入方式 |
|---|---|---|---|
| 段落 | `paragraph` | 正文、旁白 | 直接打字 |
| 场景 | `scene_heading` | 场景头：地点 · 时间 · 氛围 | `/场景` 或快捷键 |
| 台词 | `dialogue` | 说话人 + 台词 + 情绪/演出标签 | 行首打 `角色名：` 自动识别，回车续同一人 |
| 旁白 | `narration` | 旁白 | `/旁白` |
| 演出 | `stage` | 镜头、音效、特效 | `/演出` 或行首 `>` |
| 选项 | `choice` → `choice_option` | 分支出口：目标场景 + 条件 | `/选项` |
| 注释 | `note` | 作者备注，可隐藏，不参与导出 | `/注释` 或行首 `//` |
| 分隔 | `divider` | 场景分隔 | `---` |
| 标题 | `heading` 1–3 | 设定与大纲文档 | `# `、`## `、`### ` |
| 列表 | `bullet_list`、`ordered_list` | 设定文档 | `- `、`1. ` |
| 引用 | `blockquote` | 题记 | `> ` |
| 表格 | `table` | 数值表，列带类型 | `/表格` |
| 图片 | `image` | 设定参考图 | 粘贴或上传 |

规则：

- 输入规则按文档类型启用。章和场景不启用标题块，避免作者误用。
- 行首 `角色名：` 的识别只在脚本类文档（scene）启用。
- 行内标记只保留加粗和斜体。实体高亮是派生装饰，不写进文档内容。
- 段落首行缩进用 CSS `text-indent: 2em`，不靠空格。
- 文本序列化（`content_text`）由后端从块 JSON 生成，是搜索、diff、AI 提示词的唯一来源。前端只在需要本地预览时用自己的副本。

### 4.5 手感清单

阶段 1 的验收清单：

- **中文输入**：组合输入期间不改写文本、不重算装饰；`compositionend` 后立即应用输入规则。
- **排版工具**：一键把英文标点转中文标点、去掉行首空格、合并断行、规整空行、合并重复标点。全部可选，不自动执行。
- **粘贴清洗**：保留段落，合并软换行，去掉内联样式和全角空格缩进，保留加粗和斜体。
- **专注模式**：当前段落高亮，其余变淡。**打字机模式**：光标行保持在视口约 45% 高度。
- **版式**：每行 36–40 字，行高 1.8，纸白/夜间/护眼三套主题，字号快捷键。
- **导航**：命令面板（Ctrl/Cmd+K）、全局搜索（Ctrl/Cmd+Shift+F）、上一章/下一章、面包屑、前进后退、文档内搜索。
- **分屏**：左右两个文档并排。
- **字数**：汉字逐字计 1，连续字母数字计 1 词，标点计 1（可配置是否计入）。显示本章字数、今日增量、目标进度。
- **快捷键**：保存、快照、切换面板、专注模式、AI 续写、接受/拒绝建议都有键位。
- **大文档**：3 万字的章，击键延迟在 16ms 以内。

### 4.6 保存、版本与冲突

**本地草稿**。每次击键后 100–200ms 合并写入 IndexedDB（键为文档 ID，值含内容、`base_rev`、时间戳）。断网、崩溃、误关标签页都不丢字。

**自动保存**。空闲 800ms 后 `PUT /documents/:id`，带 `base_rev`。状态栏显示"保存中 / 已保存 hh:mm:ss / 离线（本地已存）"。失败按指数退避重试。

**冲突**。服务端 `current_rev` 与 `base_rev` 不一致时返回 409，不覆盖。客户端拉取对方版本，弹出三栏对比（我的 / 对方 / 合并结果），由用户决定。打开文档时如果本地草稿比服务端新，同样走这个流程。多标签页用 `BroadcastChannel` 互相提示。

**版本**。每次内容哈希变化的保存产生一个新版本（`document_revisions`），哈希不变则不产生。手动快照带标签。历史面板可对比和恢复；恢复是产生一个新版本（`source = 'restore'`），不是回滚。保留策略：每篇文档保留最近 200 个自动版本和全部快照。

**同步派生索引**。保存事务里同时重建 `document_blocks`（块类型、说话人、出口目标、条件）和 `entity_mentions`（字典匹配部分）。这一步是纯 CPU，几毫秒，不调 AI。

### 4.7 实体参照系统（无 AI）

实体库先手工维护，就能撑起大部分"智能感"。AI 抽取只是往库里自动填东西，界面不变。

- **行内高亮**：客户端用项目实体字典（名称 + 别名）做 Aho-Corasick 匹配。规则：只匹配长度 ≥ 2 的名称和别名；重叠取最长；每个实体可单独关闭高亮；项目级停用词表。
- **悬浮卡**：鼠标悬停显示名称、别名、类型、摘要、关键属性。点击跳到关联的设定文档或实体详情。
- **自动补全**：输入 `@` 引用实体；台词块的说话人输入时补全。
- **出场表**：每个实体出现在哪些文档、各多少次。
- **台词表**：按角色汇总台词块。
- **改名**：改实体名后，全文高亮和补全自动跟着变。
- **关系图**：角色关系列表，后续可做可视化。

实体卡是结构化记录的唯一权威，属性字段按类型定义（见 7.2）。设定文档是自由长文，通过 `meta.entity_id` 关联实体卡，两者不做双向同步。"从设定文档提取卡片"是一个显式的 AI 操作，结果由用户确认。

## 5. 游戏脚本

### 5.1 台词与出口块

场景文档的内容是线性的块序列：场景头、旁白、台词、演出、注释，结尾可以有出口块。

```
choice
├── choice_option  追问 → 场景「地下室」   条件：好感 ≥ 3
└── choice_option  离开 → 场景「结局A」
```

- 说话人解析到实体 ID，存 `speaker_entity_id`。未登记的角色会在校验里报出来。
- 出口块的目标是场景文档 ID，条件是变量表达式。
- 在图上连线 = 往来源场景的出口块里加一个选项；删边 = 删选项。图和脚本只有一份事实来源。

### 5.2 剧情图

- 节点是场景文档，卡片显示标题、首行预览、选项数、审稿问题数、是否结局。
- 边由出口块派生，不单独存表。节点坐标存在场景文档的 `meta.x / meta.y`，没有坐标时用 dagre 自动布局。
- 交互：拖拽连线新建分支；双击节点进入场景编辑；缩放、拖动、小地图；从起点到各结局的路径高亮。
- 统计：节点数、分支数、结局数、孤立节点数。

### 5.3 数值表与变量

**数值表**是 `numeric` 文档里的表格块，列有类型（文本、数字、公式、枚举）和单位。保存时不落库，校验和 AI 用到时由后端解析块 JSON：

- 公式引用同表的列 key，校验未知引用、循环引用、类型不匹配、重复行 key。
- AI 审稿拿到的数值是结构化数据，可以做离群值和成长曲线断层的判断，不是泛泛评价。

**变量**（剧情开关、好感度等）是 `variable` 类型的实体，属性为类型、默认值、说明。这样出口条件里的变量名能自动补全、能改名联动、能做静态校验。数值文档里可以用表格描述变量，但登记表以实体为准。

### 5.4 静态校验

不花 AI 的钱，每次保存相关文档后在后台跑，结果进审稿面板（`source = 'rule'`）：

- 起点不可达的场景
- 死路：非结局节点没有出口
- 非结局节点没有出口，或结局节点仍有出口
- 选项没有目标，或目标场景已删除
- 条件引用未定义的变量，或类型不匹配
- 变量只写不读、只读不写
- 台词说话人未登记
- 数值表的公式和类型问题

## 6. AI

### 6.1 模型接入

**模型档案**（`model_profiles`）：名称、`base_url`、API key（用 `APP_SECRET` 做 AES-GCM 加密入库）、模型名、能力标记（流式、json_schema、上下文长度、输出上限）。由管理员在后台维护。

**用途绑定**（`ai_bindings`）：`extract`、`summarize`、`review`、`assist`、`art_prompt` 各绑一个档案。抽取和摘要用便宜档，审稿和续写用强档。没绑定的用途用默认档案。

**客户端**。统一接口 `Chat` / `ChatStream`，走 OpenAI 兼容协议（`/chat/completions`）。处理超时、重试、429 退避。流式用量优先取响应里的 `usage`，拿不到就用本地估算。

**结构化输出（工具调用）**：需要结构化结果的任务（抽取、归一、摘要、总览、审稿、美术提示词）统一通过 OpenAI 兼容 `tools` 提供对应的函数工具（`extract`、`normalize`、`summary`、`rollup_summary`、`findings`、`art_prompts`），模型通过工具调用参数返回结构化字段，不再要求模型在正文里输出 JSON。若模型未调用指定工具或参数不是合法 JSON 对象，会追加一轮对话（包含模型原回复与工具反馈）要求其调用工具后重试；所有尝试的 token 用量都会累计计量。

**用量**。每次调用写 `usage_ledger`（用户、项目、用途、模型、输入输出 token、估算费用）。项目可设月度 token 上限，超限后 AI 功能停用并给出提示。

### 6.2 任务队列

- `ai_jobs` 表加 `FOR UPDATE SKIP LOCKED` 轮询，进程内 worker（默认 2 个）。
- 合并：同一文档已有排队中的同类任务时，只更新目标版本和 `run_after`，不新建。`dedupe_key` 上的部分唯一索引保证这一点。
- 防抖：入队时 `run_after = now() + 20s`，合并时顺延。
- 重试：429、5xx、超时按指数退避重试，最多 3 次；4xx 不重试。失败后文档状态为 `failed`，错误进任务记录。
- 优雅停机：停止取新任务，运行中的任务标记回排队。
- 每个模型档案限制并发，超出的任务推迟 `run_after`。

### 6.3 保存时抽取管线

触发：章和场景在保存时自动入队；大纲、设定、数值文档由用户手动点"分析"。

1. 保存请求只写库、算哈希、重建派生索引、入队任务，立即返回。
2. Worker 取到任务后，如果文档已有更新版本，改按最新版本做，不浪费调用。
3. 字典匹配已经给出已知实体在本章的出现位置，作为提示一起送进模型。
4. 调便宜模型做抽取，返回 JSON（见下）。
5. 实体归一：把临时 ID 和名字映射到实体库 ID。
6. 事务内替换该文档的 AI 派生记录（`origin = 'ai'` 的提及、事实、关系），保留 `verified` 的；写入新的伏笔候选和疑似回收。
7. 更新 `analyzed_rev`，入队摘要任务，推送事件。

**抽取输出**：

```json
{
  "entities": [
    {"temp_id": "e1", "kind": "character", "name": "林晚", "aliases": ["晚晚"],
     "summary": "...", "attributes": {"identity": "...", "appearance": "..."},
     "confidence": 0.9, "block_id": "p12", "quote": "..."}
  ],
  "mentions": [
    {"temp_id": "e1", "block_id": "d7", "quote": "她", "resolution": "pronoun", "confidence": 0.7}
  ],
  "facts": [
    {"temp_id": "e1", "type": "state", "content": "左臂被划伤", "block_id": "p20", "quote": "...", "confidence": 0.8}
  ],
  "relations": [
    {"from": "e1", "to": "e2", "kind": "师徒", "description": "...", "block_id": "p22", "quote": "..."}
  ],
  "foreshadowing": {
    "setups":  [{"title": "...", "description": "...", "expected_payoff": "...", "block_id": "...", "quote": "..."}],
    "payoffs": [{"foreshadow_id": "<uuid>", "block_id": "...", "quote": "...", "confidence": 0.8}]
  }
}
```

**实体归一**三级：

1. 精确匹配：名字归一化（去空白、去标点、小写）后在同项目名称和别名里找。
2. 模型判断：有近似候选（编辑距离 ≤ 1 或互为子串）时，批量让模型判断是否同一实体，一次调用。
3. 新建：其余创建为 `status = 'pending'`、`source = 'ai'` 的实体。

AI 永远不设置 `verified`。用户编辑或确认后 `verified = true`，之后不被 AI 覆盖。

**为什么是整体替换**：每次都对全文重新推导，替换语义比增量合并简单，也不会留下删改前的脏数据。

### 6.4 实体模型：设定与观测

- **设定卡**（`entities`）：人写，权威。名称、别名、摘要、按类型定义的属性。
- **事实时间线**（`entity_facts`）：AI 抽，观测。按阅读顺序记录状态变化，每条带出处。类型：`state` 状态、`event` 事件、`relation` 关系变化、`knowledge` 得知信息、`trait` 表现出的特征。
- **关系**（`entity_relations`）：当前关系。
- **伏笔**（`foreshadowing`）：埋设点、预期回收、状态（候选/未回收/已回收/已放弃）、回收点。

审稿时把"截至本章之前的事实"和本章内容对比，冲突就是矛盾或 OOC。不把最新状态覆盖到设定卡上：角色在创伤弧之后性格变化不是 OOC，只有带时间线才分得清。

**属性字段**按类型定义，存 `attributes` JSONB，键用英文，界面显示中文：

| 类型 | 字段 |
|---|---|
| character | identity 身份、faction 阵营、age 年龄、appearance 外貌、personality 性格、speech_style 说话风格、motivation 动机、secret 秘密、abilities 能力、notes 备注 |
| location | region 所属、atmosphere 氛围、layout 布局、rules 规则 |
| faction | creed 宗旨、territory 范围、members 成员、relations 他方关系 |
| item | owner 归属、appearance 外观、effects 效果、limits 限制 |
| event | time 时间、place 地点、participants 参与者、outcome 结果 |
| rule | scope 适用范围、content 内容、exceptions 例外 |
| term | definition 释义、aka 别称 |
| skill | owner 归属、cost 消耗、cooldown 冷却、effects 效果、numbers 数值引用 |
| enemy | level 等级、stats 属性、skills 技能、drops 掉落 |
| quest | trigger 触发、goals 目标、rewards 奖励、scenes 关联场景 |
| variable | type 类型、default 默认值、description 说明 |

### 6.5 上下文装配

每次调用按层组装，按模型上下文长度留出输出余量后从下往上裁剪。token 估算：汉字约 1 token/字，拉丁字符约 1 token/4 字符。

| 层 | 内容 | 预算量级 | 裁剪顺序 |
|---|---|---|---|
| 指令 | 系统提示、任务说明、输出格式 | 固定 | 不裁 |
| 全局 | 项目简介、世界规则摘要、画风锚点 | 1–2k | 不裁 |
| 实体 | 本章出场实体的设定卡 + 截至本章的事实 | 2–4k | 事实条数 → 属性改摘要 |
| 伏笔 | 未回收清单 | 0.5k | 不裁 |
| 近期 | 前 3 章摘要 + 上一章结尾原文 | 1–2k | 章数 → 去掉原文 |
| 目标 | 本章全文或选区，带块 ID | 按实际 | 报错提示，不截断 |

规则：

- 审稿和续写只给前文，不给后文。事实取"阅读顺序在本章之前"的部分。
- 检索用结构化条件：按实体引用、按阅读顺序。不做向量检索。
- 摘要分层：章摘要（≤ 200 字）随抽取任务生成；卷摘要由章摘要汇总；全书摘要由卷摘要汇总。
- 实体列表过大时，优先送本章出现过的，其次按最近出场排序，上限 200 条。

### 6.6 审稿

审稿分两类，同一个面板呈现。

**规则类**（`source = 'rule'`）：第 5.4 节的静态校验，加上术语一致性（术语实体与正文的近似写法比对）。可靠、免费、即时。

**模型类**（`source = 'ai'`）：

| 检查项 | 上下文 | 说明 |
|---|---|---|
| 前后矛盾 | 事实时间线 + 本章 | 可靠性高，前提是抽取准 |
| 角色 OOC | 设定卡 + 截至本章状态 + 本章台词 | 主观，带证据 |
| 伏笔 | 未回收清单 + 本章 | 新埋设、疑似回收、超期未回收 |
| 设定冲突 | 世界规则 + 本章 | |
| 数值与剧情 | 数值表 + 本章 | 模型只做交叉核对，数值判断由规则类负责 |
| 文笔节奏 | 本章 | 可选，默认关闭 |

为了省调用，模型类分两组执行：一致性组（矛盾、设定、数值）和角色伏笔组（OOC、伏笔）；文笔单独一组。

**输出**：

```json
{"findings": [{"category": "continuity", "severity": "warn", "block_id": "p12", "quote": "...",
  "title": "...", "message": "...", "suggestion": "...",
  "evidence": [{"type": "fact", "id": "<uuid>", "note": "第8章已说明左臂受伤"}]}]}
```

**生命周期**。每条结果算指纹（文档 + 类别 + 块 ID + 标题的哈希），库里唯一。重跑审稿时：同指纹的结果更新内容但保留用户的处理状态；上次有、这次没再报的标为 `stale`。状态有 `open`、`accepted`、`dismissed`、`resolved`、`stale`。忽略过的意见不会重复提。

**界面**。行内高亮加边栏卡片。点开看证据（和哪条设定、哪条事实冲突），可接受修改、忽略、标为已解决。

### 6.7 行内辅助

三个交互面，全部不打断输入：

**行内**。停顿后出现幽灵续写，Tab 接受、Esc 拒绝、继续打字即消失。选中文字后出现工具条：润色、扩写、缩写、改口吻（选角色）、转对话、续写，也可以自由输入要求。结果流式输出，以预览形式显示在选区之后（原文字删除线，新文字高亮），接受时作为一个事务提交，一步撤销；拒绝只是清掉预览。输入过程中原选区被改动，预览标为失效。

**侧栏**。上下文感知的助手，自动带上本章出场实体、上一章摘要、相关伏笔。会话只在前端保留，不落库。

**批注**。审稿结果，见 6.6。

共同规则：流式、可中断、绝不自动改稿、绝不弹模态框、AI 写入前校验基准版本。

**任务类型**：

| 用途 | 任务 | 输出 |
|---|---|---|
| 续写 | `continue` | 2–4 段正文 |
| 改写 | `rewrite`（润色、扩写、缩写、改口吻、转对话） | 替换文本 |
| 大纲 | `outline.generate`、`outline.expand`、`outline.check` | 结构化文本或审稿结果 |
| 设定 | `character.fill`（补全属性）、`character.voice`（口吻样例）、`world.expand` | 属性建议或文本 |
| 卡片 | `card.extract`（从设定文档提取实体卡） | 属性建议 |
| 美术 | `art_prompt` | 见 6.8 |

AI 生成的文本落 `ai_suggestions`（基准版本、选区、原文、生成文本、状态），刷新页面后还能找回。

### 6.8 美术提示词

输入：实体卡（角色/地点/物品）、场景文本（CG 用）、项目画风锚点、资产类型。输出每条资产的结构化提示词：

```json
{"title": "林晚 · 半身立绘", "prompt_zh": "...", "prompt_en": "...",
 "negative_prompt": "...", "params": {"aspect_ratio": "3:4", "composition": "...", "lighting": "..."}}
```

- 项目级画风锚点拼在每条提示词前面，保证整套美术风格一致。
- 存 `asset_prompts`，关联实体，状态为草稿/就绪/已生成/归档。可回传成品图做参考。
- 界面：美术面板，按类型和状态筛选，一键复制，支持批量生成。
- 不在应用内生成图片。

### 6.9 提示词与评测

- 提示词是 Go 模板，嵌入二进制，每个任务一个文件，带 `prompt_version`（内容哈希或常量），结果里记下版本。
- 抽取质量是最大风险，所以留评测入口：`internal/ai/testdata/` 放几章真实文本和期望的实体、事实，`bard eval extract` 用指定模型档案跑一遍，输出命中率和漏报。
- 换模型或改提示词后先跑评测再上线。

## 7. 数据模型

### 7.1 约定

- 所有表在配置的 schema 内，迁移只执行 `CREATE TABLE IF NOT EXISTS`，不执行 `CREATE SCHEMA`。
- 时间用 `timestamptz`，主键用 `uuid` + `gen_random_uuid()`。
- 软删除只在 `projects` 和 `documents` 上用 `deleted_at`。
- JSONB 字段的结构在代码里定义并带版本。

### 7.2 核心表

```sql
-- ── 账号 ──────────────────────────────────────────────
CREATE TABLE users (
  id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  username             text NOT NULL,
  display_name         text NOT NULL DEFAULT '',
  password_hash        text NOT NULL,              -- argon2id，PHC 字符串
  role                 text NOT NULL CHECK (role IN ('admin','user')),
  status               text NOT NULL CHECK (status IN ('pending','active','disabled')),
  must_change_password boolean NOT NULL DEFAULT false,
  approved_by          uuid REFERENCES users(id) ON DELETE SET NULL,
  approved_at          timestamptz,
  last_login_at        timestamptz,
  created_at           timestamptz NOT NULL DEFAULT now(),
  updated_at           timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_username_uq ON users (lower(username));

CREATE TABLE sessions (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  token_hash text NOT NULL UNIQUE,                 -- sha256(cookie token)
  user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  ip         inet,
  user_agent text NOT NULL DEFAULT '',
  expires_at timestamptz NOT NULL,
  revoked_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sessions_user_idx   ON sessions (user_id);
CREATE INDEX sessions_expiry_idx ON sessions (expires_at);

CREATE TABLE audit_logs (
  id          bigserial PRIMARY KEY,
  actor_id    uuid REFERENCES users(id) ON DELETE SET NULL,
  action      text NOT NULL,
  target_type text NOT NULL DEFAULT '',
  target_id   text NOT NULL DEFAULT '',
  detail      jsonb NOT NULL DEFAULT '{}',
  ip          inet,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_logs_time_idx ON audit_logs (created_at DESC);

-- ── 项目与文档 ────────────────────────────────────────
CREATE TABLE projects (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  owner_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name       text NOT NULL,
  kind       text NOT NULL CHECK (kind IN ('novel','game')),
  settings   jsonb NOT NULL DEFAULT '{}',          -- 每日目标、画风锚点、AI 月度上限等
  deleted_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX projects_owner_idx ON projects (owner_id, updated_at DESC) WHERE deleted_at IS NULL;

CREATE TABLE documents (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id     uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  parent_id      uuid REFERENCES documents(id) ON DELETE CASCADE,
  kind           text NOT NULL,                    -- 见 4.3
  title          text NOT NULL,
  sort_key       text NOT NULL,                    -- base62 分数索引
  path           text NOT NULL,                    -- 物化路径，如 !A!k3，字典序即阅读顺序
  content        jsonb NOT NULL DEFAULT '{"type":"doc","content":[]}',
  content_text   text NOT NULL DEFAULT '',         -- 后端从 content 序列化
  content_hash   text NOT NULL DEFAULT '',         -- sha256(content::text)
  word_count     integer NOT NULL DEFAULT 0,
  meta           jsonb NOT NULL DEFAULT '{}',      -- 梗概、POV、地点、目标字数、状态、节点坐标、entity_id
  current_rev    integer NOT NULL DEFAULT 0,
  analyzed_rev   integer NOT NULL DEFAULT 0,
  analysis_state text NOT NULL DEFAULT 'idle' CHECK (analysis_state IN ('idle','queued','running','failed')),
  deleted_at     timestamptz,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX documents_tree_idx ON documents (project_id, parent_id, sort_key) WHERE deleted_at IS NULL;
CREATE INDEX documents_path_idx ON documents (project_id, path)             WHERE deleted_at IS NULL;
CREATE INDEX documents_kind_idx ON documents (project_id, kind)             WHERE deleted_at IS NULL;

CREATE TABLE document_revisions (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  document_id  uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  rev          integer NOT NULL,
  content      jsonb NOT NULL,
  content_text text NOT NULL,
  content_hash text NOT NULL,
  word_count   integer NOT NULL,
  source       text NOT NULL CHECK (source IN ('user','ai','restore')),
  label        text,                               -- 非空表示手动快照
  created_by   uuid REFERENCES users(id) ON DELETE SET NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (document_id, rev)
);
CREATE INDEX document_revisions_list_idx ON document_revisions (document_id, rev DESC);

-- ── 实体 ──────────────────────────────────────────────
CREATE TABLE entities (
  id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id         uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  kind               text NOT NULL,
  name               text NOT NULL,
  aliases            text[] NOT NULL DEFAULT '{}',
  summary            text NOT NULL DEFAULT '',
  attributes         jsonb NOT NULL DEFAULT '{}',
  source             text NOT NULL CHECK (source IN ('user','ai')),
  status             text NOT NULL DEFAULT 'active'
                     CHECK (status IN ('pending','active','merged','archived')),
  verified           boolean NOT NULL DEFAULT false,
  confidence         real,
  merged_into_id     uuid REFERENCES entities(id) ON DELETE SET NULL,
  origin_document_id uuid REFERENCES documents(id) ON DELETE SET NULL,
  created_at         timestamptz NOT NULL DEFAULT now(),
  updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX entities_name_uq   ON entities (project_id, kind, lower(name)) WHERE status <> 'merged';
CREATE INDEX entities_kind_idx         ON entities (project_id, kind, status);
CREATE INDEX entities_aliases_idx      ON entities USING gin (aliases);

CREATE TABLE document_blocks (                    -- 保存时同步重建的块索引
  document_id        uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  block_id           text NOT NULL,
  ord                integer NOT NULL,
  type               text NOT NULL,
  text               text NOT NULL DEFAULT '',
  speaker_entity_id  uuid REFERENCES entities(id) ON DELETE SET NULL,
  target_document_id uuid REFERENCES documents(id) ON DELETE SET NULL,
  condition          text,
  PRIMARY KEY (document_id, block_id)
);
CREATE INDEX document_blocks_ord_idx    ON document_blocks (document_id, ord);
CREATE INDEX document_blocks_speaker_idx ON document_blocks (speaker_entity_id);
CREATE INDEX document_blocks_target_idx  ON document_blocks (target_document_id);

CREATE TABLE entity_mentions (
  id          bigserial PRIMARY KEY,
  project_id  uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  entity_id   uuid NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
  document_id uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  rev         integer NOT NULL,
  block_id    text NOT NULL DEFAULT '',
  quote       text NOT NULL,
  origin      text NOT NULL CHECK (origin IN ('dict','ai')),
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX entity_mentions_entity_idx ON entity_mentions (entity_id, document_id);
CREATE INDEX entity_mentions_doc_idx    ON entity_mentions (document_id, origin);

CREATE TABLE entity_facts (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id       uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  entity_id        uuid NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
  document_id      uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  rev              integer NOT NULL,
  block_id         text NOT NULL DEFAULT '',
  block_ord        integer NOT NULL DEFAULT 0,
  fact_type        text NOT NULL CHECK (fact_type IN ('state','event','relation','knowledge','trait')),
  content          text NOT NULL,
  quote            text NOT NULL DEFAULT '',
  target_entity_id uuid REFERENCES entities(id) ON DELETE SET NULL,
  confidence       real,
  verified         boolean NOT NULL DEFAULT false,
  created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX entity_facts_entity_idx ON entity_facts (entity_id, document_id);
CREATE INDEX entity_facts_doc_idx    ON entity_facts (document_id);

CREATE TABLE entity_relations (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id     uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  from_entity_id uuid NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
  to_entity_id   uuid NOT NULL REFERENCES entities(id) ON DELETE CASCADE,
  kind           text NOT NULL,                    -- 师徒、亲属、敌对、恋人、上下级……
  description    text NOT NULL DEFAULT '',
  source         text NOT NULL CHECK (source IN ('user','ai')),
  verified       boolean NOT NULL DEFAULT false,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  CHECK (from_entity_id <> to_entity_id)
);
CREATE UNIQUE INDEX entity_relations_uq ON entity_relations (from_entity_id, to_entity_id, kind);

CREATE TABLE foreshadowing (
  id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id         uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  title              text NOT NULL,
  description        text NOT NULL DEFAULT '',
  status             text NOT NULL DEFAULT 'open'
                     CHECK (status IN ('candidate','open','resolved','dropped')),
  source             text NOT NULL CHECK (source IN ('user','ai')),
  verified           boolean NOT NULL DEFAULT false,
  setup_document_id  uuid REFERENCES documents(id) ON DELETE SET NULL,
  setup_block_id     text NOT NULL DEFAULT '',
  setup_quote        text NOT NULL DEFAULT '',
  expected_payoff    text NOT NULL DEFAULT '',
  payoff_document_id uuid REFERENCES documents(id) ON DELETE SET NULL,
  payoff_block_id    text NOT NULL DEFAULT '',
  payoff_quote       text NOT NULL DEFAULT '',
  payoff_detected    boolean NOT NULL DEFAULT false,   -- AI 疑似已回收，等用户确认
  resolved_at        timestamptz,
  created_at         timestamptz NOT NULL DEFAULT now(),
  updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX foreshadowing_status_idx ON foreshadowing (project_id, status);

-- ── AI ────────────────────────────────────────────────
CREATE TABLE model_profiles (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name         text NOT NULL UNIQUE,
  base_url     text NOT NULL,
  api_key_enc  bytea,                              -- AES-GCM(APP_SECRET)
  model        text NOT NULL,
  capabilities jsonb NOT NULL DEFAULT '{}',        -- stream、json_schema、max_context、max_output
  enabled      boolean NOT NULL DEFAULT true,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ai_bindings (                        -- 用途 → 模型档案
  purpose    text PRIMARY KEY,                     -- extract、summarize、review、assist、art_prompt
  profile_id uuid NOT NULL REFERENCES model_profiles(id) ON DELETE CASCADE,
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ai_jobs (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id       uuid REFERENCES projects(id) ON DELETE CASCADE,
  document_id      uuid REFERENCES documents(id) ON DELETE CASCADE,
  kind             text NOT NULL,                  -- extract、summarize、rollup、reindex、review、art_prompt
  dedupe_key       text NOT NULL DEFAULT '',
  payload          jsonb NOT NULL DEFAULT '{}',
  status           text NOT NULL DEFAULT 'queued'
                   CHECK (status IN ('queued','running','succeeded','failed','canceled')),
  attempts         integer NOT NULL DEFAULT 0,
  max_attempts     integer NOT NULL DEFAULT 3,
  run_after        timestamptz NOT NULL DEFAULT now(),
  locked_by        text,
  started_at       timestamptz,
  finished_at      timestamptz,
  result           jsonb,
  error            text,
  tokens_in        integer NOT NULL DEFAULT 0,
  tokens_out       integer NOT NULL DEFAULT 0,
  model_profile_id uuid REFERENCES model_profiles(id) ON DELETE SET NULL,
  prompt_version   text NOT NULL DEFAULT '',
  requested_by     uuid REFERENCES users(id) ON DELETE SET NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ai_jobs_dedupe_idx ON ai_jobs (dedupe_key) WHERE status = 'queued' AND dedupe_key <> '';
CREATE INDEX ai_jobs_poll_idx          ON ai_jobs (status, run_after);
CREATE INDEX ai_jobs_project_idx       ON ai_jobs (project_id, created_at DESC);

CREATE TABLE ai_findings (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id  uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  document_id uuid NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  base_rev    integer NOT NULL,
  source      text NOT NULL CHECK (source IN ('rule','ai')),
  category    text NOT NULL,
  severity    text NOT NULL CHECK (severity IN ('info','warn','error')),
  block_id    text NOT NULL DEFAULT '',
  quote       text NOT NULL DEFAULT '',
  title       text NOT NULL,
  message     text NOT NULL,
  evidence    jsonb NOT NULL DEFAULT '[]',
  suggestion  text NOT NULL DEFAULT '',
  fingerprint text NOT NULL,
  status      text NOT NULL DEFAULT 'open'
              CHECK (status IN ('open','accepted','dismissed','resolved','stale')),
  status_note text NOT NULL DEFAULT '',
  handled_by  uuid REFERENCES users(id) ON DELETE SET NULL,
  handled_at  timestamptz,
  job_id      uuid REFERENCES ai_jobs(id) ON DELETE SET NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (document_id, fingerprint)
);
CREATE INDEX ai_findings_doc_idx     ON ai_findings (document_id, status);
CREATE INDEX ai_findings_project_idx ON ai_findings (project_id, status, severity);
```

### 7.3 其他表

| 表 | 主键 | 用途 |
|---|---|---|
| `document_summaries` | `document_id` | 章摘要，带 `rev`、模型、提示词版本 |
| `project_rollups` | `(project_id, scope)` | 卷摘要和全书摘要，`scope` 形如 `book`、`volume:<uuid>` |
| `ai_suggestions` | `id` | 行内生成的文本：基准版本、选区、原文、生成文本、状态 |
| `asset_prompts` | `id` | 美术提示词：关联实体、资产类型、中英文提示词、负面词、参数、状态、成品图路径 |
| `usage_ledger` | `id` | 每次模型调用的用户、项目、用途、模型、token、估算费用 |
| `annotations` | `id` | 人工批注：块 ID、偏移、引文、正文、作者、是否解决 |
| `project_daily` | `(project_id, day)` | 每个项目每日净增字数，驱动“今日字数 / 每日目标” |

> v1 实现补充：`document_blocks` 额外保存 `speaker_name`（说话人尚未登记为实体时也保留原文）；`entity_relations` 额外记录 `document_id / block_id / quote` 用于关系回溯；`entities.source` 允许 `user / ai`，`status` 为 `pending / active / merged / archived`。

### 7.4 索引与检索

- 中文全文搜索：`content_text LIKE '%q%'`，按 `project_id` 过滤。单个项目的数据量在几百万字以内，顺序扫描可接受。
- 实体名匹配：Go 进程内 Aho-Corasick，不依赖分词扩展。
- 事实的阅读顺序：`JOIN documents` 按 `path` 排序，文档内按 `block_ord`。
- 不引入任何扩展。数据量超出预期时的方案另行讨论。

## 8. 接口

统一前缀 `/api/v1`。请求和响应为 JSON。错误响应形如 `{"error": {"code": "...", "message": "..."}}`。

### 8.1 账号

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/auth/register` | 注册，状态为 pending |
| POST | `/auth/login` | 登录，置会话 cookie |
| POST | `/auth/logout` | 注销 |
| GET | `/auth/me` | 当前用户 |
| POST | `/auth/password` | 修改密码 |
| GET | `/admin/users` | 用户列表，可按状态筛选 |
| POST | `/admin/users/:id/approve` | 审批通过 |
| POST | `/admin/users/:id/disable` | 禁用 |
| POST | `/admin/users/:id/enable` | 启用 |
| POST | `/admin/users/:id/reset-password` | 重置密码，密码只返回一次 |
| GET | `/admin/audit-logs` | 审计日志 |
| GET/POST | `/admin/model-profiles` | 模型档案列表与新建 |
| PATCH/DELETE | `/admin/model-profiles/:id` | 修改与删除 |
| PUT | `/admin/ai-bindings` | 用途绑定 |
| GET | `/admin/usage` | 按月用量汇总（总计、按项目、按用途） |

### 8.2 项目与实体

| 方法 | 路径 | 说明 |
|---|---|---|
| GET/POST | `/projects` | 自己的项目列表与新建 |
| GET/PATCH/DELETE | `/projects/:id` | 详情、修改、软删除 |
| GET | `/projects/:id/tree` | 整棵文档树（装订器一次拿全） |
| GET | `/projects/:id/entities` | 实体列表，可按类型和状态筛选 |
| POST | `/projects/:id/entities` | 新建实体 |
| GET/PATCH/DELETE | `/entities/:id` | 详情、修改、归档 |
| POST | `/entities/:id/verify` | 确认 AI 实体 |
| POST | `/entities/:id/merge` | 合并到另一个实体 |
| GET | `/projects/:id/mentions` | 出场表 |
| GET | `/projects/:id/dialogue` | 台词表 |
| GET/POST | `/projects/:id/foreshadowing` | 伏笔列表与新建 |
| PATCH/DELETE | `/foreshadowing/:id` | 修改与删除 |
| GET | `/projects/:id/search` | 全局搜索 |
| GET | `/projects/:id/plot` | 剧情图：节点、派生边、校验结果 |
| POST | `/projects/:id/plot/validate` | 重跑静态校验 |
| GET | `/projects/:id/usage` | token 用量 |
| GET | `/projects/:id/asset-prompts` | 美术提示词列表 |
| POST | `/projects/:id/uploads` | 上传图片（仅图片类型、限制大小） |
| GET | `/uploads/:project_id/:name` | 读取已上传图片（带 nosniff） |

### 8.3 文档

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/documents` | 新建文档，按类型套模板 |
| GET | `/documents/:id` | 内容、版本号、分析状态 |
| PUT | `/documents/:id` | 保存，见下 |
| PATCH | `/documents/:id/meta` | 改标题和元信息 |
| POST | `/documents/:id/move` | 移动或排序 |
| DELETE | `/documents/:id` | 移入回收站 |
| GET | `/documents/:id/revisions` | 版本列表 |
| GET | `/revisions/:id` | 某个版本的正文 |
| POST | `/documents/:id/snapshots` | 打快照 |
| POST | `/documents/:id/restore` | 恢复到某个版本 |
| POST | `/documents/:id/analyze` | 手动触发抽取 |
| GET | `/documents/:id/findings` | 审稿结果 |
| PATCH | `/findings/:id` | 处理审稿结果 |
| POST | `/documents/:id/untrash` | 从回收站恢复 |
| GET | `/documents/:id/suggestions` | 行内 AI 建议列表 |
| PATCH | `/suggestions/:id` | 接受或拒绝行内建议 |

**保存协议**：

```
PUT /documents/:id
请求  {"base_rev": 12, "content": {...}, "source": "user"}
成功  200 {"rev": 13, "content_hash": "...", "word_count": 3214,
          "updated_at": "...", "analysis_state": "queued"}
未变  200 {"unchanged": true, "rev": 12}
冲突  409 {"current_rev": 14, "updated_at": "..."}
```

服务端在 `SELECT ... FOR UPDATE` 下比较版本；哈希相同不产生新版本；哈希变化则写文档、写版本、重建派生索引、入队抽取任务、推送事件。

### 8.4 AI 与事件

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/projects/:id/events` | SSE：任务状态、分析完成、审稿结果、实体变更 |
| POST | `/ai/assist` | 行内辅助，SSE 流式返回，结束时给出建议 ID |
| POST | `/ai/review` | 发起审稿，返回任务 ID |
| POST | `/ai/art-prompts` | 批量生成美术提示词，返回任务 ID |
| GET | `/jobs/:id` | 任务状态（轮询兜底） |
| POST | `/jobs/:id/cancel` | 取消任务 |
| PATCH | `/asset-prompts/:id` | 修改美术提示词（状态、提示词、成品图） |
| DELETE | `/asset-prompts/:id` | 删除美术提示词 |
| GET | `/health` | 健康检查 |

SSE 每 15 秒发一次注释行保活。事件格式：`{"type": "analysis.completed", "document_id": "...", "rev": 13}`。

## 9. 部署与运维

### 9.1 镜像

多阶段构建：

1. `node:24-alpine`：安装依赖，编译前端。
2. `golang:1.26-alpine`：`CGO_ENABLED=0` 编译后端，嵌入前端产物。
3. `alpine`：只带 ca-certificates 和 tzdata，非 root 用户（uid 10001），`EXPOSE 16892`，健康检查打 `/api/v1/health`。

前端产物的嵌入用构建标签控制：默认构建嵌入 `web/dist`，`dev` 标签下不嵌入（本地开发时由 Vite 托管）。这样本地没有 `web/dist` 也能编译。

### 9.2 compose

一个服务 `bard`，`env_file` 指向 `.env`，挂载 `/app/data`（上传和日志），`restart: unless-stopped`。不包含数据库服务。

### 9.3 配置

| 变量 | 说明 |
|---|---|
| `TZ` | 容器时区，`Asia/Shanghai` |
| `APP_HOST` | 监听地址，默认 `127.0.0.1`；Docker 镜像内默认 `0.0.0.0` |
| `APP_PORT` | 监听端口，默认 16892 |
| `APP_ENV` | `dev` / `prod` |
| `DB_HOST` `DB_PORT` `DB_NAME` `DB_USER` `DB_PASSWORD` `DB_SSLMODE` | 外部 PG 的连接信息 |
| `DB_SCHEMA` | 已存在的 schema 名，只允许 `[a-z_][a-z0-9_]*` |
| `DB_MAX_CONNS` | 连接池上限 |
| `APP_SECRET` | 32 字节 base64，用于加密模型密钥 |
| `SESSION_TTL` | 会话有效期 |
| `COOKIE_SECURE` | HTTPS 反代下设为 true |
| `TRUSTED_PROXIES` | 受信任反代 IP/CIDR，逗号分隔 |
| `UPLOAD_DIR` `LOG_DIR` `LOG_LEVEL` | 上传目录、日志目录、日志级别 |
| `WEB_DIST` | 仅 `-tags dev` 本地构建：从磁盘读取前端产物的目录，默认 `web/dist` |
| `AI_WORKERS` | worker 数，默认 2 |
| `AI_DEBOUNCE` | 抽取防抖秒数，默认 20 |
| `AI_MAX_ATTEMPTS` | 任务最大重试次数，默认 3 |
| `AI_TIMEOUT` | 单次模型调用超时 |

启动顺序：读配置 → 连数据库并校验 schema → 迁移 → 首启管理员 → 启动 worker → 监听端口。任一步失败都立即退出并打印原因。

### 9.4 反代与升级

- 反代要关闭对 SSE 路径的缓冲（`proxy_buffering off`），放宽读超时到 10 分钟。
- 升级：镜像更新后容器重启时自动跑迁移。迁移只有向上版本；回滚靠恢复数据库备份。迁移前建议 `pg_dump -n <schema>`。
- 备份：数据库是外部实例，备份由 DBA 负责；上传目录随卷备份。

### 9.5 本地开发

- 后端：`go run ./cmd/server`，环境变量从 `.env` 读。
- 前端：`npm run dev`，Vite 把 `/api` 代理到后端。
- 本机 go 在 `/usr/local/go/bin`，node 在 `~/.nvm/versions/node/v24.18.0/bin`，非交互 shell 需要显式加 PATH。

## 10. 质量与风险

### 10.1 性能目标

| 指标 | 目标 |
|---|---|
| 击键延迟（3 万字的章） | < 16ms |
| 打开文档 | < 300ms |
| 保存往返 | < 200ms |
| 抽取完成（普通章节） | < 30s |
| AI 首字 | < 2s（取决于供应商） |

### 10.2 测试

- Go 单元测试：块序列化、字数统计、实体归一、剧情图校验、数值表解析、上下文预算。
- 集成测试：用 testcontainers 起一个 PG，建临时 schema 跑迁移和接口。
- 前端：Vitest 测编辑器插件和序列化一致性。
- AI：`bard eval extract` 跑抽取评测样例。

### 10.3 安全清单

- 密码 argon2id；会话 token 只存哈希；登录和注册限流。
- 模型密钥加密入库，API 不回传明文，日志不打印。
- 上传只允许图片类型，限制大小，返回时带 `X-Content-Type-Options: nosniff`。
- 用户内容不进日志。
- 所有 SQL 用参数绑定；schema 名白名单校验。

### 10.4 风险

| 风险 | 影响 | 对策 |
|---|---|---|
| 实体抽取与归一不准 | 审稿误报，实体库变脏 | 人工确认入口、评测样例、三级归一 |
| 长篇上下文超限 | AI 失忆 | 分层摘要、按阅读顺序裁剪 |
| 成本与延迟 | 频繁保存拖垮预算 | 哈希跳过、防抖、合并、便宜档抽取、月度上限 |
| 换模型后行为漂移 | 结构化输出失败、风格变化 | 提示词版本化、三级降级、换模型先跑评测 |
| 编辑器与节点图工作量 | 前端工期膨胀 | 先做原型验证手感；简单块用原生节点视图 |
| 脚手架版本过新 | 依赖不兼容 | 不兼容就降 Vite / TS 版本 |

## 11. 分期

| 阶段 | 内容 | 出口标准 |
|---|---|---|
| 0 | 登录审批与首启管理员、项目、文档树、保存/版本/冲突、单容器部署 | 断网刷新不丢字；两个账号编辑同一章不互相覆盖 |
| 1 | 编辑器手感：块模型、中文排版、专注/打字机、搜索、快照对比、分屏、命令面板、字数目标 | 不用 AI 也愿意在里面写完一章 |
| 2 | 实体库与参照系统：手工实体、行内高亮、悬浮卡、改名联动、参照面板、卡片视图 | 写作时设定随手可查 |
| 3 | 游戏脚本：台词块、出口块、剧情图、数值表、变量、静态校验 | 一段带分支的剧情能完整写出并通过校验 |
| 4 | AI 抽取管线：队列、别名归一、事实时间线、伏笔候选、摘要 | 存一章，实体和事实正确出现，可人工修正 |
| 5 | AI 行内与审稿：幽灵续写、选区工具、侧栏助手、审稿批注 | 所有 AI 建议可预览、接受、拒绝，不打断输入 |
| 6 | AI 辅助大纲与设定、美术提示词 | 从设定一键出提示词清单 |

阶段 1 的第一步是 2–3 天的编辑器原型：块模型、中文输入、实体高亮、幽灵续写占位。自己写一章来评判手感，再决定是否调整引擎。阶段 2 开始时先做 AI 可行性验证：用真实章节跑抽取，看准确率、成本、延迟，再固化实体和事实的数据结构。

## 12. 默认假设与待确认

以下四条是默认假设，尚未明确确认：

1. 多用户不等于协作：每人自己的项目，不做共享和实时协同。
2. 管理员看不到他人项目内容，只管账号。
3. 桌面浏览器优先，暂不适配移动端。
4. 美术只出提示词，不在应用内生成图片。

本文中由我补充决定、需要你过目的点：

- 变量（剧情开关、好感度）是实体，不放在数值表里。
- 实体卡是结构化记录的唯一权威，设定文档是关联的自由长文，两者不同步。
- 审稿和续写只给前文，不给后文。
- 只有章和场景在保存时自动抽取，设定类文档手动触发。
- 剧情图的边由出口块派生，不单独存表。
- 首次登录强制改密。

## 附录：术语

| 词 | 含义 |
|---|---|
| 设定卡 | 实体的结构化记录，人写，权威 |
| 事实 | AI 从正文抽取的状态变化，按阅读顺序排列 |
| 块 | 编辑器文档的最小结构单位，有稳定 ID |
| 出口块 | 场景末尾的选项块，指向其他场景 |
| 场景节点 | 剧情图上的节点，对应一个场景文档 |
| 模型档案 | 一组 OpenAI 兼容接口的连接配置和模型名 |
| 派生索引 | 保存时由正文重建的块索引和实体提及，不调 AI |

## 13. v1 实现回写

- 前端：Vue 3 + TipTap v3（块节点均为自定义 DOM NodeView）、Vue Flow + dagre（剧情图自动布局与拖拽连线）、Pinia（auth / workspace / ui）、Tailwind v4 + 设计令牌样式；不引入 Vue Flow 的 background/controls/minimap 子包。
- 本地草稿恢复：编辑后 150ms 把纯 JSON 写入 IndexedDB；自动保存 800ms PUT。重开文档时若草稿与服务端版本不同则恢复草稿并提示“已恢复本地草稿”，基准版本落后时进入三栏冲突弹窗（我的版本 / 对方版本 / 合并结果）。
- 数值设定使用独立的结构化表格编辑器（`NumericEditor`），支持数字列与公式列（`＋公式列`），保存后由后端 `service/numeric` 解析校验并回显审稿结果。
- 剧情图节点通过左右 Handle 拖拽连线；`@connect` 会在来源场景末尾追加一个指向目标场景的出口选项并保存，若遇到 409 会提示可能被其他会话修改。
- 自动分析在未配置模型档案或调用失败时，任务按重试策略失败并向 SSE 推送失败事件，文档标记 `analysis_state = failed`，不影响保存与输入。
- 行内 AI（`/ai/assist`）以 SSE 流式返回并落库到 `ai_suggestions`，前端预览后由用户接受或拒绝，不自动改稿。
- `bard eval extract [cases-dir] [--profile 档案名]` 读取目录下 `.json` 样例（格式见 `internal/ai/testdata/extract/README.md`，内置一条示例），用抽取提示词逐条调用模型，输出每条与合计的实体/事实命中率、漏报实体、多余实体、漏报事实与 token 消耗；不指定档案时使用 `extract` 用途绑定（或最早启用档案）。
