/* 雅集 · 作品/版本解耦发版流程交互原型
 * 仅用于设计评审：所有数据为本地样例，不发起网络请求。
 */

'use strict';

const $ = (selector, root = document) => root.querySelector(selector);
const $$ = (selector, root = document) => Array.from(root.querySelectorAll(selector));

const coverPath = key => `../assets/${key === 'title' ? 'notes' : key}.svg`;

const workData = {
  weekly: {
    title: '周报速写',
    summary: '把散落的日报整理成结构化周报，附带可运行的本地脚本。适合每天写日报、每周需要汇总的人。',
    cardSummary: '把散落的日报整理成结构化周报，附带可运行的本地脚本。',
    tags: ['效率工具', '周报'],
    cover: 'notes',
    visibility: '公开',
    kind: 'Skill',
    package: '@linjian/weekly-notes',
    versions: 4,
    draft: 1,
    default: 'v1.2.0',
    latest: 'v1.3.0-rc.1',
    updated: '2026-12-05',
    created: '2026-11-20',
    aboutType: 'Skill · 自动识别（置信度高）',
    aboutDefault: 'v1.2.0',
    aboutLatest: 'v1.3.0-rc.1（预发布）',
    suggested: 'v1.2.2',
  },
  tide: {
    title: '潮汐时钟',
    summary: '把潮汐数据做成可分享的静态页面，先创建作品，再上传第一个版本。',
    cardSummary: '把潮汐数据做成可分享的静态页面，先创建作品，再上传第一个版本。',
    tags: ['可视化', '时间'],
    cover: 'tide',
    visibility: '私有',
    kind: '待识别',
    package: '@linjian/tide-clock',
    versions: 0,
    draft: 0,
    default: '',
    latest: '',
    updated: '今天',
    created: '今天',
    aboutType: '待识别 · 上传首个版本后自动识别',
    aboutDefault: '尚无版本',
    aboutLatest: '尚无版本',
    suggested: 'v1.0.0',
  },
};

const state = {
  screen: 'studio',
  workKey: 'weekly',
  mcpOpen: false,
  wizardStep: 1,
  wizardSource: 'upload',
  versionMode: 'draft',
  semver: 'v1.2.2',
  notes: '支持自定义周报模板，修复合并顺序；补充空状态说明。',
  legalConfirmed: false,
  published: false,
  createCover: 'notes',
  toastTimer: null,
};

/* ---------- 基础工具 ---------- */
function escapeHTML(value) {
  return String(value)
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;');
}

function formatBytes(bytes) {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 KB';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}

function showToast(message) {
  const toast = $('#toast');
  if (!toast) return;
  toast.textContent = message;
  toast.classList.add('show');
  clearTimeout(state.toastTimer);
  state.toastTimer = setTimeout(() => toast.classList.remove('show'), 3000);
}

function copyText(text) {
  const fallback = () => {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    try {
      document.execCommand('copy');
      showToast('已复制');
    } catch {
      showToast('复制失败，请手动选择文本');
    } finally {
      area.remove();
    }
  };
  if (navigator.clipboard && window.isSecureContext) {
    navigator.clipboard.writeText(text).then(() => showToast('已复制'), fallback);
    return;
  }
  fallback();
}

function copySnippet(button) {
  const pre = button.closest('.tool-card')?.querySelector('pre');
  if (pre) copyText(pre.textContent);
}

/* ---------- 页面切换 ---------- */
function go(screen) {
  state.screen = screen;
  $$('.screen').forEach(section => {
    section.hidden = section.id !== `screen-${screen}`;
  });
  window.scrollTo({ top: 0, behavior: 'auto' });
  if (screen === 'new') refreshWizardSuggestion();
  if (location.hash !== `#${screen}`) history.replaceState(null, '', `#${screen}`);
  updateMcp();
}

/* ---------- 工作台：创建作品 ---------- */
function openCreateDialog() {
  const dialog = $('#createWorkDialog');
  if (!dialog) return;
  const form = $('#createWorkForm');
  form.reset();
  $('#newTitleError').hidden = true;
  $('#newTitle').value = '';
  $('#newSummary').value = '';
  $('#newTags').value = '';
  state.createCover = 'notes';
  $$('.cover-pick').forEach(btn => btn.classList.toggle('active', btn.dataset.cover === 'notes'));
  dialog.showModal();
  requestAnimationFrame(() => $('#newTitle').focus());
}

function closeCreateDialog() {
  $('#createWorkDialog')?.close();
}

function pickCover(button, key) {
  state.createCover = key;
  $$('.cover-pick').forEach(btn => btn.classList.toggle('active', btn === button));
}

function createWork(event) {
  event.preventDefault();
  const title = $('#newTitle').value.trim();
  if (!title) {
    $('#newTitleError').hidden = false;
    $('#newTitle').focus();
    return;
  }
  const summary = $('#newSummary').value.trim() || '还没有填写作品简介。';
  const tags = $('#newTags').value
    .split(/[,，、]/)
    .map(tag => tag.trim())
    .filter(Boolean)
    .slice(0, 5);
  const key = `new-${Date.now()}`;
  const packageSlug = title
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-|-$/g, '') || 'new-work';

  workData[key] = {
    title,
    summary,
    cardSummary: summary,
    tags,
    cover: state.createCover,
    visibility: '私有',
    kind: '待识别',
    package: `@linjian/${packageSlug}`,
    versions: 0,
    draft: 0,
    default: '',
    latest: '',
    updated: '今天',
    created: '今天',
    aboutType: '待识别 · 上传首个版本后自动识别',
    aboutDefault: '尚无版本',
    aboutLatest: '尚无版本',
    suggested: 'v1.0.0',
  };

  addWorkCard(key, workData[key]);
  closeCreateDialog();
  openWork(key);
  showToast('作品已创建。下一步：创建第一个版本。');
}

