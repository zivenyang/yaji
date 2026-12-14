// The offline review and gallery use the same print. Only the seed is derived
// from the title. User text, URLs and the package never enter the SVG markup.
function seedFor(text) {
  let seed = 2166136261
  for (const c of text.normalize('NFC').trim()) seed = Math.imul(seed ^ c.codePointAt(0), 16777619)
  return seed >>> 0
}

function generator(seed) {
  return max => {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0
    return Math.floor(seed / 4294967296 * max)
  }
}

const repeat = (n, draw) => Array.from({ length: n }, (_, i) => draw(i)).join('')
const rect = (x,y,w,h,c,r = 0) => `<rect x="${x}" y="${y}" width="${w}" height="${h}" fill="${c}" rx="${r}"/>`
const dot = (x,y,r,c) => `<circle cx="${x}" cy="${y}" r="${r}" fill="${c}"/>`
const shape = (path, color) => `<path d="${path}" fill="${color}"/>`
const line = (path,color,width = 1) => `<path d="${path}" fill="none" stroke="${color}" stroke-width="${width}"/>`
const group = (transform, body) => `<g transform="${transform}">${body}</g>`
const gradient = (id, colors, direction='x2="0" y2="1"') => `<linearGradient id="${id}" ${direction}>${colors.map((c,i) => `<stop offset="${i/(colors.length-1)}" stop-color="${c}"/>`).join('')}</linearGradient>`
const paper = '#fff3d7'
const night = '#172741'
const shadow = body => `<g filter="url(#shade)">${body}</g>`
const birds = (x,y) => group(`translate(${x} ${y})`, line('M0 9q10 -2 15 5q6 -12 18 -12 M46 18q6 0 11 4q5 -7 15 -8 M29 37q7 -1 12 4q5 -8 16 -8', '#293034', 2.5))

// A folded travel journal with a panoramic two-page illustration.
function journal(random) {
  const [wall, sea, mountain, sun] = [
    ['#54b6ad','#185e73','#123647','#ff643a'], ['#f8b042','#ce4333','#652a3e','#dc3a24'],
    ['#617bd1','#364b97','#18274d','#fc714c'], ['#b7c472','#498771','#24443e','#fc6039'],
  ][random(4)]
  const spread = 'M-276 -151Q-132 -200 0 -139Q126 -198 276 -153V155Q130 109 0 166Q-132 109 -276 155Z'
  const page = `<clipPath id="book">${shape(spread,paper)}</clipPath>
    <g clip-path="url(#book)">
    ${rect(-290,-200,580,400,paper)}
    ${dot(106+random(64),-46,71,sun)}
    ${shape('M-285 13L-188 -85L-107 11L-72 -14L54 61L146 -9L206 20L281 -32V207H-285Z',sea)}
    ${shape('M-285 -51L-223 -19L-168 -37L-38 51L12 73L75 61L218 16L282 -78V193H-285Z',mountain)}
    ${shape('M-120 200Q112 99 -2 80T49 33Q-16 56 34 66T164 140L141 200Z',paper)}
    ${birds(-99,-117)}
    ${rect(-64,-180,128,390,'url(#fold)')}
    ${line('M0 -157V184','#301c1a66',2)}</g>`
  return gradient('base',[wall,sea],'x2="1" y2="0.85"') + rect(0,0,900,540,'url(#base)') +
    shape('M-40 30L590 0L84 554H-40Z','#ffffff1c') +
    gradient('fold',['#ffffff00','#311d1254','#ffffff17','#ffffff00'],'x2="1" y2="0"') +
    group(`translate(485 259) rotate(${-17+random(11)})`,shadow(group('translate(0 16) scale(1.04 1.05)',shape(spread,mountain))) +
      repeat(6,i => group(`translate(0 ${14-i*2}) scale(1.015 1)`,shape(spread,i%2 ? '#c3ac8a' : '#ffe9bd'))) + page + shape('M25 136l23 -7v70l-12 -10l-11 14Z',sun))
}

