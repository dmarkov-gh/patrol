import { SeverityBlocker } from '../api/contract'
import { ByCode, ByPage, ByTest, StateWorking } from '../api/tracker'
import { ageOf } from '../ui/marks'
import { plural } from '../ui/text'
import { stepStage } from './registry'

import type * as api from '../api/tracker'
import type { IssueFlow, IssueRow, IssueState, Tone } from './types'

export type { ItemView, Ask, Option as AskOption, Output as StepOutput, Stats, Step } from '../api/tracker'

type ItemView = api.ItemView
const STATE: Record<api.State, IssueState> = {
  new: 'new',
  groomed: 'open',
  waiting: 'open',
  working: 'working',
  asking: 'asking',
  landed: 'landed',
  done: 'done',
  wontfix: 'wontfix',
  merged: 'merged',
}

export const rowAgeText = (at: number | undefined, now: number) => (at ? ageOf(at, now) : '')

// A span of seconds as 2h05m, 14m or 30s.
export const span = (secs: number) => {
  if (secs >= 3600) return `${Math.floor(secs / 3600)}h${String(Math.floor((secs % 3600) / 60)).padStart(2, '0')}m`
  if (secs >= 60) return `${Math.floor(secs / 60)}m`
  return `${Math.max(0, Math.round(secs))}s`
}

export const kilo = (n: number) => (n < 1000 ? String(n) : `${Math.round(n / 1000)}k`)

type Run = Pick<api.StepHead, 'id' | 'step' | 'round' | 'result' | 'ended' | 'tokens' | 'minutes'>

// A step's tip: its label, last round and result, and the tokens and minutes of the steps given.
export function statusLine(label: string, steps: Run[]) {
  const last = steps.at(-1)
  if (!last) return ''
  const tokens = steps.reduce((n, s) => n + (s.tokens ?? 0), 0)
  const minutes = steps.reduce((n, s) => n + (s.minutes ?? 0), 0)
  return [
    label,
    last.round > 1 && `round ${last.round}`,
    last.result || 'running',
    tokens > 0 && `${kilo(tokens)} tokens`,
    minutes > 0 && `${minutes} min`,
  ]
    .filter(Boolean)
    .join(' · ')
}

export type Totals = Pick<api.Stats, 'tokens' | 'minutes' | 'rounds' | 'asked' | 'wait' | 'asks' | 'experts'>

const waitOf = (s: Totals, now: number) =>
  s.wait + (s.asks ?? []).reduce((n, a) => n + (a.open ? Math.max(0, now - a.at) : 0), 0)

// The chip's own text: tokens and minutes; empty without either.
export function totalsBrief(s: Totals | undefined) {
  if (!s) return ''
  return [s.tokens > 0 && `${kilo(s.tokens)} tokens`, s.minutes > 0 && `${s.minutes} min`].filter(Boolean).join(' · ')
}

export type TotalsRow = { label: string; value: string; hint: string }

// The totals as labelled rows with a hint of what each counts; an open ask's wait runs up to now.
export function totalsRows(s: Totals | undefined, now: number): TotalsRow[] {
  if (!s) return []
  const rows: TotalsRow[] = []
  if (s.tokens > 0) {
    rows.push({ label: 'Tokens', value: kilo(s.tokens), hint: 'Input and output tokens of every session.' })
  }
  if (s.minutes > 0) {
    const hint = 'Minutes the sessions spent working, not waiting.'
    rows.push({ label: 'Active time', value: `${s.minutes} min`, hint })
  }
  if (s.rounds > 0) {
    rows.push({ label: 'Rounds', value: String(s.rounds), hint: 'Step runs: a retry or a review round counts again.' })
  }
  if (s.asked > 0)
    rows.push({
      label: 'Asks',
      value: `${s.asked} · waited ${span(waitOf(s, now))}`,
      hint: 'Questions put to you, and the time they waited for an answer.',
    })
  for (const [agent, u] of Object.entries(s.experts ?? {}))
    rows.push({ label: agent, value: String(u.steps), hint: `Calls to ${agent}, asked for a second opinion.` })
  return rows
}

export const hasCost = (s: Totals | undefined) => totalsRows(s, 0).length > 0

