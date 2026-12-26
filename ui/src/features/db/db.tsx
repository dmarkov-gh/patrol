import type { ComponentType, ReactNode } from 'react'

import {
  Age,
  Cmd,
  Critter,
  Dot,
  Empty,
  fixtureState,
  fullDate,
  href,
  memberOf,
  Meta,
  pageRoute,
  plural,
  recordHref,
  recordKey,
  RowFrame,
  runTime,
  ShowMore,
  TaskKey,
  ToneText,
  Until,
  usePageClock,
  usePanel,
  useShown,
} from '../../sdk'

import type { OpenView, QueriesView, QueryView, TargetView, Tone } from '../../sdk'

const SHOWN = 5
const OPEN_SHOWN = 10
const STATUS_TONE: Record<string, Tone | undefined> = {
  running: 'work',
  ok: 'done',
  error: 'fail',
  timeout: 'fail',
  refused: 'fail',
}
// Above the row's own link, which covers the row.
const LINK = 'relative z-10 text-accent hover:underline'

type BlockProps = { title: string; count?: number; right?: ReactNode; children: ReactNode }

function toneOf(t: TargetView): Tone {
  if (t.running) return 'work'
  return STATUS_TONE[t.status ?? ''] ?? 'idle'
}

function stateOf(t: TargetView): ReactNode {
  if (t.running) return `${t.running} running`
  if (!t.status) return 'no queries'
  return (
    <>
      {t.status} · <Age epoch={t.at ?? 0} />
    </>
  )
}

function Target({ t }: { t: TargetView }) {
  const tone = toneOf(t)
  return (
    <span className="inline-flex min-h-7 max-w-full items-center gap-1.5 rounded-lg border border-line bg-raised px-2 text-12">
      <Dot tone={tone} />
      <span className="truncate font-mono">{t.name}</span>
      <span className="text-mute">{t.way}</span>
      <ToneText tone={tone === 'idle' ? undefined : tone}>{stateOf(t)}</ToneText>
    </span>
  )
}

const Who = ({ who }: { who: string }) => <Critter kind={memberOf(who)?.kind ?? who} name={who} mood="waits" head />

const sessionOf = ({ session, who }: { session?: string; who: string }): ReactNode =>
  session ? (
    <a key="session" href={recordHref('session', session)} className={LINK}>
      {session}
    </a>
  ) : (
    who
  )

function Kept({ o }: { o: OpenView }) {
  const panel = usePanel()
  const now = usePageClock()
  return (
    <RowFrame
      head
      lead={<Who who={o.who} />}
      className="group"
      title={<span className="font-mono">{o.target}</span>}
      end={
        <span data-press="w">
          <Cmd
            cmd="db-close"
            args={{ id: o.id }}
            label="Close"
            title={`Close the access to ${o.target}`}
            cue={!panel && <span className="hidden group-focus-within:inline">{recordKey('w')}</span>}
            track={false}
          />
        </span>
      }
    >
      <Meta
        items={[
          sessionOf(o),
          <span key="until">
            closes in {o.until - now < 60 ? <span title={fullDate(o.until)}>{'<1m'}</span> : <Until epoch={o.until} />}
          </span>,
        ]}
      />
    </RowFrame>
  )
}

function facts(q: QueryView): ReactNode[] {
  const running = q.status === 'running'
  return [
    running && (
      <ToneText key="running" tone="work">
        running
      </ToneText>
    ),
    sessionOf(q),
    q.task && <TaskKey key="task" k={q.task} />,
    !!q.call && (
      <a key="call" href={recordHref('call', q.call)} className={LINK}>
        call {q.call}
      </a>
    ),
    !running && `wait ${runTime(q.wait)}`,
    !running && `run ${runTime(q.run)}`,
    q.status === 'ok' && plural(q.rows, 'row'),
    <Age key="age" epoch={q.at} className="text-faint" />,
  ]
}

function Query({ q }: { q: QueryView }) {
  const panel = usePanel()
  const running = q.status === 'running'
  return (
    <RowFrame
      head
      lead={<Who who={q.who} />}
      to={recordHref('db_query', q.id)}
      hint="open query"
      className="group"
      title={
        <>
          <span className="font-mono">{q.target}</span> <span className="font-normal text-mute">query {q.id}</span>
        </>
      }
      end={
        running ? (
          <span data-press="s">
            <Cmd
              cmd="db-cancel"
              args={{ id: q.id }}
              label="Stop"
              title={`Stop query ${q.id}`}
              confirm={`Stop query ${q.id} on ${q.target}?`}
              cue={!panel && <span className="hidden group-focus-within:inline">{recordKey('s')}</span>}
              track={false}
            />
          </span>
        ) : (
          <ToneText tone={STATUS_TONE[q.status]}>
            <span className="text-12">{q.status}</span>
          </ToneText>
        )
      }
    >
      <Meta items={facts(q)} />
    </RowFrame>
  )
}

/** The db feature's blocks: its targets, the access kept open with Close, the running queries with Stop and the last ones; `Block` is the page's. */
export function DbBlocks({ view, Block }: { view: QueriesView; Block: ComponentType<BlockProps> }) {
  const shown: Partial<QueriesView> = fixtureState() === 'empty' ? {} : view
  const running = shown.running ?? []
  const last = shown.last ?? []
  const targets = shown.targets ?? []
  const now = usePageClock()
  const open = (shown.open ?? []).filter(o => o.until > now)
  const win = useShown(last, undefined, SHOWN)
  const kept = useShown(open, undefined, OPEN_SHOWN)
  return (
    <>
      <Block title="Targets" count={targets.length}>
        {targets.length ? (
          <div className="flex flex-wrap gap-2 px-3 py-2">
            {targets.map(t => (
              <Target key={t.name} t={t} />
            ))}
          </div>
        ) : (
          <Empty compact>No target configured.</Empty>
        )}
      </Block>
      <Block title="Kept open" count={open.length}>
        <div>
          {kept.shown.map(o => (
            <Kept key={o.id} o={o} />
          ))}
        </div>
        {!open.length && <Empty compact>Nothing kept open.</Empty>}
        <ShowMore hidden={kept.hidden} onShow={kept.more} />
      </Block>
      <Block title="Running" count={running.length}>
        <div>
          {running.map(q => (
            <Query key={q.id} q={q} />
          ))}
        </div>
        {!running.length && <Empty compact>Nothing running.</Empty>}
      </Block>
      <Block
        title="Queries"
        right={
          <a
            href={href(...pageRoute('calls', 'kind=database'))}
            className="-my-1.5 inline-flex min-h-6 items-center text-accent hover:underline"
          >
            All in Calls
          </a>
        }
      >
        <div>
          {win.shown.map(q => (
            <Query key={q.id} q={q} />
          ))}
        </div>
        {!last.length && <Empty compact>No queries yet.</Empty>}
        <ShowMore hidden={win.hidden} onShow={win.more} />
      </Block>
    </>
  )
}
