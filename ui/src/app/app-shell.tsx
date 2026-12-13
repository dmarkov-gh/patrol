import clsx from 'clsx'
import { RotateCw, type LucideIcon } from 'lucide-react'
import { MotionConfig } from 'motion/react'
import { lazy, Suspense, useMemo, useState, type ReactNode } from 'react'
import { Toaster } from 'sonner'

import { fixtureState } from '../fixtures/fixture'
import { PageSection } from '../lib/commit-trail'
import { openIssueGroups } from '../lib/board'
import { OFFLINE_WHY } from '../lib/state'
import {
  PanelContext,
  href,
  useAnchor,
  useNarrow,
  usePageReport,
  streamRoutes,
  usePanel,
  useRoute,
  useSearch,
} from '../lib/route'
import { covers, FeatureSurface, OWN_UI, useHealth, useNow, usePersistent } from '../lib/store'
import { moved as movedPages, registryLoaded } from '../lib/registry'
import { stewardRoute } from '../pages/steward/route'
import { TASK_TAB_IDS } from '../pages/task/tabs'
import { patrolRoute } from '../pages/areas/route'
import { teamRoute } from '../pages/team-route'
import {
  CRITTERS_ROUTE,
  FEATURE_PAGES,
  featureLabel,
  isBlockView,
  memberRoute,
  pageRoute,
  pageTitle,
} from '../pages/patrol/feature-pages'
import { useOutcomes } from '../features/events'
import { LazyKit as Kit, isKit, KIT_PAGE, kitRoute } from '../features/page'
import { LazyPocket as Pocket, isPocket, issueOf, POCKET_PAGE } from '../features/pocket'
import { ForgetDevice, PairPage } from '../features/remote'
import { installedFixture, onTailnet, tailnetToken } from '../lib/entry'
import { LazyInspector as Inspector, LazyReviewPage as ReviewPage } from '../features/reviews'
import { Foreman, TASK_VIEWS, taskViewTitle, FILTER_ID } from '../features/tasks'
import {
  useCmuxLinks,
  useDocumentTitle,
  useFollowFocus,
  useScrollTop,
  useCanonicalRoute,
  useShortcuts,
  useTheme,
  useToastDismiss,
} from './hooks'
import { crumbs, memberLabel, pageFeature } from './crumbs'
import { HOME, NAV, navActive, navLabel } from './nav'
import {
  followsFocus,
  isWideTab,
  PairContext,
  useWidePair,
  useWideClicks,
  useWideReport,
  useWideSync,
  type Pair,
} from './wide-link'
import { Cmd } from '../ui/cmd'
import { CrumbsContext, PageMenuContext } from '../ui/page-head'
import { Skeleton } from '../ui/skeleton'
import { Tips } from '../ui/tip'
import { DownScreen, NarrowScreen } from './broken'
import { COLUMN_ID } from './changes'
import { ErrorBoundary } from './error-boundary'
import { Header, pillOf } from './header'
import { NavFlashContext, useNavFlash, type Flash } from './nav-marks'
import { Palette } from './palette'
import { moveGroups } from './your-move'

import type { Board } from '../lib/types'
import type { MenuItem } from '../ui/menu'

const Steward = lazy(() => import('../pages/steward/page').then(m => ({ default: m.Steward })))
const TaskPage = lazy(() => import('../pages/task/page').then(m => ({ default: m.TaskPage })))
const PatrolSection = lazy(() => import('../pages/areas/page').then(m => ({ default: m.PatrolSection })))

const inCmux = new URLSearchParams(location.search).get('in') === 'cmux'

const UNPAIRED: Pair = { paired: false, wideRoute: '' }

// The `⋯` item that leads from a page to its feature.
function featureMenu(name?: string, Icon?: LucideIcon): MenuItem[] {
  if (!name) return []
  const to = href('patrol', 'feature', name)
  return [{ label: `${featureLabel(name)} feature`, icon: Icon && <Icon className="size-3.5" />, href: to }]
}

type Ctx = { route: string[]; q: string; setQ: (q: string) => void }
type Canonical = { to: string[]; anchor?: string }

const later = (page: ReactNode) => <Suspense fallback={<Skeleton />}>{page}</Suspense>

const onSurface = (feature: 'tasks' | 'reviews', page: ReactNode) => (
  <FeatureSurface.Provider value={feature}>{page}</FeatureSurface.Provider>
)

