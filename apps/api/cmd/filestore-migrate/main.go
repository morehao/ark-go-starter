// Package main 是 filestore 旧两表（v1.43.5/v1.43.6）→ 全局去重三表（v1.43.7）的离线迁移工具。
//
// 背景：golib v1.43.7 起 filestore.Migrate 会按列识别旧 schema 并在任何 DDL 前拒绝启动；
// 必须先在停写状态下完成离线迁移（Precheck → staging 建表 → Apply → Verify → Switch）。
//
// 用法（在仓库根执行）：
//
//	go run ./apps/api/cmd/filestore-migrate -phase precheck   # 只读预检，输出报告与异常
//	go run ./apps/api/cmd/filestore-migrate -phase all        # 预检→建 staging→回填→对账→切换→校验
//
// 也可分阶段执行：-phase init / apply / verify / switch。各阶段均幂等，可重复执行。
// 配置默认读取 apps/api/config/config.yaml，可用 -config 或 APP_CONFIG_PATH 覆盖。
// 本地存储的相对 base_dir 按 apps/api/cmd 为基准解析（与 `make run` / `go run .` 一致），
// 也可用 APP_STORAGE_DIR 显式指定存储根目录。
//
// 迁移前必须停写并备份；完整流程、异常处理与回退见 docs/agents/filestore-migration.md。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gorm.io/gorm"

	"github.com/morehao/ark-go-starter/apps/api/config"
	"github.com/morehao/golib/dbaccess/dbgorm"
	_ "github.com/morehao/golib/dbaccess/dbgorm/driver/postgres" // 注册 postgres 驱动：按 DSN 解析 dialector
	"github.com/morehao/golib/filestore"
	"github.com/morehao/golib/filestore/migrations/backfill"
	"github.com/morehao/golib/glog"
	_ "github.com/morehao/golib/glog/driver/zap" // 注册 zap 日志驱动：dbgorm 初始化会按配置建 logger
	"github.com/morehao/golib/storage"
	_ "github.com/morehao/golib/storage/driver/local" // 注册 local 存储驱动：读取旧对象字节做 SHA-256 回读
)

const (
	phasePrecheck = "precheck"
	phaseInit     = "init"
	phaseApply    = "apply"
	phaseVerify   = "verify"
	phaseSwitch   = "switch"
	phaseAll      = "all"
)

// schemaState 是当前库 filestore 表结构分类。
type schemaState string

const (
	schemaEmpty         schemaState = "empty"
	schemaTarget        schemaState = "target-v1.43.7-three-table"
	schemaLegacyV1435   schemaState = "legacy-v1.43.5-two-table"
	schemaLegacyPre1435 schemaState = "legacy-pre-v1.43.5"
	schemaMixed         schemaState = "mixed-or-unsupported"
)

// options 是命令行参数。
type options struct {
	phase      string
	configPath string
	stagingSQL string
}

func main() {
	var opt options
	flag.StringVar(&opt.configPath, "config", "", "配置文件路径（默认 $APP_CONFIG_PATH 或 apps/api/config/config.yaml）")
	flag.StringVar(&opt.phase, "phase", phasePrecheck, "迁移阶段：precheck|init|apply|verify|switch|all")
	flag.StringVar(&opt.stagingSQL, "staging-sql", "", "staging 建表 SQL 路径（默认 scripts/sql/filestore_v1437_staging.sql）")
	flag.Parse()

	if err := run(context.Background(), &opt); err != nil {
		fmt.Fprintln(os.Stderr, "filestore-migrate:", err)
		os.Exit(1)
	}
}

// run 解析配置、连接数据库、识别 schema 并分发到对应阶段。
func run(ctx context.Context, opt *options) error {
	if err := validatePhase(opt.phase); err != nil {
		return err
	}
	cfg, cfgPath, root, err := loadConfig(opt)
	if err != nil {
		return err
	}
	db, err := openDB(cfg)
	if err != nil {
		return err
	}
	state := classifySchema(db)
	fmt.Printf("[filestore-migrate] config=%s schema=%s phase=%s\n", cfgPath, state, opt.phase)
	return dispatch(ctx, opt, cfg, db, root, state)
}

// validatePhase 校验 -phase 取值。
func validatePhase(phase string) error {
	switch phase {
	case phasePrecheck, phaseInit, phaseApply, phaseVerify, phaseSwitch, phaseAll:
		return nil
	default:
		return fmt.Errorf("unknown phase %q (want precheck|init|apply|verify|switch|all)", phase)
	}
}

