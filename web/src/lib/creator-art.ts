import { artUrl, type Exhibition } from './exhibition.ts'

// A panoramic print shared by the masthead, its picker and exported artwork.
const palettes = {
  pine: ['#7fb7af', '#f6dca5', '#ffe8ae', '#719489', '#3c7673', '#164f55', '#072e38', '#f9e3b1'],
  dusk: ['#91799e', '#ff9e71', '#ffdb82', '#c95f46', '#923e45', '#54293c', '#241b33', '#ffdb84'],
  tide: ['#498ac5', '#9adfe4', '#d2e9d1', '#65a3b7', '#1d7da1', '#12567c', '#112d50', '#ffd08c'],
  night: ['#1d2450', '#775c9c', '#b17d9b', '#694882', '#43346e', '#272456', '#0d173b', '#fff0d8'],
} as const

const prints = new Map<string, string>()
export function panorama(key: string) {
  const cached = prints.get(key)
  if (cached) return cached
  const [sky, haze, water, far, mid, near, ink, light] = Object.hasOwn(palettes, key)
    ? palettes[key as keyof typeof palettes]
    : palettes.pine
  let seed = key === 'dusk' ? 242 : key === 'tide' ? 555 : key === 'night' ? 126 : 19
  const noise = () => {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0
    return seed / 4294967296
  }
  const layers = (n: number, draw: (i: number) => string) => Array.from({ length: n }, (_, i) => draw(i)).join('')
  const ridge = (color: string, baseline: number, amplitude: number, phase: number) => {
    const line = layers(401, (i) => {
      const x = i * 4,
        y =
          baseline -
          amplitude *
            (Math.sin(x * 0.007 + phase) +
              0.4 * Math.sin(x * 0.016 + phase * 2) +
              0.11 * Math.cos(x * 0.044) +
              noise() * 0.09)
      return ` L${x} ${Math.round(y)}`
    })
    return `<path fill="${color}" d="M0 324${line} V325H0Z"/>`
  }
  const skyDetails =
    key === 'night'
      ? layers(
          120,
          () => `<circle cx="${Math.round(noise() * 1600)}" cy="${Math.round(noise() * 208)}" r="${noise() + 0.4}"/>`,
        )
      : layers(
          22,
          () =>
            `<ellipse opacity=".13" cx="${Math.round(noise() * 1600)}" cy="${Math.round(50 + noise() * 190)}" rx="${Math.round(30 + noise() * 160)}" ry="${noise() * 3 + 1}"/>`,
        )
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="1600" height="500" viewBox="0 0 1600 500">
    <defs>
      <linearGradient id="sky" x2="0" y2="1"><stop stop-color="${sky}"/><stop offset=".61" stop-color="${haze}"/><stop offset=".65" stop-color="${water}"/><stop offset="1" stop-color="${near}"/></linearGradient>
      <filter id="paper"><feTurbulence type="fractalNoise" baseFrequency=".63" numOctaves="3" stitchTiles="stitch"/></filter>
    </defs>
    <path fill="url(#sky)" d="M0 0H1600V500H0Z"/>
    <g fill="${light}">${skyDetails}<circle cx="1130" cy="185" r="86"/><circle cx="1130" cy="185" r="108" opacity=".14"/></g>
    ${ridge(far, 212, 41, 0.4)}${ridge(mid, 263, 39, 1.7)}${ridge(near, 301, 20, 3)}
    <path fill="${ink}" d="M0 110Q250 55 410 231T893 355L0 393ZM1600 210Q1450 260 1410 312L1310 342L1600 356Z"/>
    <g fill="${light}">${layers(85, (i) => `<rect x="${Math.round(1130 + (noise() - 0.55) * (60 + i * 2))}" y="${326 + i * 2}" width="${Math.ceil(noise() * 43 + 4)}" height="${Math.ceil(noise() * 3)}" opacity="${0.22 + 0.56 * noise()}"/>`)}</g>
    <g fill="${ink}" opacity=".35">${layers(75, () => `<rect x="${Math.round(noise() * 1600)}" y="${Math.round(330 + noise() * 160)}" width="${Math.round(noise() * 96 + 8)}" height="1.4"/>`)}</g>
    <g stroke="${ink}" stroke-width="3" fill="none" stroke-linecap="round">${layers(7, (i) => `<path transform="translate(${810 + i * 32} ${145 - Math.round(noise() * 60) + i * 3}) scale(${0.38 + noise() * 0.58})" d="M0 0q14 1 19 11q7 -11 21 -10"/>`)}</g>
    <g transform="translate(1240 371)"><path d="M-35 0H41L26 9H-24Z M1 0V-70H3V0" fill="${ink}"/><path d="M-2 -66L-30 -5H-2Z M6 -54V-5H31Z" fill="${light}"/><path d="M-29 15h55l-12 2h-30zm15 8h34l-6 2h-26z" fill="${ink}" opacity=".7"/></g>
    <path fill="${ink}" d="M0 362Q165 296 430 420T777 500H0ZM1600 365Q1460 363 1400 441L1260 500H1600Z"/>
    <rect width="1600" height="500" filter="url(#paper)" opacity=".14"/>
  </svg>`
  const src = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`
  prints.set(key, src)
  return src
}

export function bannerSource(id: string, data: Pick<Exhibition, 'banner' | 'revision'>) {
  return data.banner === 'custom' ? artUrl(id, 'banner', data.revision) : panorama(data.banner)
}