const foremanPage = ({ route, q, setQ }: Ctx) =>
  onSurface('tasks', <Foreman view={route[1]} sub={route[2]} q={q} setQ={setQ} />)

const taskPage = (c: Ctx) =>
  c.route[1]
    ? onSurface('tasks', later(<TaskPage key={c.route[1]} taskKey={c.route[1]} tab={c.route[2]} sub={c.route[3]} />))
    : foremanPage(c)

// The inspector's views; any other second part of a reviews route is a review id.
const INSPECTOR_VIEWS = ['board', 'auto', 'banter']

const PAGES = new Map<string, (c: Ctx) => ReactNode>([
  ['task', taskPage],
  ['tasks', foremanPage],
  [
    'reviews',
    ({ route }) =>
      onSurface(
        'reviews',
        later(
          route[1] && !INSPECTOR_VIEWS.includes(route[1]) ? (
            <ReviewPage key={route[1]} id={route[1]} />
          ) : (
            <Inspector view={route[1]} />
          ),
        ),
      ),
  ],
  ['patrol', ({ route }) => later(<PatrolSection view={route[1]} rest={route.slice(2)} />)],
  ['issues', ({ route }) => later(<Steward id={route[1] === 'issue' ? route[2] : undefined} view={route[1]} />)],
])

// The title of a feature page route: the page it owns, a repo card's path; none for any other feature.
function featureTitle(route: string[]): string | undefined {
  const [, , name, page] = route
  if (!page || FEATURE_PAGES[page] !== name) return undefined
  return page === 'list' && route.length > 4 ? route.slice(4).join('/') : pageTitle(page)
}

