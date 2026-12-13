import { useState } from 'react'

import { phoneShotUrl, Viewer, type PhoneShot } from '../../sdk'

const captionOf = (s: PhoneShot, n: number) => s.name || `${s.kind === 'mockup' ? 'Mockup' : 'Shot'} ${n + 1}`

// The shots three in a row, the first `max` of them; a tap opens one whole, Next reaching those past `max` too. With
// `onShot` all load at once and each tells whether it did; `hash` is of their contents.
export function ShotGrid({
  id,
  shots,
  max = shots.length,
  hash,
  onShot,
}: {
  id: number
  shots: PhoneShot[]
  max?: number
  hash?: string
  onShot?: (shot: number, ok: boolean) => void
}) {
  const [open, setOpen] = useState(0)
  const items = shots.map((s, n) => ({
    kind: 'image' as const,
    url: phoneShotUrl(id, s.id, hash),
    name: captionOf(s, n),
  }))
  return (
    <>
      <ul className="grid grid-cols-3 gap-2">
        {items.slice(0, max).map((it, n) => (
          <li key={it.url} className="min-w-0">
            <button type="button" className="block w-full min-w-0 cursor-pointer" onClick={() => setOpen(n + 1)}>
              <img
                src={it.url}
                alt=""
                loading={onShot ? 'eager' : 'lazy'}
                className="aspect-[3/4] w-full rounded-lg border border-line bg-hover object-cover object-top"
                onLoad={() => onShot?.(shots[n].id, true)}
                onError={() => onShot?.(shots[n].id, false)}
              />
              <span className="block truncate pt-1 text-left text-[11.5px] text-mute">{it.name}</span>
            </button>
          </li>
        ))}
      </ul>
      {open > 0 && <Viewer items={items} n={open} onStep={setOpen} onClose={() => setOpen(0)} phone />}
    </>
  )
}
