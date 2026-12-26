import { Suspense, useMemo, useState, type ReactNode } from 'react'

import { Hold } from '../../app/changes'
import { PanelContext } from '../../lib/route'
import { Empty, Section } from '../../ui/section'
import { Spark } from '../../ui/spark'
import { WideGrid } from '../../ui/widget'
import { Dot } from '../../ui/marks'
import { Skeleton } from '../../ui/skeleton'
import { ShowMore } from '../../ui/windowed-list'
import { shownRows } from '../../lib/rows'
import { AreaCritter } from '../areas/areas'
import { PatrolSection } from '../areas/page'
import { SecurityChecks, SecurityCount } from '../../features/security'
import { UsagePanel } from '../areas/usage'
import { ConfigPreview } from '../config-columns'
import { DeskPlans } from '../plans'
import { SettingsPreview } from '../settings-columns'
import { Critters } from '../team'
import { MultiSelect } from '../instructions/multi-select'
import { AgentList, AgentSelect } from '../../ui/agent-select'
import {
  ActivityView,
  ActivityWidget,
  ConfigBody,
  ConfigLoad,
  ConfigModeToggle,
  ConfigPage,
  EngineWidget,
  Captures,
  DayBlock,
  LazyPatrolDesk,
  RuntimeReply,
  RuntimeSection,
  RuntimeWidget,
  NoticeAlerts,
  PatrolBlockPage,
  type ConfigMode,
} from '../../features/app'
import { CheckLine } from '../patrol/checks'
import { CheckRuns } from '../patrol/check-runs'
import { Cleanup } from '../patrol/cleanup'
import { DeliveriesBody, DeliveriesPage, DeliveryList, SubscriptionList, SubscriptionsPage } from '../../features/bus'
import { EventsPage } from '../../features/events'
import { Tables, Disk } from '../../features/store'
import { Load } from '../../features/machine'
import { PowerPanel, PowerWidget } from '../../features/docker'
import { FeaturesBody } from '../patrol/features'
import { FeaturePicks } from '../patrol/feature-map'
import { GarageWidget, HuntPanel } from '../../features/errors'
import { ExitLost } from '../../api/jobrun'
import { ListDetail, PickHint, type ListDesk } from '../../ui/list-detail'
import { RecordLink } from '../../ui/record-link'
import { PaneHead, RecordBody, RecordDeleted } from '../patrol/record'
import { RecordPeekCard } from '../../ui/record-links'
import { JobRuns } from '../patrol/job-runs'
import { JobLine, JobRefresh } from '../patrol/jobs'
import { PatrolRow, Reason } from '../patrol/row'
import { RepoCard, ReposList } from '../../features/repositories'
import { type Fixture } from '../../features/page'
import {
  CATALOG_FEATURE,
  CATALOG_MEMBER,
  CATALOG_OWN,
  PIN_ACCOUNT_2X1_FOUR,
  PIN_ACCOUNT_NEAR,
  PIN_ACCOUNT_OK,
  PIN_ACCOUNT_REJECTED,
  PIN_ACCOUNT_THREE,
  PIN_CRITTER_1X1,
  PIN_CRITTER_L,
  PIN_FEATURE_1X1,
  PIN_OVERFLOW,
  PIN_OWN_FAIL,
  PIN_OWN_OFF,
  PIN_PAGE,
  PIN_PAGE_2X1,
  PIN_RECORD_2X1,
  PINS_EACH,
  PINS_EDGE_WIDE,
  PINS_LONG,
  PINS_MANY,
  PINS_NONE,
  PINS_OWN,
  PINS_SIZES,
  gridCls,
  PinCatalog,
  PinEditBar,
  PinsBlock,
  SizePicker,
  PinsSkeleton,
  PinsWidget,
  PinWidget,
  type PinFold,
  type PinPlace,
  type PinView,
} from '../../features/pins'
import { LONG_TEXT } from './fixtures'
import { Caption } from './item'
import { OnBoard, State } from './leaders'
import {
  HOLD_RELOADS,
  manyDeliveries,
  manySubscriptions,
  PAGE_EVENTS,
  pageDeliveries,
  pageSubscriptions,
  PAGE_CAUSES,
  patrolBoard,
  patrolCaptures,
  patrolConfig,
  patrolDeliveries,
  patrolRuntime,
  patrolTab,
} from './page-fixtures'

import type { Page as RunPage, Run } from '../../api/jobrun'
import type { PinView as ServedPin } from '../../api/pins'
import type { CheckRun, CheckRunPage, RecordView } from '../../api/web'
import type { ListPage } from '../../lib/hash'
import type { Board } from '../../lib/types'

const LOAD_ERROR = 'patrol not answering: Failed to fetch'

const Box = ({ children }: { children: ReactNode }) => (
  <div className="max-w-[640px] min-w-0 overflow-hidden rounded-lg border border-line">{children}</div>
)

const Page = ({ children }: { children: ReactNode }) => (
  <div className="flex max-w-[640px] min-w-0 flex-col">{children}</div>
)

const Wide = ({ children }: { children: ReactNode }) => (
  <div className="max-w-5xl min-w-0">
    <WideGrid>{children}</WideGrid>
  </div>
)