export function viewTitle(route: string[], _b: Board | null): string {
  const [s = '', id, n] = route
  if (isKit(route)) return 'UI kit'
  if (isPocket(route)) return 'Your move'
  if (s === 'task' && id) return id
  if (s === 'tasks' && id && TASK_VIEWS.includes(id) && id !== 'board') return taskViewTitle(id, n) || 'Tasks'
  if (s === 'reviews' && id && !INSPECTOR_VIEWS.includes(id)) return 'Review ' + id
  if (s === 'issues' && id === 'issue' && n) return '#' + n
  if (s === 'patrol' && id === 'critters') return (n && memberLabel(n)) || 'Critters'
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
  ['reviews', 2],
  ['task', 4],
  ['issues', 5],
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

// The route whose page `route` shows: a URL that shows something else is replaced by it.
export function canonicalRoute(route: string[], wideTab?: string, search = ''): Canonical {
  const [section = '', id, tab] = route
  if (!section) return { to: route }
  const item = new URLSearchParams(search).get('item') ?? undefined
  if (isKit(route)) return { to: kitRoute(route[4], route[5], item) }
  if (section === KIT_PAGE) return { to: kitRoute(route[1], route[2], item) }
  if (section === 'team' || section === 'critters') return { to: teamRoute(route) }
  if (section === 'gallery') return { to: CRITTERS_ROUTE }
  const moved = MOVED.get(section)
  if (moved) return { to: [HOME], anchor: moved }
  const old = renamed(route)
  if (old) return canonicalRoute(old, wideTab)
  if (!PAGES.has(section)) return { to: registryLoaded() ? [] : route }
  const r = route.slice(0, MAX_DEPTH.get(section) ?? 1)
  if (section === 'task') {
    if (!id) return { to: [HOME] }
    if (!tab && wideTab && TASK_TAB_IDS.includes(wideTab)) return { to: [...r.slice(0, 2), wideTab] }
    return { to: tab && !TASK_TAB_IDS.includes(tab) ? r.slice(0, 2) : r }
  }
  if (section === 'issues') return { to: stewardRoute(r) }
  if (section === 'patrol') return { to: patrolRoute(r) }
  if (section === 'tasks') return { to: tasksRoute(r) }
  return { to: r }
}

// The list pages run edge to edge in a panel; an issues or Patrol sub-page and a leader board keep a margin.
export function isFlush(panel: boolean, route: string[]): boolean {
  if (!panel) return false
  const [section = '', id] = route
  if (section === '') return true
  if (id === 'banter' && ['issues', 'tasks', 'reviews'].includes(section)) return true
  if (section === 'patrol' && id === 'critters') return route[3] !== 'security'
  if (section === 'patrol' && isBlockView(id)) return true
  if (section === 'patrol' && id === 'feature') return route[2] === 'repositories' && route[3] === 'list'
  if (section === 'issues' || section === 'patrol') return !id
  if (section === 'tasks') return !id || !TASK_VIEWS.includes(id)
  if (section === 'reviews') return id !== 'board'
  return true
}

function Connecting({ connected }: { connected: boolean }) {
  return (
    <div className="flex flex-col items-center justify-center gap-3 py-32 text-faint">
      <div className="size-10 animate-spin rounded-full border-2 border-line border-t-accent" />
      {connected ? 'Loading the board…' : 'Waiting for patrol…'}
    </div>
  )
}

function StaleBanner({ connected, at, link }: { connected: boolean; at: number; link: ReturnType<typeof pillOf> }) {
  const now = useNow(1000)
  return (
    <div
      className={`t-${link.tone} flex items-center gap-3 border-b border-line bg-[var(--t)]/10 px-4 py-1.5 text-[13px]`}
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

const Toasts = ({ dark, above }: { dark: boolean; above?: string }) => (
  <Toaster
    theme={dark ? 'dark' : 'light'}
    position="bottom-right"
    offset={above ? { bottom: above } : undefined}
    mobileOffset={above ? { bottom: above } : undefined}
    richColors
    toastOptions={{ className: 'cursor-pointer' }}
  />
)

// A toast's offset: the pocket tab bar, the home indicator under it and a 12px gap.
const BAR = 'calc(4.25rem + var(--safe-bottom))'

// The preview has no device insets: the installed states draw an iPhone's.
if (installedFixture()) {
  document.documentElement.style.setProperty('--safe-top', '47px')
  document.documentElement.style.setProperty('--safe-bottom', '34px')
}

const ReloadPage = () => (
  <Cmd cmd="" local outline icon={<RotateCw className="size-3.5" />} label="Reload" onPress={() => location.reload()} />
)

// The pocket page: its own tab with no header, palette, NarrowScreen, wide pairing, reports or cmux hooks.
function PocketApp({ route }: { route: string[] }) {
  const { b, connected, stale } = useHealth()
  const [, , dark] = useTheme()
  useDocumentTitle('Your move' + (connected ? '' : ' · disconnected'))
  useToastDismiss()
  useOutcomes()
  const board = b && covers(b, streamRoutes(route)) ? b : null
  const issue = issueOf(route)
  return (
    <div className="flex h-full flex-col pt-[var(--safe-top)]">
      {board && (!connected || stale) && (
        // No `t-fail` here: Reload would take its tone and read as destructive.
        <div data-lost className="flex items-center gap-3 border-b border-line bg-fail/10 px-3 py-2 text-[13px]">
          <span className="flex-1">
            <span className="font-medium text-fail">patrol is not answering</span> · retrying
          </span>
          <ReloadPage />
        </div>
      )}
      <main className="min-h-0 flex-1 overflow-auto pr-[env(safe-area-inset-right)] pb-[calc(3.5rem+var(--safe-bottom))] pl-[env(safe-area-inset-left)]">
        {board ? (
          <>
            {later(<Pocket groups={moveGroups(board)} issues={openIssueGroups(board.steward.issues)} issue={issue} />)}
            {issue === undefined && (
              <ForgetDevice>
                <ReloadPage />
              </ForgetDevice>
            )}
          </>
        ) : (
          <>
            <Connecting connected={connected} />
            <div className="flex justify-center">
              <ReloadPage />
            </div>
          </>
        )}
      </main>
      <Toasts dark={dark} above={BAR} />
    </div>
  )
}

// On the tailnet entry every route is the pocket page, or the pair page while the phone is not paired. A pocket board
// lacks the frame keys Desk's hooks read, so leaving the pocket page waits for the new stream's first frame.
export function App() {
  const route = useRoute()
  const { b, connected } = useHealth()
  if (onTailnet() && !tailnetToken()) return <PairPage />
  if (onTailnet() || isPocket(route)) return <PocketApp route={route} />
  if (b && b.routes.length === 1 && b.routes[0] === POCKET_PAGE) return <Connecting connected={connected} />
  return <Desk />
}

function Desk() {
  const route = useRoute()
  const { b, connected, stale, at, gone, lostAt } = useHealth()
  const [, , dark] = useTheme()
  const [q, setQ] = useState('')
  const [palette, setPalette] = useState(false)
  const panel = usePanel()
  const narrow = useNarrow()
  if (narrow && palette) setPalette(false)
  const mainRef = useScrollTop(route)
  const anchor = useAnchor()

  // The UI kit is its own tab: it never pairs with the sidebar, reports its route or follows a focus.
  const kit = isKit(route)
  const wide = useWidePair(b, panel)
  const pair = kit ? UNPAIRED : wide
  useWideSync(pair, route, anchor)
  useWideClicks(pair.paired)
  useWideReport(route, panel, !!b && !kit)
  usePageReport(PAGES.has(route[0] ?? '') ? route : [HOME], panel && inCmux && !kit, b?.token ?? '')
  useFollowFocus(b, route, !kit && panel && followsFocus(pair.paired, b?.focus))
  useCmuxLinks(inCmux)
  useToastDismiss()
  useOutcomes()
  useShortcuts({
    togglePalette: () => setPalette(p => !narrow && !p),
    clearFilter: () => {
      setQ('')
      if (document.activeElement instanceof HTMLElement && document.activeElement.id === FILTER_ID)
        document.activeElement.blur()
    },
    focusFilter: () => document.getElementById(FILTER_ID)?.focus(),
  })
  const [lastTab] = usePersistent('task:tab', 'overview')
  const canon = canonicalRoute(route, panel ? undefined : lastTab, useSearch())
  useCanonicalRoute(route, canon.to, anchor || canon.anchor)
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

  const [section = ''] = route
  const home = section === ''
  const onTasks = home || section === 'tasks' || (section === 'task' && !route[1])
  const ctx: Ctx = { route, q: onTasks ? q : '', setQ }
  const render = PAGES.get(section) ?? (home ? foremanPage : undefined)
  const page = render?.(ctx)

  return (
    <MotionConfig reducedMotion="user">
      <PairContext.Provider value={pair}>
        <NavFlashContext.Provider value={flash}>
          {FIXTURE_STATE === 'crash' && <Crash />}
          {narrow && <NarrowScreen width={narrow.width} target={narrow.target} />}
          <div
            id={COLUMN_ID}
            inert={!!narrow}
            className={clsx(
              'flex h-full flex-col',
              panel && 'mx-auto w-full max-w-[430px] shadow-[0_0_0_1px_var(--line)]',
            )}
          >
            <div className="@container flex min-h-0 flex-1 flex-col">
              {!isWideTab() && (
                <Header
                  panel={panel}
                  route={route}
                  b={b}
                  link={{ connected, stale }}
                  onPalette={() => setPalette(true)}
                />
              )}
              {isWideTab() && !gone && (!connected || stale) && (
                <StaleBanner connected={connected} at={at} link={link} />
              )}
              {b?.ui && OWN_UI && b.ui !== OWN_UI && (
                <div className="t-you flex items-center gap-3 border-b border-line bg-[var(--t)]/10 px-4 py-1.5 text-[13px]">
                  <span className="flex-1">The page is older than patrol</span>
                  <button type="button" className="cursor-pointer underline" onClick={() => location.reload()}>
                    Reload
                  </button>
                </div>
              )}
              <main ref={mainRef} className="flex-1 [scrollbar-gutter:stable] overflow-auto">
                {gone && <DownScreen lostAt={lostAt} at={b ? at : 0} />}
                <div className={gone ? 'hidden' : 'contents'}>
                  <div
                    key={section + (route[1] ?? '')}
                    className={clsx(
                      'mx-auto animate-[enter_.18s_ease-out]',
                      !panel && 'max-w-[96rem] px-3 py-4 @3xl:px-6 @3xl:py-6',
                      !panel &&
                        (section === 'patrol' || (section === 'task' && route[1])) &&
                        'flex min-h-full flex-col',
                      panel && (isFlush(panel, route) ? '' : 'px-3 py-3'),
                    )}
                  >
                    <PageSection section={navActive(route)}>
                      <ErrorBoundary resetKey={route.join('/')}>
                        {FIXTURE_STATE === 'page-crash' && <Crash />}
                        {render && b && covers(b, streamRoutes(route)) ? (
                          <CrumbsContext.Provider value={crumbs(route, b)}>
                            <PageMenuContext.Provider value={pageMenu}>{page}</PageMenuContext.Provider>
                          </CrumbsContext.Provider>
                        ) : (
                          <Connecting connected={connected} />
                        )}
                      </ErrorBoundary>
                    </PageSection>
                  </div>
                </div>
              </main>
            </div>
            <Palette open={palette} setOpen={setPalette} b={b} link={{ connected, stale }} />
            <Tips />
            {!narrow && <Toasts dark={dark} />}
          </div>
        </NavFlashContext.Provider>
      </PairContext.Provider>
    </MotionConfig>
  )
}
