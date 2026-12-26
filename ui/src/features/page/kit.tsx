import clsx from 'clsx'
import { MotionConfig } from 'motion/react'
import { Moon, Sun, type LucideIcon } from 'lucide-react'
import { Suspense, useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from 'react'

import {
  applyTheme,
  Before,
  BRIDGE_AT,
  href,
  memberHref,
  Menu,
  MENU_BTN,
  MenuLabel,
  LayoutContext,
  layoutOf,
  MacSpotShown,
  NARROW_AT,
  PanelContext,
  setSearch,
  Skeleton,
  useAnchorFlash,
  useSearch,
  type MotionFilter,
  type ThemeFilter,
} from '../../sdk'
import {
  Caption,
  Colours,
  Item,
  KIT_PARTS,
  KitColumn,
  kitPart,
  KitSection,
  Motion,
  preloadKitParts,
  Switch,
  useKitPart,
} from '../../sdk/kit'
import {
  CREW_NAMES,
  FIXTURES,
  GROUPS,
  HERO_PAGES,
  KIT_ROUTE,
  SECTIONS,
  TYPES,
  groupOf,
  groupRoute,
  kitState,
  type Fixture,
  type GroupInfo,
  type Mode,
} from './catalog'

const HEROES = kitPart(() => import('./heroes'))

export async function preloadKit(): Promise<void> {
  await Promise.all([preloadKitParts(), HEROES.load()])
}

const THEMES: [ThemeFilter, string, LucideIcon][] = [
  ['dark', 'Dark', Moon],
  ['light', 'Light', Sun],
]

// The kit's own theme: painted on the page while it is open, never stored; the user's theme comes back on leave.
function useKitTheme(theme: ThemeFilter) {
  useEffect(() => {
    const was = document.documentElement.classList.contains('dark')
    applyTheme(theme === 'dark')
    return () => void applyTheme(was)
  }, [theme])
}

function ThemeSwitch({ value, onChange }: { value: ThemeFilter; onChange: (v: ThemeFilter) => void }) {
  return (
    <div role="radiogroup" aria-label="Theme" className="flex overflow-hidden rounded-lg border border-line">
      {THEMES.map(([v, label, Icon], i) => (
        <button
          key={v}
          type="button"
          role="radio"
          aria-checked={v === value}
          aria-label={label}
          title={label}
          onClick={() => onChange(v)}
          className={clsx(
            'inline-flex size-8 cursor-pointer items-center justify-center text-body outline-none focus-visible:ring-2 focus-visible:ring-accent/60 focus-visible:ring-inset',
            i > 0 && 'border-l border-line',
            v === value ? 'bg-hover font-medium text-fg' : 'text-mute hover:bg-hover/60 hover:text-fg',
          )}
        >
          <Icon className="size-4" />
        </button>
      ))}
    </div>
  )
}
const MODE_LABEL: [Mode, string][] = [
  ['wide', 'Wide'],
  ['sidebar', 'Sidebar'],
  ['wide+sidebar', 'Wide + sidebar'],
]
const FIXTURE_LABEL: Record<Fixture, string> = {
  default: 'Default',
  long: 'Long text',
  failing: 'Failing',
  waiting: 'Waiting',
  empty: 'Empty',
  loading: 'Loading',
}
const CONTROL_FIXTURES: Fixture[] = ['default', 'long', 'empty', 'loading']
const FIXTURES_OF: Partial<Record<GroupInfo['id'], Fixture[]>> = {
  'controls-actions': CONTROL_FIXTURES,
  'controls-hints': CONTROL_FIXTURES,
  marks: CONTROL_FIXTURES,
  'blocks-containers': CONTROL_FIXTURES,
  'blocks-documents': CONTROL_FIXTURES,
  'leaders-shared': [...FIXTURES],
  'leaders-issues': [...FIXTURES],
  'leaders-foreman': [...FIXTURES],
  'leaders-reviews': [...FIXTURES],
  'task-scene': [...FIXTURES],
  'task-parts': [...FIXTURES],
  'task-lists': [...FIXTURES],
  'patrol-widgets': [...FIXTURES],
  'patrol-bodies': [...FIXTURES],
  'patrol-areas': [...FIXTURES],
  'patrol-repos': [...FIXTURES],
  'patrol-instructions-blocks': [...FIXTURES],
  'patrol-pins': [...FIXTURES],
  team: [...FIXTURES],
  crew: ['default', 'long', 'failing', 'waiting', 'empty'],
  rows: [...FIXTURES],
}

const COLUMN_GAP = 16
const NONE = ''

// A default value leaves the URL, so a plain link stays short.
const put = (key: string, value: string, fallback: string) => setSearch({ [key]: value === fallback ? null : value })

function Filter<T extends string>({
  name,
  value,
  options,
  onChange,
  width = 'w-36',
  disabled,
  shown,
}: {
  name: string
  value: T
  options: [T, string][]
  onChange: (v: T) => void
  width?: string
  disabled?: boolean
  // What a disabled filter reads instead of a dash.
  shown?: string
}) {
  if (disabled)
    return (
      <span
        aria-disabled
        className={clsx(MENU_BTN, width, 'pointer-events-none inline-flex items-center rounded-lg opacity-40')}
      >
        <MenuLabel name={name} value={shown ?? '—'} />
      </span>
    )
  return (
    <Menu
      title={name}
      labelled
      align="start"
      triggerClass={clsx(MENU_BTN, width)}
      trigger={<MenuLabel name={name} value={options.find(([v]) => v === value)?.[1] ?? ''} />}
      items={options.map(([v, label]) => ({ label, checked: v === value, radio: true, onSelect: () => onChange(v) }))}
    />
  )
}

function TypeGroup() {
  return (
    <KitSection names={TYPES.map(i => i.name)} id="kit-type" title="Text styles" fixed flush>
      {TYPES.map(t => (
        <Item key={t.name} name={t.name} note={t.note}>
          <span className={t.cls}>{t.sample}</span>
          <Caption>{t.spec}</Caption>
        </Item>
      ))}
    </KitSection>
  )
}

type Demo = { g: GroupInfo; theme: ThemeFilter; motion: MotionFilter; fixture: Fixture }

const heroPage = (slug: string) => HERO_PAGES.find(([s]) => s === slug)?.[2] ?? []

function Controls(p: { fixture: Fixture; sections: string[] }) {
  const { Controls } = useKitPart(KIT_PARTS.controls)
  return <Controls {...p} />
}

function Rows(p: { fixture: Fixture }) {
  const { Rows } = useKitPart(KIT_PARTS.rows)
  return <Rows {...p} />
}

function Heroes(p: { title: string; names: string[]; fixture?: Fixture }) {
  const { Heroes } = useKitPart(HEROES)
  return <Heroes {...p} />
}

// Runs its flash once the body above it has committed, so `?item=` and the anchor find their target.
function AnchorFlash() {
  useAnchorFlash()
  return null
}

function Body({ g, theme, motion, fixture }: Demo) {
  switch (g.id) {
    case 'colours':
      return <Colours theme={theme} />
    case 'type':
      return <TypeGroup />
    case 'motion':
      return <Motion theme={theme} motion={motion} />
    case 'controls-actions':
      return <Controls fixture={fixture} sections={['actions']} />
    case 'controls-hints':
      return <Controls fixture={fixture} sections={['hints']} />
    case 'marks':
      return <Controls fixture={fixture} sections={['marks']} />
    case 'blocks-containers':
      return <Controls fixture={fixture} sections={['containers']} />
    case 'blocks-documents':
      return <Controls fixture={fixture} sections={['documents']} />
    case 'leaders-shared':
    case 'leaders-issues':
    case 'leaders-foreman':
    case 'leaders-reviews':
      return <Controls fixture={fixture} sections={[g.id.slice('leaders-'.length)]} />
    case 'task-scene':
    case 'task-parts':
    case 'task-lists':
      return <Controls fixture={fixture} sections={[g.id.slice('task-'.length)]} />
    case 'rows':
      return <Rows fixture={fixture} />
    case 'hero-states':
      return <Heroes title="States" names={heroPage('states')} />
    case 'hero-critter':
    case 'hero-layout':
    case 'hero-spots':
    case 'hero-acts':
    case 'hero-long':
      return <Heroes title={g.title} names={heroPage(g.id.slice('hero-'.length))} />
    case 'crew':
      return <Heroes title="Crew" names={CREW_NAMES} fixture={fixture} />
    case 'patrol-widgets':
    case 'patrol-bodies':
    case 'patrol-areas':
    case 'patrol-repos':
    case 'patrol-instructions-blocks':
    case 'patrol-pins':
      return <Controls fixture={fixture} sections={[g.id.slice('patrol-'.length)]} />
    case 'team':
      return <Controls fixture={fixture} sections={['team-blocks']} />
  }
  return null
}

// The kit's front page: every section with a card per group and its items.
function Overview() {
  return (
    <div className="flex flex-col gap-6">
      {SECTIONS.map(([id, title]) => (
        <section key={id} className="flex flex-col gap-2">
          <h2 className="text-label font-medium tracking-wide text-faint uppercase">{title}</h2>
          <div className="grid grid-cols-[repeat(auto-fill,minmax(16rem,1fr))] gap-2">
            {GROUPS.filter(x => x.section === id).map(x => (
              <a
                key={x.id}
                href={href(...groupRoute(x))}
                className="card flex min-w-0 flex-col gap-1 p-3 hover:bg-hover/60"
              >
                <span className="flex items-center gap-2 text-title font-medium">
                  <x.icon className="size-4 flex-none text-faint" />
                  <span className="min-w-0 flex-1 truncate">{x.parent ? x.parent + ' · ' + x.title : x.title}</span>
                  <span className="text-time font-normal text-faint">{x.names().length}</span>
                </span>
                <span className="line-clamp-2 text-12 text-mute">
                  {x
                    .names()
                    .map(n => n.name)
                    .join(' · ')}
                </span>
              </a>
            ))}
          </div>
        </section>
      ))}
    </div>
  )
}

// Foundations and components, a link per group; the open group lists its items.
function Tree({ g, item }: { g?: GroupInfo; item?: string }) {
  return (
    <nav aria-label="UI kit" className="flex w-52 flex-none flex-col gap-3 text-body">
      {SECTIONS.map(([id, title]) => (
        <div key={id} className="flex flex-col">
          <div className="px-2 pb-1 text-label font-medium tracking-wide text-faint uppercase">{title}</div>
          {GROUPS.filter(x => x.section === id).map((x, i, all) => {
            const open = x.id === g?.id
            const names = open ? x.names() : []
            const head = x.parent && all[i - 1]?.parent !== x.parent
            return (
              <div key={x.id} className={clsx('flex flex-col', x.parent && 'ml-4')}>
                {head && (
                  <div className="-ml-4 flex h-7 items-center gap-2 px-2 text-mute">
                    <x.icon className="size-4 flex-none text-faint" />
                    <span className="min-w-0 flex-1 truncate">{x.parent}</span>
                  </div>
                )}
                <a
                  href={href(...groupRoute(x))}
                  onClick={() => setSearch({ item: null })}
                  aria-current={open && !item ? 'page' : undefined}
                  className={clsx(
                    'flex h-7 items-center gap-2 rounded-md px-2',
                    open ? 'font-medium text-fg' : 'text-mute hover:bg-hover/60 hover:text-fg',
                    open && !item && 'bg-hover',
                  )}
                >
                  {!x.parent && <x.icon className="size-4 flex-none text-faint" />}
                  <span className="min-w-0 flex-1 truncate">{x.title}</span>
                  <span className="text-time text-faint">{x.names().length}</span>
                </a>
                {names.length > 1 &&
                  names.map(n => (
                    <button
                      key={n.name}
                      type="button"
                      aria-current={n.name === item ? 'true' : undefined}
                      onClick={() => put('item', n.name === item ? NONE : n.name, NONE)}
                      className={clsx(
                        'ml-6 flex h-6 cursor-pointer items-center truncate rounded-md px-2 text-left text-12',
                        n.name === item ? 'bg-hover text-fg' : 'text-mute hover:bg-hover/60 hover:text-fg',
                      )}
                    >
                      {n.name}
                    </button>
                  ))}
              </div>
            )
          })}
        </div>
      ))}
    </nav>
  )
}

// A demo column is an `@container` and Lookout when `panel`, else Bridge; `ids` marks the one owning the
// anchors.
function Column({
  name,
  label,
  panel,
  ids,
  item,
  group,
  style,
  className,
  children,
}: {
  name: 'wide' | 'sidebar'
  // The caption's word, Wide or Sidebar unless given.
  label?: string
  panel?: boolean
  ids: boolean
  item?: string
  group: GroupInfo['id']
  style?: CSSProperties
  className?: string
  children: ReactNode
}) {
  const col = useMemo(() => ({ group, item, ids }), [group, item, ids])
  const [width, setWidth] = useState(0)
  const frame = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const el = frame.current
    if (!el) return
    const ro = new ResizeObserver(([e]) => setWidth(Math.round(e.contentRect.width)))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  const sidebar = name === 'sidebar'
  const layout = layoutOf(panel ? 0 : Math.max(width, BRIDGE_AT), false)
  return (
    <PanelContext.Provider value={panel}>
      <LayoutContext.Provider value={layout}>
        <KitColumn.Provider value={col}>
          <div style={style} className={clsx('flex min-w-0 flex-col gap-2', className)}>
            <Caption>
              {label ?? (sidebar ? 'Sidebar' : 'Wide')} · {width}px
            </Caption>
            <div
              ref={frame}
              data-kit-column={name}
              className={clsx(
                '@container flex min-w-0 flex-col gap-3',
                sidebar && 'bg-bg pb-3 shadow-[0_0_0_1px_var(--line)]',
              )}
            >
              {children}
            </div>
          </div>
        </KitColumn.Provider>
      </LayoutContext.Provider>
    </PanelContext.Provider>
  )
}

// The UI kit: its view is the route's group and the query's `item`, `mode`, `fixture`, `theme` and `motion`.
export function Kit({ section, slug }: { section?: string; slug?: string }) {
  const search = useSearch()
  const g = groupOf(section, slug, new URLSearchParams(search).get('item') ?? undefined)
  const home = !section
  const q = useMemo(() => kitState(new URLSearchParams(search), g.id), [search, g.id])
  const s = g.sidebar ? { ...q, mode: 'sidebar' as const } : q
  const canCompare = !home
  const compare = canCompare && new URLSearchParams(search).has('compare')
  const sidebarOnly = g.sidebar && !home ? 'Sidebar only' : undefined
  const modeNote = compare ? 'Compare' : sidebarOnly
  const fixtures = FIXTURES_OF[g.id]
  const fixture = fixtures?.includes(s.fixture) ? s.fixture : 'default'
  useKitTheme(s.theme)

  const body = (
    <MacSpotShown.Provider value={false}>
      <Body g={g} theme={s.theme} motion={s.motion} fixture={fixture} />
    </MacSpotShown.Provider>
  )
  const col = { group: g.id, item: s.item }
  const crumbs = home ? [] : [SECTIONS.find(([id]) => id === g.section)?.[1], g.parent, g.title, s.item].filter(Boolean)

  return (
    <MotionConfig reducedMotion={s.motion === 'off' ? 'always' : 'user'}>
      <div data-motion={s.motion} className="h-full [scrollbar-gutter:stable] overflow-auto">
        <header className="flex items-baseline gap-3 px-6 pt-5 pb-3">
          <h1 className="text-18 font-semibold">
            <a href={href(...KIT_ROUTE)} className="hover:text-accent">
              UI kit
            </a>
          </h1>
          <span className="truncate text-body text-mute">{crumbs.join(' › ')}</span>
          <a href={memberHref('designer')} className="ml-auto text-12h text-mute hover:text-fg">
            Designer
          </a>
        </header>
        <div
          data-kit-toolbar
          className="sticky top-0 z-10 flex flex-wrap items-center gap-2 border-y border-line bg-bg/95 px-6 py-2 backdrop-blur"
        >
          <ThemeSwitch value={s.theme} onChange={v => put('theme', v, 'dark')} />
          <Switch
            label="Motion"
            on={s.motion === 'on'}
            onChange={on => put('motion', on ? 'on' : 'off', 'on')}
            disabled={home || !g.filters.includes('motion')}
          />
          <Filter
            name="Fixture"
            value={fixture}
            options={(fixtures ?? ['default']).map(f => [f, FIXTURE_LABEL[f]])}
            onChange={v => put('fixture', v, 'default')}
            disabled={home || !fixtures}
          />
          <Filter
            name="Mode"
            width="w-44"
            value={s.mode}
            options={MODE_LABEL}
            onChange={v => put('mode', v, 'wide')}
            disabled={home || g.sidebar || compare}
            shown={modeNote}
          />
          <Switch
            label="Compare"
            title="The sidebar before this sketch beside the one after it"
            on={compare}
            onChange={on => setSearch({ compare: on ? '' : null })}
            disabled={!canCompare}
          />
        </div>
        <div className="flex min-w-0 items-start gap-6 px-6 pt-4 pb-8">
          <div className="sticky top-16">
            <Tree g={home ? undefined : g} item={s.item} />
          </div>
          <div className="min-w-0 flex-1">
            {home && <Overview />}
            <Suspense fallback={<Skeleton />}>
              {compare && (
                <div className="flex flex-wrap items-start" style={{ gap: COLUMN_GAP }}>
                  <Before.Provider value>
                    <Column
                      name="sidebar"
                      label="Current"
                      panel
                      ids={false}
                      {...col}
                      style={{ flex: `0 0 ${NARROW_AT}px` }}
                      className="max-w-full"
                    >
                      {body}
                    </Column>
                  </Before.Provider>
                  <Column
                    name="sidebar"
                    label="Updated"
                    panel
                    ids
                    {...col}
                    style={{ flex: `0 0 ${NARROW_AT}px` }}
                    className="max-w-full"
                  >
                    {body}
                  </Column>
                </div>
              )}
              {!home && !compare && s.mode === 'wide' && (
                <Column name="wide" panel={false} ids {...col}>
                  {body}
                </Column>
              )}
              {!home && !compare && s.mode === 'sidebar' && (
                <Column name="sidebar" panel ids {...col} style={{ width: NARROW_AT }} className="max-w-full">
                  {body}
                </Column>
              )}
              {!home && !compare && s.mode === 'wide+sidebar' && (
                <div className="flex flex-wrap items-start" style={{ gap: COLUMN_GAP }}>
                  <Column name="wide" panel={false} ids {...col} style={{ flex: `1 1 ${BRIDGE_AT}px` }}>
                    {body}
                  </Column>
                  <Column
                    name="sidebar"
                    panel
                    ids={false}
                    {...col}
                    style={{ flex: `0 0 ${NARROW_AT}px` }}
                    className="max-w-full"
                  >
                    {body}
                  </Column>
                </div>
              )}
              <AnchorFlash />
            </Suspense>
          </div>
        </div>
      </div>
    </MotionConfig>
  )
}
