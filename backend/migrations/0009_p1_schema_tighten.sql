-- 雅集 P1 schema 收紧（0009）。
--
-- 依据：docs/publish-model-redesign.md §4.12 步骤 4、docs/publish-model-p1-plan.md §5。
-- 0008 已建立 works.slug 列与唯一索引 works_owner_slug_key(owner_id, lower(slug))；
-- 本迁移只做“回填后才能收紧”的约束，不重复建设索引、不改 0001-0008。
--
-- 幂等与执行顺序：
--   * 迁移器按版本号顺序执行，0009 会在 0008 之后自动运行；空库/没有空 slug 的库会立即收紧；
--   * 对仍有空 slug 的存量库（0008 刚加列、尚未跑 yaji-backfill-p1），本迁移跳过 not null
--     并打印 NOTICE，避免迁移失败阻塞部署；backend/cmd/yaji-backfill-p1 回填完成后会执行
--     同一段 not null DDL（幂等），把 schema 收紧到设计目标；
--   * 直接重复执行本文件（psql -1）不会报错：所有约束均 drop if exists + add。
--
-- 运维注意（reviewer R-05）：本文件的 works_slug_format_check 对存量“非法/大写 slug”会直接失败
--   并整文件回滚；升级前需先由人工/脚本修正非法 slug（0009 不会自动修复），否则迁移阻塞。
-- 运维注意（reviewer R-06）：NOTICE 跳过 not null 后，本版本仍会被迁移执行器记为“已应用”，
--   之后重启不会重试收紧；上线验收必须运行 yaji-backfill-p1 并检查
--   information_schema.columns.is_nullable='NO'（命令内含 TightenSchema）。

-- 1) 包名：回填完成后置 not null（唯一索引已在 0008 建立，此处不重建）。
do $$
begin
    if exists (select 1 from works where slug is null or btrim(slug) = '') then
        raise notice 'works.slug 仍有空值，跳过 set not null；请先运行 backend/cmd/yaji-backfill-p1 后再收紧';
    else
        alter table works alter column slug set not null;
    end if;
end $$;

-- 2) 包名格式与 0008 唯一索引（owner 作用域、大小写不敏感）保持一致。
alter table works drop constraint if exists works_slug_format_check;
alter table works add constraint works_slug_format_check
    check (slug is null or slug ~ '^[a-z0-9][a-z0-9._-]{0,63}$');

-- 3) 治理状态与时间戳一致性：clear 不得残留下架时间/动作指针；
--    taken_down 必须有 taken_down_at（takedown_action_id 允许恢复后置空，保留历史在治理表）。
alter table works drop constraint if exists works_moderation_timestamp_check;
alter table works add constraint works_moderation_timestamp_check
    check (
        (moderation_state = 'clear' and taken_down_at is null and takedown_action_id is null)
        or (moderation_state = 'taken_down' and taken_down_at is not null)
    );

-- 4) 确定性分发产物四字段一致性：要么都未生成（旧数据待回填），要么都完整。
--    dist_format 有默认值始终非空；dist_sha256/dist_size/manifest_sha256 必须同进同退。
alter table work_versions drop constraint if exists work_versions_dist_consistency_check;
alter table work_versions add constraint work_versions_dist_consistency_check
    check (
        (dist_sha256 is null and dist_size is null and manifest_sha256 is null)
        or (dist_sha256 is not null and dist_size is not null and manifest_sha256 is not null)
    );

-- 5) 默认/最新版本指针：只允许 null 或非空文本，避免空串指针。
alter table works drop constraint if exists works_version_pointer_check;
alter table works add constraint works_version_pointer_check
    check (
        (default_version_id is null or btrim(default_version_id) <> '')
        and (latest_version_id is null or btrim(latest_version_id) <> '')
    );
