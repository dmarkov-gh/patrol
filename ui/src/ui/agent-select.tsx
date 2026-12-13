import clsx from 'clsx'
import { Check } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'

import { MultiSelect } from '../pages/instructions/multi-select'
import { memberFeatures } from '../pages/patrol/feature-map'
import { memberOf } from '../lib/roster'
import { useBoard } from '../lib/store'
import { Critter } from '../scene/critter'

import type { FeatureRow } from '../api/web'

// An agent on one line: critter, nick (else the id) and, with `id`, the id in faint text beside a nick.
export function AgentLabel({ agent, id }: { agent: string; id?: boolean }) {
  const m = memberOf(agent)
  const nick = m?.nick && m.nick !== agent ? m.nick : ''
  return (
    <span className="flex min-w-0 items-center gap-1.5 text-[12.5px]">
      <Critter kind={m?.kind ?? ''} name={agent} mood="rest" size={16} />
      {nick || agent}
      {id && nick && <span className="truncate text-faint">{agent}</span>}
    </span>
  )
}

// What a search matches: the id, the nick, the roles and the names of the features the agent works in.
export const agentText = (agent: string, features: FeatureRow[]) =>
  [
    agent,
    memberOf(agent)?.nick,
    ...(memberOf(agent)?.roles ?? []),
    ...memberFeatures(agent, features).map(x => x.f.name),
  ]
    .filter(Boolean)
    .join(' ')

const useFeatures = () => useBoard()?.features ?? []

// Picked agents as chips, the rest narrowed by what is typed. `onPick` toggles one agent and is called twice in one
// event when `single` replaces the picked one.
export function AgentSelect({
  items,
  picked,
  onPick,
  placeholder,
  single,
  first,
}: {
  items: string[]
  picked: string[]
  onPick: (a: string) => void
  placeholder: string
  single?: boolean
  first?: string
}) {
  const features = useFeatures()
  const pick = (a: string) => {
    if (single && picked.length && !picked.includes(a)) onPick(picked[0])
    onPick(a)
  }
  return (
    <MultiSelect
      items={items}
      picked={picked}
      onPick={pick}
      placeholder={placeholder}
      text={a => agentText(a, features)}
      chip={a => <AgentLabel agent={a} />}
      render={a => <AgentLabel agent={a} id />}
      first={first}
    />
  )
}

// A search input over the agents, the chosen one checked; `''` is the choice of none and reads `empty`.
export function AgentList({
  items,
  picked,
  onPick,
  empty = 'all',
}: {
  items: string[]
  picked: string
  onPick: (a: string) => void
  empty?: string
}) {
  const features = useFeatures()
  const [q, setQ] = useState('')
  const input = useRef<HTMLInputElement>(null)
  // A Menu focuses its content after mount; the timer runs after that.
  useEffect(() => {
    const t = setTimeout(() => input.current?.focus())
    return () => clearTimeout(t)
  }, [])
  const needle = q.trim().toLowerCase()
  const shown = items.filter(a => !needle || agentText(a, features).toLowerCase().includes(needle))
  return (
    <div className="flex w-64 flex-col gap-1">
      <input
        ref={input}
        value={q}
        onChange={e => setQ(e.target.value)}
        onKeyDown={e => e.stopPropagation()}
        placeholder="Search agents"
        aria-label="Search agents"
        className="h-7 rounded-md border border-line bg-raised px-2 text-[12.5px] outline-none placeholder:text-faint"
      />
      <div className="flex max-h-64 flex-col overflow-y-auto">
        {shown.map(a => (
          <button
            key={a}
            type="button"
            role="menuitemradio"
            aria-checked={a === picked}
            onClick={() => onPick(a)}
            className="flex h-7 flex-none cursor-pointer items-center gap-2 rounded-md px-1.5 text-left hover:bg-hover"
          >
            <Check className={clsx('size-3.5 flex-none', a !== picked && 'invisible')} />
            {a ? <AgentLabel agent={a} id /> : <span className="text-[12.5px]">{empty}</span>}
          </button>
        ))}
        {shown.length === 0 && <div className="px-1.5 py-1 text-[12px] text-faint">No agent matches.</div>}
      </div>
    </div>
  )
}
