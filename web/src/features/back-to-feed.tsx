import { Link, useRouter, useRouterState } from '@tanstack/react-router'
import { ArrowLeft } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useI18n } from '@/lib/i18n-context'

export function BackToFeed() {
  const { t } = useI18n()
  const router = useRouter()
  const fromExhibition = useRouterState({
    select: (state) => 'yajiExhibition' in state.location.state && state.location.state.yajiExhibition === true,
  })
  const fromInbox = useRouterState({
    select: (state) => 'yajiInbox' in state.location.state && state.location.state.yajiInbox === true,
  })
  const fromFeed = useRouterState({
    select: (state) => 'yajiFromFeed' in state.location.state && state.location.state.yajiFromFeed === true,
  })
  const fromImpact = useRouterState({
    select: (state) => 'yajiImpact' in state.location.state && state.location.state.yajiImpact === true,
  })
  const fromWork = useRouterState({
    select: (state) => 'yajiRelated' in state.location.state && state.location.state.yajiRelated === true,
  })
  const label = t(
    fromExhibition
      ? 'exhibit.back'
      : fromInbox
        ? 'notifications.back'
        : fromWork
          ? 'experience.return'
          : fromImpact
            ? 'impact.back'
            : 'detail.backToFeed',
  )
  return (
    <Button asChild variant="ghost" size="sm" className="rounded-full bg-secondary px-3.5 max-[370px]:px-2.5">
      <Link
        data-back-to-feed=""
        aria-label={label}
        to="/"
        search={{}}
        onClick={(event) => {
          if (
            (fromFeed || fromWork || fromImpact || fromInbox || fromExhibition) &&
            router.history.canGoBack() &&
            event.button === 0 &&
            !event.metaKey &&
            !event.ctrlKey &&
            !event.altKey &&
            !event.shiftKey
          ) {
            event.preventDefault()
            router.history.back()
          }
        }}
      >
        <ArrowLeft data-icon="inline-start" aria-hidden="true" />
        <span className="max-[370px]:sr-only">{label}</span>
      </Link>
    </Button>
  )
}