function addWorkCard(key, work) {
  const card = document.createElement('button');
  card.className = 'work-card';
  card.type = 'button';
  card.setAttribute('aria-label', `打开作品 ${work.title}`);
  card.addEventListener('click', () => openWork(key));
  card.innerHTML = `
    <span class="cover"><img src="${coverPath(work.cover)}" alt=""><span class="badge">私有</span></span>
    <span class="card-body">
      <h3>${escapeHTML(work.title)}</h3>
      <p class="meta">类型待识别 · 尚无版本</p>
      <p class="summary">${escapeHTML(work.cardSummary)}</p>
      <span class="tag-list">${work.tags.map(tag => `<span class="tag">${escapeHTML(tag)}</span>`).join('')}</span>
      <span style="display:flex;justify-content:space-between;color:var(--muted-2);font-size:11.5px;margin-top:4px"><span>下一步：创建版本</span><span>维护 ↗</span></span>
    </span>`;
  const grid = $('.work-grid');
  grid.prepend(card);
}

/* ---------- 作品页 ---------- */
function setText(id, value) {
  const node = document.getElementById(id);
  if (node) node.textContent = value;
}

function openWork(key) {
  const work = workData[key];
  if (!work) return;
  state.workKey = key;
  const empty = work.versions === 0;

  $('#workCover').src = coverPath(work.cover);
  setText('workCrumb', work.title);
  setText('workTitle', work.title);
  setText('workSummary', work.summary);
  setText('workPackage', work.package);
  setText('aboutPackage', work.package);
  setText('aboutSummary', work.summary);
  setText('aboutType', work.aboutType);
  setText('aboutDefault', work.aboutDefault);
  setText('aboutLatest', work.aboutLatest);
  setText('railPackage', work.package);
  setText('versionCount', String(work.versions));
  setText('workUpdatedMeta', `更新于 ${work.updated}`);
  setText('workCreatedMeta', `创建于 ${work.created}`);
  setText('workVisibilityMeta', work.visibility === '公开' ? '所有人可见' : '仅自己与获授权 Agent 可见');
  setText('wizardWorkTitle', work.title);
  setText('wizardWorkCrumb', work.title);
  setText('versionWorkCrumb', work.title);
  setText('wizardWorkTitle', work.title);

  const visibilityBadge = $('#workVisibilityBadge');
  visibilityBadge.textContent = work.visibility;
  visibilityBadge.className = work.visibility === '公开' ? 'badge solid' : 'badge';

  const kindBadge = $('#workKindBadge');
  kindBadge.textContent = work.kind;

  const defaultMeta = [];
  if (work.default) defaultMeta.push(`默认版本 ${work.default}`);
  if (work.latest) defaultMeta.push(`最新版本 ${work.latest}`);
  setText('workDefaultMeta', defaultMeta.length ? defaultMeta.join(' · ') : '尚无版本');

  $('#workTags').innerHTML = work.tags.map(tag => `<span class="tag">${escapeHTML(tag)}</span>`).join('');

  const list = $('#versionList');
  const emptyState = $('#versionEmpty');
  const filters = $('.filters');
  if (empty) {
    list.hidden = true;
    emptyState.hidden = false;
    filters.hidden = true;
  } else {
    list.hidden = false;
    emptyState.hidden = true;
    filters.hidden = false;
  }

  renderWorkCallout(work, empty);
  go('work');
}

