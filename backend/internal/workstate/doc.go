/*
Package workstate 提供作品发布治理的纯领域逻辑：作品三轴有效状态、读权限矩阵、
写操作守卫、版本状态机，以及 default/latest/@next 指针选择。

设计依据：docs/publish-model-redesign.md §3.2（三轴状态）、§3.3（发布/默认版本/预发布）、
§3.4（归档只读矩阵）、§3.5（下架/恢复/申诉/私有调查边界）、§3.6、§3.9、§4.2、§5.4。

本包不依赖 backend/internal/api、数据库或 HTTP：输入使用本包定义的轻量结构体，
由 api 层把 model.Work / model.WorkVersion 映射进来，再把 *Error 转成 httpx.APIError。
包内只依赖标准库与 backend/internal/semver，避免循环依赖。

# 错误码

错误码与设计 §5.4 一致（括号内为建议 HTTP 状态）：

	work_archived        (409)     归档作品上的内容写操作
	work_taken_down      (410/404) 作品已下架；公开面可按实例配置返回 404
	work_quarantined     (409)     版本被隔离，不能预览/下载/发布
	no_stable_version    (404)     @latest 无正式版
	no_prerelease        (404)     @next 无预发布
	version_not_found    (404)     固定版本不存在/已撤回/隔离；绝不回退
	no_published_version (409)     公开切换缺少已发布版本（设计 §3.3.1）
	invalid_state        (409)     状态不允许该动作（沿用现有错误约定）
	forbidden            (403)     角色/所有权不允许
	not_found            (404)     私有作品对无权读者隐藏存在性
	invalid              (400)     参数或守卫层级不匹配

# 边界

管理员对私有作品的 break-glass 调查（§3.5.4）需要理由、限时与审计，不在本包建模：
管理员日常读取与其他读者一致，不能借管理身份读取私有作品或已下架作品。
本包也不处理票据、对象存储、数据库事务与通知，这些由 api 层的编排负责。
*/
package workstate