// Evening commute. Most of the skyline is silhouette at thumbnail scale.
function city(random) {
  const [sky,haze,light,far,dark,car] = [
    ['#243263','#b56599','#ffca83','#885f92','#262449','#f47548'],
    ['#212346','#8754a0','#ffb66d','#743f85','#191937','#ff866b'],
    ['#315399','#d38d87','#ffda8b','#a67683','#212542','#ea503a'],
    ['#214d67','#6faaa4','#ffd995','#47838a','#102a42','#ee7752'],
  ][random(4)]
  const skyline = (count, level, color) => repeat(count, i => {
    const x = Math.round(i*900/count), y = level + random(105), w = Math.ceil(900/count)+2
    return rect(x,y,w,540-y,color) + rect(x+6,y-8,w/2,10,color) + (random(3) ? '' : rect(x+8,y-45,2,45,color))
  })
  const x = 240+random(264)
  const tram = rect(-8,-12,285,98,dark,10) + rect(0,-4,270,80,car,5) + rect(0,2,270,46,'#ffeec3') +
    repeat(8,i => rect(6+i*33,8,26,35,'url(#glass)',2)) + rect(0,51,270,5,'#ffe3a2') +
    rect(34,-19,114,8,dark) + line('M174 -12L147 -34L173 -54H196',dark,4) + dot(267,64,5,'#fff6cb')
  return gradient('sky',[sky,haze,light,car]) + rect(0,0,900,540,'url(#sky)') +
    repeat(43,()=>dot(random(900),random(219),random(2)+1,'#fff2d8aa')) + dot(534+random(166),173,115,'#ffdb94') +
    repeat(6,()=>rect(random(900)-100,110+random(120),80+random(210),1+random(5),'#ffdec682',3)) +
    skyline(24,201,far) + skyline(16,243,dark) +
    gradient('glass',[dark,'#6b454d','#fcaf68']) +
    group('rotate(-6 450 270)',line('M-100 130Q351 197 1000 112',dark,3)+line('M-100 178H1000',dark,2) +
      repeat(4,i=>rect(i*312+26,102,7,251,dark)+rect(i*312+14,119,62,5,dark)) +
      group(`translate(${x} 232)`,tram) + rect(-100,321,1100,30,dark) + rect(-100,361,1100,5,dark) +
      repeat(7,i=>shape(`M${i*152-80} 350h84l-25 23v220h-34V373Z`,dark))) +
    repeat(38,()=>rect(random(900),365+random(169),4+random(5),4,'#ffc680ae'))
}

function spectrum(random) {
  const start = random(360), offset = -105 + random(30)
  const swatches = repeat(13, i => {
    const hue = (start+25*i)%360
    const chip = rect(-49,-288,98,340,paper,10) + repeat(4,j=>rect(-41,-278+55*j,82,53,`hsl(${hue},86%,${79-j*14}%)`,1)) +
      rect(-40,-52,35,4,'#364049') + rect(-40,-43,21,2,'#827865')
    return group(`rotate(${offset+i*15})`,rect(-41,-285,100,351,'#27182f44',10)+chip)
  })
  return gradient('wall',['#263049','#524982','#ae6e96'],'x2="1" y2="0.65"') + rect(0,0,900,540,'url(#wall)') +
    dot(555,291,357,'#fff0db17') + group(`translate(${448+random(94)} 348)`,shadow(swatches) + dot(0,0,25,night)+dot(0,0,21,'#d29c57')+dot(-3,-5,13,'#ffecad'))
}

function letters(random) {
  const [wall,shade,sun] = [['#4845a6','#21155a','#ff9282'],['#ee6750','#9b2041','#ffd372'],['#129998','#075266','#ffd68b'],['#e89433','#c04c38','#fff3b7']][random(4)]
  const angle = random(29)-16
  const plane = shape('M-256 -60L260 -138L-93 38Z',paper) + shape('M-93 38L260 -138L-51 142Z','#d9aa89') +
    shape('M-51 142L-37 57L260 -138Z','#8e5c57') + shape('M-37 57L260 -138L136 139Z','url(#wing)')
  return gradient('wall',[wall,shade],'x2="0.6" y2="1"') + rect(0,0,900,540,'url(#wall)') +
    dot(610,212,169,sun) + repeat(13,i=>rect(200+random(480),126+i*13,random(430)+80,1+random(3),'#fff1dc44')) +
    `<g stroke-dasharray="10 12">${line('M-45 369C141 376 223 267 142 248S68 406 409 261',paper,4)}</g>` +
    gradient('wing',['#fffdf2','#ffe0ac'],'x2="0" y2="1"') + group(`translate(${450+random(70)} 234) rotate(${angle})`,shadow(plane))
}

function landscape(random, mode) {
  const [sky,mist,mid,ink] = [
    ['#65a7bf','#ffe8ab','#477c72','#0d3543'],['#5e72a6','#ffc09f','#695d8d','#161b44'],
    ['#599d9a','#ffedbc','#2a776c','#113536'],['#348aae','#fff3cc','#286d91','#102c50'],
  ][random(4)]
  const x = random(260)+370
  let result = gradient('sky',[sky,mist,mid]) + rect(0,0,900,540,'url(#sky)') + dot(x,166,92,paper) + birds(x-236,81)
  if (mode === 'tide') {
    result += rect(0,236,900,306,ink) + repeat(14,i=>rect(x-random(101),239+i*9,75+random(66),3,paper))
    result += group(`translate(${x+110} 141)`, shape('M0 0L-91 125H0Z M7 24V125H46Z',paper) + shape('M-101 130h162l-24 18H-79Z',ink))
    return result + repeat(7,i=>shape(`M-50 ${316+i*34}q130 -54 245 -15t223 0t230 0t300 0v60H-50Z`,[sky,mid,ink][i%3]))
  }
  const peak = x+84
  result += shape(`M-10 294L113 176L196 231L301 125L435 240L${peak} 56L896 210L960 570H-10Z`,mid)
  result += shape(`M${peak} 56l182 90l-92 -26l-11 14l-59 -26l-68 61l14 -37l-78 51Z`,paper)
  result += shape('M0 148L125 260L191 218L321 318L500 268L716 161L801 195L900 121V546H0Z',ink)
  result += repeat(3,i=>shape(`M0 ${256+i*50}q380 ${142-i*42} 666 -21L900 285V540H0Z`,[mid,sky,ink][i]))
  if (mode === 'mapkit') {
    result += line('M189 542C673 404 309 403 510 324S470 281 614 246',paper,10)
    result += group('translate(614 243)',shadow(shape('M0 0Q-62 -69 -62 -101a62 62 0 1 1 124 0Q62 -69 0 0Z','#fc633b')+dot(0,-100,25,paper)))
  }
  const pine = shape('M-2 0V-22H-28L-14 -49H-23L-10 -72H-15L0 -111L16 -72H10L23 -49H15L30 -22H3V0Z',ink)
  return result + repeat(36,i=> group(`translate(${i*27} ${414+random(45)}) scale(${(75+random(145))/100})`,pine))
}

