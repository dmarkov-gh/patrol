import { lazy, Suspense } from 'react'

import { LazyConfigPage as ConfigPage, PatrolPage } from '../../features/app'
import { LazyDeliveriesPage as DeliveriesPage, LazySubscriptionsPage as SubscriptionsPage } from '../../features/bus'
import { LazyEventsPage as EventsPage } from '../../features/events'
import { LazyInstructions as Instructions } from '../../features/prompts'
import { LazyRepoCard as RepoCard, LazyReposList as ReposList } from '../../features/repositories'
import { Skeleton } from '../../ui/skeleton'
import { isBlockView } from '../patrol/feature-pages'
import { ownPage } from './route'

const FeaturePage = lazy(() => import('../patrol/feature').then(m => ({ default: m.FeaturePage })))
const RecordRoute = lazy(() => import('../patrol/record').then(m => ({ default: m.RecordRoute })))
const Critters = lazy(() => import('../team').then(m => ({ default: m.Critters })))
const Team = lazy(() => import('../team').then(m => ({ default: m.Team })))
const SettingsPage = lazy(() => import('../patrol/settings').then(m => ({ default: m.SettingsPage })))

type Props = { view?: string; rest?: string[] }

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
  return rest.length ? <RepoCard key={rest.join('/')} repo={rest.join('/')} /> : <ReposList />
}

function Section({ view, rest }: { view?: string; rest: string[] }) {
  if (view === 'record' && rest[0] && rest[1])
    return <RecordRoute key={rest[0] + '/' + rest[1]} table={rest[0]} id={rest[1]} />
  if (view === 'feature' && rest[0]) return <FeaturePages name={rest[0]} page={rest[1]} rest={rest.slice(2)} />
  if (view === 'critters') return rest[0] ? <Team key={rest[0]} role={rest[0]} part={rest[1]} /> : <Critters />
  return <PatrolPage view={isBlockView(view) ? view : undefined} />
}

// Patrol, its Critters page, a feature and the pages it owns.
export function PatrolSection({ view, rest = [] }: Props) {
  return (
    <Suspense fallback={<Skeleton />}>
      <Section view={view} rest={rest} />
    </Suspense>
  )
}
