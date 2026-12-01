import assert from 'node:assert/strict'
import test from 'node:test'
import { canDecideApproval, ownPendingApprovals, showsApprovalQueue } from '../src/lib/approval-visibility.ts'
import { mapInstance } from '../src/lib/api-mapping.ts'

test('manual approval UI shows only for publishReview=manual (auto is the default path)', () => {
  assert.equal(showsApprovalQueue('manual'), true)
  assert.equal(showsApprovalQueue('auto'), false)
  assert.equal(showsApprovalQueue(null), false)
  assert.equal(showsApprovalQueue(undefined), false)
  assert.equal(mapInstance({ publishReview: 'manual' }).publishReview, 'manual')
  assert.equal(mapInstance({}).publishReview, 'auto')
})

test('own pending approvals filter by requester and never include someone else', () => {
  const approvals = [
    { id: 'apr_1', action: 'work.publish', requester: { id: 'usr_creator', displayName: '林见' }, targetId: 'wk_1', payload: {}, status: 'pending' as const, expiresAt: null, createdAt: null },
    { id: 'apr_2', action: 'work.publish', requester: { id: 'usr_other', displayName: '明镜' }, targetId: 'wk_2', payload: {}, status: 'pending' as const, expiresAt: null, createdAt: null },
  ]
  assert.deepEqual(ownPendingApprovals(approvals, 'usr_creator').map(item => item.id), ['apr_1'])
  assert.deepEqual(ownPendingApprovals(approvals, 'usr_missing'), [])
  assert.equal(canDecideApproval(approvals[0], 'usr_creator'), false, 'requesters cannot approve their own request')
  assert.equal(canDecideApproval(approvals[0], 'usr_admin'), true)
  assert.equal(canDecideApproval(approvals[0], null), false)
})