function renderWorkCallout(work, empty) {
  const callout = $('#workCallout');
  if (!callout) return;
  callout.hidden = false;
  if (empty) {
    callout.className = 'callout';
    callout.innerHTML = `
      <div class="callout-icon"><svg width="17" height="17"><use href="#i-plus"/></svg></div>
      <div class="callout-body"><strong>先创建第一个版本</strong><span>作品资料已经保存。上传文件或从 Git 导入后，服务端会识别类型与协议。</span></div>
      <button class="btn primary sm" type="button" onclick="openNewVersion()">创建版本</button>`;
    return;
  }
  if (work.draft > 0) {
    callout.className = 'callout';
    callout.innerHTML = `
      <div class="callout-icon"><svg width="17" height="17"><use href="#i-plus"/></svg></div>
      <div class="callout-body"><strong>有 ${work.draft} 个草稿版本等待发布</strong><span>草稿不会出现在公开页面；确认协议并发布后才会生效。</span></div>
      <button class="btn primary sm" type="button" onclick="openVersion('draft')">继续发布</button>`;
    return;
  }
  if (work.visibility === '私有') {
    callout.className = 'callout blue';
    callout.innerHTML = `
      <div class="callout-icon"><svg width="17" height="17"><use href="#i-info"/></svg></div>
      <div class="callout-body"><strong>作品还没有公开</strong><span>发布正式版后，可以在作品设置中把作品设为公开。</span></div>
      <button class="btn primary sm" type="button" onclick="showToast('公开设置不在本次原型范围')">去公开</button>`;
    return;
  }
  callout.hidden = true;
}

/* ---------- 作品信息编辑 ---------- */
function openEditDialog() {
  const work = workData[state.workKey];
  if (!work) return;
  $('#editTitle').value = work.title;
  $('#editSummary').value = work.summary;
  $('#editTags').value = work.tags.join('、');
  $('#editWorkDialog').showModal();
}

function closeEditDialog() {
  $('#editWorkDialog')?.close();
}

function saveWorkInfo(event) {
  event.preventDefault();
  const work = workData[state.workKey];
  if (!work) return;
  const title = $('#editTitle').value.trim();
  if (!title) {
    showToast('作品标题不能为空');
    return;
  }
  work.title = title;
  work.summary = $('#editSummary').value.trim() || '还没有填写作品简介。';
  work.cardSummary = work.summary;
  work.tags = $('#editTags').value.split(/[,，、]/).map(tag => tag.trim()).filter(Boolean).slice(0, 5);
  closeEditDialog();

  setText('workCrumb', work.title);
  setText('workTitle', work.title);
  setText('workSummary', work.summary);
  setText('aboutSummary', work.summary);
  $('#workTags').innerHTML = work.tags.map(tag => `<span class="tag">${escapeHTML(tag)}</span>`).join('');
  showToast('作品信息已保存；没有产生新版本。');
  updateMcp();
}

/* ---------- 版本列表筛选 ---------- */
function filterVersions(button, status) {
  $$('.filters .chip').forEach(chip => chip.classList.toggle('active', chip === button));
  $$('#versionList .version-row').forEach(row => {
    row.hidden = status !== 'all' && row.dataset.status !== status;
  });
}

function refreshFilterCounts() {
  const rows = $$('#versionList .version-row');
  const counts = {
    all: rows.length,
    published: rows.filter(row => row.dataset.status === 'published').length,
    ready: rows.filter(row => row.dataset.status === 'ready').length,
    withdrawn: rows.filter(row => row.dataset.status === 'withdrawn').length,
  };
  const labels = { all: '全部', published: '已发布', ready: '草稿', withdrawn: '已撤回' };
  $$('.filters .chip').forEach(chip => {
    const filter = chip.dataset.filter;
    chip.textContent = `${labels[filter]} ${counts[filter] || 0}`;
  });
}

/* ---------- 创建版本向导 ---------- */
function openNewVersion() {
  const work = workData[state.workKey];
  if (!work) return;
  state.wizardStep = 1;
  state.wizardSource = 'upload';
  setText('wizardWorkTitle', work.title);
  setText('wizardWorkCrumb', work.title);
  setSource('upload');
  setStep(1);
  setText('semverSuggest', work.suggested);
  $('#semverInput').value = work.suggested;
  $('#notesInput').value = '支持自定义周报模板，修复合并顺序；补充空状态说明。';
  $('#entryInput').value = '';
  $('#prereleaseInput').checked = false;
  delete $('#semverInput').dataset.touched;
  $('#gitUrl').value = '';
  $('#gitRef').value = '';
  $('#gitSubdir').value = '';
  $('#uploadProgress').hidden = true;
  $('#saveDraftBtn').disabled = false;
  $('#publishNowBtn').disabled = false;
  updateFileSummary();
  go('new');
}

function setSource(source) {
  state.wizardSource = source;
  $$('.seg [data-source]').forEach(button => button.classList.toggle('active', button.dataset.source === source));
  $('#sourceUpload').hidden = source !== 'upload';
  $('#sourceGit').hidden = source !== 'git';
  updateMcp();
}

