import clsx from 'clsx'
import { CheckCheck, GitBranchPlus, Plus, TriangleAlert } from 'lucide-react'
import { motion } from 'motion/react'
import { type ReactNode, useState } from 'react'

import {
  agentKind,
  agentName,
  agentTip,
  AskLines,
  ChatLaunch,
  Crew,
  Critter,
  critterStage,
  headIcon,
  headPressed,
  inWork,
  issueOf,
  Lanes,
  LeaderHero,
  rowsOf,
  leaderName,
  leaderOf,
  listTip,
  memberOf,
  modelLine,
  openSession,
  ownerOrder,
  roleByCritter,
  roleInfo,
  roleName,
  sessionPage,
  shellTip,
  stageNow,
  stages,
  stagesOfAll,
  stateTone,
  stepOf,
  stepRole,
  stepStage,
  STEWARD,
  STEWARD_LANES_MAX as LANES_MAX,
  stewardAsked,
  stuckOf,
  tipOf,
  useBoardKey,
  usePanel,
  featureOff,
  useQueue,
  useSteward,
  useWidth,
  youIssues,
  plural,
  type Placed,
  type Pose,
} from '../../sdk'
import { useStewardGroups } from './board'
import { deputySpot, DeputyTile, useDeputyStandIn } from './deputy'
import { ON_BREAK, StewardStage, type Say } from './stage'

import type { AgentRow, Board, Face, IssueRow, SceneAct, SessionRow, SlotItem, StewardView, Tone } from '../../sdk'

type Form = 'issue'

const isGroom = (a: AgentRow) => a.type === 'lead'

// The stage a doer works at; the rest follow the issue.
function stageOf(kind: string, at: string) {
  const st = critterStage(kind, at)
  return stages().includes(st) ? st : (stages()[0] ?? '')
}

// The stage of the task's running step with this role, '' when none runs.
function runningStage(g: IssueRow | undefined, role: string) {
  const running = g?.flow?.trail
    ?.filter(st => st.attempt === g.flow?.attempt && !st.ended && stepRole(st.step) === role)
    .at(-1)
  return running ? stepStage(running.step) : ''
}

// Where each agent, shell and flow step stands: its issue row, else the state word.
export function placeCrew(s: SessionRow | undefined, working: IssueRow[], sessions: SessionRow[]) {
  const stages = new Map(working.map(g => [String(g.id), g.stage ?? '']))
  const steps = sessions.flatMap(st => {
    const m = st.state === 'running' ? stepOf(st) : undefined
    return m && stages.has(m.item) ? [{ st, id: m.item, role: m.role }] : []
  })
  const designing = new Set(steps.filter(x => x.role === 'designer').map(x => x.id))
  const agents = s?.agents ?? []
  const byId = new Map(agents.map(a => [a.id, a]))
  const designTip = new Map<string, string>()
  const agentPlace = (a: AgentRow) => {
    const id = issueOf(a, byId)
    return stages.has(id) ? id : STEWARD
  }
  const at = new Map<string, Placed[]>()
  const put = (place: string, p: Placed) => at.set(place, [...(at.get(place) ?? []), p])
  const order = ownerOrder(s)
  for (const { a } of order)
    if (a && !isGroom(a)) {
      const place = agentPlace(a)
      const kind = agentKind(a)
      const tip = agentTip(a, issueOf(a, byId))
      if (kind === 'designer' && designing.has(place)) {
        designTip.set(place, tip)
        continue
      }
      put(place, {
        key: a.id,
        tip,
        label: tip,
        kind,
        name: a.model,
        expert: !!roleByCritter(kind)?.expert || a.type === 'sage',
        stage: stageOf(kind, stages.get(place) ?? ''),
        s,
      })
    }
  for (const { sh } of order)
    if (sh) {
      const owner = sh.agent ? byId.get(sh.agent) : undefined
      const place = owner ? agentPlace(owner) : STEWARD
      put(place, {
        key: sh.id,
        tip: shellTip(sh, owner ? issueOf(owner, byId) : ''),
        label: shellTip(sh, owner ? issueOf(owner, byId) : ''),
        kind: 'robot',
        name: sh.id,
        stage: stageOf('robot', stages.get(place) ?? ''),
        s,
      })
    }
  for (const { st, id, role } of steps) {
    const kind = roleInfo(role)?.critter ?? 'kitten'
    const at = runningStage(
      working.find(g => String(g.id) === id),
      role,
    )
    const tip =
      (role === 'designer' && designTip.get(id)) || tipOf('#' + id, roleName(role), modelLine(st.model, st.effort))
    put(id, {
      key: st.name,
      tip,
      label: tip,
      kind,
      name: st.model ?? '',
      expert: kind === 'sage',
      stage: at || stageOf(kind, stages.get(id) ?? ''),
      step: true,
      s: st,
    })
  }
  const stepping = new Set(steps.map(x => x.id))
  for (const g of working) {
    const id = String(g.id)
    if (stepping.has(id)) continue
    const own = g.flow?.trail?.filter(st => st.attempt === g.flow?.attempt && !st.ended).at(-1)
    if (own?.role === 'patrol') {
      const tip = tipOf('#' + id, 'patrol', own.step)
      const stage = stepStage(own.step) || stageOf('patrol', g.stage ?? '')
      put(id, { key: 'patrol-' + id, tip, label: tip, kind: 'patrol', name: 'patrol', stage })
    } else if (g.stage === 'land' && g.state !== 'asking' && g.state !== 'landed') {
      const tip = tipOf('#' + id, 'patrol', g.flow?.move || 'landing')
      put(id, { key: 'land-' + id, tip, label: tip, kind: 'patrol', name: 'patrol', stage: 'land' })
    }
  }
  return at
}

