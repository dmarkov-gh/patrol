import { lazy, Suspense } from 'react'

import { LazyConfigPage as ConfigPage, PatrolPage } from '../../features/app'
import { LazyDeliveriesPage as DeliveriesPage, LazySubscriptionsPage as SubscriptionsPage } from '../../features/bus'
import { LazyCallsPage as CallsPage, LazyEventsPage as EventsPage } from '../../features/events'
import { LazyInstructions as Instructions } from '../../features/prompts'
import { LazyRepoCard as RepoCard, LazyReposList as ReposList } from '../../features/repositories'
import { isFeaturePath } from '../../lib/hash'
import { usePanel } from '../../lib/route'
import { HeroStandIn } from '../../scene/hero'
import { PageSkeleton } from '../../ui/skeleton'
import { isBlockView } from '../patrol/feature-pages'
import { ownPage } from './route'

const FeaturePage = lazy(() => import('../patrol/feature').then(m => ({ default: m.FeaturePage })))
const RecordRoute = lazy(() => import('../patrol/record').then(m => ({ default: m.RecordRoute })))
const Critters = lazy(() => import('../team').then(m => ({ default: m.Critters })))
const Team = lazy(() => import('../team').then(m => ({ default: m.Team })))
const CrittersColumns = lazy(() => import('../critters-columns').then(m => ({ default: m.CrittersColumns })))
const FeatureColumns = lazy(() => import('../feature-columns').then(m => ({ default: m.FeatureColumns })))
const SettingsPage = lazy(() => import('../patrol/settings').then(m => ({ default: m.SettingsPage })))

type Find = { q: string; setQ: (q: string) => void } // the find text of Patrol's desk
type Props = Find & { view?: string; rest?: string[] }

function FeaturePages({ name, page, rest }: { name: string; page?: string; rest: string[] }) {
  if (page === 'record' && rest[0] && rest[1])
    return <RecordRoute key={rest[0] + '/' + rest[1]} owner={name} table={rest[0]} id={rest[1]} />
  if (!ownPage(name, page)) return <FeaturePage key={name} name={name} />
  if (page === 'config') return <ConfigPage />
  if (page === 'settings') return <SettingsPage />
  if (page === 'instructions') return <Instructions />
  if (page === 'deliveries') return <DeliveriesPage key={rest[0] ?? ''} member={rest[0]} />
  if (page === 'subscriptions') return <SubscriptionsPage />
  if (page === 'events') return <EventsPage />
  if (page === 'calls') return <CallsPage query={rest[0]} />
  return rest.length ? <RepoCard key={rest.join('/')} repo={rest.join('/')} /> : <ReposList />
}

const featurePath = (view: string | undefined, rest: string[]) => isFeaturePath(['patrol', view ?? '', ...rest])

// The columns Bridge draws under Patrol's hero in place of the desk.
function pathOf(view: string | undefined, rest: string[]) {
  if (view === 'critters') return <CrittersColumns route={rest} />
  return featurePath(view, rest) ? <FeatureColumns key={rest[0]} route={rest} /> : undefined
}

function Section({ view, rest, ...find }: Find & { view?: string; rest: string[] }) {
  const panel = usePanel()
  if (view === 'record' && rest[0] && rest[1])
    return <RecordRoute key={rest[0] + '/' + rest[1]} table={rest[0]} id={rest[1]} />
  if (view === 'feature' && rest[0] && (panel || !featurePath(view, rest)))
    return <FeaturePages name={rest[0]} page={rest[1]} rest={rest.slice(2)} />
  if (view === 'critters' && panel)
    return rest[0] ? <Team key={rest[0]} role={rest[0]} part={rest[1]} file={rest[2]} /> : <Critters />
  return (
    <PatrolPage
      view={isBlockView(view) ? view : undefined}
      critters={<Critters desk />}
      path={pathOf(view, rest)}
      {...find}
    />
  )
}

// Patrol, its Critters page, a feature and the pages it owns.
export function PatrolSection({ view, rest = [], ...find }: Props) {
  const panel = usePanel()
  const member = view === 'critters' && (!panel || (!!rest[0] && rest[1] !== 'security'))
  return (
    <Suspense
      fallback={
        <>
          {(member || (!panel && featurePath(view, rest))) && <HeroStandIn />}
          <PageSkeleton />
        </>
      }
    >
      <Section view={view} rest={rest} {...find} />
    </Suspense>
  )
}