// loadConfig 加载配置并解析存储目录（相对 base_dir 以 apps/api/cmd 为基准）。
func loadConfig(opt *options) (*config.Config, string, string, error) {
	cfgPath := opt.configPath
	if cfgPath == "" {
		cfgPath = os.Getenv("APP_CONFIG_PATH")
	}
	root := config.RepoRoot()
	if cfgPath == "" {
		if root == "" {
			return nil, "", "", errors.New("cannot locate repo root (go.work not found); pass -config")
		}
		cfgPath = filepath.Join(root, "apps", "api", "config", "config.yaml")
	}
	config.LoadConfig(cfgPath)
	cfg := config.Conf
	if len(cfg.DBConfigs) == 0 {
		return nil, "", "", errors.New("config has no db_configs")
	}
	// 相对 base_dir 以 apps/api/cmd 为基准（与 cmd/main.go 的运行 CWD 一致）；
	// APP_STORAGE_DIR 覆盖时已是绝对路径，不会被改写。
	if cfg.FileStorage.Storage.BaseDir != "" && !filepath.IsAbs(cfg.FileStorage.Storage.BaseDir) && root != "" {
		cfg.FileStorage.Storage.BaseDir = filepath.Clean(
			filepath.Join(root, "apps", "api", "cmd", cfg.FileStorage.Storage.BaseDir),
		)
	}
	return cfg, cfgPath, root, nil
}

// openDB 按配置初始化数据库连接；DB 日志只保留 error，避免 debug SQL 淹没报告。
func openDB(cfg *config.Config) (*gorm.DB, error) {
	db, err := dbgorm.New(&cfg.DBConfigs[0], dbgorm.WithLogConfig(quietDBLogConfig()))
	if err != nil {
		return nil, fmt.Errorf("init db: %w", err)
	}
	return db, nil
}

// quietDBLogConfig 返回迁移工具使用的静默 DB 日志配置（只保留 error）。
func quietDBLogConfig() *glog.LogConfig {
	return &glog.LogConfig{
		Service:    "filestore-migrate",
		Module:     "db",
		Level:      glog.ErrorLevel,
		Writers:    []glog.WriterConfig{{Type: glog.WriterConsole, Level: glog.ErrorLevel}},
		LoggerType: glog.LoggerTypeZap,
	}
}

// dispatch 按 schema 状态决定是否执行迁移；空库/目标库直接放行。
func dispatch(ctx context.Context, opt *options, cfg *config.Config, db *gorm.DB, root string, state schemaState) error {
	switch state {
	case schemaEmpty:
		return noteFresh()
	case schemaTarget:
		return noteTarget(db)
	case schemaLegacyPre1435:
		return errors.New("legacy pre-v1.43.5 schema detected (old core_file_upload without mode): first run golib filestore/migrations/postgres.sql (v1.43.5 rename migration), then rerun this tool")
	case schemaMixed:
		return errors.New("mixed or unsupported filestore schema detected: inspect core_file/core_file_blob/core_file_upload columns manually; see docs/agents/filestore-migration.md")
	case schemaLegacyV1435:
		// 继续执行离线迁移流程
	default:
		return fmt.Errorf("unknown schema state %q", state)
	}
	env, err := newMigrateEnv(opt, cfg, db, root)
	if err != nil {
		return err
	}
	return env.runPhase(ctx)
}

// noteFresh 空库：无需离线迁移，启动应用自动建目标三表。
func noteFresh() error {
	fmt.Println("[filestore-migrate] database has no filestore tables (fresh): start the app and filestore.Init will AutoMigrate the three target tables")
	return nil
}

// noteTarget 目标三表：无需迁移，只做一次 filestore.Migrate 校验/补齐。
func noteTarget(db *gorm.DB) error {
	fmt.Println("[filestore-migrate] database already has the target three-table schema: no offline migration needed")
	if err := filestore.Migrate(db); err != nil {
		return fmt.Errorf("validate target schema: %w", err)
	}
	return nil
}

// migrateEnv 是一次离线迁移所需的上下文。
type migrateEnv struct {
	opt        *options
	db         *gorm.DB
	reader     backfill.ObjectReader
	stagingSQL string
}

