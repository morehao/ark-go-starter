# filestore 两表 → 三表离线迁移（golib v1.43.7）

> 上级入口：[AGENTS.md](../../AGENTS.md)　·　文档中心：[docs/agents/README.md](./README.md)
> 关联：[golib 能力说明](./golib.md)　·　[升级记录](../golib-变动汇总.md) 第十五节

golib v1.43.7（#196）把 filestore 改为**全局去重三表**：`core_file_blob`（全局物理内容，无 `app_id`/`updated_at`）、`core_file`（逻辑文件，`app_id/blob_id/name/scene`）、`core_file_upload`（上传任务，`mode/status/file_id/expected_*/storage_uri/multipart_upload_id/expires_at/completed_at`）。

`filestore.Migrate` 会在任何 DDL 之前**按列**识别 schema：空库建三表、目标三表幂等建表，其余（v1.43.5/v1.43.6 两表、更早同名上传表、混合结构）直接拒绝启动（`legacy or mixed schema detected`）。因此旧库必须先在停写状态下做离线迁移。

> ⚠️ 新版 `core_file_upload` **复用了旧表名**：旧版（pre-v1.43.5）`core_file_upload` 是业务文件表（有 `upload_id`/`file_id`），新版是上传任务表（有 `mode`）。任何 schema 判定都必须按列（`mode` vs `upload_id`），不能只看 `HasTable("core_file_upload")`。本仓库的迁移工具 `classifySchema` 即按此实现。

## 1. 什么时候需要迁移

| 库状态 | 判定（按表+列） | 动作 |
|---|---|---|
| 空库 / 全新库 | 三张表都不存在 | 不需要迁移：启动应用（或 `make run APP=demo`），`filestore.Init` 自动 AutoMigrate 三表 |
| 已是目标三表 | 三表齐全；`core_file_upload` 有 `mode`、无 `upload_id`；`core_file_blob` 无 `app_id`/`updated_at`；`core_file` 无 `status`/`mime_type`/`content_hash`/`multipart_upload_id` | 不需要迁移；迁移工具输出 `already target` 并做一次 `filestore.Migrate` 校验 |
| v1.43.5/v1.43.6 两表 | 有 `core_file_blob` + `core_file`，无 `core_file_upload`；`core_file_blob` 有 `app_id` 或 `core_file` 有 `status` 等旧列 | **执行本文离线迁移** |
| pre-v1.43.5 旧命名 | 存在旧 `core_file_upload`（有 `upload_id`、无 `mode`）且没有新 `core_file_blob` | 先执行 golib `filestore/migrations/postgres.sql` 完成 v1.43.5 改名迁移，再执行本文流程 |
| 混合/其它结构 | 以上都不匹配 | 停止，人工核对列结构；不要强行迁移 |

## 2. 迁移材料

| 文件 | 作用 |
|---|---|
| `apps/api/cmd/filestore-migrate` | 离线迁移 Go 工具：`precheck` / `init` / `apply` / `verify` / `switch` / `all`；含旧文件时间戳回填与校验 |
| `scripts/sql/filestore_v1437_staging.sql` | 建 staging 三表（`*_new` 后缀），幂等；来源 golib `filestore/migrations/global_dedup/postgres.sql` 的建 staging 段 |
| `scripts/sql/filestore_v1437_switch.sql` | 切换与回退的手工 SQL 参考（与工具 `switch` 等价；动态处理旧索引/pkey 命名） |
| golib `filestore/migrations/backfill` | 回填核心：`Precheck` 逐对象回读实际 SHA-256/大小/MIME 并按实际哈希分组；`Apply` 写 staging；`Verify` 对账 |

回填**不采信旧 `content_hash`**：旧实现允许非标准指纹，因此必须通过 storage 驱动回读每个对象字节重新计算 SHA-256，才能正确合并相同内容。对象读取使用配置里的 `file_storage.storage`（本仓库为 local 驱动）。

## 3. 迁移前准备

1. **停写**：停止应用实例与所有会写 filestore 的任务；等待在途请求结束。
2. **备份**（示例）：
   ```bash
   # 整库备份（二选一；本机 PG 在 docker 中时在容器内执行）
   pg_dump -Fc -d demo -f demo_pre_1437.dump
   # 或库级快照（需无活动连接）
   psql -d postgres -c 'CREATE DATABASE demo_bak_pre_1437 WITH TEMPLATE demo'
   ```
