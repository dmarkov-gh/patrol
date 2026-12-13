import clsx from 'clsx'
import { useState, type ReactNode } from 'react'

import {
  Cmd,
  DesignSplit,
  feedStamp,
  Fold,
  Md,
  passkeyState,
  plural,
  sendAnswer,
  sendCommand,
  sendTaskAnswer,
  ToneText,
  useAvailable,
  useBoard,
  type CommandArgs,
  type PendingDesign,
  type PhoneIssue,
  type PhoneLand,
  type PhoneOption,
  type PhoneQuestion,
  type PhoneReview,
  type Seen,
  type Sent,
  type Tone,
} from '../../sdk'
import { usePhoneIssue } from './phone-issue'
import { ShotGrid } from './shots'

// patrol refuses a phone's longer text.
export const TEXT_MAX = 1000

// `says` is what the button's short label stands for; a `reply` option needs a text; the `main` one is drawn as yours.
export type PocketOption = { key: string; label: string; says?: string; reply?: boolean; main?: boolean }

type ReadCall =
  | { cmd: 'delivery-read' | 'review-seen'; args: { ids: number[] } }
  | { cmd: 'seen'; args: { task: string; upto: number } }

// What the user may do with a row from the phone.
export type PocketAct =
  | { kind: 'read'; label: 'Read' | 'Seen'; call: ReadCall }
  | {
      kind: 'answer' // a planner's question, which also takes a text without an option
      ask: number
      task: string
      question?: string // where the row's title does not say it whole
      options: PocketOption[]
      mac?: string // the options only the Mac takes
      locked?: string
    }
  | { kind: 'issue'; ask: number; issue: number; lead: string; question: string }
  | { kind: 'ask'; ask: number; to: string; done: boolean; hint?: string }
  | { kind: 'design'; task: string; hash: string; design: PendingDesign; locked?: string }

// Names what the action answers: another ask, split or news starts the row's state anew.
export function actKey(act?: PocketAct): string {
  if (!act) return ''
  if (act.kind === 'read') return JSON.stringify(act.call)
  return act.kind === 'design' ? act.hash : String(act.ask)
}

type Go = () => Promise<Sent>

// What the second press sends: the option and text as they go; `about` names the shots or the change they are for.
export type Armed = { option?: string; text: string; about?: string; go: Go }

// Why a send failed; a cancelled one's flash says it whole.
export function failureOf(a: Sent): string {
  if (a.cancelled) return a.flash
  return (a.down ? 'No answer: ' : 'Patrol refused: ') + a.flash
}

export type ActState = {
  text: string
  setText: (text: string) => void
  armed?: Armed
  setArmed: (armed?: Armed) => void
  sent: boolean
  refused: string
  moved?: string // the last send did not go, as what the phone showed had moved
  send: (go: Go) => Promise<void>
}

// A row's typed text, armed send and last refusal, kept while its card is folded.
export function useActState(): ActState {
  const outcomes = useBoard()?.outcomes
  const [text, setText] = useState('')
  const [armed, setArmed] = useState<Armed>()
  const [sent, setSent] = useState<{ id?: string }>()
  const [refused, setRefused] = useState('')
  const [moved, setMoved] = useState('')
  const failed = sent?.id ? outcomes?.find(o => !o.ok && o.id === sent.id) : undefined
  if (failed) {
    setSent(undefined)
    setRefused('Patrol refused: ' + (failed.error ?? 'the command failed'))
  }
  const send = async (go: Go) => {
    setArmed(undefined)
    setRefused('')
    setMoved('')
    setSent({})
    const a = await go()
    if (a.ok) return setSent({ id: a.id })
    setSent(undefined)
    if (a.moved) return setMoved(a.flash)
    setRefused(failureOf(a))
  }
  return { text, setText, armed, setArmed, sent: !!sent, refused, moved, send }
}

const HEAD = 'text-[11px] font-semibold uppercase tracking-wide text-mute'
const BOX = 'rounded-lg border border-line bg-raised px-3 py-2 text-[13px] text-fg'

export const MORE = 'min-h-11 cursor-pointer self-start text-left text-[13px] text-mute'

// A faint line under what it is about.
export const Line = ({ children }: { children: ReactNode }) => (
  <p className="text-[11.5px] break-words text-faint">{children}</p>
)

export const Text = ({ children }: { children: string }) => (
  <Fold>
    <Md breaks issueLinks className="text-[13px]">
      {children}
    </Md>
  </Fold>
)

