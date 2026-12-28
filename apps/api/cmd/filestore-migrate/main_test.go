//go:build integration

// 迁移工具的集成测试：依赖本地 PostgreSQL（可用 FILESTORE_MIGRATE_TEST_DSN 覆盖管理员 DSN），
// 每个用例创建独立临时数据库并在结束后删除，不触碰 demo 库。
package main

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/morehao/ark-go-starter/apps/api/config"
	"github.com/morehao/golib/dbaccess/dbgorm"
	"github.com/morehao/golib/filestore/migrations/backfill"
)

// testObjectReader 是内存对象读取器，避免测试依赖真实存储目录。
type testObjectReader map[string]string

// Open 按 storage_uri 返回测试对象内容。
func (m testObjectReader) Open(_ context.Context, storageURI string) (io.ReadCloser, error) {
	content, ok := m[storageURI]
	if !ok {
		return nil, fmt.Errorf("test object not found: %s", storageURI)
	}
	return io.NopCloser(strings.NewReader(content)), nil
}

// withTempDatabase 创建一个临时 PostgreSQL 库并在用例结束时删除；fn 在独立连接上执行。
func withTempDatabase(t *testing.T, fn func(db *gorm.DB)) {
	t.Helper()
	adminDSN := os.Getenv("FILESTORE_MIGRATE_TEST_DSN")
	if adminDSN == "" {
		adminDSN = "postgres://postgres:123456@127.0.0.1:5432/postgres?sslmode=disable&TimeZone=Asia/Shanghai"
	}
	admin, err := dbgorm.New(&dbgorm.Config{
		DSN:     adminDSN,
		Service: "filestore-migrate-test-admin",
	}, dbgorm.WithLogConfig(quietDBLogConfig()))
	require.NoError(t, err)
	adminSQL, err := admin.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = adminSQL.Close() })

	dbName := fmt.Sprintf("demo_filestore_migrate_it_%d", time.Now().UnixNano())
	require.NoError(t, admin.Exec("CREATE DATABASE "+quoteIdent(dbName)).Error)

	dbDSN, err := dsnWithDatabase(adminDSN, dbName)
	require.NoError(t, err)
	db, err := dbgorm.New(&dbgorm.Config{
		DSN:     dbDSN,
		Service: "filestore-migrate-test",
	}, dbgorm.WithLogConfig(quietDBLogConfig()))
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = sqlDB.Close()
		_ = admin.Exec(
			`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = ? AND pid <> pg_backend_pid()`, dbName,
		).Error
		if derr := admin.Exec("DROP DATABASE IF EXISTS " + quoteIdent(dbName)).Error; derr != nil {
			t.Logf("drop temp database %s failed: %v", dbName, derr)
		}
	})
	fn(db)
}

// dsnWithDatabase 替换 DSN 中的数据库名。
func dsnWithDatabase(dsn, dbName string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", err
	}
	u.Path = "/" + dbName
	return u.String(), nil
}

// execLegacyDDL 建 v1.43.5 旧两表（可指定两种来源的 pkey 名）。
func execLegacyDDL(t *testing.T, db *gorm.DB, blobPKey, filePKey string) {
	t.Helper()
	stmts := []string{
		fmt.Sprintf(`CREATE TABLE core_file_blob (
			id varchar(36) NOT NULL,
			created_at timestamptz NOT NULL,
			updated_at timestamptz NOT NULL,
			app_id varchar(64) NOT NULL DEFAULT '',
			content_hash varchar(64) NOT NULL DEFAULT '',
			size bigint NOT NULL DEFAULT 0,
			storage_uri varchar(512) NOT NULL DEFAULT '',
			CONSTRAINT %s PRIMARY KEY (id)
		)`, quoteIdent(blobPKey)),
		`CREATE UNIQUE INDEX uk_app_content_hash ON core_file_blob (app_id, content_hash)`,
		fmt.Sprintf(`CREATE TABLE core_file (
			id varchar(36) NOT NULL,
			created_at timestamptz,
			updated_at timestamptz,
			deleted_at timestamptz,
			app_id varchar(64) NOT NULL DEFAULT '',
			blob_id varchar(36) NOT NULL DEFAULT '',
			multipart_upload_id varchar(128) NOT NULL DEFAULT '',
			name varchar(256) NOT NULL DEFAULT '',
			mime_type varchar(128) NOT NULL DEFAULT '',
			status varchar(32) NOT NULL DEFAULT 'uploading',
			scene varchar(64) NOT NULL DEFAULT '',
			CONSTRAINT %s PRIMARY KEY (id)
		)`, quoteIdent(filePKey)),
		`CREATE INDEX idx_core_file_blob_id ON core_file (blob_id)`,
		`CREATE INDEX idx_core_file_multipart_upload_id ON core_file (multipart_upload_id)`,
		`CREATE INDEX idx_core_file_status ON core_file (status)`,
		`CREATE INDEX idx_core_file_scene ON core_file (scene)`,
		`CREATE INDEX idx_core_file_deleted_at ON core_file (deleted_at)`,
	}
	for _, stmt := range stmts {
		require.NoError(t, db.Exec(stmt).Error, stmt)
	}
}

