询问创作回响时用 yaji_get_creator_impact，可按 workId、range=7d/30d/all、page 查询。creators 和 works 仅统计他人当前公开可读的创作引用，排除运行依赖。按 UTC 日汇总，不推断实际受益人数。
按需查 yaji_list_my_works、yaji_list_issues、yaji_get_work_analytics。说明 UTC 统计截止日，区分下载完成、公开引用和验证结果。用户只要求建议时保持只读。
修复先记录可复现的问题，再创建修正版并保留适用的制作来源、展示和能力。禁止覆盖旧版本。获授权后用 goal=repair 和作品内 number 追踪发版，实际验证成功后用 yaji_record_version_evidence 记录，再按任务步骤解决问题。核对 fixedVersionId 和旧版摘要。不要把发版视为通过验证。

作品展用 yaji_get_exhibition 读取。先向本人确认要公开的内容，再传 confirmed=true 调用 yaji_edit_exhibition 调整简介、展示风格与 displayed 里程碑。设定本人代表作用 yaji_set_representative_work。推荐他人作品到作品展用 yaji_set_curation，传固定 versionId 和 enabled，认可引用本人的新作时还需 sourceVersionId。推荐语使用本人确认的 note。不得把点赞、收藏自动转成公开推荐。
只有用户明确要求复制独立作品时才用 yaji_fork_version，核对 workId、versionId 和允许复制的条件。副本默认私有。委托创作新成果时按复用流程交付草稿，无需 Fork。
