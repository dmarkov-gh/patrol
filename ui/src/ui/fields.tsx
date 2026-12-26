import clsx from 'clsx'
import { Check, Copy } from 'lucide-react'
import { useState, type ReactNode } from 'react'

import { usePageClock } from '../lib/store'
import { useCopied } from './chat'
import { copyToClipboard } from './clipboard'
import { Fold } from './fold'
import { Age, Until } from './marks'
import { RecordLink } from './record-link'
import { Section } from './section'

export type Field = {
  key: string
  value: unknown
  ref?: { kind: string; id: number | string; href?: string; deleted?: boolean }
  time?: boolean // value is an epoch in seconds
}

const isEmpty = (v: unknown) =>
  v === null ||
  v === undefined ||
  v === '' ||
  (Array.isArray(v) && v.length === 0) ||
  (typeof v === 'object' && !Array.isArray(v) && Object.keys(v).length === 0)

// The pretty text of an object or of a string holding a JSON object or array, else undefined.
function jsonText(v: unknown): string | undefined {
  if (typeof v === 'object' && v !== null) return JSON.stringify(v, null, 2)
  if (typeof v !== 'string' || !/^\s*[[{]/.test(v)) return undefined
  try {
    const parsed: unknown = JSON.parse(v)
    return typeof parsed === 'object' && parsed !== null ? JSON.stringify(parsed, null, 2) : undefined
  } catch {
    return undefined
  }
}

function Json({ text }: { text: string }) {
  const [copied, flash] = useCopied()
  const Icon = copied ? Check : Copy
  const label = copied ? 'Copied' : 'Copy'
  return (
    <div className="relative min-w-0">
      <Fold>
        <pre className="pr-8 text-12 break-all whitespace-pre-wrap">{text}</pre>
      </Fold>
      <button
        type="button"
        aria-label={label}
        title={label}
        onClick={() => void copyToClipboard(text, flash)}
        className={clsx(
          'absolute top-0 right-0 grid size-6 cursor-pointer place-items-center rounded-md hover:bg-fg/10 focus-visible:outline-2 focus-visible:outline-accent',
          copied ? 'text-done' : 'text-mute hover:text-fg',
        )}
      >
        <Icon className="size-3.5" />
      </button>
    </div>
  )
}

const plain = (v: unknown) => (v === '' ? '""' : JSON.stringify(v ?? null))

function Value({ f }: { f: Field }): ReactNode {
  const now = usePageClock()
  if (f.ref) return <RecordLink {...f.ref} />
  if (f.time && typeof f.value === 'number') return f.value > now ? <Until epoch={f.value} /> : <Age epoch={f.value} />
  const json = jsonText(f.value)
  if (json) return <Json text={json} />
  if (isEmpty(f.value)) return <span className="text-faint">{plain(f.value)}</span>
  return <span className="break-all">{String(f.value)}</span>
}

function Row({ f }: { f: Field }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5 px-4 py-1.5 @md:grid @md:grid-cols-[9rem_minmax(0,1fr)] @md:gap-3">
      <dt className="font-mono text-meta break-all text-mute">{f.key}</dt>
      <dd className="min-w-0 font-mono text-12">
        <Value f={f} />
      </dd>
    </div>
  )
}

// Everything a record holds, in column order, folded by default; empty fields wait behind `Show empty N`.
export function Fields({ id, title = 'Fields', fields }: { id: string; title?: string; fields: Field[] }) {
  const [showEmpty, setShowEmpty] = useState(false)
  const filled = fields.filter(f => f.ref || !isEmpty(f.value))
  const empty = fields.filter(f => !filled.includes(f))
  return (
    <Section id={id} title={title} count={fields.length}>
      <dl className="@container py-1">
        {filled.map(f => (
          <Row key={f.key} f={f} />
        ))}
        {showEmpty && empty.map(f => <Row key={f.key} f={f} />)}
      </dl>
      {empty.length > 0 && (
        <button
          type="button"
          data-select-row
          aria-expanded={showEmpty}
          onClick={() => setShowEmpty(!showEmpty)}
          className="block w-full cursor-pointer border-t border-line px-4 py-1.5 text-left text-12 text-mute hover:bg-hover hover:text-fg"
        >
          {showEmpty ? 'Hide empty' : `Show empty ${empty.length}`}
        </button>
      )}
    </Section>
  )
}
