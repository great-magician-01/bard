# 抽取评测样例

每个 `.json` 文件是一条评测样例，`bard eval extract [目录] [--profile 档案名]` 会逐条调用抽取提示词并输出实体/事实的命中率、漏报和多余项。

```json
{
  "name": "第一章 雾港来信",
  "kind": "novel",
  "text": "待抽取的章节正文……",
  "expected": {
    "entities": [
      { "kind": "character", "name": "林晚", "aliases": ["晚晚"] }
    ],
    "facts": [
      { "entity": "林晚", "type": "state", "content": "持有顾怀舟给的铜钥匙" }
    ]
  }
}
```

- `kind` 可选 `novel`（默认）或 `game`。
- 实体按归一化后的名称与别名匹配（忽略大小写、空白和标点），类型不一致不算命中。
- 事实按归一化后的内容互相包含匹配。
- 不指定 `--profile` 时使用 `extract` 用途绑定的档案（或最早的启用档案）。