3. **确认存储对象可读**：迁移工具按配置的存储目录读取旧对象；如存储目录不在默认位置，用 `APP_STORAGE_DIR` 指定（绝对路径）。
4. **确认配置**：`apps/api/config/config.yaml`（或 `-config` / `APP_CONFIG_PATH` 指向的配置）里的 DSN 指向待迁移库；本工具默认不写日志、不启动 HTTP 服务。

## 4. 执行迁移

在仓库根执行（工具会读取配置、连接数据库、初始化 storage）：

```bash
# 1) 只读预检：逐对象回读 SHA-256/大小/MIME，输出计划数量与全部异常（不写任何表）
go run ./apps/api/cmd/filestore-migrate -phase precheck

# 2)（确认预检通过后）一键完成：建 staging → Apply → 回填旧文件时间戳 → Verify → Switch → filestore.Migrate 校验
go run ./apps/api/cmd/filestore-migrate -phase all
```

也可以分阶段执行（每步幂等，可重复）：

```bash
go run ./apps/api/cmd/filestore-migrate -phase init    # 执行 scripts/sql/filestore_v1437_staging.sql
go run ./apps/api/cmd/filestore-migrate -phase apply   # 再次预检并写 staging（OnConflict DoNothing）+ 回填旧文件时间戳
go run ./apps/api/cmd/filestore-migrate -phase verify  # 数量 / FileID 集合 / content_hash 唯一性 / 时间戳逐行一致对账
go run ./apps/api/cmd/filestore-migrate -phase switch  # 回填时间戳 + 对账后事务改索引名与表名，随后 filestore.Migrate 校验
```

### 预检异常怎么处理

预检会如实列出 `anomalies`，绝不静默丢弃数据：

| anomaly | 含义 | 是否阻断 | 处理 |
|---|---|---|---|
| `unreadable` / `invalid_uri` / `missing_blob` / `hash_mismatch` | 对象不可读、URI 非法、File 指向不存在的 Blob、回读哈希与旧记录不符 | **阻断**（`blocking: true`） | 先修复存储对象/数据，再重新预检；确认对象永久丢失的，按第 7 节处理（备份后重建，绝不静默丢弃） |
| `in_flight` | 旧 `core_file` 中 `status != completed` 的在途文件 | **阻断本工具继续**（`in_flight > 0`） | 停写前让在途任务完成或终止，重新预检；旧在途任务不进入目标三表，切换后按需重新发起上传 |
| `unreferenced_blob` | 旧 Blob 没有被任何 completed File 引用 | 警告（不阻断） | 不迁移该孤儿 Blob（旧对象保留原样，不删除）；确认后可手动清理 |
| `size_mismatch` | 旧 Blob `size` 与回读实际大小不一致 | 警告（不阻断） | 以回读实际值为准写入新 Blob；如为异常数据先人工确认 |

`all`/`switch` 只在**无阻断异常且无在途文件**时继续；`verify` 还会额外核对 staging FileID 集合与迁移计划完全一致。

### 旧文件时间戳回填（重要）

golib `backfill.Apply` 的 `FilePlan` 只写 `id/app_id/blob_id/name/scene/deleted_at`，**不写 `created_at` / `updated_at`**。若不处理，迁移后历史文件的详情时间会是 `0001-01-01T00:00:00Z`。

本工具在 `backfill.Apply` 之后、`Verify`/`Switch` 之前，从旧 `core_file` 按 `id` 回填 staging `core_file_new.created_at` / `updated_at`：

```sql
UPDATE core_file_new AS n
   SET created_at = o.created_at,
       updated_at = o.updated_at
  FROM core_file AS o
 WHERE o.id = n.id
   AND (n.created_at IS DISTINCT FROM o.created_at OR n.updated_at IS DISTINCT FROM o.updated_at)
```

- 采用 `IS DISTINCT FROM` 幂等更新；`-phase apply` 末尾、`-phase all` 的 Apply 之后、以及 `-phase verify` / `-phase switch` 进入对账前都会执行（兼容只跑过旧版 `apply` 的 staging）。
- **保留旧值原样**：旧值为 `NULL` 时 staging 保持 `NULL`，不使用 `now()`/零值伪造；旧值非 NULL 时原样复制。
- `Verify` 会逐行比对 staging 与旧 `core_file` 的 `created_at`/`updated_at`：任何不一致（含旧值非 NULL 而 staging 为 NULL）都会阻断切换；旧值为 NULL 的数量会以 `preserved_null_timestamps` 打印出来供核对。

### 切换做了什么

