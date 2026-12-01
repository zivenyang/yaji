import assert from 'node:assert/strict'
import test from 'node:test'
import { mapWorkCard } from '../src/lib/api-mapping.ts'
import { buildLegalDefaults, legalDefaultsForm } from '../src/lib/legal-defaults.ts'

test('legal defaults build a PATCH payload that only pre-fills new versions', () => {
  const defaults = buildLegalDefaults({
    licenseKind: 'spdx', spdxId: 'MIT', spdxName: 'MIT License', copyrightHolder: '林见', copyrightYears: '2026', copyrightNotice: '© 2026 林见',
  })
  assert.equal(defaults.license?.kind, 'spdx')
  assert.equal(defaults.license?.id, 'MIT')
  assert.equal(defaults.license?.name, 'MIT License')
  assert.equal(defaults.copyright?.holder, '林见')
  assert.equal(defaults.copyright?.years, '2026')
  assert.equal(defaults.copyright?.notice, '© 2026 林见')
})

test('an empty legal-defaults form is explicit rather than silently inventing a license', () => {
  const defaults = buildLegalDefaults({ licenseKind: 'unspecified', spdxId: '', spdxName: '', copyrightHolder: '', copyrightYears: '', copyrightNotice: '' })
  assert.equal(defaults.license?.kind, 'unspecified')
  assert.equal(defaults.copyright, null)
})

test('an empty SPDX id does not produce an invalid spdx defaults payload', () => {
  const defaults = buildLegalDefaults({ licenseKind: 'spdx', spdxId: '   ', spdxName: '', copyrightHolder: '', copyrightYears: '', copyrightNotice: '' })
  assert.equal(defaults.license?.kind, 'unspecified')
  assert.equal(defaults.license?.id, null)
})

test('the settings form seeds from the current work snapshot but does not touch historical versions', () => {
  const work = mapWorkCard({
    id: 'wk_1', title: '周报速写', kind: 'skill', visibility: 'public', owner: { id: 'usr_1', displayName: '林见' },
    license: { kind: 'spdx', id: 'MIT', name: 'MIT License', url: null, file: 'LICENSE', text: null },
    copyright: { holder: '林见', years: '2026', notice: '© 2026 林见', files: ['LICENSE'] },
  })
  const form = legalDefaultsForm(work)
  assert.equal(form.licenseKind, 'spdx')
  assert.equal(form.spdxId, 'MIT')
  assert.equal(form.copyrightHolder, '林见')
  assert.equal('versions' in form, false, 'the form is workspace defaults only; historical versions stay immutable')
})
