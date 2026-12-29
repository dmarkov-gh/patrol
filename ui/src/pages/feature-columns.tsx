import type { ReactNode } from 'react'

import clsx from 'clsx'
import { ChevronRight, Loader2 } from 'lucide-react'
import { Fragment, useEffect, useState } from 'react'

import { ExitLost } from '../api/jobrun'
import { useAnchorFlash } from '../app/hooks'
import { useConfig } from '../features/app'
import { getJobRuns } from '../lib/api'
import { keepPathRow, PATROL_DESK } from '../lib/desk-picks'
import { errorText } from '../lib/error'
import { href, useAnchor } from '../lib/route'
import { useBoard, useHealth } from '../lib/store'
import { ToneText } from '../rows/parts'
import { Cmd } from '../ui/cmd'
import { Columns, useColumnPicks, type Column, type ColumnKey, type ColumnRow } from '../ui/columns'
import { recordKey } from '../ui/desk'
import { Age, fullDate } from '../ui/marks'
import { RecordLink, recordHref } from '../ui/record-link'
import { Empty } from '../ui/section'
import { Skeleton } from '../ui/skeleton'
import { JOB_TONE, jobState } from './areas/areas'
import { Failed, goColumn, Group, HELD_ROW, HOME, Line, pressCap, RowLine, Title, useFoldKey } from './columns-parts'
import {
  anchorTab,
  dependantsOf,
  ErrorsGo,
  failingFirst,
  featureActs,
  FeatureBlocks,
  featureTabs,
  hasFeatureBlocks,
  jobAnchor,
  NotReady,
  PluginsUpdate,
  TurnOff,
  useFeatureSessions,
  type FeatureTab,
} from './patrol/feature'
import { featureMeta } from './patrol/checks'
import { useJournalPages } from './patrol/feature-events'
import { featureHref, featureJobs, Gates, jobTone } from './patrol/feature-map'
import { pageRoute } from './patrol/feature-pages'
import { tookOf, useJobRuns } from './patrol/job-runs'
import { JobStrip } from './patrol/job-strip'
import { jobMeta, jobWhy, nextRun, RefreshButton, refreshAct, stateTone, stateWord } from './patrol/jobs'
import { useSettingKeys } from './patrol/setting-keys'
import { FeatureSettings, SettingsHead } from './patrol/setting-row'
import { settingGroups } from './patrol/settings-model'
import { useRepoColumns } from './repo-columns'

import type { Run } from '../api/jobrun'
import type { FeatureRow } from '../api/web'
import type { Board, Job, Tone } from '../lib/types'

const FEATURE_REM = 24
const MORE = 'more'
const OVERVIEW = 'overview'
const SETTINGS = 'settings'
const DIGITS = /^\d+$/

const into = <ChevronRight className="size-3.5" />

const tabHref = (name: string, tab: string) => href('patrol', 'feature', name, 'tab', tab)
const jobHref = (name: string, job: string, ...run: string[]) => href('patrol', 'feature', name, 'job', job, ...run)

const Dotted = ({ items }: { items: ReactNode[] }) =>
  items.filter(Boolean).map((x, n) => (
    <Fragment key={n}>
      {n > 0 && ' · '}
      {x}
    </Fragment>
  ))

type SwitchingProps = { f: FeatureRow; b: Board; noX?: boolean }

// `noX`: the letter belongs to the opened column, so the button has no cap and no key finds it.
function FeatureSwitching({ f, b, noX }: SwitchingProps) {
  const press = noX ? undefined : 'x'
  const cue = press && recordKey(press)
  const held = dependantsOf(b.features ?? [], f.name)
  const holds = held.length > 0 && <span data-holds>holds {held.join(', ')}</span>
  if (f.off_by && f.off_by !== f.name)
    return (
      <span>
        Off because {!f.new && 'you turned off '}
        <a href={featureHref(f.off_by)} className="text-accent hover:underline">
          {f.off_by}
        </a>
        {f.new && ' is new and waits to be turned on'}
      </span>
    )
  if (f.off_by)
    return (
      <>
        <span data-press={press}>
          <Cmd cmd="feature" args={{ state: 'on', name: f.name }} label="Turn on" cue={cue} track={false} />
        </span>
        <span>
          <Dotted items={[f.new ? 'new · waits to be turned on' : 'turned off by you', holds]} />
        </span>
      </>
    )
  return (
    f.switch && (
      <>
        <span data-press={press}>
          <TurnOff name={f.name} held={held} track={false} cue={cue} />
        </span>
        {holds}
      </>
    )
  )
}

