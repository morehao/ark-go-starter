-- ============================================================================
-- filestore v1.43.7 全局去重三表：切换与回退（旧两表 v1.43.5/v1.43.6 → 三表）
--
-- 前置：已按 docs/agents/filestore-migration.md 完成停写备份、Precheck、Apply、Verify，
-- 且 Verify.OK == true。推荐直接使用迁移工具完成切换：
--   go run ./apps/api/cmd/filestore-migrate -phase switch
-- 本文件是等价的手工 SQL 参考（供 DBA 审阅或无法跑 Go 工具时执行）。
--
-- 为什么比 golib global_dedup/postgres.sql 多一段「旧索引改名」：
-- 旧 core_file 上的 idx_core_file_blob_id / idx_core_file_deleted_at 与目标三表索引同名，
-- PostgreSQL 索引名在 schema 内全局唯一；新表改名后要改回这些名字，必须先释放旧名，
-- 否则 ALTER INDEX ... RENAME 会报 relation already exists。
-- ============================================================================

-- ========== 1) 切换（确认 Verify.OK 后执行） ==========
BEGIN;

-- 1.1 旧表索引统一加 legacy_ 前缀（只改索引名，不动表数据）
ALTER INDEX IF EXISTS core_file_pkey RENAME TO legacy_core_file_pkey;
ALTER INDEX IF EXISTS uk_app_content_hash RENAME TO legacy_uk_app_content_hash;
ALTER INDEX IF EXISTS uk_content_hash RENAME TO legacy_uk_content_hash;
ALTER INDEX IF EXISTS core_file_upload_pkey RENAME TO legacy_core_file_upload_pkey;
ALTER INDEX IF EXISTS idx_core_file_blob_id RENAME TO legacy_idx_core_file_blob_id;
ALTER INDEX IF EXISTS idx_core_file_deleted_at RENAME TO legacy_idx_core_file_deleted_at;
ALTER INDEX IF EXISTS idx_core_file_multipart_upload_id RENAME TO legacy_idx_core_file_multipart_upload_id;
ALTER INDEX IF EXISTS idx_core_file_scene RENAME TO legacy_idx_core_file_scene;
ALTER INDEX IF EXISTS idx_core_file_status RENAME TO legacy_idx_core_file_status;

-- 1.2 staging 索引改回目标名字（去掉 _new 后缀 / _new_pkey -> _pkey）
ALTER INDEX IF EXISTS uk_core_file_blob_storage_uri_new RENAME TO uk_core_file_blob_storage_uri;
ALTER INDEX IF EXISTS uk_core_file_blob_content_hash_new RENAME TO uk_core_file_blob_content_hash;
ALTER INDEX IF EXISTS idx_core_file_blob_id_new RENAME TO idx_core_file_blob_id;
ALTER INDEX IF EXISTS idx_core_file_deleted_at_new RENAME TO idx_core_file_deleted_at;
ALTER INDEX IF EXISTS uk_core_file_upload_file_id_new RENAME TO uk_core_file_upload_file_id;
ALTER INDEX IF EXISTS idx_core_file_upload_status_expires_at_new RENAME TO idx_core_file_upload_status_expires_at;
ALTER INDEX IF EXISTS idx_core_file_upload_deleted_at_new RENAME TO idx_core_file_upload_deleted_at;
ALTER INDEX IF EXISTS core_file_blob_new_pkey RENAME TO core_file_blob_pkey;
ALTER INDEX IF EXISTS core_file_new_pkey RENAME TO core_file_pkey;
ALTER INDEX IF EXISTS core_file_upload_new_pkey RENAME TO core_file_upload_pkey;

-- 1.3 表切换：旧表保留为 *_legacy，staging 转正
ALTER TABLE core_file_blob RENAME TO core_file_blob_legacy;
ALTER TABLE core_file RENAME TO core_file_legacy;
ALTER TABLE core_file_blob_new RENAME TO core_file_blob;
ALTER TABLE core_file_new RENAME TO core_file;
ALTER TABLE core_file_upload_new RENAME TO core_file_upload;

COMMIT;

-- 切换后启动应用（filestore.Migrate 会校验/补齐缺失索引），或运行：
--   go run ./apps/api/cmd/filestore-migrate -phase all
-- 应输出 already target schema。

-- ========== 2) 回退（仅停写状态；若切换后已有增量写入，先导出增量再回放，禁止直接覆盖） ==========
-- BEGIN;
-- ALTER TABLE core_file_blob RENAME TO core_file_blob_failed;
-- ALTER TABLE core_file RENAME TO core_file_failed;
-- ALTER TABLE core_file_upload RENAME TO core_file_upload_failed;
-- -- 目标表索引改名，释放经典名字
-- ALTER INDEX uk_core_file_blob_content_hash RENAME TO failed_uk_core_file_blob_content_hash;
-- ALTER INDEX uk_core_file_blob_storage_uri RENAME TO failed_uk_core_file_blob_storage_uri;
-- ALTER INDEX idx_core_file_blob_id RENAME TO failed_idx_core_file_blob_id;
-- ALTER INDEX idx_core_file_deleted_at RENAME TO failed_idx_core_file_deleted_at;
-- ALTER INDEX uk_core_file_upload_file_id RENAME TO failed_uk_core_file_upload_file_id;
-- ALTER INDEX idx_core_file_upload_status_expires_at RENAME TO failed_idx_core_file_upload_status_expires_at;
-- ALTER INDEX idx_core_file_upload_deleted_at RENAME TO failed_idx_core_file_upload_deleted_at;
-- ALTER INDEX core_file_blob_pkey RENAME TO failed_core_file_blob_pkey;
-- ALTER INDEX core_file_pkey RENAME TO failed_core_file_pkey;
-- ALTER INDEX core_file_upload_pkey RENAME TO failed_core_file_upload_pkey;
-- -- 旧表转回原名
-- ALTER TABLE core_file_blob_legacy RENAME TO core_file_blob;
-- ALTER TABLE core_file_legacy RENAME TO core_file;
-- -- 旧索引名还原
-- ALTER INDEX legacy_core_file_pkey RENAME TO core_file_pkey;
-- ALTER INDEX legacy_uk_app_content_hash RENAME TO uk_app_content_hash;
-- ALTER INDEX legacy_uk_content_hash RENAME TO uk_content_hash;
-- ALTER INDEX legacy_core_file_upload_pkey RENAME TO core_file_upload_pkey;
-- ALTER INDEX legacy_idx_core_file_blob_id RENAME TO idx_core_file_blob_id;
-- ALTER INDEX legacy_idx_core_file_deleted_at RENAME TO idx_core_file_deleted_at;
-- ALTER INDEX legacy_idx_core_file_multipart_upload_id RENAME TO idx_core_file_multipart_upload_id;
-- ALTER INDEX legacy_idx_core_file_scene RENAME TO idx_core_file_scene;
-- ALTER INDEX legacy_idx_core_file_status RENAME TO idx_core_file_status;
-- COMMIT;