function setStep(step) {
  if (step > 1 && state.wizardSource === 'git') {
    const url = $('#gitUrl').value.trim();
    if (!url) {
      showToast('请填写 Git 地址，或切回「上传文件」。');
      setSource('git');
      return;
    }
  }
  if (step > 1 && state.wizardSource === 'upload' && $$('#fileList .file-item').length === 0) {
    showToast('请先选择至少一个文件，或切到「从 Git 导入」。');
    return;
  }
  state.wizardStep = step;
  $$('[data-panel]').forEach(panel => { panel.hidden = Number(panel.dataset.panel) !== step; });
  $$('.stepper .step').forEach(item => {
    const value = Number(item.dataset.step);
    item.classList.toggle('active', value === step);
    item.classList.toggle('done', value < step);
  });
  if (step === 3) updateReview();
  window.scrollTo({ top: 0, behavior: 'smooth' });
  updateMcp();
}

function refreshWizardSuggestion() {
  const work = workData[state.workKey];
  if (!work) return;
  setText('semverSuggest', work.suggested);
  const input = $('#semverInput');
  if (input && !input.dataset.touched) input.value = work.suggested;
}

function useSuggest() {
  const suggest = $('#semverSuggest').textContent;
  $('#semverInput').value = suggest;
  $('#semverInput').dataset.touched = '1';
  showToast(`已采用建议版本 ${suggest}`);
}

function addFiles(fileList) {
  if (!fileList) return;
  const list = $('#fileList');
  Array.from(fileList).forEach(file => {
    const ext = (file.name.split('.').pop() || 'FILE').slice(0, 4).toUpperCase();
    const item = document.createElement('div');
    item.className = 'file-item';
    item.dataset.bytes = String(file.size);
    item.innerHTML = `
      <span class="file-icon">${escapeHTML(ext)}</span>
      <span class="file-meta"><strong>${escapeHTML(file.name)}</strong><span>${formatBytes(file.size)}</span></span>
      <button class="icon-btn" type="button" aria-label="移除 ${escapeHTML(file.name)}"><svg><use href="#i-x"/></svg></button>`;
    item.querySelector('button').addEventListener('click', () => {
      item.remove();
      updateFileSummary();
      updateMcp();
    });
    list.appendChild(item);
  });
  updateFileSummary();
  updateMcp();
}

function removeFile(button) {
  button.closest('.file-item')?.remove();
  updateFileSummary();
  updateMcp();
}

function updateFileSummary() {
  const items = $$('#fileList .file-item');
  const total = items.reduce((sum, item) => sum + (Number(item.dataset.bytes) || 0), 0);
  const summary = $('#fileSummary');
  if (summary) summary.textContent = items.length ? `${items.length} 个文件 · ${formatBytes(total)}` : '还没有选择文件';
}

function updateReview() {
  const work = workData[state.workKey];
  const semver = $('#semverInput').value.trim() || work.suggested;
  const notes = $('#notesInput').value.trim() || '无说明';
  const prerelease = $('#prereleaseInput').checked;
  const source = state.wizardSource === 'git'
    ? `Git 导入 · ${$('#gitUrl').value.trim() || '未填写地址'}`
    : $('#fileSummary').textContent;
  setText('reviewWork', `${work.title} · ${work.package}`);
  setText('reviewSource', source);
  setText('reviewSemver', `${semver} · ${prerelease ? '预发布' : '正式版'}`);
  setText('reviewNotes', notes);
}

function submitVersion(mode) {
  const work = workData[state.workKey];
  const semver = $('#semverInput').value.trim() || work.suggested;
  if (!/^v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/.test(semver)) {
    showToast('版本号格式应如 v1.2.2。');
    setStep(2);
    return;
  }
  state.semver = semver.startsWith('v') ? semver : `v${semver}`;
  state.notes = $('#notesInput').value.trim() || '无说明';
  state.legalConfirmed = false;
  state.published = false;

  const progress = $('#uploadProgress');
  const bar = $('#progressBar');
  const pct = $('#progressPct');
  const text = $('#progressText');
  progress.hidden = false;
  $('#saveDraftBtn').disabled = true;
  $('#publishNowBtn').disabled = true;
  bar.style.width = '0%';
  pct.textContent = '0%';
  text.textContent = '正在上传并校验…';

  let value = 0;
  const timer = setInterval(() => {
    value = Math.min(100, value + 8 + Math.round(Math.random() * 9));
    bar.style.width = `${value}%`;
    pct.textContent = `${value}%`;
    if (value >= 55) text.textContent = '正在识别类型与协议…';
    if (value >= 100) {
      clearInterval(timer);
      progress.hidden = true;
      $('#saveDraftBtn').disabled = false;
      $('#publishNowBtn').disabled = false;
      openVersion('draft', state.semver, state.notes);
      showToast(mode === 'publish'
        ? '版本已创建；检测到协议冲突，确认后即可发布。'
        : '已保存为草稿，可以稍后继续发布。');
    }
  }, 90);
}