// newMigrateEnv 初始化 storage 驱动与迁移环境。
func newMigrateEnv(opt *options, cfg *config.Config, db *gorm.DB, root string) (*migrateEnv, error) {
	st, err := storage.New(cfg.FileStorage.Driver, cfg.FileStorage.Storage)
	if err != nil {
		return nil, fmt.Errorf("init storage: %w", err)
	}
	stagingSQL := opt.stagingSQL
	if stagingSQL == "" {
		if root == "" {
			return nil, errors.New("cannot locate repo root (go.work not found); pass -staging-sql")
		}
		stagingSQL = filepath.Join(root, "scripts", "sql", "filestore_v1437_staging.sql")
	}
	return &migrateEnv{
		opt:        opt,
		db:         db,
		reader:     &storageObjectReader{st: st},
		stagingSQL: stagingSQL,
	}, nil
}

// runPhase 分发到具体迁移阶段。
func (e *migrateEnv) runPhase(ctx context.Context) error {
	switch e.opt.phase {
	case phasePrecheck:
		return e.phasePrecheck(ctx)
	case phaseInit:
		return execSQLFile(e.db, e.stagingSQL)
	case phaseApply:
		return e.phaseApply(ctx)
	case phaseVerify:
		return e.phaseVerify(ctx)
	case phaseSwitch:
		return e.phaseSwitch(ctx)
	case phaseAll:
		return e.phaseAll(ctx)
	default:
		return fmt.Errorf("unknown phase %q", e.opt.phase)
	}
}

// precheckAndPrint 执行只读预检并打印报告。
func (e *migrateEnv) precheckAndPrint(ctx context.Context) (*backfill.Report, error) {
	rep, err := runPrecheck(ctx, e.db, e.reader)
	if err != nil {
		return nil, err
	}
	printReport(rep)
	return rep, nil
}

// phasePrecheck 只读预检。
func (e *migrateEnv) phasePrecheck(ctx context.Context) error {
	rep, err := e.precheckAndPrint(ctx)
	if err != nil {
		return err
	}
	return blockIfUnsafe(rep)
}

// phaseApply 预检并写 staging（幂等）。
func (e *migrateEnv) phaseApply(ctx context.Context) error {
	rep, err := e.precheckAndPrint(ctx)
	if err != nil {
		return err
	}
	if err := blockIfUnsafe(rep); err != nil {
		return err
	}
	if err := backfill.Apply(ctx, e.db, rep, backfill.Options{}); err != nil {
		return fmt.Errorf("apply: %w", err)
	}
	// backfill.Apply 不写 created_at/updated_at；按旧 core_file 原值回填 staging（含 NULL，不伪造）。
	if err := backfillFileTimestamps(e.db); err != nil {
		return err
	}
	fmt.Println("[filestore-migrate] apply done: staging tables written (idempotent)")
	return nil
}

// phaseVerify 预检并对账 staging。
func (e *migrateEnv) phaseVerify(ctx context.Context) error {
	rep, err := e.precheckAndPrint(ctx)
	if err != nil {
		return err
	}
	if err := blockIfUnsafe(rep); err != nil {
		return err
	}
	// 幂等回填旧文件时间戳，兼容先前只跑过旧版 apply 的 staging。
	if err := backfillFileTimestamps(e.db); err != nil {
		return err
	}
	return verifyStaging(ctx, e.db, rep)
}

// phaseSwitch 预检、对账后切换表名与索引。
func (e *migrateEnv) phaseSwitch(ctx context.Context) error {
	rep, err := e.precheckAndPrint(ctx)
	if err != nil {
		return err
	}
	if err := blockIfUnsafe(rep); err != nil {
		return err
	}
	// 幂等回填旧文件时间戳后再对账/切换。
	if err := backfillFileTimestamps(e.db); err != nil {
		return err
	}
	if err := verifyStaging(ctx, e.db, rep); err != nil {
		return err
	}
	return switchSchema(e.db)
}

// phaseAll 串行完成迁移全流程。
func (e *migrateEnv) phaseAll(ctx context.Context) error {
	rep, err := e.precheckAndPrint(ctx)
	if err != nil {
		return err
	}
	if err := blockIfUnsafe(rep); err != nil {
		return err
	}
	if err := execSQLFile(e.db, e.stagingSQL); err != nil {
		return fmt.Errorf("init staging: %w", err)
	}
	if err := backfill.Apply(ctx, e.db, rep, backfill.Options{}); err != nil {
		return fmt.Errorf("apply: %w", err)
	}
	if err := backfillFileTimestamps(e.db); err != nil {
		return err
	}
	if err := verifyStaging(ctx, e.db, rep); err != nil {
		return err
	}
	return switchSchema(e.db)
}

