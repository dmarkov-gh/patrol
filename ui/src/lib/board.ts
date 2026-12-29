import { ApproveUser, ColPick } from '../api/tracker'
import { intakeOn, LEADER_PAGE, leaderOf } from '../pages/leader/leader'
import { garageMark, kindOf } from './garage'

import type { Run, StoredAsk } from '../api/area'
import type { Approval } from '../api/tracker'
import type { AccountUsage, Cause, FeatureRow, LeaderCard } from '../api/web'
import type { ItemView } from './cards'
import type {
  Board,
  InstructionRow,
  IssueRow,
  Move,
  MRRow,
  PlannerAsk,
  ReleaseRow,
  RolloutRow,
  TaskRow,
  Tone,
} from './types'

export const allTasks = (b: Board | null) => (b?.groups ?? []).flatMap(g => g.tasks)

export const findTask = (b: Board | null, key: string) => allTasks(b).find(t => t.key === key)

const slug = (url: string) => url.replace(/^https?:\/\/[^/]+\//, '').replace(/\W+/g, '-')

export const mrAnchor = (m: MRRow) => 'mr-' + slug(m.url)

export const releaseAnchor = (r: ReleaseRow) => 'rel-' + slug(r.url)

export const rolloutAnchor = (r: RolloutRow) => 'ro-' + r.id

export const releaseDone = (r: ReleaseRow) => r.prod === 'success'

export const rolloutDone = (r: RolloutRow) => r.status === 'done'

// A deploy that serves its ref and waits for the user's pick of checks.
export const rolloutChoosing = (r: RolloutRow) => r.status === 'choosing'

export const jobDown = (j: { state: string }) => j.state === 'error' || j.state === 'overdue'

export function match(q: string, ...xs: (string | undefined | null)[]): boolean {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean)
  const text = xs.filter(Boolean).join(' ').toLowerCase()
  return words.every(w => text.includes(w))
}

// `pictures !92` or `pictures!92` as `!92 pictures`; anything else unchanged.
export const refName = (name: string) => name.replace(/^(.*?)\s*!(\d+)$/, '!$2 $1').trim()

export const serviceOf = (name: string) => name.slice(name.indexOf(' ') + 1)

// MRs, releases and rollouts whose task is not on the Tasks page (no key, or an epic's or unknown key).
export function unlinked(b: Board) {
  const keys = new Set(b.groups.filter(g => g.name !== 'Epics').flatMap(g => g.tasks.map(t => t.key)))
  const loose = (x: { key?: string }) => !x.key || !keys.has(x.key)
  return { mrs: b.mrs.filter(loose), rel: b.releases.filter(loose), ro: b.rollouts.filter(loose) }
}

// Failed commands that no task row shows on its act line.
const failedCommands = (b: Board) =>
  b.commands.filter(c => c.state === 'failed' && !allTasks(b).some(t => t.key === c.target))

export const closed = (i: IssueRow) => ['done', 'wontfix', 'split', 'merged'].includes(i.state)

// Held, and the steward's last comment is unanswered and kindless: a kind is patrol-written.
export const commentAsked = (i: IssueRow) => {
  if (closed(i) || !i.flow?.held) return false
  const last = i.flow.comments?.at(-1)
  return last?.author === 'steward' && !last.reply_to && !last.kind
}

export const yours = (i: IssueRow) => !closed(i) && (i.state === 'asking' || i.move === 'user' || commentAsked(i))

export const yourState = (i: IssueRow) => (i.state === 'asking' || commentAsked(i) ? 'asks you' : 'your move')

const WAITING: Record<string, string> = { proposed: 'to approve', 'off-asked': 'to turn off' }

export const instructionWaiting = (w: InstructionRow): string | undefined => WAITING[w.state]

export const youIssues = (issues: IssueRow[]) => {
  const mine = issues.filter(yours)
  return [...mine.filter(i => i.state === 'asking'), ...mine.filter(i => i.state !== 'asking')]
}

// Working, or new with a step grooming it.
export const inWork = (i: IssueRow) => i.state === 'working' || !!i.grooming

const SIZES = ['S', 'M', 'L']

// The issue's place in the take queue, the rest after it.
const queueAt = (i: IssueRow) => i.flow?.queue || Number.MAX_SAFE_INTEGER

