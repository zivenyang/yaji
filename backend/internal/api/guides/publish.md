先确认文件范围、来源、许可与展示意愿。新作品用 yaji_create_work 建私有草稿，yaji_create_version 用 files 或 uploadId 创建版本。小型文本可内联，较大文件走受限传输。

交付前主动提出一份展示方案。网页优先用作者确认的运行截图，文档用代表页，提示词或 Skill 用真实的脱敏输入和结果。没有可分享图片时用内置 cover 模板，例如 atlas（出版物）、city（城市）、spectrum（配色）、letters（写作）。可用雅集 Skill 的 showcase.py 在本地核对列表、宽屏和分享裁切。不要读取未选定的文件或自动执行作品。

creation.showcase 只含 headline 和可选 examples 数组。最多四组脱敏样例，每组写 before、after（各 1–800 字）和可选 label（最多 24 字）。第一组优先展示。只提交已核对的真实结果，不足四组无需补齐。保留原有方法与来源，仅在作者同意时提供 capability（task、input、output、usage）。relations 以 kind 和固定 versionId 记录实际来源，created_with 不等于 depends_on。

从「我也做一份」交回新作时，先确认用户授权上传及实际署名。用 yaji_get_creation_recipe 复核原作与方法。把交接中单独的 reuse 对象原样放入 creation.reuse，可和 showcase 并列。不要上传 brief、样例原文或本地笔记。服务端自动生成原作与方法的署名，勿在 relations 中重复或改列为运行依赖。方法未用、来源失效或与委托不同，先请用户核对实际来源。上传后、发布前用新版本的 yaji_get_creation_recipe 核对 sources，保持私有直到收到公开授权。

选包内图片时先确认允许随包分发。对照本地已审图片和 yaji_get_version 的文件清单，给 yaji_set_work_cover 传 workId、versionId、path、图片文件的 sha256。封面属于整件作品，公开作品会立即变化。先完成封面再创建发布任务。未经同意不换原封面。

只有明确委托才发布。已公开作品发布新版本也可能立即对外生效。跨会话用 yaji_start_task，goal=publish 只发版，share 还会公开整个作品。遇到许可冲突、待批或权限不足要停下。用 yaji_get_task 核对 publiclyVisible，未公开时只给作者 links.work。公开后复核署名，给出 links.public 固定链接，说明灵感和方法分别来自谁。
