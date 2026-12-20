选择 publish，查阅只需 yaji:read，作者改动本人的作品需 yaji:publish。后者也可发版、公开和维护，只委托建稿时不要设置 publish=true。工具不可见时核对 tools/list、用途、授权和实例开关，不自动扩大范围。

先确认文件范围、来源、许可与展示意愿。新作品用 yaji_create_work 建私有草稿，yaji_create_version 用 files 或 uploadId 创建版本。小型文本可内联，较大文件走受限传输。

交付前主动提出一份展示方案。网页优先用作者确认的运行截图，文档用代表页，提示词或 Skill 用真实的脱敏输入和结果。没有可分享图片时用内置 cover 模板，例如 atlas（出版物）、city（城市）、spectrum（配色）、letters（写作）。可用雅集 Skill 的 showcase.py 在本地核对列表、宽屏和分享裁切。不要读取未选定的文件或自动执行作品。

creation.showcase 只含 headline 和可选 examples 数组。最多四组脱敏样例，每组写 before、after（各 1–800 字）和可选 label（最多 24 字）。第一组优先展示。只提交已核对的真实结果，不足四组无需补齐。保留原有方法与来源，仅在作者同意时提供 capability（task、input、output、usage）。relations 以 kind 和固定 versionId 记录实际来源，created_with 不等于 depends_on。

从「我也做一份」交回新作时，先核对实例，用 yaji_preview_reuse 只读检查 reuse，逐项与用户核对 credits 的原作、制作方法、固定版、样例或文件位置、许可和实际采用范围。工具缺失、canReuse=false、来源变动或不符时暂停。用户核准实际来源、权利和具体成品文件并授权上传后才创建私稿。把交接中单独的 reuse 对象原样放入 creation.reuse，可和 showcase 并列。不要上传 brief、样例原文或本地笔记。服务端自动生成原作与方法的署名，勿在 relations 中重复或改列为运行依赖。方法未用、来源失效或与委托不同，先请用户核对实际来源。上传后、发布前用新版本的 yaji_get_creation_recipe 核对 sources，保持私有直到收到公开授权。

选包内图片时先确认允许随包分发。对照本地已审图片和 yaji_get_version 的文件清单，给 yaji_set_work_cover 传 workId、versionId、path、图片文件的 sha256。封面属于整件作品，公开作品会立即变化。先完成封面再创建发布任务。未经同意不换原封面。

发版和公开分开办理。先用 yaji_preview_action(workId,versionId,action) 查看 current、ifApplied、blockers、missingScopes 和 approvalRequired。publish 锁定该版本，已公开作品的新版本可能立即对外可见。若委托为“先不对外”却将公开，保留草稿并说明冲突，不擅自转私。share 改变整件作品的受众，核对所有 publicVersionIds 和默认版变化。预览不登记任务，不授予执行权限。

仅在 allowed=true、影响与本次委托一致且具备 snapshot 时，用 yaji_publish_version 或 yaji_set_work_visibility(visibility=public) 办理，均带 workId、versionId、对应 snapshot 作为 expectedSnapshot 和幂等键。目标变化须重新预览和核对决定，不能删掉快照重提。跨会话可按 resume 指引使用 yaji_start_task 登记目标，每次只推进已获委托的一步。

遇到许可冲突需本人确认权利。pending_approval 表示等待独立审批，按 approvalId 用 yaji_get_approval 回查。用 yaji_get_task 的 publiclyVisible 或重新读取固定版核实实际可见性。未公开时只给作者 links.work，公开后复核署名并交付 links.public 固定链接。