// Why a phone without its passkey sends nothing.
function passkeyWhy(): string | undefined {
  const state = passkeyState()
  if (state === 'add') return 'Add a passkey at the top of the page to send.'
  return state === 'late' ? 'Pair this phone again to send, as the top of the page says.' : undefined
}

export function Btn({
  label,
  onPress,
  s,
  why,
  solid,
  outline,
  local,
}: {
  label: string
  onPress: () => void
  s: ActState
  why?: string // why it is inert now
  solid?: boolean
  outline?: boolean
  local?: boolean
}) {
  const off = local ? why : (passkeyWhy() ?? why)
  return (
    <Cmd
      cmd=""
      size="md"
      className="min-h-10 max-w-full min-w-0"
      label={<span className="min-w-0 truncate">{label}</span>}
      tone={solid || outline ? 'you' : undefined}
      solid={solid}
      outline={outline}
      busy={s.sent}
      inert={!!off}
      title={off}
      local={local}
      onPress={onPress}
    />
  )
}

const Btns = ({ children }: { children: ReactNode }) => (
  <div className="flex min-w-0 flex-wrap items-center gap-2">{children}</div>
)

// The text as it goes: patrol trims it and counts characters, not UTF-16 units.
export const typedOf = (text: string) => text.trim()
const lengthOf = (text: string) => [...text].length

export const overWhy = (text: string, max = TEXT_MAX) => (lengthOf(text) > max ? `Over ${max} characters` : undefined)

export function Count({ text, max = TEXT_MAX }: { text: string; max?: number }) {
  return (
    <span className={clsx('text-[11.5px] tabular-nums', overWhy(text, max) ? 't-fail tone' : 'text-faint')}>
      {lengthOf(text)} / {max}
    </span>
  )
}

export function TextField({ s, label, tall }: { s: ActState; label: string; tall?: boolean }) {
  return (
    <textarea
      value={s.text}
      readOnly={s.sent}
      onChange={e => s.setText(e.target.value)}
      rows={3}
      placeholder={label}
      aria-label={label}
      className={clsx(
        'field-sizing-content w-full resize-y rounded-lg border border-line bg-raised px-3 py-2 text-[13px] text-fg outline-none focus:border-accent',
        tall ? 'min-h-32' : 'min-h-[3.25rem]',
      )}
    />
  )
}

// The second press: exactly what goes, then Send or Cancel.
export function Confirm({
  s,
  armed,
  to,
  reader = 'the agent',
  max,
}: {
  s: ActState
  armed: Armed
  to: string
  reader?: string // who gets the text, in the line under it
  max?: number
}) {
  return (
    <>
      <p>Send to {to}?</p>
      <div className={clsx(BOX, 'flex flex-col gap-1 break-words whitespace-pre-wrap')}>
        {armed.option && <p className="font-medium">{armed.option}</p>}
        {armed.text && <p>{armed.text}</p>}
      </div>
      {armed.text && (
        <p className="text-[11.5px] text-faint">
          Goes to {reader} as typed. <Count text={armed.text} max={max} />
        </p>
      )}
      <Btns>
        <Btn s={s} label="Send" solid onPress={() => void s.send(armed.go)} />
        <Btn s={s} label="Cancel" local onPress={() => s.setArmed(undefined)} />
      </Btns>
    </>
  )
}

// The options of a question, then why the Mac alone takes the rest, then the text; one press arms, the next sends.
function Options({
  s,
  to,
  options,
  free,
  off,
  about,
  mac,
  go,
}: {
  s: ActState
  to: string
  options: PocketOption[]
  free?: boolean // takes a text without an option
  off?: string // why nothing may go now
  about?: string
  mac?: ReactNode
  go: (key: string, text: string) => Promise<Sent>
}) {
  if (s.armed && s.armed.about === about) return <Confirm s={s} armed={s.armed} to={to} />
  const text = typedOf(s.text)
  const why = off ?? overWhy(text)
  const arm = (key: string, option?: string) => s.setArmed({ option, text, about, go: () => go(key, text) })
  const field = free || options.some(o => o.reply)
  return (
    <>
      {options.length > 0 && (
        <Btns>
          {options.map(o => (
            <Btn
              key={o.key}
              s={s}
              label={o.label}
              outline={o.main}
              why={why ?? (o.reply && !text ? 'Type a text first' : undefined)}
              onPress={() => arm(o.key, o.says ? `${o.label} · ${o.says}` : o.label)}
            />
          ))}
        </Btns>
      )}
      {mac}
      {free && options.length > 0 && <p>Or reply in your own words</p>}
      {field && <TextField s={s} label={'Reply to ' + to} />}
      {field && (
        <div className="flex min-w-0 items-center justify-between gap-2">
          <Count text={text} />
          {free && (
            <Btn s={s} label="Reply" why={why ?? (text ? undefined : 'Type a text first')} onPress={() => arm('')} />
          )}
        </div>
      )}
    </>
  )
}

