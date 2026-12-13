import {
  Age,
  Author,
  closed,
  first,
  stageRun,
  stateLabel,
  stateTone,
  stepText,
  ToneText,
  useSteward,
  Who,
} from '../../sdk'

import type { IssueRow } from '../../sdk'

const kTok = (n: number) => (n >= 1000 ? `${Math.round(n / 1000)}k` : String(n))

const causeOf = (i: IssueRow) => i.flow?.cause || undefined

const waitOf = (i: IssueRow) =>
  i.flow?.held || i.flow?.wait || (i.flow?.slot_wait ? 'waits for a slot' : '') || stepText(i)

// The state word with what the issue waits for.
function StateWait({ i }: { i: IssueRow }) {
  const c = useSteward()
  const wait = waitOf(i)
  const label = stateLabel(i, c)
  if (wait.startsWith(label + ' ')) return <ToneText tone={stateTone(i)}>{wait}</ToneText>
  return (
    <>
      <ToneText tone={stateTone(i)}>{label}</ToneText>
      {wait && wait !== label && <span>· {wait}</span>}
    </>
  )
}

// The groom's cause, links and cost of an issue.
function IssueDetail({ i }: { i: IssueRow }) {
  const st = i.flow?.stats
  const cause = causeOf(i)
  const deps = i.flow?.after ?? []
  return (
    <>
      {!closed(i) && cause && (
        <span className="line-clamp-3 leading-snug text-fg/90">
          <span className="text-mute">Cause </span>
          {cause}
        </span>
      )}
      {deps.length > 0 && <span className="text-mute">after {deps.map(d => '#' + d).join(', ')}</span>}
      {st && st.tokens > 0 && (
        <span className="text-mute tabular-nums">
          {kTok(st.tokens)} tok · {st.minutes}m · {st.rounds} round{st.rounds === 1 ? '' : 's'}
        </span>
      )}
    </>
  )
}

// What a Board row has no room for: the whole title, author, kind, age, why it waits, the groom's cause, links, cost
// and the request as it was filed.
export function IssuePeek({ i }: { i: IssueRow }) {
  const done = closed(i)
  const outcome = (i.result_plain || i.result || i.closed || '').trim()
  const request = (i.flow?.body || i.text.split('\n').slice(1).join('\n')).trim() || i.text
  return (
    <span className="flex flex-col gap-2 text-left">
      <span className="text-[13px] leading-snug font-medium text-fg">{first(i.text)}</span>
      <span className="flex flex-wrap gap-x-1 text-mute">
        <StateWait i={i} />
        <span>·</span>
        <Author who={i.source} />
        <span>· {i.category}</span>
        {i.size && <span>· {i.size}</span>}
        <span>·</span>
        <Age epoch={i.closed_at ?? i.at} />
      </span>
      {done && outcome && (
        <span className="line-clamp-5 leading-snug whitespace-pre-line text-fg/90">
          <span className="text-mute">Result </span>
          {outcome}
        </span>
      )}
      <IssueDetail i={i} />
      {!done && request && (
        <span className="line-clamp-4 border-t border-line pt-2 leading-snug whitespace-pre-line text-mute">
          <span className="text-fg">
            <Author who={i.source} />:
          </span>{' '}
          {request}
        </span>
      )}
    </span>
  )
}

const SKIP_WHY: Record<string, string> = {
  mockup: "no mockup in this issue's route",
  review: "review is off in this issue's route",
  design: "no design check in this issue's route",
}

const outcomeOf = (live: boolean, failed?: boolean) => {
  if (live) return { word: 'running', tone: 'text-work' }
  return failed ? { word: 'failed', tone: 'text-fail' } : { word: 'done', tone: 'text-done' }
}

// A stage's hover card: what its last run did and cost, why the route skips it, or that it has not run yet.
export function StepPeek({
  i,
  st,
  n,
  at,
  skipped,
}: {
  i: IssueRow
  st: string
  n: number
  at: number
  skipped: boolean
}) {
  const run = stageRun(i, st)
  const head = (word: string, tone = 'text-mute') => (
    <span className="flex items-baseline gap-1.5">
      <span className="text-[13px] font-medium text-fg">{st}</span>
      <span className={tone}>{word}</span>
    </span>
  )
  if (skipped)
    return (
      <span className="flex flex-col gap-1.5 text-left">
        {head('skipped')}
        <span className="text-mute">{SKIP_WHY[st] ?? 'the route leaves it out'}</span>
      </span>
    )
  if (!run && st === 'land' && i.state === 'landed')
    return (
      <span className="flex flex-col gap-1.5 text-left">
        {head('landed', 'text-done')}
        {i.note && <span className="font-mono text-mute">{i.note.slice(0, 8)}</span>}
      </span>
    )
  if (!run && n === at && i.flow?.preparing)
    return (
      <span className="flex flex-col gap-1.5 text-left">
        {head('preparing')}
        <span className="text-mute">{i.flow.wait}</span>
      </span>
    )
  if (!run)
    return (
      <span className="flex flex-col gap-1.5 text-left">
        {head(n < at ? 'passed' : 'not started')}
        <span className="text-mute">
          {n < at ? 'nothing ran here this attempt' : 'starts after the stages before it'}
        </span>
      </span>
    )
  const last = run.last
  const { word, tone } = outcomeOf(!last.ended, run.failed)
  const [status, ...said] = run.tip.split('\n\n')
  const now = n === at
  const round = (run.round ?? 1) > 1 ? ` · round ${run.round}` : ''
  const echo = status === `${st}${round} · ${word}`
  return (
    <span className="flex flex-col gap-1.5 text-left">
      {head(word + round, tone)}
      <span className="flex items-center gap-1.5 text-mute">
        <Who who={last.role} model={last.model} head />
        {[
          last.role,
          last.model,
          last.tokens ? `${Math.round(last.tokens / 1000)}k tok` : '',
          last.minutes ? `${last.minutes}m` : '',
        ]
          .filter(Boolean)
          .join(' · ')}
        {now && !last.ended && (
          <span>
            · started <Age epoch={last.started} />
          </span>
        )}
      </span>
      {!(now && echo) && <span className="whitespace-pre-line text-mute">{status}</span>}
      {said.length > 0 && (
        <span className="line-clamp-4 border-t border-line pt-1.5 leading-snug whitespace-pre-line text-fg/90">
          {said.join('\n\n')}
        </span>
      )}
      {now && (
        <span className="flex flex-col gap-2 border-t border-line pt-2">
          <span className="text-[13px] leading-snug font-medium text-fg">{first(i.text)}</span>
          <span className="flex flex-wrap gap-x-1 text-mute">
            <StateWait i={i} />
          </span>
          <IssueDetail i={i} />
        </span>
      )}
    </span>
  )
}
