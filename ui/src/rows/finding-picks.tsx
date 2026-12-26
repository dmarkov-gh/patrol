import clsx from 'clsx'

import { href } from '../lib/route'
import { SEVERITY_HINT, SEVERITY_TONE } from '../pages/review/findings'
import { Md } from '../ui/chat'
import { recordKey } from '../ui/desk'
import { useRecordRow } from '../ui/desk-keys'
import { Tag } from '../ui/marks'

import type { Finding } from '../api/contract'

export type Pick = 'fix' | 'accept'

const PICKS: [Pick, string, string][] = [
  ['fix', 'Fix', 't-fail'],
  ['accept', 'Accept', 't-done'],
]

const NOT_MET = 'not met: '
const NOT_CHECKED = 'not checked: '

const isNotMet = (f: Finding) => !f.path && f.text.startsWith(NOT_MET)
const isNotChecked = (f: Finding) => !f.path && f.text.startsWith(NOT_CHECKED)

export const fixable = (f: Finding) => !f.routed && !isNotChecked(f)

function whereOf(f: Finding) {
  if (f.path) return f.path + (f.line ? ':' + String(f.line) : '')
  if (isNotChecked(f)) return 'done-when not checked'
  return isNotMet(f) ? 'done-when not met' : ''
}

function tagOf(f: Finding) {
  if (isNotChecked(f)) return { tone: 'idle' as const, title: 'Nobody checked this done-when line', label: 'unchecked' }
  const severity = f.severity ?? ''
  return {
    tone: SEVERITY_TONE[severity] ?? 'idle',
    title: isNotMet(f) ? 'A done-when line the checks did not confirm' : SEVERITY_HINT[severity],
    label: f.severity ?? 'note',
  }
}

const LINK = 'flex-none text-12 text-accent hover:underline'

type RouteHref = (part: string) => string

function RouteLink({ f, routeHref }: { f: Finding; routeHref?: RouteHref }) {
  const to = f.routed ?? ''
  if (f.instruction)
    return (
      <a href={href('patrol', 'instructions') + '#instruction-' + String(f.instruction)} className={LINK}>
        instruction #{f.instruction}
      </a>
    )
  if (to.startsWith('#') && routeHref)
    return (
      <a href={routeHref(to.slice(1))} className={LINK}>
        part {to}
      </a>
    )
  return (
    <span className="min-w-0 truncate font-mono text-12 text-mute" title={to}>
      {to}
    </span>
  )
}

type Props = {
  findings: Finding[]
  picks: Partial<Record<number, Pick>>
  held: boolean
  onPick: (n: number, p: Pick) => void
  onFixAll?: () => void // shows 'Fix all' and makes each row a desk record row whose Enter turns its pick
  routeHref?: RouteHref // the page of a routed finding's part
  verb: 'Ship' | 'Land'
  readOnly?: boolean
  keyed?: boolean // 'Fix all' shows its key
}

function FindingRow({ f, n, ...p }: { f: Finding; n: number } & Omit<Props, 'findings'>) {
  const at = whereOf(f)
  const unchecked = isNotChecked(f)
  let text = f.text
  if (unchecked) text = text.slice(NOT_CHECKED.length)
  else if (isNotMet(f)) text = text.slice(NOT_MET.length)
  const tag = tagOf(f)
  const pick = p.picks[n]
  const turned: Pick = pick === 'fix' || unchecked ? 'accept' : 'fix'
  const turns = !!p.onFixAll && !p.readOnly && !f.routed
  const mark = useRecordRow({
    enter: () => !p.held && p.onPick(n, turned),
    label: unchecked ? 'accept' : 'fix / accept',
  })
  return (
    <li
      {...(turns ? mark : {})}
      className="flex min-w-0 flex-col gap-1 border-t border-line px-3 py-2 first:border-t-0"
    >
      <div className="flex min-w-0 items-center gap-2 phone:flex-wrap">
        <Tag tone={tag.tone} title={tag.title}>
          {tag.label}
        </Tag>
        <span className="min-w-0 flex-1 truncate font-mono text-12 text-mute phone:basis-full" title={at}>
          {at}
        </span>
        {f.routed && (
          <>
            <Tag tone="idle" title="No file of this part fixes it">
              routed
            </Tag>
            <RouteLink f={f} routeHref={p.routeHref} />
          </>
        )}
        {!f.routed && !p.readOnly && (
          <span role="group" aria-label={`Finding ${String(n + 1)}`} className="flex flex-none gap-1 phone:basis-full">
            {PICKS.filter(([k]) => !unchecked || k === 'accept').map(([k, label, tone]) => (
              <button
                key={k}
                type="button"
                aria-pressed={pick === k}
                aria-label={`${label} finding ${String(n + 1)}`}
                disabled={p.held}
                onClick={() => p.onPick(n, k)}
                className={clsx(
                  'h-6 cursor-pointer rounded-md px-2 text-12 disabled:cursor-default',
                  pick === k ? [tone, 'chip-t'] : 'text-mute enabled:hover:bg-hover enabled:hover:text-fg',
                )}
              >
                {label}
              </button>
            ))}
          </span>
        )}
      </div>
      <Md className="max-w-[60rem] text-12h break-words">{text}</Md>
      {unchecked && (
        <p className="text-12 text-mute">No clean design check covers this line. {p.verb} takes it unchecked.</p>
      )}
    </li>
  )
}

// The findings an ask puts to the user's fix or accept pick.
export function PickList({ findings, ...p }: Props) {
  if (findings.length === 0) return null
  return (
    <ul className="min-w-0 rounded-lg border border-line bg-panel">
      {p.onFixAll && (
        <li className="flex min-w-0 items-center justify-between gap-2 px-3 py-1.5">
          <span className="text-label tracking-wide text-mute uppercase">Findings</span>
          {!p.readOnly && findings.some(fixable) && (
            <button
              type="button"
              data-fix-all
              disabled={p.held}
              onClick={p.onFixAll}
              className="flex h-6 flex-none cursor-pointer items-center gap-1.5 rounded-md border border-line px-2 text-12 enabled:hover:bg-hover disabled:cursor-default disabled:text-mute phone:h-auto phone:min-h-[44px]"
            >
              Fix all
              {p.keyed && recordKey('f')}
            </button>
          )}
        </li>
      )}
      {findings.map((f, k) => (
        <FindingRow key={k} f={f} n={k} {...p} />
      ))}
    </ul>
  )
}
