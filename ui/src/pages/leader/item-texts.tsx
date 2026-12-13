import clsx from 'clsx'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { Fragment, useEffect, useState, type ReactNode } from 'react'

import { getItemDocs } from '../../lib/api'
import { errorText } from '../../lib/error'
import { href, useAnchor, useRoute } from '../../lib/route'
import { HEAD_SLOT } from '../../scene/critter'
import { Md } from '../../ui/chat'
import { Age } from '../../ui/marks'

import type { Plan } from '../../api/contract'
import type { DocVersion, Groom, GroomChange, PartSpec } from '../../api/tracker'

type TextKind =
  'filed' | 'groom' | 'result' | 'spec' | 'plan' | 'draft' | 'mr' | 'description' | 'summary' | 'posted' | 'verdict'

const DONE_KINDS: TextKind[] = ['result', 'posted', 'verdict']

const PREFIX = 'text-'

// The id of a text's block on the page, and the anchor a link to it names.
export const textAnchor = (kind: TextKind, version?: number) => PREFIX + kind + (version ? '-v' + version : '')

// The versions of an item's document of `kind`, read again when `rev` changes; a blank `rev` says there is none.
export function useItemDocs(id: number, kind: string, rev: string): { docs?: DocVersion[]; err?: string } {
  const [got, setGot] = useState<{ id: number; kind: string; rev: string; docs?: DocVersion[]; err?: string } | null>(
    null,
  )
  useEffect(() => {
    if (!rev) return
    const ctrl = new AbortController()
    getItemDocs(id, kind, ctrl.signal)
      .then(docs => setGot({ id, kind, rev, docs }))
      .catch((e: unknown) => !ctrl.signal.aborted && setGot({ id, kind, rev, err: errorText(e) }))
    return () => ctrl.abort()
  }, [id, kind, rev])
  if (!rev) return { docs: [] }
  return got?.id === id && got.kind === kind ? { docs: got.docs, err: got.err } : {}
}

// One text of an item as a banter row at its time. `folded` starts it closed behind a toggle; an anchor on it opens it.
export function TextBlock({
  kind,
  version,
  slot,
  who,
  label,
  meta,
  at,
  folded,
  panel,
  children,
}: {
  kind: TextKind
  version?: number
  slot: ReactNode
  who?: ReactNode
  label: string
  meta?: ReactNode
  at: number
  folded?: boolean
  panel?: boolean
  children: ReactNode
}) {
  const anchor = textAnchor(kind, version)
  const [kept, setOpen] = useState(!folded)
  if (useAnchor() === anchor && !kept) setOpen(true)
  const open = !folded || kept
  const Chevron = open ? ChevronDown : ChevronRight
  return (
    <li
      id={anchor}
      className={clsx(
        'flex items-start rounded-md transition-colors data-[flash]:bg-accent/10 motion-reduce:transition-none',
        panel ? 'gap-2' : 'gap-x-3',
      )}
    >
      <span style={HEAD_SLOT} className="flex flex-none items-center justify-center">
        {folded ? (
          <button
            type="button"
            aria-expanded={open}
            aria-label={(open ? 'Hide ' : 'Show ') + label}
            onClick={() => setOpen(!open)}
            className="flex cursor-pointer items-center justify-center rounded text-mute hover:text-fg focus-visible:outline-2 focus-visible:outline-accent"
          >
            <Chevron className="size-3.5" aria-hidden />
          </button>
        ) : (
          slot
        )}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <div className="min-h-4 text-[12px] leading-4">
          {who && <span className="mr-2 font-medium">{who}</span>}
          <span
            className={clsx(
              who
                ? 'text-[11px] tracking-wide text-mute uppercase'
                : clsx('font-medium', DONE_KINDS.includes(kind) ? 'text-done' : 'text-accent'),
            )}
          >
            {label}
          </span>
          {meta && <span className="ml-2 text-[11px] tracking-wide text-mute uppercase">{meta}</span>}
          {at ? <Age epoch={at} className="ml-2 text-[11px] text-faint" /> : null}
        </div>
        {open && children}
      </div>
    </li>
  )
}

// A groom as markdown: its cause, the fix per path and the lines it is done when.
export function GroomBody({ groom }: { groom: Groom }) {
  const fix = groom.fix.map(f => `- \`${f.path}\`: ${f.change}`).join('\n')
  const done = groom.done_when.map(d => `- ${d}`).join('\n')
  return (
    <Md issueLinks className="max-w-[60rem] text-[12.5px]">
      {`**Cause** ${groom.cause}\n\n**Fix**\n${fix}\n\n**Done when**\n${done}`}
    </Md>
  )
}