// The Runtime body of the fixture, its goroutine list folded and, where there is a reading, open; then the folded section.
function RuntimeStates({ fixture }: { fixture: Fixture }) {
  const { reading, err } = patrolRuntime(fixture)
  const tab = patrolTab(fixture)
  return (
    <>
      <State name="the section's body">
        <Box>
          <RuntimeReply reading={reading} err={err} tab={tab} />
        </Box>
      </State>
      {reading && (
        <State name="the whole goroutine list open">
          <Box>
            <RuntimeReply reading={reading} err={err} tab={tab} expanded />
          </Box>
        </State>
      )}
      <State name="the last 24 hours: a sparkline per series, a mark for each reload">
        <Box>
          <DayBlock day={KIT_DAY} />
        </Box>
      </State>
      <State name="folded under Engine: its header reads the uptime once">
        <Box>
          <RuntimeSection />
        </Box>
      </State>
    </>
  )
}

// A day of minutes with a daily wave, one reload at the third hour.
const KIT_DAY = {
  points: Array.from({ length: 24 * 60 }, (_, k) => {
    const wave = (k % 180) / 180
    return {
      at: 1_700_000_000 + k * 60,
      goroutines: 300 + Math.round(120 * wave),
      heap_live: 40e6 + 20e6 * wave,
      alloc_rate: 2e6 + 3e6 * wave,
      pool_waits: Math.floor(k / 6),
      longest_hold_ms: Math.round(20 + 400 * wave * wave),
    }
  }),
  starts: [1_700_000_000 + 3 * 3600],
}

// The captures block of the fixture: the newest open, the groups folded to their top rows.
function CapturesStates({ fixture }: { fixture: Fixture }) {
  return (
    <State name="under the Runtime body: the newest capture open">
      <Box>
        <Captures {...patrolCaptures(fixture)} onOpen={() => undefined} />
      </Box>
    </State>
  )
}

function ModeDemo() {
  const [mode, setMode] = useState<ConfigMode>('all')
  return <ConfigModeToggle value={mode} onChange={setMode} />
}

function PickDemo({ items, first }: { items: string[]; first?: string }) {
  const [picked, setPicked] = useState(items.slice(0, 2))
  const flip = (x: string) => setPicked(picked.includes(x) ? picked.filter(y => y !== x) : [...picked, x])
  return <MultiSelect items={items} picked={picked} onPick={flip} placeholder="Every repo" first={first} />
}

function AgentSelectDemo({ items, picked: start, single }: { items: string[]; picked: string[]; single?: boolean }) {
  const [picked, setPicked] = useState(start)
  const flip = (x: string) => setPicked(p => (p.includes(x) ? p.filter(y => y !== x) : [...p, x]))
  return (
    <AgentSelect items={items} picked={picked} onPick={flip} placeholder="Everyone patrol launches" single={single} />
  )
}

function AgentListDemo({ items }: { items: string[] }) {
  const [picked, setPicked] = useState(items[0] ?? '')
  return (
    <div className="w-fit rounded-xl border border-line bg-panel p-1.5">
      <AgentList items={['', ...items]} picked={picked} onPick={a => setPicked(a === picked ? '' : a)} />
    </div>
  )
}

function ConfigStates({ fixture }: { fixture: Fixture }) {
  const view = patrolConfig(fixture)
  if (fixture === 'loading')
    return (
      <>
        <State name="ConfigLoad: loading">
          <Box>
            <ConfigLoad view={null} err="" />
          </Box>
        </State>
        <State name="ConfigPage: its read never settles in the kit">
          <Page>
            <ConfigPage />
          </Page>
        </State>
      </>
    )
  if (!view)
    return (
      <State name="ConfigLoad: the read failed">
        <Box>
          <ConfigLoad view={null} err={LOAD_ERROR} />
        </Box>
      </State>
    )
  return (
    <>
      <State name="all values, opened">
        <Box>
          <ConfigBody view={view} opened />
        </Box>
      </State>
      <State name="set in the file">
        <Box>
          <ConfigBody view={view} mode="set" opened />
        </Box>
      </State>
    </>
  )
}

// The newest `size` rows of a longer list, and the Show more M under them.
const windowOf = <T,>(rows: T[], size: number) => rows.slice(0, size)
const MoreOf = ({ rows, size }: { rows: unknown[]; size: number }) => (
  <ShowMore hidden={rows.length - size} busy={false} onShow={() => {}} />
)

function DeliveriesStates({ fixture }: { fixture: Fixture }) {
  const data = patrolDeliveries(fixture)
  return (
    <>
      <State name={data ? 'the list' : 'loading: nothing drawn'}>
        <Box>
          <DeliveriesBody data={data} err="" />
        </Box>
      </State>
      <State name="past the window: Show more M">
        <Box>
          <DeliveriesBody
            data={windowOf(manyDeliveries(), shownRows())}
            err=""
            more={<MoreOf rows={manyDeliveries()} size={shownRows()} />}
          />
        </Box>
      </State>
      <State name="loading: the Skeleton the page draws">
        <Box>
          <Skeleton />
        </Box>
      </State>
      <State name="the poll failed">
        <Box>
          <DeliveriesBody data={null} err={LOAD_ERROR} />
        </Box>
      </State>
      {fixture === 'loading' && (
        <State name="DeliveriesPage: its poll never settles in the kit">
          <Page>
            <DeliveriesPage />
          </Page>
        </State>
      )}
    </>
  )
}

