import clsx from 'clsx'

import { usePanel } from '../lib/route'
import { Age } from '../ui/marks'
import { memberHref } from './patrol/feature-pages'

import type { AreaWait } from '../api/web'

// The Queue tab: the agent's waiting deliveries in the order the dispatcher takes them, each linking to its record.
export function MemberQueue({ agent, wait }: { agent: string; wait: AreaWait }) {
  const panel = usePanel()
  return (
    <div id="st-area-queue" className={clsx('max-w-[60rem]', !panel && 'card overflow-hidden')}>
      {wait.reason && <p className="border-b border-line px-3 py-1.5 text-[11.5px] text-mute">{wait.reason}</p>}
      <ul className="flex flex-col">
        {(wait.queue ?? []).map(r => (
          <li key={r.kind + r.id} className="border-t border-line first:border-t-0">
            <a
              href={memberHref(agent) + '#' + r.anchor}
              className="flex min-w-0 flex-col px-3 py-1.5 text-[12.5px] hover:bg-hover/70"
            >
              <span className="flex min-w-0 items-baseline gap-2">
                <span className="flex-none text-faint">{r.kind}</span>
                <span className="min-w-0 truncate">{r.text}</span>
              </span>
              <span className="flex min-w-0 items-baseline gap-2 text-[11px] text-faint">
                <span className="flex-none font-mono">#{r.id}</span>
                {r.author && <span className="min-w-0 truncate">{r.author}</span>}
                {!!r.at && <Age epoch={r.at} className="ml-auto flex-none" />}
              </span>
            </a>
          </li>
        ))}
      </ul>
    </div>
  )
}
