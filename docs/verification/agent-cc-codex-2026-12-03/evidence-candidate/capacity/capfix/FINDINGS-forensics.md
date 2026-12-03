# AR-3 混合并发上传失败取证（cap-20261203T082353Z）

绑定构建：HEAD `1e33db0c74e557397601d707bab81ea1ada2a659`，快照时产品 diff 为空（工作树仅证据/文档改动）。
本文件是对 `main/result.json` 的 `mixed.failureForensics` 与 `inflightOrphan` 的判读，不是新的通过结论。

## 1. 现象

- 混合并发 14 个上传生命周期（8 单包 1MiB + 6 个 4 片 15MiB ZIP）中 **2 个失败**，均为 `single:complete_upload`。
- 失败前该单包 ingress PUT 均返回 200；`yaji_complete_upload` 返回 `upload_incomplete`（message：部分已收字节缺失），**同参重试仍失败**（retryOk=False）。
- 失败上传最终 `uploads.status=pending`、`actual_sha256=NULL`、`completion_id=NULL`。

## 2. 失败时 DB 事实（两次失败一致）

- `uploads`：`mode=single`、`expected_size=1048576`、`expected_sha256=sha256:11e54458…`、`status=pending`、`storage_key=tmp/uploads/<uploadId>/package`（尚未进入 completed key）。
- `upload_slots`：`part_no=0`、`size=1048576`、`sha256=sha256:11e54458…`、`storage_key=tmp/uploads/<uploadId>/slot-single-000000-obj_…`（槽位已提交且摘要正确）。
- `upload_orphan_objects`：该 upload 无台账行（槽位提交事务已删除在途台账行）。
- complete 错误 details 仅 `operationId`（MCP 包络未带 `partNo`，与 `ErrDetails` 预期字段不一致，另一处可观测性缺口）。

## 3. 夹具自检（排除夹具关联错误）

`failureForensics.fixtureCheck` 两次均为：

- `expectedSizeMatches=true`、`expectedShaMatches=true`
- `slotParts=[0]`、`slotSizeSum=1048576`、`slotShaMatch=true`

即 complete 使用的 uploadId/size/sha 与创建会话一致，分片/单包槽位完整；不存在 partNo/uploadId 错配。

## 4. 回收谓词在途窗口（机制证据）

`phase_inflight_orphan` 在 4 片上传的 part1 PUT **进行中**（槽位尚未提交）轮询 `cleanupUploadOrphans` 的精确选择谓词；
`cleanupPredicateSelectedDuringPut=true`，`selectedAtMs=63.1`，说明**在途 stage key 在提交前会被清退谓词选中**。

清退谓词（HEAD 1e33db0，`backend/internal/api/uploads_putgrant.go` cleanupUploadOrphans）：

```sql
select o.key, o.upload_id from upload_orphan_objects o
 where o.next_attempt_at <= now()
   and not exists (select 1 from upload_slots s where s.storage_key=o.key)
   and not exists (select 1 from uploads u where u.storage_key=o.key and u.status in ('uploaded','used'))
 order by o.next_attempt_at limit $1
```

窗口成因（同文件）：

- `receiveIngressSlot` 先 `trackUploadObject(stageKey)`，插入 `next_attempt_at=now()` 的台账行（约 L315），随后才 `Blob.Put`、再在事务里插入 `upload_slots`。
- 期间任一次 put_grant `create_upload` 都会顺带执行 `cleanupUploadOrphans`；此刻槽位行尚不存在、`uploads.storage_key` 仍是初始 `package` key，guard 两个 `not exists` 都成立 → 该 stage key 被选中并 `Blob.Delete`。
- 若 Delete 在 S3 Put 之后生效，槽位虽已提交但对象已缺失；`complete` 的 `Blob.Get` 返回“缺失”，重试无法恢复（对象已删）。
- 当前 HEAD 的台账行是 `now(),now()`；commit message 中的“2m grace”在 HEAD 1e33db0 代码中不存在（`trackUploadObject` 仍 `values($1,$2,now(),now())`，仅完成 lease 有 2m）。

## 5. 结论

- **不是夹具 bug**：fixtureCheck 全部通过，槽位与请求参数一致。
- **不是 completion claim 竞态**：失败后 `completion_id=NULL`，且 claim 已 release；AR-2 的 claim 修复不覆盖此窗口。
- **产品缺陷（回收器 vs 在途写竞态）**：`cleanupUploadOrphans` 对“已登记、未提交槽位”的 stage key 缺少时间宽限或 in-flight 保护；并发创建上传会误删已接收字节，导致 complete 永久失败。
- 最小复核：`bash scripts/capacity-ar3.sh --run-id <id>` 的 `mixed` 阶段可复现 1–3/14 失败；`main/result.json` 的 `mixed.failureForensics` 与 `inflightOrphan` 给出上述 SQL/请求证据。复跑脚本不修改 backend/**。

## 6. 建议修复方向（供产品/评审，不在本任务实施）

- 给 `trackUploadObject` 的暂存台账设置真实宽限（如 `next_attempt_at=now()+2min`），或让清退跳过 `status='pending'` 且近期活跃的上传所有对象；
- 或改变顺序/状态：在 S3 Put 成功且槽位事务提交后再登记可清退台账；
- 修复后重跑 `scripts/capacity-ar3.sh`，要求 `CAP-MIXED-UPLOAD` 与 `CAP-INFLIGHT-ORPHAN` 一致为 PASS/NOTE 且无 upload_incomplete 丢对象。
