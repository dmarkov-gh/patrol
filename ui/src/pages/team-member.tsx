import clsx from 'clsx'
import { ChevronRight, Loader2, Play, ScrollText, ShieldCheck, Square, type LucideIcon } from 'lucide-react'
import { useCallback, useContext, useEffect, useMemo, useState, type MouseEvent, type ReactNode } from 'react'

import designer from '../../../.claude/agents/designer.md?raw'
import design from '../../../docs/ui/design.md?raw'
import ux from '../../../docs/ui/ux.md?raw'
import { AgentAsk } from '../app/agent-ask'
import { useAnchorFlash } from '../app/hooks'
import { useItemFlash } from '../app/nav-marks'
import { StopBtn, stopOf } from '../crew/crew-section'
import { getDeliveryWindow, getMemory, getMemoryFile, getPrompt } from '../lib/api'
import { agentMovesOf, askOf, awayOf, featureOff, waitingMoves } from '../lib/board'
import { errorText } from '../lib/error'
import { usePoll } from '../lib/poll'
import { href, openKit, openWide, useAnchor, usePanel } from '../lib/route'
import { memberOf } from '../lib/roster'
import { useBoard, useNow } from '../lib/store'
import { ToneText } from '../rows/parts'
import { Hero, toSays, useDeckLine } from '../scene/hero'
import { Spots, type Say } from '../scene/spots'
import { Md } from '../ui/chat'
import { Cmd } from '../ui/cmd'
import { CommandErrors } from '../ui/command-errors'
import { Fold } from '../ui/fold'
import { Age, ageOf, Dot, Until, WideMark } from '../ui/marks'
import { HeadChips, PageHead, PageMenuContext } from '../ui/page-head'
import { RecordLink, recordHref } from '../ui/record-link'
import { Empty, Section } from '../ui/section'
import { TabStrip } from '../ui/tab-strip'
import { OpenLink } from '../ui/widget'
import { ShowMore, useShown, useTick, useWindow, type ReadWindow } from '../ui/windowed-list'
import { banterAnchor, Conversation, messageTurn } from './leader/conversation'
import { FeatureIcon, featureHref, memberFeatures, type FeatureRole } from './patrol/feature-map'
import { JobRuns } from './patrol/job-runs'
import { KIT_ROUTE, kitSummary } from '../features/page'
import { memberCatalog, PinCatalog } from '../features/pins'
import { JOB_TONE, jobState } from './areas/areas'
import { SecurityCount } from '../features/security'
import { strained, UsagePanel } from './areas/usage'
import { deliveryOrder, DeliveryList, isUserMessage } from '../features/bus'
import { DesignRules } from './design-rules'
import { memberHref, memberRoute, pageRoute } from './patrol/feature-pages'
import { Face } from './member-face'
import { MemberHistory, useMemberHeroActs } from './member-actions'
import { MemberQueue } from './member-queue'
import { reaching, runsByMember, type MemberRun } from './team-data'

import type { Run as AreaRun, StoredAsk } from '../api/area'
import type { Run as JobRun } from '../api/jobrun'
import type { Member } from '../api/roster'
import type {
  AccountUsage,
  AreaSubscription,
  AreaWait,
  DeliveryPage,
  DeliveryRow,
  FeatureRow,
  InstructionRow,
  InstructionTarget,
  InstructionUse,
  Job as WebJob,
  Security,
} from '../api/web'
import type { AreaCard, Move, RolloutRow, Said, Tone } from '../lib/types'

const noFront = (md: string) => md.replace(/^---\n[\s\S]*?\n---\n/, '').trim()

const noOwner = (md: string): string => md.replace(/^Owner:.*\n+/, '')

const pageFiles = import.meta.glob<string>('../../../docs/ui/pages/*.md', {
  query: '?raw',
  import: 'default',
  eager: true,
})