// A delivery list in a ListDetail at wide and in the 430px panel: nothing picked, a row picked, its record gone.
function ListDetailStates({ fixture }: { fixture: Fixture }) {
  const rows = (pageDeliveries(fixture) ?? []).filter(d => d.source === 'delivery').slice(0, 4)
  const id = String(rows[0]?.id ?? 1)
  const rec: RecordView = {
    table: 'delivery',
    id,
    owner: 'bus',
    fields: [
      { name: 'id', type: 'INTEGER', value: Number(id) },
      { name: 'kind', type: 'TEXT', value: rows[0]?.kind ?? 'message' },
      { name: 'sender', type: 'TEXT', value: rows[0]?.sender ?? 'patrol' },
      { name: 'body', type: 'TEXT', value: rows[0]?.body ?? 'pipeline passed' },
    ],
    in: [],
  }
  const aside = <PickHint />
  const detail = (_a: string, gone: boolean) =>
    gone ? (
      <RecordDeleted table="delivery" id={id} rec={rec} aside={aside} />
    ) : (
      <RecordBody
        rec={rec}
        head={<PaneHead table="delivery" id={id} kind={rows[0]?.kind ?? 'message'} aside={aside} />}
      />
    )
  const states: [string, { anchor: string; gone?: boolean }][] = [
    ['nothing picked: the list at full width', { anchor: '' }],
    ['a row picked: the record on the right', { anchor: 'delivery-' + id }],
    ['the picked record is gone: the deleted look', { anchor: 'delivery-' + id, gone: true }],
  ]
  return (
    <>
      {[false, true].flatMap(panel =>
        states.map(([name, fixed]) => (
          <State key={name + panel} name={`${panel ? '430px panel' : 'wide'} · ${name}`}>
            <PanelContext.Provider value={panel}>
              <div className={panel ? 'max-w-[430px]' : 'max-w-[72rem]'}>
                <ListDetail detail={detail} fixed={fixed}>
                  <div className={panel ? undefined : 'card overflow-hidden'}>
                    <DeliveryList rows={rows} />
                  </div>
                </ListDetail>
              </div>
            </PanelContext.Provider>
          </State>
        )),
      )}
      <State name="in a desk · a row picked: short rows, both columns scroll in the panel">
        <PanelContext.Provider value={false}>
          <div className="flex h-[24rem] max-w-[72rem] flex-col">
            <ListDetail detail={detail} fixed={{ anchor: 'delivery-' + id }} desk={{ wide: false }}>
              <DeliveryList rows={rows} />
            </ListDetail>
          </div>
        </PanelContext.Provider>
      </State>
    </>
  )
}

function SubscriptionStates({ fixture }: { fixture: Fixture }) {
  const rows = pageSubscriptions(fixture)
  return (
    <>
      <State name={rows ? 'open, fixed, failed and closed' : 'loading: nothing drawn'}>
        <Box>
          <SubscriptionList rows={rows ?? []} />
        </Box>
      </State>
      <State name="past the window: Show more M">
        <Box>
          <SubscriptionList
            rows={windowOf(manySubscriptions(), shownRows())}
            more={<MoreOf rows={manySubscriptions()} size={shownRows()} />}
          />
        </Box>
      </State>
      <State name="loading: the Skeleton the page draws">
        <Box>
          <Skeleton />
        </Box>
      </State>
      <State name="the poll failed">
        <Box>
          <div className="px-3 py-2">
            <Reason>{LOAD_ERROR}</Reason>
          </div>
        </Box>
      </State>
      {fixture === 'loading' && (
        <State name="SubscriptionsPage: its poll never settles in the kit">
          <Page>
            <SubscriptionsPage />
          </Page>
        </State>
      )}
    </>
  )
}

const EVENT_BARS = [
  ['compact bar', ''],
  ['agent chosen', 'steward'],
] as const

function EventsStates({ fixture }: { fixture: Fixture }) {
  return (
    <>
      {EVENT_BARS.map(([name, agent]) => (
        <State key={name} name={name}>
          <Page>
            <PanelContext.Provider value>
              <EventsPage events={fixture === 'empty' || fixture === 'loading' ? [] : PAGE_EVENTS} agent={agent} />
            </PanelContext.Provider>
          </Page>
        </State>
      ))}
    </>
  )
}

function PatrolRows({ fixture }: { fixture: Fixture }) {
  const long = fixture === 'long'
  const title = long ? 'reconciliation · ' + LONG_TEXT : 'reconciliation'
  return (
    <Box>
      <PatrolRow lead={<Dot tone="done" />} title={title} right={<span className="text-mute">ok</span>} />
      <PatrolRow lead={<Dot tone="work" pulse />} title={title} titleClass="font-mono" right="running">
        <div className="text-12 text-mute">every 30m · keeper</div>
      </PatrolRow>
      {(fixture === 'failing' || long) && (
        <PatrolRow lead={<Dot tone="fail" />} title={title} right="error">
          <Reason>{long ? LONG_TEXT : 'exit status 1'}</Reason>
        </PatrolRow>
      )}
    </Box>
  )
}

const none = (what: string) => <Caption>{what}</Caption>

// The sidebar's column, 430px, as the panel draws it.
const Column = ({ children }: { children: ReactNode }) => (
  <div className="w-[430px] max-w-full min-w-0 overflow-hidden rounded-lg border border-line">
    <PanelContext.Provider value>{children}</PanelContext.Provider>
  </div>
)

