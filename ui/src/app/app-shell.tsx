import clsx from 'clsx'
import { type LucideIcon } from 'lucide-react'
import { MotionConfig } from 'motion/react'
import {
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { createPortal } from 'react-dom'
import { Toaster } from 'sonner'

import { fixtureState } from '../fixtures/fixture'
import { PageSection } from '../lib/commit-trail'
import {
  isFeaturePath,
  isInstructionsPath,
  isIssuePath,
  isReviewPath,
  isSettingsPage,
  listPage,
  routeOf,
} from '../lib/hash'
import { OFFLINE_WHY } from '../lib/state'
import {
  LayoutContext,
  PanelContext,
  href,
  useAnchor,
  useMeasuredLayout,
  useNarrow,
  usePageReport,
  streamRoutes,
  useRoute,
  useSearch,
  useShortWindow,
  go,
} from '../lib/route'
import { covers, FeatureSurface, OWN_UI, useHealth, useNow, usePersistent } from '../lib/store'
import { moved as movedPages, registryLoaded } from '../lib/registry'
import { stewardRoute } from '../pages/steward/route'
import { ACTIVITY, DIFF_LEVEL, NOW, PART, TASK_TAB_IDS } from '../pages/task/tabs'
import { listEntry, patrolRoute } from '../pages/areas/route'
import { teamRoute } from '../pages/team-route'
import { BOARD_ID } from '../pages/leader/leader'
import { configAnchor } from '../pages/patrol/anchors'
import {
  CRITTERS_ROUTE,
  FEATURE_PAGES,
  featureLabel,
  isBlockView,
  memberRoute,
  pageLabel,
  pageRoute,
  pageTitle,
  SETTINGS_ROUTE,
} from '../pages/patrol/feature-pages'
import { useOutcomes } from '../features/events'
import { LazySteward as Steward } from '../features/issues'
import { LazyKit as Kit, isKit, KIT_PAGE, kitRoute } from '../features/page'
import { PairPage, PasskeyBlock } from '../features/remote'
import { useRefused } from '../lib/credential'
import { fullPhone, installedFixture, onTailnet, rawFile, tailnetToken } from '../lib/entry'
import { LazyInspector as Inspector, LazyReviewPage as ReviewPage } from '../features/reviews'
import { Foreman, TASK_VIEWS, taskViewTitle, FILTER_ID } from '../features/tasks'
import {
  useCmuxLinks,
  useDocumentTitle,
  useFollowFocus,
  useScrollTop,
  useCanonicalRoute,
  useShortcuts,
  useTextSize,
  useTheme,
  useToastDismiss,
  KeyListContext,
  leaveHeld,
  overlayOpen,
  PaletteContext,
  visible,
} from './hooks'
import {
  blockKey,
  focusedBlock,
  frameBlock,
  frameFirst,
  guardHeldKeys,
  guardSpace,
  holdHeroStop,
  keepFrame,
  leaveField,
  stepOverMenus,
  upLevel,
  type At,
} from './blocks'
import { crumbs, memberLabel, pageFeature } from './crumbs'
import { HOME, NAV, navActive, navLabel } from './nav'
import { HERO_FOLD, HeroBand, HeroStandIn } from '../scene/hero'
import { KeyOutward } from '../ui/cmd'
import { CrumbsContext, goBack, HeadActsContext, PageMenuContext } from '../ui/page-head'
import { RemoteChats } from '../ui/remote-chats'
import { DeskSkeleton, PageSkeleton } from '../ui/skeleton'
import { Tips } from '../ui/tip'
import { DownScreen, NarrowScreen, OutdatedScreen, PullToReload, RefusedScreen } from './broken'
import { COLUMN_ID } from './changes'
import { ErrorBoundary } from './error-boundary'
import { Header, pillOf } from './header'
import { noAction, watchKeys } from './key-echo'
import { KeyHints } from './key-hints'
import { KeyList, type PathName } from './keys'
import { NavFlashContext, useNavFlash, type Flash } from './nav-marks'
import { Palette } from './palette'
import { backToPin, pinOrigin } from './pin-return'
import { usePresence } from './presence'
import { usePushRow } from './push-row'
import { RawFile } from './raw-file'
import { useWalk, WalkBar, WalkContext, type DeskPage } from './walk'
import { moveGroups, moveStops, type MoveEntry } from './your-move'

import type { Board } from '../lib/types'
import type { ActList, MenuItem } from '../ui/menu'

const HeroMenu = lazy(() => import('./block-layer').then(m => ({ default: m.HeroMenu })))
const PageMenu = lazy(() => import('./block-layer').then(m => ({ default: m.PageMenu })))
const PageFooter = lazy(() => import('./block-layer').then(m => ({ default: m.PageFooter })))
const PageKeys = lazy(() => import('./block-layer').then(m => ({ default: m.PageKeys })))
const IssueColumns = lazy(() => import('../pages/issue-columns').then(m => ({ default: m.IssueColumns })))
const ReviewColumns = lazy(() => import('../pages/review-columns').then(m => ({ default: m.ReviewColumns })))
const TaskPage = lazy(() => import('../pages/task/page').then(m => ({ default: m.TaskPage })))
const TaskColumns = lazy(() => import('../pages/task-columns').then(m => ({ default: m.TaskColumns })))
const PatrolSection = lazy(() => import('../pages/areas/page').then(m => ({ default: m.PatrolSection })))

const NO_STOPS: MoveEntry[] = []

const inCmux = new URLSearchParams(location.search).get('in') === 'cmux'

// The `⋯` item that leads from a page to its feature.
function featureMenu(name?: string, Icon?: LucideIcon): MenuItem[] {
  if (!name) return []
  const to = href('patrol', 'feature', name)
  return [{ label: `${featureLabel(name)} feature`, icon: Icon && <Icon className="size-3.5" />, href: to }]
}

// `bar`: the page has a hero, which the Bridge header stands in; `path`: the route is drawn as columns.
type Ctx = { route: string[]; q: string; setQ: (q: string) => void; bar: boolean; path: boolean }
type Canonical = { to: string[]; anchor?: string }

const later = (page: ReactNode, bar = false) => (
  <Suspense
    fallback={
      <>
        {bar && <HeroStandIn />}
        <PageSkeleton />
      </>
    }
  >
    {page}
  </Suspense>
)

const onSurface = (feature: 'tasks' | 'reviews', page: ReactNode) => (
  <FeatureSurface.Provider value={feature}>{page}</FeatureSurface.Provider>
)

const foremanPage = ({ route, q, setQ }: Ctx) =>
  onSurface('tasks', <Foreman view={route[1]} sub={route[2]} q={q} setQ={setQ} />)

const taskPage = (c: Ctx) => {
  const [, key, tab, sub] = c.route
  if (!key) return foremanPage(c)
  if (!c.path) return onSurface('tasks', later(<TaskPage key={key} taskKey={key} tab={tab} sub={sub} />))
  return onSurface('tasks', <Foreman q={c.q} setQ={c.setQ} path={<TaskColumns key={key} route={c.route.slice(1)} />} />)
}

const reviewPage = ({ route, q, setQ, path }: Ctx) => {
  const id = route[1]
  if (!isReviewPath(route)) return <Inspector view={id} q={q} setQ={setQ} />
  if (!path) return <ReviewPage key={id} id={id} />
  return <Inspector q={q} setQ={setQ} path={<ReviewColumns key={id} route={route.slice(1)} />} />
}

const PAGES = new Map<string, (c: Ctx) => ReactNode>([
  ['task', taskPage],
  ['tasks', foremanPage],
  ['reviews', c => onSurface('reviews', later(reviewPage(c), c.bar))],
  [
    'patrol',
    ({ route, q, setQ, bar }) => later(<PatrolSection view={route[1]} rest={route.slice(2)} q={q} setQ={setQ} />, bar),
  ],
  [
    'issues',
    ({ route, q, setQ, bar, path }) => {
      const id = route[1] === 'issue' ? route[2] : undefined
      const columns = path && <IssueColumns key={id} route={route.slice(2)} />
      return later(<Steward id={id} view={route[1]} q={q} setQ={setQ} path={columns || undefined} />, bar)
    },
  ],
])

export const PAGE_SECTIONS: readonly string[] = [...PAGES.keys()]

// The title of a feature page route: the page it owns, a repo card's path; none for any other feature.
function featureTitle(route: string[]): string | undefined {
  const [, , name, page] = route
  if (!page || FEATURE_PAGES[page] !== name) return undefined
  return page === 'list' && route.length > 4 ? route.slice(4).join('/') : pageTitle(page)
}

export function viewTitle(route: string[], _b: Board | null): string {
  const [s = '', id, n] = route
  if (isKit(route)) return 'UI kit'
  if (s === 'task' && id) return id
  if (s === 'tasks' && id && TASK_VIEWS.includes(id) && id !== 'board') return taskViewTitle(id, n) || 'Tasks'
  if (isReviewPath(route)) return 'Review ' + id
  if (s === 'issues' && id === 'issue' && n) return '#' + n
  if (s === 'patrol' && id === 'critters') return (n && memberLabel(n)) || 'Critters'
  if (s === 'patrol' && id === 'plans') return route[3] || 'Plans'
  if (s === 'patrol' && id === 'settings') return pageLabel(id)
  if (s === 'patrol' && isBlockView(id)) return id.charAt(0).toUpperCase() + id.slice(1)
  if (s === 'patrol' && id === 'record' && n && route[3]) return n + ' ' + route[3]
  if (s === 'patrol' && id === 'feature' && route[3] === 'record' && route[4] && route[5])
    return route[4] + ' ' + route[5]
  const page = s === 'patrol' && id === 'feature' ? featureTitle(route) : undefined
  if (page) return page
  const active = navActive(route)
  const item = NAV.find(x => x.id === active)
  return item ? navLabel(item) : 'Tasks'
}

const MAX_DEPTH = new Map([
  ['tasks', 3],
  ['reviews', 5],
  ['task', 5],
  ['issues', 6],
  ['patrol', 9],
])

// Removed pages and the section of the tasks page that replaced them.
const MOVED = new Map([
  ['chats', 'tasks-chats'],
  ['ship', 'tasks-progress'],
])

// The old sections, named by the registry's `moved`, and the steward's old section, split between the issues page and
// Patrol, which took the areas, security and instructions.
function renamed(route: string[]): string[] | null {
  const [section, ...rest] = route
  const now = movedPages()[section]
  if (now) return [now, ...rest]
  const [view] = rest
  if (section === 'issues' && view === 'instructions') return pageRoute('instructions')
  if (section !== 'steward') return null
  if (view === 'instructions') return pageRoute('instructions')
  if (view === 'areas' || view === 'area') return ['patrol', ...rest]
  if (view === 'security') return memberRoute('guard', 'security')
  return ['issues', ...rest]
}

// The tasks route a view shows: a card's page, a Jira group's by its name; any other view shows the main page.
function tasksRoute(r: string[]): string[] {
  const [, view, name] = r
  if (view === 'group') return name ? ['tasks', view, name] : ['tasks']
  return TASK_VIEWS.includes(view) ? ['tasks', view] : ['tasks']
}

const TASK_LISTS = new Set(['chats', 'loose', 'research', 'progress'])

// Where the Tasks desk shows the list a route names: the desk with the list's anchor.
export function taskListEntry(route: string[]): { to: string[]; anchor: string } | undefined {
  const [section, view = '', name] = route
  if (section !== 'tasks') return undefined
  if (view === 'group' && name) return { to: ['tasks'], anchor: 'tasks-g-' + encodeURIComponent(name) }
  return TASK_LISTS.has(view) ? { to: ['tasks'], anchor: 'tasks-' + view } : undefined
}

const BOARD_PAGES = ['issues', 'tasks', 'reviews'] as const

// Where a desk shows what a Board address names: the desk with the Board's anchor.
export function boardEntry(route: string[]): { to: string[]; anchor: string } | undefined {
  const [section, view] = route
  const page = BOARD_PAGES.find(p => p === section)
  const board = view === 'board' || (page === 'reviews' && view === 'auto')
  return page && board ? { to: [page], anchor: BOARD_ID[page] } : undefined
}

// A task's route: the levels only its columns have give way to the block of the page without them.
function taskRoute(route: string[], bridge: boolean): Canonical {
  const [, id, tab, sub, level] = route
  if (!id) return { to: [HOME] }
  if (!tab || !TASK_TAB_IDS.includes(tab)) return { to: route.slice(0, 2) }
  const diff = tab === PART && !!sub && level === DIFF_LEVEL
  if (bridge) return { to: route.slice(0, diff ? 5 : 4) }
  if (tab === NOW) return { to: route.slice(0, 2) }
  return { to: route.slice(0, 4), anchor: diff ? 'part-diff' : undefined }
}

// How deep each column of an item goes below the item, and the anchor of its block on the page without columns.
type Levels = Map<string, { depth: number; anchor?: string }>

const TEXT_LEVELS: [string, { depth: number; anchor?: string }][] = [
  ['text', { depth: 2 }],
  ['step', { depth: 3 }],
]

const ISSUE_LEVELS: Levels = new Map([
  [NOW, { depth: 1 }],
  [ACTIVITY, { depth: 1 }],
  [DIFF_LEVEL, { depth: 1, anchor: 'issue-diff' }],
  ['bus', { depth: 1, anchor: 'issue-bus' }],
  ['approvals', { depth: 1, anchor: 'issue-approvals' }],
  ...TEXT_LEVELS,
])

const REVIEW_LEVELS: Levels = new Map([
  [NOW, { depth: 1 }],
  ['findings', { depth: 1, anchor: 'review-findings' }],
  [ACTIVITY, { depth: 1, anchor: 'review-talk' }],
  [DIFF_LEVEL, { depth: 1, anchor: 'review-diff' }],
  ['events', { depth: 1, anchor: 'review-activity' }],
  ...TEXT_LEVELS,
])

// The route of an item, `own` parts long: the levels only its columns have give way to the blocks of the page without
// them.
function itemRoute(route: string[], own: number, levels: Levels, bridge: boolean): Canonical {
  const [level = '', sub, n] = route.slice(own)
  const at = levels.get(level)
  if (bridge) return { to: route.slice(0, own + (at?.depth ?? 0)) }
  const to = route.slice(0, own)
  if (level === 'step' && n) return { to, anchor: 'step-' + n }
  return { to, anchor: level === 'text' && sub ? 'text-' + sub : at?.anchor }
}

// An issue's route; a file of it opens over its activity in Bridge, over the page without columns.
function issueRoute(route: string[], bridge: boolean): Canonical {
  const [, , , level = '', sub, n] = route
  if (level === 'view') return { to: route.slice(0, 5) }
  if (level === ACTIVITY && sub === 'view' && n)
    return { to: bridge ? route.slice(0, 6) : [...route.slice(0, 3), 'view', n] }
  // The run `now` opens: its column in Bridge, its step's row without columns.
  if (level === NOW && sub === 'run' && n)
    return bridge ? { to: route.slice(0, 6) } : { to: route.slice(0, 3), anchor: 'step-' + n }
  return itemRoute(route, 3, ISSUE_LEVELS, bridge)
}

// Patrol's route: in Bridge a record of a desk's list goes to the list and the Settings page with an anchor to its
// columns; without columns a feature's settings are the page at the feature's anchor.
function patrolTo(route: string[], bridge: boolean, anchor: string): Canonical {
  if (bridge && anchor && isSettingsPage(route)) return { to: SETTINGS_ROUTE }
  if (bridge) return listEntry(route) ?? { to: patrolRoute(route) }
  const to = patrolRoute(route)
  if (to[1] !== 'settings') return { to }
  return { to: pageRoute('settings'), anchor: to[2] && configAnchor(to[2], '') }
}

// The route whose page `route` shows: a URL that shows something else is replaced by it.
export function canonicalRoute(route: string[], bridge = false, search = '', anchor = ''): Canonical {
  const [section = ''] = route
  if (!section) return { to: route }
  const item = new URLSearchParams(search).get('item') ?? undefined
  if (isKit(route)) return { to: kitRoute(route[4], route[5], item) }
  if (section === KIT_PAGE) return { to: kitRoute(route[1], route[2], item) }
  if (section === 'team' || section === 'critters') return { to: teamRoute(route) }
  if (section === 'gallery') return { to: CRITTERS_ROUTE }
  const moved = MOVED.get(section)
  if (moved) return { to: [HOME], anchor: moved }
  const old = renamed(route)
  if (old) return canonicalRoute(old, bridge, '', anchor)
  if (!PAGES.has(section)) return { to: registryLoaded() ? [] : route }
  const r = route.slice(0, MAX_DEPTH.get(section) ?? 1)
  if (section === 'task') return taskRoute(r, bridge)
  const board = (to: string[]) => (bridge && boardEntry(to)) || { to }
  if (section === 'issues') return isIssuePath(r) ? issueRoute(r, bridge) : board(stewardRoute(r))
  if (section === 'reviews') return isReviewPath(r) ? itemRoute(r, 2, REVIEW_LEVELS, bridge) : board(r.slice(0, 2))
  if (section === 'patrol') return patrolTo(r, bridge, anchor)
  if (section === 'tasks') return (bridge && taskListEntry(r)) || board(tasksRoute(r))
  return { to: r }
}

// The list pages run edge to edge in a panel; an issues or Patrol sub-page and a leader board keep a margin.
export function isFlush(panel: boolean, route: string[]): boolean {
  if (!panel) return false
  const [section = '', id] = route
  if (section === '') return true
  if (id === 'banter' && ['issues', 'tasks', 'reviews'].includes(section)) return true
  if (section === 'patrol' && id === 'critters') return route[3] !== 'security'
  if (section === 'patrol' && (id === 'plans' || isBlockView(id))) return true
  if (section === 'patrol' && id === 'feature')
    return (route[2] === 'repositories' && route[3] === 'list') || isSettingsPage(route)
  if (section === 'issues' || section === 'patrol') return !id
  if (section === 'tasks') return !id || !TASK_VIEWS.includes(id)
  if (section === 'reviews') return id !== 'board'
  return true
}

// The routes Bridge draws as columns under a leader's hero.
export function pathOf(route: string[]): PathName | undefined {
  if (route[0] === 'task' && route[1]) return 'task'
  if (isIssuePath(route)) return 'issue'
  if (isReviewPath(route)) return 'review'
  const [section, view] = route
  if (section === 'patrol' && (view === 'critters' || view === 'plans' || view === 'settings')) return view
  return isFeaturePath(route) ? 'feature' : undefined
}

const isPath = (route: string[]) => !!pathOf(route)

// The routes Bridge draws as Patrol's desk, those past `patrol` with one record widened or the row of a list picked.
const isPatrolDesk = (route: string[]) =>
  ['patrol', 'patrol/pins', 'patrol/garage', 'patrol/engine', 'patrol/runtime'].includes(route.join('/')) ||
  isInstructionsPath(route) ||
  isSettingsPage(route) ||
  !!listPage(route)

// The desk Bridge draws at the route.
export function deskAt(route: string[]): DeskPage | undefined {
  const [section = '', id] = route
  // The leader's Banter is a column of its desk.
  if (id === 'banter' && route.length === 2 && (section === 'tasks' || section === 'issues' || section === 'reviews'))
    return section
  if (section === '' || (section === 'tasks' && !TASK_VIEWS.includes(id ?? ''))) return 'tasks'
  if ((section === 'issues' || section === 'reviews') && !id) return section
  return isPatrolDesk(route) ? 'patrol' : undefined
}

// The pages that open with a hero band run edge to edge in Bridge too.
export function bridgeFlush(route: string[]): boolean {
  const [section = '', id] = route
  if (id === 'banter' && deskAt(route)) return true
  if (section === 'tasks') return !id
  if (section === 'patrol') return isPatrolDesk(route) || isPath(route)
  if (section === 'issues') return !id || id === 'issue'
  if (section === 'reviews') return !id || isReviewPath(route)
  return false
}

const MAIN_SECTIONS = new Set(['patrol', 'issues', 'tasks', 'reviews'])

// Home and the four pages of the header's tabs: the top, where Esc has nowhere to go back to.
export const isMainRoute = ([section = '', id]: string[]): boolean => !section || (MAIN_SECTIONS.has(section) && !id)

// A sub-page's name in its footer: the task, or what the route opens in its section.
const shortPage = ([section = '', id = '', name = '']: string[]) => (section !== 'task' && name) || id || section

const DESK_PAGES: readonly DeskPage[] = ['tasks', 'issues', 'reviews', 'patrol']

// The desk a sub-page belongs to.
const deskOf = (route: string[]): DeskPage => DESK_PAGES.find(p => p === navActive(route)) ?? 'tasks'

// The page a hash shows, home as the tasks page, a task's tabs and parts as the task, a member's as the member, a plan
// as Plans, in Bridge alone a record of a desk's list as the list and a Tasks list as the desk.
function pageOf(hash: string, bridge: boolean): string {
  const route = routeOf(hash)
  const { to } = (bridge && (listEntry(route) ?? taskListEntry(route) ?? boardEntry(route))) || canonicalRoute(route)
  const under = bridge && to[1] === 'banter' ? deskAt(to) : undefined
  if (under) return under
  if (to[0] === 'task' || pathOf(to) === 'plans') return to.slice(0, 2).join('/')
  return (isPath(to) ? to.slice(0, 3) : to).join('/') || 'tasks'
}

// Moves the header's host, which gives a focused control inside it the focus back.
function seat(host: HTMLElement, to: HTMLElement | null) {
  if (!to || host.parentElement === to) return
  const held = document.activeElement
  to.append(host)
  if (held instanceof HTMLElement && host.contains(held)) held.focus({ preventScroll: true })
}

// One element that holds the Bridge header: it moves between the hero's slot and its place above the page, so the
// header is never mounted anew. `down` keeps it above.
function useHeaderHost(down: boolean) {
  const [host] = useState(() => {
    const el = document.createElement('div')
    el.className = 'contents'
    return el
  })
  const above = useRef<HTMLDivElement>(null)
  const slot = useRef<HTMLElement | null>(null)
  const kept = useRef(down)
  // React clears a ref before it removes the element, so the header leaves a hero with its focus.
  const take = useCallback(
    (el: HTMLElement | null) => {
      slot.current = el
      seat(host, (!kept.current && el) || above.current)
    },
    [host],
  )
  useLayoutEffect(() => {
    kept.current = down
    seat(host, (!down && slot.current) || above.current)
  })
  return { host, above, take }
}

function Connecting({ connected, bridge }: { connected: boolean; bridge?: boolean }) {
  const label = connected ? 'Loading the board…' : 'Waiting for patrol…'
  if (bridge) return <DeskSkeleton label={label} />
  return (
    <div className="flex flex-col items-center justify-center gap-3 py-32 text-faint">
      <div className="size-10 animate-spin rounded-full border-2 border-line border-t-accent" />
      {label}
    </div>
  )
}

function StaleBanner({ connected, at, link }: { connected: boolean; at: number; link: ReturnType<typeof pillOf> }) {
  const now = useNow(1000)
  return (
    <div
      className={`t-${link.tone} flex items-center gap-3 border-b border-line bg-[var(--t)]/10 px-4 py-1.5 text-body`}
    >
      <span>
        <span className="font-medium text-[var(--t)]">{link.text}</span>
        {connected ? ` · no update from patrol for ${Math.floor((now - at) / 60000)}m` : ` · ${OFFLINE_WHY}, retrying`}
      </span>
    </div>
  )
}

const FIXTURE_FLASH: Record<string, Partial<Record<string, Flash>>> = {
  'flash-ok': { patrol: 'ok', issues: 'ok' },
  'flash-fail': { patrol: 'fail', tasks: 'fail' },
}
const FIXTURE_STATE = fixtureState() ?? ''

// The fixture page's `?state=crash` and `?state=page-crash`: a render error for the root or the page ErrorBoundary.
function Crash(): ReactNode {
  throw new Error("TypeError: Cannot read properties of undefined (reading 'jobs')")
}

const UNDER_STATUS = { top: 'calc(var(--safe-top) + 8px)' }

// A paired phone's header is at the bottom, so its toasts come from the top.
const Toasts = ({ dark }: { dark: boolean }) => (
  <Toaster
    theme={dark ? 'dark' : 'light'}
    position={fullPhone() ? 'top-right' : 'bottom-right'}
    offset={fullPhone() ? UNDER_STATUS : undefined}
    mobileOffset={fullPhone() ? UNDER_STATUS : undefined}
    richColors
    toastOptions={{ className: 'cursor-pointer' }}
  />
)

// The preview has no device insets: the installed states draw an iPhone's.
if (installedFixture()) {
  document.documentElement.style.setProperty('--safe-top', '47px')
  document.documentElement.style.setProperty('--safe-bottom', '34px')
}

// A phone on its entry reads the full page once paired, and the pair page until then.
export function App() {
  const refusal = useRefused()
  if (onTailnet() && !tailnetToken()) return <PairPage />
  if (rawFile()) return <RawFile path={rawFile()} />
  if (refusal) return <RefusedScreen text={refusal} />
  return <Desk />
}

function Desk() {
  const address = useRoute()
  const [shell, setShell] = useState<HTMLDivElement | null>(null)
  const layout = useMeasuredLayout(shell)
  const panel = layout.kind === 'lookout'
  // A Board address draws its desk at once, so the desk stays mounted while the URL follows.
  const route = (!panel && boardEntry(address)?.to) || address
  const { b, connected, stale, at, gone, lostAt } = useHealth()
  const [, , dark] = useTheme()
  useTextSize(b)
  const [taskFind, setTaskFind] = useState('')
  const [issueFind, setIssueFind] = useState('')
  const [reviewFind, setReviewFind] = useState('')
  const [patrolFind, setPatrolFind] = useState('')
  const [palette, setPalette] = useState(false)
  const narrow = useNarrow()
  if (narrow && palette) setPalette(false)
  const mainRef = useScrollTop(route)
  const anchor = useAnchor()

  // The UI kit is its own tab, and a phone is not the Mac's: neither reports a route or follows a focus.
  const kit = isKit(route)
  const phone = fullPhone()
  const alone = kit || phone
  usePageReport(PAGES.has(route[0] ?? '') ? route : [HOME], inCmux && !alone, b?.token ?? '')
  useFollowFocus(b, route, !alone)
  useCmuxLinks(inCmux)
  usePresence(!kit)
  usePushRow(b && covers(b, streamRoutes(route)) ? b : null)
  useToastDismiss()
  useOutcomes()
  const [keys, setKeys] = useState(false)
  if (narrow && keys) setKeys(false)
  const [section = ''] = route
  const home = section === ''
  const onTasks = home || section === 'tasks' || (section === 'task' && !route[1])
  const deskPage = panel ? undefined : deskAt(route)
  const patrolDesk = deskPage === 'patrol'
  const drawn = panel || kit ? undefined : pathOf(route)
  const path = !!drawn
  const filled = !!deskPage || path
  // The find text and its owner; no other page has one.
  let [q, setQ] = ['', setTaskFind]
  if (onTasks) q = taskFind
  else if (deskPage === 'issues') [q, setQ] = [issueFind, setIssueFind]
  else if (deskPage === 'reviews') [q, setQ] = [reviewFind, setReviewFind]
  else if (patrolDesk) [q, setQ] = [patrolFind, setPatrolFind]
  const openPage = (n: number) => {
    const { id } = NAV[n - 1]
    // The open desk's own digit keeps the address: on the '' route `go` would leave it.
    if (deskPage === id && walk.home?.()) return
    const here = isMainRoute(route) && navActive(route) === id
    if (!here && leaveHeld()) return
    if (here) noAction()
    go(id)
  }
  // The routes whose page has a hero, which the Bridge header stands in.
  const bar = !panel && (filled || bridgeFlush(route))
  const blocks = !panel && !gone
  const sub = !panel && !kit && !filled
  useEffect(() => (sub ? guardHeldKeys() : undefined), [sub])
  const bridgeKeys = !panel && !kit && !narrow && !gone
  // Before the walk's layout effect, so a key is heard ahead of every listener that answers it.
  const heard = useEffectEvent(() => bridgeKeys)
  useLayoutEffect(() => watchKeys(() => heard()), [])
  useEffect(() => {
    const held = import('./focus-hold').then(m => m.holdFocus())
    return () => void held.then(release => release())
  }, [])
  const render = PAGES.get(section) ?? (home ? foremanPage : undefined)
  const ready = !!render && !!b && covers(b, streamRoutes(route))
  const opensFirst = sub && bridgeKeys && ready
  const drawnPath = route.join('/')
  const openFirst = useEffectEvent(() => (anchor ? undefined : frameFirst()))
  useEffect(() => (opensFirst ? openFirst() : undefined), [opensFirst, drawnPath])
  const stops = useMemo(() => (b && !kit ? moveStops(moveGroups(b)) : NO_STOPS), [b, kit])
  const walkPage = useCallback((hash: string) => pageOf(hash, !panel), [panel])
  const walk = useWalk({
    stops,
    route,
    panel,
    keys: bridgeKeys,
    top: isMainRoute(route),
    desk: deskPage,
    under: deskOf(route),
    main: mainRef,
    pageOf: walkPage,
  })
  const { host, above, take } = useHeaderHost(gone)
  const told = useRef<{ hero: ActList; head: ActList }>({ hero: [], head: [] })
  const titleActs = () => [...told.current.hero, ...told.current.head]
  const [menu, setMenu] = useState<{ acts: ActList; all: boolean }>()
  const [keysAt, setKeysAt] = useState<At>()
  const [heroFold, setHeroFold] = usePersistent(HERO_FOLD, false)
  const short = useShortWindow()
  const folded = filled && (heroFold || short)
  const foldable = filled && !short
  const band = useMemo(
    () => ({
      slot: take,
      report: (a: ActList) => void (told.current.hero = a),
      folded,
      toggle: foldable ? () => keepFrame(() => setHeroFold(v => !v)) : undefined,
    }),
    [take, folded, foldable, setHeroFold],
  )
  const openPalette = useCallback(() => setPalette(true), [])
  const footerPalette = panel ? undefined : openPalette
  const headActs = useCallback((a: ActList) => void (told.current.head = a), [])
  const openActs = (all: boolean) => setMenu({ acts: sub ? titleActs() : told.current.hero, all })
  const onSpace = useEffectEvent(() => openActs(false))
  const spaced = blocks && !kit
  const stepped = sub || spaced
  useEffect(() => (stepped ? stepOverMenus() : undefined), [stepped])
  useEffect(() => (spaced && !sub ? holdHeroStop() : undefined), [spaced, sub])
  // A desk opens the actions by its own Space key.
  useEffect(() => (spaced ? guardSpace(sub ? () => onSpace() : undefined) : undefined), [spaced, sub])
  const up = () => {
    if (!gone && upLevel()) return
    if (!sub || leaveHeld()) return
    const pinned = pinOrigin(location.hash)
    if (pinned) backToPin(pinned)
    else walk.toDesk(deskOf(route))
  }
  // A menu over the columns keeps the palette closed.
  const togglePalette = () => {
    const held = path && overlayOpen()
    setPalette(p => !narrow && !p && !held)
  }
  const toggleKeys = () => {
    if (!keys) setKeysAt(focusedBlock())
    setKeys(!keys)
  }
  useShortcuts({
    up: panel ? undefined : up,
    leaveField: sub ? leaveField : undefined,
    blockKey: blocks ? e => blockKey(e, openActs) : undefined,
    focusCrew: blocks
      ? () => {
          if (!frameBlock('crew')) noAction()
        }
      : undefined,
    togglePalette,
    clearFilter: () => {
      setQ('')
      const field = document.activeElement
      const focused = field instanceof HTMLElement && field.id === FILTER_ID
      if (focused) field.blur()
      return focused || !!q
    },
    focusFilter: () => {
      const field = document.getElementById(FILTER_ID) ?? visible('main [data-page-search]').at(0)
      // A closed search is a button.
      if (field instanceof HTMLButtonElement) field.click()
      else if (field) field.focus()
      else noAction()
    },
    openPage,
    toggleKeys,
    back: () => leaveHeld() || goBack(),
    keysOpen: keys,
    enabled: !kit && !narrow,
  })
  const canon = canonicalRoute(address, !panel, useSearch(), anchor)
  useCanonicalRoute(address, canon.to, anchor || canon.anchor)
  useDocumentTitle(viewTitle(route, b) + (connected ? '' : ' · disconnected'))

  const link = pillOf({ b: null, connected, stale })
  const liveFlash = useNavFlash(b)
  const flash = FIXTURE_FLASH[FIXTURE_STATE] ?? liveFlash
  const feature = pageFeature(route, b)
  const featureName = feature?.to[2]
  const FeatureMark = feature?.icon
  // A stable value: the leader heroes read it.
  const pageMenu = useMemo(() => featureMenu(featureName, FeatureMark), [featureName, FeatureMark])

  if (kit)
    return (
      <>
        <PanelContext.Provider value={false}>
          <main className="h-full">
            {b ? later(<Kit section={route[4]} slug={route[5]} />) : <Connecting connected={connected} />}
          </main>
        </PanelContext.Provider>
        <Tips />
      </>
    )

  const header = (
    <Header
      panel={panel}
      route={route}
      b={b}
      link={{ connected, stale }}
      onPalette={() => setPalette(true)}
      bar={bar}
      folded={folded && !gone}
    />
  )

  const older = !!b?.ui && !!OWN_UI && b.ui !== OWN_UI
  // A paired phone's full screens stand over the whole interface.
  const outdated = phone && !gone && (older || FIXTURE_STATE === 'phone-outdated')
  const covered = outdated || (phone && gone)

  const ctx: Ctx = { route, q, setQ, bar, path }
  // The columns and a widened record share the element of their section's desk, so the hero stays.
  const wrapper = drawn === 'task' ? 'tasks' : section
  const page = (
    <KeyListContext.Provider value={toggleKeys}>
      <PaletteContext.Provider value={footerPalette}>
        <WalkContext.Provider value={walk}>{render?.(ctx)}</WalkContext.Provider>
      </PaletteContext.Provider>
    </KeyListContext.Provider>
  )

  return (
    <MotionConfig reducedMotion="user">
      <LayoutContext.Provider value={layout}>
        <NavFlashContext.Provider value={flash}>
          {FIXTURE_STATE === 'crash' && <Crash />}
          {narrow && <NarrowScreen width={narrow.width} target={narrow.target} />}
          {outdated && <OutdatedScreen />}
          {phone && gone && <DownScreen lostAt={lostAt} at={b ? at : 0} />}
          <div id={COLUMN_ID} inert={!!narrow || covered} className="flex h-full flex-col">
            <div
              ref={setShell}
              className={clsx('@container flex min-h-0 flex-1 flex-col', phone && 'pt-[var(--safe-top)]')}
            >
              {!phone && panel && header}
              {!panel && <div ref={above} className={bar ? 'mx-auto w-full max-w-page' : 'contents'} />}
              {!panel && createPortal(header, host)}
              {!panel && !gone && (!connected || stale) && <StaleBanner connected={connected} at={at} link={link} />}
              {!phone && older && (
                <div className="t-you flex items-center gap-3 border-b border-line bg-[var(--t)]/10 px-4 py-1.5 text-body">
                  <span className="flex-1">The page is older than patrol</span>
                  <button type="button" className="cursor-pointer underline" onClick={() => location.reload()}>
                    Reload
                  </button>
                </div>
              )}
              {phone && <PasskeyBlock />}
              {phone && <PullToReload scroller={mainRef} connected={connected} />}
              <main
                ref={mainRef}
                className={clsx('flex-1 [scrollbar-gutter:stable] overflow-auto', !phone && 'pb-[var(--safe-bottom)]')}
              >
                {!phone && gone && <DownScreen lostAt={lostAt} at={b ? at : 0} />}
                <div className={gone ? 'hidden' : 'contents'}>
                  <div
                    key={path || patrolDesk ? wrapper : (deskPage ?? section + (route[1] ?? ''))}
                    data-sub-block={sub ? shortPage(route) : undefined}
                    className={clsx(
                      'mx-auto',
                      !bar && 'animate-[enter_.18s_ease-out]',
                      !panel && 'max-w-page',
                      !panel && !filled && ready && (bridgeFlush(route) ? 'pb-12' : 'px-6 py-6'),
                      (filled || (!panel && !ready)) && 'flex h-full flex-col',
                      !panel && section === 'patrol' && !filled && 'flex min-h-full flex-col',
                      panel && (isFlush(panel, route) ? '' : 'px-3 py-3'),
                    )}
                  >
                    <PageSection section={navActive(route)}>
                      <ErrorBoundary resetKey={route.join('/')}>
                        {FIXTURE_STATE === 'page-crash' && <Crash />}
                        <HeroBand.Provider value={panel ? null : band}>
                          {ready ? (
                            <CrumbsContext.Provider value={path || patrolDesk ? [] : crumbs(route, b)}>
                              <PageMenuContext.Provider value={pageMenu}>
                                <KeyOutward.Provider value={sub || path}>
                                  <HeadActsContext.Provider value={panel ? null : headActs}>
                                    {page}
                                  </HeadActsContext.Provider>
                                </KeyOutward.Provider>
                              </PageMenuContext.Provider>
                            </CrumbsContext.Provider>
                          ) : (
                            <>
                              {bar && <HeroStandIn />}
                              <Connecting connected={connected} bridge={!panel} />
                            </>
                          )}
                        </HeroBand.Provider>
                      </ErrorBoundary>
                    </PageSection>
                  </div>
                </div>
              </main>
              {sub && !gone && (
                <div className="mx-auto min-h-8 w-full max-w-page flex-none">
                  <PaletteContext.Provider value={footerPalette}>
                    <Suspense>
                      <PageFooter
                        key={route.join('/')}
                        walk={walk}
                        page={shortPage(route)}
                        to={navLabel(NAV.find(x => x.id === deskOf(route)) ?? NAV[0])}
                        acts={titleActs}
                        route={route}
                        onActs={openActs}
                        onUp={up}
                        onKeys={toggleKeys}
                      />
                    </Suspense>
                  </PaletteContext.Provider>
                </div>
              )}
              {walk.bar && !gone && <WalkBar walk={walk} />}
              {phone && !gone && <RemoteChats key={route.join('/')} sessions={b?.sessions ?? []} />}
              {phone && header}
            </div>
            <Palette open={palette} setOpen={setPalette} b={b} link={{ connected, stale }} />
            {menu && (
              <Suspense>
                {sub ? (
                  <PageMenu
                    {...menu}
                    route={route}
                    onAll={() => setMenu({ ...menu, all: true })}
                    onClose={() => setMenu(undefined)}
                  />
                ) : (
                  <HeroMenu acts={menu.acts} route={route} onClose={() => setMenu(undefined)} />
                )}
              </Suspense>
            )}
            <KeyList open={keys} setOpen={setKeys} desk={deskPage} path={drawn} bridge={!panel} main={blocks}>
              {sub && !gone && (
                <Suspense>
                  <PageKeys acts={titleActs} route={route} at={keysAt} />
                </Suspense>
              )}
            </KeyList>
            <KeyHints enabled={!kit && !narrow} openPage={openPage} />
            <Tips />
            {!narrow && <Toasts dark={dark} />}
          </div>
        </NavFlashContext.Provider>
      </LayoutContext.Provider>
    </MotionConfig>
  )
}
