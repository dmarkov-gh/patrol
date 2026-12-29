import clsx from 'clsx'
import { Play, RotateCw } from 'lucide-react'
import { useContext, useState } from 'react'

import {
  AgentAsk,
  agentName,
  answerAsk,
  answerConfirm,
  askOf,
  AskPort,
  closed,
  Cmd,
  commentIssue,
  Composer,
  dataUrl,
  DeputyDue,
  draftLine,
  FileList,
  fixable,
  itemMovesOf,
  leaderName,
  MoveBlock,
  OpenLivePage,
  OutwardConfirm,
  PickList,
  RecordBox,
  recordKey,
  routed,
  setPersistent,
  STEWARD,
  useAvailable,
  useBefore,
  useDeskKeys,
  useHeld,
  useHeldCommand,
  useLoadedBoard,
  usePanel,
  usePersistent,
  WaitUserAction,
  type Files,
  type FindingPick,
} from '../../sdk'
import { Switch, SwitchButton } from '../../sdk/patrol'
import { AskQuestion } from './ask-question'
import { DEPUTY, deputyLook } from './deputy'
import { RESUME_TITLE } from './issue-actions'

import type { Ask, AskChoice, Board, Draft, IssueRow } from '../../sdk'
import type { IssueTalk } from './issue-hooks'

// The option buttons of an open ask, beside the box's Send only on an ask with no reply option: each answers with the draft and its files; a switch option folds into the one before it.
function AskOptions({
  ask,
  triage,
  who,
  d,
  held,
  picks = NO_PICKS,
}: {
  ask: Ask
  triage?: boolean
  who: string
  d: Draft
  held?: boolean
  picks?: Picks
}) {
  const desk = useContext(OutwardConfirm)
  const findings = ask.findings ?? []
  const at = (p: FindingPick) => findings.map((_, k) => k).filter(k => picks[k] === p)
  const fix = at('fix')
  const accept = at('accept')
  const open = listsFindings(ask) ? findings.filter(f => !f.routed).length : 0
  const summary = fix.length
    ? `Land is off: ${String(fix.length)} to fix, ${String(open - fix.length)} accepted`
    : `Land leaves all ${String(open)} as is`
  const can = useAvailable()
  const [turned, setTurned] = useState<Partial<Record<string, boolean>>>({})
  const choices = ask.options.flatMap((o, k): Choice[] => {
    if (o.switch) return []
    const next = ask.options[k + 1]
    const toggle = next?.switch ? next : undefined
    const on = !!toggle && (!!toggle.required || (turned[toggle.key] ?? !!toggle.on))
    const key = toggle && on ? toggle.key : o.key
    const reply = o.action === 'reply'
    let tone: Choice['tone']
    if (gives(o)) tone = 'done'
    else if (o.action === 'drop') tone = 'fail'
    return [
      {
        o,
        toggle,
        on,
        key,
        label: key === o.label ? key : `${key} · ${o.label}`,
        confirm: answerConfirm('issue', o.action, { key }),
        tone,
        write: reply && !d.text && !fix.length,
        off: offReason(o, d, fix.length),
        press: () =>
          d.submit(
            async (text, files) => {
              const ok = await (reply && fix.length + accept.length > 0
                ? answerAsk(ask.id, key, text, files, fix, accept)
                : answerAsk(ask.id, key, text, files))
              if (ok) setPersistent(picksKey(ask.id), '')
              return ok
            },
            open > 0 ? { picks } : undefined,
          ),
      },
    ]
  })
  const stop = held ? SKETCH_OPEN : can.reason
  const takesNone = choices.some(c => c.off === TAKES_NONE)
  const off = stop ?? (open > 0 && !takesNone ? summary : offLine(choices, !!d.text))
  const says = (desk || open > 0) && off && !d.busy
  return (
    <>
      <AskPort
        id={String(ask.id)}
        ask={ask.id}
        question={ask.question}
        choices={choices}
        draft={draftLine(d)}
        blocked={stop ?? (d.busy ? 'Answer sent' : undefined)}
      />
      {choices.map(c => (
        <AskButton
          key={c.o.key}
          c={c}
          onTurn={on => c.toggle && setTurned({ ...turned, [c.toggle.key]: on })}
          triage={triage}
          who={who}
          busy={d.busy}
          held={held}
        />
      ))}
      {says && <p className="basis-full text-12h break-words text-mute">{off}</p>}
    </>
  )
}