// The order patrol takes queued issues in.
export const byQueue = (x: IssueRow, y: IssueRow) =>
  queueAt(x) - queueAt(y) ||
  Number(y.state === 'open') - Number(x.state === 'open') ||
  SIZES.indexOf(x.size ?? 'M') - SIZES.indexOf(y.size ?? 'M') ||
  y.id - x.id

export type IssueGroups = { work: IssueRow[]; queued: IssueRow[]; landed: IssueRow[] }

export type LandedCheck = { user: true } | { user: false; agent: string; due?: number }

// What a landed issue waits for: the user when a check was handed to them (no agent), else the check due first.
export function landedCheck(i: IssueRow): LandedCheck | undefined {
  const open = (i.flow?.actions ?? []).filter(a => a.state === 'open' && a.bind?.startsWith('after:'))
  if (open.some(a => !a.agent)) return { user: true }
  const [first] = open.sort((x, y) => (x.due || Infinity) - (y.due || Infinity))
  return first && { user: false, agent: first.agent ?? '', ...(first.due ? { due: first.due } : {}) }
}

// The open issues that do not wait for the user, each in one group: in work the newest first, landed too after those
// whose check waits for the user.
export function openIssueGroups(issues: IssueRow[]): IssueGroups {
  const rest = issues.filter(i => !closed(i) && !yours(i))
  const newest = (x: IssueRow, y: IssueRow) => y.at - x.at || y.id - x.id
  return {
    work: rest.filter(inWork).sort(newest),
    queued: rest.filter(i => !inWork(i) && i.state !== 'landed').sort(byQueue),
    landed: rest
      .filter(i => i.state === 'landed')
      .sort((x, y) => Number(!!landedCheck(y)?.user) - Number(!!landedCheck(x)?.user) || newest(x, y)),
  }
}

// What waits for the user, oldest first; a review's question has its row.
export const waitingMoves = (b: Board | null): Move[] =>
  (b?.moves ?? []).filter(m => !(m.kind === 'question' && m.item_kind === 'review'))

// An item's open questions and actions.
export const itemMovesOf = (b: Board, id: number) =>
  waitingMoves(b).filter(m => m.item === id && (m.kind === 'question' || m.kind === 'action'))

// What an agent asks of the user outside any issue.
export const agentMovesOf = (b: Board, agent: string) =>
  waitingMoves(b).filter(m => m.kind === 'action' && !m.item && m.sender === agent)

// The open checks of an issue: an agent's to run, never the user's move.
export const checksOf = (i: IssueRow) => (i.flow?.actions ?? []).filter(a => a.agent && a.state === 'open')

export type ApprovalState = 'not asked' | 'open' | 'approved' | 'reworked' | 'wontfix' | 'outdated' | 'answered'

export type ApprovalView = { bind: string; by: string; step?: string; state: ApprovalState; handed?: boolean }

// An open approval waits on the user: their own, or one an agent handed to them.
export const onUser = (a: Pick<ApprovalView, 'by' | 'handed'>) => a.by === ApproveUser || !!a.handed

// The binds in the order of an issue's flow.
const APPROVAL_ORDER = [
  'after:groom',
  ...['plan', 'mockup', 'code', 'checks', 'review', 'design', 'land'].map(s => 'before:' + s),
]

// `moved` closes an approve given on a change the lane no longer holds; patrol asks again.
const APPROVAL_ANSWER: Record<string, ApprovalState> = {
  approve: 'approved',
  rework: 'reworked',
  wontfix: 'wontfix',
  moved: 'outdated',
}

// The options of a groom ask by the action they take.
const GROOM_ANSWER: Record<string, ApprovalState> = { approve: 'approved', reply: 'reworked', drop: 'wontfix' }

// The user's after:groom approval is the flow's groom ask and never opens in the record.
function groomApproval(i: IssueRow): Pick<ApprovalView, 'step' | 'state'> {
  const ask = i.flow?.groom_ask
  if (!ask || ask.answer_key === '-') return { state: 'not asked' }
  if (!ask.answered) return { step: 'groom', state: 'open' }
  const action = ask.options.find(o => o.key === ask.answer_key)?.action ?? ''
  return { step: 'groom', state: GROOM_ANSWER[action] ?? 'answered' }
}

function approvalState(a: Approval): ApprovalState {
  if (a.open) return 'open'
  if (!a.asked) return 'not asked'
  return APPROVAL_ANSWER[a.answer ?? ''] ?? 'answered'
}

