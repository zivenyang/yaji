import { useState, type FormEvent } from 'react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { newId, today, useDemo } from '@/lib/demo-store'
import { canRecordEvidence, demonstration, recordEvidence, type EvidenceRecord, type Harness, type Work, type WorkVersion } from '@/lib/domain'

export function VersionEvidence({ work, version }: { work: Work; version: WorkVersion }) {
  const { role } = useDemo()
  const [open, setOpen] = useState(false)
  return <Card><CardHeader><CardTitle><h2>版本与验证</h2></CardTitle><CardDescription>下列记录为示例，格式检查、场景验证与精选互不替代。</CardDescription></CardHeader><CardContent className="grid gap-4">
    <div className="flex flex-wrap gap-2"><Badge variant="outline">{version.formatCheck==='passed' ? '格式检查通过（示例）' : '未执行格式检查'}</Badge><Badge variant="outline">{version.evidence.length ? '有场景验证记录' : '未验证场景'}</Badge></div>
    <p className="text-sm">{version.id} · {version.date} · {version.notes}</p>
    {version.evidence.length ? <ul className="grid gap-3 text-sm">{version.evidence.map(entry=><li key={entry.id} className="grid gap-1 rounded-md border p-3">
      <strong>{entry.harness}{entry.harnessVersion ? ` ${entry.harnessVersion}` : ''} · {entry.outcome==='passed' ? '通过' : '未通过'}（示例）</strong>
      <span className="break-words">{entry.task}</span><span className="break-words text-muted-foreground">{entry.environment} · {entry.method} · {entry.recordedBy} · {entry.date}</span>
    </li>)}</ul> : <p className="text-sm text-muted-foreground">尚无已记录的客户端场景验证，不把检查、下载或精选状态当作运行成功。</p>}
    {canRecordEvidence(work,role) && version.state==='published' ? <Button className="justify-self-start" variant="outline" onClick={()=>setOpen(true)}>记录场景验证</Button> : null}
    <div className="grid gap-1 text-sm"><strong>版本快照</strong>{work.versions.map(item=><p key={item.id}>{item.id} · {item.state==='withdrawn' ? '已撤回' : item.notes}</p>)}</div>
    {open ? <EvidenceForm work={work} version={version} onClose={()=>setOpen(false)} /> : null}
  </CardContent></Card>
}

function EvidenceForm({ work, version, onClose }: { work: Work; version: WorkVersion; onClose: () => void }) {
  const { role, update } = useDemo()
  const [harness,setHarness]=useState<Harness>('Claude Code')
  const [outcome,setOutcome]=useState<EvidenceRecord['outcome']|''>('')
  const [error,setError]=useState('')
  function submit(event:FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!role) return
    const data = new FormData(event.currentTarget)
    const get = (name:string) => String(data.get(name) ?? '').trim()
    const task=get('task'), environment=get('environment')
    if (!task || !environment || !outcome) {setError('请填写实际验证的任务、运行环境，并选择验证结论。');return}
    const evidence:EvidenceRecord={id:newId('evidence'),harness,harnessVersion:get('harness-version')||undefined,environment,method:'人工',task,outcome,date:today(),recordedBy:demonstration[role].name}
    update(current=>recordEvidence(current,role,work.id,version.id,evidence))
    onClose()
  }
  return <Dialog open onOpenChange={value=>{if(!value)onClose()}}><DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto">
    <DialogHeader><DialogTitle>记录场景验证</DialogTitle><DialogDescription>{work.title} · {version.id}。登记一次人工验证示例；不会运行 Skill 或读取实际会话。</DialogDescription></DialogHeader>
    <form onSubmit={submit} className="grid gap-4">
      <FieldGroup>
        <FieldGroup className="grid gap-3 sm:grid-cols-2">
          <Field><FieldLabel htmlFor="evidence-harness">客户端</FieldLabel><Select value={harness} onValueChange={value=>{if(value==='Claude Code'||value==='Codex CLI')setHarness(value)}}><SelectTrigger id="evidence-harness" className="w-full"><SelectValue /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="Claude Code">Claude Code</SelectItem><SelectItem value="Codex CLI">Codex CLI</SelectItem></SelectGroup></SelectContent></Select></Field>
          <Field><FieldLabel htmlFor="evidence-harness-version">客户端版本（选填）</FieldLabel><Input id="evidence-harness-version" name="harness-version" maxLength={50} /></Field>
        </FieldGroup>
        <Field><FieldLabel htmlFor="evidence-env">运行环境</FieldLabel><Input id="evidence-env" name="environment" placeholder="例如模型名称与离线样例目录" maxLength={120} required /></Field>
        <Field><FieldLabel htmlFor="evidence-task">用例与观察结果</FieldLabel><Textarea id="evidence-task" name="task" defaultValue={version.taskSpec?.example} maxLength={500} required /></Field>
        <Field><FieldLabel htmlFor="evidence-outcome">验证结论</FieldLabel><Select value={outcome} onValueChange={value=>{if(value==='passed'||value==='failed')setOutcome(value)}}><SelectTrigger id="evidence-outcome"><SelectValue placeholder="请选择实际结果" /></SelectTrigger><SelectContent><SelectGroup><SelectItem value="passed">通过</SelectItem><SelectItem value="failed">未通过</SelectItem></SelectGroup></SelectContent></Select></Field>
      </FieldGroup>
      {error ? <p role="alert" className="text-sm text-destructive">{error}</p> : null}
      <DialogFooter><Button type="button" variant="outline" onClick={onClose}>取消</Button><Button type="submit">保存验证记录</Button></DialogFooter>
    </form>
  </DialogContent></Dialog>
}