export function CrewRun({ list, className }: { list: Placed[]; className?: string }) {
  const cap = useWidth() < 480 ? 2 : 3
  return (
    <span className={clsx('flex items-center gap-0.5', className)}>
      {list.slice(0, cap).map(p => (
        <motion.button
          key={p.key}
          layout="position"
          layoutId={'crew-' + p.key}
          transition={{ duration: 0.5, ease: 'easeInOut' }}
          type="button"
          aria-disabled={!p.s || (p.s.call && !sessionPage(p.s)) || undefined}
          onClick={() => {
            if (p.s) openSession(p.s)
          }}
          title={p.tip}
          aria-label={p.tip}
          className="relative flex cursor-pointer items-center rounded-md focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none aria-disabled:cursor-default"
        >
          <Critter kind={p.kind} name={p.name} mood="busy" size={18} />
          {p.expert && <span aria-hidden className="absolute -top-px -right-px size-1.5 rounded-full bg-mute" />}
        </motion.button>
      ))}
      {list.length > cap && (
        <span className="pl-1 text-meta font-normal text-mute" title={listTip(list.slice(cap).map(p => p.label))}>
          +{list.length - cap}
        </span>
      )}
    </span>
  )
}

// The issues where something runs: an unended step of their attempt, or a landing.
export const runningOf = (list: IssueRow[]): IssueRow[] =>
  list.filter(
    i =>
      i.flow?.trail?.some(st => st.attempt === i.flow?.attempt && !st.ended) ||
      (i.state === 'working' && i.stage === 'land' && i.move !== 'user'),
  )

// What a working issue is doing: its running step's verb, else its stage; with nothing running, its wait.
function doingVerb(g: IssueRow) {
  if (!runningOf([g]).length) return g.flow?.slot_wait ? 'waits for a slot' : 'waits'
  const running = g.flow?.trail?.findLast(st => !st.ended)
  return (
    (running && roleInfo(running.role)?.verb) ||
    g.flow?.move ||
    (g.stage === 'land' ? 'landing' : g.stage) ||
    (g.grooming ? 'grooming' : 'busy')
  )
}

// With the intake off, whether the issue moves on without Start.
export function goesOn(i: IssueRow): boolean {
  const running = i.flow?.trail?.some(st => st.attempt === i.flow?.attempt && !st.ended)
  return !!running || (inWork(i) && !i.flow?.frozen && !i.flow?.held)
}

type Doing = { text: string; line: string; tone?: SceneAct['tone'] }

function restLine(c: StewardView, inbox: IssueRow[]) {
  if (c.held) return 'intake paused · nothing in hand'
  return inbox.length ? 'new issues to groom' : 'nothing in hand'
}