// `untitled` under a head that names the feature itself.
const FeatureHead = ({ f, b, noX, untitled }: SwitchingProps & { untitled?: boolean }) => (
  <div className="flex flex-col gap-2 px-3 py-2">
    {!untitled && (
      <Title bare cut meta={<Dotted items={featureMeta(f, b)} />}>
        {f.name}
      </Title>
    )}
    <div className="text-12h text-mute empty:hidden">
      {f.what && <p>{f.what}</p>}
      {!f.expert && (
        <p>
          <ErrorsGo />
        </p>
      )}
    </div>
    <div className="font-sans">
      <Gates f={f} b={b} />
    </div>
    <div className="flex flex-wrap items-center gap-2 text-12 text-mute empty:hidden">
      <FeatureSwitching f={f} b={b} noX={noX} />
      <PluginsUpdate f={f} b={b} cue={recordKey('p')} />
    </div>
    <NotReady f={f} b={b} />
  </div>
)

function jobRow(name: string, j: Job): ColumnRow {
  const word = j.state === 'ok' && !j.paused ? '' : stateWord(j)
  return {
    key: 'job:' + j.name,
    title: j.label,
    href: jobHref(name, j.name),
    line: (
      <Line
        title={j.label}
        tone={jobTone(j)}
        end={
          <span className="flex gap-2">
            {word && <ToneText tone={stateTone(j)}>{word}</ToneText>}
            <span className="text-faint">{j.ran ? <Age epoch={j.ran} /> : 'never'}</span>
          </span>
        }
      />
    ),
  }
}

const REPOS = 'repositories'
const LIST_ROW = 'page:list'

// The pages Bridge draws as columns, the jobs of the feature, then what its page holds above its tabs and the tabs.
function featureRows(f: FeatureRow, jobs: Job[], tabs: FeatureTab[], blocks: boolean): ColumnRow[] {
  const pageRows: ColumnRow[] =
    f.name === REPOS
      ? [
          {
            key: LIST_ROW,
            title: 'List',
            href: href(...pageRoute('list')),
            line: <RowLine title="List" mark={into} />,
            head: <Group title="Pages" />,
          },
        ]
      : []
  const jobRows = jobs.map((j, n) => ({
    ...jobRow(f.name, j),
    head: n === 0 && <Group title="Jobs" count={jobs.length} line={pageRows.length > 0} />,
  }))
  const overview = blocks ? [{ id: OVERVIEW, label: 'Overview', count: undefined }] : []
  const tabRows = [...overview, ...tabs].map((t, n) => ({
    key: 'tab:' + t.id,
    title: t.label,
    href: tabHref(f.name, t.id),
    line: <RowLine title={t.label} count={t.count} mark={into} />,
    head: n === 0 && <Group title="Feature" line={pageRows.length + jobs.length > 0} />,
  }))
  return [...pageRows, ...jobRows, ...tabRows]
}

// What the first column of a feature lists, and what it is built from.
function useFeatureList(name: string) {
  const b = useBoard()
  const history = useJournalPages(new URLSearchParams({ kind: 'feature.state', feature: name }).toString())
  const sessions = useFeatureSessions(name)
  const config = useConfig()
  const f = b?.features?.find(x => x.name === name)
  const jobs = b && f ? failingFirst(featureJobs(f, b)) : []
  const tabs = b && f ? featureTabs(f, b, [], { transitions: history.events, history, ...sessions, config }) : []
  const blocks = !!b && !!f && hasFeatureBlocks(f, b)
  const rows = f ? featureRows(f, jobs, tabs, blocks) : []
  return { b, f, jobs, tabs, blocks, rows, config, loading: sessions.loading }
}