type AskOption = Ask['options'][number]

// An answer that lets the work through.
const gives = ({ action }: AskOption) => action === 'land' || action === 'approve' || action === 'accept'

// An option as its button and as a choice of the desk's question menu. `key` is what it sends now: the switch's own
// while `on`.
type Choice = AskChoice & { o: AskOption; toggle?: AskOption; on: boolean }

export const SKETCH_OPEN = "The designer's chat on this issue is open; answer once it closes"
const TAKES_NONE = 'takes no comment or files: clear them, or answer with them'

type Picks = Partial<Record<number, FindingPick>>

const NO_PICKS: Picks = {}

const picksKey = (ask?: number) => `ask-picks:${String(ask ?? 0)}`

// A Land ask lists its findings to pick.
const listsFindings = (ask: Ask) => !!ask.findings?.length && ask.options.some(o => o.action === 'land')

function offReason(o: AskOption, d: Draft, fix: number): string | undefined {
  if (o.action !== 'reply' && !d.empty) return TAKES_NONE
  return o.action === 'land' && fix ? 'findings are picked to fix: Rework sends them' : undefined
}

// Why some buttons are off, in one line.
function offLine(choices: Choice[], typed: boolean): string | undefined {
  const keys = (list: Choice[]) => list.map(c => c.o.key).join(', ')
  const none = choices.filter(c => c.off === TAKES_NONE)
  if (none.length) return `${keys(none)}: ${TAKES_NONE}`
  const write = typed ? [] : choices.filter(c => c.write)
  return write.length ? `${keys(write)}: type a text first` : undefined
}

function AskButton({
  c,
  onTurn,
  triage,
  who,
  busy,
  held,
}: {
  c: Choice
  onTurn: (on: boolean) => void
  triage?: boolean
  who: string
  busy: boolean
  held?: boolean
}) {
  const before = useBefore()
  const panel = usePanel()
  const [armed, setArmed] = useState(false)
  const { o, toggle, on } = c
  let tip = triage && o.action === 'reply' ? `Reply: the reply box goes back to ${who}'s triage` : o.label
  if (held) tip = SKETCH_OPEN
  else if (c.write) tip += ' · type it first'
  else if (c.off) tip += ' · ' + c.off
  const split = !!toggle && !before
  const button = (
    <Cmd
      key={c.key}
      cmd=""
      size="md"
      label={o.key}
      busy={busy}
      inert={c.write || !!c.off || held}
      title={tip}
      solid={gives(o)}
      tone={c.tone}
      confirm={answerConfirm('issue', o.action)}
      outward={c.confirm}
      className={clsx(
        'phone:h-auto phone:min-h-[44px]',
        split && 'min-w-0 flex-1 justify-center rounded-r-none !px-1 shadow-none phone:!px-3',
      )}
      onArm={setArmed}
      onPress={c.press}
    />
  )
  if (!toggle) return button
  if (before)
    return (
      <span className="inline-flex items-center gap-1 rounded-xl border border-line pr-1">
        {button}
        <Switch label="reload" on={on} onChange={onTurn} disabled={busy} title={toggle.label} />
      </span>
    )
  // One split button, of a fixed width off the phone: Land, then the ⟳ toggle, lit while the land reloads and fixed lit when it must.
  const must = !!toggle.required
  // Picks to fix put both halves out, drawn as one button that is off.
  const dead = !!c.off && c.off !== TAKES_NONE
  const locked = must || busy || held || dead
  return (
    <span
      className={clsx(
        armed && !panel && 'armed',
        't-done tone inline-flex h-8 w-[86px] flex-none items-stretch rounded-lg phone:h-auto phone:min-h-[44px] phone:w-auto',
        !dead && 'shadow-sm',
      )}
    >
      {button}
      <SwitchButton
        on={on}
        aria-label="reload"
        aria-disabled={locked || undefined}
        title={must ? 'This land reloads patrol' : toggle.label}
        onClick={() => !locked && onTurn(!on)}
        className={clsx(
          'flex w-7 flex-none items-center justify-center rounded-r-lg transition-colors outline-none focus-visible:ring-2 focus-visible:ring-[var(--on-t)] focus-visible:ring-inset',
          dead && 'border-y border-r border-line bg-panel text-mute',
          !dead && 'border-l border-[color-mix(in_srgb,var(--on-t)_25%,transparent)]',
          !dead && on && 'bg-[var(--t)] text-[var(--on-t)]',
          !dead &&
            !on &&
            'bg-[color-mix(in_srgb,var(--t)_45%,var(--panel))] text-[color-mix(in_srgb,var(--on-t)_55%,transparent)]',
          locked ? 'cursor-default' : 'cursor-pointer hover:brightness-110',
        )}
      >
        <RotateCw className={clsx('size-3.5 transition-transform duration-200', on && 'rotate-180')} />
      </SwitchButton>
    </span>
  )
}

