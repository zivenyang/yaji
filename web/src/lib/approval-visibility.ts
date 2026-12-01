// manual 审批入口的可见性规则（P1）。
//
// auto 是默认路径：首次公开立即生效，导航、总览与 Studio 都不出现审批队列，
// 也不处理 202。只有实例显式配置 YAJI_PUBLISH_REVIEW=manual 时，管理员队列与
// 创作者「我的待批」才出现。该模块保持无 React 依赖，便于 Node 测试直接覆盖
// auto/manual 两态（项目当前没有 jsdom/组件测试栈）。
import type { Approval, PublishReview } from './api-types.ts'

export function showsApprovalQueue(review: PublishReview | null | undefined): boolean {
  return review === 'manual'
}

/** Studio「我的待批」只列当前创作者发起的公开申请。 */
export function ownPendingApprovals(approvals: readonly Approval[], userId: string): Approval[] {
  return approvals.filter(approval => approval.requester.id === userId)
}

/** 管理员队列里不能自批；保留该判定与旧页面行为一致。 */
export function canDecideApproval(approval: Approval, userId: string | null): boolean {
  return !!userId && approval.requester.id !== userId
}