// The first column of a feature as a desk's record: its rows link to their columns, `wide` puts them beside the head.
export function FeaturePreview({ name, wide }: { name: string; wide: boolean }) {
  const { b, f, rows } = useFeatureList(name)
  if (!b) return <Skeleton />
  if (!f) return null
  return (
    <div className={clsx(wide && 'grid grid-cols-2 items-start')}>
      <FeatureHead f={f} b={b} untitled />
      <div className={clsx('min-w-0 border-line', wide ? 'border-l' : 'border-t')}>
        {rows.map(r => (
          <Fragment key={r.key}>
            {r.head}
            <a href={r.href} className="block min-w-0 outline-none hover:bg-hover/60 focus-visible:bg-accent/15">
              {r.line}
            </a>
          </Fragment>
        ))}
      </div>
    </div>
  )
}

// A tab's cards; an anchor into it flashes.
function TabBody({ children }: { children: ReactNode }) {
  useAnchorFlash()
  return (
    <div className="p-3 font-sans">
      <div className="peer flex min-w-0 flex-col gap-3 empty:hidden">{children}</div>
      <div className="hidden peer-empty:block">
        <Empty>Nothing here now.</Empty>
      </div>
    </div>
  )
}

const JobHead = ({ j, b }: { j: Job; b: Board }) => {
  const why = jobWhy(j)
  const next = j.state !== 'overdue' && nextRun(j)
  return (
    <div className="flex flex-col gap-2 px-3 py-2">
      <Title
        bare
        cut
        meta={
          <Dotted
            items={[
              <ToneText key="s" tone={stateTone(j)}>
                {stateWord(j)}
              </ToneText>,
              j.ran ? <Age key="a" epoch={j.ran} /> : 'never',
            ]}
          />
        }
      >
        {j.label}
      </Title>
      {!j.no_refresh && (
        <span data-press="r">
          <RefreshButton j={j} cue={recordKey('r')} />
        </span>
      )}
      <div className="text-12 text-mute">
        <p>
          <Dotted items={[...jobMeta(j, b.areas), next]} />
        </p>
        <p>{j.does.join(' · ')}</p>
      </div>
      <JobStrip ticks={j.recent} />
      {why && <div className="t-fail tone text-12h break-words">{why}</div>}
      {j.output && (
        <details>
          <summary className="cursor-pointer text-12 text-mute hover:text-fg">Output</summary>
          <pre className="mt-1 font-mono text-meta break-words whitespace-pre-wrap text-mute">{j.output}</pre>
        </details>
      )}
    </div>
  )
}

// A run's state: one that ended with an error and no exit code of its own reads `error`.
function runState(r: Run): { word: string; tone: Tone } {
  const state = jobState(r)
  return state === 'ok' && r.error ? { word: 'error', tone: 'fail' } : { word: state, tone: JOB_TONE[state] }
}

const exitOf = (r: Run) => (r.exit === 0 || r.exit === ExitLost ? '' : 'exit ' + r.exit)

function RunLine({ r }: { r: Run }) {
  const { word, tone } = runState(r)
  return (
    <span className="flex h-7 items-center gap-2 px-3">
      <ToneText tone={tone}>{word}</ToneText>
      {exitOf(r) && <span className="flex-none text-mute">{exitOf(r)}</span>}
      <span className="flex-none text-mute tabular-nums">{tookOf(r)}</span>
      <span className="min-w-0 flex-1 truncate text-mute">{r.error || r.output}</span>
      <Age epoch={r.started} className="flex-none text-12 text-faint tabular-nums" />
      <span className="flex w-4 flex-none justify-center text-faint">{into}</span>
    </span>
  )
}

const RunHead = ({ r, job }: { r: Run; job: string }) => {
  const { word, tone } = runState(r)
  return (
    <div className="flex flex-col gap-2 px-3 py-2">
      <Title
        bare
        cut
        meta={
          <Dotted
            items={[
              <ToneText key="s" tone={tone}>
                {word}
              </ToneText>,
              <Age key="a" epoch={r.started} />,
            ]}
          />
        }
      >
        {'run ' + r.id}
      </Title>
      <p className="text-12 text-mute">
        <Dotted items={[job, 'took ' + tookOf(r), exitOf(r)]} />
      </p>
    </div>
  )
}

const PRE = 'px-3 pb-1 font-mono text-meta break-words whitespace-pre-wrap'