export const approvalsOf = (i: IssueRow): ApprovalView[] =>
  [...(i.flow?.approvals ?? [])]
    .sort((x, y) => APPROVAL_ORDER.indexOf(x.bind) - APPROVAL_ORDER.indexOf(y.bind))
    .map(a => ({
      bind: a.bind,
      by: a.by,
      ...(a.bind === 'after:groom' && a.by === ApproveUser
        ? groomApproval(i)
        : { step: a.step, state: approvalState(a) }),
      ...(a.open && a.handed ? { handed: true } : {}),
    }))

// The open approval that waits on the user's ask `ask` of issue `item`: theirs, or one an agent handed to them.
export function approvalOfAsk(b: Board | null, item: number | undefined, ask: number): ApprovalView | undefined {
  const i = b?.steward?.issues.find(x => x.id === item)
  const a = i?.flow?.approvals?.find(x => x.open && x.ask === ask)
  return a && { bind: a.bind, by: a.by, step: a.step, state: 'open', handed: a.handed }
}

// The id in a proposal's, instruction's or offer's ref (`proposal:4`).
export const refId = (ref?: string) => Number(ref?.split(':')[1])

export const isOffer = (m: Move) => !!m.ref?.startsWith('offer:')

// A task an agent offers from the requests whose marks name it.
export type Offer = { id: number; title: string; why: string; from: string; at: number; requests: InstructionRow[] }

export function offerOf(b: Board, m: Move): Offer {
  const id = refId(m.ref)
  return {
    id,
    title: m.text,
    why: m.blocks?.facts?.why ?? '',
    from: b.areas?.find(x => x.area.agent === m.sender)?.area.name || m.sender,
    at: m.at,
    requests: b.instructions.filter(w => w.marks?.some(x => x.offer === id)),
  }
}

export const offersOf = (b: Board) => (b.moves ?? []).filter(isOffer).map(m => offerOf(b, m))

// The question the planner of a task waits on.
export function plannerAskOf(b: Board | null, key: string): PlannerAsk | undefined {
  const m = (b?.moves ?? []).find(x => x.kind === 'question' && !x.item && x.task === key)
  return m && { id: m.id, at: m.at, question: m.text, options: m.options ?? [] }
}

// A move as the ask an agent makes of the user.
export const askOf = (m: Move): StoredAsk => ({
  id: m.id,
  agent: m.sender,
  run: m.run ?? 0,
  item: m.item,
  bind: m.bind,
  at: m.at,
  text: m.text,
  command: m.command ?? '',
  dir: m.dir ?? '',
  tried: m.tried,
  state: 'open',
  answer: '',
  answered_at: 0,
  url: m.blocks?.facts?.page,
  shots: m.blocks?.refs?.filter(r => r.kind === 'file').length,
  options: m.options,
  pick: m.blocks?.question?.pick,
})

export function yourMove(b: Board) {
  const mrs = b.mrs.filter(m => ['you', 'done', 'fail'].includes(m.tone))
  const rel = b.releases.filter(r => r.tone !== 'work')
  const rev: ItemView[] = (b.leaders?.find(l => l.role === 'inspector')?.cards ?? []).filter(c => c.column === ColPick)
  const ro = b.rollouts.filter(r => r.tone === 'fail' || rolloutChoosing(r))
  const moves = waitingMoves(b)
  const issues = youIssues(b.steward.issues).filter(i => !moves.some(m => m.kind === 'question' && m.item === i.id))
  return { mrs, rel, rev, ro, moves, issues }
}

// The id of a Garage row in the page's hash, which the router never decodes.
export const garageAnchor = (c: Cause) => 'garage-' + (c.id ?? c.kind + ':' + c.what).replace(/[^\w.:-]/g, '-')

// The Garage rows that wait for the user's fix.
export const garageMoves = (b: Board): Cause[] =>
  [...b.causes, ...(b.errors ?? [])].filter(c => kindOf(c, b.mechanic_run) === 'fix')

// A task whose planner has an open question reads `asks you`; a phase word names every other state.
export const askWord = (t: Pick<TaskRow, 'asks'>) => (t.asks ? 'asks you' : undefined)

export const phaseOf = (t?: TaskRow) => t?.line.replace(/^working:\s*/, '') ?? ''

// The one state label of a task row, in the panel and at wide; nothing for an idle task.
export function taskState(t: TaskRow): { text: string; tone: TaskRow['tone'] } | null {
  if (t.stopping) return { text: 'stopping · ' + t.stopping, tone: 'work' }
  if (t.line === 'idle') return null
  return { text: askWord(t) ?? phaseOf(t), tone: t.tone }
}

