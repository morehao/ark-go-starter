# golib 变动汇总

本文件记录 `morehao/golib` 重构后的破坏性变更，供其他依赖 golib 的项目（ark-go-starter 及其后续应用）升级参考。

## 一、包路径迁移

| 旧路径 | 新路径 | 说明 |
|--------|--------|------|
| `golib/biz/genericdao` | `golib/dbaccess/gormdao` | DAO 层，含 `BaseCond` / `Dao` |
| `golib/biz/gconstant` | `golib/gconstant` | 顶层，含错误码 Map 与常量 |
| — | `golib/glog/driver/slog`、`golib/glog/driver/zap` | glog 注册驱动子包 |
| — | `golib/dbaccess/dbgorm/driver/mysql`、`/postgres`、`/sqlite` | dbgorm 注册驱动子包 |

> 注：`golib/biz/gserver`、`golib/biz/gmiddleware`、`golib/biz/gcontext`、`golib/biz/gobject`、`golib/biz/testkit` 路径未变。

## 二、API 变更

### 1. genericdao → gormdao（API 改名）

| 旧 | 新 |
|----|----|
| `genericdao.GenericDao[T, L]` | `gormdao.Dao[T, L]` |
| `genericdao.NewGenericDao[T,L](tableName, daoName, getDB)` | `gormdao.NewDao[T,L](tableName, daoName, getDB DBGetter, opts...)` |
| `genericdao.GenericDao:`（内嵌字段名） | `gormdao.Dao:` |
| `genericdao.BaseCond` | `gormdao.BaseCond` |

- `DBGetter` 类型：`func(context.Context) *gorm.DB`，与 `dbclient.DemoDB` 等签名一致。
- 新增可选参 `gormdao.WithoutSoftDelete()`。
- **重要**：`genericdao.DBErrorMsgMap` 已移到顶层 **`golib/gconstant`**，代码中需改用 `gconstant.DBErrorMsgMap`。

### 2. ginserver 路由分组

| 旧 | 新 |
|----|----|
| `ginserver.Version{Name: ...}` | `ginserver.VersionGroup{Version: ...}` |

`NewRouterGroups(engine, appName, versions ...VersionGroup)` 参数类型已变更，字段 `Name` 改为 `Version`。

### 3. glog 配置格式（破坏性变更）

`glog.LogConfig` 结构体重构，`Writer` 单字段改为 `Writers` 切片，日志轮转字段下沉到 `WriterConfig`。

#### LogConfig 顶层字段变更

| 旧字段 | 变更 |
|--------|------|
| `Writer WriterType` | **删除**，改为 `Writers []WriterConfig` |
| `Dir string` | **删除**，移入 `WriterConfig.Dir` |
| `MaxSize int` | **删除**，移入 `WriterConfig.MaxSize` |
| `MaxBackups int` | **删除**，移入 `WriterConfig.MaxBackups` |
| `MaxAge int` | **删除**，移入 `WriterConfig.MaxAge` |
| `Compress bool` | **删除**，移入 `WriterConfig.Compress` |
| `LoggerType LoggerType` | **新增**，可选 `"zap"`（默认）/ `"slog"` |
| `Service` / `Module` | 新增 `json` / `yaml` tag |

#### WriterConfig 结构体（新增）

```go
type WriterConfig struct {
    Type       WriterType `json:"type" yaml:"type"`            // console / file
    Level      Level      `json:"level" yaml:"level"`          // 单个 writer 级别（为空则继承全局）
    FileName   string     `json:"file_name" yaml:"file_name"`  // 日志文件名
    Dir        string     `json:"dir" yaml:"dir"`              // 目录（默认 "./logs"）
    MaxSize    int        `json:"max_size" yaml:"max_size"`    // MB（默认 100）
    MaxBackups int        `json:"max_backups" yaml:"max_backups"` // 默认 10
    MaxAge     int        `json:"max_age" yaml:"max_age"`      // 天（默认 7）
    Compress   bool       `json:"compress" yaml:"compress"`
    WfOnly     bool       `json:"wf_only" yaml:"wf_only"`      // 只输出 warn/fatal
}
```

#### YAML 配置迁移示例

**旧格式：**
```yaml
log:
  default:
    service: demo
    module: default
    level: info
    writer: file
    dir: ../../../log
    extra_keys:
      - requestId
```

**新格式：**
```yaml
log:
  default:
    service: demo
    module: default
    level: info
    writers:
      - type: file
        dir: ../../../log
    extra_keys:
      - requestId
```

支持多个 writer，例如同时输出控制台和文件：
```yaml
    writers:
      - type: console
        level: debug
      - type: file
        dir: ../../../log
        level: info
```

### 4. 常量位置

> `golib/gconstant` 中**没有** `ApiVersionV1` 等版本常量，它们位于 `golib/biz/gserver/ginserver`（如 `ginserver.ApiVersionV1 = "v1"`）。

## 三、初始化注册机制（重点）

### 1. glog 注册机制

glog 改为通过 driver 子包的 `init()` 注册 LoggerType 实现：

```go
// 顶层 glog
func RegisterLoggerType(t LoggerType, factory LoggerFactory)

// 内部依据 cfg.LoggerType 从 registeredFactories 匹配
// 空值默认为 LoggerTypeZap（注意：曾为 slog，已改为 zap）
// 未注册对应 driver 会报错：
// "unknown LoggerType X, import glog/driver/slog or glog/driver/zap to register"
```

升级时**必须** blank import 对应驱动，否则 `glog.InitLogger` / `glog.GetDefaultLogger` 报错：

```go
import _ "github.com/morehao/golib/glog/driver/zap"   // 默认 zap（推荐）
// 或
import _ "github.com/morehao/golib/glog/driver/slog"  // slog（配置需显式设 logger_type: slog）
```

- `InitLogger(cfg *LogConfig, ...)` 接口不变，`LogConfig` 新增 `LoggerType` 字段（yaml 可配 `logger_type`）。
- **陷阱**：`cmd` 入口 blank import 只覆盖应用进程；**测试初始化的路径（如 testsetup / testkit）也必须 blank import**，否则测试跑 `glog.InitLogger` 时 panic。

### 2. glog caller 定位语义重构（重点）

glog 的 `WithCallerSkip` 语义已彻底重写，以保证不同 driver（zap / slog）与不同调用方式（包级函数 or 直接调 Logger 方法）下，相同的 skip 都定位到同一处业务代码：

- **删除** `glog.CallerFrame(...)`（此前基于运行时查帧定位调用点的 API）。
- **新增** `glog.CallerOffsetLogger` 接口，内置驱动实现之：
  ```go
  type CallerOffsetLogger interface {
      LogDepth(ctx context.Context, level Level, msg string, kvs []any, extra int)
  }
  ```
- **包级日志函数**（`glog.Debugf` / `glog.Infow` / ...）不再调用 `Logger` 接口方法，而是改调 `LogDepth(..., pkgEntryFrame=1)`（`pkgEntryFrame` 为包级函数相对"直接调 Logger 方法"多出的固定帧数）。**第三方自定义 driver 未实现 `CallerOffsetLogger` 时**，包级调用退回 `logEntryFallback`，只影响 caller 偏一帧。
- **`WithCallerSkip` 新语义**：skip 表示相对"调用 glog API 的那一帧"（包级函数或 Logger 方法）再向上额外跳过的帧数。驱动内部封装深度与包级入口帧已由 `glog` 固定常量抵消（driver base：zap=2、slog=3），因此该值**与 driver 无关**。
- **`glog.GetDefaultLogger` 不再传入默认 skip**（常量 `DefaultLogCallerSkip` 已删除），默认 getter 直接 `newLogger(GetDefaultLogConfig())`。
- **默认 `LoggerType` 为 zap**：`GetDefaultLogConfig()` 与 `newLogger` 兜底均返回 `LoggerTypeZap`。

#### db 各层 callerSkip 默认值校准

新语义下，各数据库封装层在业务直接调用 db 方法时的 default callerSkip 已重校准：

| 包 | 旧默认 | 新默认 |
|----|--------|--------|
| `dbgorm` | 8 | **3** |
| `dbredis` | 8 | **4** |
| `dbes` | 9 | **6** |

若业务在 db 调用前又套了额外封装层，才需用对应包的 `WithCallerSkip` 微调；业务直接调用时**建议不传**，直接使用校准默认。

- 新增 `glog.CloneLogConfig(cfg)`：返回配置的浅拷贝（`Writers`、`ExtraKeys` 独立切片）。`dbgorm`/`dbredis`/`dbes` 的 `New` 已改用 `CloneLogConfig(glog.GetLoggerConfig())` 跟随全局 logger 配置。
- `glog.Logger` 接口本身**未变**（含 `Debug/Debugf/.../With/Close/GetConfig`）。

### 3. dbgorm 注册机制

dbgorm 改为通过 driver 子包的 `init()` 注册 `DialectorFactory`，`New` 依据 URL 前缀匹配已注册的 dialector：

```go
func Register(name string, factory DialectorFactory)  // DialectorFactory: Name / MatchURL / Dialector / ParseURL

// 未注册匹配驱动报错：
// "no registered dialector matches url, make sure to import the driver (e.g. _ \".../dbaccess/dbgorm/driver/mysql\")"
```

升级时**必须** blank import 对应数据库驱动（例如 MySQL）：

```go
import _ "github.com/morehao/golib/dbaccess/dbgorm/driver/mysql"
```

## 四、本仓库升级记录（ark-go-starter）

ark-go-starter 本次迁移涉及的文件分类：

- **路径迁移**：`biz/genericdao` → `dbaccess/gormdao`、`biz/gconstant` → `golib/gconstant`。
- **类型改名**：`dbgorm.GormConfig` → `dbgorm.Config`；`ginserver.Version{Name}` → `ginserver.VersionGroup{Version}`。
- **符号迁移**：`genericdao.DBErrorMsgMap` → `gconstant.DBErrorMsgMap`；`gconstant.ApiVersionV1` → `ginserver.ApiVersionV1`。
- **新增 blank import**：`glog/driver/zap`（cmd 两处与 testsetup）、`dbgorm/driver/mysql`（dbclient）。
- **glog 默认驱动切换**：默认 `LoggerType` 由 slog 改为 zap，cmd / testsetup 的 blank import 由 `driver/slog` 改为 `driver/zap`，config.yaml / config.prod.yaml 各日志块补齐 `logger_type: zap`。
- **callerSkip 化繁为简**：移除 `pkg/dbclient` 中 `dbgorm.WithCallerSkip(3)` 与 `dbredis.WithCallerSkip(9)` 的显式覆盖，改为依赖 golib 校准默认（gorm=3 / redis=4 / es=6）。
- **glog 配置格式迁移**：`Writer` 单字段 → `Writers` 切片，`Dir` 等字段移入 `WriterConfig`，涉及 `apps/demo/config/config.yaml`、`apps/demo/config/config.prod.yaml`、`apps/ragforge/config/config.yaml`。

### 附带修复（非迁移引起）

- `pkg/code/ragforge.go` 与 `apikey.go` 错误码在 `101101-101108` 段重叠导致的 code 包 init panic，已把 ragforge 段整体平移至 `101300-101352`。
- `httpbingo` 测试依赖全局 `config.Conf` 未初始化，已在测试内 `config.LoadConfig` 修复。
- 清理了一批 pre-existing 的 golangci-lint 问题（unused 死代码、errcheck、staticcheck、grpc.Dial 弃用等）。

## 五、v1.32.13 → v1.32.16 升级记录

升级目标：`github.com/morehao/golib` v1.32.13 → **v1.32.16**（当时最新）。`gocli` 仍为 v1.32.6（已是最新），golib 自身 `go.mod` 未变，**未引入新的传递依赖**。

### 5.1 破坏性 / 契约变更

#### storage / filestore