const RunBody = ({ r }: { r: Run }) => (
  <>
    <dl className="grid grid-cols-[4.5rem_1fr] gap-x-3 gap-y-1 px-3 py-2 text-12">
      <dt className="text-mute">Started</dt>
      <dd>{fullDate(r.started)}</dd>
      <dt className="text-mute">Ended</dt>
      <dd>{fullDate(r.ended)}</dd>
    </dl>
    {r.error && (
      <>
        <Group title="Error" />
        <pre className={clsx(PRE, 'text-fail')}>{r.error}</pre>
      </>
    )}
    <Group title="Output" />
    {r.output ? <pre className={PRE}>{r.output}</pre> : <p className="px-3 pb-1 text-12 text-faint">No output.</p>}
    <div className="mt-2 flex flex-wrap items-center gap-3 border-t border-line px-3 py-2 text-12">
      <RecordLink kind="job_run" id={r.id} href={recordHref('job_run', r.id)} bare />
      {!!r.area_run && <RecordLink kind="run" id={r.area_run} href={recordHref('area_run', r.area_run)} bare />}
    </div>
  </>
)

type LoneRun = { of: string; run?: Run; err?: string }

// The run `id` of the job, read by itself where the read pages (`ready`) have none; `settled` once it is known.
function useLoneRun(job: string | undefined, id: number | undefined, ready: boolean) {
  const [held, setHeld] = useState<LoneRun>()
  const of = job && id ? `${job} ${id}` : undefined
  const settled = held?.of === of
  useEffect(() => {
    if (!job || !id || !of || !ready || settled) return
    const ac = new AbortController()
    getJobRuns(job, id + 1, ac.signal).then(
      ({ runs }) => {
        if (!ac.signal.aborted) setHeld({ of, run: runs.find(r => r.id === id) })
      },
      (e: unknown) => {
        if (!ac.signal.aborted) setHeld({ of, err: errorText(e) })
      },
    )
    return () => ac.abort()
  }, [job, id, of, ready, settled])
  const retry = () => setHeld(undefined)
  return { settled, retry, ...(settled && { run: held?.run, err: held?.err }) }
}

// The runs of the job, newest first, the one `wanted` names among them wherever it stands.
function useRunsOf(j: Job | undefined, wanted: string | undefined) {
  const pages = useJobRuns(j?.name, { stamp: j?.ran })
  const id = wanted && DIGITS.test(wanted) ? Number(wanted) : undefined
  const ready = pages.read || !!pages.err
  const found = !!id && pages.runs.some(r => r.id === id)
  const lone = useLoneRun(j?.name, id, ready && !found)
  const runs = lone.run && !found ? [...pages.runs, lone.run].sort((x, y) => y.id - x.id) : pages.runs
  const seeking = !ready || (!!id && !found && !lone.settled)
  return { ...pages, runs, ready, seeking, loneErr: lone.err, retryLone: lone.retry }
}

// Where an anchor of the feature's page leads: a job its column, a row of a tab or a block above the tabs its content.
function anchorHref(name: string, anchor: string, jobs: Job[], tabs: FeatureTab[], blocks: boolean): string {
  if (anchor.startsWith('job-')) {
    const job = jobs.find(j => jobAnchor(j.name) === anchor)
    return job ? jobHref(name, job.name) : featureHref(name)
  }
  const tab = anchorTab(anchor)
  if (tab ? !tabs.some(t => t.id === tab) : !blocks) return featureHref(name)
  return `${tabHref(name, tab ?? OVERVIEW)}#${anchor}`
}