// storageObjectReader 通过 storage 驱动回读对象字节，供 backfill 计算实际 SHA-256/大小/MIME。
type storageObjectReader struct {
	st storage.Storage
}

// Open 按 storage_uri（file:///bucket/key 或 s3://bucket/key）读取对象内容。
func (r *storageObjectReader) Open(ctx context.Context, storageURI string) (io.ReadCloser, error) {
	_, bucket, key, err := storage.ParseURI(storageURI)
	if err != nil {
		return nil, fmt.Errorf("parse storage_uri %q: %w", storageURI, err)
	}
	if key == "" {
		return nil, fmt.Errorf("storage_uri %q has empty key", storageURI)
	}
	out, err := r.st.GetObject(ctx, bucket, key)
	if err != nil {
		return nil, fmt.Errorf("open storage object %q: %w", storageURI, err)
	}
	return out.Body, nil
}

// runPrecheck 执行只读预检（不写任何表）。
func runPrecheck(ctx context.Context, db *gorm.DB, reader backfill.ObjectReader) (*backfill.Report, error) {
	rep, err := backfill.Precheck(ctx, db, reader, backfill.Options{})
	if err != nil {
		return nil, fmt.Errorf("precheck: %w", err)
	}
	return rep, nil
}

// printReport 打印预检摘要（含全部异常，供人工核对）。
func printReport(rep *backfill.Report) {
	summary := map[string]any{
		"scanned_files":   rep.ScannedFiles,
		"completed_files": rep.CompletedFiles,
		"soft_deleted":    rep.SoftDeleted,
		"in_flight":       rep.InFlight,
		"planned_blobs":   len(rep.Blobs),
		"planned_files":   len(rep.Files),
		"anomalies":       rep.Anomalies,
		"blocking":        rep.HasBlocking(),
	}
	raw, _ := json.MarshalIndent(summary, "", "  ")
	fmt.Println(string(raw))
}

// blockIfUnsafe 在存在阻断异常或在途旧文件时拒绝继续（避免静默丢数据）。
func blockIfUnsafe(rep *backfill.Report) error {
	if rep.HasBlocking() {
		return errors.New("precheck has blocking anomalies (unreadable/invalid_uri/missing_blob/hash_mismatch): resolve them and rerun precheck before apply/switch")
	}
	if rep.InFlight > 0 {
		return fmt.Errorf("precheck found %d in-flight legacy file(s) (status != completed): stop writers and terminate/complete them before switching", rep.InFlight)
	}
	return nil
}

// verifyStaging 对账 staging 表与迁移计划（数量 / FileID 集合 / 哈希唯一）。
func verifyStaging(ctx context.Context, db *gorm.DB, rep *backfill.Report) error {
	res, err := backfill.Verify(ctx, db, rep, backfill.Options{})
	if err != nil {
		return fmt.Errorf("verify: %w", err)
	}
	fmt.Printf("[filestore-migrate] verify: ok=%v staging_blobs=%d (expected %d) staging_files=%d (expected %d) problems=%v\n",
		res.OK, res.StagingBlobs, res.ExpectedBlobs, res.StagingFiles, res.ExpectedFiles, res.Problems)
	if !res.OK {
		return fmt.Errorf("verify failed: %s", strings.Join(res.Problems, "; "))
	}
	if err := verifyStagingFileIDs(db, rep); err != nil {
		return err
	}
	return verifyFileTimestamps(db)
}

// backfillFileTimestampsSQL 从旧 core_file 按 id 回填 staging core_file_new 的 created_at/updated_at。
//
// golib backfill.Apply 的 FilePlan 只写 id/app_id/blob_id/name/scene/deleted_at，不写时间戳；
// 若不回填，迁移后的历史文件创建/更新时间会变成 NULL（详情输出 0001-01-01T00:00:00Z）。
// 这里按旧值原样回填（旧值为 NULL 时保留 NULL，不用 now()/零值伪造），并用
// IS DISTINCT FROM 仅更新不一致行，可重复执行。
const backfillFileTimestampsSQL = `
UPDATE core_file_new AS n
   SET created_at = o.created_at,
       updated_at = o.updated_at
  FROM core_file AS o
 WHERE o.id = n.id
   AND (n.created_at IS DISTINCT FROM o.created_at OR n.updated_at IS DISTINCT FROM o.updated_at)`