const pinsOf = (fixture: Fixture) => {
  if (fixture === 'empty') return PINS_NONE
  if (fixture === 'long') return PINS_LONG
  return PINS_MANY
}

// A stand-in for the Garage row the block sits above or below.
const GarageStandIn = () => (
  <div className="flex h-9 items-center border-b border-line px-3 text-12 font-semibold tracking-wide text-mute uppercase">
    Garage
  </div>
)

function PinsDemo({
  pins,
  place,
  fold = 'folds',
  editing: start = false,
}: {
  pins: PinView[]
  place: PinPlace
  fold?: PinFold
  editing?: boolean
}) {
  const [editing, setEditing] = useState(start)
  const block = (
    <PinsBlock
      pins={pins}
      order={pins.map(p => p.id)}
      place={place}
      fold={fold}
      editing={editing}
      onEdit={() => setEditing(true)}
      onDone={() => setEditing(false)}
    />
  )
  return (
    <Column>
      {place === 'top' && block}
      <GarageStandIn />
      {place === 'bottom' && block}
    </Column>
  )
}

const pagePin = (id: number, page: string, name: string, cols: number): ServedPin => ({
  id,
  page,
  route: 'patrol/feature/' + name,
  kind: 'feature',
  label: name,
  widget: 'feature',
  name: 'Feature',
  cols,
  rows: 1,
  sizes: ['1x1', '2x1', '2x2'],
  size: 's',
  body: { tone: 'done', head: { title: name }, parts: [{ kind: 'line', spans: [{ text: 'ready', tone: 'done' }] }] },
})

const DESK_PINS: ServedPin[] = [
  pagePin(11, 'patrol', 'tasks', 1),
  { ...pagePin(12, 'patrol', 'store', 2), actions: [{ cmd: 'refresh', args: { jobs: ['free'] }, label: 'Refresh' }] },
  { ...pagePin(13, 'patrol', 'bus', 2), rows: 2 },
  pagePin(14, 'patrol', 'reviews', 2),
]

const HERO_ACTS = [{ label: 'Restart', confirm: 'Rebuild patrol?', onSelect: () => {} }]

// A list of the activity view from the fixtures, nothing picked.
function KitList({ page, desk }: { page: ListPage; desk: ListDesk }) {
  const rows = {
    deliveries: () => <DeliveryList rows={pageDeliveries('default') ?? []} />,
    subscriptions: () => <SubscriptionList rows={pageSubscriptions('default') ?? []} />,
    events: () => none('the journal is not read in the kit'),
    calls: () => none('the calls are not read in the kit'),
  }
  return (
    <>
      <div className="flex flex-none justify-end px-3 pb-2">{desk.end}</div>
      <ListDetail detail={() => undefined} fixed={{ anchor: '' }} desk={desk}>
        {rows[page]()}
      </ListDetail>
    </>
  )
}

function DeskOn({ name, b, pick }: { name: string; b: Board; pick?: string }) {
  const [q, setQ] = useState('')
  return (
    <State name={name}>
      <OnBoard b={b}>
        <div className="@container flex h-[40rem] min-w-0 flex-col">
          <Suspense fallback={<Skeleton />}>
            <LazyPatrolDesk
              q={q}
              setQ={setQ}
              heroActs={HERO_ACTS}
              critters={<Critters desk />}
              plans={<DeskPlans />}
              settings={<SettingsPreview />}
              config={<ConfigPreview />}
              list={(page, desk) => <KitList page={page} desk={desk} />}
              keys={false}
              pick={pick}
            />
          </Suspense>
        </div>
      </OnBoard>
    </State>
  )
}

function DeskDemo({ fixture }: { fixture: Fixture }) {
  const boards = useMemo(() => {
    const b = patrolBoard(fixture)
    const pins = (place: PinPlace, items: ServedPin[]) => ({ place, fold: 'folds', items })
    const calm = { causes: [], errors: [], alerts: [], checks: [], jobs: [], other_jobs: [] }
    const causes = Array.from({ length: 6 }, (_, n) => PAGE_CAUSES.map((c, k) => ({ ...c, id: `kit-${n}-${k}` })))
    return {
      full: { ...b, pins: pins('top', fixture === 'empty' ? [] : DESK_PINS) },
      calm: { ...b, ...calm, features: (b.features ?? []).filter(f => f.ready), pins: pins('top', []) },
      bottom: { ...b, pins: pins('bottom', DESK_PINS) },
      long: { ...b, causes: causes.flat(), pins: pins('top', DESK_PINS) },
    }
  }, [fixture])
  return (
    <PanelContext.Provider value={false}>
      <div className="flex min-w-0 flex-col gap-3">
        <DeskOn name="the views, a picked Garage row with its actions and its feed" b={boards.full} />
        <DeskOn
          name="Pins picked: every pin as a widget, with and without actions"
          b={boards.full}
          pick="section:pins"
        />
        <DeskOn name="Instructions picked" b={boards.full} pick="section:instructions" />
        <DeskOn name="Critters picked" b={boards.full} pick="section:critters" />
        <DeskOn name="Deliveries picked in activity: the whole list" b={boards.full} pick="link:deliveries" />
        <DeskOn name="no problem" b={boards.calm} />
        <DeskOn name="Pages at the bottom, by the pins' Place" b={boards.bottom} />
        <DeskOn name="a long Garage behind Show more" b={boards.long} />
      </div>
    </PanelContext.Provider>
  )
}

