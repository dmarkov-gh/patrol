import clsx from 'clsx'
import { Check, X } from 'lucide-react'
import { useState } from 'react'

import { Dot, Empty, oneOf, phoneWhy, runNamed, ToneText, useAvailable } from '../../sdk'
import { Switch } from '../../sdk/patrol'

import type { Tone } from '../../sdk'
import type { SidebarPin } from './board'

const TONES: readonly Tone[] = ['idle', 'work', 'you', 'fail', 'done', 'claude', 'team']
const toneOf = (tone?: string): Tone => oneOf(TONES, tone ?? '') ?? 'idle'

// The row as the sidebar draws it, at its 240 points.
function Row({ entry: { tone, text, sub, mark, word } }: { entry: SidebarPin['entry'] }) {
  const Glyph = mark?.tone === 'fail' ? X : Check
  return (
    <div className="w-60 min-w-0 rounded-lg border border-line px-2 py-1.5">
      <div className="flex items-center gap-2 text-[13px]">
        <Dot tone={toneOf(tone)} />
        <span className="min-w-0 flex-1 truncate" title={text}>
          {text}
        </span>
        {mark && (
          <span
            className={clsx('t-' + toneOf(mark.tone), 'tone flex flex-none items-center text-[11px] font-semibold')}
          >
            {mark.kind !== 'count' && <Glyph className="size-3" />}
            {mark.kind === 'count' ? (mark.count ?? 0) : mark.count || null}
          </span>
        )}
        {word && (
          <span className="flex-none text-[11px] font-semibold">
            <ToneText tone={toneOf(word.tone)}>{word.text}</ToneText>
          </span>
        )}
      </div>
      {sub && (
        <div className="truncate pl-4 font-mono text-[11px] text-mute" title={sub}>
          {sub}
        </div>
      )}
    </div>
  )
}

// The knob moves on the click and stays there until the board shows it.
function AddSwitch({ pin }: { pin: SidebarPin }) {
  const on = pin.id !== undefined
  const [want, setWant] = useState<boolean>()
  if (want === on) setWant(undefined)
  const { ok, reason } = useAvailable()
  const why = reason ?? phoneWhy(on ? 'unpin' : 'pin')
  const flip = async (next: boolean) => {
    if (want !== undefined) return
    setWant(next)
    const sent = next
      ? await runNamed('pin', { route: pin.route, widget: pin.widget, size: pin.size, page: 'sidebar' })
      : await runNamed('unpin', { id: pin.id })
    if (!sent) setWant(undefined)
  }
  return (
    <Switch
      small
      label={`Show ${pin.entry.text} in the sidebar`}
      on={want ?? on}
      disabled={!ok || !!why}
      title={why ?? (on ? 'Remove from the sidebar' : 'Add to the sidebar')}
      onChange={next => void flip(next)}
    />
  )
}

// The rows a feature offers the sidebar's Features block, each added or removed at once.
export function SidebarEntries({ pins }: { pins: SidebarPin[] }) {
  return (
    <>
      <div className="px-3 pt-3 pb-1 text-[11px] tracking-wide text-mute uppercase">Rows in the Features block</div>
      {pins.length === 0 && <Empty>No rows to add.</Empty>}
      {pins.map(p => (
        <div key={p.widget} className="flex items-center gap-3 border-b border-line px-3 py-2 last:border-b-0">
          <Row entry={p.entry} />
          <span className="flex-1" />
          <AddSwitch pin={p} />
        </div>
      ))}
    </>
  )
}
