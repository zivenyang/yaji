/* 作品预览弹窗原型：纯前端演示数据，不连接雅集 API，也不执行真实作品文件。 */

const COVERS = {
  ridge: '../assets/ridge.svg',
  notes: '../assets/notes.svg',
  atlas: '../assets/atlas.svg',
  letters: '../assets/letters.svg',
  spectrum: '../assets/spectrum.svg',
  city: '../assets/city.svg',
}

const PROMPT_TEXT = [
  '你是一位克制、具体的品牌写作者。',
  '',
  '写作目标：把「{主题}」写成读者愿意继续读下去的一段话。',
  '读者：{读者}。语气：{语气}。',
  '',
  '约束：',
  '1. 先给结论，再给一个可验证的细节。',
  '2. 不使用形容词堆叠，不写空泛的愿景。',
  '3. 每段不超过三句；总长度不超过 180 字。',
  '',
  '输出格式：',
  '- 标题：不超过 12 字',
  '- 正文：2 段',
  '- 可选：一句给编辑的批注',
].join('\n')

const works = [
  {
    id: 'site',
    title: '山行手记',
    kind: 'site',
    kindLabel: '静态网页',
    kindIcon: 'i-globe',
    cover: COVERS.ridge,
    summary: '沿着山脊与溪谷切换路线，记录每一段路的坡度、补给与视野。',
    owner: { name: '林见', handle: '@linjian', initial: '林' },
    updated: '3 天前更新',
    package: '@linjian/shanxing-shouji',
    version: 'v1.2.0',
    versionDate: '发布于 2026-12-04',
    size: '4.8 MB',
    versions: [
      { version: 'v1.2.0', date: '2026-12-04' },
      { version: 'v1.1.0', date: '2026-11-18' },
    ],
    stats: { views: 12800, installs: 1240, likes: 328, bookmarks: 96, comments: 42 },
    tags: ['户外', '地图', '交互'],
    license: 'CC BY-NC 4.0',
    allowFork: true,
    primary: 'external',
    conditions: [['i-shield', '离线可用'], ['i-globe', '无外部 API'], ['i-monitor', '响应式']],
    files: [
      { path: 'index.html', size: '3.2 KB', type: 'html' },
      { path: 'assets/route.js', size: '18.4 KB', type: 'js' },
      { path: 'assets/style.css', size: '9.1 KB', type: 'css' },
      { path: 'assets/ridge.svg', size: '212 KB', type: 'image' },
    ],
  },
  {
    id: 'doc',
    title: '周报速写',
    kind: 'doc',
    kindLabel: '文档集',
    kindIcon: 'i-file-text',
    cover: COVERS.notes,
    summary: '把一周的碎片整理成可复用的工作记录：目标、流水与复盘。',
    owner: { name: '明镜', handle: '@mingjing', initial: '明' },
    updated: '6 小时前更新',
    package: '@mingjing/weekly-notes',
    version: 'v0.9.4',
    versionDate: '发布于 2026-12-03',
    size: '286 KB',
    versions: [
      { version: 'v0.9.4', date: '2026-12-03' },
      { version: 'v0.9.3', date: '2026-11-26' },
    ],
    stats: { views: 8600, installs: 320, likes: 512, bookmarks: 233, comments: 87 },
    tags: ['效率', '写作', '模板'],
    license: 'CC BY 4.0',
    allowFork: true,
    primary: 'download',
    conditions: [['i-file-text', '纯文本'], ['i-shield', '离线可用']],
    files: [
      { path: 'README.md', size: '4.1 KB', type: 'md' },
      { path: '01-目标.md', size: '2.8 KB', type: 'md' },
      { path: '02-流水.md', size: '6.4 KB', type: 'md' },
      { path: '03-复盘.md', size: '3.7 KB', type: 'md' },
    ],
    activeFile: 'README.md',
  },
  {
    id: 'office',
    title: '季度复盘',
    kind: 'office',
    kindLabel: 'Office 文档',
    kindIcon: 'i-sheet',
    cover: COVERS.atlas,
    summary: '一份可阅读的季度复盘包：表格、纪要与汇报稿保持同一套数据。',
    owner: { name: '林见', handle: '@linjian', initial: '林' },
    updated: '昨天更新',
    package: '@linjian/quarterly-review',
    version: 'v2.0.1',
    versionDate: '发布于 2026-12-05',
    size: '1.9 MB',
    versions: [
      { version: 'v2.0.1', date: '2026-12-05' },
      { version: 'v2.0.0', date: '2026-11-30' },
    ],
    stats: { views: 5400, installs: 512, likes: 168, bookmarks: 74, comments: 19 },
    tags: ['复盘', '数据', '汇报'],
    license: 'CC BY 4.0',
    allowFork: false,
    primary: 'download',
    conditions: [['i-lock', '只读'], ['i-shield', '无宏']],
    files: [
      { path: '季度复盘.xlsx', size: '18.6 KB', type: 'xlsx' },
      { path: '复盘纪要.docx', size: '42.1 KB', type: 'docx' },
      { path: '汇报.pptx', size: '1.8 MB', type: 'pptx' },
    ],
    activeFile: '季度复盘.xlsx',
  },
  {
    id: 'prompt',
    title: '品牌语气提示词',
    kind: 'prompt',
    kindLabel: '提示词',
    kindIcon: 'i-spark',
    cover: COVERS.letters,
    summary: '一套克制的品牌写作约束，包含角色、读者、语气与输出格式。',
    owner: { name: '明镜', handle: '@mingjing', initial: '明' },
    updated: '2 天前更新',
    package: '@mingjing/brand-voice',
    version: 'v1.4.0',
    versionDate: '发布于 2026-12-02',
    size: '12 KB',
    versions: [
      { version: 'v1.4.0', date: '2026-12-02' },
      { version: 'v1.3.0', date: '2026-11-21' },
    ],
    stats: { views: 22000, installs: 2300, likes: 902, bookmarks: 411, comments: 130 },
    tags: ['品牌', '写作', 'Agent'],
    license: 'CC BY 4.0',
    allowFork: true,
    primary: 'copy',
    conditions: [['i-terminal', 'Agent 可用'], ['i-copy', '可复制']],
    files: [{ path: 'prompt.md', size: '1.8 KB', type: 'md' }],
    activeFile: 'prompt.md',
  },
  {
    id: 'tide',
    title: '潮汐时钟',
    kind: 'site',
    kindLabel: '静态网页',
    kindIcon: 'i-globe',
    cover: COVERS.spectrum,
    summary: '把当天的潮汐、月相与最佳散步时间放进一枚安静的时钟。',
    owner: { name: '顾帆', handle: '@gufan', initial: '顾' },
    updated: '5 天前更新',
    package: '@gufan/tide-clock',
    version: 'v1.0.3',
    versionDate: '发布于 2026-11-28',
    size: '2.1 MB',
    versions: [{ version: 'v1.0.3', date: '2026-11-28' }, { version: 'v1.0.0', date: '2026-11-09' }],
    stats: { views: 4300, installs: 288, likes: 76, bookmarks: 31, comments: 8 },
    tags: ['潮汐', '可视化'],
    license: 'CC BY-NC 4.0',
    allowFork: true,
    primary: 'external',
    conditions: [['i-shield', '离线可用'], ['i-monitor', '响应式']],
    files: [
      { path: 'index.html', size: '2.4 KB', type: 'html' },
      { path: 'assets/tide.js', size: '12.8 KB', type: 'js' },
      { path: 'assets/style.css', size: '6.2 KB', type: 'css' },
    ],
  },
  {
    id: 'city',
    title: '城市索引',
    kind: 'doc',
    kindLabel: '文档集',
    kindIcon: 'i-file-text',
    cover: COVERS.city,
    summary: '按街区整理的书店、咖啡馆与走路路线，适合打印后随身携带。',
    owner: { name: '顾帆', handle: '@gufan', initial: '顾' },
    updated: '1 周前更新',
    package: '@gufan/city-index',
    version: 'v2.2.0',
    versionDate: '发布于 2026-11-24',
    size: '1.2 MB',
    versions: [{ version: 'v2.2.0', date: '2026-11-24' }, { version: 'v2.1.0', date: '2026-10-30' }],
    stats: { views: 7200, installs: 460, likes: 244, bookmarks: 118, comments: 33 },
    tags: ['城市', '索引'],
    license: 'CC BY 4.0',
    allowFork: true,
    primary: 'download',
    conditions: [['i-file-text', '纯文本'], ['i-shield', '离线可用']],
    files: [
      { path: 'README.md', size: '3.8 KB', type: 'md' },
      { path: '街区/书店.md', size: '5.2 KB', type: 'md' },
      { path: '街区/咖啡.md', size: '4.4 KB', type: 'md' },
    ],
    activeFile: 'README.md',
  },
]

