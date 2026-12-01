import type { Data, Work, WorkVersion } from './domain.ts'
import { cityReport, ridgeMarkup, titlePrompt } from './preview-fixtures.ts'

const date = '2026-11-28'
const v = (id: string, notes: string, source: string, evidence: WorkVersion['evidence'] = []): WorkVersion => ({
  id, date, notes, source, state: 'published', formatCheck: 'unchecked', evidence,
})

function skillFile(slug:string,title:string,description:string,body:string) {
  return {path:`${slug}/SKILL.md`,text:`---\nname: ${slug}\ndescription: ${JSON.stringify(description)}\n---\n\n# ${title}\n\n${body}`}
}

type Exhibit = [id:string, title:string, kind:Work['kind'], summary:string, author:string, tags:string[], cover?:string]
const exhibits: Exhibit[] = [
  ['field-guide','展览手札','site','从作品与展签之间来回切换，浏览一场虚构展览。','纸山',['设计','可视化']],
  ['email-kit','邮件拆解模板','prompt','把长邮件归纳成背景、行动项和待确认事项。','青简',['写作','工作效率'],'letters'],
  ['map-workshop','交互地图工坊','skill','根据路线、地标和配色生成单页地图。','林见',['地图','可视化'],'mapkit'],
  ['tide-journal','潮汐观测簿','doc','按日期记录潮线、风向与现场观察。','禾页',['户外','数据报告'],'tide'],
  ['reading-log','读书卡片工坊','skill','把划线整理成卡片，并保留原文出处。','青简',['知识管理','写作']],
  ['trail-report','城市步行图','site','在一张街区地图中组织空间观察和路线注释。','晚江',['地图','户外'],'city'],
  ['summary-check','摘要核对器','prompt','逐条核对摘要里的数字、时间和实体。','明镜',['数据整理','写作']],
  ['meeting-index','会议材料索引','mcp','列出项目内经过授权的资料索引。','禾页',['工作效率','内网']],
  ['tone-wheel','文字语气轮','plugin','整理常用写作场景和语气样例。','纸山',['写作']],
  ['archive-recipe','项目归档手册','doc','从版本命名到成果归档的一套简明约定。','青简',['文档模板','知识管理']],
  ['survey-cleaning','问卷整理助手','skill','先列缺失项，再把定性答案按主题归并。','林见',['数据整理','数据报告']],
  ['garden-map','四季植物志','site','按季节切换花圃中的植物标本。','禾页',['户外','可视化']],
  ['reading-questions','问题清单小样','prompt','把难读的段落转换成可验证的小问题。','纸山',['知识管理','写作']],
  ['metric-glossary','指标口径词典','doc','把指标定义、样本和注意事项放在一起。','青简',['数据整理','文档模板']],
  ['intranet-catalog','内网资料目录','mcp','按标题和标签定位已有的发布物。','明镜',['内网','知识管理']],
  ['palette-review','颜色对比台','plugin','把一组颜色的对比结果导成评审记录。','晚江',['设计','可视化']],
  ['retro-helper','项目复盘助手','skill','整理关键决策、结果以及下次想尝试的做法。','林见',['工作效率','文档模板']],
  ['arrival-guide','入组第一天','doc','从来访路线到初始配置的团队指引。','禾页',['内网','文档模板']],
]
const previewKind: Record<Work['kind'], Work['preview']> = { site:'map', skill:'skill', mcp:'mcp', doc:'report', prompt:'prompt', plugin:'plugin', bundle:'report' }

const exhibitionWorks: Work[] = exhibits.map(([id,title,kind,summary,maintainer,tags,cover], index) => {
  const sampleText = kind==='prompt' ? `${summary}\n只使用输入内容，将不确定的项目标注为待确认。` : undefined
  const files: WorkVersion['files'] =
    kind==='skill' ? [skillFile(id,title,summary,summary)]
    : kind==='prompt' ? [{path:'prompt.txt',text:sampleText}]
    : kind==='mcp' ? [{path:'server.json'}]
    : kind==='site' ? [{path:'index.html'}]
    : kind==='doc' ? [{path:'README.md',text:`# ${title}\n\n${summary}\n\n这是一份内置文档摘录。`}]
    : undefined
  return {
    id, title, kind, summary, maintainer, tags, cover, allowFork:index%5===0, likes:Math.max(2,54-index*3), sampleText,
    visibility:'public', featured:false, recommended:'v1.0.0',
    environment:kind==='mcp' ? 'intranet' : kind==='plugin'||kind==='prompt' ? 'client' : 'offline',
    network:kind==='mcp' ? '需要本地授权与可达内网' : kind==='plugin'||kind==='prompt' ? '依赖本地客户端' : '无公网依赖（示例）',
    preview:previewKind[kind], versions:[{
      ...v('v1.0.0','首次发布的展示样例。','示例作品'),
      date:`2026-11-${String(24-index).padStart(2,'0')}`,
      files, previewEntry:kind==='doc' ? {kind:'document',path:'README.md'} : undefined,
    }],
  }
})

