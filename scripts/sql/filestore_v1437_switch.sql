-- ============================================================================
-- filestore v1.43.7 全局去重三表：切换与回退（旧两表 v1.43.5/v1.43.6 → 三表）
--
-- 前置：已按 docs/agents/filestore-migration.md 完成停写备份、Precheck、Apply、Verify
-- （含旧文件 created_at/updated_at 回填与校验），且 Verify.OK == true。推荐直接使用迁移工具：
--   go run ./apps/api/cmd/filestore-migrate -phase switch
-- 本文件是与 Go 工具逻辑一致的手工 SQL 参考（供 DBA 审阅或无法跑 Go 工具时执行）。
--
-- 为什么比 golib global_dedup/postgres.sql 多一段「旧索引改名」：
-- 1) 旧 core_file 上的 idx_core_file_blob_id / idx_core_file_deleted_at 与目标索引同名，
--    PostgreSQL 索引名在 schema 内全局唯一；必须先释放旧名，否则目标索引改名会报
--    relation already exists。
-- 2) 旧两表的主键索引名有两种来源，必须都覆盖：
--    - fresh v1.43.5 自动建表：core_file_blob_pkey + core_file_pkey
--    - ≤v1.43.4 经 golib postgres.sql 改名升级：core_file_pkey + core_file_upload_pkey
--    否则 core_file_blob_new_pkey -> core_file_blob_pkey 会与旧 core_file_blob_pkey 冲突。
-- 因此这里与迁移工具 renameIndexesForTables 一样，动态把旧表上全部索引加 legacy_ 前缀。
-- ============================================================================

-- ========== 1) 切换（确认 Verify.OK 且时间戳回填后可执行） ==========
BEGIN;

-- 1.1 旧表索引统一加 legacy_ 前缀（只改索引名，不动表数据；覆盖所有旧索引/两种 pkey 来源）
DO $$
DECLARE
  r record;
BEGIN
  FOR r IN
    SELECT indexname
      FROM pg_indexes
     WHERE schemaname = current_schema()
       AND tablename IN ('core_file_blob', 'core_file')
  LOOP
    IF EXISTS (
      SELECT 1 FROM pg_indexes
       WHERE schemaname = current_schema()
         AND indexname = 'legacy_' || r.indexname
    ) THEN
      RAISE EXCEPTION 'legacy index name already exists: %', 'legacy_' || r.indexname;
    END IF;
    EXECUTE format('ALTER INDEX %I RENAME TO %I', r.indexname, 'legacy_' || r.indexname);
  END LOOP;
END $$;

-- 1.2 staging 索引改回目标名字（去 _new / _new_pkey -> _pkey；与迁移工具 targetIndexName 一致）
DO $$
DECLARE
  r record;
  new_name text;
BEGIN
  FOR r IN
    SELECT indexname
      FROM pg_indexes
     WHERE schemaname = current_schema()
       AND tablename IN ('core_file_blob_new', 'core_file_new', 'core_file_upload_new')
  LOOP
    new_name := regexp_replace(r.indexname, '_new_pkey$', '_pkey');
    new_name := regexp_replace(new_name, '_new$', '');
    IF new_name <> r.indexname THEN
      EXECUTE format('ALTER INDEX %I RENAME TO %I', r.indexname, new_name);
    END IF;
  END LOOP;
END $$;

-- 1.3 表切换：旧表保留为 *_legacy，staging 转正
ALTER TABLE core_file_blob RENAME TO core_file_blob_legacy;
ALTER TABLE core_file RENAME TO core_file_legacy;
ALTER TABLE core_file_blob_new RENAME TO core_file_blob;
ALTER TABLE core_file_new RENAME TO core_file;
ALTER TABLE core_file_upload_new RENAME TO core_file_upload;

COMMIT;

-- 切换后启动应用（filestore.Migrate 会校验/补齐缺失索引），或运行：
--   go run ./apps/api/cmd/filestore-migrate -phase precheck
-- 应输出 schema=target-v1.43.7-three-table。

-- ========== 2) 回退（仅停写状态；若切换后已有增量写入，先导出增量再回放，禁止直接覆盖） ==========
-- BEGIN;
-- ALTER TABLE core_file_blob RENAME TO core_file_blob_failed;
-- ALTER TABLE core_file RENAME TO core_file_failed;
-- ALTER TABLE core_file_upload RENAME TO core_file_upload_failed;
-- -- 目标表索引统一加 failed_ 前缀，释放经典名字
-- DO $$
-- DECLARE r record;
-- BEGIN
--   FOR r IN
--     SELECT indexname FROM pg_indexes
--      WHERE schemaname = current_schema()
--        AND tablename IN ('core_file_blob_failed', 'core_file_failed', 'core_file_upload_failed')
--   LOOP
--     EXECUTE format('ALTER INDEX %I RENAME TO %I', r.indexname, 'failed_' || r.indexname);
--   END LOOP;
-- END $$;
-- -- 旧表转回原名
-- ALTER TABLE core_file_blob_legacy RENAME TO core_file_blob;
-- ALTER TABLE core_file_legacy RENAME TO core_file;
-- -- 旧索引去掉 legacy_ 前缀还原
-- DO $$
-- DECLARE r record;
-- BEGIN
--   FOR r IN
--     SELECT indexname FROM pg_indexes
--      WHERE schemaname = current_schema()
--        AND tablename IN ('core_file_blob', 'core_file')
--        AND left(indexname, 7) = 'legacy_'
--   LOOP
--     EXECUTE format('ALTER INDEX %I RENAME TO %I', r.indexname, substring(r.indexname from 8));
--   END LOOP;
-- END $$;
-- COMMIT;
