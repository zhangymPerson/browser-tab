# SQLite 表结构设计（browser-tab）

- 版本：v1
- 日期：2026-12-23
- 关联：`docs/requirements.md` §6（本文件为详细设计）
- 驱动：`modernc.org/sqlite`（纯 Go、无 CGO），SQLite 3.40+

---

## 1. 设计原则

| 原则 | 说明 |
|---|---|
| 单文件库 | 整个库就是一个 `btab.db`，可直接复制备份 |
| 时区与时序 | 所有时间用 **TEXT ISO-8601 UTC**（`datetime('now')` 生成），字典序即时间序，跨平台无时区/格式歧义 |
| 去重靠约束 | URL 去重由 `links.url UNIQUE` 保证，写入用 UPSERT（`ON CONFLICT DO UPDATE`），不存在应用层先查后插的竞态 |
| 频次单一来源 | `freq` 只由「打开」动作（`btab open`）累加；「再次被粘贴」只累加 `seen_count`，两者语义分离 |
| 标签归一 | 标签名在应用层统一小写，库内 `COLLATE NOCASE` 兜底去重 |
| 外键强制 | 打开连接即 `PRAGMA foreign_keys=ON`，级联删除由数据库保证 |
| 迁移留痕 | `meta.schema_version` 记录结构版本，未来变更走顺序迁移 |

## 2. 连接参数（每次打开库时执行）

```sql
PRAGMA foreign_keys = ON;        -- 外键级联
PRAGMA journal_mode = WAL;       -- 读写并发 + 崩溃安全
PRAGMA synchronous = NORMAL;     -- WAL 下性能/安全平衡
PRAGMA busy_timeout = 5000;      -- 5s 锁等待
```

## 3. 表结构（DDL）

### 3.1 `meta` — 元信息 / 版本

```sql
CREATE TABLE IF NOT EXISTS meta (
  key   TEXT PRIMARY KEY,          -- 如 'schema_version'
  value TEXT NOT NULL
);
-- 初始化：INSERT INTO meta(key, value) VALUES ('schema_version', '1');
```

### 3.2 `links` — 核心：链接/标签页

```sql
CREATE TABLE IF NOT EXISTS links (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  url              TEXT    NOT NULL UNIQUE,          -- 规范化 URL（见 4.1）
  raw_url          TEXT,                             -- 提取时的原文（未规范化）
  scheme           TEXT,                             -- http | https | ftp | …（小写）
  host             TEXT,                             -- 域名或裸 IP（小写）
  port             INTEGER,                          -- 显式端口；默认端口已被规范化剥掉 → NULL
  title            TEXT,                             -- 标题（手动 / LLM 生成）
  note             TEXT,                             -- 备注（手动）
  freq             INTEGER NOT NULL DEFAULT 0,       -- 打开/使用次数（检索主权重）
  seen_count       INTEGER NOT NULL DEFAULT 1,       -- 被粘贴提取到的累计次数
  origin           TEXT    NOT NULL DEFAULT 'manual',-- manual | import:chrome | import:firefox | import:edge | import:safari
  first_seen_at    TEXT    NOT NULL DEFAULT (datetime('now')),
  last_seen_at     TEXT    NOT NULL DEFAULT (datetime('now')),
  last_accessed_at TEXT,                             -- 最近一次打开（NULL = 从未打开）
  ai_analyzed_at   TEXT,                             -- 最近一次 LLM 分析（NULL = 未分析过，见 v3）
  created_at       TEXT    NOT NULL DEFAULT (datetime('now')),
  updated_at       TEXT    NOT NULL DEFAULT (datetime('now'))
);
```

索引：

```sql
CREATE INDEX IF NOT EXISTS idx_links_host     ON links(host);
CREATE INDEX IF NOT EXISTS idx_links_freq     ON links(freq DESC);
CREATE INDEX IF NOT EXISTS idx_links_accessed ON links(last_accessed_at DESC);
CREATE INDEX IF NOT EXISTS idx_links_created  ON links(created_at DESC);
```

自动维护 `updated_at`（任何字段变更都刷新，供 `--sort recent` 与审计使用）：

```sql
CREATE TRIGGER IF NOT EXISTS trg_links_updated_at
AFTER UPDATE ON links
BEGIN
  UPDATE links SET updated_at = datetime('now') WHERE id = NEW.id;
END;
```

> 注：`open` 时 `freq +1`、`last_accessed_at` 更新也会触发该触发器刷新 `updated_at`，符合"最近动过"的语义。

### 3.3 `tags` — 标签

```sql
CREATE TABLE IF NOT EXISTS tags (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL UNIQUE COLLATE NOCASE   -- 标签名去重（大小写不敏感）
);
```

