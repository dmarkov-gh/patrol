import clsx from 'clsx'
import { ChevronLeft } from 'lucide-react'
import { useState, type ReactNode } from 'react'

import {
  Age,
  authorName,
  Empty,
  feedStamp,
  inWork,
  Md,
  Meta,
  span,
  stateLabel,
  stateTone,
  stepText,
  ToneText,
  useBoard,
  type IssueRow,
  type PhoneIssue,
  type PhoneQuestion,
  type PhoneReport,
  type PhoneShot,
  type PhoneStep,
  type Tone,
} from '../../sdk'
import { IssueAsk, MORE, NotRead, Text, useActState } from './act'
import { CommentField, type DraftState } from './compose'
import { usePhoneIssue } from './phone-issue'
import { ShotGrid } from './shots'

const FROM_PHONE = 'from the phone'
const HEAD = 'pb-2 text-[11px] font-semibold uppercase tracking-wide text-mute'

// A row's state in the phone's words: an issue patrol has not taken yet is queued, a dep wait names what it waits for.
export function stateWord(i: IssueRow): { text: string; tone: Tone } {
  const text = stateLabel(i)
  if (['new', 'open', 'groomed'].includes(text)) return { text: 'queued', tone: 'idle' }
  const ref = i.flow?.waiting.ref
  return { text: text === 'waits' && ref ? 'waits for ' + ref : text, tone: stateTone(i) }
}

// A state word in its tone; an idle one keeps the colour of the line it stands in.
export const StateText = ({ text, tone }: { text?: string; tone: Tone }) => (
  <ToneText tone={tone === 'idle' ? undefined : tone}>{text}</ToneText>
)

const Section = ({ title, count, children }: { title?: string; count?: number; children: ReactNode }) => (
  <section className="min-w-0 border-t border-line px-3 py-4 text-[13px]">
    {title && <h2 className={HEAD}>{title + (count === undefined ? '' : ' · ' + count)}</h2>}
    {children}
  </section>
)

const Report = ({ title, report }: { title: string; report?: PhoneReport }) =>
  report?.text ? (
    <Section title={title}>
      <Text>{report.text}</Text>
    </Section>
  ) : null

type Reread = { reading: boolean; again: () => void }

// An open ask with the controls its Your move row has; an action, which has no options, is answered from the row.
function OpenAsk({
  ask,
  issue,
  step,
  reading,
  again,
}: { ask: PhoneQuestion; issue: PhoneIssue; step?: string } & Reread) {
  const state = useActState()
  return (
    <div className="t-you mt-3 flex min-w-0 flex-col gap-2 rounded-lg border border-[var(--t)] px-3 py-2.5 text-[13px]">
      <p className="tone text-[12px]">asks you{step && ' · ' + step}</p>
      <Text>{ask.question}</Text>
      {ask.options.length > 0 ? (
        <IssueAsk ask={ask} issue={issue} s={state} reading={reading} again={again} />
      ) : (
        <p className="text-[11.5px] text-mute">Answer it from its row in Your move.</p>
      )}
    </div>
  )
}

// The answer as the user gave it: the option's label, then the typed text.
const answerOf = (a: PhoneQuestion) =>
  [a.options.find(o => o.key === a.answer_key)?.label ?? a.answer_key, a.answer_text].filter(Boolean).join(' · ')

const Asks = ({ asks }: { asks: PhoneQuestion[] }) => (
  <Section title="Asks" count={asks.length}>
    <ul className="flex flex-col gap-4">
      {asks.map(a => (
        <li key={a.id} className="min-w-0">
          <Text>{a.question}</Text>
          <div className="mt-1.5 border-l-2 border-line pl-3 break-words text-mute">
            {answerOf(a) || 'closed unanswered'} · <Age epoch={a.answered ?? a.at} className="text-[11px] text-faint" />
          </div>
        </li>
      ))}
    </ul>
  </Section>
)

const SHOTS = 6
const KINDS = [
  { kind: 'mockup', title: 'Mockup' },
  { kind: 'shot', title: 'Shots' },
]