// A feature, its job or tab and the job's run, or the repo list and a card, as columns under Patrol's hero; `route` is
// what follows the feature page's own.
export function FeatureColumns({ route: [name, kind, id, run, ...rest] }: { route: string[] }) {
  const repo = kind === 'list' ? [id, run, ...rest].filter(Boolean).join('/') || undefined : undefined
  const { gone } = useHealth()
  const anchor = useAnchor()
  const fold = useFoldKey()
  const { b, f, jobs, tabs, blocks, rows, config, loading } = useFeatureList(name)
  const settings = config.view ? settingGroups(config.view).filter(g => g.feature === name) : []
  const { keys: editKeys, editing, reload } = useSettingKeys(settings, config)

  const featureId = 'feature:' + name
  // Patrol's desk opens on this feature on the way back.
  useEffect(() => keepPathRow(PATROL_DESK, featureId), [featureId])
  const runsId = (job: string) => `runs:${name}:${job}`
  let told = kind && id ? `${kind}:${id}` : undefined
  if (kind === 'list') told = LIST_ROW
  const inSettings = told === 'tab:' + SETTINGS
  useAnchorFlash(undefined, inSettings && !!config.view, true)
  const { picks, pick, hold } = useColumnPicks({
    [featureId]: told,
    ...(kind === 'job' && id && { [runsId(id)]: run }),
    ...(repo && { repos: repo }),
  })
  const repos = useRepoColumns({ b, opened: repo, picks })
  const row = told ?? (rows.find(r => r.key === picks[featureId]) ?? rows.at(0))?.key ?? ''
  const j = jobs.find(x => 'job:' + x.name === row)
  const { runs, total, hidden, busy, err, reading, retry, more, ready, seeking, loneErr, retryLone } = useRunsOf(
    j,
    j && picks[runsId(j.name)],
  )

  const lost = !!f && !blocks && told === 'tab:' + OVERVIEW
  let to = lost ? featureHref(name) : undefined
  if (anchor && f && !told) to = anchorHref(name, anchor, jobs, tabs, blocks)
  useEffect(() => {
    if (to) location.replace(to)
  }, [to])

  const shared = {
    home: { ...HOME, label: 'Engine' },
    picks,
    onPick: pick,
    onShow: hold,
    onGo: goColumn,
    keys: !gone,
    widens: true,
  }
  if (!b || !f) {
    const body = b ? <Empty>No such feature.</Empty> : <Skeleton />
    return (
      <Columns {...shared} at={0} columns={[{ id: featureId, name, title: name, href: featureHref(name), body }]} />
    )
  }

  const own = featureActs(f, b)
  const refresh = j && refreshAct(j)
  const flip = own.find(a => a.letter === 'x')
  const update = own.find(a => a.letter === 'p')
  // The keys of the buttons in the feature's head.
  const headKeys = (hint = false, noX = false): ColumnKey[] => [
    ...(flip && !noX
      ? [{ letter: 'x', label: f.off_by ? 'turn on' : 'turn off', hint, run: () => pressCap('x', flip, f.name) }]
      : []),
    ...(update ? [{ letter: 'p', label: 'update', hint, run: () => pressCap('p', update, f.name) }] : []),
  ]
  const refreshKey = (hint = false): ColumnKey[] =>
    refresh ? [{ letter: 'r', label: 'refresh', hint, run: () => pressCap('r', refresh, j.label) }] : []

  const feature: Column = {
    id: featureId,
    name: f.name,
    title: f.name,
    href: featureHref(name),
    rem: FEATURE_REM,
    head: <FeatureHead f={f} b={b} noX={inSettings} />,
    rows,
    keys: [...headKeys(true), ...refreshKey(), fold],
    acts: [...(refresh ? [refresh] : []), ...own],
    actsOf: f.name,
    loading,
  }

  // `x` here takes a key back to its default, so the feature's own `x` stays out of the keys and the menu.
  const settingsColumn = (): Column => ({
    id: `tab:${name}:${SETTINGS}`,
    name: SETTINGS,
    title: 'Settings',
    href: tabHref(name, SETTINGS),
    marks: true,
    main: ['[data-anchored]', '[data-record-row]'],
    head: <SettingsHead>Settings</SettingsHead>,
    body: (
      <FeatureSettings
        key={name}
        b={b}
        name={name}
        config={config}
        anchor={inSettings ? anchor : undefined}
        editing={editing}
        reload={reload}
      />
    ),
    keys: [...editKeys, ...headKeys(false, true), fold],
    acts: own.filter(a => a !== flip),
    actsOf: f.name,
  })

  const tabColumn = (tab: string): Column => {
    if (tab === SETTINGS) return settingsColumn()
    const found = tabs.find(t => t.id === tab)
    const label = tab === OVERVIEW ? 'Overview' : (found?.label ?? tab)
    return {
      id: `tab:${name}:${tab}`,
      name: tab,
      title: label,
      href: tabHref(name, tab),
      head: <Title cut>{label}</Title>,
      body: <TabBody key={tab}>{tab === OVERVIEW ? <FeatureBlocks f={f} b={b} /> : found?.body}</TabBody>,
      keys: [...(tab === OVERVIEW ? [...stopKey(), ...closeKey()] : []), ...headKeys(), fold],
      acts: own,
      actsOf: f.name,
    }
  }

  // `s` stops a running query on the db feature's Overview.
  const stopKey = () => {
    if (name !== 'db' || !b.db_queries?.running?.length) return []
    const stop = { label: 'stop', confirm: 'Stop the query' }
    const run = () => pressCap('s', stop, 'Overview', 'This query is not running')
    return [{ letter: 's', label: stop.label, hint: true, run }]
  }

  // `w` closes the focused row's kept access on the db feature's Overview, never the first drawn.
  const closeKey = () => {
    if (name !== 'db' || !b.db_queries?.open?.length) return []
    const run = () =>
      document.activeElement?.closest(HELD_ROW)
        ? pressCap('w', { label: 'close' }, 'Overview', 'This row is not kept open')
        : 'Select a row of Kept open first'
    return [{ letter: 'w', label: 'close', hint: true, run }]
  }

  const runColumn = (of: Job, key: string | undefined): Column => {
    const r = runs.find(x => String(x.id) === key)
    const base = { id: `run:${name}:${of.name}`, name: 'run', href: key ? jobHref(name, of.name, key) : '' }
    const keys = [...refreshKey(), ...headKeys(), fold]
    if (key === MORE)
      return { ...base, title: 'Show more', href: '', body: <Empty>Enter reads the next runs.</Empty>, keys }
    const title = key ? 'run ' + key : 'run'
    if (!r) {
      const none = loneErr ? <Failed reload={retryLone}>{loneErr}</Failed> : <Empty>No such run.</Empty>
      return { ...base, title, body: seeking ? <Skeleton /> : none, keys }
    }
    return { ...base, title, head: <RunHead r={r} job={of.label} />, body: <RunBody r={r} />, keys }
  }

  const jobColumns = (of: Job): Column[] => {
    const list = runs.map((r, n): ColumnRow => ({
      key: String(r.id),
      title: 'run ' + r.id,
      href: jobHref(name, of.name, String(r.id)),
      line: <RunLine r={r} />,
      head: n === 0 && <Group title="Runs" count={total} />,
    }))
    const label = 'Show more ' + hidden
    if (hidden > 0)
      list.push({
        key: MORE,
        title: label,
        href: jobHref(name, of.name),
        line: (
          <span className="flex h-7 items-center gap-2 px-3 text-mute">
            {label}
            {busy && <Loader2 className="size-3.5 animate-spin" />}
          </span>
        ),
        away: () => void more().then(first => first && pick(runsId(of.name), String(first.id))),
        beside: true,
      })
    const none = ready ? <p className="px-3 py-2 text-12 text-mute">no runs yet</p> : <Skeleton />
    const key = run ?? (list.find(r => r.key === picks[runsId(of.name)]) ?? list.at(0))?.key
    const column: Column = {
      id: runsId(of.name),
      name: of.label,
      title: of.label,
      href: jobHref(name, of.name),
      head: <JobHead j={of} b={b} />,
      rows: list.length || !ready ? list : undefined,
      loading: seeking,
      body: err ? (
        <Failed reload={retry} reading={reading}>
          {err}
        </Failed>
      ) : (
        !list.length && none
      ),
      keys: [...refreshKey(true), ...headKeys(), fold],
      acts: refresh ? [refresh] : [],
      actsOf: of.label,
    }
    return told && (key !== undefined || !ready) ? [column, runColumn(of, key)] : [column]
  }

  const next = (): Column[] => {
    if (j) return jobColumns(j)
    if (row === LIST_ROW) return repos.columns([...headKeys(), fold]).slice(0, told ? undefined : 1)
    if (kind !== 'job') return [tabColumn(row.slice('tab:'.length))]
    const missing = id ?? ''
    return [
      {
        id: runsId(missing),
        name: missing,
        title: missing,
        href: jobHref(name, missing),
        body: <Empty>No such job.</Empty>,
        keys: [...headKeys(), fold],
      },
    ]
  }

  const columns = [feature, ...next()]
  // The second level is a job's run, or a repo's card.
  const depth = [told, run && kind === 'job' ? run : repo].filter(x => x !== undefined).length
  return (
    <>
      <Columns {...shared} columns={columns} at={Math.min(depth, columns.length - 1)} />
      {repos.menu}
    </>
  )
}