/* ---------- 版本详情 ---------- */
function openVersion(mode, semver, notes) {
  const work = workData[state.workKey];
  if (!work) return;
  state.versionMode = mode;
  state.semver = semver || 'v1.2.2';
  state.notes = notes || '支持自定义周报模板，修复合并顺序；补充空状态说明。';
  state.legalConfirmed = mode === 'published';
  state.published = mode === 'published';
  state.versionMode = mode;

  const isDraft = mode === 'draft';
  setText('versionCrumb', state.semver);
  setText('versionSemver', state.semver);
  setText('versionHeadSummary', state.notes);
  setText('successSemver', state.semver);
  setText('readSemver', state.semver);
  setText('readNotes', state.notes);
  setText('sideWork', work.title);
  setText('sideRef', `@linjian/${work.package.split('/').pop()}@${state.semver.replace(/^v/, '')}`);
  setText('versionWorkCrumb', work.title);

  const status = $('#versionStatusBadge');
  status.className = isDraft ? 'badge draft' : 'badge ok';
  status.textContent = isDraft ? '草稿' : '已发布';

  const block = $('#versionBlockBadge');
  if (isDraft) {
    block.hidden = false;
    block.className = 'badge warn';
    block.textContent = '需确认协议';
  } else if (state.semver.includes('-')) {
    block.hidden = false;
    block.className = 'badge pre';
    block.textContent = '预发布';
  } else if (work.default === state.semver) {
    block.hidden = false;
    block.className = 'badge ok';
    block.textContent = '默认安装';
  } else {
    block.hidden = true;
  }

  $('#draftBanner').hidden = !isDraft;
  $('#successBanner').hidden = true;
  $('#publishPanel').hidden = !isDraft;
  $('#legalPanel').hidden = !isDraft;
  $('#versionRead').hidden = false;
  $('#versionEditForm').hidden = true;
  setText('editVersionBtn', '编辑');
  $('#editVersionBtn').disabled = !isDraft;

  resetPublishChecklist();
  $('#editSemver').value = state.semver;
  $('#editNotes').value = state.notes;
  $('#editEntry').value = 'SKILL.md';
  $('#editPrerelease').checked = state.semver.includes('-');
  $('#publishBtn').textContent = `发布 ${state.semver}`;

  setText('sideStatus', isDraft ? '草稿' : '已发布');
  setText('sideCreated', '2026-12-06');
  setText('sideDefault', work.default === state.semver ? '是' : '否');

  const sideActions = $('#sideActions .side-actions');
  if (sideActions) {
    sideActions.innerHTML = isDraft
      ? `<button class="btn sm" type="button" onclick="go('work')">返回作品页</button><button class="btn sm" type="button" disabled title="发布后可用">查看公开页</button>`
      : `<button class="btn sm" type="button" onclick="go('work')">返回作品页</button><button class="btn sm" type="button" onclick="showToast('公开发布页不在本次原型范围')">查看公开页</button>`;
  }

  const actions = $('#versionActions');
  if (isDraft) {
    actions.innerHTML = `
      <button class="btn" type="button" onclick="go('work')"><svg><use href="#i-arrow-left"/></svg>返回作品</button>
      <button class="btn ghost" type="button" onclick="showToast('删除草稿需要二次确认；原型中不实际删除')"><svg><use href="#i-trash"/></svg>删除草稿</button>`;
  } else {
    actions.innerHTML = `
      <button class="btn" type="button" onclick="go('work')"><svg><use href="#i-arrow-left"/></svg>返回作品</button>
      <button class="btn ghost" type="button" onclick="showToast('撤回确认不在本次原型范围')">撤回版本</button>
      <button class="btn" type="button" onclick="showToast('修正版流程不在本次原型范围')"><svg><use href="#i-edit"/></svg>创建修正版</button>`;
  }
  go('version');
}

function resetPublishChecklist() {
  const legalItem = $('#legalCheckItem');
  legalItem.querySelector('.check-icon').className = 'check-icon warn';
  legalItem.querySelector('.check-icon').innerHTML = '<svg><use href="#i-alert"/></svg>';
  legalItem.querySelector('.check-body strong').textContent = '协议与版权需要确认';
  legalItem.querySelector('.check-body span').textContent = '包内 LICENSE 声明 MIT，NOTICE 声明 Apache-2.0；以你的选择为准。';

  const badge = $('#publishStateBadge');
  badge.className = 'badge warn';
  badge.textContent = '未就绪';
  const button = $('#publishBtn');
  if (button) button.disabled = true;
  setText('publishHint', '确认下方协议后即可发布。');
  const confirm = $('#confirmLegalBtn');
  if (confirm) {
    confirm.disabled = false;
    confirm.textContent = '确认所选协议';
  }
  const reason = $('#licenseReason');
  if (reason) reason.value = '包内 LICENSE 为 MIT，NOTICE 与结构化声明冲突；按 MIT 展示并保留原始文件。';
  const legalBadge = $('#legalPanel .panel-head .badge');
  if (legalBadge) {
    legalBadge.className = 'badge warn';
    legalBadge.textContent = '待确认';
  }
  const radios = $$('input[name="license"]');
  if (radios.length) radios[0].checked = true;
}

