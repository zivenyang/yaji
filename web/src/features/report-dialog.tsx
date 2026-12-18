// P2 举报对话框：作品页与 Issue 页共用。
//
// 只提交分类 + 说明（+ 可选版本）。提交成功后只显示提交者自己的状态；
// 管理端内部的 internalReason 永远不会出现在这个组件或它的响应里。
import { useState, type FormEvent } from 'react'
import { ActionStatus } from '@/components/async-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { api } from '@/lib/api'
import type { Report, ReportCategory, TopicTargetType } from '@/lib/api-types'
import type { VersionSummary } from '@/lib/api-types'
import { useI18n } from '@/lib/i18n-context'
import { reportCategoryText, reportStatusText } from '@/lib/labels'
import { useAction, useApiQuery } from '@/lib/use-api'

export const reportCategories: readonly ReportCategory[] = [
  'illegal', 'malware', 'privacy', 'copyright', 'harassment', 'hate', 'spam', 'impersonation', 'other',
]

const REPORT_DETAIL_MAX = 4000
const REPORT_DETAIL_MIN = 10

export function ReportDialog({ workId, workTitle, versionId, versions, targetType = 'work', targetId, onClose, onSubmitted }: {
  workId: string
  workTitle: string
  /** 当前正在查看的版本；只作为默认选项。 */
  versionId?: string | null
  /** 已加载的版本列表；未提供时对话框自行读取。 */
  versions?: VersionSummary[]
  targetType?: TopicTargetType
  targetId?: string
  onClose: () => void
  onSubmitted?: (report: Report) => void
}) {
  const { t } = useI18n()
  const action = useAction()
  const [category, setCategory] = useState<ReportCategory>('other')
  const [detail, setDetail] = useState('')
  const [versionChoice, setVersionChoice] = useState(versionId ?? 'none')
  const [fieldError, setFieldError] = useState('')
  const [submitted, setSubmitted] = useState<Report | null>(null)
  const versionsQuery = useApiQuery(
    ['report-versions', workId, versions ? 'provided' : 'load', targetType],
    async () => targetType !== 'work' ? [] : versions ?? (await api.listWorkVersions(workId)).items,
  )
  const selectable = targetType === 'work' ? (versions ?? versionsQuery.data ?? []).filter(version => version.status === 'published') : []

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const clean = detail.trim()
    if (clean.length < REPORT_DETAIL_MIN || clean.length > REPORT_DETAIL_MAX) {
      setFieldError(t('report.required'))
      return
    }
    setFieldError('')
    const report = await action.run(() => api.submitReport(workId, {
      category,
      detail: clean,
      targetType,
      ...(targetId ? { targetId } : {}),
      ...(versionChoice === 'none' ? {} : { versionId: versionChoice }),
    }))
    if (report) {
      setSubmitted(report)
      onSubmitted?.(report)
    }
  }

  return <Dialog open onOpenChange={open => { if (!open) onClose() }}>
    <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
      <DialogHeader>
        <DialogTitle>{t('report.title')}</DialogTitle>
        <DialogDescription>{t('report.description', { work: workTitle })}</DialogDescription>
      </DialogHeader>
      {submitted
        ? <div className="grid gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="outline">{t('report.myStatus')}</Badge>
            <Badge variant={submitted.status === 'open' ? 'secondary' : 'outline'}>{reportStatusText(t, submitted.status)}</Badge>
          </div>
          <p className="text-sm text-muted-foreground wrap-anywhere">{t('report.sentNote')}</p>
          <p className="text-xs text-muted-foreground">{t('report.sentTrack')}</p>
          <DialogFooter><Button type="button" onClick={onClose}>{t('common.close')}</Button></DialogFooter>
        </div>
        : <form onSubmit={submit} className="grid gap-4">
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="report-category">{t('report.category')}</FieldLabel>
              <Select value={category} onValueChange={value => { if ((reportCategories as readonly string[]).includes(value)) setCategory(value as ReportCategory) }}>
                <SelectTrigger id="report-category" className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent><SelectGroup>{reportCategories.map(item => <SelectItem key={item} value={item}>{reportCategoryText(t, item)}</SelectItem>)}</SelectGroup></SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel htmlFor="report-detail">{t('report.detailLabel')}</FieldLabel>
              <Textarea id="report-detail" value={detail} maxLength={REPORT_DETAIL_MAX} rows={6} placeholder={t('report.detailPlaceholder')} onChange={event => setDetail(event.target.value)} />
              <FieldDescription>{t('report.detailHint', { min: REPORT_DETAIL_MIN, max: REPORT_DETAIL_MAX })}</FieldDescription>
            </Field>
            {targetType === 'work' ? <Field>
              <FieldLabel htmlFor="report-version">{t('report.version')}</FieldLabel>
              <Select value={versionChoice} onValueChange={setVersionChoice}>
                <SelectTrigger id="report-version" className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent><SelectGroup>
                  <SelectItem value="none">{t('report.version.none')}</SelectItem>
                  {selectable.map(version => <SelectItem key={version.id} value={version.id}>{version.semver} · {version.id}</SelectItem>)}
                </SelectGroup></SelectContent>
              </Select>
              {versionsQuery.error ? <FieldDescription>{t('report.versionLoadFailed')}</FieldDescription> : null}
            </Field> : null}
          </FieldGroup>
          {fieldError ? <p role="alert" className="text-sm text-destructive">{fieldError}</p> : null}
          <ActionStatus error={action.error} />
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
            <Button type="submit" disabled={action.pending}>{action.pending ? t('report.pending') : t('report.submit')}</Button>
          </DialogFooter>
        </form>}
    </DialogContent>
  </Dialog>
}