- `storage.Config`：删除 `MaxRetries`、`Timeout`、`ExtraOptions`（全仓零消费方），新增 `Retry RetryConfig`（`MaxAttempts`，语义是"尝试次数"而非"重试次数"）与 `MultipartTTL`（local driver 分片会话存活时间，0=默认 24h，负值=关闭回收）。
- `storage.Storage` 方法改名：`CreateMultipartUpload`→`CreateMultipart`、`AbortMultipartUpload`→`AbortMultipart`、`CompleteMultipartUpload`→`CompleteMultipart`。
- `storage.CompletedPart` → `storage.PartInfo`（`PartNumber` 由 `int` 改为 `int32`，`ETag` 不再带引号）。
- `storage.PathBuilder` 不再负责对外 URL：`PublicURL` / `ParsePublicURL` 删除，新增 `URI()`；`WithBucket`、`WithIfNotExistsS3Opt`、`URLStyle` 一并删除。
- 新增能力：`Caps` / `Limits` / `ProviderProfile`、`OpError` + `KindOf` / `IsRetryable`、预签名 token（`EncodePresignToken` / `DecodePresignToken`）、`ListParts`、`ValidateParts` / `ValidatePartCount`、`DeleteObjectsChunked`、`MultipartCleaner`（`CleanupExpiredMultipart`）。
- `filestore.RecordUpload` / `RecordUploadRequest` 删除，统一走 `UploadAndRecord`；新增 `WithMaxUploadBytes`（默认 5GiB）、`ListParts`、`HandlePresignedUploadPart`、`PathBuilder`。

#### ginupload（HTTP 契约）

- `POST /files` 现在**必须**带 `content_hash`；当其形如 SHA256 时服务端会用实测哈希校验，不一致返回 `filestore: content hash mismatch`。
- 对象 key 完全由服务端生成，客户端不能再通过 `storage_path` 指定落点。
- 分片预签名响应新增 `method` 与 `headers`：客户端必须按 `Method + URL + Headers` 原样发起请求，漏发被签名覆盖的头会得到 `SignatureDoesNotMatch`。
- `CompleteMultipartUpload` 会校验合并后 size 与声明一致（`filestore: size mismatch`）。
- 新增 `GET /files/:id/parts`、`GET /files/multipart/:fileID/parts`；上传体积上限由 `filestore.WithMaxUploadBytes` 控制。

#### 其它包

- `gincontext`：新增 `SetAppError` / `GetAppError` / `FailWithStatus`；`Fail` 现在把应用错误码/消息写入 context，access log 的 `app.error.code` 不再恒为 0。
- `glog`：`GetLoggerConfig()` 未初始化时回退默认配置（不再返回 nil）；`AppendExtraKeys(nil, ...)` 不再 panic。
- `gconstant`：新增 `KeyHttpRequestBodyTruncated` / `KeyHttpResponseBodyTruncated`。
- `dbgorm`：新增 `dbgorm/driver/sqlite` dialector 子包。
- `dbgorm` / `dbredis` / `dbes` / `gormdao` / `ginserver` / `gobject` / `testkit` / `gtrace` / `ghttp` / `gutil` / `gerror`：**无 API 变更**。

### 5.2 本仓库适配点

- **Go 代码零改动**：`pkg` 与 `apps/demo` 均无需修改即可编译通过（`go build` / `go vet` 干净）。仅 `go.mod` + `go.sum` + `go.work.sum` 同步版本。
- **`base_url` 必须补 `/objects` 段**（`config.yaml`、`config.prod.yaml`）：ginupload 的对象直传路由是 `/v1/{app}/objects/:bucket/*key`，而 local driver 按 `base_url + "/" + bucket + "/" + key` 拼预签名 URL。原先的 `http://127.0.0.1:8099/v1/demo` 签出的是 404 地址，分片预签名 PUT 必然失败；正确值为 `http://127.0.0.1:8099/v1/demo/objects`。
- **`config.prod.yaml` 补齐 `file_storage`**：`Routers()` 无条件调用 `initFileStore()`，缺该段时 `storage.New("")` 报 `Driver is required` 并 panic。Dockerfile 用 `config.prod.yaml` 作为 `/app/config.yaml`，故 `make docker-run APP=demo` 此前启动即崩（pre-existing，与本次升级无关）。

### 5.3 环境侧遗留（需人工确认，非代码问题）

- 本地 MySQL `demo` 库的 `core_file` / `core_file_upload` 的 `id` 列仍是旧版 `bigint unsigned AUTO_INCREMENT`，而模型为 `varchar(36)`（`gormdao.StringID`，UUID v7）。**GORM AutoMigrate 不会修改已存在的主键列类型**，因此上传报 `Error 1265: Data truncated for column 'id'`。处理方式：重命名旧表让 AutoMigrate 重建（本次已把两张表重命名为 `core_file_bak_20260915` / `core_file_upload_bak_20260915`），或在新建库上直接启动。
  - 全新建库验证：AutoMigrate 会正确建出 `id varchar(36)`，完整链路（直传、去重、详情、serve、预签名 GET、分片预签名 PUT + list parts + complete）实测通过。
  - 另有不属于本应用的遗留表 `demo.core_file_verify`（同样 `bigint` 主键），未处理。
- 本地 Elasticsearch（127.0.0.1:9200）未启动，`pkg/dbclient` 的 `TestDbcheckVerify/Elasticsearch` 与 `/v1/demo/health` 的 ES 项会失败，属既有环境依赖。

## 六、v1.32.16 → v1.32.23 升级记录

升级目标：`github.com/morehao/golib` v1.32.16 → **v1.32.23**（当前最新）。`gocli` 不涉及。**本仓库 Go 代码零改动**：`go build` / `go vet` / `go test -run '^$' ./...`（测试二进制编译+链接）/ `go mod verify` 全部通过。

### 6.1 依赖图变化（golib 自身 go.mod）

| 变化 | 说明 |
|------|------|
| 移除 `gorm.io/driver/sqlite` + `github.com/mattn/go-sqlite3` | sqlite 驱动由 cgo 实现换为纯 Go 实现 |
| 新增 `github.com/ncruces/go-sqlite3`、`.../gormlite`（及 `-wasm/v2`、`julianday`） | 纯 Go（wasm）sqlite 驱动，见 golib `docs/sqlite-pure-go-migration.md` |
| 新增 `github.com/cloudwego/eino`、`eino-ext/components/model/openai` | 支撑新包 `golib/gllm` |
| 新增若干 eino 传递依赖（gonja / go-openai / json-patch / logrus 等） | 只体现在 go.sum；本仓库未引用 gllm，不进 go.mod |

> 本仓库两个模块的 `go.mod` **indirect 列表无需新增**（已用「临时 require+replace 后跑 tidy」的方式核对：tidy 不会为 golib 新依赖补充任何 indirect 项）；`go.work.sum` 未变化；`apps/demo`、`pkg` 的 `go.sum` 仅新增上述模块的校验和。

### 6.2 契约变更

#### protocol/ghttp：CallOption 化 + 响应体缓冲上限

| 变更 | 影响 |
|------|------|
| 所有整包方法（`Get`/`Post`/`Put`/`Patch`/`Delete` 及 `*JSON`、`GetStream`/`PostStream`）末尾新增可变参数 `opts ...CallOption` | **向后兼容**，本仓库 `client/httpbingo` 的 4 参调用原样编译 |
| 新增 `CallOption` 与 `WithStream()`、`WithMaxResponseBytes(n)` | 单次调用可选流式返回、或覆盖缓冲上限 |
| 新增 `Client.MaxResponseBytes` 与配置项 `max_response_bytes` | 默认 0 = 不限制，与旧行为一致（**本仓库无需改配置**） |
| 新增 `ErrResponseTooLarge`、`ErrNotBuffered`，`Result` 新增 `Read`/`Close`/`Buffer`/`Streaming` | 流式消费的新入口；缓冲路径超限时报错而非静默截断 |
| `GetStream`/`PostStream`/`StreamResult`/`StreamResult.ToResult` 标记 Deprecated | 仍可用；`StreamResult` 内嵌 `*Result`，`IsSuccess`/`IsError` 由方法提升保留 |
| `StreamResult.ToResult()` 语义 = `Result.Buffer()` | 同样受 `MaxResponseBytes` 约束（默认不限制时与旧行为等价） |

#### filestore

- `New` 新增 `db == nil` 校验：返回 error，而不是继续走到 `AutoMigrate`。
- 新增 `Migrate(db)`、`SchemaModels()`、`WithoutAutoMigrate()`：可关闭 `New` 的隐式建表，改为外部 DDL 流程（共库 / 运行账号无 DDL 权限场景）。
- `Init(db, st, bucket, opts...)` 签名与幂等语义不变（内部失败仍 panic），本仓库 `app.go` 调用点无需改动。

#### gormplugin（本仓库未直接使用）

- 新增 `ScopeResolver`（`(value, inject, declared)` 三元组）、`MissingScope` 回调、`ErrEmptyScopeValue`。
- `Resolver` 与 `ExtractFunc` **互斥**（同时提供时 `New` 返回 error）；`inject=true` 但值为空时 fail-closed 拒绝本次 SQL，不再静默生成不成立的过滤条件。
- 本仓库未 import `dbaccess/gormplugin`（`pkg/dbclient` 只用 `dbgorm`），不受影响。

#### gcontext / gincontext（纯新增，无破坏）

- `gcontext`：`TenantScope` / `TenantScopeKind`、`WithTenantScope`、`TenantScopeFrom`、`TenantScopeFilter`、`CurrentScope` / `ExplicitScope` / `AllScope`。
- `gincontext`：`SetTenantScope`、`WithRequestValue`、`AsyncContext` / `AsyncContextWithTimeout`。
- 既有 `Success` / `Fail` / `FailWithStatus` / `SetAppError` 未变，本仓库无需适配。

#### 其它包

- `glog`：修复 `Infow`/`Errorw` 等传入 `glog.KV(...)` 时的字段展开（zap 侧输出 `!badKeyN`、slog 侧输出 `!BADKEY` 且步进错误），字段名不再丢失、字段脱敏 Hook 也能看到它。**纯 bugfix，无 API 变更**。
- `gconstant`：新增 LLM 错误码 `120000-120008` 与 `LLMErrorMsgMap`；本仓库 `pkg/code` 只注册 `DBErrorMsgMap` / `SystemErrorMsgMap` / `AuthErrorMsgMap`（未注册 LLM Map），且自有错误码位于 `100100-101216` 段，无冲突。
- `storage`：新增 `DriverKodo`（`kodo`）与 `storage/driver/kodo`；`storage.Config` 字段未变。
- `protocol`：`HttpClientConfig` 新增 `MaxResponseBytes`（可选）。
- 新增包：`gllm`、`dict`、`internal/ddlgen`、`configkv/migrate.go` + `option.go`；本仓库均未引用。
- `dbgorm` / `dbredis` / `dbes` / `gormdao` / `ginserver` / `ginupload` / `gobject` / `testkit` / `gtrace` / `gutil` / `gerror`：**无 API 变更**（ginupload、dbredis、gormdao 等仅有测试文件变化）。

### 6.3 本仓库适配点

- **Go 代码零改动**：`pkg` 与 `apps/demo` 均无需修改即可编译通过（`go build` / `go vet` 干净）。
- 仅同步 `backend/apps/demo/go.mod`、`backend/pkg/go.mod` 的 golib 版本行，以及两个 `go.sum`；`go.work.sum` 无变化。
- 未启用本轮新增的可选能力（`max_response_bytes`、`WithoutAutoMigrate`、流式 `CallOption`），运行行为与 v1.32.16 一致。
- `apps/demo/go.sum` 因下述 tidy 限制未做收敛，`go get` 补入的若干 `模块/go.mod` 校验和均为依赖图内模块，合法且已通过 `go mod verify`。

### 6.4 验证方式与实测结果

