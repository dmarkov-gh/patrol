import { ExternalLink, GitMerge, RefreshCw, RotateCcw, SkipForward, Square, X } from 'lucide-react'
import { useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'

import {
  actKey,
  Age,
  Cmd,
  Crew,
  currentStep,
  DecidedLine,
  decidedWait,
  DiffView,
  doersOf,
  Empty,
  errorText,
  FlatBlocks,
  flashTo,
  Fold,
  FOREMAN,
  fullPhone,
  getDiff,
  GroomChangeList,
  intakeOn,
  ItemHead,
  ItemHero,
  ItemTalk,
  Md,
  MrBadge,
  mrTextsDraft,
  OpenBtn,
  openWideAt,
  PageHead,
  deferred,
  deferredSay,
  PartAskBlock,
  partLabel,
  partOpen,
  partTone,
  PlanBody,
  repoName,
  RouteStepper,
  runningStep,
  Section,
  SpecBody,
  stateLabel,
  stepLabel,
  StepNote,
  TaskChains,
  TaskFixture,
  textAnchor,
  TextBlock,
  TextLinks,
  toIssueRow,
  ToneText,
  useAnchorFlash,
  useItemBanter,
  useItemDocs,
  useLoadedBoard,
  useNow,
  useOpensWide,
  usePanel,
  PageTop,
  waitSay,
  waitsFor,
  waitsForYou,
  Who,
  type ItemView,
  type Step,
  type StepAct,
  type TextRow,
} from '../../sdk'
import { partActs } from './foreman'
import { ICON_ONLY } from './task-hero'
import { everyTask } from './tasks'

import type { Diff, DocVersion, MenuItem, PartSpec, Plan, ReadWindow, TaskDetail, Tone } from '../../sdk'

const SETTLED = ['done', 'wontfix', 'merged']

const isPlan = (v: unknown): v is Plan => typeof v === 'object' && v !== null && 'cause' in v && 'files' in v

const isSpec = (v: unknown): v is PartSpec =>
  typeof v === 'object' && v !== null && 'items' in v && Array.isArray(v.items) && v.items.length > 0

function verdictTone(verdict: string): Tone {
  if (/^pass/i.test(verdict)) return 'done'
  return /^fail/i.test(verdict) ? 'fail' : 'idle'
}

// What the newest test step sent and got per check, and the files it edited that patrol put back.
function TestBox({ step }: { step: Step }) {
  const checks = step.output.checks ?? []
  const reverted = step.output.reverted ?? []
  if (!checks.length && !reverted.length) return null
  return (
    <Section id="part-dev-env" title="Test" count={checks.length}>
      <ul className="flex flex-col gap-2 px-3 py-2.5">
        {checks.map((c, n) => (
          <li key={n} className="flex min-w-0 flex-col gap-0.5 text-12h">
            <div className="flex min-w-0 flex-wrap items-baseline gap-x-2">
              <ToneText tone={verdictTone(c.verdict)}>{c.verdict || 'unjudged'}</ToneText>
              <span className="min-w-0 break-words">{c.check}</span>
            </div>
            <Fold>
              <Md className="max-w-[60rem] break-words">{`**Sent** ${c.sent}\n\n**Got** ${c.got}`}</Md>
            </Fold>
          </li>
        ))}
        {reverted.length > 0 && (
          <li className="text-12 text-mute">
            Edited for the run and put back: <span className="font-mono">{reverted.join(', ')}</span>
          </li>
        )}
      </ul>
    </Section>
  )
}

// The steps an MR or rollout event ends.
const EVENT_STEPS = ['ci', 'team-review', 'merged', 'rollout']

// Seconds after a post when the MR row may still count the threads the post answered.
const POST_LAG = 300

// Why nobody sorts the part's threads and whether the user may start it; undefined while a round of them is in progress.
function threadsWait(part: ItemView, run: string | undefined, intake: boolean, now: number) {
  const steps = part.steps ?? []
  const working = part.state === 'working'
  const round = steps.findLast(s => s.step === 'team-review' && s.result !== 'stopped')
  const posted = steps.findLast(s => s.step === 'post' && s.result === 'posted')
  let held = ''
  if (part.frozen && run === 'stop') held = 'You stopped the task.'
  else if (part.frozen && run !== 'start' && !intake) held = 'The foreman’s intake is off.'
  if (round?.result === 'threads' && !(posted && posted.id > round.id))
    return held && working ? { why: held, start: true } : undefined
  if (part.state === 'asking') return { why: 'Answer the open question first.' }
  if (!working) return { why: 'They go to the foreman once the part goes on.' }
  const open = runningStep(part)?.step
  if (open && !EVENT_STEPS.includes(open)) return { why: `They go to the foreman after the ${stepLabel(open)} step.` }
  if (held) return { why: held, start: true }
  if (!part.shape?.team_review) return { why: 'The team review is off for this part.', start: true }
  if (open === 'ci') return { why: 'Sorting starts once CI passes.', start: true }
  if (posted?.ended && now - posted.ended < POST_LAG) return undefined
  return { why: 'patrol has not picked them up yet.', start: true }
}

// The threads of the part's open MR that nobody sorts, why, and the user's own start with an optional comment.
function PartThreads({ part, now }: { part: ItemView; now: number }) {
  const b = useLoadedBoard()
  const [noting, setNoting] = useState(false)
  const count = part.mr ? (b.mrs.find(m => m.url === part.mr)?.threads ?? 0) : 0
  if (!count || !partOpen(part)) return null
  const run = everyTask(b).find(t => t.key === part.task)?.run
  const wait = threadsWait(part, run, intakeOn(b, FOREMAN), now)
  if (!wait) return null
  return (
    <Section id="part-threads" title="Unanswered threads" count={count} fixed flush>
      <div className="flex min-w-0 flex-col gap-2 px-3 py-2.5">
        <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
          <span className="min-w-0 text-12h text-mute">{wait.why}</span>
          {wait.start && !noting && (
            <Cmd cmd="" label="Handle threads" size="sm" local onPress={() => setNoting(true)} />
          )}
        </div>
        {wait.start && noting && (
          <StepNote
            act={{ cmd: 'part-threads', args: { id: part.id }, label: 'Handle threads' }}
            onClose={() => setNoting(false)}
          />
        )}
      </div>
    </Section>
  )
}

const BEFORE_CODE = ['plan', 'groom']

// Why the part shows no diff: no code yet, settled, or its worktree not on disk.
export function noTree(c: ItemView) {
  if (SETTLED.includes(c.state)) return 'The part is settled; its worktree is gone.'
  const step = currentStep(c)
  if (!c.branch || BEFORE_CODE.includes(step)) return 'No changes yet: code comes after the plan.'
  return `No worktree on disk for ${c.branch}.`
}

const DIFF = 'part-diff'

const openDiff = (taskKey: string, part: ItemView) => openWideAt(['task', taskKey, 'part', String(part.id)], DIFF)

// The part's branch against its base, from its worktree.
function PartDiff({ taskKey, part, detail }: { taskKey: string; part: ItemView; detail: TaskDetail | null }) {
  const tree = detail?.trees.find(t => t.branch === part.branch)
  const [got, setGot] = useState<{ k: string; diff?: Diff; err?: string } | null>(null)
  const [n, setN] = useState(0)
  const k = [tree?.dir, tree?.branch, n].join('\0')
  useEffect(() => {
    if (!tree) return
    let live = true
    getDiff(taskKey, tree.dir, tree.branch)
      .then(diff => live && setGot({ k, diff }))
      .catch((e: unknown) => live && setGot({ k, err: errorText(e) }))
    return () => {
      live = false
    }
  }, [taskKey, tree, k])
  const fixed = useContext(TaskFixture)?.diff
  const loaded = got?.k === k ? got : null
  const cur = fixed ? { k, diff: fixed, err: undefined } : loaded
  return (
    <Section
      id="part-diff"
      title="Changes"
      right={
        tree && (
          <button
            type="button"
            onClick={() => setN(n + 1)}
            title="Reload"
            aria-label="Reload the diff"
            className="flex size-7 cursor-pointer items-center justify-center rounded-lg text-mute hover:bg-hover"
          >
            <RefreshCw className="size-3.5" />
          </button>
        )
      }
    >
      {tree ? (
        <div className="px-3 py-2.5">
          {cur?.err && <div className="text-body text-fail">{cur.err}</div>}
          {cur?.diff && <DiffView diff={cur.diff} onFile={fullPhone() ? undefined : () => openDiff(taskKey, part)} />}
          {!cur && <div className="shimmer h-4 w-2/3 rounded" />}
        </div>
      ) : (
        <Empty>{noTree(part)}</Empty>
      )}
    </Section>
  )
}

type OnAct = (act: StepAct) => void

const MENU_ICON: Record<string, ReactNode> = {
  'part-skip': <SkipForward className="size-3.5" />,
  'part-reset': <RotateCcw className="size-3.5" />,
}

// The Skip and Reset rows and Close of a part's `⋯` menu; `onClose` keeps focus off the trigger after a picked row, for StepNote.
function usePartMenu(part: ItemView, acts: StepAct[], onAct: OnAct) {
  const picked = useRef(false)
  const pick = (a: StepAct) => {
    picked.current = true
    onAct(a)
  }
  const rows: MenuItem[] = acts
    .filter(a => a.cmd in MENU_ICON)
    .map(a => ({ label: a.label, icon: MENU_ICON[a.cmd], onSelect: () => pick(a), sends: true }))
  if (partOpen(part) && !part.mr)
    rows.push({
      label: 'Close',
      icon: <X className="size-3.5" />,
      cmd: 'part-close',
      args: { id: part.id },
      tone: 'fail',
      confirm: 'Close the part? Its worktree goes with uncommitted edits; the branch stays.',
    })
  const onClose = (e: Event) => {
    if (picked.current) e.preventDefault()
    picked.current = false
  }
  return { rows, onClose, pick }
}

const mrNumber = (url: string) => /\/merge_requests\/(\d+)/.exec(url)?.[1]

const partState = (part: ItemView, parts: ItemView[]) => {
  if (deferred(part)) return deferredSay(part)
  return part.state === 'waiting' && part.waiting.reason === 'dep' && !part.held
    ? waitsFor(part, parts)
    : stateLabel(toIssueRow(part))
}

// The part page's head: Retry, Stop and Open MR beside `⋯` (Skip, Reset, Close), the chips, the route and the links.
function PartHead({
  part,
  parts,
  acts,
  onAct,
  now,
  links,
}: {
  part: ItemView
  parts: ItemView[]
  acts: StepAct[]
  onAct: OnAct
  now: number
  links: { label: string; anchor: string }[]
}) {
  const retry = acts.find(a => a.cmd === 'part-retry')
  const stop = acts.find(a => a.cmd === 'part-stop')
  const { rows, onClose, pick } = usePartMenu(part, acts, onAct)
  const repo = repoName(part)
  return (
    <ItemHead
      lead={<span className="font-mono text-body text-accent">{partLabel(part)}</span>}
      title={part.title}
      actions={[
        retry && {
          label: retry.label,
          icon: <RefreshCw className="size-3.5" />,
          onSelect: () => pick(retry),
          sends: true,
          button: (
            <Cmd
              cmd=""
              icon={<RefreshCw className="size-3.5" />}
              size="sm"
              className={ICON_ONLY}
              title={retry.label}
              ariaLabel={retry.label}
              onPress={() => onAct(retry)}
            />
          ),
        },
        stop && {
          label: 'Stop',
          icon: <Square className="size-3.5" />,
          onSelect: () => pick(stop),
          sends: true,
          button: (
            <Cmd
              cmd=""
              icon={<Square className="size-3.5 fill-current" />}
              size="sm"
              className={ICON_ONLY}
              title="Stop the running step; Resume reruns it"
              ariaLabel="Stop"
              onPress={() => onAct(stop)}
            />
          ),
        },
        part.mr && {
          label: 'Open the MR',
          icon: <ExternalLink className="size-3.5" />,
          href: part.mr,
          button: <OpenBtn href={part.mr} title="Open the MR" />,
        },
        ...rows,
      ]}
      onMenuClose={onClose}
      keep={[
        <ToneText key="s" tone={partTone(part)}>
          {partState(part, parts)}
        </ToneText>,
      ]}
      chips={[
        'part',
        part.size && 'size ' + part.size,
        repo && (
          <span key="r" className="font-mono">
            {repo}
          </span>
        ),
        part.branch && (
          <span key="b" className="font-mono">
            {part.branch}
          </span>
        ),
        part.created > 0 && <Age key="a" epoch={part.created} className="text-time text-faint" />,
      ]}
      stats={part.stats}
      now={now}
      stepper={<RouteStepper part={part} />}
      status={[part.frozen && `Frozen: waits to start ${part.frozen}`]}
      texts={links.length > 0 ? <TextLinks links={links} /> : undefined}
    />
  )
}

// The part hero beside the head: the agent at work, its line and the crew.
function PartHero({ part, parts, taskKey }: { part: ItemView; parts: ItemView[]; taskKey: string }) {
  const b = useLoadedBoard()
  const doer = doersOf(b, part.id)[0]
  const waitsOn = part.state === 'waiting' && part.waiting.reason !== 'dep'
  const waits = waitSay(part, b.mrs)
  const n = part.mr ? mrNumber(part.mr) : undefined
  const mrLine = n ? 'MR !' + n : 'MR'
  return (
    <ItemHero
      c={part}
      idle={{ role: 'planner', critter: { kind: 'planner', name: taskKey } }}
      word={{ state: partState(part, parts), tone: partTone(part) }}
      waits={waits}
      bare
      untitled
      decided={partOpen(part)}
      line={doer?.agents?.[0]?.desc || (waitsOn ? part.waiting.ref : '') || (waits ? mrLine : '') || undefined}
      extra={<Crew scope={{ kind: 'part', id: String(part.id) }} />}
    />
  )
}

// The part's MR as a GitLab link `!N`, with the board row's status beside it while the MR is open.
function PartMr({ url }: { url: string }) {
  const b = useLoadedBoard()
  const m = b.mrs.find(x => x.url === url)
  const n = mrNumber(url)
  return (
    <span className="inline-flex items-baseline gap-1.5">
      <a
        href={url}
        target="_blank"
        rel="noopener noreferrer"
        title={m?.title}
        className="font-mono text-accent hover:underline"
      >
        {n ? '!' + n : 'MR'}
      </a>
      {m && <MrBadge m={m} />}
    </span>
  )
}

const revOf = (doc: unknown) => (doc === undefined ? '' : JSON.stringify(doc))

// A part's versions of a document: the fetched ones, else the card's latest as the only one when the fetch failed.
function versionsOf(got: ReturnType<typeof useItemDocs>, body: unknown, at: number): DocVersion[] {
  if (got.docs?.length || !got.err) return got.docs ?? []
  return body === undefined ? [] : [{ version: 1, at, actor: '', body }]
}

// The part's Spec, each Plan version, Draft and MR as banter rows at their time, and a link to the latest of each.
function usePartTexts(part: ItemView, panel: boolean) {
  const specGot = useItemDocs(part.id, 'spec', revOf(part.docs?.spec))
  const planGot = useItemDocs(part.id, 'plan', revOf(part.docs?.plan))
  const pending = (!specGot.docs && !specGot.err) || (!planGot.docs && !planGot.err)
  const steps = part.steps ?? []
  const spec = versionsOf(specGot, part.docs?.spec, part.created).findLast(d => isSpec(d.body))
  const planStep = steps.findLast(s => !!s.output.plan)
  let plans = versionsOf(planGot, part.docs?.plan, part.updated).filter(d => isPlan(d.body))
  if (!plans.length && !pending && planStep?.output.plan)
    plans = [{ version: 1, at: planStep.ended ?? planStep.started, actor: planStep.role, body: planStep.output.plan }]
  const draft = mrTextsDraft(steps)
  const mrAt = steps.findLast(s => s.step === 'ship' && !!s.ended)?.ended ?? part.updated
  const rows: TextRow[] = []
  const links: { label: string; anchor: string }[] = []
  if (spec && isSpec(spec.body)) {
    links.push({ label: 'Spec', anchor: textAnchor('spec') })
    rows.push({
      ts: spec.at,
      anchor: textAnchor('spec'),
      node: (
        <TextBlock
          key="spec"
          kind="spec"
          slot={<Who who={spec.actor || 'planner'} head />}
          label="Spec"
          at={spec.at}
          panel={panel}
        >
          <Fold>
            <SpecBody spec={spec.body} />
          </Fold>
        </TextBlock>
      ),
    })
  }
  plans.forEach((doc, n) => {
    if (!isPlan(doc.body)) return
    const last = n === plans.length - 1
    if (last) links.push({ label: `Plan v${doc.version}`, anchor: textAnchor('plan', doc.version) })
    rows.push({
      ts: doc.at,
      anchor: textAnchor('plan', doc.version),
      node: (
        <TextBlock
          key={'plan' + doc.version}
          kind="plan"
          version={doc.version}
          slot={<Who who={doc.actor || 'architect'} head />}
          label={`Plan v${doc.version}`}
          at={doc.at}
          folded={!last}
          panel={panel}
        >
          <GroomChangeList changes={doc.changes ?? []} since={doc.version - 1} />
          <Fold>
            <PlanBody plan={doc.body} />
          </Fold>
        </TextBlock>
      ),
    })
  })
  if (draft?.output.description?.trim()) {
    links.push({ label: 'Draft', anchor: textAnchor('draft') })
    rows.push({
      ts: draft.ended ?? draft.started,
      anchor: textAnchor('draft'),
      node: (
        <TextBlock
          key="draft"
          kind="draft"
          slot={<Who who={draft.role || 'editor'} head />}
          label="Draft"
          at={draft.ended ?? draft.started}
          panel={panel}
        >
          <Fold>
            <Md className="max-w-[60rem] text-12h">{draft.output.description}</Md>
          </Fold>
        </TextBlock>
      ),
    })
  }
  if (part.mr) {
    const n = mrNumber(part.mr)
    links.push({ label: n ? `MR !${n}` : 'MR', anchor: textAnchor('mr') })
    rows.push({
      ts: mrAt,
      anchor: textAnchor('mr'),
      node: (
        <TextBlock
          key="mr"
          kind="mr"
          slot={<GitMerge className="size-3.5 flex-none text-accent" aria-hidden />}
          label="MR"
          at={mrAt}
          panel={panel}
        >
          <PartMr url={part.mr} />
        </TextBlock>
      ),
    })
  }
  return { rows, links, pending }
}

// A part's page: the head, the your-move block and its blocks, then the Banter with the part's texts.
export function PartCard({
  taskKey,
  part,
  parts,
  id,
  detail,
  onSent,
  read,
}: {
  taskKey: string
  part?: ItemView
  parts: ItemView[]
  id: string
  detail: TaskDetail | null
  onSent?: () => void
  read?: ReadWindow // stands in for the banter route, as the UI kit's fixtures need
}) {
  if (!part)
    return (
      <div className="flex flex-col px-3 pt-2">
        <PageHead title={<span className="font-mono">{taskKey}</span>} />
        <div className="card">
          <Empty>{detail ? `No part #${id} in ${taskKey}.` : 'Loading…'}</Empty>
        </div>
      </div>
    )
  return <PartPage taskKey={taskKey} part={part} parts={parts} detail={detail} onSent={onSent} read={read} />
}

// The Section an anchor opens first: the diff's own, or the Banter for a text.
function talkFold(anchor: string) {
  if (anchor === DIFF) return DIFF
  return /^(text-.+|step-\d+|(message|run|said)-\d+)$/.test(anchor) ? 'part-talk' : undefined
}

// In a narrow Bridge tab: unfolds, scrolls to and flashes the part's Changes on every tap, leaving the URL as it is.
const showDiff = () => {
  flashTo(DIFF, DIFF)
}

type PartProps = {
  taskKey: string
  part: ItemView
  parts: ItemView[]
  detail: TaskDetail | null
  onSent?: () => void
  read?: ReadWindow
}

// The parts of a part's page that its Lookout page and its Bridge column lay out.
function usePartBlocks(
  { taskKey, part, parts, detail, onSent, read }: PartProps,
  acting: StepAct | null,
  onAct: (act: StepAct | null) => void,
  onDiff: () => void,
) {
  const now = useNow(5000) / 1000
  const { rows, links, pending } = usePartTexts(part, usePanel())
  const win = useItemBanter(part, rows, read)
  useAnchorFlash(talkFold, !pending && win.ready)
  const acts = partActs(part)
  const tested = (part.steps ?? []).findLast(s => s.step === 'test' && !!s.ended)
  return {
    head: <PartHead part={part} parts={parts} acts={acts} onAct={onAct} now={now} links={links} />,
    moves: (
      <>
        {acting && acts.some(a => actKey(a) === actKey(acting)) && (
          <StepNote key={actKey(acting)} act={acting} onClose={() => onAct(null)} />
        )}
        <PartAskBlock part={part} detail={detail} onSent={onSent} />
        <PartThreads key={part.id} part={part} now={now} />
      </>
    ),
    blocks: (
      <>
        <TaskChains taskKey={taskKey} part={part} parts={parts} detail={detail} sessions={[]} onDiff={onDiff} />
        {tested && <TestBox step={tested} />}
      </>
    ),
    talk: <ItemTalk item={part} id="part-talk" texts={rows} win={win} />,
  }
}

function PartPage(p: PartProps) {
  const { taskKey, part, parts, detail } = p
  const opensWide = useOpensWide()
  const [acting, setActing] = useState<StepAct | null>(null)
  const onDiff = opensWide && !fullPhone() ? () => openDiff(taskKey, part) : showDiff
  const { head, moves, blocks, talk } = usePartBlocks(p, acting, setActing, onDiff)
  return (
    <div className="flex min-w-0 flex-col">
      <PageTop
        head={<div className="px-3 pt-2">{head}</div>}
        hero={<PartHero part={part} parts={parts} taskKey={taskKey} />}
      />
      <div className="flex min-w-0 flex-col gap-3 px-3 pt-3">
        {moves}
        {blocks}
        <PartDiff taskKey={taskKey} part={part} detail={detail} />
        {talk}
      </div>
    </div>
  )
}

// What an open part waits for or its agent does, where the your-move block does not say it.
function PartNote({ part }: { part: ItemView }) {
  const b = useLoadedBoard()
  if (!partOpen(part) || deferred(part) || waitsForYou(part)) return null
  const doer = doersOf(b, part.id)[0]
  if (!doer && decidedWait(part)) return <DecidedLine c={part} />
  const ref = part.state === 'waiting' && part.waiting.reason !== 'dep' ? part.waiting.ref : ''
  const line = doer?.agents?.[0]?.desc || ref || waitSay(part, b.mrs)
  return line ? <p className="min-w-0 text-12h break-words text-mute">{line}</p> : null
}

// A part as a content column of Bridge, without a hero or its diff; its head is drawn in `slot`, the column's own head.
export function PartColumn({
  slot,
  acting,
  onAct,
  onDiff,
  ...p
}: PartProps & {
  slot: HTMLElement | null
  acting: StepAct | null
  onAct: (act: StepAct | null) => void
  onDiff: () => void
}) {
  const { head, moves, blocks, talk } = usePartBlocks(p, acting, onAct, onDiff)
  return (
    <FlatBlocks.Provider value>
      {slot && createPortal(head, slot)}
      <div className="flex min-w-0 flex-col font-sans">
        <div className="flex min-w-0 flex-col gap-3 p-3 empty:hidden">
          <PartNote part={p.part} />
          {moves}
        </div>
        {blocks}
        {talk}
      </div>
    </FlatBlocks.Provider>
  )
}