const state = {
  activeWorkId: null,
  lastWorkId: null,
  activeFile: {},
  liked: {},
  bookmarked: {},
  following: false,
  visitor: new URLSearchParams(location.search).has('visitor'),
  pdfPage: {},
  pdfZoom: 100,
  standalone: null,
}

const $ = (selector, root = document) => root.querySelector(selector)
const $$ = (selector, root = document) => [...root.querySelectorAll(selector)]
const icon = (name, extra = '') => `<svg class="icon"${extra ? ` ${extra}` : ''}><use href="#${name}"></use></svg>`

function escapeHtml(value) {
  return String(value).replace(/[&<>"']/g, char => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[char]))
}

function formatCount(value) {
  if (value === null || value === undefined) return '—'
  return value.toLocaleString('zh-CN')
}

function currentTheme() {
  return document.documentElement.classList.contains('dark') ? 'dark' : 'light'
}

function setTheme(theme) {
  document.documentElement.classList.toggle('dark', theme === 'dark')
  try { localStorage.setItem('yaji.prototype.theme', theme) } catch { /* prototype */ }
}

function bootStatic() {
  if (new URLSearchParams(location.search).has('static')) document.documentElement.classList.add('static')
}

function bootTheme() {
  const requested = new URLSearchParams(location.search).get('theme')
  let stored = null
  try { stored = localStorage.getItem('yaji.prototype.theme') } catch { /* prototype */ }
  setTheme(requested === 'dark' || requested === 'light' ? requested : stored === 'dark' ? 'dark' : 'light')
}

/* ---------------- feed ---------------- */

function cardHtml(work) {
  return `<article class="work-card" data-work="${work.id}">
    <button class="card-hit" type="button" aria-label="预览作品：${escapeHtml(work.title)}"></button>
    <div class="card-cover">
      <img src="${work.cover}" alt="" loading="lazy" decoding="async">
      <span class="preview-beacon">${icon('i-play')}<span>预览</span></span>
    </div>
    <div class="card-body">
      <h3 class="card-title">${escapeHtml(work.title)}</h3>
      <div class="card-tags">${work.tags.slice(0, 2).map(tag => `<span class="mini-tag">${escapeHtml(tag)}</span>`).join('')}</div>
      <div class="card-foot">
        <span class="card-author"><span class="avatar">${work.owner.initial}</span><span>${escapeHtml(work.owner.name)}</span></span>
        <span class="card-stats">
          <span title="点赞">${icon('i-heart')}${formatCount(work.stats.likes)}</span>
          <span title="收藏">${icon('i-bookmark')}${formatCount(work.stats.bookmarks)}</span>
          <span title="安装量（下载完成）">${icon('i-download')}${formatCount(work.stats.installs)}</span>
        </span>
      </div>
    </div>
  </article>`
}

function renderFeed() {
  $('#feed-grid').innerHTML = works.map(cardHtml).join('')
  $$('.work-card').forEach(card => {
    card.addEventListener('click', event => {
      const hit = event.target.closest('.card-hit')
      if (!hit) return
      if (event.metaKey || event.ctrlKey || event.shiftKey) return
      const id = card.dataset.work
      openPreview(id)
    })
  })
}

/* ---------------- modal ---------------- */

function workById(id) {
  return works.find(work => work.id === id) || null
}

function activeFile(work) {
  if (work.kind === 'doc' || work.kind === 'office') return state.activeFile[work.id] || work.activeFile || work.files[0]?.path
  if (work.kind === 'prompt') return work.files[0]?.path || 'prompt.md'
  return work.files[0]?.path || 'index.html'
}

function currentStats(work) {
  const liked = !!state.liked[work.id]
  const bookmarked = !!state.bookmarked[work.id]
  return {
    ...work.stats,
    likes: work.stats.likes + (liked ? 1 : 0),
    bookmarks: work.stats.bookmarks + (bookmarked ? 1 : 0),
    liked,
    bookmarked,
  }
}

function statTile(key, iconName, value, label, options = {}) {
  const hidden = options.hidden || false
  const classes = ['stat']
  if (hidden) classes.push('is-hidden')
  return `<div class="${classes.join(' ')}" data-stat="${key}" aria-label="${escapeHtml(label)}：${value === null ? '不可见' : formatCount(value)}" title="${escapeHtml(label)}${value === null ? '（作者未公开）' : `：${formatCount(value)}`}">
    ${icon(iconName)}
    <span class="stat-value">${formatCount(value)}</span>
  </div>`
}

function renderStats(work) {
  const stats = currentStats(work)
  const entries = [
    ['views', 'i-eye', stats.views, '浏览', { hidden: stats.views === null }],
    ['installs', 'i-download', stats.installs, '安装量（下载完成）', { hidden: stats.installs === null }],
    ['likes', 'i-heart', stats.likes, '点赞'],
    ['bookmarks', 'i-bookmark', stats.bookmarks, '收藏'],
    ['comments', 'i-message', stats.comments, '讨论'],
  ].filter(([key, , value]) => state.visitor ? key !== 'installs' : true)
  const container = $('#stats')
  container.classList.toggle('is-four', entries.length === 4)
  container.innerHTML = entries.map(([key, iconName, value, label, options]) => statTile(key, iconName, value, label, options)).join('')
  syncMobileStats(work)
}

function renderActions(work) {
  const stats = currentStats(work)
  const like = $('#like-action')
  const bookmark = $('#bookmark-action')
  like.classList.toggle('is-on', stats.liked)
  bookmark.classList.toggle('is-on', stats.bookmarked)
  like.setAttribute('aria-pressed', String(stats.liked))
  bookmark.setAttribute('aria-pressed', String(stats.bookmarked))
  like.querySelector('span').textContent = stats.liked ? '已点赞' : '点赞'
  bookmark.querySelector('span').textContent = stats.bookmarked ? '已收藏' : '收藏'
}

function syncMobileStats(work) {
  const stats = currentStats(work)
  $('#mobile-like').classList.toggle('is-on', stats.liked)
  $('#mobile-bookmark').classList.toggle('is-on', stats.bookmarked)
  $('#mobile-like').setAttribute('aria-pressed', String(stats.liked))
  $('#mobile-bookmark').setAttribute('aria-pressed', String(stats.bookmarked))
}

function primaryConfig(work) {
  if (work.primary === 'copy') return { label: '复制提示词', done: '已复制', icon: 'i-copy' }
  if (work.primary === 'download') return { label: '下载原件', done: '已开始下载', icon: 'i-download' }
  return { label: '在新窗口打开', done: '已打开', icon: 'i-external' }
}

function renderIdentity(work) {
  $('#work-cover').src = work.cover
  $('#work-cover').alt = ''
  $('#work-kind').innerHTML = `${icon(work.kindIcon)}<span>${escapeHtml(work.kindLabel)}</span>`
  $('#work-updated').textContent = work.updated
  $('#preview-title').textContent = work.title
  $('#author-avatar').textContent = work.owner.initial
  $('#author-name').textContent = work.owner.name
  $('#author-handle').textContent = work.owner.handle
  $('#work-summary').textContent = work.summary
  $('#version-text').textContent = work.version
  $('#version-date').textContent = work.versionDate
  $('#size-chip').textContent = work.size
  $('#license').innerHTML = `${icon('i-scale')}<span>${escapeHtml(work.license)}</span>`
  $('#fork-note').innerHTML = work.allowFork
    ? `${icon('i-git-fork')}<span>允许 Fork</span>`
    : `${icon('i-lock')}<span>不可 Fork</span>`
  $('#follow-btn').classList.toggle('is-following', state.following)
  $('#follow-btn').innerHTML = state.following ? icon('i-check') : icon('i-user-plus')
  $('#follow-btn').setAttribute('aria-label', state.following ? '取消关注作者' : '关注作者')

  const primary = primaryConfig(work)
  $('#primary-label').textContent = primary.label
  $('#primary-icon').innerHTML = `<use href="#${primary.icon}"></use>`
  $('#mobile-primary-label').textContent = primary.label
  $('#mobile-primary-icon').innerHTML = `<use href="#${primary.icon}"></use>`
}

function renderContents(work) {
  const container = $('#contents')
  if (work.kind === 'site') {
    container.innerHTML = work.files.map(file => `<div class="content-file" title="作品文件">
      ${icon(fileIcon(file.type))}<span class="file-name">${escapeHtml(file.path)}</span><span class="file-size">${escapeHtml(file.size)}</span>
    </div>`).join('')
    return
  }
  const active = activeFile(work)
  container.innerHTML = work.files.map(file => `<button class="content-file${file.path === active ? ' is-active' : ''}" type="button" data-file="${escapeHtml(file.path)}">
    ${icon(fileIcon(file.type))}<span class="file-name">${escapeHtml(file.path)}</span><span class="file-size">${escapeHtml(file.size)}</span>
  </button>`).join('')
  $$('.content-file', container).forEach(button => {
    button.addEventListener('click', () => {
      state.activeFile[work.id] = button.dataset.file
      renderContents(work)
      renderStage(work)
      updateStageAddress(work)
    })
  })
}

function fileIcon(type) {
  if (['xlsx', 'csv'].includes(type)) return 'i-sheet'
  if (['docx', 'doc'].includes(type)) return 'i-file-text'
  if (['pptx', 'ppt'].includes(type)) return 'i-presentation'
  if (['js', 'css', 'html'].includes(type)) return 'i-file-code'
  if (['png', 'jpg', 'svg', 'image'].includes(type)) return 'i-image'
  return 'i-file-text'
}

function renderConditions(work) {
  const conditions = work.conditions || []
  $('#conditions').innerHTML = conditions.map(([iconName, label]) => `<span class="tag">${icon(iconName)}${escapeHtml(label)}</span>`).join('')
}

function renderTags(work) {
  $('#tags').innerHTML = work.tags.map(tag => `<span class="tag">${icon('i-tag')}${escapeHtml(tag)}</span>`).join('')
}

function renderRail(work) {
  renderIdentity(work)
  renderStats(work)
  renderActions(work)
  renderContents(work)
  renderTags(work)
  renderConditions(work)
}

function updateStageAddress(work) {
  const file = activeFile(work)
  const packageLine = work.kind === 'site' ? work.package : `${work.package} / ${file}`
  $('#preview-package').textContent = packageLine
  $('#preview-package').title = packageLine
}

function renderStage(work) {
  const screen = $('#stage-screen')
  if (work.kind === 'site') {
    screen.innerHTML = siteFrame(work)
    $('#stage-viewport').textContent = '自适应'
    renderViewerTools(work)
    return
  }
  if (work.kind === 'doc') {
    screen.innerHTML = docViewer(work)
    $('#stage-viewport').textContent = 'A4'
    renderViewerTools(work)
    return
  }
  if (work.kind === 'office') {
    screen.innerHTML = officeViewer(work)
    $('#stage-viewport').textContent = 'PDF'
    renderViewerTools(work)
    bindOfficeViewer(work)
    return
  }
  screen.innerHTML = promptViewer(work)
  $('#stage-viewport').textContent = 'Markdown'
  renderViewerTools(work)
}

function renderViewerTools(work) {
  const container = $('#viewer-tools')
  if (work.kind !== 'office') {
    container.hidden = true
    container.innerHTML = ''
    return
  }
  const file = activeFile(work)
  const meta = officeMeta(file)
  const page = pdfPage(work, file)
  const zoom = state.pdfZoom || 100
  container.hidden = false
  container.innerHTML = `<div class="viewer-tools-row">
    <div class="pdf-pager"><button type="button" data-pdf-prev aria-label="上一页" title="上一页">${icon('i-chevron-down')}</button><span data-pdf-page>${page} / ${meta.pages}</span><button type="button" data-pdf-next aria-label="下一页" title="下一页">${icon('i-chevron-down')}</button></div>
    <span class="pdf-sep"></span>
    <div class="pdf-zoom"><button type="button" data-pdf-zoom-out aria-label="缩小">−</button><span data-pdf-zoom>${zoom}%</span><button type="button" data-pdf-zoom-in aria-label="放大">+</button><button type="button" data-pdf-fit>适配</button></div>
  </div>`
}

function openPreview(id) {
  const work = workById(id)
  if (!work) return
  state.activeWorkId = id
  state.lastWorkId = id
  state.activeFile[id] = state.activeFile[id] || work.activeFile || work.files[0]?.path
  renderRail(work)
  renderStage(work)
  updateStageAddress(work)
  $('#modal-layer').hidden = false
  document.body.classList.add('modal-open')
  if (location.hash !== `#${id}`) history.replaceState(null, '', `${location.pathname}${location.search}#${id}`)
  requestAnimationFrame(() => $('#preview-modal').classList.add('is-open'))
  setTimeout(() => $('#preview-modal').focus({ preventScroll: true }), 30)
}

function closePreview() {
  state.activeWorkId = null
  $('#modal-layer').hidden = true
  document.body.classList.remove('modal-open')
  if (location.hash) history.replaceState(null, '', `${location.pathname}${location.search}`)
  const last = document.querySelector(`.work-card[data-work="${state.lastWorkId || ''}"] .card-hit`)
  if (last) last.focus({ preventScroll: true })
}

function bootFromHash() {
  const id = location.hash.replace(/^#/, '')
  if (id && workById(id)) openPreview(id)
}

/* ---------------- site demo ---------------- */

function siteFrame(work) {
  const src = `data:text/html;charset=utf-8,${encodeURIComponent(siteHtml(work))}`
  return `<iframe title="${escapeHtml(work.title)} 交互预览" sandbox="allow-scripts" src="${src}"></iframe>`
}

function siteHtml(work) {
  return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><style>
    *{box-sizing:border-box}html,body{margin:0;min-height:100%}body{background:#f7f4eb;color:#23281f;font-family:"PingFang SC","Microsoft YaHei",system-ui,sans-serif}
    .site-demo{min-height:100vh}.site-nav{display:flex;align-items:center;justify-content:space-between;height:46px;padding:0 24px;border-bottom:1px solid #e1ddd0;background:#fbf9f2}
    .site-brand{display:flex;align-items:center;gap:8px;font-size:14px;font-weight:750;letter-spacing:-.03em}.site-mark{width:20px;height:20px;border-radius:6px;background:#2d3b2b;color:#f7f4eb;display:grid;place-items:center;font-size:10px}
    .site-links{display:flex;gap:16px;color:#7c7f72;font-size:10.5px}.site-links b{color:#2d3b2b}
    .site-hero{position:relative;display:grid;grid-template-columns:1.05fr .95fr;gap:22px;padding:22px 26px 18px;overflow:hidden}
    .site-hero:before{content:"";position:absolute;inset:0;background:linear-gradient(120deg,#f7f4eb 12%,#eee9da 60%,#e4e3d1);z-index:0}.site-hero>*{position:relative;z-index:1}
    .site-copy{padding-top:5px}.site-eyebrow{display:inline-flex;align-items:center;gap:5px;color:#7b806d;font-size:8px;font-weight:650;letter-spacing:.08em}.site-eyebrow i{width:5px;height:5px;border-radius:99px;background:#6d7f5d}
    h1{margin:10px 0 9px;font-size:clamp(27px,3.8vw,38px);line-height:1.08;font-weight:780;letter-spacing:-.055em}h1 em{color:#6b7d5a;font-style:normal}
    .site-sub{max-width:360px;color:#76786b;font-size:12px;line-height:1.7}.site-actions{display:flex;align-items:center;gap:8px;margin-top:14px}
    .site-btn{display:inline-flex;align-items:center;gap:5px;min-height:30px;padding:0 11px;border:1px solid #d7d3c3;border-radius:6px;background:#fbf9f2;color:#4e5345;font-size:10px}.site-btn.primary{border-color:#2d3b2b;background:#2d3b2b;color:#f7f4eb}
    .site-art{position:relative;min-height:160px;border:1px solid #d8d4c3;border-radius:10px;overflow:hidden;background:#dde2cf}.site-art img{width:100%;height:100%;object-fit:cover;display:block}
    .stamp{position:absolute;right:8px;bottom:8px;display:flex;align-items:center;gap:4px;padding:4px 6px;border-radius:5px;background:rgba(247,244,235,.9);color:#4f5744;font-size:8px;backdrop-filter:blur(6px)}
    .site-body{display:grid;grid-template-columns:1.25fr .75fr;gap:16px;padding:0 26px 14px}.route-card{border:1px solid #e1ddd0;border-radius:10px;background:#fbf9f2;overflow:hidden}
    .route-tabs{display:flex;gap:2px;padding:6px;border-bottom:1px solid #e1ddd0}.route-tab{display:inline-flex;align-items:center;gap:5px;min-height:27px;padding:0 10px;border:1px solid transparent;border-radius:5px;background:transparent;color:#858777;font-size:10px;font-family:inherit;cursor:pointer}
    .route-tab.is-active{border-color:#d6d2c2;background:#f1eee4;color:#2d3b2b;font-weight:650}.route-tab i{width:5px;height:5px;border-radius:99px;background:#b9b6a7}.route-tab.is-active i{background:#6d7f5d}
    .route-map{position:relative;height:150px;background:linear-gradient(160deg,#f0eddf,#e8e7d8);overflow:hidden}.route-map svg{width:100%;height:100%;display:block}
    .route-stats{display:grid;grid-template-columns:repeat(3,1fr);border-top:1px solid #e1ddd0}.route-stat{padding:8px 10px;border-right:1px solid #e1ddd0}.route-stat:last-child{border-right:0}
    .route-stat b{display:block;font-size:14px;letter-spacing:-.03em}.route-stat span{color:#929383;font-size:8px}
    .note-card{padding:12px;border:1px solid #e1ddd0;border-radius:10px;background:#fbf9f2}.note-card h3{margin:0 0 6px;font-size:11px}.note-card p{margin:0 0 8px;color:#7b7c6d;font-size:9.5px;line-height:1.7}
    .note-list{display:grid;gap:5px}.note-item{display:flex;align-items:center;gap:6px;color:#5f6254;font-size:9px}.note-item i{width:4px;height:4px;border-radius:99px;background:#8a9a74}.note-item span{margin-left:auto;color:#a4a393}
    .site-footer{display:flex;align-items:center;justify-content:space-between;padding:0 26px 12px;color:#a2a18f;font-size:8px}
    .route-path{transition:opacity .2s ease}.route-path.is-hidden{opacity:0}
    @media(max-width:560px){.site-hero{grid-template-columns:1fr;padding:18px}.site-art{min-height:120px}.site-body{grid-template-columns:1fr;padding:0 18px 18px}.site-nav{padding:0 14px}.site-links{display:none}.site-footer{padding:0 18px 12px}}
  </style></head><body><div class="site-demo">
    <nav class="site-nav"><span class="site-brand"><span class="site-mark">山</span>山行手记</span><span class="site-links"><b>路线</b><span>装备</span><span>关于</span></span></nav>
    <section class="site-hero"><div class="site-copy"><span class="site-eyebrow"><i></i>户外 · 路线手记</span><h1>沿着山脊，<br>把路走成<em>自己的</em>。</h1><p class="site-sub">从石阶到风口，记录每一段山脊与溪谷的坡度、补给和视野。选一条路线，看看今天的光线。</p><div class="site-actions"><button class="site-btn primary" type="button">开始探索 →</button><button class="site-btn" type="button">下载 GPX</button></div></div><div class="site-art"><svg viewBox="0 0 600 380" preserveAspectRatio="xMidYMid slice" role="img" aria-label="山脊与雾"><defs><linearGradient id="artSky" x1="0" y1="0" x2="1" y2="1"><stop stop-color="#dfe7d2"/><stop offset=".55" stop-color="#e8e6d3"/><stop offset="1" stop-color="#d7d7c3"/></linearGradient><linearGradient id="artFar" x1="0" y1="0" x2="0" y2="1"><stop stop-color="#a9b394"/><stop offset="1" stop-color="#c9ceb5"/></linearGradient><linearGradient id="artNear" x1="0" y1="0" x2="1" y2="1"><stop stop-color="#5b6d54"/><stop offset="1" stop-color="#2f3d2c"/></linearGradient></defs><rect width="600" height="380" fill="url(#artSky)"/><circle cx="452" cy="106" r="42" fill="#f3ead0" opacity=".72"/><path d="M0 292 118 176 196 248 306 128 386 232 470 168 600 282V380H0Z" fill="url(#artFar)"/><path d="M0 328 132 238 234 300 350 210 438 292 520 246 600 318V380H0Z" fill="url(#artNear)" opacity=".94"/><g fill="none" stroke="#f3f0e4" stroke-width="1.2" opacity=".26"><path d="M0 258h600M0 288h600M0 318h600"/></g><path d="M92 330C190 304 224 268 314 258S428 224 512 190" fill="none" stroke="#f7f4eb" stroke-width="2.2" stroke-linecap="round" stroke-dasharray="5 5" opacity=".9"/><g fill="#f7f4eb" stroke="#4f6b4f" stroke-width="1.6"><circle cx="92" cy="330" r="4"/><circle cx="226" cy="270" r="4"/><circle cx="364" cy="238" r="4"/><circle cx="512" cy="190" r="4"/></g><g fill="#eef0e4" opacity=".24"><path d="M-40 120c80-24 120 10 190-8s120-34 190-12 100 4 160-18V0H-40Z"/><path d="M240 168c50-14 80 4 122-8s70-18 112-6 70 2 106-10v-36c-50 20-90 4-130 12s-76 20-120 10-64-2-90 10Z"/></g></svg><span class="stamp">◐ 06:42 · 山脊有雾</span></div></section>
    <section class="site-body"><div class="route-card"><div class="route-tabs"><button class="route-tab is-active" type="button" data-route="ridge"><i></i>山脊线</button><button class="route-tab" type="button" data-route="valley"><i></i>溪谷线</button></div>
      <div class="route-map"><svg viewBox="0 0 420 220" role="img" aria-label="路线示意图">
        <g stroke="#d2cfbd" stroke-width="1" fill="none" opacity=".7"><path d="M-20 170 C60 130 110 150 170 120 S300 95 440 120"/><path d="M-20 195 C70 160 120 180 190 145 S310 120 440 140"/><path d="M20 60 C100 90 130 55 210 80 S330 55 410 70"/></g>
        <g fill="#b7bda7" opacity=".55"><circle cx="74" cy="152" r="2"/><circle cx="152" cy="129" r="2"/><circle cx="246" cy="104" r="2"/><circle cx="344" cy="99" r="2"/><circle cx="206" cy="176" r="2"/></g>
        <path class="route-path" data-route="ridge" d="M28 184 C86 172 94 128 152 124 S244 80 300 94 S372 66 398 48" fill="none" stroke="#4f6b4f" stroke-width="2.2" stroke-linecap="round"/>
        <path class="route-path is-hidden" data-route="valley" d="M28 190 C66 164 118 174 160 152 S238 164 286 132 S358 142 398 112" fill="none" stroke="#8a7a55" stroke-width="2.2" stroke-linecap="round" stroke-dasharray="4 4"/>
        <g class="route-path" data-route="ridge"><circle cx="28" cy="184" r="4" fill="#f7f4eb" stroke="#4f6b4f" stroke-width="2"/><circle cx="152" cy="124" r="4" fill="#f7f4eb" stroke="#4f6b4f" stroke-width="2"/><circle cx="300" cy="94" r="4" fill="#f7f4eb" stroke="#4f6b4f" stroke-width="2"/><circle cx="398" cy="48" r="4" fill="#4f6b4f"/><text x="38" y="178" fill="#7b806d" font-size="6">石阶口</text><text x="160" y="118" fill="#7b806d" font-size="6">风口</text><text x="308" y="88" fill="#7b806d" font-size="6">营地</text></g>
        <g class="route-path is-hidden" data-route="valley"><circle cx="28" cy="190" r="4" fill="#f7f4eb" stroke="#8a7a55" stroke-width="2"/><circle cx="160" cy="152" r="4" fill="#f7f4eb" stroke="#8a7a55" stroke-width="2"/><circle cx="286" cy="132" r="4" fill="#f7f4eb" stroke="#8a7a55" stroke-width="2"/><circle cx="398" cy="112" r="4" fill="#8a7a55"/><text x="38" y="184" fill="#7b806d" font-size="6">溪口</text><text x="168" y="146" fill="#7b806d" font-size="6">水杉林</text><text x="294" y="126" fill="#7b806d" font-size="6">旧桥</text></g>
      </svg></div>
      <div class="route-stats"><div class="route-stat"><b id="route-distance">8.4 km</b><span>距离</span></div><div class="route-stat"><b id="route-climb">640 m</b><span>累计爬升</span></div><div class="route-stat"><b id="route-time">4h 20m</b><span>预计用时</span></div></div></div>
      <aside class="note-card"><h3 id="note-title">山脊线 · 今日提示</h3><p id="note-copy">风口附近风力 4 级，建议在 10:00 前通过。营地水源已关闭，请自带 1.5L。</p><div class="note-list"><div class="note-item"><i></i>石阶口<span>0.0 km</span></div><div class="note-item"><i></i>风口<span>2.6 km</span></div><div class="note-item"><i></i>营地<span>5.8 km</span></div><div class="note-item"><i></i>下山口<span>8.4 km</span></div></div></aside></section>
    <footer class="site-footer"><span>一条路线，一张手记。© 2026 林见</span><span>最后更新 · 12 月 4 日</span></footer>
  </div><script>
    const routes={ridge:{distance:'8.4 km',climb:'640 m',time:'4h 20m',title:'山脊线 · 今日提示',copy:'风口附近风力 4 级，建议在 10:00 前通过。营地水源已关闭，请自带 1.5L。'},valley:{distance:'6.2 km',climb:'380 m',time:'3h 10m',title:'溪谷线 · 今日提示',copy:'水杉林段有薄雾，旧桥湿滑。溪口补给点今日营业至 16:00。'}};
    document.querySelectorAll('.route-tab').forEach(tab=>tab.addEventListener('click',()=>{
      const route=tab.dataset.route;
      document.querySelectorAll('.route-tab').forEach(item=>item.classList.toggle('is-active',item===tab));
      document.querySelectorAll('.route-path').forEach(path=>path.classList.toggle('is-hidden',path.dataset.route!==route));
      const data=routes[route];document.getElementById('route-distance').textContent=data.distance;document.getElementById('route-climb').textContent=data.climb;document.getElementById('route-time').textContent=data.time;document.getElementById('note-title').textContent=data.title;document.getElementById('note-copy').textContent=data.copy;
    }));
  <\/script></body></html>`
}

/* ---------------- doc viewer ---------------- */

const DOC_CONTENT = {
  'README.md': {
    title: '周报速写',
    kicker: 'README.md',
    html: `<div class="doc-meta"><span>v0.9.4</span><span>·</span><span>4 个文件</span><span>·</span><span>更新于 12 月 3 日</span></div>
      <h1>周报速写</h1>
      <p>把一周的碎片整理成可复用的工作记录。目标、流水与复盘分开写，周五下午只花二十分钟。</p>
      <div class="rule"></div>
      <h2>这一周</h2>
      <div class="checklist">
        <div class="check done"><span class="box">${icon('i-check')}</span><span>把发布流程压缩到三次点击</span></div>
        <div class="check done"><span class="box">${icon('i-check')}</span><span>补完 11 月的版本对比</span></div>
        <div class="check"><span class="box"></span><span>把会议记录同步到 Issue</span></div>
      </div>
      <h2>流水</h2>
      <table><thead><tr><th>日期</th><th>做了什么</th><th>结果</th></tr></thead><tbody>
        <tr><td>周一</td><td>梳理发布流程</td><td>删掉 2 个确认步骤</td></tr>
        <tr><td>周三</td><td>对比 11 月版本</td><td>找到 3 处回退</td></tr>
        <tr><td>周五</td><td>写复盘</td><td>本周完成</td></tr>
      </tbody></table>
      <h2>下周三件事</h2>
      <ul><li>把 Issue 模板补上复现步骤</li><li>给版本对比加一个固定链接</li><li>清理过期的演示数据</li></ul>
      <blockquote>周报不是汇报，是把这一周重新读一遍。</blockquote>
      <h2>片段</h2>
      <pre><span class="c"># 周五下午的 20 分钟</span>
<span class="k">for</span> day <span class="k">in</span> week:
    note = day.<span class="n">recall</span>()
    <span class="k">if</span> note.<span class="n">worth_sharing</span>:
        weekly.<span class="n">append</span>(note)</pre>
      <p>完整流水在 <code>02-流水.md</code>，复盘模板在 <code>03-复盘.md</code>。</p>`,
  },
  '01-目标.md': {
    title: '本周目标',
    kicker: '01-目标.md',
    html: `<div class="doc-meta"><span>01-目标.md</span><span>·</span><span>2.8 KB</span></div><h1>本周目标</h1><p>只写三件真正重要的事，其他都算噪音。</p><h2>必须完成</h2><ul><li>发布流程从 5 步降到 3 步</li><li>版本对比页支持固定链接</li><li>把 11 月的数据补齐</li></ul><h2>可以推迟</h2><ul><li>新的封面模板</li><li>移动端筛选器</li></ul><h2>判断标准</h2><p>周五下午能在一屏内说清楚这周改变了什么。</p>`,
  },
  '02-流水.md': {
    title: '每日流水',
    kicker: '02-流水.md',
    html: `<div class="doc-meta"><span>02-流水.md</span><span>·</span><span>6.4 KB</span></div><h1>每日流水</h1><p>按天记录事实，不评价。周五再回来看。</p><h2>周一</h2><p>梳理发布流程，删掉两个重复确认步骤。和明镜确认了版本对比的边界。</p><h2>周三</h2><p>对比 11 月版本，找到三处回退。原因都是缓存键没有带版本号。</p><h2>周五</h2><p>写完复盘，把下周的三件事放进模板。</p>`,
  },
  '03-复盘.md': {
    title: '复盘',
    kicker: '03-复盘.md',
    html: `<div class="doc-meta"><span>03-复盘.md</span><span>·</span><span>3.7 KB</span></div><h1>复盘</h1><blockquote>流程变短，不是因为删了步骤，而是因为每一步都有了明确的输出。</blockquote><h2>做对了什么</h2><ul><li>先删确认，再补自动化</li><li>把版本对比当作阅读入口，而不是后台报表</li></ul><h2>下次注意</h2><ul><li>缓存键要带版本</li><li>演示数据要在发布前清掉</li></ul>`,
  },
  '街区/书店.md': {
    title: '街区书店',
    kicker: '街区/书店.md',
    html: `<div class="doc-meta"><span>街区/书店.md</span><span>·</span><span>5.2 KB</span></div><h1>街区书店</h1><p>按走路顺序排列，不走回头路。</p><table><thead><tr><th>店</th><th>街区</th><th>停留</th></tr></thead><tbody><tr><td>南山书屋</td><td>南山路</td><td>40 分钟</td></tr><tr><td>旧雨</td><td>清河坊</td><td>30 分钟</td></tr></tbody></table>`,
  },
  '街区/咖啡.md': {
    title: '街区咖啡',
    kicker: '街区/咖啡.md',
    html: `<div class="doc-meta"><span>街区/咖啡.md</span><span>·</span><span>4.4 KB</span></div><h1>街区咖啡</h1><p>适合坐下写字的地方，有插座，下午不吵。</p><ul><li>南山路 · 07:30 开门</li><li>清河坊 · 有长桌</li><li>江边 · 只在周末</li></ul>`,
  },
}

function docViewer(work) {
  const file = activeFile(work)
  const content = DOC_CONTENT[file] || DOC_CONTENT['README.md']
  return `<div class="viewer doc-viewer">
    <div class="viewer-body"><div class="doc-paper-wrap"><article class="doc-paper">${content.html}</article></div></div>
  </div>`
}

/* ---------------- office viewer ---------------- */

const SHEET_ROWS = [
  ['2026 Q4 复盘', '十月', '十一月', '十二月', '合计', '环比'],
  ['收入', 128000, 146000, 172000, 446000, '+18.4%'],
  ['成本', 61000, 64000, 69000, 194000, '+6.2%'],
  ['毛利', 67000, 82000, 103000, 252000, '+24.1%'],
  ['毛利率', '52.3%', '56.2%', '59.9%', '56.5%', '+2.6pp'],
  ['新增用户', 1840, 2210, 2680, 6730, '+21.3%'],
  ['活跃用户', 9200, 9860, 10840, 29900, '+9.8%'],
  ['流失率', '3.1%', '2.8%', '2.4%', '2.8%', '-0.4pp'],
  [],
  ['重点', '十一月上线的模板', '带来 21% 新增', '十二月保持', '', ''],
  ['风险', '大客户集中在 Q4', '续费日期重叠', '需提前沟通', '', ''],
  ['下一步', '把模板做成可复用组件', '补充移动端', '准备 Q1 计划', '', ''],
  ['负责人', '林见', '明镜', '林见', '', ''],
  ['备注', '模板复用率 41%', '移动端阅读占 28%', '续费沟通已排期', '', ''],
  [],
  [],
]

const OFFICE_META = {
  xlsx: { format: 'XLSX', pages: 3, kind: 'landscape' },
  docx: { format: 'DOCX', pages: 2, kind: 'portrait' },
  pptx: { format: 'PPTX', pages: 4, kind: 'slide' },
}

function officeMeta(file) {
  return file.endsWith('.docx') ? OFFICE_META.docx : file.endsWith('.pptx') ? OFFICE_META.pptx : OFFICE_META.xlsx
}

function pdfKey(work, file) {
  return `${work.id}:${file}`
}

function pdfPage(work, file) {
  const key = pdfKey(work, file)
  return Math.min(officeMeta(file).pages, state.pdfPage[key] || 1)
}

function pdfSheetPage(work, file, page) {
  const ranges = [[1, 16], [9, 16], [10, 14]]
  const [from, to] = ranges[Math.min(page - 1, ranges.length - 1)]
  const rows = SHEET_ROWS.slice(from - 1, to).map((row, index) => {
    const rowNo = from + index
    if (!row.length) return `<tr><th>${rowNo}</th>${Array.from({ length: 6 }).map(() => '<td></td>').join('')}</tr>`
    const cells = row.map((cell, cellIndex) => {
      const isHead = rowNo === 1
      const numeric = typeof cell === 'number'
      const percent = typeof cell === 'string' && cell.includes('%')
      const signed = typeof cell === 'string' && (cell.startsWith('+') || cell.startsWith('-'))
      const total = (rowNo === 2 || rowNo === 3 || rowNo === 4) && cellIndex === 4
      return `<td class="${isHead ? 'head' : ''} ${numeric || percent || signed ? 'num' : ''} ${total ? 'total' : ''}">${cell === '' || cell === undefined ? '' : numeric ? cell.toLocaleString('zh-CN') : cell}</td>`
    }).join('')
    return `<tr><th>${rowNo}</th>${cells}</tr>`
  }).join('')
  const letters = ['A', 'B', 'C', 'D', 'E', 'F']
  return `<div class="pdf-page pdf-page-landscape">
    <div class="pdf-page-head"><span>2026 Q4 复盘</span><span>${escapeHtml(file)} · 打印视图</span></div>
    <table class="pdf-grid"><thead><tr><th></th>${letters.map(letter => `<th>${letter}</th>`).join('')}</tr></thead><tbody>${rows}</tbody></table>
    <div class="pdf-page-foot"><span>季度复盘 · 林见 · 2026-12-05</span><span>第 ${page} / 3 页</span></div>
  </div>`
}

function pdfDocPage(work, file, page) {
  if (page === 1) {
    return `<div class="pdf-page pdf-page-portrait">
      <div class="pdf-doc-head"><span>复盘纪要</span><span>2026 Q4</span></div>
      <h1>2026 Q4 复盘纪要</h1><div class="pdf-doc-sub">季度复盘 · 2026-12-05 · 林见</div>
      <h2>结论</h2><p>Q4 收入 44.6 万，环比增长 18.4%。增长主要来自模板复用，而不是新增渠道。</p>
      <div class="pdf-kpis"><div><b>44.6 万</b><span>季度收入</span></div><div><b>56.5%</b><span>毛利率</span></div><div><b>6,730</b><span>新增用户</span></div></div>
      <h2>做对了什么</h2><ul><li>把模板做成可复用组件，减少重复录入。</li><li>十一月上线的新手引导带来 21% 新增。</li><li>把版本对比放进阅读入口，减少解释成本。</li></ul>
      <div class="pdf-page-foot"><span>复盘纪要.docx · 第 1 / 2 页</span><span>PDF</span></div>
    </div>`
  }
  return `<div class="pdf-page pdf-page-portrait">
    <div class="pdf-doc-head"><span>复盘纪要</span><span>2026 Q4</span></div>
    <h2>风险</h2><ul><li>大客户续费日期集中在 12 月最后一周，需要提前沟通。</li><li>移动端尚未覆盖完整编辑流程。</li></ul>
    <h2>下一步</h2><ul><li>Q1 前完成模板市场的最小闭环。</li><li>补齐移动端阅读体验。</li><li>把复盘数据接入周报模板。</li></ul>
    <div class="pdf-page-foot"><span>复盘纪要.docx · 第 2 / 2 页</span><span>PDF</span></div>
  </div>`
}

function pdfSlidePage(work, file, page) {
  const slides = [
    ['增长来自复用，', '而不是更多渠道。', 'Q4 REVIEW · 2026'],
    ['模板复用', '带来 21% 新增用户。', 'GROWTH · 2026'],
    ['风险与计划', '续费集中，移动端待补齐。', 'RISK · 2026'],
    ['Q1 重点', '模板市场与移动端阅读。', 'NEXT · 2026'],
  ]
  const [title, subtitle, kicker] = slides[Math.min(page - 1, slides.length - 1)]
  return `<div class="pdf-page pdf-page-slide">
    <div class="pdf-slide"><div class="slide-kicker">${kicker}</div><h2>${title}<br>${subtitle}</h2><p class="slide-sub">季度复盘 · 林见 · 2026-12-05</p>
      <div class="pdf-slide-body"><div><div class="bars"><div class="bar" style="--h:48%"></div><div class="bar" style="--h:62%"></div><div class="bar" style="--h:78%"></div><div class="bar" style="--h:92%"></div></div><div class="bar-labels"><span>9 月</span><span>10 月</span><span>11 月</span><span>12 月</span></div></div><div class="slide-kpis"><div class="slide-kpi"><b>+18.4%</b><span>收入环比</span></div><div class="slide-kpi"><b>21.3%</b><span>新增用户环比</span></div><div class="slide-kpi"><b>56.5%</b><span>毛利率</span></div></div></div>
    </div>
    <div class="pdf-page-foot"><span>汇报.pptx · 第 ${page} / 4 页</span><span>PDF</span></div>
  </div>`
}

function officeViewer(work) {
  const file = activeFile(work)
  const page = pdfPage(work, file)
  const pageHtml = file.endsWith('.docx') ? pdfDocPage(work, file, page) : file.endsWith('.pptx') ? pdfSlidePage(work, file, page) : pdfSheetPage(work, file, page)
  return `<div class="viewer office-viewer pdf-viewer">
    <div class="viewer-body pdf-body"><div class="pdf-page-wrap">${pageHtml}</div></div>
  </div>`
}

function bindOfficeViewer(work) {
  const file = activeFile(work)
  const key = pdfKey(work, file)
  const meta = officeMeta(file)
  function setPage(next) {
    state.pdfPage[key] = Math.min(meta.pages, Math.max(1, next))
    renderStage(work)
  }
  $('[data-pdf-prev]')?.addEventListener('click', () => setPage(pdfPage(work, file) - 1))
  $('[data-pdf-next]')?.addEventListener('click', () => setPage(pdfPage(work, file) + 1))
  $('[data-pdf-zoom-out]')?.addEventListener('click', () => { state.pdfZoom = Math.max(75, (state.pdfZoom || 100) - 15); renderStage(work) })
  $('[data-pdf-zoom-in]')?.addEventListener('click', () => { state.pdfZoom = Math.min(145, (state.pdfZoom || 100) + 15); renderStage(work) })
  $('[data-pdf-fit]')?.addEventListener('click', () => { state.pdfZoom = 100; renderStage(work) })
}

/* ---------------- prompt viewer ---------------- */

function promptViewer() {
  return `<div class="viewer prompt-viewer"><div class="viewer-body"><div class="prompt-paper">
    <div class="prompt-kicker">${icon('i-spark')}可复制到任意 Agent 的提示词</div>
    <div class="prompt-block">
      <h3>角色</h3><p>你是一位克制、具体的品牌写作者。</p>
      <h3>写作目标</h3><p>把「<span class="var">{主题}</span>」写成读者愿意继续读下去的一段话。读者：<span class="var">{读者}</span>。语气：<span class="var">{语气}</span>。</p>
      <h3>约束</h3><p>1. 先给结论，再给一个可验证的细节。<br>2. 不使用形容词堆叠，不写空泛的愿景。<br>3. 每段不超过三句；总长度不超过 180 字。</p>
      <pre><span class="c"># 输出格式</span>
<span class="k">标题</span>：不超过 12 字
<span class="k">正文</span>：2 段
<span class="k">批注</span>：一句给编辑的备注</pre>
    </div>
    <div class="prompt-block" style="margin-top:12px">
      <h3>示例输出</h3>
      <p><b>把一周折成一张纸</b></p>
      <p>周三下午，我们把发布流程删到只剩三步。少掉的两次确认没有带来风险，反而让版本对比第一次被真正读完。</p>
      <p style="color:#8d8b82">批注：标题可再短一点，正文第二句可以换成用户原话。</p>
    </div>
    <div class="prompt-meta-row"><span class="prompt-chip">1,842 字</span><span>·</span><span>38 行</span><span>·</span><span>更新于 12 月 2 日</span></div>
  </div></div></div>`
}

/* ---------------- actions ---------------- */

async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    try {
      const area = document.createElement('textarea')
      area.value = text
      area.setAttribute('readonly', '')
      area.style.position = 'fixed'
      area.style.opacity = '0'
      document.body.appendChild(area)
      area.select()
      const ok = document.execCommand('copy')
      area.remove()
      return ok
    } catch {
      return false
    }
  }
}

function flashPrimary(work, label) {
  const config = primaryConfig(work)
  $('#primary-label').textContent = label
  $('#primary-icon').innerHTML = `<use href="#i-check"></use>`
  $('#mobile-primary-label').textContent = label
  $('#mobile-primary-icon').innerHTML = `<use href="#i-check"></use>`
  setTimeout(() => {
    if (state.activeWorkId !== work.id) return
    $('#primary-label').textContent = config.label
    $('#primary-icon').innerHTML = `<use href="#${config.icon}"></use>`
    $('#mobile-primary-label').textContent = config.label
    $('#mobile-primary-icon').innerHTML = `<use href="#${config.icon}"></use>`
  }, 1600)
}

function downloadText(filename, text) {
  try {
    const blob = new Blob([text], { type: 'text/plain;charset=utf-8' })
    const link = document.createElement('a')
    link.href = URL.createObjectURL(blob)
    link.download = filename
    document.body.appendChild(link)
    link.click()
    link.remove()
    setTimeout(() => URL.revokeObjectURL(link.href), 1000)
    return true
  } catch {
    return false
  }
}

function promptText() {
  return PROMPT_TEXT
}

function downloadContent(work) {
  const file = activeFile(work)
  if (work.kind === 'doc' || work.kind === 'prompt') {
    const content = work.kind === 'prompt' ? promptText() : (DOC_CONTENT[file]?.html || '').replace(/<[^>]+>/g, '').replace(/\n{3,}/g, '\n\n')
    return downloadText(file.split('/').pop() || 'document.md', work.kind === 'prompt' ? content : `# ${work.title}\n\n${content}`)
  }
  const rows = SHEET_ROWS.filter(Boolean).map(row => row.map(cell => String(cell ?? '').replaceAll(',', '，')).join(','))
  return downloadText(`${work.title}-${file.split('.').pop()}.csv`, `\uFEFF${rows.join('\n')}`)
}

function standaloneUrl(work) {
  const params = new URLSearchParams(location.search)
  params.set('standalone', work.id)
  params.delete('open')
  return `${location.pathname}?${params.toString()}`
}

async function runPrimary(work) {
  if (work.primary === 'external') {
    window.open(standaloneUrl(work), '_blank', 'noopener,noreferrer')
    flashPrimary(work, '已打开')
    return
  }
  if (work.primary === 'copy') {
    const ok = await copyText(promptText())
    flashPrimary(work, ok ? '已复制' : '复制失败')
    return
  }
  if (work.primary === 'download') {
    const ok = downloadContent(work)
    flashPrimary(work, ok ? '已开始下载' : '下载失败')
  }
}

function discussionHtml(work) {
  const threads = [
    ['路线数据能否导出 GPX？', '林见', '2 天前', '3', 'open'],
    ['溪谷线旧桥的开放时间', '顾帆', '4 天前', '1', 'open'],
    ['希望增加补给点筛选', '明镜', '1 周前', '5', 'closed'],
  ]
  return `<div class="discussion-page">
    <div class="discussion-head"><div><p class="discussion-kicker">讨论</p><h1>${formatCount(work.stats.comments)} 条讨论</h1><p class="discussion-sub">来源：作品 Issues · 公开可见</p></div></div>
    <div class="discussion-list">${threads.map(([title, author, time, replies, state]) => `<article class="thread">
      <span class="thread-icon ${state}">${icon('i-message')}</span>
      <div class="thread-main"><h3>${title}</h3><p>${author} · ${time}</p></div>
      <div class="thread-meta"><span>${replies} 回复</span><span class="thread-state ${state}">${state === 'open' ? '开放' : '已关闭'}</span></div>
    </article>`).join('')}</div>
  </div>`
}

function openDiscussion(work) {
  openStandalone(work, 'discussion')
}

function openStandalone(work, mode) {
  state.standalone = { workId: work.id, mode }
  $('#standalone').hidden = false
  document.body.classList.add('modal-open')
  $('#standalone-title').textContent = mode === 'discussion' ? `${work.title} · 讨论` : work.title
  $('#standalone-version').textContent = mode === 'discussion' ? `${formatCount(work.stats.comments)} 条` : work.version
  const stage = $('#standalone-stage')
  if (mode === 'detail') {
    stage.innerHTML = detailHtml(work)
  } else if (mode === 'discussion') {
    stage.innerHTML = discussionHtml(work)
  } else {
    stage.innerHTML = `<div class="stage-screen">${work.kind === 'site' ? siteFrame(work) : work.kind === 'doc' ? docViewer(work) : work.kind === 'office' ? officeViewer(work) : promptViewer(work)}</div>`
    if (work.kind === 'office') bindOfficeViewer(work)
  }
}

function closeStandalone() {
  $('#standalone').hidden = true
  state.standalone = null
  if (!$('#modal-layer').hidden) document.body.classList.add('modal-open')
  else document.body.classList.remove('modal-open')
}

function detailHtml(work) {
  const stats = currentStats(work)
  return `<div class="detail-page">
    <div class="detail-hero">
      <div class="detail-cover"><img src="${work.cover}" alt=""><span class="detail-kind">${icon(work.kindIcon)}${escapeHtml(work.kindLabel)}</span></div>
      <div class="detail-copy">
        <div class="detail-kicker">${escapeHtml(work.package)} · ${work.version}</div>
        <h1>${escapeHtml(work.title)}</h1>
        <p>${escapeHtml(work.summary)}</p>
        <div class="detail-author"><span class="avatar avatar-24">${work.owner.initial}</span><span>${escapeHtml(work.owner.name)}</span><span class="detail-handle">${escapeHtml(work.owner.handle)}</span><span class="detail-time">${work.updated}</span></div>
        <div class="detail-actions"><button class="btn btn-primary" type="button" id="detail-back-preview">${icon('i-play')}返回预览</button><button class="btn btn-outline" type="button">${icon('i-download')}下载</button><button class="btn btn-outline" type="button">${icon('i-heart')}${formatCount(stats.likes)}</button><button class="btn btn-outline" type="button">${icon('i-bookmark')}${formatCount(stats.bookmarks)}</button></div>
      </div>
    </div>
    <div class="detail-grid">
      <section class="detail-card"><div class="detail-card-label">版本</div>${work.versions.map((version, index) => `<div class="detail-version-row"><span>${version.version}</span><span>${version.date}</span>${index === 0 ? '<b>当前</b>' : ''}</div>`).join('')}</section>
      <section class="detail-card"><div class="detail-card-label">文件</div>${work.files.map(file => `<div class="detail-version-row">${icon(fileIcon(file.type))}<span>${escapeHtml(file.path)}</span><span>${file.size}</span></div>`).join('')}</section>
      <section class="detail-card"><div class="detail-card-label">标签</div><div class="detail-tags">${work.tags.map(tag => `<span class="tag">${icon('i-tag')}${escapeHtml(tag)}</span>`).join('')}</div></section>
      <section class="detail-card"><div class="detail-card-label">说明</div><p class="detail-note">${escapeHtml(work.summary)}</p><div class="detail-note-meta">${icon('i-scale')}${escapeHtml(work.license)} · ${work.allowFork ? '允许 Fork' : '不可 Fork'}</div></section>
    </div>
  </div>`
}

/* ---------------- wiring ---------------- */

function bindEvents() {
  $$('[data-close]').forEach(button => button.addEventListener('click', closePreview))
  document.addEventListener('keydown', event => {
    if (event.key !== 'Escape') return
    if (!$('#standalone').hidden) { closeStandalone(); return }
    if (!$('#modal-layer').hidden) closePreview()
  })
  $('#reload-preview').addEventListener('click', () => {
    const work = workById(state.activeWorkId)
    if (!work) return
    const button = $('#reload-preview')
    button.classList.add('is-spinning')
    setTimeout(() => button.classList.remove('is-spinning'), 650)
    renderStage(work)
    updateStageAddress(work)
  })
  $('#fullscreen-preview').addEventListener('click', () => {
    const modal = $('#preview-modal')
    if (document.fullscreenElement) { document.exitFullscreen?.(); return }
    if (modal.requestFullscreen) modal.requestFullscreen().catch(() => modal.classList.toggle('is-fullscreen'))
    else modal.classList.toggle('is-fullscreen')
  })
  $('#external-preview').addEventListener('click', () => {
    const work = workById(state.activeWorkId)
    if (work) window.open(standaloneUrl(work), '_blank', 'noopener,noreferrer')
  })
  $('#primary-action').addEventListener('click', () => { const work = workById(state.activeWorkId); if (work) runPrimary(work) })
  $('#mobile-primary').addEventListener('click', () => { const work = workById(state.activeWorkId); if (work) runPrimary(work) })
  $('#detail-action').addEventListener('click', () => { const work = workById(state.activeWorkId); if (work) openStandalone(work, 'detail') })
  $('#like-action').addEventListener('click', () => { const work = workById(state.activeWorkId); if (!work) return; state.liked[work.id] = !state.liked[work.id]; renderStats(work); renderActions(work) })
  $('#bookmark-action').addEventListener('click', () => { const work = workById(state.activeWorkId); if (!work) return; state.bookmarked[work.id] = !state.bookmarked[work.id]; renderStats(work); renderActions(work) })
  $('#discuss-action').addEventListener('click', () => { const work = workById(state.activeWorkId); if (work) openDiscussion(work) })
  $('#mobile-discuss').addEventListener('click', () => { const work = workById(state.activeWorkId); if (work) openDiscussion(work) })
  $('#share-action').addEventListener('click', async () => {
    const work = workById(state.activeWorkId)
    if (!work) return
    const ok = await copyText(`${location.origin}${location.pathname}#${work.id}`)
    const button = $('#share-action')
    button.innerHTML = icon(ok ? 'i-check' : 'i-share')
    setTimeout(() => { button.innerHTML = icon('i-share') }, 1400)
  })
  $('#mobile-like').addEventListener('click', () => { const work = workById(state.activeWorkId); if (!work) return; state.liked[work.id] = !state.liked[work.id]; renderStats(work); renderActions(work) })
  $('#mobile-bookmark').addEventListener('click', () => { const work = workById(state.activeWorkId); if (!work) return; state.bookmarked[work.id] = !state.bookmarked[work.id]; renderStats(work); renderActions(work) })
  $('#follow-btn').addEventListener('click', () => {
    state.following = !state.following
    const work = workById(state.activeWorkId)
    if (work) renderIdentity(work)
  })
  $('#version-select').addEventListener('click', event => {
    event.stopPropagation()
    const menu = $('#version-menu')
    menu.hidden = !menu.hidden
    $('#version-select').setAttribute('aria-expanded', String(!menu.hidden))
    if (!menu.hidden) renderVersionMenu()
  })
  $('#version-menu').addEventListener('click', event => {
    const option = event.target.closest('[data-version]')
    if (!option) return
    const work = workById(state.activeWorkId)
    if (!work) return
    const version = work.versions.find(item => item.version === option.dataset.version)
    if (version) {
      work.version = version.version
      work.versionDate = `发布于 ${version.date}`
      renderIdentity(work)
      $('#version-menu').hidden = true
      $('#version-select').setAttribute('aria-expanded', 'false')
      const button = $('#reload-preview')
      button.classList.add('is-spinning')
      setTimeout(() => button.classList.remove('is-spinning'), 650)
    }
  })
  document.addEventListener('click', event => {
    if (!event.target.closest('#version-menu') && !event.target.closest('#version-select')) {
      $('#version-menu').hidden = true
      $('#version-select').setAttribute('aria-expanded', 'false')
    }
  })
  $('#standalone').addEventListener('click', event => {
    if (event.target.closest('[data-standalone-close]')) { closeStandalone(); return }
    if (event.target.closest('#detail-back-preview')) {
      const work = workById(state.standalone?.workId)
      if (work) openStandalone(work, 'preview')
    }
  })
  window.addEventListener('hashchange', () => {
    const id = location.hash.replace(/^#/, '')
    if (id && workById(id) && state.activeWorkId !== id) openPreview(id)
    else if (!id && !$('#modal-layer').hidden) closePreview()
  })
  $('.theme-toggle').addEventListener('click', () => {
    setTheme(currentTheme() === 'dark' ? 'light' : 'dark')
  })
}

function renderVersionMenu() {
  const work = workById(state.activeWorkId)
  if (!work) return
  $('#version-menu').innerHTML = work.versions.map(version => `<button class="version-option${version.version === work.version ? ' is-active' : ''}" type="button" role="option" aria-selected="${version.version === work.version}" data-version="${version.version}"><span>${version.version}</span><span>${version.date}</span></button>`).join('')
}

/* ---------------- boot ---------------- */

bootStatic()
bootTheme()
renderFeed()
bindEvents()
const bootParams = new URLSearchParams(location.search)
const discussionId = bootParams.get('discussion')
const standaloneId = bootParams.get('standalone')
if (discussionId && workById(discussionId)) openDiscussion(workById(discussionId))
else if (standaloneId && workById(standaloneId)) openStandalone(workById(standaloneId), 'preview')
else if (location.hash && workById(location.hash.slice(1))) openPreview(location.hash.slice(1))
else if (bootParams.has('open')) {
  const id = bootParams.get('open')
  if (workById(id)) openPreview(id)
}