本地无 MySQL，故改用本机 Docker 里的 PostgreSQL 18（127.0.0.1:5432）实测：新建隔离库 `demo_golib_upgrade_check`（不触碰既有 `demo` 库），临时把 `apps/demo/config/config.yaml` 的 `db_configs[0].url` 换成 `postgres://postgres:***@127.0.0.1:5432/demo_golib_upgrade_check?sslmode=disable&TimeZone=Asia/Shanghai`，跑完测试后已 `git checkout` 还原该文件。

| 用例 | 结果 |
|------|------|
| `demo/client/httpbingo` `TestGet` | **通过**（真实走通 `ghttp.GetJSON`，验证 CallOption 化后调用点无回归） |
| `pkg/dbclient` `TestDbcheckVerify/{MySQL(实际连 PG),Redis}` | **通过**（`SELECT 1`、`SET/GET/DEL` 均正常） |
| `pkg/dbclient` `TestDbcheckVerify/Elasticsearch` | 失败：`dial tcp 127.0.0.1:9200: connect: connection refused`（ES 未启动，既有环境依赖） |
| `demo/internal/service/svcuser` `TestUserList` | 失败：PG 语法错误，见下方 pre-existing 缺陷 |

另：`go build` / `go vet` / `go test -run '^$' ./...`（测试二进制编译+链接）/ `go mod verify` 全部通过。

### 6.5 环境侧遗留（pre-existing，与本次升级无关）

- **demo 在 PostgreSQL 上不可用（保留字表名）**：`user` 是 PostgreSQL 保留字，而 golib `gormdao` 会把表名**不加引号**地拼进条件字符串——`dao.go:85`/`170` 的 `fmt.Sprintf("%s.deleted_at IS NULL", d.TableName)`、`cond.go:64-76` 的 `%s.id` / `%s.created_at`、`cond.go:102` 的 `%s.%s`——生成的 `user.deleted_at IS NULL` 在**解析阶段**即失败：`ERROR: syntax error at or near "." (SQLSTATE 42601)`。仓库侧 `apps/demo/dao/user.go` 的 `UserCond` 用 `tableName+".company_id = ?"` 拼条件，是同一问题的另一处。**已用 v1.32.16（HEAD）+ 同一 PG 库复现完全相同的报错**。处理方式见第七节。
- 本地 **MySQL（127.0.0.1:3306）未启动**，MySQL 路径本轮未实测（自第七节起本项目以 PostgreSQL 为样板库，该限制不再影响默认配置）。
- **pre-existing**：workspace 模式下 `apps/demo` 的 `go mod tidy` 无法解析 go.work 中的 `pkg` 模块，报 `module github.com/morehao/ark-go-starter@latest found (...), but does not contain package .../pkg/dbclient`，因此 `make deps` / `make tidy` 会停在该模块（`backend/pkg` 的 tidy 正常）。该问题在 HEAD 上同样复现；若后续需要，可在 `apps/demo/go.mod` 中补 `require` + `replace` 指向 `../../pkg` 以恢复 tidy。

## 七、样板库切换为 PostgreSQL（v1.32.23 之后的配套调整）

本项目自本次起以 **PostgreSQL 为样板库**：默认配置、DDL、健康检查、文档均以 PG 为准；MySQL 驱动保留注册，改 `db_configs.dsn` 前缀即可切回。

### 7.1 变更点

| 位置 | 变更 |
|------|------|
| `backend/apps/demo/config/config.yaml`、`config.prod.yaml` | `db_configs[0].url` → `postgres://postgres:...@127.0.0.1:5432/demo?sslmode=disable&TimeZone=Asia/Shanghai` |
| `backend/apps/demo/config/code_gen.yaml` | `database_dsn` → PostgreSQL（gocli 代码生成用），MySQL 示例降为注释 |
| `backend/scripts/sql/table_init.sql` | 由 MySQL DDL 改写为 PostgreSQL DDL（`"user"`、`user_login_log`、索引、表注释） |
| `backend/apps/demo/dao/user.go` | 曾把传给 `gormdao.NewDao` 的表名换成预引号常量（`BuildCondition` 保持模板原样），见 7.2 与 8.2；**该权宜做法已在第十节（v1.32.26）撤销** |
| `backend/pkg/dbclient/gorm.go` | 错误文案去 MySQL 硬编码（`db config is empty` / `init db failed`）；`driver/mysql` 的 blank import 保留 |
| `dtohealth.DbCheckResp` / `svchealth` | 健康检查字段 `mysql` → `postgres`；swagger 已用 `make swag APP=demo` 重新生成（diff 仅此一行） |
| `README.md` / `README.zh.md` / `AGENTS.md` / `apps/demo/README.md` / `pkg/testsetup/README.md` | MySQL 描述改为 PostgreSQL；健康检查响应示例改为 `postgres` |

### 7.2 必须知道的上游限制：gormdao 的裸表名拼接

golib `dbaccess/gormdao` 共有 8 处把表名直接字符串拼接进条件：

| 位置 | 拼接 |
|------|------|
| `gormdao/dao.go:85`、`170` | `fmt.Sprintf("%s.deleted_at IS NULL", d.TableName)` |
| `gormdao/cond.go:64`、`68` | `%s.id = ?`、`%s.id IN (?)` |
| `gormdao/cond.go:72`、`76` | `%s.created_at >= ?`、`%s.created_at <= ?` |
| `gormdao/cond.go:102` | `%s.%s`（OrConditions） |

表名落在 PostgreSQL 保留字上时（demo 的 `user`），生成的 `user.deleted_at IS NULL` 会在解析阶段直接失败（`SQLSTATE 42601`）。这与 golib 版本无关（v1.32.16 / v1.32.23 表现相同），且仓库侧 gocli 风格的条件（`tableName+".company_id = ?"`）有同样问题。

**当时的做法（保留至今）**：给 `gormdao.NewDao` 传已加双引号的表名。

```go
// apps/demo/dao/user.go
const tableNameUserQuoted = `"` + model.TableNameUser + `"`

gormdao.NewDao[model.UserEntity, model.UserEntityList, uint](tableNameUserQuoted, "UserDao", dbclient.DemoDB)
```

之所以一处即可覆盖：上述所有拼接都复用同一个 `tableName` 字符串（仓库侧同理），因此引号会出现在每条 `WHERE` 上；`BuildCondition` 的模板写法因此可以原样保留。
**代价**：引号与方言绑定（PostgreSQL 双引号 / MySQL 反引号）。

**上游修复**：**v1.32.24** 起 golib 内部（软删过滤、主键/时间条件、排序、OrConditions）已全部改用 `clause.Column` 引用标识符，不再拼裸表名；但仓库侧若沿用模板的拼接写法，表名本身仍需是已引用的形式，故本仓库继续使用该常量，理由与备选方案见 8.2。

### 7.3 验证结果

- **DDL**：在新建空库上以 `psql -v ON_ERROR_STOP=1 -f backend/scripts/sql/table_init.sql` 执行通过，`"user"`、`user_login_log` 两表及索引、注释创建正确。
- **Go 测试**（对由该 DDL 建表的新库）：`demo/client/httpbingo TestGet`、`demo/internal/service/svcuser TestUserList`（原 PG 失败用例）均通过；`pkg/dbclient TestDbcheckVerify` 的 Postgres/Redis 子用例通过，`Elasticsearch` 子用例仍失败（本地 9200 未启动，环境依赖）。
- **HTTP 全链路冒烟**（`cd backend/apps/demo/cmd && go run .`）：
  - `GET /v1/demo/health` → `{"postgres":"ok","redis":"ok","es":"<connection refused>"}`
  - `POST /v1/demo/users` → `userID:1`；`GET /v1/demo/users?companyID=7` 命中 `"user".company_id = ?`；`GET /v1/demo/users/1`、`PUT /v1/demo/users/1`、`DELETE /v1/demo/users/1` 均成功；删除后详情返回 `[100505] 用户管理不存在`（软删过滤生效）。
- **Swagger**：`make swag APP=demo` 重新生成后仅 `"mysql"` → `"postgres"` 一行差异。

> 本地遗留：`demo` 库当前只有历史遗留空表（`core_config`、`core_file_verify`、`pg_audit_log`、`pg_int64_user`），尚无 `"user"` 表；按上面命令执行一次 DDL 即可（`core_file` / `core_file_upload` 由 filestore 启动时 AutoMigrate 创建）。

## 八、v1.32.23 → v1.32.24 升级记录（保留字问题的上游修复，**已在 v1.32.25 回滚**）

> ⚠️ 本节记录的 gormdao 引用改动已在 **v1.32.25 被回滚**（`clause.Column`、`OrderByFields` 一并撤销）。
> 当前仓库的实际做法与结论以**第九节**为准，本节仅作历史留档。

升级目标：v1.32.23 → **v1.32.24**（2026-10-16 发布）。该版本**非测试代码只动了 gormdao**，正是第七节所述保留字问题的上游根治。

### 8.1 golib 侧变更

| 文件 | 变更 |
|------|------|
| `dbaccess/gormdao/dao.go` | `fmt.Sprintf("%s.deleted_at IS NULL", ...)` → 新增 `deletedAtIsNull()`：`clause.Eq{Column: clause.Column{Table: tableName, Name: "deleted_at"}, Value: nil}`（`deletedScope` 与 `GetByID` 共用）；文档注明 `user`、`order` 等保留字表名已安全 |
| `dbaccess/gormdao/cond.go` | `%s.id = ?` / `%s.id IN (?)` / `%s.created_at >= ?` / `%s.created_at <= ?` → `clause.Eq` / `clause.IN` / `clause.Gte` / `clause.Lte` + `clause.Column`；`OrConditions` 的表名前缀改为 `db.Statement.Quote(tableName)` 按方言引用；新增结构化排序 `OrderByField` 与 `BaseCond.OrderByFields` |
| `internal/testutil/dsn.go` | 新增默认 DSN 常量（内部测试用） |
| 其余 | 仅 `_test.go`（含新增 `gormdao/reserved_test.go`：保留字表名的 dry-run 与 PG 实测） |

**兼容性**：无删除、无签名变更，`OrderByFields` 为新增字段。一个契约变化：`OrCondGroup.Query` 现在是「**表名前缀由 golib 引用，`Query` 内部按原样拼入**」，所以列名本身是保留字时要自己写成 `"order" = ?`；`OrderField` 保持原始片段语义（不做引用），需要引用时用 `OrderByFields`。

### 8.2 本仓库调整

1. `backend/apps/demo/dao/user.go`：**`BuildCondition` 保持 gocli 模板原样不动**（仍是 `db.Where(tableName+".company_id = ?", ...)`），只在 `NewUserDao` 处把传给 `gormdao.NewDao` 的表名换成**预引号常量**（v1.32.25 之后该常量统一放在 `model/table.go`，见第九节）：

   ```go
   gormdao.NewDao[model.UserEntity, model.UserEntityList, uint](model.TableNameUserQuoted, "UserDao", dbclient.DemoDB)
   ```

   原理：golib 把 `NewDao` 收到的表名原样交给 `BuildCondition`（也用于 `Table()`），所以模板拼接出来就是 `"user".company_id`，PG 合法。这样**调用点写法零改动**，gocli 模板也无需改（只有表名恰好是 PG 保留字时才需要这个常量）。
2. `backend/go.work.sum` 随升级由 `go work sync` 重算（补入 golib 新依赖的校验和，移除已下沉到各模块 `go.sum` 的条目）。

#### 8.2.1 为什么不改条件写法（以及备选方案）

改条件写法的确有几种写法能让调用层不依赖 `gorm.io/gorm/clause`。实测在 postgres 方言下渲染的 SQL（`db.Table("user")`，`1` 为示例值）：