function PlannerAnswer({ act, s }: { act: Extract<PocketAct, { kind: 'answer' }>; s: ActState }) {
  const { ask, task, question, options, mac, locked } = act
  return (
    <>
      {!s.armed && question && <p className="break-words whitespace-pre-wrap">{question}</p>}
      {!s.armed && options.length > 0 && <p>Options</p>}
      <Options
        s={s}
        to="the planner"
        options={options}
        free
        off={locked}
        mac={mac && <Line>{mac}: only on the Mac.</Line>}
        go={(key, text) => sendTaskAnswer(task, ask, key, text)}
      />
      {!s.armed && locked && <Line>{locked}</Line>}
    </>
  )
}

// An open ask of an issue as patrol says a phone may answer it; `send` carries what the phone showed with the answer.
type AskProps = {
  ask: PhoneQuestion
  s: ActState
  off?: string
  send: (key: string, text: string, seen?: Seen) => Promise<Sent>
}

// Why the phone does not take the other options, a line per reason.
function MacOptions({ options }: { options: PhoneOption[] }) {
  const keys = new Map<string, string[]>()
  for (const o of options) if (o.refused) keys.set(o.refused, [...(keys.get(o.refused) ?? []), o.key])
  return [...keys].map(([why, names]) => (
    <Line key={why}>
      {names.join(', ')}: {why}.
    </Line>
  ))
}

const optionsOf = (ask: PhoneQuestion, main?: boolean): PocketOption[] =>
  ask.options
    .filter(o => !o.refused)
    .map(o => ({ key: o.key, label: o.key, says: o.label, reply: o.reply, main: main && !o.reply }))

// The answer waits until every shot is on the screen, as it holds for all of them.
function Mockup({ ask, hash, issue, s, off, send }: AskProps & { hash: string; issue: PhoneIssue }) {
  const [drawn, setDrawn] = useState<Record<number, boolean>>({})
  const shots = issue.shots.filter(x => x.step === ask.step)
  const n = shots.length
  const loaded = shots.filter(x => drawn[x.id]).length
  const failed = shots.filter(x => drawn[x.id] === false).length
  let line = `Approve covers ${n === 1 ? 'this shot' : `these ${n} shots`}.`
  if (loaded < n) line = `Loading the shots · ${loaded} of ${n}`
  if (failed) line = `${failed} of ${plural(n, 'shot')} did not load. Close and open this to try again.`
  return (
    <>
      <h3 className={HEAD}>Mockup · {n}</h3>
      <ShotGrid
        id={issue.id}
        shots={shots}
        hash={hash}
        onShot={(shot, ok) => setDrawn(was => ({ ...was, [shot]: ok }))}
      />
      {s.moved && <Line>{s.moved + (off ? '' : ' Look at them again, then answer.')}</Line>}
      <Line>{line}</Line>
      <Options
        s={s}
        to="the steward"
        options={optionsOf(ask, true)}
        off={off ?? (n && loaded === n ? undefined : line)}
        about={hash}
        mac={<MacOptions options={ask.options} />}
        go={(key, text) => send(key, text, { shots: hash })}
      />
    </>
  )
}

const FILES = 8

function Files({ files }: { files: string[] }) {
  const [all, setAll] = useState(false)
  const shown = all ? files : files.slice(0, FILES)
  return (
    <>
      <h3 className={HEAD}>Changed files · {files.length}</h3>
      <ul className="font-mono text-[12px]">
        {shown.map(f => (
          <li key={f} className="break-all">
            {f}
          </li>
        ))}
      </ul>
      {files.length > shown.length && (
        <button type="button" className={MORE} onClick={() => setAll(true)}>
          Show {files.length - shown.length} more
        </button>
      )}
    </>
  )
}

// A result in its tone and what it counted.
const Result = ({ word, tone, facts }: { word: string; tone: Tone; facts: string[] }) => (
  <p className="break-words">
    <ToneText tone={tone}>{word}</ToneText>
    {facts.map(f => ' · ' + f).join('')}
  </p>
)

