import type { PublishVersionResult, VersionSummary } from './api-types.ts'
import type { Translate } from './i18n.ts'
import { fixedPackageRef } from './package-ref.ts'

/**
 * 发布成功的提示必须尊重 API 的真实 defaultVersionId：
 * 发布 1.0.0 时若默认仍是 2.0.0，不得说「已发布为默认版本 1.0.0」。
 */
export function publishSuccessMessage(
  t: Translate,
  version: Pick<VersionSummary, 'id' | 'semver' | 'prerelease'>,
  outcome: PublishVersionResult,
  versions: Pick<VersionSummary, 'id' | 'semver'>[],
  packageName?: string | null,
): string {
  const defaultId = outcome.defaultVersionId
  const stable = defaultId
    ? versions.find(item => item.id === defaultId)?.semver ?? defaultId
    : null
  let base: string
  if (version.prerelease) {
    base = stable
      ? t('studio.publishResult.prerelease', { version: version.semver, stable })
      : t('studio.publishResult.prereleaseOnly', { version: version.semver })
  } else if (defaultId === version.id) {
    base = t('studio.publishResult.stable', { version: version.semver })
  } else if (stable) {
    base = t('studio.publishResult.stableNotDefault', { version: version.semver, stable })
  } else {
    base = t('studio.publishResult.stableNoDefault', { version: version.semver })
  }
  const ref = packageName ? ` · ${t('studio.publishResult.ref', { ref: fixedPackageRef(packageName, version as VersionSummary) })}` : ''
  return base + ref
}
