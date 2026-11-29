-- 旧版本（0002 之前创建）没有保存原始包文件名/类型。对可确定的单文件上传
-- 和 Fork 版本按包内唯一文件回填，使下载头保留 .html/.md 等原始类型；
-- 多文件 ZIP 仍回退到 Title-Semver.zip，不改变任何字节或摘要。
--
-- 版本内容不可变触发器会阻止这类元数据回填，所以只在迁移事务内临时禁用，
-- 回填完成后立即恢复。
alter table work_versions disable trigger work_versions_immutable_trg;

update work_versions
set package_filename = files->0->>'path',
    package_content_type = case
        when lower(files->0->>'path') like '%.html' then 'text/html; charset=utf-8'
        when lower(files->0->>'path') like '%.htm' then 'text/html; charset=utf-8'
        when lower(files->0->>'path') like '%.md' then 'text/markdown; charset=utf-8'
        when lower(files->0->>'path') like '%.markdown' then 'text/markdown; charset=utf-8'
        when lower(files->0->>'path') like '%.txt' then 'text/plain; charset=utf-8'
        when lower(files->0->>'path') like '%.pdf' then 'application/pdf'
        when lower(files->0->>'path') like '%.json' then 'application/json; charset=utf-8'
        when lower(files->0->>'path') like '%.svg' then 'image/svg+xml'
        else 'application/octet-stream'
    end
where package_filename is null
  and source_type in ('upload','fork')
  and jsonb_typeof(files) = 'array'
  and jsonb_array_length(files) = 1
  and coalesce(files->0->>'path','') <> ''
  and lower(files->0->>'path') not like '%.zip';

alter table work_versions enable trigger work_versions_immutable_trg;