// What the status line says: what runs now with its #IDs, and what waits for the user.
export function doingOf(
  working: IssueRow[],
  waiting: IssueRow[],
  inbox: IssueRow[],
  c: StewardView,
  stuck: IssueRow[],
  name: string,
): Doing {
  const doing: string[] = []
  const moving = working.filter(g => !g.flow?.held)
  if (moving.length) {
    const verbs = [...new Set(moving.map(doingVerb))]
    doing.push(
      verbs
        .map(
          v =>
            v +
            ' ' +
            moving
              .filter(g => doingVerb(g) === v)
              .map(g => '#' + g.id)
              .join(', '),
        )
        .join(' · '),
    )
  }
  const ids = (list: IssueRow[]) => list.map(i => '#' + i.id).join(', ')
  const asked = stuck.filter(stewardAsked)
  const asks = [...waiting.filter(i => i.state === 'asking' && !i.flow?.held), ...asked]
  const applies = waiting.filter(i => i.state !== 'asking' && !i.flow?.held)
  const decides = stuck.filter(i => !stewardAsked(i))
  const waits = [asks.length && `answer ${ids(asks)}`, applies.length && `apply ${ids(applies)}`].filter(Boolean)
  const parts = [
    ...doing,
    ...(decides.length ? [`${name} decides ${ids(decides)}`] : []),
    ...(waits.length ? ['waits for you', ...waits] : []),
  ]
  const line = parts.join(' · ') || restLine(c, inbox)
  return { text: line, line, tone: waits.length ? 'you' : undefined }
}

// The slots and issues in work, the issues whose next step waits for a slot and those that wait for the user.
export function slotsOf(c: StewardView, waiting: IssueRow[] = [], youToo = true) {
  const queued = c.issues.filter(i => i.flow?.slot_wait).length
  return [
    c.slots > 0 && `${c.busy}/${c.slots} slots`,
    `${c.in_work ?? 0} in work`,
    queued && `${queued} waiting for one`,
    youToo && waiting.length && `${waiting.length} wait for you`,
  ]
    .filter(Boolean)
    .join(' · ')
}

// The page's tone of each issue by ref, with the step its slot runs; the leader's holders pick which draw a socket.
const slotItems = (issues: IssueRow[]): SlotItem[] =>
  issues.map(i => ({
    id: String(i.id),
    tone: stateTone(i),
    items: [i.id],
    note: i.flow?.trail?.findLast(st => st.attempt === i.flow?.attempt && !st.ended)?.step,
  }))

// The issues with no holder and work outside the slots (triage, groom, land): an unended step of their attempt,
// landing, or new in a running triage batch.
export function outsideOf(issues: IssueRow[], holders: string[], triaging: number[] = []): SlotItem[] {
  const running = (i: IssueRow) => i.flow?.trail?.find(st => st.attempt === i.flow?.attempt && !st.ended)
  const batched = (i: IssueRow) => i.state === 'new' && triaging.includes(i.id) && !running(i)
  const note = (i: IssueRow) => {
    if (i.stage === 'land') return 'land'
    const step = running(i)?.step
    if (step === 'triage' || batched(i)) return 'triage'
    return i.grooming ? 'groom' : (step ?? '')
  }
  const outside = (i: IssueRow) => running(i) || batched(i) || (i.state === 'working' && i.stage === 'land')
  return issues
    .filter(i => !holders.includes(String(i.id)) && outside(i))
    .map(i => ({ id: '#' + i.id, tone: batched(i) ? 'work' : stateTone(i), items: [i.id], note: note(i) }))
}

// What the steward says while its scene shows nothing it does itself.
function sayOf(running: boolean, c: StewardView, waiting: IssueRow[], lanes: number, stuck: IssueRow[]): Say {
  if (c.held) return ON_BREAK
  if (lanes) return { text: 'On it', sub: slotsOf(c, waiting), tone: 'work' }
  if (stuck.length)
    return {
      text: 'Stuck',
      sub: stuck.map(i => '#' + i.id).join(', '),
      tone: 'fail',
      icon: TriangleAlert,
    }
  if (waiting.length)
    return {
      text: 'Waits only for you',
      sub: slotsOf(c, [], false) + ' · ' + plural(waiting.length, 'question'),
      tone: 'you',
    }
  if (running) return { text: 'Looking around', sub: 'reading what patrol sent', tone: 'work' }
  return { text: 'All clear', sub: c.last || 'nothing in hand, no new issues', tone: 'done', icon: CheckCheck }
}

