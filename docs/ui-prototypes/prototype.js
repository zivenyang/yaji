(() => {
  'use strict';

  const types = {
    all: ['全部', 'grid'], site: ['交互网页', 'globe'], skill: ['Skill', 'layers'],
    mcp: ['MCP', 'plug'], prompt: ['提示词', 'quote'], doc: ['文档', 'file'],
    image: ['视觉作品', 'image'], plugin: ['插件', 'box'],
  };
  const drawings = {
    grid: '<rect x="3.5" y="3.5" width="7" height="7" rx="1.3"/><rect x="13.5" y="3.5" width="7" height="7" rx="1.3"/><rect x="3.5" y="13.5" width="7" height="7" rx="1.3"/><rect x="13.5" y="13.5" width="7" height="7" rx="1.3"/>',
    search: '<circle cx="10.7" cy="10.7" r="6.5"/><path d="m16 16 4.2 4.2"/>',
    plus: '<path d="M12 5v14M5 12h14"/>', palette: '<circle cx="12" cy="12" r="8.3"/><path d="M12 3.7V12h8.3M12 12l-6 6"/>',
    arrow: '<path d="M4.5 12h14m-5-5 5 5-5 5"/>', upRight: '<path d="M7 17 17 7M8 7h9v9"/>',
    play: '<path d="M8 5.8 18.5 12 8 18.2Z" fill="currentColor" stroke-width="1.1"/>',
    heart: '<path d="M20.9 9c0-2.5-1.8-4.2-4.1-4.2-2.1 0-3.5 1.1-4.8 2.7-1.3-1.6-2.7-2.7-4.8-2.7C4.9 4.8 3.1 6.5 3.1 9c0 4 4.9 7 8.9 10.2C16 16 20.9 13 20.9 9Z"/>',
    bookmark: '<path d="M6.5 4.5h11v15L12 16l-5.5 3.5Z"/>',
    globe: '<circle cx="12" cy="12" r="8.7"/><path d="M3.7 12h16.6M12 3.3c2.5 2.6 3.8 5.5 3.8 8.7s-1.3 6.1-3.8 8.7c-2.5-2.6-3.8-5.5-3.8-8.7s1.3-6.1 3.8-8.7Z"/>',
    layers: '<path d="m3 8.5 9-5 9 5-9 5-9-5ZM3.5 12.5l8.5 4.8 8.5-4.8m-17 4 8.5 4.8 8.5-4.8"/>',
    plug: '<path d="M9 4v4m6-4v4M7 8h10v3.5a5 5 0 0 1-10 0V8Zm5 8.5V21"/>',
    quote: '<path d="M9.5 6.8C6.2 8.4 5 10.8 5 14a2.4 2.4 0 1 0 2.4-2.4H5.5m12.7-4.8c-3.3 1.6-4.5 4-4.5 7.2a2.4 2.4 0 1 0 2.4-2.4h-1.9"/>',
    file: '<path d="M6 3.5h8l4 4v13H6Zm7.8 0v4.4H18M9 12h6m-6 4h6"/>',
    image: '<rect x="3.5" y="4.5" width="17" height="15" rx="2"/><path d="m4 17 4.6-4.5 3.1 3 3.4-4 5.4 5.2"/><circle cx="9" cy="9" r="1"/>',
    box: '<path d="m12 3.5 8 4.3v8.4l-8 4.3-8-4.3V7.8Zm-8 4.3 8 4.5 8-4.5m-8 4.5v8.2m-4-15 8.1 4.5"/>',
    spark: '<path d="M12 3.2c0 5.2-3.4 8.8-8.8 8.8 5.4 0 8.8 3.6 8.8 8.8 0-5.2 3.4-8.8 8.8-8.8-5.4 0-8.8-3.6-8.8-8.8Z"/>',
    close: '<path d="m6 6 12 12M18 6 6 18"/>', check: '<path d="m5 12 4 4 10-10"/>',
    code: '<path d="m8 6-6 6 6 6m8-12 6 6-6 6m-2.7-14-2.6 16"/>',
    copy: '<rect x="8" y="8" width="11.5" height="12.2" rx="1.5"/><path d="M15 8V4H4.5v11H8"/>',
    shield: '<path d="M12 3.5 19 6v5c0 4.3-3.4 7.4-7 9.5-3.6-2.1-7-5.2-7-9.5V6Z"/><path d="m9 11.8 2 2 4-4"/>',
    expand: '<path d="M8 4H4v4m12-4h4v4M4 16v4h4m12-4v4h-4"/>',
    download: '<path d="M12 3.5v11m-4-4 4 4 4-4M5 15v5h14v-5"/>',
    git: '<circle cx="6.5" cy="5" r="2"/><circle cx="6.5" cy="19" r="2"/><circle cx="17" cy="6" r="2"/><path d="M6.5 7v10m0 0C6.5 10.5 17 15 17 8"/>',
    user: '<circle cx="12" cy="8.2" r="3.3"/><path d="M5.3 20v-1.4a5.4 5.4 0 0 1 5.4-5.4h2.6a5.4 5.4 0 0 1 5.4 5.4V20"/>',
  };
  const icon = (n, small = false) => `<svg class="icon${small ? ' sm' : ''}" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round">${drawings[n] ?? drawings.grid}</svg>`;
  const mark = `<svg viewBox="0 0 32 32" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M4.5 23.2 13.3 9.2l5.1 8.1 3.2-5.1 6.9 11H4.5Z"/><path d="m10 14.4 3.3 2.2 1.9-2.1M7.2 26.7h18.2"/><circle cx="22.4" cy="7.5" r="1.8" fill="currentColor" stroke="none"/></svg>`;
  const works = [
    { id: 'ridge', title: '山行手记', type: 'site', by: '林见', tone: 0, desc: '一份可交互的徒步地图，沿自己的路线走一遍。', short: '可交互的离线徒步地图。', asset: 'ridge', ratio: 1.35, likes: 128, network: '无需联网', source: 'Git · dist/', related: { 'v1.3.0': ['mapkit','v1.1.0'], 'v1.2.0': ['mapkit','v1.0.0'] }, newest: 7, versions: [['v1.3.0','新增溪谷线与缩放浏览，更新线路长度。'],['v1.2.0','初版山脊路线，保留原始记录。']] },
    { id: 'notes', title: '周报速写', type: 'skill', by: '桑榆', tone: 1, desc: '把零散记录变成有取舍、有下一步的工作周报。', short: '从零散记录到有取舍的周报。', asset: 'notes', ratio: 1.08, likes: 96, network: '本地文件', source: 'Git · skills/weekly-notes/', newest: 6, versions: [['v1.2.0','增加风险、决策与下一步的输出样例。'],['v1.1.0','保留按项目分组的早期模板。']] },
    { id: 'city', title: '城市微光', type: 'image', by: '晚江', tone: 2, desc: '用灯光与色块记录夜晚，一套可以带走的视觉档案。', short: '一套夜行海报与它的制作过程。', asset: 'city', ratio: 1.21, likes: 83, network: '无需联网', source: '本地上传 · 海报', newest: 5, versions: [['v1.0.0','发布夜行系列首张海报。']] },
    { id: 'atlas', title: '城市温度档案', type: 'doc', by: '青简', tone: 3, desc: '一份把气候曲线和城市日常放在一起的图文报告。', short: '用图文解读一座城的气候日常。', asset: 'atlas', ratio: 1.14, likes: 45, network: '无需联网', source: '本地上传 · PDF', newest: 4, versions: [['v1.1.0','新增样例表格与口径说明。'],['v1.0.0','发布三组城市气温摘要。']] },
    { id: 'connector', title: '知识库检索', type: 'mcp', by: '明镜', tone: 0, desc: '只读地查询团队知识库，先看用途与授权范围。', short: '在 harness 中查询授权的团队知识库。', asset: 'connector', ratio: 1.53, likes: 62, network: '仅内网', source: '远程端点登记', newest: 8, versions: [['v1.0.0','登记只读查询工具和授权说明。']] },
    { id: 'letters', title: '把标题写轻一点', type: 'prompt', by: '疏雨', tone: 2, desc: '把大词换成具体的句子，给同一份内容三种标题。', short: '把抽象的大词改成具体表达。', asset: 'letters', ratio: 1.24, likes: 113, network: '视模型而定', source: '本地上传 · 文本', newest: 3, versions: [['v1.0.0','保留三种语气与实际改写对照。']] },
    { id: 'mapkit', title: '交互地图工坊', type: 'skill', by: '林见', tone: 0, desc: '把路径、地标和配色整理成可离线浏览的单页地图。', short: '用本地素材制作离线交互地图。', asset: 'mapkit', ratio: 1.2, likes: 66, network: '本地文件', source: 'Git · skills/map-kit/', newest: 9, versions: [['v1.1.0','增加多路线选择和版本对照。'],['v1.0.0','早期单路线地图模板。']] },
    { id: 'tide', title: '潮汐时钟', type: 'site', by: '顾海', tone: 4, desc: '用滑块拖动时间，查看一段海岸线上潮起潮落。', short: '拖动时间，看海岸的潮起潮落。', asset: 'tide', ratio: 1.4, likes: 58, network: '无需联网', source: '本地上传 · HTML', newest: 2, versions: [['v1.0.0','发布可调时刻的潮汐示例。']] },
    { id: 'spectrum', title: '配色实验室', type: 'plugin', by: '林见', tone: 1, desc: '把参考图拆成可复用的色谱，再带进你的工作流。', short: '管理一组可以复用的配色样例。', asset: 'spectrum', ratio: 1.41, likes: 51, network: '本地文件', source: 'Git · palette-lab/', newest: 1, versions: [['v0.4.0','新增暮色样例卡与使用说明。']] },
  ];
  const coverFor = (item) => `./assets/${item.asset}.svg`;
  const byId = (id) => works.find(item => item.id === id);
  const versionOf = (item) => item.versions[0][0];
  const typeOf = (item) => types[item.type][0];
  const escape = (value) => String(value).replace(/[&<>'"]/g, c => ({ '&':'&amp;', '<':'&lt;', '>':'&gt;', "'":'&#39;', '"':'&quot;' }[c]));
  const escAttr = escape;
  const localGet = (key) => {
    try { const value = JSON.parse(localStorage.getItem(`yaji-demo:${key}`) || '[]'); return new Set(Array.isArray(value) ? value.filter(v => byId(v)) : []); }
    catch { return new Set(); }
  };
  function localSet(key, values) { try { localStorage.setItem(`yaji-demo:${key}`, JSON.stringify([...values])); } catch {} }
  const designs = ['editorial', 'feed', 'catalog', 'luminous'];
  const acceptedDesign = (value) => designs.includes(value) ? value : 'editorial';
  const hashDesign = () => {
    const value = location.hash.replace(/^#(?:style=)?/, '');
    return designs.includes(value) ? value : undefined;
  };
  const getLocationDesign = () => acceptedDesign(hashDesign() || new URLSearchParams(location.search).get('style'));
  const state = { design: getLocationDesign(), mode: 'browse', filter: 'all', sort: 'featured', selected: 'ridge', gallery: {query:'', scene:0}, saved: localGet('saved'), liked: localGet('liked'), work: null, install: null, publish: null };
  const dialog = Object.fromEntries(['search','work','install','publish'].map(k => [k, document.getElementById(`${k}-dialog`)]));
  const app = document.getElementById('app');
  const statusToast = document.getElementById('status-toast');
  let toastTimer;
  let masonryObserver;
  let masonryFrame;
  const reducedMotion = matchMedia('(prefers-reduced-motion: reduce)');
  const fineHover = matchMedia('(any-hover: hover) and (any-pointer: fine)');
  const promptText = '请把下面的原始标题改写成三种版本：具体直接、轻松口语、适合目录。不要添加未经确认的数字、结论或承诺。每种 18 字以内，并附一句为什么这么写。\n\n原始标题：{{标题}}\n读者：{{读者}}\n必须保留：{{事实}}';

  const img = (item, eager = false) => `<img src="${coverFor(item)}" alt="" loading="${eager ? 'eager' : 'lazy'}" decoding="async" width="720" height="480">`;
  const brand = () => `<button class="brand" type="button" data-action="home" aria-label="雅集首页"><span class="brand-symbol">${mark}</span><span class="brand-name">雅集</span><span class="brand-roman">yaji</span></button>`;
  const searchTrigger = () => `<button type="button" class="search-trigger" data-action="search" aria-label="搜索作品">${icon('search')}<span>搜索作品、Skill…</span><kbd aria-hidden="true">${/Mac|iPhone|iPad/.test(navigator.platform) ? '⌘ K' : 'Ctrl K'}</kbd></button>`;
  const publishTrigger = () => `<button type="button" class="btn primary" data-action="publish">${icon('plus')}<span>发布作品</span></button>`;
  const isSaved = () => state.mode === 'saved';
  const footer = () => `<footer class="footer"><strong>雅集 <span class="mono">/</span> yaji</strong><span>发现 AI 作品，也分享它背后的做法。</span></footer>`;
  const siteHead = () => `<header class="site-head"><div class="shell site-head-inner">${brand()}<nav class="site-nav" aria-label="社区导航"><button type="button" data-action="browse" ${!isSaved() ? 'aria-current="page"' : ''}>发现</button><button type="button" data-action="saved" ${isSaved() ? 'aria-current="page"' : ''}>收藏</button></nav><div class="head-actions">${searchTrigger()}${publishTrigger()}<span class="profile-tag" title="示例账号：林见" aria-label="示例账号：林见">林</span></div></div></header>`;
  const typeChip = (key) => `<button type="button" class="chip" data-action="filter" data-filter="${key}" aria-pressed="${state.filter === key}">${types[key][0]}</button>`;
  const filterChips = (short = false) => `<div class="chips" role="group" aria-label="作品类型">${(short ? ['all','site','skill','mcp','prompt','doc'] : Object.keys(types)).map(typeChip).join('')}</div>`;
  const sorter = () => `<label class="sort-control"><span>排序</span><select aria-label="作品排序" data-action="sort"><option value="featured" ${state.sort === 'featured' ? 'selected' : ''}>${state.design === 'catalog' ? '推荐' : '精选'}</option><option value="latest" ${state.sort === 'latest' ? 'selected' : ''}>最新</option></select></label>`;
  const colors = [['#dfe9da','#315842'],['#efe6cd','#644c28'],['#efdddf','#6c394b'],['#e0e8df','#435a42'],['#dbe7ed','#344d6a']];
  const author = (item) => `<span class="author"><span class="avatar" aria-hidden="true" style="--avatar-bg:${colors[item.tone][0]};--avatar-ink:${colors[item.tone][1]}">${item.by[0]}</span><span>${item.by}</span></span>`;
  const likeButton = (item) => `<button type="button" class="card-action" data-action="like" data-id="${item.id}" aria-pressed="${state.liked.has(item.id)}" aria-label="${item.title}：点赞">${icon('heart',true)}<span>${item.likes + Number(state.liked.has(item.id))}</span></button>`;
  const saveButton = (item, detail = false) => `<button type="button" class="${detail ? 'btn icon-only' : 'card-action'}" data-action="save" data-id="${item.id}" aria-pressed="${state.saved.has(item.id)}" aria-label="${item.title}：收藏" title="收藏">${icon('bookmark', !detail)}</button>`;
  const typeTag = (item) => `<span class="art-tag">${icon(types[item.type][1],true)}${typeOf(item)}</span>`;
  function visibleWorks() {
    const tokens = state.design === 'luminous' ? state.gallery.query.trim().toLowerCase().split(/\s+/).filter(Boolean) : [];
    const selected = works.filter(item => (!isSaved() || state.saved.has(item.id)) && (state.filter === 'all' || item.type === state.filter) &&
      tokens.every(token => `${item.title} ${item.by} ${item.desc} ${typeOf(item)} ${item.network}`.toLowerCase().includes(token)));
    if (state.sort === 'latest') return selected.sort((a,b) => b.newest - a.newest);
    if (state.design === 'feed') {
      const rank = ['ridge','city','notes','connector','letters','atlas','mapkit','tide','spectrum'];
      return selected.sort((a,b) => rank.indexOf(a.id) - rank.indexOf(b.id));
    }
    return selected;
  }
  function empty() { return `<div class="empty"><div><strong>${isSaved() && state.saved.size === 0 ? '还没有收藏' : '这个分类暂时没有作品'}</strong><p>${isSaved() && state.saved.size === 0 ? '在作品卡片点收藏，之后可以回来查看。' : '试试切换作品类型，或回到全部。'}</p></div></div>`; }
  function card(item, i, feed = false) {
    return `<article class="work-card ${feed ? 'feed-card' : ''}" style="--ratio:${item.ratio}"><button type="button" class="card-open" data-action="work" data-id="${item.id}"><span class="card-art">${img(item,i < 4)}${typeTag(item)}</span><span class="card-text"><strong class="work-title">${item.title}</strong><span class="card-description">${item.short}</span></span></button><div class="card-meta">${author(item)}<span class="card-actions">${likeButton(item)}${saveButton(item)}</span></div></article>`;
  }
  function discovery(feed = false) {
    const items = visibleWorks();
    const h = isSaved() ? '我的收藏' : (feed ? '灵感作品流' : '发现作品');
    return `<section class="discover ${feed ? 'feed-discover' : ''}" id="discovery" aria-labelledby="discover-title"><div class="section-head"><div><h${isSaved() ? 1 : 2} id="discover-title">${h}</h${isSaved() ? 1 : 2}>${isSaved() ? '<p>留下一份灵感，随时回来继续。</p>' : ''}</div><p>${String(items.length).padStart(2,'0')} 件作品</p></div><div class="filter-line">${filterChips()}${sorter()}</div><div class="${feed ? 'feed-grid' : 'art-grid'}">${items.length ? items.map((item,i) => card(item,i,feed)).join('') : empty()}</div></section>`;
  }
  function editorial() {
    return `${siteHead()}<main id="main" class="shell" tabindex="-1">${isSaved() ? '' : `<section aria-labelledby="editorial-title"><div class="editorial-intro"><div><h1 id="editorial-title">今日雅集</h1><p>发现 AI 作品，也带走它背后的做法。</p></div><div class="issue-note">${icon('spark')}<div class="issue-no"><strong>VOL. 01</strong><span>本期主题 · 创作与复用</span></div></div></div><div class="feature-grid"><article class="feature-main">${img(byId('ridge'),true)}<div class="feature-copy"><span class="feature-kicker">本期精选 · 交互网页</span><h2>山行手记</h2><p>一张能亲手探索的山间地图。</p><button type="button" class="btn primary" data-action="run" data-id="ridge">${icon('play',true)} 运行预览</button></div><span class="feature-index">THE RIDGE / 01</span></article><div class="feature-side"><button type="button" class="feature-small" data-action="work" data-id="notes">${img(byId('notes'),true)}<span><small>值得带走 · Skill</small><strong>周报速写</strong><span>查看做法 ${icon('arrow',true)}</span></span></button><button type="button" class="feature-small night" data-action="work" data-id="city">${img(byId('city'),true)}<span><small>视觉档案 · 作品</small><strong>城市微光</strong><span>打开作品 ${icon('arrow',true)}</span></span></button></div></div></section>`}${discovery()}${footer()}</main>`;
  }
  const bannerInk = `<svg class="feed-ink" viewBox="0 0 420 174" fill="none" aria-hidden="true"><path d="M23 93C98 13 168 35 216 69S319 172 396 62M45 122C109 51 159 48 211 90S318 181 406 91M30 148C109 81 159 78 208 115S316 185 383 134" stroke="#dd959a" stroke-width="1.2" stroke-linecap="round"/><circle cx="270" cy="72" r="49" fill="#f2d7dc" fill-opacity=".55"/><circle cx="270" cy="72" r="67" stroke="#e0adb5" stroke-dasharray="2 5"/><path d="M340 44v30m-15-15h30m-173 76v17m-8.5-8.5h17" stroke="#b85870" stroke-width="1.2" stroke-linecap="round"/><circle cx="83" cy="65" r="3.7" fill="#c9697e"/><circle cx="313" cy="127" r="4.8" fill="#d0928c"/></svg>`;
  function feed() {
    const topics = [ ['site','ridge','本期主题','试用一点交互','#e5eddf','#d1e0d0'], ['skill','notes','工作流精选','把做法带走','#f4e6d1','#eedcc3'], ['image','city','视觉作品','夜晚也有灵感','#f2e4f0','#ead6e7'] ];
    return `${siteHead()}<main id="main" class="shell" tabindex="-1">${isSaved() ? '' : `<section aria-labelledby="feed-title"><div class="feed-intro"><div><h1 id="feed-title">灵感<span>正在发生</span>。</h1><p>看看别人做了什么，把想试的作品收藏起来。</p></div>${bannerInk}</div><div class="topic-strip" aria-label="主题筛选">${topics.map(([kind,id,label,title,c,b]) => `<button type="button" class="topic" data-action="topic" data-filter="${kind}" style="--topic-bg:${c};--topic-border:${b}">${img(byId(id),true)}<span><small>${label}</small><strong>${title} ${icon('upRight',true)}</strong></span></button>`).join('')}</div></section>`}${discovery(true)}${footer()}</main>`;
  }
  const railBtn = (name, i, action, active = false, count = null, data = '') => `<button class="rail-btn" type="button" data-action="${action}" ${data} ${active ? 'aria-current="page"' : ''}>${icon(i,true)}<span>${name}</span>${count === null ? '' : `<span class="mono">${String(count).padStart(2,'0')}</span>`}</button>`;
  const facts = (entries, klass) => `<dl class="${klass}">${entries.map(([k,v]) => `<div><dt>${k}</dt><dd>${v}</dd></div>`).join('')}</dl>`;
  function catalog() {
    const items = visibleWorks();
    if (!items.some(w => w.id === state.selected)) state.selected = items[0]?.id || null;
    const chosen = byId(state.selected);
    return `<div class="catalog-layout"><aside class="catalog-rail" aria-label="目录侧栏">${brand()}<nav aria-label="作品分类"><p class="rail-section-title">作品目录</p><div class="rail-group">${Object.entries(types).map(([k,[label,i]]) => railBtn(k === 'all' ? '全部作品' : label,i,'cat-filter',!isSaved() && state.filter === k,k === 'all' ? works.length : works.filter(w => w.type === k).length,`data-filter="${k}"`)).join('')}</div><p class="rail-section-title">我的工作区</p><div class="rail-group">${railBtn('我的收藏','bookmark','saved',isSaved(),state.saved.size)}${railBtn('发布作品','plus','publish')}</div></nav><div class="rail-note"><i aria-hidden="true"></i> 离线可用 · 原型实例</div></aside><main id="main" class="catalog-main" tabindex="-1"><div class="catalog-top"><div class="catalog-mobile-brand">${brand()}</div><div class="catalog-context">社区 ${icon('arrow',true)} <strong>${isSaved() ? '收藏' : '目录'}</strong></div><div class="head-actions">${searchTrigger()}${publishTrigger()}</div></div><div class="catalog-title"><h1>${isSaved() ? '我的收藏' : '作品目录'}</h1><p>${isSaved() ? '快速回到你保存的作品。' : '筛选、核对、获取。先看清版本和运行依赖，再带走做法。'}</p></div><div class="catalog-workbench" id="discovery"><section class="catalog-results" aria-label="检索结果"><div class="catalog-results-head"><div><strong>${isSaved() ? '收藏列表' : (state.filter === 'all' ? '全部作品' : types[state.filter][0])}</strong><span class="mono">${String(items.length).padStart(2,'0')} 件</span></div>${sorter()}</div><div class="catalog-filter">${filterChips()}<button type="button" class="btn cat-saved${isSaved() ? ' soft' : ''}" data-action="${isSaved() ? 'browse' : 'saved'}">${isSaved() ? '全部' : '收藏'}</button></div>${items.length ? `<table class="result-table"><thead><tr><th scope="col">作品名称</th><th scope="col" class="type-column">类型</th><th scope="col">版本</th><th scope="col" class="network-column">运行条件</th></tr></thead><tbody>${items.map((w,i) => `<tr class="${w.id === state.selected ? 'selected' : ''}"><td><button class="result-open" type="button" data-action="inspect" data-id="${w.id}" aria-pressed="${w.id === state.selected}">${img(w,i < 5)}<span><strong>${w.title}</strong><small>${w.by}</small></span></button></td><td class="type-column"><span class="inline-type">${typeOf(w)}</span></td><td class="version-cell">${versionOf(w)}</td><td class="network-column"><span class="network-cell">${w.network}</span></td></tr>`).join('')}</tbody></table>` : empty()}</section><aside class="inspect" tabindex="-1" aria-label="选中作品"><div class="inspect-head"><span>${icon('palette',true)} 作品速览</span>${chosen ? `<span class="mono">${chosen.id} / ${versionOf(chosen)}</span>` : ''}</div>${chosen ? `<div class="inspect-content">${img(chosen,true)}<h2>${chosen.title}</h2><p>${chosen.desc}</p>${facts([['当前版本',`<code class="mono">${versionOf(chosen)}</code>`],['来源',chosen.source],['运行条件',chosen.network]],'inspect-facts')}<div class="action-row"><button type="button" class="btn primary" data-action="${chosen.type === 'site' ? 'run' : 'work'}" data-id="${chosen.id}">${icon(chosen.type === 'site' ? 'play' : 'upRight',true)} ${chosen.type === 'site' ? '运行预览' : '查看作品'}</button>${chosen.type === 'site' ? `<button type="button" class="btn" data-action="work" data-id="${chosen.id}">查看详情</button>` : ''}${saveButton(chosen,true)}</div></div>` : '<div class="inspect-empty">选择一件作品查看详情</div>'}</aside></div>${footer()}</main></div>`;
  }
  const galleryScenes = ['ridge', 'tide', 'notes'];
  const currentScene = () => byId(galleryScenes[state.gallery.scene]);
  const galleryAction = (item) => `<button type="button" class="btn ghost" data-action="${item.type === 'site' ? 'run' : 'work'}" data-id="${item.id}">${icon(item.type === 'site' ? 'play' : 'upRight',true)} ${item.type === 'site' ? '试跑精选' : '查看精选'}</button>`;
  const galleryLabel = (item) => `<span>精选 ${String(state.gallery.scene+1).padStart(2,'0')}/${String(galleryScenes.length).padStart(2,'0')} · ${typeOf(item)}</span><strong>${item.title}</strong>`;
  const galleryChevron = direction => `<svg class="icon sm" viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><path d="${direction < 0 ? 'm15 6-6 6 6 6' : 'm9 6 6 6-6 6'}"/></svg>`;
  function galleryHero() {
    const item = currentScene();
    return `<section class="luminous-hero" data-light data-scene="${item.id}" aria-labelledby="gallery-title">
      <img class="luminous-orbit" src="./assets/assembly-orbit.svg" alt="" width="820" height="415" decoding="async">
      <div class="luminous-intro">
        <h1 id="gallery-title"><span>流光展厅</span></h1><p>发现 AI 作品，试一试，再带走背后的做法。</p>
        <div class="action-row">
          <button type="button" class="btn primary" data-action="gallery-browse">浏览展品 ${icon('arrow',true)}</button>
          <div class="luminous-hero-preview">${galleryAction(item)}</div>
        </div>
      </div>
      <div class="luminous-feature" aria-label="切换精选作品">
        <span class="luminous-feature-media">${img(item,true)}</span>
        <span class="luminous-feature-copy" aria-live="polite">${galleryLabel(item)}</span>
        <span class="luminous-feature-controls">
          ${[-1,1].map(direction => `<button type="button" data-action="gallery-scene" data-direction="${direction}" aria-label="${direction < 0 ? '上一件精选' : '下一件精选'}">${galleryChevron(direction)}</button>`).join('')}
        </span>
      </div>
    </section>`;
  }
  function setGalleryScene(direction) {
    const stage = app.querySelector('.luminous-hero');
    if (!stage || ![-1,1].includes(direction)) return;
    state.gallery.scene = (state.gallery.scene + direction + galleryScenes.length) % galleryScenes.length;
    const item = currentScene();
    stage.dataset.scene = item.id;
    stage.querySelector('.luminous-feature-media img').src = coverFor(item);
    stage.querySelector('.luminous-feature-copy').innerHTML = galleryLabel(item);
    stage.querySelector('.luminous-hero-preview').innerHTML = galleryAction(item);
  }
  function spectralCard(item,i) {
    return `<article class="spectral-card" data-light style="--order:${i}">
      <button type="button" class="card-open" data-action="work" data-id="${item.id}" aria-label="快速预览 ${item.title}">
        <span class="spectral-art">${img(item,i<3)}${typeTag(item)}
          <span class="spectral-peek" aria-hidden="true"><span>快速预览 ${icon('upRight',true)}</span><code>${item.network}</code></span>
        </span>
        <span class="spectral-meta"><strong>${item.title}</strong><span class="mono">${versionOf(item)}</span></span>
        <span class="spectral-description">${item.short}</span>
      </button>
      <div class="card-meta">${author(item)}<span class="card-actions">${likeButton(item)}${saveButton(item)}</span></div>
    </article>`;
  }
  const galleryCards = items => items.length ? items.map(spectralCard).join('') : state.gallery.query.trim()
    ? `<div class="empty luminous-empty"><div><strong>没有匹配的作品</strong><p>试试更短的关键词，或切换作品类型。</p></div></div>` : empty();
  const galleryCount = items => `<strong>${String(items.length).padStart(2,'0')}</strong> 件作品`;
  function luminous() {
    const items = visibleWorks();
    return `${siteHead()}<main id="main" class="shell luminous-main" tabindex="-1">
      ${isSaved() ? '' : galleryHero()}
      <section id="discovery" class="luminous-shelf" aria-labelledby="gallery-shelf-title">
        <div class="luminous-shelf-head">
          ${isSaved() ? '<h1 id="gallery-shelf-title">我的收藏</h1>' : '<h2 id="gallery-shelf-title">正在展出</h2>'}
          <p class="luminous-count" role="status">${galleryCount(items)}</p>
        </div>
        <div class="luminous-toolbar">
          <div class="luminous-search">${icon('search',true)}
            <input id="gallery-search" type="search" aria-label="筛选展品" placeholder="筛选作品、作者或类型…" autocomplete="off" value="${escAttr(state.gallery.query)}">
            <button type="button" data-action="gallery-clear" aria-label="清空筛选关键词" ${state.gallery.query ? '' : 'hidden'}>${icon('close',true)}</button>
          </div>
          <div class="luminous-sort" role="group" aria-label="展品排序">
            ${[['featured','精选'],['latest','最新']].map(([key,label]) => `<button type="button" data-action="gallery-sort" data-sort="${key}" aria-pressed="${state.sort === key}">${label}</button>`).join('')}
          </div>
          ${filterChips()}
        </div>
        <div class="luminous-grid" data-enter>${galleryCards(items)}</div>
      </section>
      ${footer()}
    </main>`;
  }
  function refreshGallery({ animate = false } = {}) {
    const grid = app.querySelector('.luminous-grid');
    if (!grid) return;
    const items = visibleWorks();
    grid.toggleAttribute('data-enter', animate);
    grid.innerHTML = galleryCards(items);
    app.querySelector('.luminous-count').innerHTML = galleryCount(items);
    app.querySelector('[data-action="gallery-clear"]').hidden = !state.gallery.query;
    app.querySelectorAll('[data-action="gallery-sort"]').forEach(button => button.setAttribute('aria-pressed', button.dataset.sort === state.sort));
    app.querySelectorAll('[data-action="filter"]').forEach(button => button.setAttribute('aria-pressed', button.dataset.filter === state.filter));
  }

  let lightFrame = 0;
  let pendingLight;
  const clamp = (value,min,max) => Math.max(min,Math.min(max,value));
  app.addEventListener('pointermove', event => {
    if (state.design !== 'luminous' || reducedMotion.matches || !fineHover.matches || event.pointerType === 'touch') return;
    const el = event.target.closest('[data-light]');
    if (!el) return;
    pendingLight = { el, x:event.clientX, y:event.clientY };
    if (lightFrame) return;
    lightFrame = requestAnimationFrame(() => {
      lightFrame = 0;
      if (!pendingLight?.el.isConnected || reducedMotion.matches) return;
      const {el,x,y} = pendingLight;
      const r = el.getBoundingClientRect();
      if (!r.width || !r.height) return;
      const px = clamp((x-r.left)/r.width,0,1), py = clamp((y-r.top)/r.height,0,1);
      el.style.setProperty('--light-x', `${(px*100).toFixed(1)}%`);
      el.style.setProperty('--light-y', `${(py*100).toFixed(1)}%`);
      el.style.setProperty('--art-x', `${((px-.5)*12).toFixed(2)}px`);
      el.style.setProperty('--art-y', `${((py-.5)*8).toFixed(2)}px`);
      el.style.setProperty('--tilt-x', `${((.5-py)*8).toFixed(2)}deg`);
      el.style.setProperty('--tilt-y', `${((px-.5)*9).toFixed(2)}deg`);
    });
  }, {passive:true});
  app.addEventListener('pointerout', event => {
    const el = event.target.closest('[data-light]');
    if (!el || (event.relatedTarget instanceof Node && el.contains(event.relatedTarget))) return;
    if (pendingLight?.el === el) pendingLight = null;
    for (const key of ['--light-x','--light-y','--art-x','--art-y','--tilt-x','--tilt-y']) el.style.removeProperty(key);
  }, {passive:true});

  const views = { editorial, feed, catalog, luminous };
  function render() {
    masonryObserver?.disconnect();
    if (masonryFrame) cancelAnimationFrame(masonryFrame);
    document.body.dataset.design = state.design;
    document.querySelectorAll('[data-style]').forEach(btn => btn.setAttribute('aria-pressed', btn.dataset.style === state.design));
    app.innerHTML = views[state.design]();
    if (state.design === 'feed') mountMasonry();
  }
  function mountMasonry() {
    const grid = app.querySelector('.feed-grid');
    const cards = grid ? [...grid.querySelectorAll('.feed-card')] : [];
    if (!cards.length || typeof ResizeObserver === 'undefined') return;
    grid.classList.add('is-masonry');
    const layout = () => {
      if (!grid.isConnected) return;
      const colCount = getComputedStyle(grid).gridTemplateColumns.split(/\s+/).length;
      const next = Array.from({ length: colCount }, () => 1);
      const spans = cards.map(el => Math.ceil((el.getBoundingClientRect().height + 14) / 5));
      cards.forEach((el,i) => {
        const c = next.indexOf(Math.min(...next));
        el.style.gridColumn = String(c + 1);
        el.style.gridRow = `${next[c]} / span ${spans[i]}`;
        next[c] += spans[i];
      });
    };
    const schedule = () => {
      if (masonryFrame) cancelAnimationFrame(masonryFrame);
      masonryFrame = requestAnimationFrame(layout);
    };
    masonryObserver = new ResizeObserver(schedule);
    cards.forEach(c => masonryObserver.observe(c));
    layout();
    schedule();
  }
  function setDesign(next, sync = true) {
    state.design = acceptedDesign(next);
    if (sync) {
      try { history.replaceState(null, '', `#${state.design}`); }
      catch { location.hash = state.design; }
    }
    render();
    window.scrollTo(0,0);
  }
  function toast(message) {
    clearTimeout(toastTimer);
    statusToast.textContent = message;
    toastTimer = setTimeout(() => { statusToast.textContent = ''; }, 2600);
  }
  function closeButton(name) { return `<button class="btn ghost icon-only" type="button" data-action="close" data-dialog="${name}" aria-label="关闭${({search:'搜索',work:'作品',install:'获取',publish:'发布'})[name]}">${icon('close')}</button>`; }
  function dialogHead(name,title,desc = '') { return `<div class="dialog-head"><div><h2 id="${name}-title">${title}</h2>${desc ? `<p>${desc}</p>` : ''}</div>${closeButton(name)}</div>`; }
  function openSearch() {
    if (dialog.search.open) return;
    dialog.search.innerHTML = `${dialogHead('search','搜索雅集','搜索当前原型中的作品、作者或类型。')}<div class="dialog-body"><label class="search-field">${icon('search')}<input id="search-field" type="search" placeholder="例如：周报、地图、MCP" aria-label="搜索关键词" autocomplete="off"></label><span class="search-result-count" aria-live="polite" id="search-count"></span><div class="search-results" id="search-results"></div></div>`;
    renderSearch('');
    dialog.search.showModal();
    dialog.search.querySelector('input').focus();
  }
  function renderSearch(raw) {
    const q = raw.trim().toLowerCase();
    const terms = q.split(/\s+/).filter(Boolean);
    const found = works.filter(w => terms.every(term => `${w.title} ${w.by} ${typeOf(w)} ${w.desc} ${w.network} ${w.id}`.toLowerCase().includes(term)));
    dialog.search.querySelector('#search-count').textContent = q ? `找到 ${found.length} 件作品` : '全部示例作品';
    dialog.search.querySelector('#search-results').innerHTML = found.length ? found.map(w => `<button class="search-item" type="button" data-action="search-open" data-id="${w.id}">${img(w)}<span><strong>${w.title}</strong><small>${typeOf(w)} · ${w.by} · ${versionOf(w)}</small></span>${icon('arrow',true)}</button>`).join('') : `<div class="empty"><div><strong>没有匹配的作品</strong><p>换一个关键词试试。</p></div></div>`;
  }

  // These self-contained scenes are prototype fixtures, not uploaded content.
  function siteSource(item, version) {
    const old = version === 'v1.2.0';
    const safeTitle = escape(`${item.title} · ${version}`);
    return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="referrer" content="no-referrer"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; form-action 'none'; base-uri 'none'"><title>${safeTitle}</title><style>
      *{box-sizing:border-box}body{margin:0;color:#253c31;background:#e9eddb;font:13px -apple-system,BlinkMacSystemFont,"PingFang SC","Microsoft YaHei",sans-serif}header{padding:12px 13px;display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:8px;border-bottom:1px solid #c7d5bd;background:#f3f3e6}header strong{font-size:16px}header small{display:block;color:#596c5b;padding-top:3px;font:10px ui-monospace,monospace}button{font:inherit;color:#29483a;background:#f8f8ea;border:1px solid #b5c7af;border-radius:7px;padding:7px 10px;cursor:pointer;min-height:33px}button:focus-visible,input:focus-visible{outline:2px solid #295847;outline-offset:2px}button[aria-pressed=true]{background:#315945;color:#fff;border-color:#315945}.tools{display:flex;gap:5px}.canvas{position:relative;min-height:220px;overflow:hidden;background:#d5dfc1;border-bottom:1px solid #b8c8ab}.map{display:block;width:100%;height:max(226px,calc(100dvh - 101px));transform-origin:center;transition:transform .2s ease}.controls{position:absolute;right:10px;top:10px;display:grid;gap:4px}.controls button{font-size:17px;line-height:1;width:35px;padding:0;font-weight:650}.route-stat{background:#f4f3e6;display:flex;justify-content:space-between;align-items:center;padding:10px 12px;gap:10px;color:#405546}.route-stat span{font-size:11px}.route-stat strong{color:#244638;font-size:13px}.tide{padding:16px}.tide svg{display:block;width:100%;height:clamp(150px,47dvh,320px);border-radius:8px;background:#c4d9e0}.slider{width:100%;accent-color:#3c6555;margin-top:14px}@media(prefers-reduced-motion:reduce){.map{transition:none}}
    </style></head><body>${item.id === 'ridge' ? `<header><div><strong>山行手记</strong><small>THE RIDGE / ${version}</small></div><div class="tools" role="group" aria-label="路线选择"><button id="ridge-route" type="button" aria-pressed="true">山脊线</button>${old ? '' : '<button id="valley-route" type="button" aria-pressed="false">溪谷线</button>'}</div></header><div class="canvas"><svg class="map" id="map" viewBox="0 0 640 340" role="img" aria-label="徒步路线示意地图" preserveAspectRatio="xMidYMid slice"><defs><pattern id="grid" width="28" height="28" patternUnits="userSpaceOnUse"><path d="M0 28V0H28" fill="none" stroke="#789875" stroke-opacity=".32" stroke-width=".8"/></pattern><linearGradient id="base" x2="1" y2="1"><stop stop-color="#b5c5a3"/><stop offset="1" stop-color="#e3e7c7"/></linearGradient></defs><rect width="640" height="340" fill="url(#base)"/><rect width="640" height="340" fill="url(#grid)"/><path d="M-10 160C130 137 116 270 226 213S307 169 367 200 470 246 549 189 606 165 652 183" fill="none" stroke="#89aebe" stroke-width="15" opacity=".54"/><g fill="none" stroke="#6f9879" stroke-width="1" opacity=".68">${Array.from({length:10},(_,i) => `<path d="M${-120 + i*6} ${228+i*11}C ${36+i*7} ${147+i*4} ${42+i*7} ${58+i*8} ${178+i*8} ${76+i*5} S ${272+i*9} ${119+i*9} ${368+i*11} ${61+i*5} ${433+i*15} ${35+i*9} ${650+i*6} ${8+i*18}"/><path d="M${306+i*18} 365C${377+i*14} ${303-i*6} ${545+i*3} ${330-i*10} ${671+i*3} ${247-i*12}"/>`).join('')}</g><g fill="#42684e" opacity=".65">${Array.from({length:30},(_,i) => { const x = 24 + ((i*151) % 572); const y = 32 + ((i*83) % 223); return `<path d="M${x} ${y}l-5 9h3l-5 8h6v4h2v-4h6l-5-8h3Z"/>`; }).join('')}</g><path id="route-shadow" stroke="#fbefd3" fill="none" stroke-width="8" stroke-linecap="round" stroke-linejoin="round"/><path id="route" stroke="#315841" fill="none" stroke-width="4" stroke-linecap="round" stroke-linejoin="round" stroke-dasharray="8 5"/><circle cx="152" cy="262" r="7" fill="#315841" stroke="#fef8de" stroke-width="3"/><circle id="summit" cx="479" cy="79" r="8" fill="#b95b45" stroke="#fef8de" stroke-width="3"/><text x="29" y="49" fill="#365a46" font-size="12" font-family="monospace" letter-spacing="2">FIELD MAP</text></svg><div class="controls" aria-label="地图缩放"><button id="zoom-in" type="button" aria-label="放大地图">+</button><button id="zoom-out" type="button" aria-label="缩小地图">−</button></div></div><div class="route-stat" aria-live="polite"><span id="route-name">山脊线</span><strong id="route-length">${old ? '5.8' : '6.2'} km</strong><span id="zoom-level">100%</span></div><script>
      const map=document.getElementById('map'),path=document.getElementById('route'), shadow=document.getElementById('route-shadow');
      const routes={ridge:['M152 262C188 240 195 211 229 217S289 143 323 160 384 113 411 120 444 96 479 79','山脊线','${old ? '5.8' : '6.2'} km',479,79],valley:['M152 262C204 276 239 269 263 240S328 228 351 242 395 272 428 261 464 235 493 221','溪谷线','3.8 km',493,221]};
      let zoom=1;function show(k){const [d,label,l,x,y]=routes[k];path.setAttribute('d',d);shadow.setAttribute('d',d);document.getElementById('summit').setAttribute('cx',x);document.getElementById('summit').setAttribute('cy',y);document.getElementById('route-name').textContent=label;document.getElementById('route-length').textContent=l;document.getElementById('ridge-route').setAttribute('aria-pressed',k==='ridge');document.getElementById('valley-route')?.setAttribute('aria-pressed',k==='valley')}
      function scale(step){zoom=Math.max(.85,Math.min(1.75,Math.round((zoom+step)*100)/100));map.style.transform='scale('+zoom+')';document.getElementById('zoom-level').textContent=Math.round(zoom*100)+'%'}
      document.getElementById('ridge-route').onclick=()=>show('ridge');const valley=document.getElementById('valley-route');if(valley)valley.onclick=()=>show('valley');document.getElementById('zoom-in').onclick=()=>scale(.15);document.getElementById('zoom-out').onclick=()=>scale(-.15);show('ridge');
    </script>` : `<header><div><strong>潮汐时钟</strong><small>COASTAL CLOCK / ${version}</small></div><strong id="tide-level" aria-live="polite">1.95 m</strong></header><div class="tide"><svg viewBox="0 0 640 260" preserveAspectRatio="xMidYMid slice" role="img" aria-label="潮汐曲线示意"><defs><pattern id="wavegrid" width="35" height="25" patternUnits="userSpaceOnUse"><path d="M0 25V0H35" fill="none" stroke="#75a0ab" stroke-opacity=".45"/></pattern></defs><rect width="640" height="260" fill="url(#wavegrid)"/><path d="M0 152 C61 65 111 29 160 72S252 200 320 153 411 31 480 72 585 219 640 153V260H0Z" fill="#668da3"/><path d="M0 152 C61 65 111 29 160 72S252 200 320 153 411 31 480 72 585 219 640 153" fill="none" stroke="#e6e9cd" stroke-width="3"/><line id="tide-marker" x1="187" x2="187" y1="18" y2="244" stroke="#2e4b54" stroke-width="2" stroke-dasharray="4 4"/></svg><label>调整观察时刻 <output id="tide-hour">07:00</output><input class="slider" type="range" min="0" max="23" value="7" aria-label="观察时刻" id="hour"></label></div><script>
      const hour=document.getElementById('hour'), marker=document.getElementById('tide-marker');function update(){const v=+hour.value, x=Math.round(v/23*640);marker.setAttribute('x1',x);marker.setAttribute('x2',x);document.getElementById('tide-hour').textContent=String(v).padStart(2,'0')+':00';document.getElementById('tide-level').textContent=(2.05+1.2*Math.sin(v*Math.PI/6)).toFixed(2)+' m'}hour.addEventListener('input',update);update();
    </script>`}</body></html>`;
  }

  function previewBody(item, version, running) {
    if (item.type === 'site') return `<div class="preview-stage" id="preview-stage">${running ? `<iframe id="site-frame" title="${item.title}：交互式静态网页样例" sandbox="allow-scripts" referrerpolicy="no-referrer"></iframe>` : `${img(item,true)}<div class="run-overlay"><button type="button" class="btn primary" data-action="start-frame">${icon('play',true)} 运行此版本</button></div>`}</div><div class="preview-annotation"><span>${icon('shield',true)} 用户发布的作品，请勿在预览中输入账号或密钥。</span><button type="button" class="arrow-link" data-action="toggle-full">${icon('expand',true)}${state.work.full ? '退出全屏' : '全屏预览'}</button></div>`;
    if (item.type === 'prompt') return `<div class="detail-text"><h3>提示词原文</h3><p>保留占位符，或替换为当前任务的输入。</p><pre>${escape(promptText)}</pre><button type="button" class="btn primary" data-action="copy-prompt">${icon('copy',true)} 复制提示词</button><p class="local-toast" role="status"></p></div>`;
    if (item.type === 'doc') return `<div class="detail-text"><h3>报告预览 · 城市温度档案</h3><p>样例摘要：早晚温差变化与城市景观共读。以下为原型内置摘要，不请求外部 PDF。</p><pre>01 / 观察范围：三组城市公开样例\n02 / 指标：晨间、午后与夜间温差\n03 / 结论：体感与实际数值分开解释</pre></div>`;
    if (item.id === 'mapkit') return `<div class="detail-text"><h3>SKILL.md · ${version}</h3><p>从用户提供的路径与地标构建一份可离线浏览的静态地图，不请求在线地图服务。</p><pre>输入：本地路线、地标与配色
输出：包含地图和说明的单页 HTML${version === 'v1.1.0' ? '\n新版：支持同一幅地图中的多路线切换' : ''}</pre></div>`;
    if (item.type === 'skill') return `<div class="detail-text"><h3>SKILL.md · ${version}</h3><p>从用户指定的记录中整理可读周报。不读取未授权目录，不执行附带脚本。</p><pre>输入：项目记录、观察与未决问题\n整理：按决策 / 进展 / 风险分组\n输出：每条包含结论与下一步${version === 'v1.2.0' ? '\n新增：标记需跟进的决策与负责人' : ''}</pre></div>`;
    if (item.type === 'mcp') return `<div class="detail-text"><h3>连接说明</h3><p>现成的远程 MCP 端点，由客户端直接连接；雅集不托管或转发。此处仅为示例，不可连接。</p><ul><li>传输：HTTPS Streamable HTTP</li><li>权限：只读查询团队知识库</li><li>网络：需目标端点与认证服务都在可达内网</li></ul><p><code>https://knowledge.example.invalid/mcp</code></p></div>`;
    return `<div class="preview-stage">${img(item,true)}</div><div class="preview-annotation"><span>${icon(types[item.type][1],true)} ${typeOf(item)} · ${version}</span></div>`;
  }
  function useBody(item, version) {
    const note = {
      site: '资源和脚本随静态版本交付；原型样例在独立浏览器框架内运行，不连接外部服务。',
      skill: '下载固定版本的包后，把获取指引交给本地 harness。先确认范围，不写全局配置。',
      mcp: '核对维护者、工具权限与数据去向后，再在本地客户端授权。此原型中的示例端点不会发起连接。',
      prompt: '仅在你确认的模型或本地客户端中使用。不要把密钥填入任何模板变量。',
    }[item.type] || '此作品仅含原型展示样例。使用前确认授权范围，涉及外部资源的内容不可直接复用。';
    return `<div class="detail-text"><h3>用法与依赖</h3><p>${note}</p><ul><li>选中版本：${version}</li><li>运行条件：${item.network}</li><li>来源：${item.source}</li><li>许可：原型示例，仅供评审</li></ul></div>`;
  }
  function detailPrimary(item, version) {
    const link = item.related?.[version];
    if (link) return `<button type="button" class="btn primary" data-action="related" data-id="${link[0]}" data-version="${link[1]}">${icon('layers',true)} 获取做法 · ${byId(link[0]).title}</button>`;
    if (['skill','mcp'].includes(item.type)) return `<button type="button" class="btn primary" data-action="install">${icon('code',true)}${item.type === 'skill' ? '获取安装指引' : '获取 MCP 配置'}</button>`;
    if (item.type === 'prompt') return `<button type="button" class="btn primary" data-action="copy-prompt">${icon('copy',true)}复制提示词</button>`;
    return `<button type="button" class="btn primary" data-action="download-sample">${icon('download',true)}下载${item.type === 'site' ? 'HTML 样例' : '说明样例'}</button>`;
  }
  function openWork(item, run = false, exactVersion, trigger) {
    if (!item) return;
    const wasOpen = dialog.work.open;
    const version = item.versions.some(([v]) => v === exactVersion) ? exactVersion : versionOf(item);
    state.work = { item, version, tab: 'preview', running: run && item.type === 'site', full: false };
    renderWork();
    if (!wasOpen) {
      dialog.work.showModal();
      if (state.design === 'luminous' && !reducedMotion.matches && trigger && dialog.work.animate) {
        const from = (trigger.closest('.spectral-card') || trigger).getBoundingClientRect();
        const to = dialog.work.getBoundingClientRect();
        const x = clamp((from.left + from.width/2) - (to.left + to.width/2),-100,100);
        const y = clamp((from.top + from.height/2) - (to.top + to.height/2),-85,85);
        dialog.work.animate([{ transform:`translate(${x*.55}px,${y*.55}px) scale(.93)`, opacity:.52 },
          { transform:'none', opacity:1 }], { duration:300, easing:'cubic-bezier(.22,.84,.24,1)' });
      }
    }
    dialog.work.querySelector('[data-action="close"]').focus();
  }
  function renderWork(focusSelector = '') {
    const {item,version,tab,running,full} = state.work;
    dialog.work.classList.toggle('is-full', full);
    const versions = item.versions.map(([v, summary]) => `<li><button type="button" data-action="version-choose" data-version="${v}" ${v === version ? 'aria-current="true"' : ''}><code>${v}${v === versionOf(item) ? ' · 推荐版本' : ''}</code><small>${summary}</small></button></li>`).join('');
    const body = tab === 'preview' ? previewBody(item,version,running) : tab === 'use' ? useBody(item,version) : `<ul class="version-list" aria-label="作品历史版本">${versions}</ul>`;
    dialog.work.innerHTML = `<div class="dialog-head"><div><h2 id="work-title">${item.title}</h2><div class="work-context"><span class="work-pill">${icon(types[item.type][1],true)}${typeOf(item)}</span><span>${item.by}</span><span aria-hidden="true">·</span><span>${item.network}</span></div></div><div class="work-head-right"><label class="select-box"><span>所选版本</span><select aria-label="所选版本" data-action="version-select">${item.versions.map(([v]) => `<option ${v === version ? 'selected' : ''}>${v}</option>`).join('')}</select></label>${closeButton('work')}</div></div><nav class="work-tabbar" aria-label="作品详情分区">${[['preview','预览'],['use','用法与依赖'],['history','版本记录']].map(([k,v]) => `<button type="button" data-action="work-tab" data-tab="${k}" aria-pressed="${tab === k}">${v}</button>`).join('')}</nav><div class="detail-layout"><div class="detail-main">${body}</div><aside class="detail-aside"><h3>关于作品</h3><p>${item.desc}</p>${facts([['版本',`<code class="mono">${version}</code>`],['来源',item.source],['运行条件',item.network]],'fact-list')}${detailPrimary(item,version)}${['site','skill','mcp'].includes(item.type) && (item.related || item.type !== 'site') ? `<button type="button" class="btn" data-action="download-sample">${icon('download',true)} ${item.type === 'site' ? '下载 HTML 样例' : '下载说明样例'}</button>` : ''}${item.type === 'prompt' && tab !== 'preview' ? '<p class="local-toast" role="status"></p>' : ''}</aside></div>`;
    const frame = dialog.work.querySelector('#site-frame');
    if (frame) frame.srcdoc = siteSource(item,version);
    if (focusSelector) dialog.work.querySelector(focusSelector)?.focus();
  }
  function changeVersion(v, focus) {
    if (!state.work.item.versions.some(([id]) => id === v)) return;
    state.work.version = v;
    renderWork(focus);
  }
  function toggleFull() {
    if (!state.work.running) {
      state.work.full = true;
      state.work.running = true;
      renderWork('[data-action="toggle-full"]');
      return;
    }
    state.work.full = !state.work.full;
    dialog.work.classList.toggle('is-full',state.work.full);
    const toggle = dialog.work.querySelector('[data-action="toggle-full"]');
    if (toggle) toggle.innerHTML = `${icon('expand',true)}${state.work.full ? '退出全屏' : '全屏预览'}`;
  }
  function installText(item, version, harness) {
    if (item.type === 'mcp') {
      return harness === 'claude'
        ? `{\n  "mcpServers": {\n    "team-knowledge": {\n      "type": "http",\n      "url": "https://knowledge.example.invalid/mcp"\n    }\n  }\n}`
        : `# Codex CLI · 项目配置样例 · ${version}\n# 保留现有配置；此端点仅作演示。\n[mcp_servers.team-knowledge]\nurl = "https://knowledge.example.invalid/mcp"`;
    }
    const name = item.id === 'mapkit' ? 'map-kit' : 'weekly-notes';
    const dest = `${harness === 'claude' ? '.claude' : '.agents'}/skills/${name}/`;
    return `请使用我已下载的「${item.title} ${version}」版本包。\n1. 核对雅集版本与下载清单；找不到本地文件时向我确认。\n2. 列出拟写入当前项目 ${dest} 的文件及可能的同名冲突。\n3. 等我确认后再写入，不覆盖、不运行包内脚本，不修改全局配置。`;
  }
  function openInstall() {
    const {item,version} = state.work;
    state.install = {item,version,harness:'claude'};
    renderInstall();
    dialog.install.showModal();
    dialog.install.querySelector('.harness-btn').focus();
  }
  function renderInstall(focus = false) {
    const {item,version,harness} = state.install;
    const what = item.type === 'mcp' ? 'MCP 配置' : '安装指引';
    dialog.install.innerHTML = `${dialogHead('install',what,`${item.title} · ${version} · 仅当前项目`)}<div class="dialog-body"><div class="harness-picks" role="group" aria-label="选择 harness"><button type="button" class="harness-btn" data-action="harness" data-harness="claude" aria-pressed="${harness === 'claude'}">Claude Code ${icon('check',true)}</button><button type="button" class="harness-btn" data-action="harness" data-harness="codex" aria-pressed="${harness === 'codex'}">Codex CLI ${icon('check',true)}</button></div><label class="fields">${what}（原型样例）<textarea class="copy-box" readonly aria-label="${what}样例"></textarea></label><p class="helper">${item.type === 'mcp' ? '雅集只分发连接描述。示例不连接真实服务，凭据由你在本地管理。' : '先核对固定版本的本地文件。复制不等于安装成功，写入前仍需要你的确认。'}</p><div class="local-toast" role="status"></div><div class="action-row end"><button type="button" class="btn" data-action="close" data-dialog="install">返回作品</button><button type="button" class="btn primary" data-action="copy-install">${icon('copy',true)} 复制${what}</button></div></div>`;
    dialog.install.querySelector('textarea').value = installText(item,version,harness);
    if (focus) dialog.install.querySelector(`[data-harness="${harness}"]`).focus();
  }
  async function copyText(text, host, manual) {
    let copied = false;
    try { if (navigator.clipboard?.writeText) { await navigator.clipboard.writeText(text); copied = true; } } catch {}
    if (!copied) {
      const target = manual || document.createElement('textarea');
      if (!manual) {
        target.value = text;
        target.setAttribute('readonly','');
        target.style.position = 'fixed';
        target.style.opacity = '0';
        target.style.pointerEvents = 'none';
        host.append(target);
      }
      const last = document.activeElement;
      target.focus(); target.select();
      try { copied = document.execCommand('copy'); } catch {}
      if (!manual) target.remove();
      if (copied) last?.focus();
      if (!copied && !manual && state.work?.item.type === 'prompt') {
        if (state.work.tab !== 'preview') { state.work.tab = 'preview'; renderWork(); }
        const pre = host.querySelector('pre');
        if (pre) { const r = document.createRange(); r.selectNodeContents(pre); getSelection()?.removeAllRanges(); getSelection()?.addRange(r); }
      }
    }
    const local = host.querySelector('.local-toast');
    const m = copied ? '已复制。' : '内容已选中，请手动复制。';
    if (local) local.textContent = m;
    else toast(m);
  }
  function downloadSample() {
    const {item,version} = state.work;
    const site = item.type === 'site';
    const text = site ? siteSource(item,version) : `# ${item.title} ${version}\n\n${item.desc}\n\n作品类型：${typeOf(item)}\n运行条件：${item.network}\n\n这是雅集设计原型中的说明样例，不是可安装的软件包。\n`;
    const href = URL.createObjectURL(new Blob([text],{type: site ? 'text/html;charset=utf-8' : 'text/markdown;charset=utf-8'}));
    const a = document.createElement('a');
    a.href = href;
    a.download = `${item.id}-${version}.${site ? 'html' : 'md'}`;
    dialog.work.append(a); a.click(); a.remove();
    setTimeout(() => URL.revokeObjectURL(href),5000);
  }
  function openPublish() {
    state.publish = {source:'file',title:'',repo:'',complete:false};
    renderPublish();
    dialog.publish.showModal();
  }
  function renderPublish(focus = false) {
    const {source,title,repo,complete} = state.publish;
    dialog.publish.innerHTML = complete
      ? `${dialogHead('publish','草稿已准备','此流程只在本地模拟。')}<div class="dialog-body draft-complete">${icon('check')}<strong>${escape(title)}</strong><p>下一步：核对预览、文件清单、版本与可见性。<br>没有发送任何文件或仓库请求。</p><button type="button" class="btn primary" data-action="close" data-dialog="publish">完成</button></div>`
      : `${dialogHead('publish','发布作品','上传自己的成果，或从 Git 导入已准备的版本。')}<form class="dialog-body" id="draft-form"><div class="publish-sources" role="group" aria-label="作品来源"><button type="button" class="btn ${source === 'file' ? 'soft' : ''}" data-action="draft-source" data-source="file" aria-pressed="${source === 'file'}">${icon('file',true)} 本地上传</button><button type="button" class="btn ${source === 'git' ? 'soft' : ''}" data-action="draft-source" data-source="git" aria-pressed="${source === 'git'}">${icon('git',true)} Git 导入</button></div><label class="fields">作品名称<input name="title" required maxlength="45" value="${escAttr(title)}" placeholder="例如：我的第一个交互报告"></label>${source === 'file' ? '<label class="fields">作品文件<input name="bundle" type="file" accept=".html,.zip,.pdf,.md,.txt,.png,.jpeg,.jpg,.webp" required></label>' : `<label class="fields">Git 克隆地址<input name="repo" type="url" placeholder="https://git.example.invalid/team/demo.git" required value="${escAttr(repo)}"></label><label class="fields">产物目录<input name="path" type="text" value="dist/" placeholder="例如 dist/"></label>`}<p class="helper">设计原型：不向雅集、Git 或第三方发送输入。此步骤不会对外发布。</p><p class="form-error" role="alert" hidden></p><div class="action-row end"><button type="button" class="btn" data-action="close" data-dialog="publish">取消</button><button type="submit" class="btn primary">准备草稿 ${icon('arrow',true)}</button></div></form>`;
    if (focus) dialog.publish.querySelector(complete ? '[data-action="close"].primary' : `[data-source="${source}"]`)?.focus();
  }
  function focusFromDataset(action, value, attr) {
    const candidates = [...app.querySelectorAll(`[data-action="${action}"]`)];
    const found = candidates.find(e => !attr || e.dataset[attr] === value);
    (found || candidates[0])?.focus({preventScroll:true});
  }
  function syncCardAction(action,item,selected) {
    document.querySelectorAll(`button[data-action="${action}"][data-id="${item.id}"]`).forEach(node => {
      node.setAttribute('aria-pressed',selected);
      if (action === 'like') node.querySelector('span').textContent = item.likes + Number(selected);
    });
  }
  document.addEventListener('click', e => {
    const target = e.target.closest('button');
    if (!target) return;
    if (target.dataset.style) { setDesign(target.dataset.style); return; }
    const {action,id,filter,tab,version,source,harness} = target.dataset;
    const item = byId(id);
    switch (action) {
      case 'home': case 'browse': case 'saved':
        state.mode = action === 'saved' ? 'saved' : 'browse'; state.filter = 'all';
        if (state.design === 'luminous') state.gallery.query = '';
        render();
        if (action === 'home') window.scrollTo(0,0);
        else document.getElementById('main').focus({preventScroll:true});
        break;
      case 'filter': case 'topic': case 'cat-filter':
        if (!(filter in types)) return;
        if (action === 'cat-filter') state.mode = 'browse';
        state.filter = filter;
        if (state.design === 'luminous') refreshGallery({animate:true}); else render();
        if (action === 'topic') {
          document.getElementById('discovery').scrollIntoView({block:'start'});
          focusFromDataset('filter',filter,'filter');
        } else focusFromDataset(action,filter,'filter');
        break;
      case 'gallery-browse': {
        const field = app.querySelector('#gallery-search');
        field?.focus({preventScroll:true});
        app.querySelector('#discovery')?.scrollIntoView({block:'start', behavior:reducedMotion.matches ? 'auto' : 'smooth'});
        break;
      }
      case 'gallery-clear': {
        const field = app.querySelector('#gallery-search');
        if (!field) break;
        field.value = ''; state.gallery.query = ''; refreshGallery(); field.focus();
        break;
      }
      case 'gallery-sort':
        if (['featured','latest'].includes(target.dataset.sort)) { state.sort = target.dataset.sort; refreshGallery({animate:true}); }
        break;
      case 'gallery-scene': setGalleryScene(Number(target.dataset.direction)); break;
      case 'search': openSearch(); break;
      case 'search-open': dialog.search.close(); openWork(item); break;
      case 'inspect':
        state.selected = id; render();
        if (matchMedia('(max-width: 700px)').matches) {
          const inspector = app.querySelector('.inspect'); inspector.focus({preventScroll:true});
          inspector.scrollIntoView({block:'start'});
        } else { focusFromDataset('inspect',id,'id'); }
        break;
      case 'work': openWork(item,false,undefined,target); break;
      case 'run': openWork(item,true,undefined,target); break;
      case 'start-frame': state.work.running = true; renderWork('#site-frame'); break;
      case 'toggle-full': toggleFull(); break;
      case 'work-tab': state.work.tab = tab; state.work.full = false; renderWork(`[data-tab="${tab}"]`); break;
      case 'version-choose': changeVersion(version,`[data-version="${version}"]`); break;
      case 'related':
        openWork(item,false,version); openInstall(); break;
      case 'install': openInstall(); break;
      case 'harness': state.install.harness = harness; renderInstall(true); break;
      case 'copy-install': {
        const field = dialog.install.querySelector('textarea'); copyText(field.value,dialog.install,field); break;
      }
      case 'copy-prompt': copyText(promptText,dialog.work); break;
      case 'download-sample': downloadSample(); break;
      case 'publish': openPublish(); break;
      case 'draft-source': {
        const data = new FormData(dialog.publish.querySelector('form'));
        state.publish.title = String(data.get('title') || '');
        state.publish.repo = String(data.get('repo') || state.publish.repo);
        state.publish.source = source; renderPublish(true); break;
      }
      case 'like': case 'save': {
        if (!item) break;
        const key = action === 'like' ? 'liked' : 'saved';
        const active = !state[key].has(id);
        if (active) state[key].add(id); else state[key].delete(id);
        localSet(key,state[key]);
        syncCardAction(action,item,active);
        if (action === 'save') {
          if (isSaved() || state.design === 'catalog') { render(); focusFromDataset('save',id,'id'); }
          toast(active ? `已收藏《${item.title}》` : `已取消收藏《${item.title}》`);
        }
        break;
      }
      case 'close': dialog[target.dataset.dialog]?.close(); break;
    }
  });
  document.addEventListener('input', e => {
    if (e.target.id === 'search-field') renderSearch(e.target.value);
    if (e.target.id === 'gallery-search') { state.gallery.query = e.target.value; refreshGallery(); }
  });
  document.addEventListener('change', e => {
    if (e.target.dataset.action === 'sort') { state.sort = e.target.value; render(); app.querySelector('[data-action="sort"]')?.focus({preventScroll:true}); }
    if (e.target.dataset.action === 'version-select') changeVersion(e.target.value,'[data-action="version-select"]');
  });
  document.addEventListener('submit', e => {
    if (e.target.id !== 'draft-form') return;
    e.preventDefault();
    const data = new FormData(e.target);
    const title = String(data.get('title') || '').trim();
    const repo = String(data.get('repo') || '');
    const error = e.target.querySelector('.form-error');
    if (!title || (state.publish.source === 'git' && !/^https:\/\//i.test(repo))) {
      error.textContent = !title ? '请输入非空的作品名称。' : '请填写 HTTPS 格式的 Git 克隆地址。';
      error.hidden = false;
      return;
    }
    state.publish.title = title;
    state.publish.complete = true;
    renderPublish(true);
  });
  document.addEventListener('keydown', e => {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k' && !Object.values(dialog).some(d => d.open)) { e.preventDefault(); openSearch(); }
    if (e.key === 'Enter' && e.target.id === 'search-field') dialog.search.querySelector('.search-item')?.click();
  });
  dialog.work.addEventListener('close', () => {
    if (!dialog.work.open) { dialog.work.replaceChildren(); state.work = null; }
  });
  window.addEventListener('hashchange', () => {
    const next = hashDesign();
    if (next && next !== state.design && !Object.values(dialog).some(d => d.open)) setDesign(next,false);
  });
  render();
})();