const designParts = noOwner(design).split(/^(?=## )/m)
const isPages = (part: string) => part.startsWith('## Pages\n')
const designRules = designParts.filter(p => !isPages(p)).join('')

// design.md's Pages section leads the page files, whose `#` titles drop to `##` to get rule anchors.
const pageRules = [
  ...designParts.filter(isPages),
  ...Object.keys(pageFiles)
    .sort()
    .map(k => noOwner(pageFiles[k]).replace(/^# /, '## ')),
].join('\n\n')

const SECTION = 'max-w-[60rem]'

const FRONT_MATTER = /^---\n[\s\S]*?\n---\n/

export type MemberData = {
  m: Member
  card?: AreaCard
  runs: MemberRun[]
  deliveries: DeliveryRow[]
  // The count of the whole list and the Show more under the rows, when `deliveries` is a window.
  deliveriesTotal?: number
  deliveriesMore?: ReactNode
  instructions: InstructionRow[]
  targets: InstructionTarget[]
  use?: InstructionUse
  asks: StoredAsk[]
  accounts?: AccountUsage[]
  security: Security
  rollouts: RolloutRow[]
  memory: string[]
  features?: FeatureRow[]
  // The user's page: the messages every agent sent them, open first.
  messages?: UserMessage[]
}

type UserMessage = { from: string; agent: string; said: Said }

// The messages to the user: every waiting one, and the others in the cards' sent windows; open before read, the newest first.
export function userMessages(areas: AreaCard[], moves: Move[] = []): UserMessage[] {
  const open = (m: UserMessage) => Number(m.said.state !== 'open')
  const waiting = moves
    .filter(m => isUserMessage(m.kind))
    .map(({ id, at, kind, sender, text, blocks, expects, run }) => ({
      from: areas.find(c => c.area.agent === sender)?.area.name ?? sender,
      agent: sender,
      said: { id, at, kind, text, blocks, expects, run, state: 'open' },
    }))
  const ids = new Set(waiting.map(m => m.said.id))
  const sent = areas.flatMap(c =>
    (c.sent ?? [])
      .filter(s => isUserMessage(s.kind) && !ids.has(s.id))
      .map(said => ({ from: c.area.name, agent: c.area.agent, said })),
  )
  return [...waiting, ...sent].sort((a, b) => open(a) - open(b) || b.said.at - a.said.at)
}

// The user's Messages tab, headerless: the first window of rows right under the tab strip, the rest behind Show more M.
function Messages({ rows }: { rows: UserMessage[] }) {
  const panel = usePanel()
  const { shown, hidden, more } = useShown(rows, (m, a) => a === 'said-' + m.said.id)
  return (
    <div id="st-area-messages" className={clsx(SECTION, !panel && 'card overflow-hidden')}>
      <ul className="flex flex-col gap-3 px-3 py-2.5">
        {shown.map(m => messageTurn(m.from, m.agent, m.said, href('team', m.agent) + '#said-' + m.said.id))}
      </ul>
      <ShowMore hidden={hidden} onShow={more} />
    </div>
  )
}

const ROLE_ORDER: FeatureRole[] = ['lead', 'expert', 'team']
const roleRank = (roles: FeatureRole[]) => Math.min(...roles.map(r => ROLE_ORDER.indexOf(r)))

// The features the member works in on an `also in` line, each linking its page: lead ones first (in the accent), then expert, then team only.
function FeatureChips({ role, features }: { role: string; features: FeatureRow[] }) {
  const rows = memberFeatures(role, features).sort((x, y) => roleRank(x.roles) - roleRank(y.roles))
  if (!rows.length) return null
  return (
    <div
      role="group"
      aria-label="Features"
      className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 pb-1.5 text-[12px]"
    >
      <span className="text-faint">also in</span>
      {rows.map(({ f, roles }) => (
        <a
          key={f.name}
          href={featureHref(f.name)}
          title={[f.name, ...roles].join(' · ')}
          className={clsx(
            'inline-flex items-center gap-1 hover:underline',
            roles.includes('lead') ? 'text-accent' : 'text-mute',
          )}
        >
          <FeatureIcon f={f} className="size-4" />
          {f.name}
        </a>
      ))}
    </div>
  )
}

function Doc({ id, title, md, anchors }: { id: string; title: string; md: string; anchors?: boolean }) {
  return (
    <Section id={'st-area-' + id} title={title} fixed className={SECTION}>
      <Md anchors={anchors} className="px-3 py-2.5 text-[13px]">
        {md}
      </Md>
    </Section>
  )
}

function LinkRow({
  icon: Icon,
  title,
  meta,
  to,
  onOpen,
}: {
  icon: LucideIcon
  title: string
  meta: ReactNode
  to: string
  onOpen?: (e: MouseEvent) => void
}) {
  const panel = usePanel()
  return (
    <div
      className={clsx(
        'relative flex min-w-0 items-start border-t border-line first:border-t-0 hover:bg-hover/70',
        panel ? 'gap-x-2 px-3 py-2' : 'gap-x-3 px-4 py-2.5',
      )}
    >
      <Icon className="mt-px size-4 flex-none text-faint" />
      <div className="min-w-0 flex-1">
        <a
          href={to}
          onClick={onOpen}
          className="block truncate text-[13px] font-medium after:absolute after:inset-0 after:content-[''] hover:underline focus-visible:outline-none focus-visible:after:ring-2 focus-visible:after:ring-accent focus-visible:after:ring-inset"
        >
          {title}
        </a>
        <div className="text-[11.5px] leading-snug break-words text-mute">{meta}</div>
      </div>
      <ChevronRight className="mt-px size-4 flex-none text-faint" />
    </div>
  )
}

function SecurityLink({ agent, sec }: { agent: string; sec: Security }) {
  return (
    <Section id="st-area-security" title="Security" fixed className={SECTION}>
      <LinkRow
        icon={ShieldCheck}
        title="Security checks"
        meta={sec.ts ? <SecurityCount sec={sec} /> : 'No run yet'}
        to={href(...memberRoute(agent, 'security'))}
      />
    </Section>
  )
}

function Job({ r }: { r: JobRun }) {
  const panel = usePanel()
  const state = jobState(r)
  const text = [r.output, r.error].filter(Boolean).join('\n')
  return (
    <li className={clsx('min-w-0 border-t border-line py-1.5 first:border-t-0', panel ? 'px-3' : 'px-4')}>
      <div className="flex min-w-0 items-center gap-2 text-[12.5px]">
        <Dot tone={JOB_TONE[state]} pulse={state === 'running'} title={state} />
        <span className="min-w-0 truncate font-mono">{r.job}</span>
        <ToneText tone={JOB_TONE[state]}>{state}</ToneText>
        {(state === 'failed' || state === 'finding') && <span className="text-[11.5px] text-mute">exit {r.exit}</span>}
        <Age epoch={r.started} className="ml-auto text-[11px] text-faint" />
      </div>
      {state !== 'ok' && text && (
        <details className="group mt-1 pl-4">
          <summary className="inline-flex cursor-pointer list-none items-center gap-1 text-[11.5px] text-mute select-none hover:text-fg">
            <ChevronRight className="size-3 transition-transform group-open:rotate-90" />
            Output
          </summary>
          <pre className="mt-1 max-h-64 overflow-auto rounded-lg bg-raised px-2.5 py-2 font-mono text-[11.5px] leading-snug break-words whitespace-pre-wrap">
            {text}
          </pre>
        </details>
      )}
      <div className="pl-4">
        <JobRuns job={r.job} />
      </div>
    </li>
  )
}

function Asks({ asks }: { asks: StoredAsk[] }) {
  const panel = usePanel()
  if (!asks.length) return null
  return (
    <Section id="st-area-asks" title="Asks" count={asks.length} fixed className={SECTION}>
      <ul className="flex flex-col py-1">
        {asks.map(a => (
          <li
            key={a.id}
            className={clsx('min-w-0 border-t border-line py-1.5 first:border-t-0', panel ? 'px-3' : 'px-4')}
          >
            <div className="flex min-w-0 items-center gap-2 text-[12.5px]">
              <ToneText tone="you">asks you</ToneText>
              <Age epoch={a.at} className="text-[11px] text-faint" />
            </div>
            <div className="mt-1 mb-2">
              <Fold>
                <Md breaks className="text-[13px]">
                  {a.text}
                </Md>
              </Fold>
            </div>
            <AgentAsk ask={a} />
          </li>
        ))}
      </ul>
    </Section>
  )
}

function subscriptionFilter(s: AreaSubscription) {
  const match = Object.entries(s.match ?? {}).map(([k, v]) => `${k}=${v.join('|')}`)
  return [s.kind, s.item && `item ${s.item}`, s.task && `task ${s.task}`, ...match].filter(Boolean).join(' · ')
}

function Subscriptions({ subscriptions }: { subscriptions: AreaSubscription[] }) {
  const panel = usePanel()
  if (!subscriptions.length) return null
  return (
    <Section id="st-area-subscriptions" title="Listens to" count={subscriptions.length} fixed className={SECTION}>
      <ul className="flex flex-col py-1">
        {subscriptions.map(s => (
          <li
            key={s.id}
            className={clsx('min-w-0 border-t border-line py-1.5 first:border-t-0', panel ? 'px-3' : 'px-4')}
          >
            <div className="flex min-w-0 flex-wrap items-center gap-x-2 text-[12.5px]">
              <span className="font-mono">#{s.id}</span>
              {s.at ? (
                <Until epoch={s.at} className="text-mute" />
              ) : (
                <span className="text-mute">{subscriptionFilter(s)}</span>
              )}
              {s.delay && <span className="text-[11.5px] text-mute">after {s.delay}</span>}
              {s.standing && <span className="text-[11.5px] text-mute">standing</span>}
              {s.due ? <Until epoch={s.due} className="ml-auto text-[11px] text-faint" /> : null}
            </div>
            <div className="mt-1 text-[13px] break-words whitespace-pre-wrap">{s.text}</div>
          </li>
        ))}
      </ul>
    </Section>
  )
}

function UseBar({ use }: { use: InstructionUse }) {
  const f = use.limit ? Math.min(1, use.used / use.limit) : 0
  const over = use.over || f >= 1
  return (
    <div className="border-b border-line px-3 py-1.5">
      <div className="flex justify-between text-[12px] text-mute">
        <span>Reaches it</span>
        <span className={clsx('tabular-nums', over && 't-fail tone')} title={`${use.used} of ${use.limit} bytes`}>
          {(use.used / 1024).toFixed(1)} of {(use.limit / 1024).toFixed(0)} KB
        </span>
      </div>
      <div className="mt-1 h-1.5 overflow-hidden rounded-full bg-hover">
        <div className={clsx('h-full', over ? 't-fail bg-[var(--t)]' : 'bg-accent')} style={{ width: f * 100 + '%' }} />
      </div>
    </div>
  )
}

function deepTone(j: WebJob): Tone {
  if (j.paused) return 'idle'
  return j.state === 'error' ? 'fail' : 'done'
}

function deepWord(j: WebJob): string {
  if (j.paused) return j.held ? 'held · ' + j.held : 'held'
  return j.state === 'error' ? 'failed' : 'ok'
}

// The agent's deep job: its state or why it is held, period, last run, the area run that run started, ▶ and History.
function DeepJob({ j, agent }: { j: WebJob; agent: string }) {
  const panel = usePanel()
  const tone = deepTone(j)
  const word = deepWord(j)
  return (
    <li className={clsx('min-w-0 border-t border-line py-1.5 first:border-t-0', panel ? 'px-3' : 'px-4')}>
      <div className="flex min-w-0 items-center gap-2 text-[12.5px]">
        <Dot tone={tone} title={word} />
        <span className="min-w-0 truncate font-mono">{j.name}</span>
        <ToneText tone={tone}>{word}</ToneText>
        <span className="text-[11.5px] text-mute">every {j.every}</span>
        {!!j.area_run && <RecordLink kind="run" id={j.area_run} href={recordHref('area_run', j.area_run)} bare />}
        <span className="ml-auto flex flex-none items-center gap-4">
          {j.ran ? (
            <Age epoch={j.ran} className="text-[11px] text-faint" />
          ) : (
            <span className="text-[11px] text-faint">never</span>
          )}
          <Cmd
            cmd="area-deep"
            args={{ name: agent }}
            icon={<Play className="size-3.5" />}
            ariaLabel={'Run ' + j.name}
            title={'Run ' + j.name + ' now: queue a deep pass with the zone delta, past its interval and an off intake'}
            className="size-7 justify-center !px-0"
          />
        </span>
      </div>
      {j.queued_by && (
        <p className="pl-4 text-[11.5px] break-words text-mute">
          queued by {j.queued_by}
          {j.queued_why && ' · ' + j.queued_why}
        </p>
      )}
      {j.state === 'error' && j.error && (
        <pre className="mt-1 max-h-64 overflow-auto rounded-lg bg-raised px-2.5 py-2 pl-4 font-mono text-[11.5px] leading-snug break-words whitespace-pre-wrap">
          {j.error}
        </pre>
      )}
      <div className="pl-4">
        <JobRuns job={j.name} />
      </div>
    </li>
  )
}

function JobList({ jobs, deep, agent }: { jobs: JobRun[]; deep?: WebJob; agent: string }) {
  const panel = usePanel()
  const { shown, hidden, more } = useShown(jobs)
  return (
    <div id="st-area-jobs" className={clsx(SECTION, !panel && 'card overflow-hidden')}>
      <ul className="flex flex-col py-1">
        {deep && <DeepJob j={deep} agent={agent} />}
        {shown.map(r => (
          <Job key={r.id} r={r} />
        ))}
      </ul>
      <ShowMore hidden={hidden} onShow={more} />
    </div>
  )
}

function InstructionList({ rows, use }: { rows: InstructionRow[]; use?: InstructionUse }) {
  const panel = usePanel()
  const { shown, hidden, more } = useShown(rows)
  return (
    <div id="st-area-instructions" className={clsx(SECTION, !panel && 'card overflow-hidden')}>
      {use && use.limit > 0 && <UseBar use={use} />}
      <ul className="flex flex-col py-1">
        {shown.map(w => (
          <li
            key={w.id}
            className={clsx('min-w-0 border-t border-line py-1.5 first:border-t-0', panel ? 'px-3' : 'px-4')}
          >
            <div className="flex min-w-0 items-baseline gap-2 text-[12.5px]">
              <a
                href={href(...pageRoute('instructions')) + '#instruction-' + w.id}
                className="font-mono text-accent hover:underline"
              >
                #{w.id}
              </a>
              <span className="min-w-0 flex-1 break-words">{w.text}</span>
              <span className="flex-none text-[11.5px] text-mute">{w.state}</span>
            </div>
          </li>
        ))}
      </ul>
      <ShowMore hidden={hidden} onShow={more} />
    </div>
  )
}

function usePrompt(path?: string) {
  const [got, setGot] = useState<{ path: string; text: string } | null>(null)
  useEffect(() => {
    if (!path) return
    const ctl = new AbortController()
    getPrompt(path, ctl.signal)
      .then(t => {
        if (!ctl.signal.aborted) setGot({ path, text: t.replace(FRONT_MATTER, '') })
      })
      .catch((e: unknown) => {
        if (!ctl.signal.aborted) setGot({ path, text: 'error: ' + errorText(e) })
      })
    return () => ctl.abort()
  }, [path])
  return got && got.path === path ? got.text : null
}

const inCmux = () => new URLSearchParams(location.search).get('in') === 'cmux'

// In the panel a file opens in the wide tab; in a browser without cmux the panel shows it itself.
function FileList({ m, sel }: { m: Member; sel?: number }) {
  const panel = usePanel()
  return (
    <div>
      {(m.prompts ?? []).map((p, i) => (
        <a
          key={p}
          href={memberHref(m.role, String(i))}
          onClick={e => {
            if (!panel || !inCmux()) return
            e.preventDefault()
            openWide(...memberRoute(m.role, String(i)))
          }}
          className={clsx(
            'flex items-center gap-2 border-t border-line text-[12.5px] first:border-t-0 hover:bg-hover/70',
            panel ? 'px-3 py-2' : 'px-4 py-2',
            i === sel && 'bg-hover',
          )}
        >
          <ScrollText className="size-4 flex-none text-faint" />
          <span className="min-w-0 flex-1 truncate font-mono">{p}</span>
          {panel && <WideMark />}
        </a>
      ))}
    </div>
  )
}

function PromptText({ path }: { path: string }) {
  const text = usePrompt(path)
  if (text === null) return <Loader2 className="m-4 size-4 animate-spin text-faint" />
  return (
    <Md className="max-w-[60rem] p-4" breaks={false}>
      {text}
    </Md>
  )
}

function PromptFiles({ m, file, show }: { m: Member; file: number; show: boolean }) {
  const path = m.prompts?.[file] ?? m.prompts?.[0]
  return (
    <div className={clsx(SECTION, 'border-b border-line')}>
      <FileList m={m} sel={show ? file : undefined} />
      {show && path && (
        <div className="border-t border-line">
          <PromptText path={path} />
        </div>
      )}
    </div>
  )
}

// While another file loads, the last loaded text of the same agent stays.
function useMemoryFile(agent: string, path: string, given?: string) {
  const [got, setGot] = useState<{ agent: string; text: string } | null>(null)
  useEffect(() => {
    if (given !== undefined) return
    const ctl = new AbortController()
    getMemoryFile(agent, path, ctl.signal)
      .then(text => {
        if (!ctl.signal.aborted) setGot({ agent, text })
      })
      .catch((e: unknown) => {
        if (!ctl.signal.aborted) setGot({ agent, text: 'error: ' + errorText(e) })
      })
    return () => ctl.abort()
  }, [agent, path, given])
  if (given !== undefined) return given
  return got && got.agent === agent ? got.text : null
}

// The agent's own folder, read-only: its files and the text of the picked one; `given` is the kit's text for every file.
function MemoryFiles({ agent, files, given }: { agent: string; files: string[]; given?: string }) {
  const panel = usePanel()
  const [picked, setPicked] = useState(files[0])
  const path = files.includes(picked) ? picked : files[0]
  const text = useMemoryFile(agent, path, given)
  const { shown, hidden, more } = useShown(files)
  return (
    <div className={clsx(SECTION, 'border-b border-line')}>
      {shown.map(f => (
        <button
          key={f}
          type="button"
          aria-pressed={f === path}
          onClick={() => setPicked(f)}
          className={clsx(
            'flex w-full cursor-pointer items-center gap-2 border-t border-line text-left text-[12.5px] first:border-t-0 hover:bg-hover/70',
            panel ? 'px-3 py-2' : 'px-4 py-2',
            f === path && 'bg-hover',
          )}
        >
          <ScrollText className="size-4 flex-none text-faint" />
          <span className="min-w-0 flex-1 truncate font-mono">{f}</span>
        </button>
      ))}
      <ShowMore hidden={hidden} onShow={more} />
      <div className="min-h-dvh border-t border-line">
        {text === null ? (
          <Loader2 className="m-4 size-4 animate-spin text-faint" />
        ) : (
          <Md className="max-w-[60rem] p-4" breaks={false}>
            {text}
          </Md>
        )}
      </div>
    </div>
  )
}

type Panel = {
  label: string
  body: (d: MemberData) => ReactNode
  count?: (d: MemberData) => { n: number; tone?: Tone }
  first?: boolean // the tab sits right after Banter
}

const PANELS: Record<string, Panel> = {
  docs: {
    label: 'Design',
    body: ({ card }) => (
      <>
        <DesignRules cites={card?.cites ?? []} />
        <Doc id="rules" title="Design rules" md={designRules} anchors />
        <Doc id="pages" title="Page rules" md={pageRules} anchors />
        <Doc id="ux" title="UX rules" md={noOwner(ux)} />
        <Doc id="agent" title="Designer agent" md={noFront(designer)} />
      </>
    ),
  },
  security: { label: 'Security', body: ({ m, security }) => <SecurityLink agent={m.role} sec={security} /> },
  usage: {
    label: 'Usage',
    first: true,
    body: ({ accounts = [] }) => <UsagePanel accounts={accounts} />,
    count: ({ accounts = [] }) => ({
      n: strained(accounts).length,
      tone: accounts.some(a => a.state === 'rejected') ? 'fail' : undefined,
    }),
  },
}

// The tab an anchor of the page lives on; a message sits in the Banter of its sender and in the user's Messages.
export function tabOfAnchor(anchor: string, role: string): string | undefined {
  if (anchor.startsWith('panel-')) return anchor.slice('panel-'.length)
  if (anchor.startsWith('rule-')) return 'docs'
  if (anchor.startsWith('said-')) return role === 'user' ? 'messages' : 'banter'
  if (anchor === 'st-area-talk' || anchor.startsWith('message-') || anchor.startsWith('run-')) return 'banter'
  if (anchor === 'st-area-history') return 'history'
  if (anchor === 'st-area-queue') return 'queue'
  return undefined
}

type TabDef = { id: string; label: string; count?: number; tone?: Tone; body: ReactNode }

// The hero's act line: the run at work, else the last run or a wait; away and off leave the reason to the Hero.
export function memberLine(
  working: boolean,
  runs: MemberRun[],
  last: AreaRun[] | undefined,
  away: boolean,
  off: boolean,
  now: number,
  wait?: AreaWait,
): string {
  if (off) return ''
  const n = wait?.queue?.length ?? 0
  const queued = !wait || !n ? '' : `${wait.reason || 'starts next: ' + (wait.next ?? '')} · ${n} waiting`
  if (working) return queued ? `${runs[0].text} · ${queued}` : runs[0].text
  if (queued) return queued
  if (away) return ''
  const done = (last ?? []).filter(r => r.ended).sort((a, b) => (b.ended ?? 0) - (a.ended ?? 0))[0]
  if (!done?.ended) return 'waits for a message'
  const age = ageOf(done.ended, now / 1000)
  const res = done.result?.split('\n')[0].trim()
  return `last run ${age === 'now' ? 'just now' : age + ' ago'}${res ? ' · ' + res : ''}`
}

// The member's hero: its critter, state and actions, roles and scope, what it does now, its features.
function MemberHero({ d }: { d: MemberData }) {
  const { m, card, runs, rollouts } = d
  const panel = usePanel()
  const pageMenu = useContext(PageMenuContext)
  const b = useBoard()
  const now = useNow(30_000)
  const flash = useItemFlash({ runs: card?.runs })
  const a = card?.area
  const nick = m.nick || m.title
  const working = runs.length > 0
  const deck = useMemo(() => toSays(b?.decks?.[m.role]), [b?.decks, m.role])
  const line = useDeckLine(deck)
  const say: Say = working
    ? { text: 'On it', sub: runs[0].text, tone: 'work' }
    : (line ?? { text: 'Idle', tone: 'idle' })
  const away = awayOf(card?.runs, working, now)
  const off = b ? featureOff(b, m.role) : undefined
  const stop = runs.length === 1 ? stopOf(runs[0].session, rollouts) : undefined
  const memberActs = useMemberHeroActs(
    m,
    card,
    stop && {
      ...stop,
      label: stop.title,
      icon: <Square className="size-3 fill-current" />,
      button: <StopBtn stop={stop} className="size-7 !px-0" />,
    },
  )
  const where = a && [...(a.paths ?? []), ...(a.topics ?? [])].join(', ')
  return (
    <Hero
      band={panel}
      who={m.role}
      deck={deck}
      act={{
        kind: 'node',
        id: 'stage',
        node: <Spots spots={[]} say={say} />,
        line: memberLine(working, runs, card?.runs, away, !!off, now, card?.wait),
      }}
      mascot={size => <Face m={m} runs={runs.length} size={size} />}
      away={away}
      off={off}
      title={nick}
      tone={working ? 'work' : 'idle'}
      now={flash}
      state={working ? 'working' : 'idle'}
      actions={[...memberActs, ...pageMenu]}
      meta={[
        (m.roles ?? []).join(' · '),
        m.model && [m.model, m.effort].filter(Boolean).join(' · '),
        m.roles?.includes('area') && (m.writes ? 'writes' : 'read-only'),
        a && (
          <span key="scope" title={where || undefined}>
            {'scope ' + a.scope}
          </span>
        ),
        card?.every && 'every ' + card.every,
        card?.deep_every && 'deep ' + card.deep_every,
      ]}
      extra={
        <div className="mt-2">
          {m.what && <p className="pb-1.5 text-[12.5px] text-mute">{m.what}</p>}
          {runs.length > 1 &&
            runs.map(r => {
              const own = stopOf(r.session, rollouts)
              return (
                <div key={r.session.name} className="flex min-w-0 items-center gap-2 pb-1.5 text-[12.5px]">
                  <Dot tone="work" pulse />
                  <ToneText tone="work">{r.text}</ToneText>
                  <span className="min-w-0 truncate font-mono text-[11.5px] text-faint">{r.session.name}</span>
                  {own && <StopBtn stop={own} className="ml-auto flex-none" />}
                </div>
              )
            })}
          <FeatureChips role={m.role} features={d.features ?? []} />
          <CommandErrors target={m.role} />
        </div>
      }
    />
  )
}

// The UI kit is its own page, in cmux its own tab outside wide mode; its link closes the tab strip.
function KitLink() {
  const [size, setSize] = useState<string>()
  // The catalog loads with the first hover or focus, not with the page.
  const measure = () => {
    void kitSummary().then(setSize)
  }
  return (
    <a
      href={href(...KIT_ROUTE)}
      title={size}
      onPointerEnter={measure}
      onFocus={measure}
      onClick={e => {
        if (!inCmux()) return
        e.preventDefault()
        openKit(...KIT_ROUTE)
      }}
      className="flex h-9 flex-none items-center gap-1.5 border-b border-line px-2 text-[13px] whitespace-nowrap text-mute hover:text-fg"
    >
      UI kit
      <WideMark />
    </a>
  )
}

function MemberPins({ role }: { role: string }) {
  const board = useBoard()
  return <PinCatalog pins={memberCatalog(role, board ?? {})} />
}

type SeatLine = { feature: string; verbs: string[] }

// The seats the agent holds across the features, in feature order.
function seatsOf(role: string, features: FeatureRow[]): SeatLine[] {
  return features.flatMap(f =>
    (f.seats ?? []).filter(s => s.agent === role).map(s => ({ feature: f.name, verbs: s.verbs ?? [] })),
  )
}

// What the agent may do and where: what its area run returns, then a row per seat, linking its feature.
function MemberAccess({ seats, outputs }: { seats: SeatLine[]; outputs: string[] }) {
  const panel = usePanel()
  const { shown, hidden, more } = useShown(seats)
  return (
    <div id="st-area-access" className={clsx(SECTION, !panel && 'card overflow-hidden')}>
      {outputs.length > 0 && (
        <div className="flex min-w-0 flex-col gap-1 border-t border-line px-3 py-2 text-[13px] first:border-t-0">
          <span>Run output</span>
          <div className="font-mono text-[11.5px] break-words text-faint">{outputs.join(' · ')}</div>
        </div>
      )}
      {shown.map(s => (
        <div
          key={s.feature}
          className="flex min-w-0 flex-col gap-1 border-t border-line px-3 py-2 text-[13px] first:border-t-0"
        >
          <div className="flex items-baseline gap-3">
            <a href={featureHref(s.feature)} className="font-mono text-accent hover:underline">
              {s.feature}
            </a>
          </div>
          {s.verbs.length > 0 ? (
            <details>
              <summary className="cursor-pointer text-[11.5px] text-mute">{s.verbs.length} verbs</summary>
              <div className="font-mono text-[11.5px] break-words text-faint">{s.verbs.join(' · ')}</div>
            </details>
          ) : (
            <div className="text-[11.5px] text-mute">no verbs</div>
          )}
        </div>
      ))}
      <ShowMore hidden={hidden} onShow={more} />
    </div>
  )
}

function tabsOf(d: MemberData, file: number, showFile: boolean, memoryText?: string): TabDef[] {
  const { m, card, deliveries, use } = d
  const seats = seatsOf(m.role, d.features ?? [])
  const delivered = d.deliveriesTotal ?? deliveries.length
  const asks = d.asks.filter(a => a.agent === m.role)
  const subs = card?.subscriptions ?? []
  const jobs = card?.jobs ?? []
  const reached = reaching(d.instructions, d.targets, m.role)
  const panels = (m.panels ?? []).flatMap(p => {
    const panel = PANELS[p]
    if (!panel) return []
    const badge = panel.count?.(d)
    return [
      {
        tab: { id: p, label: panel.label, count: badge?.n, tone: badge?.tone, body: panel.body(d) },
        first: !!panel.first,
      },
    ]
  })
  const messages = d.messages ?? []
  const wait = card?.wait
  const queued = wait?.queue?.length ?? 0
  const ran = card?.runs?.length ?? 0
  const tabs: (TabDef | false | undefined)[] = [
    messages.length > 0 && {
      id: 'messages',
      label: 'Messages',
      count: messages.filter(x => x.said.state === 'open').length,
      tone: 'you',
      body: <Messages rows={messages} />,
    },
    card && {
      id: 'banter',
      label: 'Banter',
      count: card.talk,
      body: (
        <>
          <Asks asks={asks} />
          <Conversation c={card} id="st-area-talk" flush={false} className={SECTION} headless />
        </>
      ),
    },
    ...panels.filter(p => p.first).map(p => p.tab),
    !!card &&
      !!wait &&
      queued > 0 && {
        id: 'queue',
        label: 'Queue',
        count: queued,
        body: <MemberQueue agent={card.area.agent} wait={wait} />,
      },
    !!card && ran > 0 && { id: 'history', label: 'History', count: ran, body: <MemberHistory card={card} /> },
    (subs.length > 0 || delivered > 0) && {
      id: 'inbox',
      label: 'Inbox',
      count: delivered,
      body: (
        <>
          <Subscriptions subscriptions={subs} />
          {delivered > 0 && (
            <Section
              id="st-area-deliveries"
              title="Deliveries"
              count={delivered}
              fixed
              className={SECTION}
              right={<OpenLink to={pageRoute('deliveries', m.role)} label="Deliveries" />}
            >
              <DeliveryList rows={deliveries} more={d.deliveriesMore} />
            </Section>
          )}
        </>
      ),
    },
    (jobs.length > 0 || !!card?.deep) && {
      id: 'jobs',
      label: 'Jobs',
      count: jobs.length + (card?.deep ? 1 : 0),
      body: <JobList jobs={jobs} deep={card?.deep} agent={m.role} />,
    },
    d.memory.length > 0 && {
      id: 'memory',
      label: 'Memory',
      count: d.memory.length,
      body: <MemoryFiles agent={m.role} files={d.memory} given={memoryText} />,
    },
    (reached.length > 0 || !!use?.used) && {
      id: 'instructions',
      label: 'Instructions',
      count: reached.length,
      body: <InstructionList rows={reached} use={use} />,
    },
    (seats.length > 0 || !!m.outputs?.length) && {
      id: 'access',
      label: 'Access',
      count: seats.length,
      body: <MemberAccess seats={seats} outputs={m.outputs ?? []} />,
    },
    { id: 'pins', label: 'Pins', count: 1, body: <MemberPins role={m.role} /> },
    (m.prompts?.length ?? 0) > 0 && {
      id: 'prompt',
      label: 'Prompt',
      body: <PromptFiles m={m} file={file} show={showFile} />,
    },
    ...panels.filter(p => !p.first).map(p => p.tab),
  ]
  return tabs.filter((t): t is TabDef => !!t)
}

// The member page: everything about one member, a tab each; an empty tab is not drawn.
export function MemberView(
  props: MemberData & { file: number; showFile: boolean; opens?: string; memoryText?: string },
) {
  const { file, showFile, opens, memoryText, ...d } = props
  const panel = usePanel()
  const anchor = useAnchor()
  const [picked, setPicked] = useState(opens ?? tabOfAnchor(anchor, d.m.role))
  const [seen, setSeen] = useState(anchor)
  if (anchor !== seen) {
    setSeen(anchor)
    const t = tabOfAnchor(anchor, d.m.role)
    if (t) setPicked(t)
  }
  const tabs = tabsOf(d, file, showFile, memoryText)
  const active = tabs.find(t => t.id === picked) ?? tabs[0]
  // A drained Queue drops the pick, so a refill leaves the open tab and its Composer alone.
  if (picked === 'queue' && active && active.id !== picked) setPicked(active.id)
  useAnchorFlash(undefined, !(active?.id === 'banter' && banterAnchor(anchor)))
  const panelAnchor = anchor.startsWith('panel-') ? anchor : undefined
  return (
    <div className="flex min-w-0 flex-col">
      <div className={clsx('px-3', panel && 'pt-2')}>
        <PageHead
          title={d.m.nick || d.m.title}
          meta={d.m.nick ? <HeadChips items={[d.m.role]} /> : undefined}
          menu={panel ? false : undefined}
        />
      </div>
      {panel ? (
        <MemberHero d={d} />
      ) : (
        <div className="px-3">
          <CommandErrors target={d.m.role} />
        </div>
      )}
      <div className="px-3">
        {tabs.length > 0 && (
          <div data-testid="tab-row" id={panelAnchor} className="flex items-stretch">
            <div className="min-w-0 flex-1">
              <TabStrip
                tabs={tabs.map(({ id, label, count, tone }) => ({
                  id,
                  label,
                  count: count || undefined,
                  tone,
                }))}
                value={active.id}
                onChange={setPicked}
                flush
              />
            </div>
            {d.m.panels?.includes('kit') && <KitLink />}
          </div>
        )}
      </div>
      {active && <div className={clsx('flex min-h-dvh min-w-0 flex-col', !panel && 'gap-3 px-3')}>{active.body}</div>}
    </div>
  )
}

export function MemberPage({ role, part }: { role: string; part?: string }) {
  const panel = usePanel()
  const b = useBoard()
  const m = memberOf(role)
  const readDeliveries = useCallback<ReadWindow<DeliveryRow, DeliveryPage>>(
    (before, signal) => getDeliveryWindow({ member: role }, before, signal),
    [role],
  )
  const win = useWindow({ scope: role, stamp: useTick(10000), read: readDeliveries, order: deliveryOrder })
  const mem = usePoll(role, getMemory, 10000)
  if (!m) return <Empty>No such member</Empty>
  if (!b) return null
  const numeric = part !== undefined && /^\d+$/.test(part)
  return (
    <MemberView
      m={m}
      card={b.areas?.find(c => c.area.agent === role)}
      runs={runsByMember(b.sessions, b.areas ?? []).get(role) ?? []}
      deliveries={win.entries}
      deliveriesTotal={win.total}
      deliveriesMore={<ShowMore hidden={win.hidden} busy={win.busy} onShow={win.more} />}
      instructions={b.instructions}
      targets={b.instruction_targets ?? []}
      use={b.instruction_use?.find(u => u.agent === role)}
      asks={agentMovesOf(b, role).map(askOf)}
      accounts={b.accounts ?? []}
      security={b.security}
      rollouts={b.rollouts}
      memory={mem.data ?? []}
      features={b.features ?? []}
      messages={role === 'user' ? userMessages(b.areas ?? [], waitingMoves(b)) : undefined}
      file={numeric ? Number(part) : 0}
      showFile={!panel || numeric}
      opens={numeric ? 'prompt' : undefined}
    />
  )
}