// backfillFileTimestamps 在 staging 三表建好且 Apply 之后，按旧 core_file 回填文件时间戳（幂等）。
func backfillFileTimestamps(db *gorm.DB) error {
	if !db.Migrator().HasTable("core_file_new") {
		return errors.New("staging table core_file_new not found; run -phase init and -phase apply first")
	}
	res := db.Exec(backfillFileTimestampsSQL)
	if res.Error != nil {
		return fmt.Errorf("backfill file timestamps: %w", res.Error)
	}
	fmt.Printf("[filestore-migrate] file timestamps backfilled from legacy core_file: updated_rows=%d (legacy NULL preserved)\n", res.RowsAffected)
	return nil
}

// verifyFileTimestamps 校验 staging core_file_new 的 created_at/updated_at 与旧 core_file 逐行一致。
//
// 旧值为 NULL 时要求 staging 也为 NULL（保留原值，不伪造）；旧值非 NULL 而 staging 为 NULL
// 或两者不等都会被判定为不一致并阻断切换。
func verifyFileTimestamps(db *gorm.DB) error {
	var mismatches int64
	if err := db.Raw(`
SELECT count(*)
  FROM core_file_new AS n
  JOIN core_file AS o ON o.id = n.id
 WHERE n.created_at IS DISTINCT FROM o.created_at
    OR n.updated_at IS DISTINCT FROM o.updated_at`).Scan(&mismatches).Error; err != nil {
		return fmt.Errorf("verify file timestamps: %w", err)
	}
	if mismatches > 0 {
		return fmt.Errorf("verify failed: %d staging file row(s) have created_at/updated_at not matching legacy core_file (run -phase apply or -phase verify to backfill)", mismatches)
	}
	var stagedRows, nullTimestamps int64
	if err := db.Raw(`SELECT count(*) FROM core_file_new`).Scan(&stagedRows).Error; err != nil {
		return fmt.Errorf("verify file timestamps: count staging rows: %w", err)
	}
	if err := db.Raw(`SELECT count(*) FROM core_file_new WHERE created_at IS NULL OR updated_at IS NULL`).Scan(&nullTimestamps).Error; err != nil {
		return fmt.Errorf("verify file timestamps: count null timestamps: %w", err)
	}
	fmt.Printf("[filestore-migrate] verify: file timestamps match legacy core_file (rows=%d, preserved_null_timestamps=%d)\n", stagedRows, nullTimestamps)
	return nil
}

// verifyStagingFileIDs 核对 staging FileID 集合与迁移计划完全一致，避免「数量相同但内容不同」。
func verifyStagingFileIDs(db *gorm.DB, rep *backfill.Report) error {
	var ids []string
	if err := db.Table("core_file_new").Pluck("id", &ids).Error; err != nil {
		return fmt.Errorf("verify: read staging file ids: %w", err)
	}
	if len(ids) != len(rep.Files) {
		return fmt.Errorf("verify failed: staging file id count %d != planned %d", len(ids), len(rep.Files))
	}
	planned := make(map[string]bool, len(rep.Files))
	for _, f := range rep.Files {
		planned[f.FileID] = true
	}
	for _, id := range ids {
		if !planned[id] {
			return fmt.Errorf("verify failed: unexpected staging file id %s", id)
		}
	}
	fmt.Println("[filestore-migrate] verify: staging file id set matches migration plan")
	return nil
}

// execSQLFile 逐条执行 staging 建表 SQL（只支持本文件约定的整行 -- 注释与 ; 分隔）。
func execSQLFile(db *gorm.DB, path string) error {
	//nolint:gosec // SQL 路径来自 -staging-sql 或仓库内固定路径，仅由运维人员显式指定。
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read staging sql: %w", err)
	}
	stmts := splitSQLStatements(string(raw))
	if len(stmts) == 0 {
		return fmt.Errorf("staging sql %s has no statements", path)
	}
	for i, stmt := range stmts {
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("exec staging statement %d: %w", i+1, err)
		}
	}
	fmt.Printf("[filestore-migrate] staging tables ready (%d statements from %s)\n", len(stmts), path)
	return nil
}

