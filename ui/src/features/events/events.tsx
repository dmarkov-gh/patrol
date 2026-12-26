import clsx from 'clsx'
import { PawPrint } from 'lucide-react'
import { useState } from 'react'

import {
  AgentList,
  isNoteCopy,
  ListDetail,
  members,
  Menu,
  PageHead,
  pageLabel,
  PickHint,
  pageRoute,
  RecordPane,
  usePanel,
  usePersistent,
  type ListDesk,
} from '../../sdk'
import { Timeline } from '../../sdk/patrol'

import type { Event } from '../../sdk'

const AGENT_KEY = 'activity:events:agent'
const POLL_MS = 10000

const FIELD =
  'inline-flex h-6 items-center rounded-md border border-line bg-panel px-2 text-12 text-fg placeholder:text-faint'

// `12` or `#12` is an item, `ABC-1` a task; blank applies no filter, null is no reference.
export function refFilter(text: string): { item?: number; task?: string } | null {
  const t = text.trim()
  if (!t) return {}
  const item = /^#?(\d+)$/.exec(t)
  if (item) return +item[1] > 0 ? { item: +item[1] } : null
  return /^[a-z][a-z0-9]*-\d+$/i.test(t) ? { task: t.toUpperCase() } : null
}

// The record an anchor names: a picked row's `event-SEQ`, or a linked MR's `mr-URL`.
function eventDetail(anchor: string, gone: boolean) {
  const m = /^(event)-(\d+)$|^(mr)-(.+)$/.exec(anchor)
  if (!m) return undefined
  const [table, id] = m[1] ? [m[1], m[2]] : [m[3], decodeURIComponent(m[4])]
  return <RecordPane key={anchor} table={table} id={id} gone={gone} aside={<PickHint />} />
}

type EventsPageProps = {
  events?: Event[] // these and `agent` let the UI kit draw fixtures
  agent?: string
  desk?: ListDesk // the list Patrol's desk draws in its record
}

// Every event of patrol under the family tabs, the agent and the item or task filters.
export function EventsPage({ events, agent: forced, desk }: EventsPageProps) {
  const panel = usePanel()
  const [saved, setAgent] = usePersistent<string>(AGENT_KEY, '')
  const roles = members().map(m => m.role)
  const picked = forced ?? saved
  const agent = forced !== undefined || roles.includes(picked) ? picked : ''
  const [text, setText] = useState('')
  const [applied, setApplied] = useState('')
  const ref = panel ? {} : refFilter(applied)
  const commit = () => setApplied(text)
  const filters = (
    <>
      <Menu
        align="start"
        title={agent ? `Agent: ${agent}` : 'Agent'}
        triggerClass={clsx(FIELD, 'gap-1.5', !agent && 'px-1.5')}
        trigger={
          <>
            <PawPrint className="size-3.5 flex-none text-mute" />
            {agent && <span className="max-w-24 truncate">{agent}</span>}
          </>
        }
        items={[]}
        panel={close => (
          <AgentList
            items={['', ...roles]}
            picked={agent}
            onPick={a => {
              setAgent(a === agent ? '' : a)
              close()
            }}
          />
        )}
      />
      {!panel && (
        <input
          type="text"
          aria-label="Item or task"
          aria-invalid={ref === null}
          placeholder="Item or task"
          value={text}
          onChange={e => setText(e.target.value)}
          onBlur={commit}
          data-page-search
          onKeyDown={e => {
            if (e.key === 'Enter') commit()
            // The rows are not found yet, so this ↓ only applies the filter.
            else if (e.code === 'ArrowDown' && !e.shiftKey && text !== applied) {
              e.preventDefault()
              commit()
            }
          }}
          className={clsx(FIELD, 'w-28', ref === null && 'border-fail')}
        />
      )}
    </>
  )
  const feed = {
    filter: { ...(agent && { agent }), ...ref },
    hide: isNoteCopy,
    families: 'activity:events:family',
    refresh: POLL_MS,
    filters,
    fixed: events,
  }
  if (desk)
    return (
      <Timeline
        {...feed}
        end={desk.end}
        frame={list => (
          <ListDetail detail={eventDetail} desk={desk} route={pageRoute('events')}>
            {list}
          </ListDetail>
        )}
      />
    )
  return (
    <div id="patrol-events" className="flex min-w-0 flex-col">
      <PageHead title={pageLabel('events')} />
      <ListDetail detail={eventDetail}>
        <div className={clsx('flex flex-col', !panel && 'card overflow-hidden')}>
          <Timeline {...feed} />
        </div>
      </ListDetail>
    </div>
  )
}