### 3.4 `link_tags` — 链接 ↔ 标签（多对多）

```sql
CREATE TABLE IF NOT EXISTS link_tags (
  link_id INTEGER NOT NULL REFERENCES links(id) ON DELETE CASCADE,
  tag_id  INTEGER NOT NULL REFERENCES tags(id)  ON DELETE CASCADE,
  source  TEXT    NOT NULL DEFAULT 'manual',   -- manual | ai（v2：标签来源）
  PRIMARY KEY (link_id, tag_id)
) WITHOUT ROWID;                       -- 紧凑存储（无隐藏 rowid）

CREATE INDEX IF NOT EXISTS idx_link_tags_tag ON link_tags(tag_id);  -- 按标签反查链接
```

`source` 记录这条映射由谁产生（v2 迁移新增）：`manual` = `btab tag add` / `--tag`；`ai` = LLM 分析。
它决定重新分析时谁能被替换：只删 `source='ai'` 的映射，手工标签始终保留。
同一标签名先被手工添加、后被 AI 产出的，保留 `manual`（手工声明优先，AI 复用不会把它降级/删除）。

「这个链接 AI 分析过没有」记在 `links.ai_analyzed_at`（v3 迁移新增），而不是靠标签推断：
分析结果可能与已有手工标签同名，此时没有任何 `ai` 映射，但链接确实分析过。
`btab import` 用它判断跳过（`SELECT url FROM links WHERE ai_analyzed_at IS NOT NULL`），
`--reanalyze` 忽略该标记；`btab add` 走 LLM 时也会打上该标记。

清掉孤儿标签（删除链接后，不再被任何链接引用的标签自动移除）：

```sql
CREATE TRIGGER IF NOT EXISTS trg_tags_cleanup
AFTER DELETE ON link_tags
BEGIN
  DELETE FROM tags WHERE id = OLD.tag_id
    AND NOT EXISTS (SELECT 1 FROM link_tags WHERE tag_id = OLD.tag_id);
END;
```

### 3.5 `extractions` — 提取审计流水

```sql
CREATE TABLE IF NOT EXISTS extractions (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  source     TEXT,                            -- 粘贴来源/备注（--note）
  mode       TEXT    NOT NULL,                -- regex | llm | both
  input_len  INTEGER,                         -- 输入文本字节数
  link_count INTEGER,                         -- 本次提取的链接数
  created_at TEXT    NOT NULL DEFAULT (datetime('now'))
);
```

---

## 4. 关键业务规则 → SQL 映射

### 4.1 URL 规范化（入库前）

- scheme、host 转小写；
- 剥默认端口（http:80 / https:443 / ftp:21）；
- 去末尾多余 `/`（`https://example.com/` → `https://example.com`）；
- 保留 path / query / fragment；
- `raw_url` 保留原文用于比对与追溯。

### 4.2 去重 UPSERT（add 用；import 用 `UpsertImported`：不加 `seen_count`、原位覆盖标题/来源）

```sql
INSERT INTO links (url, raw_url, scheme, host, port, title, origin)
VALUES (@url, @raw, @scheme, @host, @port, @title, @origin)
ON CONFLICT(url) DO UPDATE SET
  seen_count   = links.seen_count + 1,
  last_seen_at = datetime('now'),
  title        = COALESCE(NULLIF(excluded.title, ''), links.title),
  origin       = CASE WHEN excluded.origin = 'manual' OR links.origin = 'manual' THEN 'manual'
                      ELSE links.origin END;   -- 手工标记优先，否则固定首个导入来源
```

返回 ID：`RETURNING id`（SQLite 3.35+，modernc 支持）。

### 4.3 打开计数（`btab open`）

```sql
UPDATE links
SET freq = freq + 1, last_accessed_at = datetime('now')
WHERE id = @id;
```

### 4.4 标签写入

```sql
INSERT INTO tags(name) VALUES (@name) ON CONFLICT(name) DO NOTHING;
-- source: 'manual'（btab tag / --tag）或 'ai'（LLM 分析）；已存在则保留原来源
INSERT INTO link_tags(link_id, tag_id, source)
SELECT @link_id, id, @source FROM tags WHERE name = @name
ON CONFLICT(link_id, tag_id) DO NOTHING;
```

导入重新分析时按来源替换，保留手工标签：

```sql
DELETE FROM link_tags WHERE link_id = @link_id AND source = 'ai';
```

### 4.5 分析标记与删除

```sql
-- 记录/查询「AI 已分析过」，import 据此跳过
UPDATE links SET ai_analyzed_at = datetime('now') WHERE id = @id;
SELECT url FROM links WHERE ai_analyzed_at IS NOT NULL;

DELETE FROM links WHERE id IN (@ids);   -- link_tags 由外键 CASCADE，孤儿标签由触发器清理
```