// splitSQLStatements 去掉整行 -- 注释后按 ; 拆分非空语句。
//
// 本工具只用于执行 scripts/sql/filestore_v1437_staging.sql（语句内不含 ASCII 分号），
// 不构成通用 SQL 解析器。
func splitSQLStatements(raw string) []string {
	var b strings.Builder
	for line := range strings.SplitSeq(raw, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "--") {
			continue
		}
		b.WriteString(line)
		b.WriteString("\n")
	}
	parts := strings.Split(b.String(), ";")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// schemaFlags 是从数据库读出的 schema 事实（表存在性 + 关键列存在性）。
type schemaFlags struct {
	hasBlob            bool
	hasFile            bool
	hasUpload          bool
	uploadHasMode      bool
	uploadHasUploadID  bool
	uploadHasOldMarker bool
	fileHasBlobID      bool
	blobHasLegacy      bool
	fileHasLegacy      bool
}

// readSchemaFlags 按表 + 列读取 schema 事实。
//
// ⚠ 新版 core_file_upload 复用了旧表名：必须看列（新版有 mode，旧版有 upload_id），
// 不能只用 HasTable("core_file_upload") 判旧 schema。
func readSchemaFlags(db *gorm.DB) schemaFlags {
	m := db.Migrator()
	f := schemaFlags{
		hasBlob:   m.HasTable("core_file_blob"),
		hasFile:   m.HasTable("core_file"),
		hasUpload: m.HasTable("core_file_upload"),
	}
	if f.hasBlob {
		f.blobHasLegacy = m.HasColumn("core_file_blob", "app_id") || m.HasColumn("core_file_blob", "updated_at")
	}
	if f.hasFile {
		f.fileHasBlobID = m.HasColumn("core_file", "blob_id")
		f.fileHasLegacy = m.HasColumn("core_file", "status") || m.HasColumn("core_file", "mime_type") ||
			m.HasColumn("core_file", "content_hash") || m.HasColumn("core_file", "multipart_upload_id")
	}
	if f.hasUpload {
		f.uploadHasMode = m.HasColumn("core_file_upload", "mode")
		f.uploadHasUploadID = m.HasColumn("core_file_upload", "upload_id")
		f.uploadHasOldMarker = !f.uploadHasMode && f.uploadHasUploadID
	}
	return f
}

// isTarget 是否已是 v1.43.7 目标三表结构。
func (f schemaFlags) isTarget() bool {
	return f.hasBlob && f.hasFile && f.hasUpload && f.uploadHasMode &&
		!f.uploadHasUploadID && !f.blobHasLegacy && !f.fileHasLegacy
}

// isLegacyTwoTable 是否 v1.43.5/v1.43.6 两表结构。
func (f schemaFlags) isLegacyTwoTable() bool {
	return f.hasBlob && f.hasFile && !f.hasUpload && (f.blobHasLegacy || f.fileHasLegacy)
}

// classifySchema 按表 + 列识别当前 filestore schema。
func classifySchema(db *gorm.DB) schemaState {
	f := readSchemaFlags(db)
	switch {
	case !f.hasBlob && !f.hasFile && !f.hasUpload:
		return schemaEmpty
	case f.uploadHasOldMarker:
		// 旧 core_file_upload（pre-v1.43.5 命名）：有新 blob/file 混合则视为不支持。
		if f.hasBlob || f.fileHasBlobID {
			return schemaMixed
		}
		return schemaLegacyPre1435
	case f.isTarget():
		return schemaTarget
	case f.isLegacyTwoTable():
		return schemaLegacyV1435
	default:
		return schemaMixed
	}
}

// switchSchema 完成旧两表 → 目标三表的切换（事务内改索引名与表名），随后用 filestore.Migrate 校验。
//
// 相比 golib global_dedup/postgres.sql 的切换 SQL，多一步「旧索引统一加 legacy_ 前缀」：
// 旧 core_file 的 idx_core_file_blob_id / idx_core_file_deleted_at 与目标索引同名，
// PostgreSQL 索引名 schema 内全局唯一，不先释放旧名会导致目标索引改名冲突。
func switchSchema(db *gorm.DB) error {
	if state := classifySchema(db); state != schemaLegacyV1435 {
		return fmt.Errorf("switch requires legacy two-table schema, got %s", state)
	}
	if err := checkSwitchTables(db); err != nil {
		return err
	}
	if err := db.Transaction(renameForSwitch); err != nil {
		return fmt.Errorf("switch tables: %w", err)
	}
	// 切换后校验目标三表（Migrate 只做幂等校验/补齐，不会转换旧表）。
	if err := filestore.Migrate(db); err != nil {
		return fmt.Errorf("validate target schema after switch: %w", err)
	}
	fmt.Println("[filestore-migrate] switch done; target three-table schema validated by filestore.Migrate")
	return nil
}