| 写法 | 渲染结果 | 结论 |
|------|----------|------|
| `Where(tableName+".company_id = ?", 1)`（**本仓库采用**，配预引号表名） | `WHERE "user".company_id = 1` | ✅ 调用点零改动 |
| `Where("company_id = ?", 1)`（裸列名，golib 测试里的建议） | `WHERE company_id = 1` | 可用，但列名为保留字（`order`）时报 `42601`，且丢表名前缀 |
| `Where(map[string]any{"company_id": 1})` | `WHERE "user"."company_id" = 1` | ✅ 表名+列名都受引用保护（备选） |
| `Where(&model.UserEntity{CompanyID: 1})` | `WHERE "user"."company_id" = 1` | ✅ 但会跳过零值字段，表达能力受限 |
| `Where("order = ?", 1)` | `WHERE order = 1` | ❌ `SQLSTATE 42601` |
| `Where(map[string]any{"order": 1})` | `WHERE "user"."order" = 1` | ✅ 列名同样受保护 |

**结论**：想「调用点一字不改」就用预引号表名；想「跨方言同一份代码」就改条件写法（map）或把表名改成非保留字。当前选择前者。

预引号表名的代价与边界：

- 引号与方言绑定，**MySQL 下需换成反引号**（`"user"` 在 MySQL 会被当字符串，`FROM "user"` 报错）。若要在保留调用点写法的同时兼容双方言，需要在 `dbclient` 增加一个「按已注册 dialect 引用标识符」的小工具，再把结果传给 `NewDao`。
- 预引号不会与 golib 内部的 `clause.Column` 二次引用——golib v1.32.24 用的是同一个表名字符串，实测渲染为：

  ```
  SELECT count(*) FROM "user" WHERE "user"."deleted_at" IS NULL AND "user".company_id = 7 AND "user"."deleted_at" IS NULL
  ```

  即：`FROM "user"`（GORM 自己引用）、`"user"."deleted_at"`（golib 的 clause 条件）、`"user".company_id`（模板拼接）三者一致，无 `"""user"""` 之类的重复引用。

### 8.3 验证（PostgreSQL，表名仍是保留字 `user`）

- **Go 测试**：`demo/client/httpbingo TestGet`、`demo/internal/service/svcuser TestUserList` 通过；`pkg/dbclient` 仅 `Elasticsearch` 子用例失败（本地 9200 未启动）。
- **HTTP 全链路**：`POST /v1/demo/users`、列表、详情、`PUT`、`DELETE` 全部成功，删除后详情返回 `[100505] 用户管理不存在`。
- **直连 DAO 遍历全部条件**（临时用例，跑完已删除）：`company_id`、`department_id`、`name`、`created_by`、`updated_by`、`deleted_by`（模板拼接条件 + 预引号表名）与主键、`created_at` 范围、`OrderByFields`、`OrConditions`（golib 侧 clause 条件）以及 `GetByID`、不匹配用例、软删后查空，全部符合预期。
- **实测 SQL**：所有标识符均按方言引用，不再出现裸表名：
  ```
  SELECT count(*) FROM "user" WHERE "user"."deleted_at" IS NULL AND "user".company_id = 7 AND "user"."deleted_at" IS NULL
  SELECT * FROM "user" WHERE "user"."deleted_at" IS NULL AND "user"."deleted_at" IS NULL ORDER BY "user"."id" DESC
  ```

### 8.4 gocli 模板：无需改动（仅保留字表名才需要额外一行）

gocli（v1.32.6）的 DAO 模板仍是 `db.Where(tableName+".xxx = ?", ...)` 这一条，本仓库**保持了它的原样**，因此：

- 表名不含 PostgreSQL 保留字（绝大多数情况）：模板产物直接可用，**不需要任何改动**；
- 表名恰好是保留字（`user`、`order`、`group`…）：在 `NewXxxDao` 处把表名换成预引号常量即可（见 8.2），`BuildCondition` 依旧不用改。

若希望「生成的代码在任意表名下开箱可用」，可选做法（按代价从低到高）：

1. 模板里给出注释提示：保留字表名需传预引号表名；
2. 模板改为 map 形式 `db.Where(map[string]any{"{{.ColumnName}}": c.{{.FieldName}}})` —— 列名与表名都受引用保护，但改变了既有调用写法；
3. `NewXxxDao` 的表名参数改为按 dialect 引用后再传入 —— 需在 `dbclient` 增加一个小工具函数。

## 九、v1.32.24 → v1.32.25：gormdao 回滚 + 保留字表名的最终处理方式

> ⚠️ 本节的「预引号表名」做法**已被 v1.32.26 取代**（引用能力重新落地，仓库不再需要自己加引号）。
> 第十节是当前做法与结论，本节仅作历史留档。

升级目标：v1.32.24 → **v1.32.25**（2026-10-16 发布）。第八节的引用改动被撤销，改回字符串拼接，并在注释里**明确要求调用方在 `NewDao` 传入已按方言引用的表名**。

### 9.1 golib 侧变更（v1.32.25）

| 文件 | 变更 |
|------|------|
| `dbaccess/gormdao/dao.go` | `deletedAtIsNull()` 删除，恢复 `db.Where(fmt.Sprintf("%s.deleted_at IS NULL", d.TableName))`；注释改为：「追加的过滤条件与 BaseCond 生成的条件都**不做标识符引用**（只做字符串拼接）：表名撞保留字时需由调用方在 `NewDao` 传入已按方言引用的表名（PostgreSQL `"user"`、MySQL `` `user` ``）或 schema 限定名」 |
| `dbaccess/gormdao/cond.go` | `clause.Eq/IN/Gte/Lte` 恢复为 `fmt.Sprintf("%s.id = ?")` 等；`quoteIdent()` 与 `buildOrClause` 的引用逻辑撤销；**`OrderByField` / `BaseCond.OrderByFields` 一并移除**（本仓库未使用）；`OrCondGroup.Query` 恢复为「表名与片段都原样拼入，列名为保留字时调用方自己写 `"order" = ?`」 |

**兼容性**：本仓库 Go 代码不受影响（未使用 `OrderByFields`），编译即通过。

### 9.2 本仓库做法：表名常量拆到 `model/table.go`

按「表名相关的事在声明表名的地方处理」的原则，`backend/apps/demo/model/table.go` 声明两个常量：

```go
const (
	// 物理表名，Entity.TableName() 返回它 —— 必须不带引号（理由见 9.3）
	TableNameUser = "user"

	// 预先按方言引用后的表名，专供 gormdao.NewDao 使用
	TableNameUserQuoted = `"` + TableNameUser + `"`
)
```

`dao/user.go` 只有 `NewDao` 的入参变化，`BuildCondition` 与调用点保持 gocli 模板原样：

```go
gormdao.NewDao[model.UserEntity, model.UserEntityList, uint](model.TableNameUserQuoted, "UserDao", dbclient.DemoDB)
```

原理：gormdao 把 `NewDao` 收到的表名原样用于 `Table()` 与条件拼接，所以传「已引用」的名字后，模板拼出来就是 `"user".company_id`，在 PG 下合法。

### 9.3 为什么引号不能直接写进 `TableNameUser`

`TableName()` 的返回值会被 GORM 的 Migrator 系列 API 当作**字符串值**去比对表名。实测（PG，`demo_ddl_check` 库，`"user"` 表已存在）：

| 调用 | 结果 |
|------|------|
| `Migrator().HasTable("user")` | **true** |
| ``Migrator().HasTable(`"user"`)`` | **false** |
| `db.Table(`"user"`).Count(&n)` | 正常（查询路径不受影响，`FROM "user"`） |

即：查询路径能容忍带引号的表名，但 `HasTable` 会误判「表不存在」，进而让 `AutoMigrate` 重复建表。所以模型侧保持裸表名，只在 DAO 侧使用引用形式。

### 9.4 验证（PostgreSQL，表名 `user` 为保留字）

- **直连 DAO 全条件遍历**（临时用例，跑完已删除）：模板拼接的 6 个字段条件 + golib 的 `%s.id` / `%s.created_at` / `%s.%s`（OrConditions）+ `GetByID` + 软删后查空，全部符合预期。
- **实测 SQL**：表名各处均为已引用形式，无裸表名：
  ```
  SELECT count(*) FROM "user" WHERE "user".deleted_at IS NULL AND "user".company_id = 7 AND "user"."deleted_at" IS NULL
  SELECT count(*) FROM "user" WHERE "user".deleted_at IS NULL AND ("user".name = 'v13225') AND "user"."deleted_at" IS NULL
  ```
- **Go 测试**：`httpbingo TestGet`、`svcuser TestUserList` 通过；`pkg/dbclient` 仅 ES 子用例失败（本地 9200 未启动）。

### 9.5 代价与备选

- **代价**：引号与方言绑定 —— 当前值 `"user"` 只适用于 PostgreSQL，MySQL 需改成反引号 `` `user` ``。这与「本项目以 PG 为样板库」一致。
- **备选一（schema 限定名）**：golib 注释提到的另一条路。实测 PG 下 `SELECT count(*) FROM public.user WHERE public.user.deleted_at IS NULL` **可以正常解析**（裸 `user.deleted_at` 报 42601，但带 schema 前缀后不再被当成 `USER` 关键字）。即传 `public.user` 也能免引号解决，代价是硬编码 schema（search_path 变化或换库时不成立）。
- **备选二（跨方言）**：把表名改成非保留字（如 `demo_user`），代码零 hack、PG/MySQL 通吃，代价是改 DDL 与模型常量。
- **备选三（运行时按方言引用）**：在 `dbclient` 里保存已初始化连接的方言，用 `(&gorm.Statement{DB: db}).Quote(name)`（实测 PG 得 `"user"`、MySQL 得 `` `user` ``）在构造 DAO 时生成表名。调用点不变且跨方言，代价是引入全局状态与初始化时序约束（未初始化时会静默退化为裸表名）。

## 十、v1.32.25 → v1.32.26 升级记录：gormdao 重新落地标识符引用

升级目标：v1.32.25 → **v1.32.26**（2026-10-16 发布）。该版本非测试代码只动了 `dbaccess/gormdao`，外加 `configkv` / `dict` / `filestore` / `task/*` 内置 Cond 的同步改写。

### 10.1 golib 侧变更

| 文件 | 变更 |
|------|------|
| `dbaccess/gormdao/doc.go` | 新增包文档：表名/标识符引用契约、`Cond.BuildCondition` 各写法边界（由 `caller_style_test.go` 逐条钉住） |
| `dbaccess/gormdao/cond.go` | 新增 `quoteTable(db, tableName)`（= `db.Statement.Quote(tableName)`，与 FROM 子句逐字节一致，对逻辑名/已引用名/schema 限定名幂等）与 `colRef`；`%s.id = ?` / `%s.id IN (?)` / `%s.created_at >=/<=` 恢复为 `clause.Eq/IN/Gte/Lte` + `clause.Column`；`OrCondGroup` 的**表名前缀**改由库引用（`"user".name = ?`），片段内部仍原样拼入 |
| `dbaccess/gormdao/dao.go` | 软删过滤改 `notDeletedExpr`（`clause.Eq{Column: {Table: tableName, Name: "deleted_at"}, Value: nil}`）；`GetByCond`/`GetListByCond`/`GetPageListByCond`/`CountByCond` 调 `cond.BuildCondition(db, quoteTable(db, d.TableName))` |
| `configkv` / `dict` / `filestore` / `task/gasync` / `task/gcron` | 内置 Cond 的 `tableName+".x = ?"`（或 `fmt.Sprintf`）统一改为 `clause.Eq{Column: clause.Column{Table: tableName, Name: "x"}, ...}` |

**契约**：`NewDao` 传**逻辑表名**即可，不要自己加引号；已引用名（`"user"`）与 schema 限定名（`public.user`）幂等可用。`BuildCondition` 收到的 `tableName` 已经是当前方言下的引用形式：

```go
// 推荐：结构化条件，表名/列名都交给 Dialector 引用
db.Where(clause.Eq{Column: clause.Column{Table: tableName, Name: "status"}, Value: v})
// 也可：tableName 已是引用形式，直接拼前缀；**不要**再手动引用一次（会得到 ""user""）
db.Where(tableName+".company_id = ?", v)
```

**兼容性**：无删除、无签名变更（v1.32.24 引入的 `OrderByFields` 仍不存在）。一处内部收敛：`BuildBaseCondition` 里的 `if cond.IsDelete { db.Unscoped() }` 被移除，统一由 `Dao.deletedScope` 依据 `IncludeDeleted()` 处理。