// seedLegacyData 写入 2 条同内容不同旧哈希的 Blob 与 3 条 File（含软删除），时间戳固定便于断言。
func seedLegacyData(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.Exec(`INSERT INTO core_file_blob
		(id, created_at, updated_at, app_id, content_hash, size, storage_uri) VALUES
		('b-old','2025-01-01T00:00:00Z','2025-01-01T00:00:00Z','app-a','legacy-fp-1',4,'mem://one'),
		('b-new','2025-01-01T01:00:00Z','2025-01-01T01:00:00Z','app-b','legacy-fp-2',4,'mem://two')`).Error)
	require.NoError(t, db.Exec(`INSERT INTO core_file
		(id, created_at, updated_at, deleted_at, app_id, blob_id, multipart_upload_id, name, mime_type, status, scene) VALUES
		('f1','2025-01-02T03:04:05Z','2025-02-03T04:05:06Z',NULL,'app-a','b-old','','a.txt','text/plain','completed','s'),
		('f2','2025-03-04T05:06:07Z','2025-04-05T06:07:08Z',NULL,'app-b','b-new','','b.txt','text/plain','completed','s'),
		('f3','2025-05-06T07:08:09Z','2025-06-07T08:09:10Z','2025-05-01T00:00:00Z','app-a','b-old','','c.txt','text/plain','completed','s')`).Error)
}

// assertTimestampsMatchLegacy 断言目标/staging 表的 created_at/updated_at 与旧表逐行一致。
func assertTimestampsMatchLegacy(t *testing.T, db *gorm.DB, targetTable, legacyTable string) {
	t.Helper()
	var mismatches int64
	query := fmt.Sprintf(`SELECT count(*)
		FROM %s AS n JOIN %s AS o ON o.id = n.id
		WHERE n.created_at IS DISTINCT FROM o.created_at
		   OR n.updated_at IS DISTINCT FROM o.updated_at`,
		quoteIdent(targetTable), quoteIdent(legacyTable))
	require.NoError(t, db.Raw(query).Scan(&mismatches).Error)
	assert.Zero(t, mismatches, "%s 的 created_at/updated_at 必须与 %s 完全一致", targetTable, legacyTable)
}

