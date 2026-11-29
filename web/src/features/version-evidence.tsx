import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import type { VersionSummary, VersionView, WorkCard } from '@/lib/api-types'
import { formatCheckLabel, versionStatusLabel } from '@/lib/api-mapping'

function evidenceValue(entry: Record<string, unknown>, key: string): string | null {
  const value = entry[key]
  return typeof value === 'string' && value ? value : typeof value === 'number' ? String(value) : null
}

function evidenceEntries(entry: Record<string, unknown>): { label: string; value: string }[] {
  const relevant: [string, string][] = [
    ['harness', '客户端'], ['harnessVersion', '客户端版本'], ['environment', '运行环境'],
    ['method', '方式'], ['task', '用例与观察'], ['outcome', '结论'], ['recordedBy', '记录者'], ['date', '日期'],
  ]
  const rows: { label: string; value: string }[] = []
  for (const [key, label] of relevant) {
    const value = evidenceValue(entry, key)
    if (value) rows.push({ label, value: key === 'outcome' ? (value === 'passed' ? '通过' : value === 'failed' ? '未通过' : value) : value })
  }
  if (!rows.length) rows.push({ label: '记录', value: '服务端返回了验证记录，但没有本页可读的字段。' })
  return rows
}

export function VersionEvidence({ work, version, versions, onSelectVersion }: {
  work: WorkCard
  version: VersionView
  versions: VersionSummary[]
  onSelectVersion: (versionId: string) => void
}) {
  return <Card>
    <CardHeader>
      <CardTitle><h2>版本与验证</h2></CardTitle>
      <CardDescription>格式检查、场景验证、下载或精选互不替代；这里只展示服务端返回的真实版本状态。</CardDescription>
    </CardHeader>
    <CardContent className="grid gap-4">
      <div className="flex flex-wrap gap-2">
        <Badge variant="outline">{version.id} · {version.semver}</Badge>
        <Badge variant="outline">{versionStatusLabel(version.status)}</Badge>
        <Badge variant="outline">{formatCheckLabel(version.formatCheck)}</Badge>
        <Badge variant="outline">{version.evidence.length ? `场景验证记录 ${version.evidence.length} 条` : '尚无场景验证记录'}</Badge>
        {work.recommendedVersionId === version.id ? <Badge variant="secondary">当前推荐版本</Badge> : null}
      </div>

      <dl className="grid min-w-0 gap-2 text-sm">
        <div className="min-w-0"><dt className="font-medium">版本说明</dt><dd className="text-muted-foreground wrap-anywhere">{version.notes || '未填写发版说明'}</dd></div>
        <div className="min-w-0"><dt className="font-medium">文件清单摘要（digest）</dt><dd><code className="block rounded bg-muted p-2 text-xs wrap-anywhere">{version.digest || '服务端未返回摘要'}</code></dd></div>
        <div className="min-w-0"><dt className="font-medium">上传原始字节摘要（packageSha256）</dt><dd><code className="block rounded bg-muted p-2 text-xs wrap-anywhere">{version.packageSha256 || '服务端未返回摘要'}</code></dd></div>
        {version.publishedAt ? <div><dt className="font-medium">发布时间</dt><dd className="text-muted-foreground">{version.publishedAt}</dd></div> : null}
      </dl>

      {version.evidence.length ? <ul className="grid gap-3 text-sm">
        {version.evidence.map((entry, index) => <li key={typeof entry.id === 'string' ? entry.id : index} className="grid gap-1 rounded-md border p-3">
          {evidenceEntries(entry).map(row => <div key={row.label} className="grid gap-0.5"><strong>{row.label}</strong><span className="wrap-anywhere text-muted-foreground">{row.value}</span></div>)}
        </li>)}
      </ul> : <p className="text-sm text-muted-foreground">尚无已记录的客户端场景验证。不要把格式检查、下载、收藏或精选状态当作运行成功。</p>}

      <div className="grid gap-2">
        <h3 className="text-sm font-medium">版本快照</h3>
        <ul className="grid gap-1.5">
          {versions.map(item => <li key={item.id} className="flex min-w-0 flex-wrap items-center gap-2 rounded-md border px-3 py-2 text-sm">
            <span className="min-w-0 wrap-anywhere">{item.id} · {item.semver}</span>
            <Badge variant="outline">{versionStatusLabel(item.status)}</Badge>
            {work.recommendedVersionId === item.id ? <Badge variant="secondary">推荐</Badge> : null}
            {item.id !== version.id
              ? <Button type="button" size="xs" variant="ghost" className="ml-auto" onClick={() => onSelectVersion(item.id)}>查看此版</Button>
              : <span className="ml-auto text-xs text-muted-foreground">当前查看</span>}
          </li>)}
        </ul>
        <p className="text-xs text-muted-foreground">第一批契约没有登记场景验证的写接口，Web 不提供模拟登记按钮。已发布版本不可覆盖；撤回只改状态，不会把固定链接回退到其他版本。</p>
      </div>
    </CardContent>
  </Card>
}