仍由调用方负责的自由片段只有两处：`BaseCond.OrderField` 与 `OrCondGroup.Query` 的**片段内部**（其中的列名是保留字时要自己写成 `"order" DESC`）。

### 10.2 本仓库适配点

按同级 gocli（分支 `fix/dao-cond-clause-quoting`）的模板改法对齐，**Go 侧改动集中在 DAO 一处**：

1. `backend/apps/demo/dao/user.go`：`BuildCondition` 的 6 处 `tableName+".xxx = ?"` 改为 `clause.Eq{Column: clause.Column{Table: tableName, Name: "xxx"}, Value: ...}`，补 `gorm.io/gorm/clause` import；`NewDao` 的表名由 `model.TableNameUserQuoted` 换回逻辑表名 `model.TableNameUser`。与 gocli 的 `template/ark/apps/demo/dao/user.go.tmpl`、`template/generate/{module,model}/dao.go.tpl` 一致（生成器配套 `addDaoCondImport`：只在确有基本类型条件字段时才补 clause import，避免无字段时生成物 import 未使用）。
2. `backend/apps/demo/model/table.go`：删除 `TableNameUserQuoted`，只留逻辑表名常量；保留「`TableName()` 不能带引号（`Migrator().HasTable` 按字符串值比对，带引号会误判表不存在）」的说明。
3. `backend/scripts/sql/table_init.sql`：头部注释由「Go 侧必须传带引号表名」改为「Go 侧传逻辑表名，由 gormdao 按方言引用」。

依赖侧只动 `apps/demo/go.mod`、`pkg/go.mod` 的版本行与两个 `go.sum`（`go get` + `go work sync`）；`go.work.sum` 不含 golib 条目（两模块 `go.sum` 已覆盖），故无 golib 相关变化。`go build` / `go vet` 干净。

### 10.3 验证（PostgreSQL 18，隔离库）

在新建隔离库 `demo_golib_13226_check` 上实测（用 `backend/scripts/sql/table_init.sql` 建表，含保留字表 `"user"`；跑完已 drop，未触碰既有 `demo` 库），随后又按同一脚本给本地 `demo` 库补建了 `"user"` / `user_login_log`（`core_file` / `core_file_upload` 由 filestore 启动时 AutoMigrate 创建），复跑全套：

| 用例 | 结果 |
|------|------|
| `demo/dao` 临时全条件遍历（模板 6 字段 + `BaseCond.ID/IDs/时间范围/OrConditions` + `GetByID`/`GetByCond` + 软删过滤 + `IsDelete` 查已删） | **通过**（临时用例，跑完已删） |
| `demo/internal/service/svcuser` `TestUserList` | **通过**（上一次升级时该用例因无 `"user"` 表而失败） |
| `demo/client/httpbingo` `TestGet` | **通过** |
| `pkg/dbclient` `TestDbcheckVerify/{Postgres,Redis}` | **通过** |
| `demo` HTTP 全链路冒烟（`go run .`）：`GET /v1/demo/health`、`POST/GET/PUT/DELETE /v1/demo/users` | **通过**（health：`postgres:ok, redis:ok, es:<connection refused>`；列表带 `companyID=7` 条件命中；删除后详情返回 `[100505] 用户管理不存在`） |
| `pkg/dbclient` `TestDbcheckVerify/Elasticsearch` | 失败：`dial tcp 127.0.0.1:9200: connect: connection refused`（ES 未启动，既有环境依赖） |

实测 SQL（标识符全部按方言引用，无裸表名）：

```
SELECT count(*) FROM "user" WHERE "user"."deleted_at" IS NULL AND "user"."company_id" = 7 AND "user"."department_id" = 9 AND "user"."name" = 'v13226' AND "user"."created_by" = 11 AND "user"."updated_by" = 12 AND "user"."deleted_at" IS NULL
SELECT count(*) FROM "user" WHERE "user"."deleted_at" IS NULL AND "user"."id" = 1 AND "user"."id" IN (1,999999) AND "user"."created_at" >= '...' AND "user"."created_at" <= '...' AND ("user".name = 'v13226') AND "user"."company_id" = 7 AND "user"."deleted_at" IS NULL
```

### 10.4 与前几节的关系

第七～九节记录的「预引号表名」是 v1.32.25 及以前的上游限制下的权宜做法，**自 v1.32.26 起不再需要**：`model.TableNameUserQuoted` 已删除，`NewDao` 直接传 `model.TableNameUser`。9.5 的备选方案（schema 限定名、改非保留字表名、运行时按方言引用）随之作废。

> 环境侧现状：本地 `demo` 库已补建 `"user"` / `user_login_log`（`"user"` 是 PG 保留字，脚本内引用均带双引号），因此 `make test APP=demo` 现在可全绿（仅 `pkg/dbclient` 的 Elasticsearch 子用例依赖本机 9200）。重建库时执行 `psql -d demo -f backend/scripts/sql/table_init.sql` 即可。


## 十一、v1.33.0 → v1.34.0 升级记录：configkv 改名 gsetting + gserver 四路由模块

升级目标：`github.com/morehao/golib` v1.33.0 → **v1.34.0**（2026-11-07 发布，当前最新 tag）。`gocli` 不涉及。经核对，`ginserver` 等既有包在两个版本间**无 diff**，升级本身**无破坏性 API 变更**；本仓库的 Go 代码无需为此改动即可编译。

### 11.1 golib 侧变更

| 变更 | 说明 |
|------|------|
| **`configkv` → `gsetting` 包重命名**（CHANGELOG Unreleased 记录） | 导入路径改为 `github.com/morehao/golib/gsetting`；底层表由 `core_config` 改名为 `core_setting`（派生索引变为 `idx_core_setting_deleted_at`）。上游暂无消费方，故未提供兼容别名。 |
| **新增 `biz/gserver` 四个路由模块** | `gindict`（数据字典，依赖 `dict`）、`ginsetting`（配置中心，依赖 `gsetting`）、`gincron`（定时任务，依赖 `task/gcron`）、`ginasync`（异步任务，依赖 `task/gasync`）。均为模块 `Register` 风格的 RESTful 资源式路由适配层，签名统一 `Register(group *gin.RouterGroup, dep)`。 |

四个模块的路由面（资源式，均挂在 `/{版本}/{app}` 下）：

| 模块 | 子资源 | 主要端点 |
|------|--------|----------|
| `gindict` | `/dict-types`、`/dict-codes`、`/dict-items` | 类型 CRUD + 启停 + 巡检；按 code 取项/子项/树；项 CRUD + 启停 + 移动层级 |
| `ginsetting` | `/settings` | 配置 CRUD（创建同名键 upsert）+ 分页列表 |
| `gincron` | `/cron-tasks`、`/cron-runs` | 任务列表/详情、启停、移除、运行记录查询/清理、标记陈旧 running |
| `ginasync` | `/async-tasks`、`/async-runs` | 按类型的任务列表/详情、启停、运行记录查询/清理、标记陈旧 processing |

> 详见 golib 仓库 `docs/router-style.md` 与各模块源码；路由风格与既有 `ginupload`/`gindocs` 一致。

### 11.2 对 ark-go-starter 的影响

- **不新增第三方直接依赖，但会带入 golib 组件的传递依赖**：四个 `biz/gserver/*` 模块复用 golib 已有的 `dict`/`gsetting`/`task/gcron`/`task/gasync`。`pkg` 模块不变；`apps/demo` 因直接 import 这些组件包，`go mod tidy` 会把它们的传递依赖（如 `github.com/hibiken/asynq`、`github.com/go-redsync/redsync/v4`、`github.com/robfig/cron/v3`、`golang.org/x/time` 等）以 `// indirect` 形式补进 `apps/demo/go.mod`，版本由 golib 的 `go.mod` 决定，无需手工指定。
- **纯增量接入**：本模板（demo）在 v1 分组里新增 `gindict`/`ginsetting`/`gincron`/`ginasync` 四个 `Register` 调用；组件实例在启动期用 demo 主库（PostgreSQL）初始化，组件自带表默认 `AutoMigrate` 建表。此前只有 `ginupload`/`gindocs` 两个 gserver 模块接入。
- **无破坏性变更**：`configkv` 在本仓库未被引用，改名对本仓库无影响；`ginserver` 无 API 变化，既有路由注册不受影响。

### 11.3 本仓库适配点

- 仅同步 `backend/apps/demo/go.mod`、`backend/pkg/go.mod` 的 golib 版本行及对应 `go.sum`。
- 新增：`apps/demo/config` 增加 `Cron`/`Async` 配置与组件实例存取，`apps/demo/cmd/init.go` 启动期初始化四个组件实例，`apps/demo/internal/router/router.go` 挂载四个路由模块。
- **Makefile `swag` 目标补 `--parseDependencyLevel 2`**：组件路由的 `@Router` 注解位于 golib 依赖包内，默认的 `--parseDependency --parseInternal` 不会解析依赖包注解、会丢失全部组件路由；补该参数后 `make swag APP=demo` 可正确生成含 gindict/ginsetting/gincron/ginasync 的 swagger。
- 文档：更新 [docs/agents/golib.md](agents/golib.md)（组件速查表四个模块标 ✅、版本示例改 v1.34.0）与 [docs/agents/api-conventions.md](agents/api-conventions.md)（补 golib 路由模块注册示例）。

## 十二、v1.37.0 → v1.38.3 升级记录：glog 日志不再按天分目录 + gsetting 读缓存 / 分组列改名

升级目标：`github.com/morehao/golib` v1.37.0 → **v1.38.3**（当前最新 tag）。`gocli` 不涉及。本次升级**含一处破坏性变更**（gsetting 分组列 `group_name` → `group`，需手工迁移 DB），另有 glog 日志路径的行为变更——本仓库 go build / 单测 / 非 workspace 构建均通过。

> 说明：v1.34.0 → v1.37.0 的中间版本本记录未逐条归档，以本仓库实际起跳版本 v1.37.0 为基线。

### 12.1 golib 侧变更（v1.37.0 → v1.38.3）

| 变更 | 说明 |
|------|------|
| **glog 文件 writer 去掉「按天分目录」** | zap driver 内 `dailyRotateWriter` → `fileWriter`，日志路径由 `<Dir>/<YYYYMMDD>/<name><suffix>.log` 改为 `<Dir>/<name><suffix>.log`。滚动/清理统一交给 lumberjack（`MaxSize`/`MaxBackups`/`MaxAge`）。 |
| **lumberjack 仅保证单进程内并发安全** | 多个进程写同一 `<Dir>/<FileName>` 时，滚动会互相 rename/覆盖导致**丢日志**；多实例必须每实例独立文件或独立 Dir（见 12.3）。 |
| **gsetting 新增可选读缓存 `WithCache(cachePort, ttl)`** | 纯增量、向后兼容：`gsetting.New(db)` 现有签名不变；需要缓存时 `gsetting.New(db, gsetting.WithCache(c, time.Minute))` 即可（memory/redis 均可）。本仓库未启用。 |

### 12.2 对 ark-go-starter 的影响

- **仅调用 glog API 写日志的代码无需改动**：日志调用点（`glog.Infof`/`Errorf`/`Infow` …）全部保持原样，升级依赖即生效。
- **无任何按旧路径找日志的外部系统**：仓库内无采集器 paths、无告警/巡检/备份脚本依赖日期目录、无 K8s 目录 mount、无可删除的空日期目录清理脚本（原本就没有）。日志落点由 `config/runtime_paths.go` 的 `APP_LOG_DIR` / 缺省 `.local/log` 决定，目录根不变，只是其下不再有日期子目录。
- **测试里构造日志路径的已同步**：`apps/api/e2e/route_error_e2e_test.go` 的 `findLatestFullLog` 由 `<dir>/*/*_full.log` 改为 `<dir>/*_full.log`。

