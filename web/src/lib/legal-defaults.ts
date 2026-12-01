import type { LegalDefaults, LicenseKind, WorkCard } from './api-types.ts'
import { sanitizeCopyright } from './legal-display.ts'

export type LegalDefaultsForm = {
  licenseKind: 'spdx' | 'all-rights-reserved' | 'unspecified'
  spdxId: string
  spdxName: string
  copyrightHolder: string
  copyrightYears: string
  copyrightNotice: string
}

/** 作品级默认值只预填新版本；这里只生成 PATCH 载荷，不触碰版本快照。 */
export function buildLegalDefaults(form: LegalDefaultsForm): LegalDefaults {
  const kind = form.licenseKind === 'spdx' && !form.spdxId.trim() ? 'unspecified' : form.licenseKind
  const license = form.licenseKind === 'spdx' && form.spdxId.trim()
    ? {
        kind: 'spdx' as LicenseKind,
        id: form.spdxId.trim(),
        name: form.spdxName.trim(),
        url: null,
        file: null,
        text: null,
      }
    : {
        kind: kind as LicenseKind,
        id: null,
        name: '',
        url: null,
        file: null,
        text: null,
      }
  const holder = form.copyrightHolder.trim()
  const years = form.copyrightYears.trim()
  const notice = form.copyrightNotice.trim()
  return {
    license,
    copyright: holder || years || notice ? { holder, years, notice, files: [] } : null,
  }
}

export function legalDefaultsForm(work: Pick<WorkCard, 'license' | 'copyright'>): LegalDefaultsForm {
  const license = work.license
  const supported = license?.kind === 'spdx' || license?.kind === 'all-rights-reserved' || license?.kind === 'unspecified'
  const copyright = sanitizeCopyright(work.copyright)
  return {
    licenseKind: supported ? license.kind as LegalDefaultsForm['licenseKind'] : 'unspecified',
    spdxId: license?.kind === 'spdx' ? license.id ?? '' : '',
    spdxName: license?.kind === 'spdx' ? license.name : '',
    copyrightHolder: copyright?.holder ?? '',
    copyrightYears: copyright?.years ?? '',
    copyrightNotice: copyright?.notice ?? '',
  }
}