function PinsStates({ fixture }: { fixture: Fixture }) {
  const pins = pinsOf(fixture)
  const some = pins.length ? pins : PINS_EACH
  return (
    <>
      <State name="Top: under the hero, above Garage; the pencil opens edit mode">
        <PinsDemo pins={pins} place="top" />
      </State>
      <State name="Bottom: under Garage and the rows of Patrol">
        <PinsDemo pins={pins} place="bottom" />
      </State>
      <State name="Folds: the PINS head folds the whole block on click">
        <PinsDemo pins={pins} place="top" fold="folds" />
      </State>
      <State name="Static: every widget, no fold">
        <PinsDemo pins={pins} place="top" fold="static" />
      </State>
      <State name="edit mode: select, drag the whole widget; size and trash; Place, Fold, Done">
        <PinsDemo pins={some} place="top" fold="static" editing />
      </State>
      <State name="the empty block">
        <PinsDemo pins={PINS_NONE} place="top" />
      </State>
      <State name="the empty block in edit mode">
        <PinsDemo pins={PINS_NONE} place="top" editing />
      </State>
      <State name="a Section with a long count: the title whole, the count cut, its full text in the tip">
        <Column>
          <Section
            id="kit-long-count"
            title="Garage"
            count="1 broken · 1 running · 4 new · 1 issue · 4 fix · 2 fine"
            fixed
          >
            <Empty compact>rows</Empty>
          </Section>
        </Column>
      </State>
    </>
  )
}

const GridOf = ({ children }: { children: ReactNode }) => (
  <div className="@container">
    <div className={gridCls(6)}>{children}</div>
  </div>
)

const sized = (p: PinView, cols: 2 | 4): PinView => ({ ...p, cols, rows: 1 })

function PinWidgetStates({ fixture }: { fixture: Fixture }) {
  const pins = fixture === 'long' ? PINS_LONG : PINS_SIZES
  return (
    <>
      <State name="every kind at every size, square cells, 6 columns">
        <Column>
          <GridOf>
            {pins.map(p => (
              <PinWidget key={p.id} pin={p} />
            ))}
          </GridOf>
        </Column>
      </State>
      <State name="a feature’s own pins after its default one, at 1x1 and 2x1: a count, a check, a fail mark; at 4x1 a button, then the same one inert with its reason">
        <Column>
          <GridOf>
            {[...PINS_OWN, sized(PIN_OWN_FAIL, 4), sized(PIN_OWN_OFF, 4)].map(p => (
              <PinWidget key={`${p.id}-${p.cols}`} pin={p} />
            ))}
          </GridOf>
        </Column>
      </State>
      <State name="less room than content: the bottom-right widget’s Peek open over a clipping panel">
        <Column>
          <div className="h-[150px] overflow-hidden">
            <GridOf>
              {PINS_EDGE_WIDE.map((p, i) => (
                <PinWidget key={p.id} pin={p} open={i === PINS_EDGE_WIDE.length - 1} />
              ))}
            </GridOf>
          </div>
        </Column>
      </State>
      <State name="the same at wide: 6 columns in a scroll box">
        <Wide>
          <div className="h-[214px] overflow-y-auto">
            <GridOf>
              {PINS_EDGE_WIDE.map((p, i) => (
                <PinWidget key={p.id} pin={p} open={i === PINS_EDGE_WIDE.length - 1} />
              ))}
            </GridOf>
          </div>
        </Wide>
      </State>
      <State name="the account widget of claude/NAME and the claude summary: live and ready, not ready, not live, summary, at 2x1, 4x1 and 4x2">
        <Column>
          <GridOf>
            {[PIN_ACCOUNT_OK, PIN_ACCOUNT_NEAR, PIN_ACCOUNT_REJECTED, PIN_ACCOUNT_THREE].flatMap((p, i) => [
              <PinWidget key={p.id} pin={{ ...p, cols: 4, rows: 1 }} />,
              <PinWidget key={'a' + i} pin={{ ...p, id: p.id + 10, cols: 2, rows: 1 }} />,
              <PinWidget key={'b' + i} pin={{ ...p, id: p.id + 20, cols: 4, rows: 2 }} />,
            ])}
            <PinWidget pin={PIN_ACCOUNT_2X1_FOUR} />
            <PinWidget pin={PIN_FEATURE_1X1} />
            <PinWidget pin={PIN_CRITTER_1X1} />
            <PinWidget pin={{ ...PIN_CRITTER_L, cols: 2, rows: 2 }} />
            <PinWidget pin={PIN_PAGE_2X1} />
            <PinWidget pin={PIN_RECORD_2X1} />
            <PinWidget pin={{ ...PIN_PAGE, id: 71, cols: 4, rows: 1 }} />
          </GridOf>
        </Column>
      </State>
      <State name="edit mode: the selected widget ringed, the picker and trash under the grid">
        <PinsDemo pins={pins.slice(0, 8)} place="top" fold="static" editing />
      </State>
      <State name="the size picker: the kind's sizes with the current one marked; inert One size on a widget with one">
        <Column>
          <PinEditBar pin={pins[0]} />
          <PinEditBar pin={{ ...pins[0], sizes: [{ cols: 1, rows: 1 }] }} />
        </Column>
      </State>
      <State name="trash at rest, then armed after the first click (two clicks remove)">
        <Column>
          <PinEditBar pin={pins[0]} />
          <PinEditBar pin={pins[0]} armed />
        </Column>
      </State>
    </>
  )
}

