import clsx from 'clsx'
import { ChevronRight } from 'lucide-react'
import { useState } from 'react'

import design from '../../../docs/ui/design.md?raw'
import { usePanel } from '../lib/route'
import { Md } from '../ui/chat'
import { Age } from '../ui/marks'
import { RecordLink, recordHref } from '../ui/record-link'
import { Section } from '../ui/section'
import { ShowMore, useShown } from '../ui/windowed-list'

import type { RuleCite } from '../api/tracker'

// A core rule is a `- `id`: text` bullet with its indented lines.
const RULES = [...design.matchAll(/^- `([a-z][a-z0-9-]*)`: (.*(?:\n {2}.*)*)/gm)].map(([, id, text]) => ({
  id,
  text: text.replace(/\n +/g, ' '),
}))

function Rule({ id, text, cite }: { id: string; text: string; cite?: RuleCite }) {
  const panel = usePanel()
  const [open, setOpen] = useState(false)
  const cites = cite?.cites ?? 0
  return (
    <li data-rule={id} className="min-w-0 border-t border-line first:border-t-0">
      <div className={clsx('flex min-w-0 items-baseline gap-2 text-[12.5px]', panel ? 'px-3 py-2' : 'px-4 py-2.5')}>
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
          className="flex min-w-0 flex-1 cursor-pointer items-baseline gap-2 text-left hover:text-accent"
        >
          <ChevronRight
            className={clsx('size-3.5 flex-none self-center text-faint transition-transform', open && 'rotate-90')}
          />
          <span className="min-w-0 truncate font-mono" title={id}>
            {id}
          </span>
          <span className="hidden min-w-0 flex-1 truncate text-mute @2xl:block">{text.replaceAll('`', '')}</span>
        </button>
        {cite && (
          <span className="flex flex-none items-baseline gap-2 text-[11.5px]">
            {!!cite.item && <RecordLink kind="issue" id={cite.item} href={recordHref('item', cite.item)} />}
            <a href={recordHref('event', cite.seq)} title="Last finding" className="hover:underline">
              <Age epoch={cite.last} className="text-[11px] text-faint" />
            </a>
          </span>
        )}
        <span
          className={clsx('w-6 flex-none text-right tabular-nums', !cites && 'text-mute')}
          title={`cited ${cites} times in 30 days`}
        >
          {cites}
        </span>
      </div>
      {open && <Md className={clsx('pb-2.5 text-[13px]', panel ? 'px-3' : 'px-4')}>{text}</Md>}
    </li>
  )
}

// The core design rules in document order, each with the design findings that cited it.
export function DesignRules({ cites }: { cites: RuleCite[] }) {
  const { shown, hidden, more } = useShown(RULES)
  return (
    <Section
      id="st-area-rule-cites"
      title="Rules"
      count={`${RULES.length} · cites in 30 days`}
      fixed
      className="max-w-[60rem]"
    >
      <ul className="flex flex-col">
        {shown.map(r => (
          <Rule key={r.id} id={r.id} text={r.text} cite={cites.find(c => c.rule === r.id)} />
        ))}
      </ul>
      <ShowMore hidden={hidden} onShow={more} />
    </Section>
  )
}