export function moodOf(running: boolean, c: StewardView, waiting: IssueRow[], busy: boolean, asked: boolean): Pose {
  if (c.held && !busy) return 'idle'
  if (busy || running) return 'busy'
  if (asked || waiting.length) return asked || waiting.some(i => i.state === 'asking') ? 'asks' : 'waits'
  return 'idle'
}

type Word = { state: string; tone: Tone }

// A state word, never a verb. `working` holds the issues where something runs.
export function stateOf(
  b: Pick<Board, 'state'>,
  asking: IssueRow[],
  working: IssueRow[],
  c: StewardView,
  asked: boolean,
): Word {
  const running = !!c.running
  if (b.state === 'stopping') return { state: 'stopping', tone: 'work' }
  if (c.held && (running || working.length)) return { state: 'finishing', tone: 'work' }
  if (running || working.length) return { state: 'working', tone: 'work' }
  if (asked || asking.length)
    return { state: asked || asking.some(i => i.state === 'asking') ? 'asks you' : 'apply', tone: 'you' }
  return { state: c.held ? 'resting' : 'idle', tone: 'idle' }
}

// The issue page's lane: the Board's, without its id and title line; none for a closed issue.
export function useIssueCrew() {
  const issues = useBoardKey(b => b.steward.issues)
  const sessions = useBoardKey(b => b.sessions)
  const working = issues.filter(i => inWork(i) || (i.state === 'asking' && i.stage))
  const at = placeCrew(undefined, working, sessions)
  return {
    lane: (i: IssueRow) =>
      stageNow(i, at.get(String(i.id)) ?? []) ? (
        <Lanes issues={[i]} list={stagesOfAll([i])} at={at} full bare />
      ) : undefined,
  }
}

const CODER = 'coder'
const BRANCH = { label: 'Branch', placeholder: 'generated' }
const TREE_TITLE = 'Write code with the coder on a new worktree at HEAD; its /chat-done result files an issue'

// Why the worktree chat cannot open: the coder's chat is open.
export function worktreeChatBlock(b: Pick<Board, 'sessions'>): string | undefined {
  return b.sessions.some(s => s.name === 'chat-agent-' + CODER)
    ? `The chat with ${agentName(CODER)} is open · close it first`
    : undefined
}