// The totals of a page head: cost, rounds, asks with their wait (an open ask up to now), expert calls.
export const totalsOf = (s: Totals | undefined, now: number) => {
  if (!s) return []
  const wait = waitOf(s, now)
  return [
    s.tokens > 0 && `${kilo(s.tokens)} tokens`,
    s.minutes > 0 && `${s.minutes} min`,
    s.rounds > 0 && `${s.rounds} rounds`,
    s.asked > 0 && `${s.asked} asks · waited ${span(wait)}`,
    ...Object.entries(s.experts ?? {}).map(([agent, u]) => `${u.steps} ${agent}`),
  ]
}

// A task's totals: its parts' stats plus the planner's conversations (steps are their count) and the task's own expert calls.
export function taskStats(
  parts: ItemView[],
  planner?: api.Usage,
  experts?: Record<string, api.Usage>,
): Totals | undefined {
  const out: Totals = {
    tokens: planner?.tokens ?? 0,
    minutes: planner?.minutes ?? 0,
    rounds: planner?.steps ?? 0,
    asked: 0,
    wait: 0,
    asks: [],
    experts: {},
  }
  for (const p of parts) {
    const s = p.stats
    if (!s) continue
    out.tokens += s.tokens
    out.minutes += s.minutes
    out.rounds += s.rounds
    out.asked += s.asked
    out.wait += s.wait
    out.asks?.push(...(s.asks ?? []))
    for (const [agent, u] of Object.entries(s.experts ?? {})) addUsage(out.experts, agent, u)
  }
  for (const [agent, u] of Object.entries(experts ?? {})) addUsage(out.experts, agent, u)
  const used =
    out.tokens > 0 || out.minutes > 0 || out.rounds > 0 || out.asked > 0 || Object.keys(out.experts).length > 0
  return used ? out : undefined
}

function addUsage(m: Record<string, api.Usage>, agent: string, u: api.Usage) {
  const cur = m[agent] ?? { steps: 0, tokens: 0, minutes: 0 }
  m[agent] = { steps: cur.steps + u.steps, tokens: cur.tokens + u.tokens, minutes: cur.minutes + u.minutes }
}

export const openAsk = (c: ItemView) => (c.asks ?? []).find(a => !a.answered)

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null
export const isGroom = (v: unknown): v is api.Groom => isObject(v) && 'cause' in v && 'fix' in v && 'done_when' in v
export const isResult = (v: unknown): v is api.Result => isObject(v) && 'lines' in v && Array.isArray(v.lines)

// How a done-when line is checked, as markdown; blank for a stored line that does not say.
function wayOf(line: api.DoneLine) {
  switch (line.by) {
    case ByTest:
      return `test \`${line.test}\``
    case ByCode:
      return 'code'
    case ByPage: {
      const address = (line.state ? `?state=${line.state}` : '') + line.route
      return [
        `page \`${address}\``,
        line.new && 'new view',
        line.layout,
        line.steps && `do: ${line.steps}`,
        line.see && `see: ${line.see}`,
      ]
        .filter(Boolean)
        .join('; ')
    }
  }
  return ''
}

// A done-when line as markdown with how it is checked; an old groom holds plain strings.
export function doneText(line: api.DoneLine | string) {
  if (typeof line === 'string') return line
  const way = wayOf(line)
  return way ? `${line.text} — ${way}` : line.text
}

// The groom as text; only a full record holds its doc.
function groomText(c: IssueFlow) {
  const g = c.docs?.groom
  if (!isGroom(g)) return undefined
  const fix = g.fix.map(f => `- \`${f.path}\`: ${f.change}`).join('\n')
  const done = g.done_when.map(d => `- ${doneText(d)}`).join('\n')
  return `**Cause** ${g.cause}\n\n**Fix**\n${fix}\n\n**Done when**\n${done}`
}

const resultText = (c: api.ItemSummary) => (c.result ? c.result.map(l => `- ${l}`).join('\n') : undefined)

export const stepHash = (stepId: number) => 'step-' + stepId