type MoveWord = { verb: string; why: string }

function taskMove(t: TaskRow): MoveWord {
  if (t.asks && !t.stopping) return { verb: 'Answer planner', why: t.line }
  if (t.fresh) return { verb: 'Read the MR news', why: t.news.join(' · ') }
  return { verb: 'Look', why: t.line }
}

function mrVerb(m: MRRow): string {
  if (!m.part && (m.threads > 0 || m.badge.includes('thread'))) return 'Answer threads'
  if (m.badge === 'CI failed') return 'Fix CI'
  if (m.can.merge) return 'Merge'
  return m.badge
}

function releaseVerb(r: ReleaseRow): string {
  if (r.can.prod) return 'Deploy ' + r.tag + ' to prod'
  if (r.can.tag) return r.next ? 'Tag ' + r.next : 'Tag'
  const failed = (['pipeline', 'stage', 'prod'] as const).find(k => r[k] === 'failed')
  return failed ? 'Check ' + failed : 'Look'
}

export function moveOf(row: TaskRow | MRRow | ReleaseRow | RolloutRow): MoveWord {
  if ('summary' in row) return taskMove(row)
  if ('approvals' in row) return { verb: mrVerb(row), why: row.name }
  if ('tag' in row) return { verb: releaseVerb(row), why: row.name + ' ' + row.tag }
  if (rolloutChoosing(row)) return { verb: 'Pick checks', why: `${row.service} ${row.env} ${row.ref}` }
  return { verb: 'Check the deploy', why: row.verdict ?? row.status }
}

export type Badge = { n: number | string; tone?: 'you' | 'fail' | 'work' | 'idle' }

const counted = (n: number, tone?: Badge['tone']): Badge | null => (n ? { n, tone } : null)

export type Link = { connected: boolean; stale: boolean }

type LinkState = 'up' | 'lost' | 'gone'

// A link lost this long gives the page way to the robot.
export const GONE_MS = 30000

// `gone` is a lost link of GONE_MS or more outside an update, which drops the link on purpose.
export function linkState(connected: boolean, lostAt: number, now: number, updating: boolean): LinkState {
  if (connected) return 'up'
  return lostAt > 0 && now - lostAt >= GONE_MS && !updating ? 'gone' : 'lost'
}

const BADGES: Record<string, (b: Board) => Badge | null> = {
  issues: b => counted(youIssues(b.steward.issues).length, 'you'),
}

export const badge = (b: Board | null, id: string): Badge | null => (b ? (BADGES[id]?.(b) ?? null) : null)

export type Status = 'running' | 'error' | 'paused' | 'waiting'

// A status and why, the words the dot's tip shows.
type StatusWhy = { st: Status; why: string }

const LOST = 'patrol is not answering'

const stopping = (b: Board): StatusWhy | null => (b.state === 'stopping' ? { st: 'running', why: 'stopping' } : null)

function settling(b: Board, link?: Link): StatusWhy | null {
  if (link?.stale) return { st: 'waiting', why: 'this page is stale: reload it' }
  if (b.state.startsWith('held')) return { st: 'paused', why: b.state }
  if (b.state === 'checking') return { st: 'running', why: 'checking' }
  return null
}

function patrolStatus(b: Board, link?: Link): StatusWhy | null {
  if (link && !link.connected) return { st: 'error', why: LOST }
  const stop = stopping(b)
  if (stop) return stop
  if (b.jobs.some(jobDown) || failedCommands(b).length) return { st: 'error', why: 'a check or command failed' }
  return settling(b, link)
}

export function statusWhy(b: Board | null, id: string, link?: Link): StatusWhy | null {
  if (!b) return null
  if (id === 'patrol') return patrolStatus(b, link)
  return null
}

export const status = (b: Board | null, id: string, link?: Link): Status | null => statusWhy(b, id, link)?.st ?? null

// What a nav item does now: sleeps, works, or flashes the end of a run.
export type Now = 'sleep' | 'busy' | 'ok' | 'fail'

// A leader's gate: not live stops its feature, not ready and intake off take nothing new.
type Off = 'not-live' | 'not-ready' | 'intake-off'

export type NavMark = { count: number; now: Now; off?: Off; tone?: Tone }