// The echo of a sent file until the board shows it: an image as a screenshot, a document as sending.
async function echoOf(files: File[]): Promise<Files> {
  const sent = await Promise.all(
    files.map(async (f): Promise<Files[number]> => ({
      kind: f.type.startsWith('image/') ? 'image' : 'doc',
      url: await dataUrl(f),
      name: f.name,
      local: true,
    })),
  )
  const pics = sent.filter(f => f.kind === 'image').map((f, k) => ({ ...f, name: `You · Screenshot ${k + 1}` }))
  return [...pics, ...sent.filter(f => f.kind === 'doc')]
}

export function CommentBox({
  id,
  ask,
  bare,
  triage,
  askStep,
  followUp,
  held,
  picks,
  onSent,
}: {
  id: number
  picks?: Picks
  ask?: Ask
  bare?: boolean
  triage?: boolean
  askStep?: string
  followUp?: boolean
  held?: boolean
  onSent: (text: string, files: Files) => void
}) {
  const b = useLoadedBoard()
  const who = leaderName(b, STEWARD)
  const reply = ask?.options.find(o => o.action === 'reply')
  const replyOnly = !!reply
  let hint = 'a question'
  if (askStep === 'groom') hint = 'Rework to rewrite the card with your answers, a question or changes'
  else if (triage) hint = 'Answer to send the reply back to triage'
  else if (reply) {
    hint =
      reply.key === 'Rework' ? 'Rework to send the issue back with these changes' : `${reply.key} to say what to do`
  }
  const send = async (text: string, files: File[]) => {
    const echo = await echoOf(files)
    const ok = await commentIssue(id, text, files)
    if (ok) onSent(text, echo)
    return ok
  }
  const sendTip = (empty: boolean) => {
    if (followUp) return empty ? 'Empty · describe the follow-up' : 'Files a new issue linked to this one'
    return empty ? 'Empty · type a question' : `Ask ${who}; the ask stays open and nothing is redone`
  }
  return (
    <Composer
      draft={`issue:${id}:${followUp ? 'followup' : 'comment'}`}
      label={followUp ? 'Describe a follow-up issue' : `Write to ${who}`}
      placeholder={followUp ? 'it files a new issue linked to this one' : hint}
      bare={bare}
      ask={ask?.id}
      sendLabel={followUp ? 'Follow up' : 'Send'}
      sendTip={sendTip}
      onSend={replyOnly ? undefined : send}
      actions={
        ask && (d => <AskOptions key={ask.id} ask={ask} triage={triage} who={who} d={d} held={held} picks={picks} />)
      }
    />
  )
}

export type IssueMove = {
  asking: boolean // its own question
  stopped: boolean // it waits for an action of the user, then Resume
  stepAsks: ReturnType<typeof askOf>[]
  kind?: string // the step that asked
  any: boolean
}