### 12.3 多实例/多副本保护（行为变更配套）

glog 去日期目录后，多副本共享同一日志目录会写同一个 `demo.log` 而丢日志。本仓库在 `config/runtime_paths.go` 增加**可选的每实例文件名后缀**：

- 环境变量 `APP_LOG_INSTANCE`（缺省回退 `HOSTNAME`，K8s 下即 pod 名）；**二者都为空时不改文件名**，单实例默认行为不变。
- 设置后每个 file writer 的文件名变为 `<name>-<instance><suffix>.log`（如 `demo-pod-a_full.log`），每实例独立文件，规避跨进程滚动丢日志。
- 部署多副本时设置 `APP_LOG_INSTANCE`（或依赖 `HOSTNAME`）即可；无需多实例时不用管。

### 12.4 本仓库适配点

- 同步 `apps/api/go.mod`、`pkg/go.mod` 的 golib 版本行，及两个 `go.sum`、`go.work.sum`（golib v1.38.3 + 传递依赖 `golang.org/x/net v0.62.0`）。
- `apps/api/config/runtime_paths.go`：新增 `EnvAppLogInstance` / `LogInstanceSuffix()` / `ApplyLogInstanceSuffix()`，并在 `applyRuntimePathOverrides` 中调用；新增 `runtime_paths_test.go` 覆盖。
- `apps/api/e2e/route_error_e2e_test.go`：`findLatestFullLog` glob 去日期目录层。
- 文档：更新 [docs/agents/golib.md](agents/golib.md) 版本示例为 v1.38.3。

### 12.5 破坏性变更：gsetting 分组列 `group_name` → `group`（v1.38.3 起落地）

v1.38.3 已包含该改名（此前仅在 main）；列与 Go 字段同步改：

| 层 | 旧（≤ v1.38.2） | 新（v1.38.3） |
|----|----|----|
| Go 字段 | `SettingEntity.GroupName` / `SettingInfo.GroupName` | `SettingEntity.Group` / `SettingInfo.Group` |
| SQL 列 | `group_name` | `group` |
| 唯一索引 | `uk_group_key(group_name, key)` | `uk_group_key(group, key)` |

**必须手工迁移旧库（重要）**：`Migrate` 走 `AutoMigrate`，GORM **不会**重命名列——直接升级只会新增一个 `group`（`DEFAULT 'default'`），旧数据仍留在 `group_name`，非 default 分组的配置会**静默读不到**，且 `uk_group_key` 仍建在 `group_name` 上、新的 `(group,key)` 唯一约束不生效。上线前先执行：

```sql
-- PostgreSQL（本项目目标库）
ALTER TABLE core_setting RENAME COLUMN group_name TO "group";
-- MySQL 8.0+
ALTER TABLE core_setting RENAME COLUMN group_name TO `group`;
```

> e2e / 全新库无此问题：表由 gsetting 在空库上 `AutoMigrate` 直接建出 `group` 列。

**保留字注意**：`group` 是三种方言的保留字，库内 SQL 经 `gormdao` 的 `clause.Column` 按方言自动引用，读写无需改；但裸 SQL / `SettingCond.OrderField` / `OrCondGroup.Query` 这类自由片段需自行加引号（PG/SQLite `"group"`、MySQL `` `group` ``）。

### 12.6 本仓库对该改名的适配

- 本仓库不定义 `core_setting` DDL，也无 `SettingInfo`/`GroupName` 引用；唯一直接引用旧列名的是 e2e 裸 SQL。
- `apps/api/e2e/setting_e2e_test.go`（2 处）：`DELETE FROM core_setting WHERE group_name = ?` → `DELETE FROM core_setting WHERE "group" = ?`（PostgreSQL 保留字，按仓库既有裸 SQL 风格加双引号）。
- 业务代码全部走 `gsetting` API（`Group` / `SettingCond.Group`），无感；对外 JSON 契约字段本就叫 `group`，不变。
- **升级已有部署库时**：按 12.5 的 SQL 先做列改名再发布新二进制。

## 十三、v1.39.2 → v1.41.2 升级记录：`dbgorm.Config.URL` → `DSN`（破坏性变更）

升级目标：`github.com/morehao/golib` v1.39.2 → **v1.41.2**（PR #184）。本仓库触及的破坏性变更只有这一处，**连接串的值不变**（仍是带 scheme 的 `mysql://` / `postgres://` / `sqlite://`），改的是字段名与 yaml 键名；v1.40/v1.41 其余变更（gasync 能力补齐、S3 校验和算法、依赖批量升级等）对现有调用点兼容，编译与集成测试均无感。

### 13.1 golib 侧变更

| 层 | 旧（≤ v1.39.2） | 新（v1.41.2） |
|----|----|----|
| Go 字段 | `dbgorm.Config.URL` | `dbgorm.Config.DSN` |
| yaml 键 | `url` | `dsn` |
| `DialectorFactory` 方法 | `MatchURL(url string) bool` / `ParseURL(url string) (string, error)` | `MatchDSN(dsn string) bool` / `ParseDSN(dsn string) (string, error)` |
| `Dialector` | `Dialector(url string)` | `Dialector(dsn string)`（签名不变，仅形参名） |
| 错误文案 | `no registered dialector matches url` | `no registered dialector matches dsn` |

**为什么叫破坏性**：yaml 键改名后旧键不会报「未知字段」，而是被静默忽略 —— `Config.DSN` 保持空串，直到 `dbgorm.New` 匹配 dialector 时才炸「no registered dialector matches dsn」。配置与代码分处两地时极易漏改。

### 13.2 对 ark-go-starter 的影响

- **Go 代码零改动**：仓库没有自写 driver（只 blank import `dbgorm/driver/postgres`），全仓无 `MatchURL` / `ParseURL` 调用；也没有 `dbgorm.Config{URL: ...}` 这类字面量构造 —— `apps/api/config/config.go` 与 `pkg/testsetup/base_initializer.go` 只引用类型 `[]dbgorm.Config`，yaml tag 由 golib 侧 `dsn` 决定。
- **风险全在配置文件**：开发/测试/生产三份配置都写的是 `- url:`，不改则启动即 panic（见 13.4 的反证）。
- **数据库行为不变**：`Service` / 连接池（`max_idle_conns` 等）/ `slow_threshold` 等字段与语义均未变，无需迁移数据或 DDL。

### 13.3 本仓库适配点

