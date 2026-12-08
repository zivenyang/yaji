-- 最小权限 Office broker 角色。执行示例：
--   psql "$YAJI_DATABASE_URL" -v office_password='...' -f deploy/office-sidecar/provision-db.sql
-- 角色只读 work_versions、读写 derivative 状态、登记/释放 PDF blob；不能迁移 schema 或读写其他表。
SELECT format('CREATE ROLE yaji_office LOGIN PASSWORD %L', :'office_password')
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'yaji_office')
\gexec

ALTER ROLE yaji_office PASSWORD :'office_password';

GRANT CONNECT ON DATABASE yaji TO yaji_office;
GRANT USAGE ON SCHEMA public TO yaji_office;
GRANT SELECT ON work_versions, version_preview_derivatives TO yaji_office;
GRANT UPDATE (status, pdf_sha256, pdf_size, pages, error_code, attempts, updated_at)
  ON version_preview_derivatives TO yaji_office;
GRANT SELECT, INSERT, UPDATE ON blobs TO yaji_office;