function stationery(random, mode) {
  const [wall, pastel, ink] = [['#56929c','#a8ddd1','#095261'],['#e69352','#ffcd78','#963046'],['#bd8ccb','#edbdc4','#69398d'],['#6d9fce','#b7e4f5','#274784']][random(4)]
  const back = gradient('wall',[pastel,wall],'x2=".9" y2="1"')+rect(0,0,900,540,'url(#wall)')
  const sheets = repeat(3,i=>group(`rotate(${-9+i*7} 440 300)`,shadow(rect(226,90+i*15,442,323,i===2?paper:['#ef9470',ink][i],9))))
  if (mode === 'files') return back + group(`rotate(${random(10)-9} 450 270)`, shadow(shape('M185 412V95Q185 73 205 73H366L410 118H686Q708 118 708 141V412Z',ink)) +
    sheets + shadow(shape('M184 443L240 194Q244 177 263 177H742Q761 177 756 194L699 446Z','#ffbb4a')) + rect(300,227,167,59,paper,4) + rect(318,243,93,6,ink)+rect(318,257,124,5,ink))
  const lists = repeat(4, i=> group(`translate(280 ${163+i*60})`, rect(0,0,24,24,pastel,5)+
    (i<3 ? line('M4 8L13 19L30 -4',ink,6):'')+rect(52,8,173+random(100),8,i===0?ink:'#bba98d',3)))
  return back + group('translate(0 -35) rotate(-10 450 270)',sheets + group('rotate(5 440 300)',lists)+
    group(`translate(${540+random(70)} 305) rotate(-44)`,shadow(rect(0,-210,27,227,'#ef8f35',3)+rect(0,-201,9,218,'#fcbd48')+rect(0,-221,27,30,'#ea6d68',6)+rect(0,-198,27,18,ink)+shape('M0 17H27L13 57Z','#ffd490')+shape('M8 42H18L13 57Z',ink))))
}

function network(random) {
  const hue = random(75)+168
  return gradient('net',['#111331',`hsl(${hue},62%,28%)`,'#111331'],'x2="1" y2="1"') + rect(0,0,900,540,'url(#net)') +
    repeat(87,()=>dot(random(900),random(540),1+random(2),'#cdf6ff77')) +
    group(`translate(${475+random(96)} 260) rotate(${random(40)-20})`,repeat(23, i=>{
      const a = i*7
      return group(`rotate(${a})`, `<ellipse rx="${154+random(119)}" ry="${108+random(56)}" stroke="hsl(${hue+i*4},85%,73%)" stroke-width="2" fill="none" opacity=".55"/>`+dot(160+random(86),0,random(6)+3,paper))
    }) + dot(0,0,90,'#9df6e333') + dot(0,0,66,'#96ffff4d')+dot(0,0,39,'#a7ffe5')+dot(-5,-5,32,'#faffff'))
}

// A title-only or not-yet-classified work gets a stable, type-aware design.
const kinds = { skill:'notes', prompt:'letters', doc:'atlas', plugin:'spectrum', bundle:'files', mcp:'connector', site:'ridge' }
const templates = {
  atlas:journal, city, letters, spectrum, notes:stationery, files:stationery,
  ridge:landscape, mapkit:landscape, tide:landscape, connector:network,
}

/** @param {string | null | undefined} key @param {string} title @param {string | null} kind */
export function coverArt(key, title, kind) {
  const seed = seedFor(title)
  const names = Object.keys(templates)
  const family = key && Object.hasOwn(templates, key) ? key : kind && Object.hasOwn(kinds, kind) ? kinds[kind] : names[seed % names.length]
  const draw = templates[family]
  const scene = draw(generator(seed),family)
  return `<svg xmlns="http://www.w3.org/2000/svg" width="900" height="540" viewBox="0 0 900 540">
    <defs><filter id="shade" x="-35%" y="-35%" width="170%" height="200%"><feDropShadow dx="3" dy="15" stdDeviation="12" flood-color="#22142a" flood-opacity=".38"/></filter>
    <filter id="grain"><feTurbulence type="fractalNoise" baseFrequency=".68" numOctaves="2" stitchTiles="stitch"/></filter></defs>
    ${scene}<rect width="900" height="540" filter="url(#grain)" opacity=".17" style="mix-blend-mode:soft-light"/></svg>`
}