- `apps/api/go.mod`、`pkg/go.mod` 的 golib 版本行，及两个 `go.sum`（`go mod tidy` 后无其它传递依赖变化）。
- 配置键 `url` → `dsn`：`apps/api/config/config.yaml`、`config.test.yaml`、`config.prod.yaml`（都只在 `db_configs` 这一处；`base_url` / `jwks_url` 等无关键未动）。
- `apps/api/config/config.yaml` 的 `db_configs` 段补注释，写明键名必须是 `dsn` 及漏改后的报错，避免回归。
- 文档同步：[backend-conventions.md](agents/backend-conventions.md#数据库连接池硬性要求) 的连接池样例、[pkg/testsetup/README.md](../pkg/testsetup/README.md) 的配置样例、[golib.md](agents/golib.md) 的版本号与 `dbgorm` 行备注。
- **未动**：`apps/api/config/code_gen.yaml` 的 `database_dsn` 是 gocli 代码生成配置的字段名，与 `dbgorm.Config` 无关；`scripts/quickstart.sh` 只替换 DSN 值（正则匹配 `postgres://...`），不依赖键名。

### 13.4 验证

| 项 | 结果 |
|----|----|
| `go build ./apps/api/... ./pkg/...`、`go vet` | 通过 |
| `make lint` | 两个模块均 `0 issues` |
| `make test APP=demo`（单元，无 DB） | 全部通过 |
| 起服务正测 | 临时库 `demo_dsn_check` + 复制 `config.yaml`（仅改库名）启动，`GET /v1/demo/health` 返回 `{"postgres":"ok","redis":"ok"}`，SQL 日志 `db.name=demo_dsn_check` —— 证明 `dsn:` 被正确读取 |
| 起服务反证 | 同一份配置把 `dsn:` 改回 `url:`，启动即 `panic: server init failed, error: init db failed: ... match dialector failed: no registered dialector matches dsn` |

> 冒烟结束后已删除临时库与临时配置，`demo` 库未受影响。

## 十四、v1.41.2 → v1.43.5 升级记录：filestore 逻辑文件/物理内容分离 + ginupload 契约变更（破坏性变更）

升级目标：`github.com/morehao/golib` v1.41.2 → **v1.43.5**（PR #185–#193）。
中段版本（v1.41.3、v1.42.0、v1.43.0–v1.43.4）对本仓库无破坏性影响（lifecycle 信号退出修复、日志控制/事务复用、
请求与任务上下文、MQ 内部日志下沉、KB 租户插件注册冲突修复、OTLP 导出续导、filestore 预签名直传两个纯加法 API），
本仓未逐条适配（未引入其中的新能力）；**本仓库的适配集中在 v1.43.5（#193）的 filestore / ginupload 破坏性改名**。

### 14.1 golib 侧变更（v1.43.5，#193）

**filestore Go API 改名**

| 旧（≤ v1.43.4） | 新（v1.43.5） |
|---|---|
| `filestore.FileStore` | `filestore.Store` |
| `filestore.FileDetail` | `filestore.File` |
| `FileDetail.FileUploadID` | `File.ID` |
| `FileDetail.FileID` | `File.BlobID` |
| `FileDetail.UploadID` | `File.MultipartUploadID` |
| `UploadAndRecord`（`UploadAndRecordRequest`） | `Upload`（`UploadRequest`，新增 `ContentHash` 必填） |
| `GetFile` / `DeleteFile` | `Get` / `Delete` |
| `CheckExist` | `FindByHash` / `ExistsByHash` |
| `PresignGetFileURL` | `PresignGet` |
| `PresignPutUploadURL(ctx,bucket,key,ttl)` | `PresignPut(ctx,bucket,key,WithExpires(ttl))` |
| `InitMultipartUpload` | `CreateMultipartUpload` |
| 包级单例 `filestore.Get()` | `filestore.Default()` |

**数据库表改名（filestore 拥有，启动时 AutoMigrate）**

- 旧 `core_file` → **`core_file_blob`**（物理内容：content_hash / size / storage_uri）；旧 `core_file_upload` → **`core_file`**（逻辑文件：file_id / name / status / scene）。
- `core_file.file_id` → `blob_id`，`core_file.upload_id` → `multipart_upload_id`。
- 索引改名：`uk_app_app_hash` → `uk_app_content_hash`；`idx_core_file_upload_*` → `idx_core_file_*`。
- 一次性迁移脚本见 golib `filestore/migrations/postgres.sql`：先 `core_file`→`core_file_blob`，再 `core_file_upload`→`core_file`，再改列名与索引名。`filestore.Migrate` 不自动转换旧表（遇到旧 schema 会报 `legacy or mixed schema`）。

**ginupload HTTP 契约变更（本仓库对外暴露的文件接口）**

- `POST /files/check-exist` → **`POST /files/exists-by-hash`**，响应 **只 `{exists: bool}`**，不再返回 file 详情。
- 分片上传会话（`POST /files/multipart`）响应 JSON 字段 `upload_id` → **`multipart_upload_id`**（`file_id` 仍为逻辑文件 ID）。
- 文件详情（`GET /files/{id}`）新增 `multipart_upload_id` 字段（原 `upload_id` 改名）；`file_id` 语义不变。
- 没有公开的 HTTP 秒传路由：`ExistsByHash` 只表示「内容存在」；复用需服务端调 `filestore.UploadByHash`（须有授权上下文）。

### 14.2 本仓库适配点（ark-go-starter）

| 文件 | 改动 |
|---|---|
| `apps/api/go.mod` / `pkg/go.mod` 及两个 `go.sum` | golib `v1.41.2` → `v1.43.5`（`go get` + `go mod tidy`；无其它传递依赖变化） |
| `apps/api/internal/router/router.go` | `ginupload.Register(v1RouterGroup, filestore.Get())` → `filestore.Default()` |
| `apps/api/docs/demo_docs.go` | `make swag APP=demo` 重新生成：`/files/check-exist` → `/files/exists-by-hash`、`checkExist{Request,Response}` → `existsByHash{Request,Response}`、`upload_id` → `multipart_upload_id`（顺带补齐自 v1.36.3 起未重生成的 swagger 漂移） |
| `apps/api/e2e/files_e2e_test.go` | 路由与响应断言按新契约（exists-by-hash 只断言 `exists`，不得出现 `file`）；`fileDetailResp.UploadID`→`MultipartUploadID`；清理 SQL 按新表/列（先 `core_file` 按 `blob_id` 反查 `core_file_blob.content_hash`，再删 blob）。`TestFileCheckExistContract` → `TestFileExistsByHashContract`（并断言同内容重复上传成功且得到新 file_id） |
| `packages/types/src/index.ts` | `CheckExistResp` → `ExistsByHashResp{ exists: boolean }`（去掉 `file`）；`FileDetail.upload_id` → `multipart_upload_id` |
| `packages/api/src/index.ts` | `checkFileExists` → `existsByHash`（`POST /demo/files/exists-by-hash`）；`MultipartCreateResp.upload_id` → `multipart_upload_id` |
| `apps/web/src/pages/Files/index.tsx` | 去掉「check-exist 命中 → 秒传复用」；小文件直接普通上传（服务端按 content_hash 复用 blob、新建逻辑文件）；分片 create 409（同内容已存在）→ 回退普通上传（`uploadFile`）拿新 file_id；详情展示 `multipart_upload_id` |
| `apps/web/src/pages/Files/multipart.ts` | 注释按新契约（multipart_upload_id；409 改为回退普通上传） |
| `tests/e2e/support/api.ts` | `checkFileExists` → `existsByHash`（只回 `{exists}`）；`FileDetailRec.upload_id` → `multipart_upload_id`；`FileExistFile` → `FileRecordRec` |
| `tests/e2e/specs/files-upload.spec.ts` / `files-capabilities.spec.ts` | 秒传探测用例改写为 exists-by-hash 契约 + 重复上传新建逻辑文件；`upload_id` 类型改 `multipart_upload_id` |
| `tests/e2e/golden/collect.sh`、`a4_golden.json` | 采集点 `POST /files/check-exist` → `/files/exists-by-hash`；负例 message 的 struct 名 `checkExistRequest` → `existsByHashRequest` |
| `docs/agents/golib.md` | golib 版本 `v1.41.2` → `v1.43.5` |
| `scripts/sql/table_init.sql` | 仅注释：`core_file、core_file_upload` → `core_file、core_file_blob`（由 filestore AutoMigrate 创建） |

### 14.3 前端「秒传」如何适配（决定）

golib v1.43.5 起 `exists-by-hash` 只回 `{exists}`，且**没有公开的 HTTP 秒传路由**（复用需 `UploadByHash` + 授权）。
本仓库原逻辑在命中后直接用响应里的 `file` 记录（旧 `check-exist` 返回）当上传结果，这条路径已不存在。决定：

1. **不再做「探测 → 直接复用某 file_id」**：删除 `checkFileExists` 探测分支（`checkFileExists` API 封装改成 `existsByHash` 保留，供查重语义使用）。
2. **小文件**：直接 `POST /files`（带真实 SHA-256）。新语义下 `Store.Upload` 会先按 content_hash 命中已有 blob → 复用 blob、新建一条逻辑文件并返回新 file_id，
   等于「同内容不重复存对象」仍然成立（不需要 HTTP 秒传路由）。
3. **大文件（分片）**：`CreateMultipartUpload` 对已存在内容仍返回 409（`ErrContentExists`）。捕获 `MultipartContentExistsError` 后**回退到普通上传
   `POST /files`**（同 content_hash → 服务端复用 blob 并新建逻辑文件），而不是原「用 check-exist 的 file 记录秒传复用」。
4. 详情区 `upload_id` → `multipart_upload_id`（新字段名）。

### 14.4 验证

| 项 | 结果 |
|----|----|
| `go build ./pkg/... ./apps/api/...` | 通过 |
| `go vet`（含 `-tags=e2e` / `-tags=integration`） | 通过 |
| `make build APP=demo` | 通过 |
| `make test APP=demo`（单元，无 DB） | 通过 |
| `make lint` | 两模块 0 issues |
| e2e（`-tags=e2e ./apps/api/e2e/...`） | 全量通过（先在按 golib `migrations/postgres.sql` 迁移的副本上，后在迁移后的 `demo` 库上） |
| 集成（`-tags=integration ./apps/api/... ./pkg/...`） | 通过 |
| `bash tests/e2e/golden/collect.sh --check` | 0 差异（重录后） |
| `make contracts-verify` | 全部通过 |
| 前端 `pnpm typecheck` / `pnpm lint` / `pnpm build` | 通过（lint 仅既有 warning） |

> 升级已有部署库：按 golib `filestore/migrations/postgres.sql` 先做表改名再启动（`filestore.Migrate` 不自动转换旧表，遇到旧 schema 会 panic
> `filestore.Migrate: legacy or mixed schema`）。本地 `demo` 库已按该脚本迁移（迁移前整库备份为 `demo_bak_pre_1435`，验证后可用后删除）；
> 另：旧库残留早期版本的 `uk_content_hash` 唯一索引（golib 迁移脚本未列，`AutoMigrate` 不删它）；全单租户（未开 WithAppScope）下无实际冲突，跨 app 场景按需手工 `DROP INDEX`。

## 十五、v1.43.5 → v1.43.7 升级记录：filestore 全局去重三表 + 上传任务（破坏性变更）

升级目标：`github.com/morehao/golib` v1.43.5 → **v1.43.7**（tag `v1.43.7` → `2fc56bf9`，PR #196）。
本次包含 #196 filestore 三表/全局去重/上传任务（破坏性）与 #195 storage 修复（对外接口仅新增，源兼容）。
本仓库接入 `filestore.Init` / `filestore.Default()` / `ginupload.Register`，因此**受影响集中在数据模型、ginupload HTTP 契约、前端 SDK/页面、e2e/Swagger 与旧库迁移**；
`apps/api/app.go` 的 `filestore.Init` 调用参数不变（单租户，不启用 `WithAppScope`）；`apps/api/internal/router/router.go` 的 `ginupload.Register(v1RouterGroup, filestore.Default())` 不变。

### 15.1 golib 侧变更（v1.43.7，#196）

**数据模型：目标三表（启动 AutoMigrate 或离线迁移生成）**

| 表 | 职责 | 关键列 |
|---|---|---|
| `core_file_blob` | 全局共享物理内容（无 `app_id`/`updated_at`） | `content_hash`（全局唯一）、`size`、`mime_type`、`storage_uri`（全局唯一） |
| `core_file` | 业务逻辑文件（保留 `app_id` 与软删除） | `app_id`、`blob_id`、`name`、`scene` |
| `core_file_upload` | 上传任务（分片 / 预签名直传） | `file_id`（完成前 NULL）、`mode`（multipart/presigned）、`status`、`expected_hash`、`expected_size`、`storage_uri`、`multipart_upload_id`、`expires_at`、`completed_at` |

- `core_file` 不再有 `status` / `multipart_upload_id` / `mime_type` / `content_hash`；内容元数据上移到 Blob，`Delete` 仅软删 File（不回收 Blob/物理对象）。
- 新版 `core_file_upload` **复用了旧表名**（旧版 pre-v1.43.5 是业务文件表，有 `upload_id`/`file_id`）；任何 schema 判定必须按列（新版 `mode` / 旧版 `upload_id`），不能只 `HasTable`。
- `filestore.Migrate` 在任何 DDL 前按列识别 schema：空库建三表、目标三表幂等建表，其余（v1.43.5/v1.43.6 两表、旧同名上传表、混合结构）直接拒绝启动（`legacy or mixed schema detected`）。

**Go API 变化（本仓直接调用的地方已核对）**

| 旧 | v1.43.7 |
|---|---|
| `PresignPut(ctx, bucket, key, ...)` | 先 `CreateUpload` 拿 UploadTask，再 `PresignPut(ctx, uploadID, ...)` |
| `RecordUploaded` / `CreateMultipartUpload*` / `FindByHash` / `ExistsByHash` / `UploadByHash` | 删除；上传走 `CreateUpload` + `PresignUploadPart` / `PresignPut` + `CompleteUpload`，复用走 `Reuse` |
| `File.Status` / `File.MultipartUploadID` / `FileStatus` | 删除；状态改看 `UploadTask.Status` / `UploadStatus` |
| `UploadRequest.ContentHash` / `Size` | 仍为**可选预期值**，但服务端始终回读实际内容计算权威 SHA-256 / 大小 / MIME；不匹配分别返回 `ErrHashMismatch` / `ErrSizeMismatch` |

**ginupload HTTP 契约（本仓库对外暴露的文件接口）**

- 删除 `POST /files/exists-by-hash`、`GET /files/{id}/parts`、query 形式的 `GET /files/serve` / `GET /files/redirect`（无公开 HTTP 秒传路由）。
- `POST /files/multipart` → **`POST /uploads`**；分片/完成/取消路径参数由 `fileID` 改为 **`uploadID`**：`POST /uploads/{uploadID}/parts`、`GET /uploads/{uploadID}/parts`、`POST /uploads/{uploadID}/complete`、`DELETE /uploads/{uploadID}`；新增 `GET /uploads/{uploadID}`（任务详情）与 `POST /uploads/{uploadID}/presign-url`（预签名直传地址）。
- `POST /files` 的 `content_hash` 变为**可选预期值**（缺省也可上传，服务端自行计算；错误预期值返回 HTTP 409 + `content hash mismatch`）。
- `fileDetailResponse`（`POST /files`、`GET /files/{id}`、`POST /uploads/{uploadID}/complete` 均返回）去掉 `status` / `multipart_upload_id` / `storage_uri`，新增 `scene`，字段为 `file_id/content_hash/name/scene/size/mime_type/created_at/updated_at`。
- 新 `uploadDetailResponse`：`upload_id`、`file_id`（omitempty）、`mode`、`status`、`name`、`scene`、`expected_hash`（omitempty）、`expected_size`（omitempty）、`expires_at`、`completed_at`（omitempty）。
- 语义变化：`CreateUpload` **不再**因同内容已存在返回 409（全局去重在 `CompleteUpload` 登记 Blob 时完成：复用 Blob、新建逻辑 File）；`Delete` 仅软删 File，不再回收 Blob/物理对象。

### 15.2 本仓库适配点（ark-go-starter）

| 文件 | 改动 |
|---|---|
| `apps/api/go.mod` / `pkg/go.mod` 及两个 `go.sum` | golib `v1.43.5` → `v1.43.7`（分别在 `apps/api`、`pkg` 内 `go get` + `go mod tidy`；按 Makefile 顶部约定**不执行 `go work sync`**） |
| `apps/api/app.go` / `apps/api/internal/router/router.go` | 调用参数核对后**不变**：单租户 `filestore.Init(...)`（不传 `WithAppScope`）；`ginupload.Register(v1RouterGroup, filestore.Default())` |
| `apps/api/docs/demo_docs.go` | `make swag APP=demo` 重新生成（swag CLI v1.16.6）：`/files` 新响应字段、`/uploads*` 全部新路由与 `uploadDetailResponse`、删除 `/files/exists-by-hash`、`/files/multipart*`、query 形式 serve/redirect、`/files/{id}/parts` |
| `packages/types/src/index.ts` | 删除 `FileRecord`、`ExistsByHashResp`；`FileDetail` 改为 `fileDetailResponse`（去旧字段、加 `scene`）；新增 `UploadDetail`（`uploadDetailResponse`）；`ListPartsResp` 注释路径改 `/uploads/{uploadID}/parts` |
| `packages/api/src/index.ts` | `uploadFile(file, expectedHash?)` 的 `content_hash` 可选；`getFileDetail`（保留 `getFile` 别名）；删除 `existsByHash`、query 形式 URL 拼装、`listFileParts`；新增 `createUpload` / `getUploadDetail` / `presignUploadPut` / `presignUploadPart` / `listUploadParts` / `completeUpload` / `abortUpload`（路径 `/demo/uploads*`，返回 `UploadDetail` / `FileDetail`） |
| `apps/web/src/pages/Files/index.tsx` | 详情展示 `scene`，去掉 `status` Tag / `storage_uri` / `multipart_upload_id`；移除「分片 create 409 → 回退普通上传」分支；记录最近分片上传任务 `uploadId` 传给调试区；页面说明改为三种取回方式 + 上传任务调试 |
| `apps/web/src/pages/Files/multipart.ts` | 改走 `/uploads`：`createUpload({mode:'multipart', name, scene:'demo', expected_hash, expected_size})` → `presignUploadPart(uploadID, n)` → `completeUpload(uploadID, parts)`；失败 `abortUpload(uploadID)`；删除 `MultipartContentExistsError` 与 409 回退；返回值增加 `uploadId` |
| `apps/web/src/pages/Files/AccessMethods.tsx` | 只保留路径形式 serve / redirect + presign-url（删 query 形式与 `storage_uri` 输入），页面说明同步 |
| `apps/web/src/pages/Files/PartsDebug.tsx` | 改为「上传任务调试」：按 `uploadID` 调 `GET /demo/uploads/{uploadID}` 展示 `uploadDetailResponse` 全字段，并对 multipart 任务调 `GET /demo/uploads/{uploadID}/parts` 列举分片与分页 |
| `apps/api/e2e/files_e2e_test.go` / `harness.go` | 按新契约重写：content_hash 可选/错误预期值 409/全局去重、multipart 上传任务全链路（create→parts→list→complete→详情→serve→完成后会话清理）、presigned 上传任务全链路、abort 幂等与终态、软删仅软删 File（Blob 保留）、旧路由/旧 query 端点不可用、上传任务参数/模式反例；清理 SQL 纳入 `core_file_upload` |
| `tests/e2e/support/api.ts` | 删除 `existsByHash` / query 形式 helper / `FileRecordRec`；`FileDetailRec` 按新响应；新增 uploads 系列 direct helper（create/get/presign-url/presign-part/complete/abort/list-parts） |
| `tests/e2e/specs/files-upload.spec.ts` / `files-capabilities.spec.ts` | 覆盖可选 content_hash 与 409、同内容重复上传新建 file_id、`/uploads` 分片全链路与 UI 任务查询、abort 后任务 aborted、`fileDetailResponse` 新字段、旧端点不可用、path 形式 serve/redirect、presigned 任务；删除旧 exists-by-hash/query 用例 |
| `tests/e2e/golden/collect.sh` / `a4_golden.json` | 采集点 `POST /files/exists-by-hash` → `POST /files/{id}/presign-url`（正例复用上传文件，负例不存在文件），重录后 `--check` 0 差异 |
| `scripts/sql/table_init.sql` | 注释改为 filestore 三表（`core_file_blob` / `core_file` / `core_file_upload`）由启动 AutoMigrate 创建，并指向离线迁移文档 |
| `apps/api/README.md` | 内置模块路由说明 `ginupload`：`/files`、`/uploads`、`/objects` |
| `docs/agents/golib.md` | golib 当前版本 `v1.43.7`；filestore 能力行更新为全局去重三表 + `/files` & `/uploads` 新路由与迁移指引 |
| `docs/agents/filestore-migration.md` / `docs/agents/README.md` / `AGENTS.md` | 新增迁移 runbook（按列识别 schema、Precheck/Apply/Verify/Switch、异常处理、回退、本地对象丢失重置）并加入文档索引/导航 |
| `scripts/sql/filestore_v1437_staging.sql` / `filestore_v1437_switch.sql` | staging 三表建表（幂等）；切换与回退手工 SQL（与工具逻辑一致：动态把旧表全部索引加 `legacy_` 前缀，覆盖 fresh v1.43.5 的 `core_file_blob_pkey + core_file_pkey` 与升级来源的 `core_file_pkey + core_file_upload_pkey`，避免 `core_file_blob_new_pkey → core_file_blob_pkey` 等改名冲突） |
| `apps/api/cmd/filestore-migrate/main.go` | 离线迁移工具：`-phase precheck/init/apply/verify/switch/all`；按列判定 schema（`mode` vs `upload_id`）；用 storage 驱动回读旧对象实际 SHA-256 分组（调用 golib `filestore/migrations/backfill`）；**Apply 后/Verify/Switch 前从旧 `core_file` 按 id 幂等回填 `core_file_new.created_at/updated_at`（旧 NULL 保留、不伪造）**；Verify 额外核对 staging FileID 集合与时间戳逐行一致；Switch 事务内改索引名/表名后以 `filestore.Migrate` 校验 |
| `apps/api/cmd/filestore-migrate/main_test.go` | 新增 integration 测试（`//go:build integration`，自动创建/清理临时库）：覆盖两种旧主键命名来源、Apply 后未回填时间戳被 Verify 阻断、幂等回填后与旧表时间戳一致、软删除时间保留、同内容 Blob 合并、旧表保留、旧 NULL 时间戳不伪造 |

### 15.3 数据迁移（旧两表 → 三表）

完整流程、异常处理与回退见 [docs/agents/filestore-migration.md](agents/filestore-migration.md)。要点：

1. **判定**：空库/目标三表无需迁移；v1.43.5/v1.43.6 两表库需离线迁移；pre-v1.43.5 旧命名库先执行 golib `filestore/migrations/postgres.sql` 再迁；混合结构停止人工核对。**必须按列判断**（新版 `core_file_upload.mode` vs 旧版 `upload_id`），不能只看 `HasTable("core_file_upload")`。
2. **停写 + 备份**（`pg_dump` 或 `CREATE DATABASE ... WITH TEMPLATE`）。
3. **执行**（仓库根）：

   ```bash
   go run ./apps/api/cmd/filestore-migrate -phase precheck
   go run ./apps/api/cmd/filestore-migrate -phase all
   ```

   `all` = Precheck（逐对象回读实际 SHA-256/大小/MIME，按实际哈希分组）→ 建 staging `*_new` 三表 → `backfill.Apply` 写 staging（幂等）→ **回填旧文件时间戳** → `backfill.Verify` + FileID 集合 + 时间戳逐行核对 → Switch（事务改索引名/表名）→ `filestore.Migrate` 校验。
4. **阻断项**：`unreadable` / `invalid_uri` / `missing_blob` / `hash_mismatch` 与在途旧文件（`in_flight > 0`）会阻止继续；`unreferenced_blob` / `size_mismatch` 仅警告并如实打印，绝不静默丢数据。
5. **旧文件时间戳**：golib `backfill.Apply` 的 `FilePlan/Apply` 不写 `created_at`/`updated_at`；本工具在 Apply 末尾及 `verify`/`switch` 对账前幂等执行 `UPDATE core_file_new ... FROM core_file o WHERE o.id = n.id`（`IS DISTINCT FROM` 仅更新不一致行），按旧值原样回填（旧 NULL 保持 NULL，不伪造）；Verify 逐行比对，任何不一致（含旧值非 NULL 而 staging 为 NULL）阻断切换，打印 `preserved_null_timestamps` 供核对。
6. **切换细节**：旧表全部索引先统一加 `legacy_` 前缀（覆盖 fresh v1.43.5 与升级两种主键索引命名），staging 索引去 `_new` 后转正；旧表保留为 `core_file_blob_legacy` / `core_file_legacy` 备查；物理对象不删除。手工 SQL `scripts/sql/filestore_v1437_switch.sql` 使用与 Go 工具一致的动态索引改名（DO block），回退段同样对称处理。
7. **本地/已演练验证**：
   - 在隔离库 `demo_v1437_migrate_test` 上用真实对象数据演练：4 个旧 Blob（其中 2 个实际内容相同但旧哈希不同、1 个孤儿 Blob）、3 条旧 File（含 1 条软删除）→ Precheck 报告 `planned_blobs=2`、`soft_deleted=1`、`unreferenced_blob` 警告；`-phase all` 成功；迁移后 2 条 Blob（同内容按实际 SHA-256 合并、保留最早记录）、3 条 File 且软删除时间保留、`core_file_upload` 已建、旧表/旧索引保留；再次运行输出 `already target`。
   - 空库路径输出 `fresh`（无需迁移，启动 AutoMigrate）；pre-v1.43.5 旧 `core_file_upload`（`upload_id` 无 `mode`）被正确识别为 `legacy-pre-v1.43.5` 并拒绝继续。
   - 迁移工具 integration 测试通过：`TestMigrateBackfillsLegacyFileTimestamps`（fresh / upgraded 两种旧主键命名，验证 Apply 后未回填时间戳时 Verify 阻断、回填两次幂等后通过、切换前后时间戳与旧表逐行一致、软删除时间保留、Blob 合并、旧表保留）与 `TestBackfillFileTimestampsPreservesLegacyNull`（旧 NULL 保持 NULL，不伪造）。
   - 另在隔离库做 CLI `-phase all` 与服务化分阶段演练：`init → apply → verify` 后执行手工 `scripts/sql/filestore_v1437_switch.sql`（`psql -v ON_ERROR_STOP=1`，fresh v1.43.5 的 `core_file_blob_pkey + core_file_pkey` 命名）成功；切换后 `core_file` / `core_file_blob_legacy` 时间戳 mismatch=0、旧索引均加 `legacy_` 前缀、`core_file_blob_pkey` 等目标索引名正确、`-phase precheck` 输出 `target-v1.43.7-three-table` 并经 `filestore.Migrate` 校验。
   - **本机 `demo` 开发库**：旧两表 38 条 File / 29 条 Blob 的存储对象已全部缺失（`.local/storage` 为空，均为历史 e2e 残留），Precheck 正确以 `missing_blob/unreadable` 阻断；已先整库备份为 `demo_bak_pre_1437`，再按 runbook 第 7 节删除旧两表并由 `filestore.Init` AutoMigrate 重建三表用于本地测试。生产/有数据的环境必须走上述 Precheck→Apply→Verify→Switch 正式流程。

### 15.4 验证

| 项 | 结果 |
|----|------|
| `make test APP=demo`（单元，无 DB） | 通过 |
| `make build APP=demo` | 通过 |
| `make lint` | `apps/api`、`pkg` 均 `0 issues` |
| `make contracts-verify` | 全部通过（spec 合法 + Go/TS 生成物一致；文件接口不在试点 spec 内，无契约漂移） |
| `make swag APP=demo` | 已用 swag v1.16.6 重新生成 `apps/api/docs/demo_docs.go` |
| `make test-integration APP=demo`（本地 PG/Redis） | 通过 |
| `make e2e-backend APP=demo` | 全量通过（含新增 7 个 File/上传任务 e2e 用例） |
| `make e2e-frontend`（本地 8099 后端 + Playwright） | 61 passed，1 skipped（既有 iam-login skip） |
| `bash tests/e2e/golden/collect.sh --check` | 0 差异 |
| 前端 `pnpm typecheck` / `pnpm lint` / `pnpm build` | 通过（lint 0 error，仅 7 条既有 react-hooks warning） |
| `go test -tags=integration ./apps/api/cmd/filestore-migrate -v` | 通过（两种旧主键命名 + 时间戳回填/拦截 + NULL 保留） |
| 迁移工具演练（隔离库旧→新 / 空库 / pre-v1.43.5 守卫 / 手工切换 SQL） | 全部符合预期（见 15.3） |

> 说明：本仓库验收未启用 `WithAppScope`（单租户），`core_file_blob` 全局去重与 `core_file` 逻辑权限在单租户下行为等价；多租户复用/授权语义由 golib 单测覆盖，本仓未新增多租户配置。