const weeklyTemplate = {path:'weekly-notes/references/weekly-template.md',text:'# 周报模板\n\n## 进展\n\n## 风险\n\n## 下一步'}
const weeklySkill=(body:string)=>skillFile('weekly-notes','周报速写','从现有工作记录整理周报。适用于已有会议纪要或任务进展的团队。',body)

export const seed: Data = {
  works: [
    { id:'weekly-notes', title:'周报速写', kind:'skill', summary:'从工作记录整理进展、风险与下一步。适合已有原始记录的团队。', maintainer:'林见', visibility:'public', featured:true, recommended:'v1.2.0', network:'本地工作区', preview:'skill', cover:'notes', environment:'client', likes:128, allowFork:true, tags:['工作效率','写作','文档模板'], versions:[
      { ...v('v1.2.0','缺少负责人时改为标注待确认，不再推测。','团队 Gitea · skills/weekly-notes',[
        { id:'evidence-1', harness:'Claude Code', environment:'离线样例工作区', method:'人工', task:'给出缺少负责人的会议记录，校验风险分组并标记待确认。', outcome:'passed', date, recordedBy:'林见' },
      ]), files:[weeklySkill('只使用用户指定的原始记录。\n把事实、风险和待确认项分开。\n缺少负责人时标注待确认，不再推测。'),weeklyTemplate,{path:'weekly-notes/examples/meeting-notes.md',text:'# 会议记录样例\n\n- 验收稿已提交。\n- 数据校对待安排；负责人未记录。'}], requirements:['Claude Code 或 Codex CLI（客户端场景证据见版本）','当前项目中的工作记录','未声明必需的其他雅集制品'], taskSpec:{ expected:'周报包含进展、风险和下一步；无明确负责人的事项标注待确认。', example:'给出一份缺少负责人的会议记录，确认未补造人名。' } },
      {...v('v1.1.0','首个团队共享版本。','团队 Gitea · skills/weekly-notes'), files:[weeklySkill('根据指定的工作记录，汇总进展、风险和下一步。'),weeklyTemplate], requirements:['当前项目中的工作记录','未声明必需的其他雅集制品']},
    ] },
    { id:'ridge', title:'山行手记', kind:'site', summary:'可以切换山脊与溪谷路线的离线徒步图。', maintainer:'林见', visibility:'public', featured:true, recommended:'v1.3.0', network:'无公网依赖', preview:'map', cover:'ridge', environment:'offline', likes:96, allowFork:true, tags:['地图','可交互','户外'], versions:[
      {...v('v1.3.0','增加溪谷路线。','团队 Gitea · dist/'), files:[{path:'index.html',text:ridgeMarkup(true)}], previewEntry:{kind:'web',path:'index.html'}, requirements:['启用 JavaScript 的浏览器','预览示例不请求外部资源']},
      {...v('v1.2.0','仅有山脊线路。','本地文件 ridge.html'), files:[{path:'index.html',text:ridgeMarkup(false)}], previewEntry:{kind:'web',path:'index.html'}, requirements:['启用 JavaScript 的浏览器']},
    ] },
    { id:'knowledge', title:'知识库检索', kind:'mcp', summary:'查找团队知识库中的已有资料；维护者声明只读。', maintainer:'明镜', visibility:'public', featured:false, recommended:'v1.0.0', network:'需可达内网与本地授权', preview:'mcp', cover:'connector', environment:'intranet', likes:41, tags:['知识管理','内网'], versions:[
      {...v('v1.0.0','登记 HTTPS Streamable HTTP 描述；不托管、不转发。','维护者登记的端点'), files:[{path:'server.json',text:JSON.stringify({$schema:'https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json',name:'invalid.example/knowledge',description:'An illustrative team knowledge catalog; not a live service.',title:'知识库检索',version:'1.0.0',remotes:[{type:'streamable-http',url:'https://knowledge.example.invalid/mcp'}]},null,2)}], requirements:['可访问端点的内网','由本地客户端完成服务授权']},
    ] },
    { id:'city-index', title:'城市温度报告', kind:'doc', summary:'一份可浏览的温度报告摘要和数据口径示例。', maintainer:'青简', visibility:'public', featured:false, recommended:'v1.0.0', network:'无公网依赖', preview:'report', cover:'atlas', environment:'offline', likes:73, allowFork:true, tags:['数据报告','可视化'], versions:[
      {...v('v1.0.0','公开报告摘要。','本地文件 city-report.md'), files:[{path:'city-report.md',text:cityReport}], previewEntry:{kind:'document',path:'city-report.md'}, requirements:['无额外运行依赖']},
    ] },
    { id:'title-helper', title:'标题改写小样', kind:'prompt', summary:'用三种语气改写标题，不添加未经证实的承诺。', maintainer:'明镜', visibility:'public', featured:false, recommended:'v1.0.0', network:'视本地模型而定', preview:'prompt', environment:'client', likes:58, allowFork:true, tags:['写作','工作效率'], sampleText:titlePrompt, versions:[
      {...v('v1.0.0','增加输入占位符。','本地文本'), files:[{path:'prompt.txt',text:titlePrompt}]},
    ] },
    { id:'palette-lab', title:'配色实验室', kind:'plugin', summary:'用于查看配色卡与兼容说明的插件分发示例。', maintainer:'晚江', visibility:'public', featured:false, recommended:'v0.4.0', network:'依赖本地客户端', preview:'plugin', cover:'spectrum', environment:'client', likes:37, tags:['设计','可视化'], versions:[
      {...v('v0.4.0','新增两组配色样例。','团队 Gitea · palette-lab/'), files:[{path:'README.md',text:'# 配色实验室\n\n配色卡位于 assets/swatches.json。\n此版本为演示包，未验证插件兼容性。'},{path:'assets/swatches.json',text:JSON.stringify([{name:'暮色',colors:['#322D55','#A08DC8','#F1E7FA']},{name:'松林',colors:['#24362C','#759883','#E5ECD8']}],null,2)}], requirements:['依赖本地客户端','原型未验证插件兼容性']},
    ] },
    ...exhibitionWorks,
  ],
  drafts: [
    { id:'draft-301', owner:'林见', title:'交互地图工坊', kind:'skill', goal:'根据本地路线、地标与配色生成单页地图。', expected:'一份可独立打开的 HTML 文件，包含路线长度和地标。', example:'有两条路线时分别生成切换按钮；没有坐标时列出待补信息。', method:'git', source:'https://gitea.example.invalid/design/map-kit.git', visibility:'owner', version:'v1.0.0', notes:'首次发布。', dependencies:'无在线地图服务。', tags:['地图','可视化'], state:'draft', errors:[] },
  ],
  feedback: [
    { id:'feedback-101', workId:'weekly-notes', version:'v1.1.0', kind:'quality', reporter:'明镜', assignedTo:'林见', title:'记录缺少负责人时，结果会补一个名字', expected:'标注待确认，不补造负责人。', actual:'输出把会议组织者写为责任人。', optionalEnvironment:'Claude Code · 离线样例', status:'open', date },
    { id:'feedback-102', workId:'knowledge', version:'v1.0.0', kind:'report', reporter:'林见', assignedTo:'平台治理', title:'连接说明未列出认证服务位置', expected:'明确注明认证服务所在网络。', actual:'仅写了端点位置，作者说明不完整。', optionalEnvironment:'仅示例，未建立连接', status:'open', date },
  ],
  members: [
    { id:'person-1', name:'林见', identity:'LDAP', role:'成员', status:'active' },
    { id:'person-2', name:'明镜', identity:'本地', role:'成员', status:'active' },
    { id:'person-3', name:'青简', identity:'OIDC', role:'成员', status:'active' },
    { id:'person-4', name:'雅集管理员', identity:'本地', role:'管理员', status:'active', recovery:true },
  ],
  jobs: [
    { id:'job-201', target:'交互地图工坊', type:'Git 导入', status:'failed', message:'签发证书不在已配置的信任链中（模拟）。', attempts:1 },
    { id:'job-202', target:'周报速写 v1.2.0', type:'包检查', status:'done', message:'示例包结构检查完成。', attempts:1 },
    { id:'job-203', target:'山行手记 v1.3.0', type:'预览检查', status:'done', message:'示例产物清单已生成。', attempts:1 },
  ],
  audit: [
    { id:'audit-401', actor:'雅集管理员', action:'设为精选', target:'周报速写', reason:'核对用途、样例与维护归属（示例）。', at:'2026-11-28 09:42' },
  ],
  settings: { registration:true, mode:'内网离线', ldap:true, oidc:false, gitHost:'gitea.example.invalid' },
  activity:{ member:{saved:{},likes:[]}, author:{saved:{},likes:[]}, admin:{saved:{},likes:[]} },
}