// What moves with an item's feed: a journal event, a call, a comment, an ask or a step can come without `updated` moving.
export const feedStamp = (c?: api.ItemSummary) =>
  [
    c?.updated,
    c?.state,
    c?.events?.at(-1)?.seq,
    c?.calls?.at(-1)?.seq,
    c?.comments?.length,
    c?.ask?.id,
    c?.trail?.length,
    c?.trail?.at(-1)?.ended,
  ].join(':')

// The blockers a review or design step kept.
export const blockersOf = (o: api.Output) => (o.findings ?? []).filter(f => f.severity === SeverityBlocker)

function stageOf(c: api.ItemSummary) {
  if (c.state === 'landed' || c.state === 'done') return 'land'
  if (c.preparing) return stepStage(c.preparing)
  if (c.next_step) return stepStage(c.next_step)
  if (c.move || c.landing) return 'land'
  const last = (c.trail ?? []).filter(s => s.attempt === c.attempt).at(-1)
  return last ? stepStage(last.step) : ''
}

// toIssueRow lays a tracker card out as the row the steward pages draw, keeping the card for what they add.
export function toIssueRow(c: IssueFlow, now = Math.floor(Date.now() / 1000)): IssueRow {
  const ask = c.ask
  const unanswered = (c.comments ?? []).some(
    m => m.author === 'user' && !(c.comments ?? []).some(r => r.reply_to === m.id),
  )
  return {
    id: c.id,
    category: c.category,
    text: [c.title, c.body].filter(Boolean).join('\n'),
    task: c.origin.startsWith('task:') ? c.origin.slice(5) : undefined,
    source: c.origin,
    age: rowAgeText(c.created, now),
    at: c.created,
    state: STATE[c.state],
    note: c.sha,
    closed: rowAgeText(c.closed, now),
    closed_at: c.closed || undefined,
    proposal: ask?.question,
    proposal_plain: ask?.question,
    groom: groomText(c),
    result: resultText(c),
    result_plain: resultText(c)?.replaceAll('- ', ''),
    changed_note: c.changed_note,
    awaits_build: c.awaits_build,
    size: c.size,
    merged_into: c.merged_into,
    stage: stageOf(c),
    move: moveOf(!!ask, unanswered),
    images: (c.artifacts ?? []).filter(a => a.kind === 'shot').length,
    flow: c,
    ask,
  }
}

// A row's comments count, the filed row included; a card without its count still has the filing.
export const commentCount = (r: IssueRow) => r.flow?.banter ?? 1

// The steps a Retry names, as each kind's route allows.
export const RETRY_STEPS = {
  issue: ['triage', 'groom', 'plan', 'mockup', 'code', 'checks', 'review', 'design'],
  part: ['plan', 'code', 'checks', 'review', 'test', 'make', 'draft', 'ship', 'ci', 'team-review', 'merged', 'rollout'],
  review: ['review', 'refute', 'post'],
} as const

// The step a Retry reruns: the newest step of a working item with no step running, when it failed, stopped, got lost, ended blocked or asked.
export function retryStep(
  i: { trail?: Run[]; steps?: Run[]; state?: string },
  allowed: readonly string[],
): string | undefined {
  const steps = i.trail ?? i.steps ?? []
  if (i.state !== StateWorking || steps.some(s => !s.ended)) return undefined
  const last = steps.reduce<Run | undefined>((a, s) => (a && a.id > s.id ? a : s), undefined)
  if (!last || !allowed.includes(last.step)) return undefined
  return ['failed', 'stopped', 'lost', 'blocked', 'question'].includes(last.result ?? '') ? last.step : undefined
}

// The newest done draft that wrote MR texts; its description may be blank.
export function mrTextsDraft<T extends Pick<api.Step, 'step' | 'result' | 'output'>>(steps: T[]): T | undefined {
  return steps.findLast(
    s => s.step === 'draft' && s.result === 'done' && !!(s.output.subject?.trim() || s.output.description?.trim()),
  )
}

const ANSWER_CONFIRMS = new Map([
  ['part drop', 'Drop the part?'],
  ['part land', 'Ship with the blockers?'],
  ['issue drop', 'Close the issue?'],
])