function Verdict({ review }: { review?: PhoneReview }) {
  if (!review) return <p>No review ran.</p>
  const { blockers, shoulds, nits } = review
  const facts = [
    plural(blockers, 'blocker'),
    ...(shoulds ? [plural(shoulds, 'should')] : []),
    ...(nits ? [plural(nits, 'nit')] : []),
  ]
  return <Result word={blockers ? 'findings' : 'approve'} tone={blockers ? 'claude' : 'done'} facts={facts} />
}

const AFTER_MAIN = 'patrol runs the checks again and lands only the same change; otherwise it asks you again.'

// All a Land takes, then Land; the second press sends the change as it is drawn here.
function Land({ ask, land, s, off, send }: AskProps & { land: PhoneLand }) {
  const { tree, behind, files, report, checks, review } = land
  const armed = s.armed?.about === tree ? s.armed : undefined
  const option = ask.options.find(o => !o.refused)
  let line = `If main moves first, ${AFTER_MAIN}`
  if (behind) line = `Main moved on: ${AFTER_MAIN}`
  if (s.moved) line = s.moved + (off ? '' : ' Read it again, then press Land.')
  if (armed) line = 'Lands exactly what is above. It cannot be undone from the phone.'
  return (
    <>
      {report?.text && (
        <>
          <h3 className={HEAD}>Report</h3>
          <Text>{report.text}</Text>
        </>
      )}
      <h3 className={HEAD}>Checks</h3>
      {checks ? (
        <Result
          word={checks.result}
          tone={checks.result === 'passed' ? 'done' : 'fail'}
          facts={checks.text ? [checks.text.replace(/^passed: /, '')] : []}
        />
      ) : (
        <p>No checks ran.</p>
      )}
      <h3 className={HEAD}>Review</h3>
      <Verdict review={review} />
      <Files files={files} />
      <Line>{line}</Line>
      {option && (
        <Btns>
          {armed ? (
            <>
              <Btn s={s} label="Land this change" solid why={off} onPress={() => void s.send(armed.go)} />
              <Btn s={s} label="Cancel" local onPress={() => s.setArmed(undefined)} />
            </>
          ) : (
            <Btn
              s={s}
              label={option.key}
              outline
              why={off}
              onPress={() => s.setArmed({ text: '', about: tree, go: () => send(option.key, '', { tree }) })}
            />
          )}
        </Btns>
      )}
      <MacOptions options={ask.options} />
    </>
  )
}

// An open ask of an issue the phone has read: its controls, or why the Mac takes it. After a refused send the issue is
// read `again`, the controls inert while `reading`.
export function IssueAsk({
  ask,
  issue,
  s,
  reading,
  again,
}: {
  ask: PhoneQuestion
  issue: PhoneIssue
  s: ActState
  reading: boolean
  again: () => void
}) {
  if (ask.refused)
    return (
      <>
        {s.moved && <Line>{s.moved}</Line>}
        <Line>Act on the Mac: {ask.refused}.</Line>
        <Failure s={s} />
      </>
    )
  const props: AskProps = {
    ask,
    s,
    off: reading ? 'Reading the issue again' : undefined,
    send: async (key, text, seen) => {
      const a = await sendAnswer(ask.id, key, text, seen)
      if (!a.ok && !a.cancelled) again()
      return a
    },
  }
  let controls = (
    <Options
      s={s}
      to="the steward"
      options={optionsOf(ask)}
      off={props.off}
      mac={<MacOptions options={ask.options} />}
      go={props.send}
    />
  )
  if (ask.land) controls = <Land {...props} land={ask.land} />
  else if (ask.shots_hash) controls = <Mockup key={ask.shots_hash} {...props} hash={ask.shots_hash} issue={issue} />
  return (
    <>
      {controls}
      <Whys s={s} />
    </>
  )
}

// The ask of a row, read with its issue, as the board carries neither the shots nor what a land takes.
function RowAsk({ act, s }: { act: Extract<PocketAct, { kind: 'issue' }>; s: ActState }) {
  const row = useBoard()?.steward.issues.find(i => i.id === act.issue)
  const { issue, gone, error, reading, again } = usePhoneIssue(act.issue, feedStamp(row?.flow))
  const ask = issue?.asks.find(a => a.id === act.ask)
  if (gone) return <Line>This issue is closed or gone.</Line>
  return (
    <>
      {error && <NotRead error={error} again={again} />}
      {!issue && !error && <p role="status">Reading the ask</p>}
      {issue && (!ask || ask.answered) && <Line>The ask is no longer open.</Line>}
      {issue && ask && !ask.answered && <IssueAsk ask={ask} issue={issue} s={s} reading={reading} again={again} />}
    </>
  )
}