// TestMigrateBackfillsLegacyFileTimestamps 覆盖旧两表完整迁移：
// backfill.Apply 后未回填时间戳时 Verify 必须阻断；幂等回填后通过；切换后新旧表时间戳一致。
// 同时覆盖旧库主键索引的两种命名来源（fresh v1.43.5 / ≤v1.43.4 改名升级）。
func TestMigrateBackfillsLegacyFileTimestamps(t *testing.T) {
	cases := []struct {
		name     string
		blobPKey string
		filePKey string
	}{
		{"fresh_v1435_pkeys", "core_file_blob_pkey", "core_file_pkey"},
		{"upgraded_from_v1434_pkeys", "core_file_pkey", "core_file_upload_pkey"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withTempDatabase(t, func(db *gorm.DB) {
				execLegacyDDL(t, db, tc.blobPKey, tc.filePKey)
				seedLegacyData(t, db)

				ctx := context.Background()
				reader := testObjectReader{"mem://one": "data", "mem://two": "data"}
				rep, err := runPrecheck(ctx, db, reader)
				require.NoError(t, err)
				require.False(t, rep.HasBlocking())
				require.Zero(t, rep.InFlight)
				require.Len(t, rep.Blobs, 1, "同内容不同旧哈希应按回读实际 SHA-256 合并")
				require.Len(t, rep.Files, 3)

				stagingSQL := filepath.Join(config.RepoRoot(), "scripts", "sql", "filestore_v1437_staging.sql")
				require.NotEmpty(t, config.RepoRoot())
				require.NoError(t, execSQLFile(db, stagingSQL))
				require.NoError(t, backfill.Apply(ctx, db, rep, backfill.Options{}))

				// 复现评审阻塞项：backfill.Apply 不写 created_at/updated_at，Verify 必须失败。
				err = verifyStaging(ctx, db, rep)
				require.Error(t, err, "Apply 后未回填时间戳时 Verify 应阻断")
				require.Contains(t, err.Error(), "created_at/updated_at")

				// 幂等回填两次后通过；staging 时间戳与旧表一致。
				require.NoError(t, backfillFileTimestamps(db))
				require.NoError(t, backfillFileTimestamps(db))
				require.NoError(t, verifyStaging(ctx, db, rep))
				assertTimestampsMatchLegacy(t, db, "core_file_new", "core_file")

				// 切换后目标表仍保留旧时间戳（旧表已改名为 core_file_legacy）。
				require.NoError(t, switchSchema(db))
				assert.Equal(t, schemaTarget, classifySchema(db))
				assertTimestampsMatchLegacy(t, db, "core_file", "core_file_legacy")

				var softDeleted int64
				require.NoError(t, db.Raw(`SELECT count(*) FROM core_file WHERE id = 'f3' AND deleted_at = '2025-05-01T00:00:00Z'`).Scan(&softDeleted).Error)
				assert.EqualValues(t, 1, softDeleted, "软删除时间必须保留")

				var blobCount int64
				require.NoError(t, db.Raw(`SELECT count(*) FROM core_file_blob`).Scan(&blobCount).Error)
				assert.EqualValues(t, 1, blobCount, "同内容 Blob 应合并为一条")

				var legacyTables int64
				require.NoError(t, db.Raw(`SELECT count(*) FROM information_schema.tables
					WHERE table_schema = current_schema() AND table_name IN ('core_file_blob_legacy','core_file_legacy')`).Scan(&legacyTables).Error)
				assert.EqualValues(t, 2, legacyTables, "旧两表应保留为 *_legacy")
			})
		})
	}
}

// TestBackfillFileTimestampsPreservesLegacyNull 验证旧值为 NULL 时不伪造时间：staging 保持 NULL 且校验通过。
func TestBackfillFileTimestampsPreservesLegacyNull(t *testing.T) {
	withTempDatabase(t, func(db *gorm.DB) {
		execLegacyDDL(t, db, "core_file_blob_pkey", "core_file_pkey")
		stagingSQL := filepath.Join(config.RepoRoot(), "scripts", "sql", "filestore_v1437_staging.sql")
		require.NotEmpty(t, config.RepoRoot())
		require.NoError(t, execSQLFile(db, stagingSQL))

		require.NoError(t, db.Exec(`INSERT INTO core_file
			(id, created_at, updated_at, blob_id, name, mime_type, status, scene) VALUES
			('f-null', NULL, NULL, '', 'n.txt', 'text/plain', 'completed', 's')`).Error)
		// 模拟 staging 时间戳不是旧值（如被写成 now()）：回填必须还原为旧 NULL，而不是保留伪造值。
		require.NoError(t, db.Exec(`INSERT INTO core_file_new
			(id, created_at, updated_at, blob_id, name, scene) VALUES
			('f-null', now(), now(), '', 'n.txt', 's')`).Error)

		require.NoError(t, backfillFileTimestamps(db))
		var preserved int64
		require.NoError(t, db.Raw(`SELECT count(*) FROM core_file_new
			WHERE id = 'f-null' AND created_at IS NULL AND updated_at IS NULL`).Scan(&preserved).Error)
		assert.EqualValues(t, 1, preserved, "旧值为 NULL 时 staging 必须保持 NULL（不伪造时间）")
		require.NoError(t, verifyFileTimestamps(db))
	})
}