function ShotGroup({ id, shots, title }: { id: number; shots: PhoneShot[]; title: string }) {
  const [all, setAll] = useState(false)
  const hidden = all ? 0 : shots.length - SHOTS
  return (
    <div className="pb-2">
      <h3 className="pb-2 text-mute">
        {title} · {shots.length}
      </h3>
      <ShotGrid id={id} shots={shots} max={all ? undefined : SHOTS} />
      {hidden > 0 && (
        <button type="button" className={MORE} onClick={() => setAll(true)}>
          Show {hidden} more
        </button>
      )}
    </div>
  )
}

const Shots = ({ id, shots }: { id: number; shots: PhoneShot[] }) => (
  <Section title="Shots and mockups" count={shots.length}>
    {KINDS.map(({ kind, title }) => {
      const some = shots.filter(s => s.kind === kind)
      return some.length > 0 && <ShotGroup key={kind} id={id} shots={some} title={title} />
    })}
  </Section>
)

const STEPS = 8
const STEP_TONE: Record<string, Tone> = {
  findings: 'claude',
  question: 'you',
  open: 'you',
  failed: 'fail',
  blocked: 'fail',
  lost: 'fail',
  stopped: 'idle',
  skipped: 'idle',
}

// The last `max` of a list and the button over them that opens the rest; a single hidden row is shown instead.
function useLatest<T>(list: T[], max: number): [T[], ReactNode] {
  const [all, setAll] = useState(false)
  const hidden = list.length - max
  if (all || hidden < 2) return [list, null]
  return [
    list.slice(-max),
    <button key="earlier" type="button" className={MORE} onClick={() => setAll(true)}>
      Earlier {hidden}
    </button>,
  ]
}

function Steps({ steps }: { steps: PhoneStep[] }) {
  const [shown, earlier] = useLatest(steps, STEPS)
  return (
    <Section title="Steps" count={steps.length}>
      {earlier}
      <ul className="flex flex-col gap-2">
        {shown.map(s => (
          <li key={s.id} className="flex min-w-0 items-baseline gap-2">
            <span className="min-w-0 break-words">{s.step + (s.round > 1 ? ' ' + s.round : '')}</span>
            <span className="flex-none text-[12px] text-mute">
              <StateText
                text={s.ended ? s.result : 'running'}
                tone={s.ended ? (STEP_TONE[s.result ?? ''] ?? 'done') : 'work'}
              />
            </span>
            {!!s.ended && <span className="flex-none text-[12px] text-mute">{span(s.ended - s.started)}</span>}
            <Age epoch={s.ended || s.started} className="ml-auto flex-none text-[11px] text-faint" />
          </li>
        ))}
      </ul>
    </Section>
  )
}

const COMMENTS = 10

function Conversation({ issue }: { issue: PhoneIssue }) {
  const areas = useBoard()?.areas
  const [shown, earlier] = useLatest(issue.comments, COMMENTS)
  return (
    <Section title="Conversation" count={issue.comments.length}>
      {earlier}
      <ul className="flex flex-col gap-4">
        {shown.map(c => (
          <li key={c.id} className="min-w-0">
            <p className="text-[12px] text-mute">
              {authorName(c.author, areas) + (c.from_phone ? ' · ' + FROM_PHONE : '')} ·{' '}
              <Age epoch={c.at} className="text-faint" />
            </p>
            <Text>{c.body}</Text>
          </li>
        ))}
      </ul>
    </Section>
  )
}

function Head({ issue, row, ...reread }: { issue: PhoneIssue; row?: IssueRow } & Reread) {
  const open = issue.asks.filter(a => !a.answered)
  const stepOf = (a?: PhoneQuestion) => issue.steps.find(s => s.id === a?.step)?.step
  const state = row ? stateWord(row) : { text: issue.wait || issue.state, tone: 'idle' as const }
  const step = row && inWork(row) ? stepText(row) : (issue.step ?? stepOf(open[0]))
  return (
    <div className="min-w-0 px-3 py-4">
      <h1 className="pb-1 text-[15px] leading-snug font-semibold break-words">{issue.title}</h1>
      <Meta
        items={[
          <StateText key="state" text={state.text} tone={state.tone} />,
          step,
          issue.category,
          issue.size,
          issue.from_phone && FROM_PHONE,
          <Age key="at" epoch={issue.created} className="text-[11px] text-faint" />,
        ]}
      />
      {open.map(a => (
        <OpenAsk key={a.id} ask={a} issue={issue} step={stepOf(a)} {...reread} />
      ))}
    </div>
  )
}