function confirmLegal() {
  if (state.legalConfirmed) return;
  const reason = ($('#licenseReason')?.value || '').trim();
  if (reason.length < 2) {
    showToast('请填写至少 2 个字的确认理由。');
    $('#licenseReason')?.focus();
    return;
  }
  state.legalConfirmed = true;
  const selected = $('input[name="license"]:checked')?.value || 'MIT';
  const label = selected === 'none' ? '未声明（保留所有权利）' : selected;

  const legalItem = $('#legalCheckItem');
  legalItem.querySelector('.check-icon').className = 'check-icon ok';
  legalItem.querySelector('.check-icon').innerHTML = '<svg><use href="#i-check"/></svg>';
  legalItem.querySelector('.check-body strong').textContent = '协议与版权已确认';
  legalItem.querySelector('.check-body span').textContent = `本版本使用：${label}；已写入版本快照，发布后不可修改。`;

  const badge = $('#publishStateBadge');
  badge.className = 'badge ok';
  badge.textContent = '已就绪';
  $('#publishBtn').disabled = false;
  setText('publishHint', '检查通过。发布后版本内容不可覆盖。');
  $('#confirmLegalBtn').disabled = true;
  $('#confirmLegalBtn').textContent = '已确认';
  const legalBadge = $('#legalPanel .panel-head .badge');
  if (legalBadge) {
    legalBadge.className = 'badge ok';
    legalBadge.textContent = '已确认';
  }
  showToast('协议已确认，可以发布。');
  updateMcp();
}

function publishVersion() {
  if (!state.legalConfirmed || state.published) return;
  state.published = true;
  $('#draftBanner').hidden = true;
  $('#publishPanel').hidden = true;
  $('#legalPanel').hidden = true;
  $('#successBanner').hidden = false;
  $('#successBanner').querySelector('strong').textContent = `已发布 ${state.semver}`;
  $('#successBanner').querySelector('span').textContent = '默认版本已更新；公开页面现在可以看到这个版本。';

  const status = $('#versionStatusBadge');
  status.className = 'badge ok';
  status.textContent = '已发布';
  const block = $('#versionBlockBadge');
  block.hidden = false;
  block.className = 'badge ok';
  block.textContent = '默认安装';

  setText('sideStatus', '已发布');
  setText('sideDefault', '是');
  setText('editVersionBtn', '已发布');
  $('#editVersionBtn').disabled = true;

  const work = workData[state.workKey];
  work.default = state.semver;
  if (state.semver.localeCompare(work.latest || '', undefined, { numeric: true }) > 0) work.latest = state.semver;
  if (work.draft > 0) work.draft -= 1;
  if (work.versions === 0) {
    work.versions = 1;
    work.draft = 0;
    appendFirstVersionRow(work, state.semver, state.notes);
  } else {
    markDraftRowPublished(state.semver);
  }
  refreshFilterCounts();
  renderWorkCallout(work, work.versions === 0);
  setText('workDefaultMeta', `默认版本 ${work.default}${work.latest ? ` · 最新版本 ${work.latest}` : ''}`);
  setText('aboutDefault', work.default);
  setText('sideDefault', '是（新默认版本）');

  $('#versionActions').innerHTML = `
    <button class="btn" type="button" onclick="go('work')"><svg><use href="#i-arrow-left"/></svg>返回作品</button>
    <button class="btn ghost" type="button" onclick="showToast('撤回确认不在本次原型范围')">撤回版本</button>
    <button class="btn" type="button" onclick="showToast('修正版流程不在本次原型范围')"><svg><use href="#i-edit"/></svg>创建修正版</button>`;
  showToast(`已发布 ${state.semver}；默认版本已更新。`);
  updateMcp();
}

function markDraftRowPublished(semver) {
  const row = $('#versionList .version-row[data-status="ready"]');
  if (!row) return;
  row.dataset.status = 'published';
  const title = row.querySelector('.version-title');
  const badges = title.querySelectorAll('.badge');
  badges.forEach(badge => {
    if (badge.textContent === '草稿') {
      badge.className = 'badge ok';
      badge.textContent = '已发布';
    }
    if (badge.textContent === '需确认协议') badge.remove();
  });
  const defaultBadge = document.createElement('span');
  defaultBadge.className = 'badge ok';
  defaultBadge.textContent = '默认安装';
  title.appendChild(defaultBadge);
  const actions = row.querySelector('.version-actions');
  if (actions) {
    actions.innerHTML = `<button class="btn sm" type="button" onclick="showToast('已发布版本可在版本详情查看')">查看</button>`;
  }
  const meta = row.querySelector('.version-meta');
  if (meta) meta.querySelectorAll('span').forEach(span => { if (span.textContent === '未公开') span.remove(); });
  void semver;
}