---

## 5. 检索查询（v1：LIKE + 索引）

### 5.1 关键字检索（`btab search k`）

```sql
SELECT DISTINCT l.*
FROM links l
LEFT JOIN link_tags lt ON lt.link_id = l.id
LEFT JOIN tags g       ON g.id = lt.tag_id
WHERE (   l.url   LIKE '%'||@k||'%'
       OR l.title LIKE '%'||@k||'%'
       OR l.host  LIKE '%'||@k||'%'
       OR g.name  LIKE '%'||@k||'%' )
ORDER BY l.freq DESC, l.last_accessed_at DESC, l.created_at DESC
LIMIT @limit;
```

### 5.2 带标签过滤（`btab search k --tag t`）

```sql
-- 在上述 WHERE 基础上追加：
AND g.name = @t
```

### 5.3 列表（`btab list`）

```sql
-- --sort freq（默认）
SELECT * FROM links ORDER BY freq DESC, last_accessed_at DESC, created_at DESC;
-- --sort recent
SELECT * FROM links ORDER BY last_accessed_at DESC, created_at DESC;
-- --sort alpha
SELECT * FROM links ORDER BY url COLLATE NOCASE ASC;
```

### 5.4 统计（`btab stats`）

```sql
SELECT COUNT(*) FROM links;                       -- 总链接数
SELECT COUNT(*) FROM tags;                        -- 总标签数
SELECT COUNT(*), mode FROM extractions GROUP BY mode;   -- 提取流水
SELECT url, freq, last_accessed_at FROM links ORDER BY freq DESC LIMIT 10;  -- Top 高频
```

### 5.5 排序语义（核心需求 6）

命中集合内：**`freq DESC`（打开次数）→ `last_accessed_at DESC`（最近使用）→ `created_at DESC`（新入库优先）**。
相关性与频次的权重在应用层组合；标签命中可折算为相关性加分（可配置），SQL 层面仍以上述排序为主。

---

## 6. 全文检索（P2，预留设计）

v1 数据量（万级）用 LIKE 足够；若检索变慢，启用 FTS5。

```sql
-- contentless FTS5：由应用层维护，避免「tags 聚合无法放入触发器」的同步问题
CREATE VIRTUAL TABLE IF NOT EXISTS links_fts USING fts5(
  url, title, tag_text,
  content='',                       -- contentless
  tokenize='unicode61'
);

-- 应用层在 links/tags 变更后同步该行：
DELETE FROM links_fts WHERE rowid = @id;
INSERT INTO links_fts(rowid, url, title, tag_text)
SELECT id, url, COALESCE(title,''),
       (SELECT group_concat(name, ' ') FROM link_tags JOIN tags ON tags.id = link_tags.tag_id
         WHERE link_tags.link_id = links.id)
FROM links WHERE id = @id;

-- 检索（bm25 相关性 + 频次加权）：
SELECT l.*, bm25(links_fts) AS rank
FROM links_fts
JOIN links l ON l.id = links_fts.rowid
WHERE links_fts MATCH @q
ORDER BY bm25(links_fts), l.freq DESC
LIMIT @limit;
```

> v1 不建此表；接入时在迁移版本 2 中创建并回填全量数据。

---

## 7. 迁移策略

- `meta.schema_version` 记录当前结构版本；v1 为 `1`，v2（`link_tags.source`）为 `2`，v3（`links.ai_analyzed_at`）为 `3`。
- 每次升级：按版本号顺序执行迁移脚本（SQL 事务包裹），成功后才更新版本号。
- 迁移脚本目录建议：`internal/store/migrations/`（`0001_init.sql` …）。
- 兼容目标：只加表/加列/加索引，不删列；保证旧库可原地升级。

## 8. 初始化顺序（`btab init` / 首次运行）

1. 解析数据库路径（配置链：`--db` > `BTAB_DB` > 平台默认路径）。
2. 创建父目录（`os.MkdirAll`）。
3. 打开连接，执行 §2 的 PRAGMA。
4. 读取 `meta.schema_version`：不存在 → 从 `0001_init` 开始依次执行迁移到最新；存在 → 对比当前版本决定是否升级。
5. 完成，输出库路径。

## 9. 备注

- `WITHOUT ROWID`（link_tags）与 `STRICT`（可选的严格类型）均被 SQLite ≥3.37 / modernc 支持；v1 采用 `WITHOUT ROWID`，`STRICT` 暂不启用（避免与 PRAGMA 组合产生意外限制）。
- 时间列统一 TEXT，应用层如需本地时区展示再转换，存储层保持 UTC。
- 数据量级假设：单库 ≤ 10 万行，WAL + 上述索引足够支撑检索目标（<200ms）。
