import { getRouteApi, Link } from '@tanstack/react-router'
import type { ReactNode } from 'react'
import { ErrorBlock, LoadingBlock } from '@/components/async-state'
import { NoResults } from '@/components/review-ui'
import { Button } from '@/components/ui/button'
import { api, ApiError } from '@/lib/api'
import { selectFixedVersion } from '@/lib/api-mapping'
import { useAuth } from '@/lib/auth'
import { useI18n } from '@/lib/i18n-context'
import { versionStatusText } from '@/lib/labels'
import { useApiQuery } from '@/lib/use-api'
import { TicketFrame } from './preview-sample'

const previewRoute = getRouteApi('/preview/$workId')

function FullScreenState({ children }: { children: ReactNode }) {
  return <div className="grid h-dvh w-full place-items-center overflow-auto bg-background p-6">{children}</div>
}

export function ImmersivePreviewRoute() {
  const { workId } = previewRoute.useParams()
  const { version: requested } = previewRoute.useSearch()
  const { user, openLogin } = useAuth()
  const { t } = useI18n()
  const query = useApiQuery(['preview-work', workId, requested, user?.id ?? 'guest'], async () => {
    if (requested !== undefined && requested.trim() === '')
      throw new ApiError(400, 'invalid_version_query', t('preview.immersive.invalidQuery'))
    return api.getWork(workId, requested || undefined)
  })
  const view = query.data
  const selected = view ? selectFixedVersion(view, requested) : null

  let content: ReactNode
  if (query.loading)
    content = (
      <FullScreenState>
        <LoadingBlock label={t('preview.immersive.loading')} />
      </FullScreenState>
    )
  else if (query.error) {
    if (query.error.code === 'version_not_found' || query.error.code === 'invalid_version_query')
      content = (
        <FullScreenState>
          <div className="w-full max-w-md">
            <NoResults
              title={t('preview.immersive.versionMissing.title')}
              detail={t('preview.immersive.versionMissing.detail')}
            />
          </div>
        </FullScreenState>
      )
    else
      content = (
        <FullScreenState>
          <div className="grid w-full max-w-md gap-3">
            <ErrorBlock error={query.error} title={t('preview.immersive.failed')} onRetry={query.reload} />
            {query.error.status === 401 ? (
              <Button type="button" className="justify-self-start" onClick={openLogin}>
                {t('common.login')}
              </Button>
            ) : null}
            <Button asChild variant="ghost" size="sm" className="justify-self-start">
              <Link to="/">{t('preview.immersive.back')}</Link>
            </Button>
          </div>
        </FullScreenState>
      )
  } else if (!view)
    content = (
      <FullScreenState>
        <LoadingBlock label={t('preview.immersive.loading')} />
      </FullScreenState>
    )
  else if (!selected?.version)
    content = (
      <FullScreenState>
        <div className="grid w-full max-w-md gap-3">
          <NoResults
            title={requested ? t('preview.immersive.versionMissing.title') : t('preview.immersive.noRecommended.title')}
            detail={t('preview.immersive.noVersionDetail')}
          />
          <Button asChild variant="ghost" size="sm" className="justify-self-start">
            <Link to="/works/$workId" params={{ workId: view.work.id }}>
              {t('preview.immersive.workDetail')}
            </Link>
          </Button>
        </div>
      </FullScreenState>
    )
  else if (selected.version.status !== 'published')
    content = (
      <FullScreenState>
        <div className="grid w-full max-w-md gap-3">
          <NoResults
            title={t('preview.immersive.unpublished.title')}
            detail={t('preview.immersive.unpublished.detail', {
              status: versionStatusText(t, selected.version.status),
            })}
          />
          <Button asChild variant="ghost" size="sm" className="justify-self-start">
            <Link to="/works/$workId" params={{ workId: view.work.id }} search={{ version: selected.version.id }}>
              {t('preview.immersive.workDetail')}
            </Link>
          </Button>
        </div>
      </FullScreenState>
    )
  else if (!selected.version.preview || selected.version.preview.kind !== 'web' || !selected.version.preview.entryPath)
    content = (
      <FullScreenState>
        <div className="grid w-full max-w-md gap-3">
          <NoResults title={t('preview.immersive.noEntry.title')} detail={t('preview.immersive.noEntry.detail')} />
          <Button asChild variant="ghost" size="sm" className="justify-self-start">
            <Link to="/works/$workId" params={{ workId: view.work.id }} search={{ version: selected.version.id }}>
              {t('preview.immersive.workDetail')}
            </Link>
          </Button>
        </div>
      </FullScreenState>
    )
  else content = <TicketFrame work={view.work} version={selected.version} immersive />

  return <div className="h-dvh w-full overflow-hidden bg-background">{content}</div>
}