function appendFirstVersionRow(work, semver, notes) {
  const list = $('#versionList');
  const row = document.createElement('div');
  row.className = 'version-row';
  row.dataset.status = 'published';
  row.innerHTML = `
    <div class="version-main">
      <div class="version-title">
        <span class="semver">${escapeHTML(semver)}</span>
        <span class="badge ok">默认安装</span>
      </div>
      <p class="version-notes">${escapeHTML(notes)}</p>
      <div class="version-meta"><span>已发布</span><span>今天</span><span>1 个文件 · 11.8 KB</span></div>
    </div>
    <div class="version-actions"><button class="btn sm" type="button" onclick="showToast('已发布版本可在版本详情查看')">查看</button></div>`;
  list.prepend(row);
  list.hidden = false;
  $('#versionEmpty').hidden = true;
  $('.filters').hidden = false;
  refreshFilterCounts();
  setText('versionCount', String(work.versions));
  setText('aboutLatest', `${semver}（正式版）`);
  renderWorkCallout(work, false);
}

function toggleVersionEdit(force) {
  if (state.published) return;
  const form = $('#versionEditForm');
  const read = $('#versionRead');
  const open = typeof force === 'boolean' ? force : form.hidden;
  form.hidden = !open;
  read.hidden = open;
  setText('editVersionBtn', open ? '收起' : '编辑');
  if (open) {
    $('#editSemver').value = state.semver;
    $('#editNotes').value = state.notes;
    $('#editPrerelease').checked = state.semver.includes('-');
    $('#editSemver').focus();
  }
}

function saveVersionEdit() {
  const semver = $('#editSemver').value.trim();
  if (!/^v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/.test(semver)) {
    showToast('版本号格式应如 v1.2.2。');
    return;
  }
  state.semver = semver.startsWith('v') ? semver : `v${semver}`;
  state.notes = $('#editNotes').value.trim() || '无说明';
  setText('versionSemver', state.semver);
  setText('versionCrumb', state.semver);
  setText('versionHeadSummary', state.notes);
  setText('readSemver', state.semver);
  setText('readNotes', state.notes);
  setText('readPrerelease', $('#editPrerelease').checked ? '是' : '否');
  setText('sideRef', `@linjian/${workData[state.workKey].package.split('/').pop()}@${state.semver.replace(/^v/, '')}`);
  $('#publishBtn').textContent = `发布 ${state.semver}`;
  toggleVersionEdit(false);
  showToast('草稿信息已保存；尚未发布。');
  updateMcp();
}

/* ---------- MCP 对照 ---------- */
function toggleMcp(force) {
  state.mcpOpen = typeof force === 'boolean' ? force : !state.mcpOpen;
  const drawer = $('#mcpDrawer');
  const backdrop = $('#drawerBackdrop');
  const toggle = $('#mcpToggle');
  drawer.classList.toggle('open', state.mcpOpen);
  backdrop.classList.toggle('show', state.mcpOpen);
  drawer.setAttribute('aria-hidden', state.mcpOpen ? 'false' : 'true');
  toggle.setAttribute('aria-expanded', state.mcpOpen ? 'true' : 'false');
  if (state.mcpOpen) updateMcp();
}

function toolCard(name, payload) {
  const json = escapeHTML(JSON.stringify(payload, null, 2));
  return `
    <div class="tool-card">
      <header><code>${escapeHTML(name)}</code><button class="copy-btn" type="button" onclick="copySnippet(this)">复制</button></header>
      <pre>${json}</pre>
    </div>`;
}