const bullets = (list: string[]) => list.map(x => `- ${x}`).join('\n')

// The checks a spec asks of the devkube; a spec stored before the rename names them dev_env.
const testChecks = (spec: PartSpec): string[] => {
  const stored: unknown = 'dev_env' in spec ? spec.dev_env : undefined
  if (spec.test) return spec.test
  return Array.isArray(stored) ? stored.filter((x): x is string => typeof x === 'string') : []
}

// A part's spec as markdown: its items, the done-when lines and the checks it asks of the devkube.
export function SpecBody({ spec }: { spec: PartSpec }) {
  const done = spec.done_when ?? []
  const test = testChecks(spec)
  const text = [
    bullets(spec.items),
    done.length > 0 && `**Done when**\n${bullets(done)}`,
    test.length > 0 && `**Test**\n${bullets(test)}`,
  ]
    .filter(Boolean)
    .join('\n\n')
  return <Md className="max-w-[60rem] text-[12.5px]">{text}</Md>
}

// A plan as markdown: its cause, the fix per path, the tests or why none, and what it leaves out.
export function PlanBody({ plan }: { plan: Plan }) {
  const fix = plan.files.map(f => `- \`${f.path}\`: ${f.change}`).join('\n')
  const tests = bullets((plan.tests ?? []).map(t => `${t.name}: ${t.covers}`))
  const not = bullets(plan.not_doing ?? [])
  const text = [
    `**Cause** ${plan.cause}`,
    `**Fix**\n${fix}`,
    tests && `**Tests**\n${tests}`,
    plan.no_tests && `**No tests** ${plan.no_tests}`,
    not && `**Not doing**\n${not}`,
  ]
    .filter(Boolean)
    .join('\n\n')
  return <Md className="max-w-[60rem] text-[12.5px]">{text}</Md>
}

const FIELDS: Record<string, string> = {
  cause: 'Cause',
  fix: 'Fix',
  done_when: 'Done when',
  size: 'Size',
  deps: 'Deps',
  title: 'Title',
  tests: 'Tests',
  not_doing: 'Not doing',
}
const MARKS: Record<string, { mark: string; tone: string }> = {
  added: { mark: '+', tone: 'text-done' },
  removed: { mark: '−', tone: 'text-fail' },
  changed: { mark: '~', tone: 'text-accent' },
}
const CLIP = 140

const clip = (s: string) => (s.length > CLIP ? s.slice(0, CLIP).trimEnd() + '…' : s)

function ChangeLine({ c }: { c: GroomChange }) {
  const m = MARKS[c.op] ?? { mark: '·', tone: 'text-mute' }
  return (
    <li className="flex min-w-0 gap-2">
      <span className={clsx('w-3 flex-none text-center', m.tone)} role="img" aria-label={c.op}>
        {m.mark}
      </span>
      <span className="min-w-0 break-words">
        {FIELDS[c.field] ?? c.field}
        {c.key && (
          <>
            {' '}
            <code className="font-mono text-[11.5px]">{c.key}</code>
          </>
        )}
        :{' '}
        {c.from && (
          <>
            <s className="text-faint">{clip(c.from)}</s>
            {c.to && ' '}
          </>
        )}
        {c.to && clip(c.to)}
      </span>
    </li>
  )
}

// What a groom or plan version changed against the one before it, a line each; a fix line is keyed by its path.
export function GroomChangeList({ changes, since }: { changes: GroomChange[]; since?: number }) {
  if (!changes.length) return null
  return (
    <div className="max-w-[60rem] rounded-lg bg-fg/5 px-2.5 py-2 text-[12px] leading-snug">
      <div className="mb-1 text-[11px] tracking-wide text-mute uppercase">
        {since ? `Changed since v${since}` : 'Changed'}
      </div>
      <ul className="flex flex-col gap-1">
        {changes.map((c, n) => (
          <ChangeLine key={n} c={c} />
        ))}
      </ul>
    </div>
  )
}

// The line of links under an item's head, one to the latest of each of its texts; a text it lacks is not in `links`.
export function TextLinks({ links }: { links: { label: string; anchor: string }[] }) {
  const route = useRoute()
  if (!links.length) return null
  return (
    <nav aria-label="Texts" className="flex min-w-0 flex-wrap items-center gap-x-1.5 text-[12px] text-accent">
      {links.map((l, n) => (
        <Fragment key={l.anchor}>
          {n > 0 && (
            <span className="text-faint" aria-hidden>
              ·
            </span>
          )}
          <a href={href(...route) + '#' + l.anchor} className="hover:underline">
            {l.label}
          </a>
        </Fragment>
      ))}
    </nav>
  )
}
