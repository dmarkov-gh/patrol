import { run } from '../../lib/api'
import { refName, taskState } from '../../lib/board'
import { releaseState, stepTone } from '../../lib/release'
import { href } from '../../lib/route'
import { useBoard } from '../../lib/store'
import { chatActions } from '../../rows/items'
import { mrState, mrTitle } from '../../rows/mr-row'
import { ActBar, ToneText } from '../../rows/parts'
import { rolloutState } from '../../rows/rollout-row'
import { EpicRefLink } from '../../rows/task-row'
import { Dot } from '../../ui/marks'
import { WRow } from '../../ui/widget'

import type { ChatRow, MRRow, ReleaseRow, RolloutRow, TaskRow } from '../../lib/types'

const itemTo = (key: string | undefined, url: string) => (key ? href('task', key) : url)

export function taskRow(t: TaskRow) {
  const state = taskState(t)
  const right = state && <ToneText tone={state.tone}>{state.text}</ToneText>
  if (!t.in_epic)
    return (
      <WRow
        key={t.key}
        to={href('task', t.key)}
        tone={t.tone}
        refText={t.key}
        title={t.summary}
        tip={t.line}
        right={right}
      />
    )
  // A taller WRow with the epic under the title, a link of its own above the row's hit area.
  return (
    <div
      key={t.key}
      className="relative flex min-h-[47px] w-full min-w-0 flex-none items-center gap-2 px-3 py-1 text-12h transition-colors hover:bg-hover motion-reduce:transition-none"
    >
      <span className="flex size-4 flex-none items-center justify-center">
        <Dot tone={t.tone} />
      </span>
      <span className="flex-none font-mono text-meta text-mute">{t.key}</span>
      <div className="min-w-0 flex-1">
        <a
          data-list-row
          href={href('task', t.key)}
          title={t.line}
          className="block truncate after:absolute after:inset-0"
        >
          {t.summary}
        </a>
        <EpicRefLink e={t.in_epic} />
      </div>
      {right && <span className="flex-none text-meta whitespace-nowrap">{right}</span>}
    </div>
  )
}

export const mrRow = (m: MRRow) => (
  <WRow
    key={m.url}
    to={itemTo(m.key, m.url)}
    tone={m.tone}
    refText={refName(m.name)}
    title={mrTitle(m)}
    tip={m.title}
    right={<ToneText tone={m.tone}>{mrState(m)}</ToneText>}
  />
)

export const releaseRow = (r: ReleaseRow) => (
  <WRow
    key={r.url}
    to={itemTo(r.key, r.url)}
    tone={stepTone(r.prod) ?? stepTone(r.stage) ?? 'idle'}
    refText={refName(r.name) + ' · ' + r.tag}
    title={r.title}
    tip={r.title}
    right={<ToneText tone={r.tone}>{releaseState(r)}</ToneText>}
  />
)

export const rolloutRow = (r: RolloutRow) => (
  <WRow
    key={'ro' + r.id}
    to={itemTo(r.key, href('tasks'))}
    tone={r.tone}
    refText={r.env}
    title={r.service + ' ' + r.ref}
    right={<ToneText tone={r.tone}>{rolloutState(r)}</ToneText>}
  />
)

export function ChatWRow({ s }: { s: ChatRow }) {
  const busy = useBoard()?.sessions.find(x => x.name === s.name)?.busy
  const act = s.act && s.act.state !== 'done' ? s.act : undefined
  let state = <ToneText tone="work">running</ToneText>
  if (s.parked) state = <ToneText tone="idle">parked</ToneText>
  if (act)
    state = (
      <ToneText tone={act.state === 'failed' ? 'fail' : 'work'}>
        {act.cmd} {act.state}
      </ToneText>
    )
  return (
    <WRow
      onOpen={s.parked ? undefined : () => void run('focus', { name: s.name })}
      lead={<Dot tone={s.parked ? 'idle' : 'work'} pulse={!s.parked && busy} />}
      refText={s.name}
      title={s.title}
      tip={act?.error ? `${s.title}\n\n${act.error}` : s.title}
      right={state}
      acts={<ActBar acts={chatActions(s)} />}
    />
  )
}