// What an issue waits for from the user.
export function issueMove(b: Board, i: IssueRow): IssueMove {
  const asking = i.state === 'asking' && !!i.ask
  const stopped = !closed(i) && i.flow?.state === 'waiting' && i.flow.waiting?.reason === WaitUserAction
  const stepAsks = closed(i)
    ? []
    : itemMovesOf(b, i.id)
        .filter(m => m.kind === 'action')
        .map(askOf)
  const kind = i.ask?.step ? i.flow?.trail?.find(s => s.id === i.ask?.step)?.step : undefined
  return { asking, stopped, stepAsks, kind, any: asking || stopped || stepAsks.length > 0 }
}

// A comment files a follow-up issue instead; on a landed issue an open ask takes the text.
export const followsUp = (i: IssueRow, { stepAsks }: Pick<IssueMove, 'stepAsks'>) =>
  ['landed', 'done', 'wontfix'].includes(i.state) && !stepAsks.length

// The deputy's outfit while it judges, also before its own board block says so.
const judgingName = (b: Board) =>
  b.deputy?.judging?.length ? deputyLook(b.deputy, Infinity).name : `${b.deputy?.level || 'off'} judging`

// The user's take of an issue's question from the deputy; `why` says why there is none to make.
export function useTakeAsk(i: IssueRow | undefined) {
  const ask = i?.ask?.id
  const hold = useHeldCommand('deputy-mine:' + ask, String(ask))
  const flow = i?.state === 'asking' && ask ? i.flow : undefined
  const taken = !!flow?.ask_taken
  const offered = !taken && !!(flow?.judge_due || flow?.judging || flow?.judge_wait)
  let why: string | undefined
  if (hold.held && offered) why = 'Sent already'
  else if (taken) why = 'Yours to answer already'
  else if (!offered) why = `No question ${agentName(DEPUTY)} would take`
  const take = () => (ask && !why ? hold.send('deputy-mine', { id: ask }) : Promise.resolve(false))
  return { offered, taken, held: hold.held, why, take }
}

