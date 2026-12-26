import { lazy, Suspense } from 'react'

import { LazyConfigPage as ConfigPage, PatrolPage } from '../../features/app'
import { LazyDeliveriesPage as DeliveriesPage, LazySubscriptionsPage as SubscriptionsPage } from '../../features/bus'
import { LazyCallsPage as CallsPage, LazyEventsPage as EventsPage } from '../../features/events'
import { LazyInstructions as Instructions } from '../../features/prompts'
import { LazyRepoCard as RepoCard, LazyReposList as ReposList } from '../../features/repositories'
import {
  isConfigPage,
  isFeaturePath,
  isInstructionsPath,
  isSettingsPage,
  listPage,
  type ListPage,
} from '../../lib/hash'
import { useAnchor, usePanel } from '../../lib/route'
import { HeroStandIn } from '../../scene/hero'
import { PageSkeleton } from '../../ui/skeleton'
import { isBlockView } from '../patrol/feature-pages'
import { ownPage } from './route'

import type { ListDesk } from '../../ui/list-detail'

const FeaturePage = lazy(() => import('../patrol/feature').then(m => ({ default: m.FeaturePage })))
const RecordRoute = lazy(() => import('../patrol/record').then(m => ({ default: m.RecordRoute })))
const Critters = lazy(() => import('../team').then(m => ({ default: m.Critters })))
const Team = lazy(() => import('../team').then(m => ({ default: m.Team })))
const CrittersColumns = lazy(() => import('../critters-columns').then(m => ({ default: m.CrittersColumns })))
const DeskPlans = lazy(() => import('../plans').then(m => ({ default: m.DeskPlans })))
const PlansPage = lazy(() => import('../plans').then(m => ({ default: m.PlansPage })))
const PlansColumns = lazy(() => import('../plans-columns').then(m => ({ default: m.PlansColumns })))
const FeatureColumns = lazy(() => import('../feature-columns').then(m => ({ default: m.FeatureColumns })))
const FeaturePreview = lazy(() => import('../feature-columns').then(m => ({ default: m.FeaturePreview })))
const SettingsPage = lazy(() => import('../patrol/settings').then(m => ({ default: m.SettingsPage })))
const SettingsColumns = lazy(() => import('../settings-columns').then(m => ({ default: m.SettingsColumns })))
const SettingsPreview = lazy(() => import('../settings-columns').then(m => ({ default: m.SettingsPreview })))
const ConfigColumns = lazy(() => import('../config-columns').then(m => ({ default: m.ConfigColumns })))
const ConfigPreview = lazy(() => import('../config-columns').then(m => ({ default: m.ConfigPreview })))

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

// The columns Bridge draws under Patrol's hero in place of the desk; the Config page's address with an anchor, which the
// desk would drop, is one of them.
function pathOf(view: string | undefined, rest: string[], anchor: string) {
  if (view === 'config') return <ConfigColumns route={rest} />
  if (anchor && isConfigPage(['patrol', view ?? '', ...rest])) return <ConfigColumns route={[]} />
  if (view === 'critters') return <CrittersColumns route={rest} />
  if (view === 'plans') return <PlansColumns route={rest} />
  if (view === 'settings') return <SettingsColumns route={rest} />
  return featurePath(view, rest) ? <FeatureColumns key={rest[0]} route={rest} /> : undefined
}

// The list of a row of the desk's activity view; `part` is the member or the filter its address names.
function listOf(page: ListPage, desk: ListDesk, part?: string) {
  if (page === 'deliveries') return <DeliveriesPage key={part ?? ''} member={part} desk={desk} />
  if (page === 'subscriptions') return <SubscriptionsPage desk={desk} />
  return page === 'events' ? <EventsPage desk={desk} /> : <CallsPage query={part} desk={desk} />
}

function Section({ view, rest, ...find }: Find & { view?: string; rest: string[] }) {
  const panel = usePanel()
  const anchor = useAnchor()
  if (view === 'record' && rest[0] && rest[1])
    return <RecordRoute key={rest[0] + '/' + rest[1]} table={rest[0]} id={rest[1]} />
  const route = ['patrol', view ?? '', ...rest]
  const deskPage = isInstructionsPath(route) || isSettingsPage(route) || isConfigPage(route) || !!listPage(route)
  const onDesk = !panel && (isBlockView(view) || deskPage)
  if (view === 'feature' && rest[0] && !onDesk && (panel || !featurePath(view, rest)))
    return <FeaturePages name={rest[0]} page={rest[1]} rest={rest.slice(2)} />
  if (view === 'critters' && panel)
    return rest[0] ? <Team key={rest[0]} role={rest[0]} part={rest[1]} file={rest[2]} /> : <Critters />
  if (view === 'plans' && panel) return <PlansPage key={rest.join('/')} agent={rest[0]} slug={rest[1]} />
  return (
    <PatrolPage
      view={isBlockView(view) && !onDesk ? view : undefined}
      critters={<Critters desk />}
      plans={<DeskPlans />}
      settings={<SettingsPreview />}
      config={<ConfigPreview />}
      feature={(name, wide) => <FeaturePreview key={name} name={name} wide={wide} />}
      list={(page, desk) => listOf(page, desk, listPage(route) === page ? rest[2] : undefined)}
      path={pathOf(view, rest, anchor)}
      {...find}
    />
  )
}

// Patrol, its Critters page, a feature and the pages it owns.
export function PatrolSection({ view, rest = [], ...find }: Props) {
  const panel = usePanel()
  const member = view === 'critters' && (!panel || (!!rest[0] && rest[1] !== 'security'))
  const columns = !panel && (view === 'plans' || view === 'settings' || view === 'config')
  return (
    <Suspense
      fallback={
        <>
          {(member || columns || (!panel && featurePath(view, rest))) && <HeroStandIn />}
          <PageSkeleton />
        </>
      }
    >
      <Section view={view} rest={rest} {...find} />
    </Suspense>
  )
}
