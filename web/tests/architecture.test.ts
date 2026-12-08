// 架构守卫：前端分层只允许单向依赖。
//
//   lib        → 无 UI 依赖；不得依赖 components/features
//   components → 通用展示组件；不得依赖 features
//   components/ui → 基础组件；只依赖 lib 与同目录
//   features   → 页面/交互组合；可依赖 lib/components
//
// 该测试只扫描 import 说明符，不替代类型检查；目的是阻止分层回退。
import assert from 'node:assert/strict'
import test from 'node:test'
import { readdirSync, readFileSync } from 'node:fs'
import { dirname, join, relative, sep } from 'node:path'
import { fileURLToPath } from 'node:url'

const SRC = join(dirname(fileURLToPath(import.meta.url)), '..', 'src')

type Rule = {
  name: string
  applies: (rel: string) => boolean
  forbidden: RegExp[]
}

const rules: Rule[] = [
  {
    name: 'lib 不得依赖 UI/features',
    applies: rel => rel.startsWith('lib/'),
    forbidden: [/^@\/components\//, /^@\/features\//],
  },
  {
    name: 'components 不得依赖 features',
    applies: rel => rel.startsWith('components/'),
    forbidden: [/^@\/features\//],
  },
  {
    name: 'components/ui 只依赖 lib 与同目录',
    applies: rel => rel.startsWith('components/ui/'),
    forbidden: [/^@\/features\//, /^@\/components\/(?!ui\/)/],
  },
]

function sourceFiles(dir: string): string[] {
  const out: string[] = []
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name)
    if (entry.isDirectory()) {
      out.push(...sourceFiles(path))
      continue
    }
    if (entry.name.endsWith('.ts') || entry.name.endsWith('.tsx')) out.push(path)
  }
  return out
}

function importSpecifiers(text: string): string[] {
  const out: string[] = []
  const re = /(?:from\s+|import\s*\()['"]([^'"]+)['"]/g
  for (const match of text.matchAll(re)) out.push(match[1])
  return out
}

test('前端目录分层只允许单向依赖', () => {
  const violations: string[] = []
  for (const file of sourceFiles(SRC)) {
    const rel = relative(SRC, file).split(sep).join('/')
    const text = readFileSync(file, 'utf8')
    for (const spec of importSpecifiers(text)) {
      for (const rule of rules) {
        if (!rule.applies(rel)) continue
        if (rule.forbidden.some(pattern => pattern.test(spec))) {
          violations.push(`${rel} → ${spec}（${rule.name}）`)
        }
      }
    }
  }
  assert.deepEqual(violations, [], `发现反向依赖：\n${violations.join('\n')}`)
})