const roleOfNav = (id: string) => Object.keys(LEADER_PAGE).find(r => LEADER_PAGE[r] === id)

const featureOf = (b: Board, role: string) => b.features?.find(f => f.name === (LEADER_PAGE[role] ?? role))

// What stops a role's feature: it is not live, or live and not ready.
export function featureOff(b: Board, role: string): 'not-live' | 'not-ready' | undefined {
  const f = featureOf(b, role)
  if (f && !f.live) return 'not-live'
  if (f && !f.ready) return 'not-ready'
  return undefined
}

// An epoch as `HH:MM:SS` in the page's zone.
export const clockOf = (epoch: number) =>
  new Date(epoch * 1000).toLocaleTimeString([], {
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  })

// An account's key as shown: a `dir:` fallback as it is, an account uuid by its first 8 characters.
export const accountKey = (account: string) => (account.startsWith('dir:') ? account : account.slice(0, 8))

// The account whose usage checks name `check` as a holder, with what that check says.
function usageHolder(b: Board, check: string): { account: AccountUsage; text: string } | undefined {
  for (const account of b.accounts ?? []) {
    const text = (account.holder ?? '').split('; ').find(h => h.startsWith(check + ':'))
    if (text) return { account, text }
  }
  return undefined
}

// The new features that wait for the user to turn them on, those they hold apart.
export const newFeatures = (b: Board): FeatureRow[] => (b.features ?? []).filter(f => f.new && f.off_by === f.name)

// Why work of the feature cannot start by hand: `<feature> not live|not ready: ` and the check holding it, for a usage
// check what it reports. Nothing while the feature takes work by hand, which a usage threshold alone does not stop.
export function handWhy(b: Board | null, feature: string): string | undefined {
  const f = b?.features?.find(x => x.name === feature)
  if (!b || !f || f.ready || f.hand) return undefined
  if (f.off_by) return `${feature} ${f.new ? 'new, waits to be turned on' : 'turned off by you'} (${f.off_by})`
  if (f.asleep) return feature + ' asleep'
  const state = f.live ? 'not ready' : 'not live'
  return `${feature} ${state}: ${(f.holder && usageHolder(b, f.holder)?.text) || f.holder || 'no check named'}`
}

// Why a session on the profile's account cannot start: its limit is rejected until a time.
export function limitWhy(b: Board | null, profile?: string): string | undefined {
  const a = profile ? b?.accounts?.find(x => x.profile === profile && x.state === 'rejected') : undefined
  return a?.rejected_until ? `${a.profile} account hits its usage limit until ${clockOf(a.rejected_until)}` : undefined
}

function leaderOff(b: Board, role: string): Off | undefined {
  return featureOff(b, role) ?? (intakeOn(b, role) ? undefined : 'intake-off')
}

export const AWAY_MS = 15 * 60_000

// An agent with nothing busy and no open run, whose last run ended AWAY_MS ago or never ran; `now` in ms.
export function awayOf(runs: Run[] | undefined, busy: boolean, now: number): boolean {
  if (busy || runs?.some(r => !r.ended)) return false
  return awaySince(Math.max(0, ...(runs ?? []).map(r => r.ended ?? 0)), now)
}

// Idle since `last` (epoch seconds, 0 for never); `now` in ms.
export const awaySince = (last: number, now: number) => now - last * 1000 >= AWAY_MS

export function navMark(b: Board | null, id: string, flash?: 'ok' | 'fail'): NavMark {
  if (!b) return { count: 0, now: flash ?? 'sleep' }
  if (id === 'patrol') {
    return { ...garageMark(b), now: flash ?? (b.jobs.some(j => j.state === 'running') ? 'busy' : 'sleep') }
  }
  const role = roleOfNav(id)
  if (!role) return { count: 0, now: 'sleep' }
  const l = leaderOf(b, role)
  const busy = !!l && (!!l.running || working(b, l))
  return { count: 0, now: flash ?? (busy ? 'busy' : 'sleep'), off: leaderOff(b, role) }
}

// The steps patrol only waits in; its make, ship and post run something.
const PATROL_WAITS = ['ci', 'team-review', 'merged', 'rollout']

// The open step that runs something. A review card of the Board carries its steps as `trail`.
export const busyStep = (c: ItemView) =>
  (c.steps ?? c.trail ?? []).findLast(s => s.attempt === c.attempt && !s.ended && !PATROL_WAITS.includes(s.step))