1. 旧表索引统一加 `legacy_` 前缀（释放 `idx_core_file_blob_id` / `idx_core_file_deleted_at` 等经典名字；PostgreSQL 索引名 schema 内全局唯一，golib 的切换 SQL 未包含这一步，直接改名会冲突）。**旧表主键索引有两种来源，工具与手工 SQL 都动态处理**：fresh v1.43.5 自动建表为 `core_file_blob_pkey` + `core_file_pkey`；≤v1.43.4 经 golib `postgres.sql` 改名升级为 `core_file_pkey` + `core_file_upload_pkey`。若漏掉 `core_file_blob_pkey → legacy_core_file_blob_pkey`，`core_file_blob_new_pkey → core_file_blob_pkey` 会报 relation already exists。
2. staging 索引去掉 `_new` 后缀（`*_new_pkey` → `*_pkey`）。
3. 旧 `core_file_blob` → `core_file_blob_legacy`、旧 `core_file` → `core_file_legacy`；staging 三表转正为 `core_file_blob` / `core_file` / `core_file_upload`。
4. 事务提交后执行 `filestore.Migrate(db)` 校验/幂等补齐目标三表。

旧表与旧物理对象**保留不删**（`*_legacy` + storage 原文件），便于核对与回退。

## 5. 迁移后验证

```bash
# 启动应用（应不再报 legacy or mixed schema），或运行：
go run ./apps/api/cmd/filestore-migrate -phase precheck   # 预期输出 schema=target-v1.43.7-three-table
make test APP=demo
make test-integration APP=demo   # 需 PG/Redis
make e2e APP=demo
```

人工复核项：

- 各应用 completed File 数量与迁移前一致（`Report.ScannedFiles`/`CompletedFiles` 报告可核对）；
- 软删除 File 的 `deleted_at` 保留；`created_at` / `updated_at` 与旧表逐行一致（旧 NULL 保持 NULL）；可手工复核：
  ```sql
  -- 迁移后（切换后旧表为 core_file_legacy）；期望 0
  SELECT count(*) FROM core_file n JOIN core_file_legacy o ON o.id = n.id
   WHERE n.created_at IS DISTINCT FROM o.created_at
      OR n.updated_at IS DISTINCT FROM o.updated_at;
  ```
- `core_file_blob.content_hash` 全局唯一（`Verify.Problems` 为空）；
- `core_file.blob_id` 零悬空引用；
- 历史文件详情 / serve / presign 下载可读；越权与软删除可见性行为不变。

迁移工具自身有可运行的集成测试（需本地 PG，自动创建/清理临时库，不触碰 `demo`）：

```bash
go test -tags=integration ./apps/api/cmd/filestore-migrate -v
```

覆盖两种旧主键命名来源、`Apply` 后未回填时间戳被 `Verify` 阻断、幂等回填后时间戳与旧表一致、软删除时间保留、同内容 Blob 合并、旧表保留与 NULL 时间戳不被伪造。

## 6. 回退

切换后、开放写入前发现异常时回退：

- 手工回退 SQL 见 `scripts/sql/filestore_v1437_switch.sql` 第 2 段（目标表 → `*_failed`，目标索引统一加 `failed_` 前缀释放经典名；旧表转回原名，旧索引去 `legacy_` 前缀还原；动态处理两种旧 pkey 命名）。迁移工具不提供自动回退。
- 若切换后已经产生增量写入，**禁止直接覆盖**：先停写并导出增量（`core_file` / `core_file_blob` / `core_file_upload`），再制定回放/修复方案。
- 最稳妥的兜底是从迁移前的备份恢复（`demo_bak_pre_1437` / `demo_pre_1437.dump`）。

## 7. 特殊情形：本地开发库对象已全部丢失

如果旧库只剩数据库记录、存储对象已永久丢失（如 `.local/storage` 被清空），`Precheck` 会以 `missing_blob` / `unreadable` 阻断——这是正确行为，不能静默丢数据。仅当确认这些数据是可丢弃的本地开发/演示数据时，才可在**备份**后重置 filestore 表：

```bash
# 1) 先备份当前库（示例：库级快照）
psql -d postgres -c 'CREATE DATABASE demo_bak_pre_1437 WITH TEMPLATE demo'
# 2) 只在确认旧文件记录/对象已无保留价值后执行：删除旧两表，让应用启动时 AutoMigrate 建新三表
psql -d demo -c 'DROP TABLE IF EXISTS core_file_blob, core_file'
# 3) 启动应用（make run APP=demo），filestore.Init 会自动创建目标三表
```

> 本仓库本地 `demo` 库即属于此情形（存储目录为空，旧记录全为历史 e2e 残留）；升级验证时已按上述方式备份并重建本地开发库，旧→新完整迁移流程另在隔离库用真实对象数据演练通过（见 `docs/golib-变动汇总.md` 第十五节）。