function WorktreeChat({
  b,
  open,
  onOpenChange,
}: {
  b: Pick<Board, 'sessions'>
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const block = worktreeChatBlock(b)
  return (
    <ChatLaunch
      open={open}
      onOpenChange={onOpenChange}
      cmd="worktree-chat"
      icon={<GitBranchPlus className="size-3.5" />}
      label="Worktree chat"
      iconOnly
      anchor
      launch={memberOf(CODER)?.chat}
      browser="none"
      browsers={['none', 'cmux']}
      name={BRANCH}
      title={block ?? TREE_TITLE}
      inert={!!block}
    />
  )
}

export function StewardHero({ act }: { act?: SceneAct } = {}) {
  const { working, asking, applying } = useQueue()
  const [w, a, p] = act ? [[], [], []] : [working, asking, applying]
  return <Hero working={w} asking={a} applying={p} form={null} onForm={() => {}} demo={act} />
}

export function Hero({
  working,
  asking,
  applying,
  form,
  onForm,
  formNode,
  demo,
}: {
  working: IssueRow[]
  asking: IssueRow[]
  applying: IssueRow[]
  form: Form | null
  onForm: (f: Form) => void
  formNode?: ReactNode
  demo?: SceneAct
}) {
  const boardState = useBoardKey(x => x.state)
  const sessions = useBoardKey(x => x.sessions)
  const lead = useBoardKey(x => leaderOf(x, STEWARD))
  const name = useBoardKey(x => leaderName(x, STEWARD))
  const deputy = useBoardKey(x => x.deputy)
  const off = useBoardKey(x => featureOff(x, STEWARD))
  const panel = usePanel()
  const b = { state: boardState, sessions }
  const groups = useStewardGroups()
  const [treeOpen, setTreeOpen] = useState(false)
  const c = useSteward()
  const running = !!c.running
  const waiting = youIssues([...asking, ...applying])
  const stuck = stuckOf(c.issues)
  const asked = stuck.some(stewardAsked)
  const kept = (list: IssueRow[]) => (c.held ? list.filter(goesOn) : list)
  const active = kept(working)
  const live = runningOf(c.issues)
  let { state, tone } = stateOf(b, waiting, live, c, asked)
  const lanes = kept([...working, ...asking.filter(i => i.stage && !inWork(i))])
  const inLane = new Set(lanes.map(g => g.id))
  const laned = new Set(lanes.slice(0, LANES_MAX).map(g => g.id))
  const stopping = b.state === 'stopping'
  const inbox = c.held || stopping ? [] : c.issues.filter(i => i.state === 'new' && !inLane.has(i.id) && !i.flow?.held)
  const out = c.held ? c.issues.filter(i => goesOn(i) || lead?.triaging?.includes(i.id)) : c.issues
  const outside = demo ? [] : outsideOf(out, lead?.holders ?? [], lead?.triaging)
  const fresh = inbox.filter(i => !outside.some(o => o.items.includes(i.id)))
  const rows = [...stuck.filter(stewardAsked), ...waiting.filter(i => !i.flow?.held)]
  const idle = doingOf(active, waiting, inbox, c, c.held ? stuck.filter(stewardAsked) : stuck, name)
  const talk = c.talk
  const at = placeCrew(undefined, lanes, sessions)
  const desk = at.get(STEWARD) ?? []
  const faces = desk.map((p): Face => ({ key: p.key, kind: p.kind, name: p.name, tip: p.tip, s: p.s }))
  const expert = faces.find((_, n) => desk[n].expert)
  const guests = faces.filter(f => f !== expert)
  const mood = moodOf(running, c, waiting, live.length + inbox.length + desk.length > 0 || !!talk?.length, asked)
  if (demo) [tone, state] = demo.kind === 'idle' ? ['idle', 'idle'] : ['work', 'working']
  const swaps = demo ? undefined : deputy
  const standIn = useDeputyStandIn(off ? undefined : swaps)
  const spot = swaps && !off ? deputySpot(swaps) : undefined
  const act: SceneAct = demo ?? {
    kind: 'node',
    id: 'stage',
    node: (
      <StewardStage
        fresh={fresh}
        outside={outside}
        talk={talk}
        stopping={stopping}
        say={sayOf(running, c, waiting, active.length, stuck)}
        deputy={spot}
      />
    ),
    line: idle.line,
    tone: idle.tone,
    title: idle.text,
  }
  return (
    <LeaderHero
      role={STEWARD}
      act={act}
      word={{ state, tone }}
      mood={mood}
      demo={!!demo}
      slots={slotItems(c.issues)}
      lanes={lanes.length > 0 && <Lanes issues={lanes} list={stagesOfAll(lanes)} at={at} />}
      board={rowsOf(groups)}
      guests={demo ? undefined : guests}
      expert={demo ? undefined : expert}
      actions={[
        {
          label: 'New issue',
          icon: <Plus className="size-3.5" />,
          onSelect: () => onForm('issue'),
          opens: !panel,
          button: panel ? (
            <button
              type="button"
              onClick={() => onForm('issue')}
              aria-pressed={form === 'issue'}
              aria-label="New issue"
              title="New issue"
              className={clsx(headIcon, headPressed)}
            >
              <Plus className="size-3.5" />
            </button>
          ) : undefined,
        },
        {
          label: 'Worktree chat',
          icon: <GitBranchPlus className="size-3.5" />,
          onSelect: () => setTreeOpen(true),
          disabled: worktreeChatBlock(b),
          opens: true,
          anchor: <WorktreeChat b={b} open={treeOpen} onOpenChange={setTreeOpen} />,
        },
      ]}
      form={!demo && formNode}
      asks={!demo && rows.length > 0 && <AskLines rows={rows} laned={laned} />}
      crew={!demo && <Crew scope={{ kind: 'steward' }} />}
      standIn={swaps && (standIn ?? null)}
      deputy={swaps && <DeputyTile d={swaps} />}
      kept={spot}
    />
  )
}