// The foreman's and inspector's `busy` counts frozen slots too, so they work only on an open step or planner turn.
function working(b: Board, l: LeaderCard): boolean {
  if (l.role === 'inspector') return l.cards.some(c => !!busyStep(c))
  if (l.role !== 'foreman') return l.busy > 0
  return (
    (b.tasks ?? []).some(t => t.parts.some(p => !!busyStep(p))) ||
    b.sessions.some(s => s.kind === 'planner' && s.state === 'running' && s.busy)
  )
}

// A leader's tip: what holds its feature, else its intake.
export function leaderTip(b: Board, role: string): string {
  const off = leaderOff(b, role)
  if (off === 'not-live' || off === 'not-ready') return featureOf(b, role)?.holder || off.replace('-', ' ')
  return intakeOn(b, role) ? 'intake on' : 'intake paused'
}

const TIP_MAX = 5

const listed = (xs: string[]) =>
  xs.slice(0, TIP_MAX).join(' · ') + (xs.length > TIP_MAX ? ` · +${xs.length - TIP_MAX}` : '')

const checkDown = (b: Board, name: string) => b.checks?.some(c => c.name === name && c.state !== 'up')

// What keeps a feature from live and from ready: the needs not there yet and the checks not up.
export function featureNeeds(b: Board, f: FeatureRow): { live: string[]; ready: string[] } {
  const need = (key: 'live' | 'ready') => (f.needs ?? []).filter(n => b.features?.some(x => x.name === n && !x[key]))
  return {
    live: [...need('live'), ...(f.live_checks ?? []).filter(c => checkDown(b, c))],
    ready: [...need('ready'), ...(f.ready_checks ?? []).filter(c => checkDown(b, c))],
  }
}

const TIP_NAMES = 2

// One line per non-empty group as `Group: a, b, +N`: the Garage, then Asleep, New, Turned off, Off, Down and Failing.
export function patrolLines(b: Board): string[] {
  const groups: [string, string[]][] = [
    ['Garage', [...b.causes, ...(b.errors ?? [])].filter(c => kindOf(c, b.mechanic_run) !== 'fine').map(c => c.what)],
    ['Asleep', (b.features ?? []).filter(f => f.asleep).map(f => f.name)],
    ['New', (b.features ?? []).filter(f => f.off_by && f.new).map(f => f.name)],
    ['Turned off', (b.features ?? []).filter(f => f.off_by && !f.new).map(f => f.name)],
    ['Off', (b.features ?? []).filter(f => (!f.live || !f.ready) && !f.asleep && !f.off_by).map(f => f.name)],
    ['Down', (b.checks ?? []).filter(c => c.state === 'down' && !c.resting).map(c => c.name)],
    ['Failing', [...b.jobs, ...(b.other_jobs ?? [])].filter(jobDown).map(j => j.label)],
  ]
  return groups
    .filter(([, names]) => names.length > 0)
    .map(([group, names]) => {
      const rest = names.length - TIP_NAMES
      return `${group}: ${[...names.slice(0, TIP_NAMES), ...(rest > 0 ? [`+${rest}`] : [])].join(', ')}`
    })
}

function leaderState(b: Board, role: string, f: FeatureRow | undefined): string {
  if (f?.asleep) return 'asleep'
  return featureOff(b, role)?.replace('-', ' ') ?? (intakeOn(b, role) ? 'intake on' : 'intake paused')
}

// A nav item's tip, its lines joined by a newline: `Label · state`, what is needed, the busy slots.
export function navTip(b: Board | null, id: string, label: string, link: Link): string {
  if (!b) return label
  if (id === 'patrol') {
    const lead = !link.connected ? LOST : (stopping(b) ?? settling(b, link))?.why
    return [`${label} · ${lead ?? 'ok'}`, ...(link.connected ? patrolLines(b) : [])].join('\n')
  }
  const role = roleOfNav(id)
  if (!role) return label
  const f = featureOf(b, role)
  const need = f ? featureNeeds(b, f) : { live: [], ready: [] }
  const l = leaderOf(b, role)
  return [
    `${label} · ${leaderState(b, role, f)}`,
    f && !f.ready && need.ready.length > 0 && `Ready need: ${listed(need.ready)}`,
    f && !f.live && need.live.length > 0 && `Live need: ${listed(need.live)}`,
    l && intakeOn(b, role) && `In work ${l.used}/${l.slots}`,
  ]
    .filter(Boolean)
    .join('\n')
}