// checkSwitchTables 确认 staging 三表齐全，且目标表名与 legacy 名未被占用。
func checkSwitchTables(db *gorm.DB) error {
	m := db.Migrator()
	for _, table := range []string{"core_file_blob_new", "core_file_new", "core_file_upload_new"} {
		if !m.HasTable(table) {
			return fmt.Errorf("staging table %s not found; run -phase init and -phase apply first", table)
		}
	}
	for _, table := range []string{"core_file_blob_legacy", "core_file_legacy", "core_file_upload"} {
		if m.HasTable(table) {
			return fmt.Errorf("table %s already exists; refusing to switch", table)
		}
	}
	return nil
}

// renameForSwitch 在事务内完成索引与表名切换。
func renameForSwitch(tx *gorm.DB) error {
	// 1) 旧表上的索引统一加 legacy_ 前缀，释放经典名字。
	if err := renameIndexesForTables(tx, []string{"core_file_blob", "core_file"},
		func(name string) string { return "legacy_" + name }); err != nil {
		return err
	}
	// 2) staging 索引改回目标名字（去 _new / _new_pkey -> _pkey）。
	if err := renameIndexesForTables(tx,
		[]string{"core_file_blob_new", "core_file_new", "core_file_upload_new"},
		targetIndexName); err != nil {
		return err
	}
	// 3) 表改名：旧表保留为 *_legacy 备查，staging 转正。
	renames := [][2]string{
		{"core_file_blob", "core_file_blob_legacy"},
		{"core_file", "core_file_legacy"},
		{"core_file_blob_new", "core_file_blob"},
		{"core_file_new", "core_file"},
		{"core_file_upload_new", "core_file_upload"},
	}
	for _, r := range renames {
		stmt := "ALTER TABLE " + quoteIdent(r[0]) + " RENAME TO " + quoteIdent(r[1])
		if err := tx.Exec(stmt).Error; err != nil {
			return fmt.Errorf("rename table %s -> %s: %w", r[0], r[1], err)
		}
	}
	return nil
}

// pgIndexRow 是 pg_indexes 查询结果。
type pgIndexRow struct {
	Indexname string
}

// renameIndexesForTables 把指定表上的所有索引按 rename 规则改名（事务内）。
func renameIndexesForTables(tx *gorm.DB, tables []string, rename func(string) string) error {
	var rows []pgIndexRow
	if err := tx.Raw(
		`SELECT indexname FROM pg_indexes WHERE schemaname = current_schema() AND tablename IN ?`, tables,
	).Scan(&rows).Error; err != nil {
		return fmt.Errorf("list indexes for %v: %w", tables, err)
	}
	for _, row := range rows {
		newName := rename(row.Indexname)
		if newName == "" || newName == row.Indexname {
			continue
		}
		var exists int64
		if err := tx.Raw(
			`SELECT count(*) FROM pg_indexes WHERE schemaname = current_schema() AND indexname = ?`, newName,
		).Scan(&exists).Error; err != nil {
			return fmt.Errorf("check index name %s: %w", newName, err)
		}
		if exists > 0 {
			return fmt.Errorf("rename index %s -> %s: target name already exists", row.Indexname, newName)
		}
		stmt := "ALTER INDEX " + quoteIdent(row.Indexname) + " RENAME TO " + quoteIdent(newName)
		if err := tx.Exec(stmt).Error; err != nil {
			return fmt.Errorf("rename index %s -> %s: %w", row.Indexname, newName, err)
		}
	}
	return nil
}

// targetIndexName 把 staging 索引名还原为目标索引名。
func targetIndexName(name string) string {
	if base, ok := strings.CutSuffix(name, "_new_pkey"); ok {
		return base + "_pkey"
	}
	base, _ := strings.CutSuffix(name, "_new")
	return base
}

// quoteIdent 按 PostgreSQL 规则引用标识符。
func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
