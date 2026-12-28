-- ============================================================================
-- filestore v1.43.7 全局去重三表：staging 建表（表名与索引名带 _new 后缀）
--
-- 来源：golib filestore/migrations/global_dedup/postgres.sql 的「建 staging 表」段。
-- 用法（旧版两表库 v1.43.5/v1.43.6 → 三表 core_file_blob / core_file / core_file_upload）：
--   1. 停写并备份数据库；
--   2. 执行本脚本建 staging 表（迁移工具 apps/api/cmd/filestore-migrate 会自动执行；
--      也可手工 psql -d <db> -f scripts/sql/filestore_v1437_staging.sql）；
--   3. 运行迁移工具 apply → verify → switch（见 docs/agents/filestore-migration.md）。
--
-- 本脚本幂等（IF NOT EXISTS），只建空 staging 表，不修改、不删除任何旧表。
-- ============================================================================

CREATE TABLE IF NOT EXISTS "core_file_blob_new" (
  "id" varchar(36),
  "created_at" timestamptz NOT NULL,
  "content_hash" varchar(64) NOT NULL,
  "size" bigint NOT NULL DEFAULT 0,
  "mime_type" varchar(128) NOT NULL DEFAULT '',
  "storage_uri" varchar(512) NOT NULL,
  PRIMARY KEY ("id")
);

CREATE UNIQUE INDEX IF NOT EXISTS "uk_core_file_blob_storage_uri_new" ON "core_file_blob_new" ("storage_uri");

CREATE UNIQUE INDEX IF NOT EXISTS "uk_core_file_blob_content_hash_new" ON "core_file_blob_new" ("content_hash");

COMMENT ON COLUMN "core_file_blob_new"."content_hash" IS '内容哈希(SHA-256,全局唯一)';

COMMENT ON COLUMN "core_file_blob_new"."size" IS '实际字节数';

COMMENT ON COLUMN "core_file_blob_new"."mime_type" IS '服务端识别的内容类型';

COMMENT ON COLUMN "core_file_blob_new"."storage_uri" IS '规范化后的存储地址(全局唯一)';

CREATE TABLE IF NOT EXISTS "core_file_new" (
  "id" varchar(36),
  "created_at" timestamptz,
  "updated_at" timestamptz,
  "deleted_at" timestamptz,
  "app_id" varchar(64) NOT NULL DEFAULT '',
  "blob_id" varchar(36) NOT NULL DEFAULT '',
  "name" varchar(256) NOT NULL DEFAULT '',
  "scene" varchar(64) NOT NULL DEFAULT '',
  PRIMARY KEY ("id")
);

CREATE INDEX IF NOT EXISTS "idx_core_file_blob_id_new" ON "core_file_new" ("blob_id");

CREATE INDEX IF NOT EXISTS "idx_core_file_deleted_at_new" ON "core_file_new" ("deleted_at");

COMMENT ON COLUMN "core_file_new"."app_id" IS '业务线标识';

COMMENT ON COLUMN "core_file_new"."blob_id" IS '内容ID';

COMMENT ON COLUMN "core_file_new"."name" IS '原始文件名';

COMMENT ON COLUMN "core_file_new"."scene" IS '业务场景';

CREATE TABLE IF NOT EXISTS "core_file_upload_new" (
  "id" varchar(36),
  "created_at" timestamptz,
  "updated_at" timestamptz,
  "deleted_at" timestamptz,
  "app_id" varchar(64) NOT NULL DEFAULT '',
  "file_id" varchar(36),
  "mode" varchar(32) NOT NULL DEFAULT '',
  "status" varchar(32) NOT NULL DEFAULT 'uploading',
  "name" varchar(256) NOT NULL DEFAULT '',
  "scene" varchar(64) NOT NULL DEFAULT '',
  "expected_hash" char(64),
  "expected_size" bigint,
  "storage_uri" varchar(512) NOT NULL DEFAULT '',
  "multipart_upload_id" varchar(512) NOT NULL DEFAULT '',
  "expires_at" timestamptz NOT NULL,
  "completed_at" timestamptz,
  PRIMARY KEY ("id")
);

CREATE INDEX IF NOT EXISTS "idx_core_file_upload_status_expires_at_new" ON "core_file_upload_new" ("status", "expires_at");

CREATE UNIQUE INDEX IF NOT EXISTS "uk_core_file_upload_file_id_new" ON "core_file_upload_new" ("file_id");

CREATE INDEX IF NOT EXISTS "idx_core_file_upload_deleted_at_new" ON "core_file_upload_new" ("deleted_at");

COMMENT ON COLUMN "core_file_upload_new"."app_id" IS '业务线标识';

COMMENT ON COLUMN "core_file_upload_new"."file_id" IS '结果文件ID(完成前为NULL)';

COMMENT ON COLUMN "core_file_upload_new"."mode" IS '上传模式';

COMMENT ON COLUMN "core_file_upload_new"."status" IS '任务状态';

COMMENT ON COLUMN "core_file_upload_new"."name" IS '原始文件名';

COMMENT ON COLUMN "core_file_upload_new"."scene" IS '业务场景';

COMMENT ON COLUMN "core_file_upload_new"."expected_hash" IS '预期内容哈希(可空)';

COMMENT ON COLUMN "core_file_upload_new"."expected_size" IS '预期字节数(可空,NULL未知,0空文件)';

COMMENT ON COLUMN "core_file_upload_new"."storage_uri" IS '候选对象地址';

COMMENT ON COLUMN "core_file_upload_new"."multipart_upload_id" IS '存储端分片会话ID';

COMMENT ON COLUMN "core_file_upload_new"."expires_at" IS '上传请求截止时间';

COMMENT ON COLUMN "core_file_upload_new"."completed_at" IS '成功提交时间(可空)';
