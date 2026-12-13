import * as DM from '@radix-ui/react-dropdown-menu'
import clsx from 'clsx'
import { GitMerge, Loader2 } from 'lucide-react'
import { useState, type KeyboardEvent, type ReactNode } from 'react'

import { useAvailable } from '../lib/store'
import { useAction } from '../ui/cmd'

import type { MRRow } from '../lib/types'

// A menu's typeahead and arrows never reach the field in the window; only Escape does.
export const keepKeys = (e: KeyboardEvent) => {
  if (e.key !== 'Escape') e.stopPropagation()
}

const CHOICE =
  'h-7 min-w-0 flex-1 cursor-pointer truncate px-2 font-mono text-[12px] outline-none focus-visible:ring-2 focus-visible:ring-accent/60 focus-visible:ring-inset'

// The window of Merge & tag: the tag to be created, prefilled with the next patch, the next minor as a second choice,
// and a field for any other version. The value is fixed while the window is open; a newer proposal is offered, never put in.
export function MergeTagBody({
  next,
  minor,
  proposed,
  value,
  onValue,
  onCancel,
  onConfirm,
  busy,
  verb = 'Merge & tag',
  note,
  children,
}: {
  next: string
  minor: string
  proposed?: string
  value: string
  onValue: (v: string) => void
  onCancel: () => void
  onConfirm: () => void
  busy?: boolean
  verb?: string
  note?: string
  children?: ReactNode
}) {
  const tag = value.trim()
  const newer = proposed && proposed !== next && proposed !== value ? proposed : undefined
  return (
    <div className="text-[12px]">
      <div className="pb-1 text-[11.5px] text-faint">Tag to create</div>
      <div className="grid auto-cols-fr grid-flow-col overflow-hidden rounded-lg border border-line" role="group">
        {[
          { label: 'Patch ' + next, v: next },
          { label: 'Minor ' + minor, v: minor },
        ]
          .filter(c => c.v)
          .map((c, n) => (
            <button
              key={c.v}
              type="button"
              aria-pressed={value === c.v}
              onClick={() => onValue(c.v)}
              className={clsx(
                CHOICE,
                n > 0 && 'border-l border-line',
                value === c.v ? 'bg-accent font-medium text-[var(--on-accent)]' : 'text-mute hover:bg-hover',
              )}
            >
              {c.label}
            </button>
          ))}
      </div>
      <input
        type="text"
        aria-label="Tag"
        value={value}
        spellCheck={false}
        autoComplete="off"
        onChange={e => onValue(e.target.value)}
        onKeyDown={keepKeys}
        className="mt-2 h-7 w-full min-w-0 rounded-lg border border-line bg-bg px-2 font-mono text-[12px] outline-none focus:border-accent/60"
      />
      {newer && (
        <div className="mt-2 text-mute">
          The suggestion is now <span className="font-mono">{newer}</span>{' '}
          <button type="button" onClick={() => onValue(newer)} className="cursor-pointer text-accent hover:underline">
            Use it
          </button>
        </div>
      )}
      {children}
      {note && <div className="mt-2 text-mute">{note}</div>}
      <div className="mt-3 flex justify-end gap-2">
        <button
          type="button"
          onClick={onCancel}
          className="inline-flex h-7 cursor-pointer items-center rounded-lg border border-line px-2.5 text-mute hover:bg-hover"
        >
          Cancel
        </button>
        <button
          type="button"
          onClick={onConfirm}
          disabled={!tag || busy}
          title={tag ? undefined : 'Type a tag first'}
          className="inline-flex h-7 cursor-pointer items-center rounded-lg bg-accent px-3 font-medium text-[var(--on-accent)] hover:brightness-110 disabled:cursor-not-allowed disabled:opacity-50 disabled:hover:brightness-100"
        >
          {tag ? verb + ' ' + tag : verb}
        </button>
      </div>
    </div>
  )
}

// The Merge & tag button of an MR on a tagging repo: it opens the window; its confirm sends `merge URL SHA TAG`.
export function MergeTag({
  m,
  open,
  onOpenChange,
}: {
  m: MRRow
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const can = useAvailable()
  const [at, setAt] = useState({ next: m.next_tag ?? '', minor: m.next_minor ?? '' })
  const [value, setValue] = useState(m.next_tag ?? '')
  const a = useAction('merge', { mr: m.url, sha: m.sha, tag: value.trim() })
  const toggle = (o: boolean) => {
    if (o) {
      setAt({ next: m.next_tag ?? '', minor: m.next_minor ?? '' })
      setValue(m.next_tag ?? '')
    }
    onOpenChange(o)
  }
  const off = !can.ok || a.busy
  return (
    <DM.Root modal={false} open={open && !off} onOpenChange={toggle}>
      <DM.Trigger asChild>
        <button
          type="button"
          title={can.ok ? 'Merge & tag' : can.reason}
          aria-disabled={off || undefined}
          onClick={e => e.stopPropagation()}
          className={clsx(
            't-done inline-flex h-7 items-center gap-1.5 rounded-lg bg-[var(--t)] px-2.5 text-[12px] font-medium whitespace-nowrap text-[var(--on-t)] shadow-sm transition-all select-none',
            off ? 'cursor-not-allowed opacity-60' : 'cursor-pointer hover:brightness-110',
          )}
        >
          {a.busy ? <Loader2 className="size-3.5 animate-spin" /> : <GitMerge className="size-3.5" />}
          Merge & tag
        </button>
      </DM.Trigger>
      <DM.Portal>
        <DM.Content
          align="end"
          sideOffset={6}
          collisionPadding={8}
          onClick={e => e.stopPropagation()}
          aria-label="Merge & tag"
          className="z-50 w-[min(22rem,calc(100vw-1rem))] rounded-xl border border-line bg-panel p-3 shadow-2xl shadow-black/20 data-[state=open]:animate-[pop_.12s_ease-out]"
        >
          <MergeTagBody
            next={at.next}
            minor={at.minor}
            proposed={m.next_tag}
            value={value}
            onValue={setValue}
            onCancel={() => toggle(false)}
            onConfirm={() => {
              toggle(false)
              void a.fire()
            }}
          />
        </DM.Content>
      </DM.Portal>
    </DM.Root>
  )
}