function Loaded({ issue, row, draft, ...reread }: { issue: PhoneIssue; row?: IssueRow; draft: DraftState } & Reread) {
  const answered = issue.asks.filter(a => a.answered)
  return (
    <>
      <Head issue={issue} row={row} {...reread} />
      {issue.body && (
        <Section>
          <Text>{issue.body}</Text>
        </Section>
      )}
      {issue.done_when.length > 0 && (
        <Section title="Done when" count={issue.done_when.length}>
          <ul className="list-disc pl-5">
            {issue.done_when.map(line => (
              <li key={line} className="break-words">
                <Md issueLinks className="text-[13px]">
                  {line}
                </Md>
              </li>
            ))}
          </ul>
        </Section>
      )}
      <Report title="Triage" report={issue.triage} />
      <Report title="Groom" report={issue.groom} />
      {issue.shots.length > 0 && <Shots id={issue.id} shots={issue.shots} />}
      {issue.steps.length > 0 && <Steps steps={issue.steps} />}
      {answered.length > 0 && <Asks asks={answered} />}
      {issue.comments.length > 0 && <Conversation issue={issue} />}
      <CommentField id={issue.id} s={draft} />
    </>
  )
}

const Bars = ({ widths }: { widths: string[] }) => (
  <div className="flex flex-col gap-2.5 px-3 py-3">
    {widths.map(w => (
      <div key={w} className={clsx('h-3 rounded bg-hover', w)} />
    ))}
  </div>
)

const Loading = () => (
  <div role="status" aria-label="Loading the issue">
    <Bars widths={['w-[85%]', 'w-[40%]']} />
    <div className="border-t border-line">
      <Bars widths={['w-full', 'w-[92%]', 'w-[96%]', 'w-[60%]']} />
    </div>
  </div>
)

// The bar of a screen over the list; `back` names the tab Back returns to.
export function ScreenHead({ back, onBack, children }: { back: string; onBack: () => void; children: ReactNode }) {
  return (
    <header className="sticky top-0 z-10 flex min-h-11 items-center justify-between border-b border-line bg-bg pr-3 pl-1.5">
      <button
        type="button"
        className="flex min-h-11 cursor-pointer items-center gap-0.5 pr-3 text-[14px] text-accent"
        onClick={onBack}
      >
        <ChevronLeft aria-hidden className="size-4" />
        {back}
      </button>
      <span className="text-[12px] text-mute">{children}</span>
    </header>
  )
}

// An open issue over the whole screen; `draft` is the comment not sent yet.
export function IssueScreen({
  id,
  back,
  onBack,
  draft,
}: {
  id: number
  back: string
  onBack: () => void
  draft: DraftState
}) {
  const row = useBoard()?.steward.issues.find(i => i.id === id)
  const { issue, gone, error, reading, again } = usePhoneIssue(id, feedStamp(row?.flow))
  return (
    <div className="min-w-0">
      <ScreenHead back={back} onBack={onBack}>
        <span className="font-mono">#{id}</span>
      </ScreenHead>
      {error && <NotRead error={error} again={again} className="border-b border-line px-3 py-2" />}
      {gone && <Empty>This issue is closed or gone.</Empty>}
      {gone && draft.text.trim() && (
        <Section title="Your unsent comment">
          <p className="break-words whitespace-pre-wrap">{draft.text}</p>
        </Section>
      )}
      {issue && <Loaded issue={issue} row={row} draft={draft} reading={reading} again={again} />}
      {!issue && !gone && !error && <Loading />}
    </div>
  )
}