// 100 attempts of a check every 30s, newest first: a drop and its recovery among the newest ten.
function kitCheckRuns(before: number): Promise<CheckRunPage> {
  const now = Math.floor(Date.now() / 1000)
  const all: CheckRun[] = Array.from({ length: 100 }, (_, i) => {
    const down = i > 3 && i <= 6
    return {
      id: 100 - i,
      at: now - 12 - i * 30,
      state: down ? 'down' : 'up',
      ok: !down,
      output: down ? 'dial api.example:443: i/o timeout' : '',
      changed: i === 3 || i === 6,
    }
  })
  const below = all.filter(r => !before || r.id < before)
  return Promise.resolve({ runs: below.slice(0, 20), total: all.length })
}

// Patrol's widgets, bodies, areas, repos and instructions blocks on the fixture board, shaped by the fixture.
export function patrolDemo(name: string, fixture: Fixture): ReactNode {
  const b = patrolBoard(fixture)
  const node = demo(name, fixture, b)
  return node === undefined ? undefined : <OnBoard b={b}>{node}</OnBoard>
}

function demo(name: string, fixture: Fixture, b: Board): ReactNode {
  const checks = b.checks ?? []
  const features = b.features ?? []
  switch (name) {
    case 'GarageWidget':
      return (
        <>
          <State name="compact">
            <Wide>
              <GarageWidget b={b} />
            </Wide>
          </State>
          <State name="expanded">
            <Wide>
              <GarageWidget b={b} mode="full" collapse={['patrol']} />
            </Wide>
          </State>
        </>
      )
    case 'ActivityWidget':
      return (
        <Wide>
          <ActivityWidget b={b} />
        </Wide>
      )
    case 'EngineWidget':
      return (
        <>
          <State name="compact">
            <Wide>
              <EngineWidget b={b} />
            </Wide>
          </State>
          <State name="expanded">
            <Wide>
              <EngineWidget b={b} mode="full" collapse={['patrol']} />
            </Wide>
          </State>
        </>
      )
    case 'RuntimeWidget':
      return (
        <>
          <State name="compact">
            <Wide>
              <RuntimeWidget />
            </Wide>
          </State>
          <State name="expanded">
            <Wide>
              <RuntimeWidget mode="full" collapse={['patrol']} />
            </Wide>
          </State>
        </>
      )
    case 'PinWidget':
      return <PinWidgetStates fixture={fixture} />
    case 'PinsBlock':
      return <PinsStates fixture={fixture} />
    case 'PinsWidget':
      return (
        <>
          <State name="wide: a grid of 6 columns, every pin, no open link">
            <Wide>
              <PinsWidget pins={pinsOf(fixture)} />
            </Wide>
          </State>
          <State name="wide, every kind at every size">
            <Wide>
              <PinsWidget pins={PINS_SIZES} mode="full" />
            </Wide>
          </State>
          <State name="expanded">
            <Wide>
              <PinsWidget pins={PINS_EACH} mode="full" collapse={['patrol']} />
            </Wide>
          </State>
          <State name="few pins">
            <Wide>
              <PinsWidget pins={PINS_EACH.slice(0, 3)} />
            </Wide>
          </State>
          <State name="edit mode: Place and Fold above the grid, select, drag the whole widget">
            <Wide>
              <PinsWidget
                pins={PINS_EACH}
                order={PINS_EACH.map(p => p.id)}
                place="top"
                fold="folds"
                editing
                onDone={() => {}}
              />
            </Wide>
          </State>
        </>
      )
    case 'PinPeek':
      return (
        <State name="a 1x1 docker feature: its rest and the kind in a Peek, in a portal">
          <Column>
            <GridOf>
              <PinWidget pin={PIN_OVERFLOW} open />
            </GridOf>
          </Column>
        </State>
      )
    case 'SizePicker':
      return (
        <div className="flex flex-col gap-3">
          <State name="three sizes, the current one marked">
            <Column>
              <div className="p-2">
                <SizePicker pin={PINS_SIZES[4]} />
              </div>
            </Column>
          </State>
          <State name="one size: inert, One size">
            <Column>
              <div className="p-2">
                <SizePicker pin={{ ...PINS_SIZES[4], sizes: [{ cols: 1, rows: 1 }] }} />
              </div>
            </Column>
          </State>
        </div>
      )
    case 'PinEditBar':
      return (
        <div className="flex flex-col gap-3">
          <State name="trash at rest">
            <Column>
              <PinEditBar pin={PINS_SIZES[4]} />
            </Column>
          </State>
          <State name="trash armed after the first click, in fail">
            <Column>
              <PinEditBar pin={PINS_SIZES[4]} armed />
            </Column>
          </State>
        </div>
      )
    case 'PinCatalog':
      return (
        <div className="flex flex-col gap-3">
          <State name="a feature page: its widgets at the page's own size, each with its name, a size select and a Pin icon, no trash">
            <Column>
              <PinCatalog pins={CATALOG_FEATURE} />
            </Column>
          </State>
          <State name="a local feature: the default pin first, then its own ones">
            <Column>
              <PinCatalog pins={CATALOG_OWN} />
            </Column>
          </State>
          <State name="a member page">
            <Column>
              <PinCatalog pins={CATALOG_MEMBER} />
            </Column>
          </State>
        </div>
      )
    case 'PinsSkeleton':
      return (
        <Column>
          <PinsSkeleton />
        </Column>
      )
    case 'PowerWidget':
      return (
        <Wide>
          <PowerWidget b={b} />
        </Wide>
      )
    case 'NoticeAlerts':
      return (
        <Box>
          <NoticeAlerts
            b={{
              ...b,
              alerts: [
                {
                  id: 'usage:work',
                  text: 'usage: work account: work five_hour 91%; nothing new starts by itself',
                  notice: true,
                },
              ],
            }}
          />
        </Box>
      )
    case 'PatrolBlockPage':
      return (
        <div className="flex h-[52rem] max-w-6xl min-w-0 flex-col">
          <PatrolBlockPage view="engine" />
        </div>
      )
    case 'PatrolDesk':
      return <DeskDemo fixture={fixture} />
    case 'PatrolRow':
      return <PatrolRows fixture={fixture} />
    case 'ActivityView':
      return (
        <Page>
          <ActivityView
            deliveries={patrolDeliveries(fixture)}
            subscriptions={pageSubscriptions(fixture)}
            id="kit-activity-view"
            fixed
          />
        </Page>
      )
    case 'EventsPage':
      return <EventsStates fixture={fixture} />
    case 'RuntimeReply':
      return <RuntimeStates fixture={fixture} />
    case 'Captures':
      return <CapturesStates fixture={fixture} />
    case 'Hold':
      return (
        <Box>
          {HOLD_RELOADS.map(r => {
            const name = r.issue ? 'reload after an issue: links it' : 'reload after a land: no link'
            return (
              <State key={name} name={name}>
                <Hold issue={r.issue} />
              </State>
            )
          })}
        </Box>
      )
    case 'DeliveryList':
      return (
        <>
          <State name="the open deliveries">
            <Box>
              <DeliveryList rows={patrolDeliveries(fixture) ?? []} />
            </Box>
          </State>
          <State name="the Deliveries page: open, failed, settled and cancelled">
            <Box>
              <DeliveryList rows={pageDeliveries(fixture) ?? []} empty="No delivery matches." />
            </Box>
          </State>
        </>
      )
    case 'DeliveriesBody':
      return <DeliveriesStates fixture={fixture} />
    case 'ListDetail':
      return <ListDetailStates fixture={fixture} />
    case 'SubscriptionList':
      return <SubscriptionStates fixture={fixture} />
    case 'CheckLine':
      return checks.length ? (
        <>
          <State name="labelled: period, last attempt, features and output">
            <Box>
              {checks.map(c => (
                <CheckLine key={c.name} c={c} load={kitCheckRuns} />
              ))}
            </Box>
          </State>
          <State name="under a feature: Run now as an icon, History open">
            <Box>
              <CheckLine c={checks[0]} iconRun load={kitCheckRuns} defaultOpen />
            </Box>
          </State>
        </>
      ) : (
        none('no check')
      )
    case 'CheckRuns': {
      const cells: [string, (before: number) => Promise<CheckRunPage>][] = [
        ['the list open with state changes, Show more N', kitCheckRuns],
        ['no attempts yet', () => Promise.resolve({ runs: [], total: 0 })],
        ['a read error', () => Promise.reject(new Error('read failed'))],
      ]
      return (
        <div className="flex max-w-md flex-col gap-4">
          {cells.map(([name, load]) => (
            <State key={name} name={name}>
              <CheckRuns check="internet" load={load} />
            </State>
          ))}
        </div>
      )
    }
    case 'FeaturesBody':
      return features.length ? (
        <Box>
          <FeaturesBody b={b} />
        </Box>
      ) : (
        none('no feature: nothing drawn')
      )
    case 'FeaturePicks':
      return features.length ? (
        <Box>
          <FeaturePicks b={b} />
        </Box>
      ) : (
        none('no feature: nothing drawn')
      )
    case 'PowerPanel':
      return (
        <>
          {['docker', 'kind', 'gauge'].map(unit => (
            <State key={unit} name={unit}>
              <Box>
                <PowerPanel b={b} name={unit} />
              </Box>
            </State>
          ))}
        </>
      )
    case 'JobLine':
      return b.jobs.length ? (
        <Box>
          {b.jobs.map(j => (
            <JobLine key={j.name} j={j} areas={b.areas} />
          ))}
        </Box>
      ) : (
        none('no job: nothing drawn')
      )
    case 'JobRuns': {
      const now = Math.floor(Date.now() / 1000)
      const run = (id: number, exit: number, ago: number, error?: string): Run => ({
        id,
        job: 'disk',
        owner: 'patrol',
        started: now - ago,
        ended: now - ago + 12,
        exit,
        error,
      })
      const runs = [run(9, 1, 300, 'exit 1'), run(8, ExitLost, 4000), run(7, 0, 9000)]
      const rec: RecordView = {
        table: 'job_run',
        id: '9',
        owner: 'jobs',
        fields: [
          { name: 'status', type: 'TEXT', value: 'failed' },
          { name: 'exit', type: 'INTEGER', value: 1 },
          { name: 'started', type: 'INTEGER', value: now - 300 },
          { name: 'ended', type: 'INTEGER', value: now - 288 },
          { name: 'took', type: 'INTEGER', value: 12000 },
          { name: 'error', type: 'TEXT', value: 'exit 1: disk probe failed' },
        ],
        in: [],
      }
      const cells: [string, (before: number) => Promise<RunPage>][] = [
        ['the list open', () => Promise.resolve({ runs, total: 3 })],
        ['Show more N', before => Promise.resolve({ runs: before ? [run(6, 0, 12000)] : runs, total: 9 })],
        ['no runs yet', () => Promise.resolve({ runs: [], total: 0 })],
        ['a read error', () => Promise.reject(new Error('read failed'))],
      ]
      return (
        <div className="flex max-w-md flex-col gap-4">
          {cells.map(([name, load]) => (
            <State key={name} name={name}>
              <JobRuns job="disk" load={load} defaultOpen />
            </State>
          ))}
          <State name="job_run 9: the Peek card of a run, hover or focus shows it">
            <div className="flex flex-col gap-2">
              <RecordLink kind="job_run" id={9} bare href="#" />
              <div className="w-80 rounded-xl border border-line bg-panel p-3 text-12">
                <RecordPeekCard rec={rec} />
              </div>
            </div>
          </State>
        </div>
      )
    }
    case 'JobRefresh':
      return (
        <div className="flex flex-wrap items-start gap-4">
          {[
            ['disk', 'at rest'],
            ['items', 'running'],
            ['plugins', 'failing'],
            ['nope', 'no such job: nothing'],
          ].map(([job, state]) => (
            <State key={job} name={job + ' · ' + state}>
              <JobRefresh name={job} />
            </State>
          ))}
        </div>
      )
    case 'Disk':
      return (
        <Page>
          <Disk rows={b.disk ?? []} />
        </Page>
      )
    case 'Load':
      return (
        <Page>
          <Load view={b.machine} />
        </Page>
      )
    case 'Spark':
      return (
        <div className="flex w-64 flex-col gap-2">
          <Spark points={[1, 3, 2, 5, undefined, 4, 6, 2]} max={6} label="with a gap" />
          <Spark points={[]} max={1} label="no points" />
        </div>
      )
    case 'Tables':
      return (
        <Page>
          <Tables />
        </Page>
      )
    case 'Cleanup':
      return (
        <Page>
          <Cleanup rows={b.cleanup ?? []} reset={b.reset} />
        </Page>
      )
    case 'ConfigModeToggle':
      return <ModeDemo />
    case 'ConfigBody':
      return <ConfigStates fixture={fixture} />
    case 'AreaCritter':
      return b.areas.length ? (
        <div className="flex flex-wrap items-end gap-4">
          {b.areas.flatMap(c =>
            [18, 26, 56].map(size => (
              <State key={c.area.agent + size} name={`${c.area.agent} · ${size}${size === 26 ? ' · busy' : ''}`}>
                <AreaCritter area={c.area} busy={size === 26} size={size} />
              </State>
            )),
          )}
        </div>
      ) : (
        none('no agent with the area role')
      )
    case 'SecurityCount':
      return (
        <span className="text-12">
          <SecurityCount sec={b.security} />
        </span>
      )
    case 'SecurityChecks':
      return (
        <Page>
          <SecurityChecks />
        </Page>
      )
    case 'UsagePanel':
      return (
        <Page>
          <UsagePanel accounts={b.accounts ?? []} />
        </Page>
      )
    case 'HuntPanel':
      return (
        <Page>
          <HuntPanel view={b.hunt} />
        </Page>
      )
    case 'PatrolSection': {
      const repo = b.repo_facts[0]?.repo ?? 'acme/pictures'
      const views: [string, string[]][] = [
        ['list', ['repositories', 'list']],
        ['one repo', ['repositories', 'list', ...repo.split('/')]],
        ['config', ['app', 'config']],
        ['instructions', ['prompts', 'instructions']],
      ]
      return (
        <>
          {views.map(([label, rest]) => (
            <State key={label} name={label}>
              <Page>
                <PatrolSection view="feature" rest={rest} q="" setQ={() => {}} />
              </Page>
            </State>
          ))}
        </>
      )
    }
    case 'ReposList':
      return (
        <Page>
          <ReposList />
        </Page>
      )
    case 'RepoCard':
      return (
        <>
          <State name="the first repo">
            <Page>
              <RepoCard repo={b.repo_facts[0]?.repo ?? 'acme/pictures'} />
            </Page>
          </State>
          <State name="a repo the board lacks">
            <Page>
              <RepoCard repo="acme/nope" />
            </Page>
          </State>
        </>
      )
    case 'MultiSelect': {
      const items = b.repos.length ? ['patrol', ...b.repos.filter(r => r !== 'patrol')] : []
      return (
        <div className="max-w-md">
          {items.length ? <PickDemo items={items} first="patrol" /> : <PickDemo items={[]} />}
        </div>
      )
    }
    case 'AgentSelect': {
      const items = b.instruction_use.map(u => u.agent)
      return (
        <div className="flex max-w-md flex-col gap-3">
          <State name="none picked">
            <AgentSelectDemo items={items} picked={[]} />
          </State>
          <State name="one picked">
            <AgentSelectDemo items={items} picked={items.slice(0, 1)} />
          </State>
        </div>
      )
    }
    case 'AgentList':
      return <AgentListDemo items={b.instruction_use.map(u => u.agent)} />
  }
  return undefined
}