// The your-move block: the issue's question with its answers, or why it stopped, then the asks of its steps.
export function AskBlock({ i, move, talk }: { i: IssueRow; move: IssueMove; talk: IssueTalk }) {
  const b = useLoadedBoard()
  const { asking, stopped, stepAsks, kind } = move
  const panel = usePanel()
  const mine = useTakeAsk(i)
  const sent = useHeld(i.ask?.id)
  // Stored by the ask, so the picks outlive the desk's tabs and rows.
  const [own, setOwn] = usePersistent<Picks>(picksKey(i.ask?.id), NO_PICKS)
  const listed = !!i.ask && listsFindings(i.ask)
  useDeskKeys(
    [
      {
        code: 'KeyF',
        once: true,
        run: () => {
          const button = document.querySelector<HTMLButtonElement>('[data-fix-all]:not(:disabled)')
          if (!button) return false
          button.click()
        },
      },
    ],
    !panel && move.asking && listed,
  )
  if (!move.any) return null
  const picks = sent.kept?.picks ?? own
  const pick = (more: Picks) => setOwn({ ...picks, ...more })
  const findings = i.ask?.findings ?? []
  const asksYou = asking || stepAsks.length > 0
  const resting = asksYou ? 'asks' : 'waits'
  const shots = talk.first?.shots
  const judged = asking && mine.offered && !!i.flow?.judging
  const deputy = agentName(DEPUTY)
  const wait = asking && mine.offered && !judged && i.flow?.judge_wait ? `${deputy} ${i.flow.judge_wait}` : ''
  const left =
    asking && !mine.taken && !judged && i.flow?.judge_left ? `${deputy} left it to you: ${i.flow.judge_left}` : ''
  const asks = asksYou ? 'asks you' : 'waits for you'
  const head = judged ? <span className="t-work tone">judging this question</span> : asks
  const yours = asking && mine.taken && <span className="text-12 text-mute">yours to answer</span>
  const due = asking && <DeputyDue i={i} ring />
  const take = asking && mine.offered && (
    <Cmd
      cmd=""
      onPress={() => void mine.take()}
      busy={mine.held}
      label="I’ll answer"
      cue={!panel && recordKey('i')}
      title={`${deputy} leaves this question to you`}
      className="phone:h-auto phone:min-h-[44px]"
    />
  )
  const row = { ask: i.ask && String(i.ask.id) }
  const live = <OpenLivePage issue={i.id} className="self-start" />
  const said = (
    <>
      {panel && yours}
      {panel && take && (
        <div className="flex min-w-0 items-center gap-2 text-12">
          {wait ? <span className="min-w-0 text-mute">{wait}</span> : due}
          <span className="ml-auto flex-none">{take}</span>
        </div>
      )}
      {panel && left && <span className="text-12 text-mute">{left}</span>}
      <AskQuestion key={i.ask?.id} ask={i.ask} extra={i.flow?.extra} />
      {shots?.files?.length ? (
        // With listed findings the pictures stand outside the question's row.
        <div data-shot-ask={row.ask}>
          <FileList
            items={shots.files}
            link={routed(i.id, shots.view ? shots.view - 1 : undefined)}
            onView={() => {}}
          />
        </div>
      ) : null}
      {shots?.note && <p className="text-12 text-mute">{shots.note}</p>}
      {live}
    </>
  )
  const box = (
    <CommentBox
      id={i.id}
      ask={i.ask}
      bare
      triage={kind === 'triage'}
      askStep={kind}
      held={i.flow?.sketch === 'open'}
      picks={picks}
      onSent={talk.onSent}
    />
  )
  // Listed findings are record rows of their own, so only the box keeps the ask's row.
  const question = listed ? (
    <div className="flex min-w-0 flex-col gap-2">
      {said}
      <PickList
        findings={findings}
        picks={picks}
        held={sent.held}
        onPick={(k, p) => pick({ [k]: p })}
        onFixAll={() => pick(Object.fromEntries(findings.flatMap((f, k) => (fixable(f) ? [[k, 'fix']] : []))))}
        verb="Land"
        keyed={!panel}
      />
      <RecordBox row={row} className="flex min-w-0 flex-col gap-2">
        {box}
      </RecordBox>
    </div>
  ) : (
    <RecordBox row={row} className="flex min-w-0 flex-col gap-2">
      {said}
      {box}
    </RecordBox>
  )
  return (
    <MoveBlock
      id="steward-move"
      critter={judged ? { kind: DEPUTY, name: judgingName(b) } : { kind: 'steward', name: 'steward' }}
      mood={judged ? 'busy' : resting}
      nick={judged ? deputy : leaderName(b, STEWARD)}
      head={head}
      at={(asking && i.ask?.at) || (stopped && i.flow?.updated) || stepAsks[0]?.at || undefined}
      note={panel ? undefined : wait || left}
      right={
        !panel &&
        (yours || take) && (
          <>
            {yours}
            {due}
            {take}
          </>
        )
      }
    >
      {asking
        ? question
        : stopped && (
            <RecordBox
              row={{ acts: [{ label: 'Resume', cmd: 'item-resume', args: { id: i.id }, title: RESUME_TITLE }] }}
              className="flex min-w-0 flex-col gap-2"
            >
              <p className="max-w-[60rem] text-body leading-relaxed break-words">{i.flow?.waiting?.ref}</p>
              <div data-row-acts>
                <Cmd
                  cmd="item-resume"
                  args={{ id: i.id }}
                  icon={<Play className="size-3.5" />}
                  label="Resume"
                  tone="you"
                  outline
                  title={RESUME_TITLE}
                />
              </div>
            </RecordBox>
          )}
      {!asking && live}
      {stepAsks.map(a => (
        <RecordBox key={a.id} row={{ ask: 'step-' + a.id, label: 'Reply' }} className="flex min-w-0 flex-col gap-1.5">
          <div className="max-w-[60rem] text-body leading-relaxed break-words">{a.text}</div>
          <AgentAsk ask={a} inBlock />
        </RecordBox>
      ))}
    </MoveBlock>
  )
}