function updateMcp() {
  const note = $('#mcpNote');
  const content = $('#mcpContent');
  if (!note || !content) return;
  const work = workData[state.workKey];
  const workId = state.workKey === 'weekly' ? 'wk_weekly_notes' : state.workKey === 'tide' ? 'wk_tide_clock' : 'wk_new';
  if (state.screen === 'studio') {
    note.textContent = '当前步骤：工作台。创建作品时只填作品资料，不要求上传文件。';
    content.innerHTML = toolCard('yaji_create_work', {
      title: '潮汐时钟',
      summary: '把潮汐数据做成可分享的静态页面。',
      tags: ['可视化', '时间'],
      cover: 'tide',
      idempotency_key: 'create-tide-20261206',
    }) + `<p class="tiny muted" style="margin:0">返回 WorkCard；随后用 <code>yaji_create_version</code> 创建首个版本。</p>`;
    return;
  }
  if (state.screen === 'work') {
    note.textContent = '当前步骤：作品维护页。先读作品与版本，再决定发布草稿或创建新版本。';
    content.innerHTML = toolCard('yaji_get_work', {
      workId,
      includeVersions: true,
    }) + toolCard('yaji_update_work', {
      workId,
      title: work.title,
      summary: work.summary,
      tags: work.tags,
      idempotency_key: 'update-weekly-20261206',
    }) + toolCard('yaji_publish_version', {
      workId,
      versionId: 'ver_1_2_2',
      idempotency_key: 'publish-weekly-1.2.2',
    });
    return;
  }
  if (state.screen === 'new') {
    note.textContent = '当前步骤：创建版本。文本/小文件可直接内联，一次完成创建与发布；二进制大包走 uploadId。';
    const files = [
      { path: 'SKILL.md', content: '# 周报速写\n…' },
      { path: 'weekly.py', content: 'def build_week(entries): …' },
      { path: 'templates/default.md', content: '## 本周完成\n…' },
    ];
    content.innerHTML = toolCard('yaji_create_version', {
      workId,
      semver: $('#semverInput')?.value || work.suggested,
      notes: $('#notesInput')?.value || '支持自定义周报模板…',
      files,
      publish: true,
      idempotency_key: 'weekly-1.2.2-20261206',
    }) + `<p class="tiny muted" style="margin:0">files 模式上限 4 MiB；二进制用 <code>base64</code>，更大的包用 <code>yaji_create_upload</code> + <code>uploadId</code>。</p>`;
    return;
  }
  if (state.screen === 'version') {
    if (state.versionMode === 'draft' && !state.published) {
      note.textContent = '当前步骤：草稿发布检查。先确认协议，再发布；冲突不会被静默忽略。';
      content.innerHTML = toolCard('yaji_confirm_version_license', {
        workId,
        versionId: 'ver_1_2_2',
        reason: ($('#licenseReason')?.value || '按 MIT 展示并保留原始 LICENSE 文件。').trim(),
        idempotency_key: 'confirm-license-weekly-1.2.2',
      }) + toolCard('yaji_publish_version', {
        workId,
        versionId: 'ver_1_2_2',
        idempotency_key: 'publish-weekly-1.2.2',
      }) + `<p class="tiny muted" style="margin:0">如需改协议，先调用 <code>yaji_set_version_legal</code>；<code>confirm</code> 只记录作者确认与理由。发布返回 <code>defaultVersionId</code> / <code>latestVersionId</code>。</p>`;
      return;
    }
    note.textContent = '当前步骤：已发布版本。读取固定版本并按精确版本分发。';
    content.innerHTML = toolCard('yaji_get_work', {
      workId,
      version: state.semver,
    }) + toolCard('yaji_create_download_ticket', {
      workId,
      versionId: 'ver_1_2_2',
      idempotency_key: 'download-weekly-1.2.2',
    });
  }
}

/* ---------- 启动 ---------- */
function init() {
  // 截图/评审时可加 ?clean=1 隐藏原型说明。
  const params = new URLSearchParams(location.search);
  if (params.has('clean')) {
    const note = document.querySelector('.proto-note');
    if (note) note.hidden = true;
  }
  // 给示例文件补上字节数，便于汇总展示。
  const demoBytes = { 'SKILL.md': 2211, 'weekly.py': 8601, 'templates/default.md': 1229 };
  $$('#fileList .file-item').forEach(item => {
    const name = item.querySelector('.file-meta strong')?.textContent || '';
    if (demoBytes[name]) item.dataset.bytes = String(demoBytes[name]);
  });
  updateFileSummary();
  refreshFilterCounts();

  $('#semverInput')?.addEventListener('input', event => {
    event.currentTarget.dataset.touched = '1';
    const value = event.currentTarget.value.trim();
    if (value.includes('-')) $('#prereleaseInput').checked = true;
  });

  $$('input[name="license"]').forEach(input => {
    input.addEventListener('change', () => {
      if (state.legalConfirmed) {
        state.legalConfirmed = false;
        resetPublishChecklist();
        showToast('协议选择已变化，请重新确认。');
      }
    });
  });

  document.addEventListener('keydown', event => {
    if (event.key === 'Escape' && state.mcpOpen) toggleMcp(false);
  });

  const hash = location.hash.replace('#', '');
  if (hash === 'work') {
    openWork('weekly');
  } else if (hash === 'new' || hash === 'new-2' || hash === 'new-3') {
    openWork('weekly');
    openNewVersion();
    setStep(hash === 'new-2' ? 2 : hash === 'new-3' ? 3 : 1);
  } else if (hash === 'version') {
    openWork('weekly');
    openVersion('draft');
  } else if (hash === 'version-published') {
    openWork('weekly');
    openVersion('draft');
    confirmLegal();
    publishVersion();
  } else if (hash === 'mcp') {
    openWork('weekly');
    toggleMcp(true);
  } else if (hash === 'create') {
    openCreateDialog();
  } else {
    updateMcp();
  }
}

init();