export function NotRead({ error, again, className }: { error: string; again: () => void; className?: string }) {
  return (
    <div role="alert" className={clsx('flex min-w-0 items-center gap-3 text-[13px]', className)}>
      <span className="t-fail tone min-w-0 flex-1 break-words">The issue did not load: {error}</span>
      <button type="button" className="min-h-11 flex-none cursor-pointer text-accent" onClick={again}>
        Try again
      </button>
    </div>
  )
}

function AgentAnswer({ act, s }: { act: Extract<PocketAct, { kind: 'ask' }>; s: ActState }) {
  if (s.armed) return <Confirm s={s} armed={s.armed} to={act.to} />
  // The command's text field takes one line.
  const text = typedOf(s.text.replace(/\s+/g, ' '))
  const arm = (answer: CommandArgs['area-ask']['answer'], option: string | undefined, said: string) =>
    s.setArmed({
      option,
      text: said,
      go: () => sendCommand('area-ask', { id: act.ask, answer, ...(said && { text: said }) }),
    })
  const why = overWhy(text)
  return (
    <>
      <Btns>
        {act.done && <Btn s={s} label="Done" onPress={() => arm('done', 'Done', '')} />}
        <Btn s={s} label="Refuse" why={why} onPress={() => arm('refused', 'Refuse', text)} />
        <Btn
          s={s}
          label="Reply"
          why={why ?? (text ? undefined : 'Type a text first')}
          onPress={() => arm('reply', undefined, text)}
        />
      </Btns>
      <TextField s={s} label={'Reply to ' + act.to} />
      <Count text={text} />
      {act.hint && <p className="text-[11.5px] text-faint">{act.hint}</p>}
    </>
  )
}

function Design({ act, s }: { act: Extract<PocketAct, { kind: 'design' }>; s: ActState }) {
  const { task, hash, design, locked } = act
  const n = design.tasks?.length
  const go = () => sendCommand('design-approve', { task, hash })
  return (
    <>
      <h3 className={HEAD}>Split · {n ? plural(n, 'task') : plural(design.parts.length, 'part')}</h3>
      <div className={BOX}>
        <DesignSplit design={design} />
      </div>
      <p className="text-[11.5px] text-faint">
        {locked ??
          (s.armed
            ? 'Sends this exact split. It cannot be undone from the phone.'
            : 'The whole split above is what you approve.')}
      </p>
      <Btns>
        {s.armed ? (
          <>
            <Btn s={s} label="Approve this split" solid why={locked} onPress={() => void s.send(go)} />
            <Btn s={s} label="Cancel" local onPress={() => s.setArmed(undefined)} />
          </>
        ) : (
          <Btn s={s} label="Approve" outline why={locked} onPress={() => s.setArmed({ text: '', go })} />
        )}
      </Btns>
    </>
  )
}

const sendRead = (c: ReadCall) => (c.cmd === 'seen' ? sendCommand(c.cmd, c.args) : sendCommand(c.cmd, c.args))

function Controls({ act, s }: { act: Exclude<PocketAct, { kind: 'issue' }>; s: ActState }) {
  switch (act.kind) {
    case 'read':
      return (
        <Btns>
          <Btn s={s} label={act.label} onPress={() => void s.send(() => sendRead(act.call))} />
        </Btns>
      )
    case 'answer':
      return <PlannerAnswer act={act} s={s} />
    case 'ask':
      return <AgentAnswer act={act} s={s} />
    case 'design':
      return <Design act={act} s={s} />
  }
}

// Why the last send failed.
const Failure = ({ s }: { s: ActState }) =>
  s.refused && (
    <p role="alert" className="t-fail tone break-words">
      {s.refused}
    </p>
  )

// Under the controls: why they are inert and why the last send failed.
export function Whys({ s }: { s: ActState }) {
  const can = useAvailable()
  const passkey = passkeyWhy()
  return (
    <>
      {passkey && <Line>{passkey}</Line>}
      {!can.ok && <Line>{can.reason}</Line>}
      <Failure s={s} />
    </>
  )
}

// A pocket card's action. After an ok send the controls stay busy until the board drops the row; a refusal frees them
// and keeps the text, and nothing goes again by itself.
export function Act({ act, s }: { act: PocketAct; s: ActState }) {
  if (act.kind === 'issue') return <RowAsk act={act} s={s} />
  return (
    <>
      <Controls act={act} s={s} />
      <Whys s={s} />
    </>
  )
}