// What leaves patrol and takes a second press where a key can press it, by the key the answer sends.
const DESK_CONFIRMS = new Map([
  ['issue land Land', 'Land it on main?'],
  ['issue land Land and reload', 'Land it on main and reload patrol?'],
  ['issue approve Accept', 'Accept the pull request?'],
  ['issue close Close as wontfix', 'Close it as wontfix?'],
])

// What a desk sends now: the option's `key`; of a review also the comments to post, its MR's ref and its open blockers.
type DeskAnswer = { key: string; n?: number; mr?: string; blockers?: number }

function reviewConfirm(action: string | undefined, { n, mr = 'the MR', blockers = 0 }: DeskAnswer) {
  switch (action) {
    case 'post':
      return `Post ${n === undefined ? 'the findings' : plural(n, 'comment')} to ${mr}?`
    case 'approve':
      return blockers > 0 ? `Approve ${mr} with ${plural(blockers, 'blocker')} open?` : `Approve ${mr}?`
    case 'need-work':
      return `Request changes on ${mr}?`
    case 'retry':
      return `Run Post again? It posts the comments to ${mr}.`
  }
  return undefined
}

// The second-press text of an ask's option; a review's Done is `drop` too and takes one press. `desk` adds the
// options that ask for it on a desk alone.
export function answerConfirm(kind: string | undefined, action: string | undefined, desk?: DeskAnswer) {
  const always = ANSWER_CONFIRMS.get(`${kind} ${action}`)
  if (always || !desk) return always
  if (kind === 'review') return reviewConfirm(action, desk)
  if (kind === 'issue' && action === 'accept') return 'Skip to Land?'
  return DESK_CONFIRMS.get(`${kind} ${action} ${desk.key}`)
}

// A step action of a leader's item: a page command with an optional comment of the user; `required` makes the comment mandatory.
export type StepAct = {
  cmd:
    `${keyof typeof RESET_STEP}-${'stop' | 'retry' | 'skip' | 'reset'}` | 'issue-close' | 'review-take' | 'part-threads'
  args: { id: number; step?: string }
  label: string
  required?: boolean
  confirm?: string
  tone?: Tone
  safe?: boolean
}

// The planning step a Reset returns each kind to.
const RESET_STEP = { issue: 'groom', part: 'plan', review: 'review' } as const

export const actKey = (a: StepAct) => a.cmd + ' ' + JSON.stringify(a.args)

// The act's args with the user's comment: a Skip's or Close's text, else its note; a blank comment adds nothing.
export function withNote(act: StepAct, note: string) {
  const text = note.trim()
  if (!text) return act.args
  const field = act.cmd.endsWith('-skip') || act.cmd === 'issue-close' ? 'text' : 'note'
  return { ...act.args, [field]: text }
}

type ActOptions = {
  stop?: boolean
  retry?: string
  retryConfirm?: string
  retryRequired?: boolean
  skip?: string
  reset?: boolean
}

const words = (step: string) => step.replaceAll('-', ' ')

// The Stop, Retry, Skip and Reset of an item of kind, each only when its option is given; a review has no Skip.
export function stepActs(
  kind: keyof typeof RESET_STEP,
  id: number,
  { stop, retry, retryConfirm, retryRequired, skip, reset }: ActOptions,
): StepAct[] {
  const acts: StepAct[] = []
  if (stop) acts.push({ cmd: `${kind}-stop`, args: { id }, label: 'Stop' })
  if (retry)
    acts.push({
      cmd: `${kind}-retry`,
      args: { id, step: retry },
      label: `Retry ${words(retry)}`,
      confirm: retryConfirm,
      ...(retryConfirm && { safe: true }),
      ...(retryRequired && { required: true }),
    })
  if (skip && kind !== 'review')
    acts.push({ cmd: `${kind}-skip`, args: { id, step: skip }, label: `Skip ${words(skip)}`, required: true })
  if (reset) acts.push({ cmd: `${kind}-reset`, args: { id }, label: `Reset to ${RESET_STEP[kind]}` })
  return acts
}

// Whose move it is: an open ask is the user's, an unanswered user comment the steward's.
function moveOf(asks: boolean, unanswered: boolean): IssueRow['move'] {
  if (asks) return 'user'
  return unanswered ? 'steward' : undefined
}
