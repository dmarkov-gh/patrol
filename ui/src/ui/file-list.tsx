import clsx from 'clsx'
import { FileText, Loader2 } from 'lucide-react'
import { useState } from 'react'

import { FileImg } from './file-img'
import { markShot } from './shots'

import type { Attachment } from '../lib/types'

const fileCls =
  'inline-flex h-7 max-w-full items-center gap-1.5 rounded-lg border border-line bg-panel px-2.5 text-12 hover:bg-hover'

const LEFT = ['Before', 'Mockup']
const RIGHT = ['After', 'Result']
const PAIRS_SHOWN = 4

type Placed = { f: Attachment; k: number }

// The images of one row, view and width with a left and a right side, the left first; `rest` is every other file.
function pairsOf(items: Attachment[]): { pairs: Placed[][]; rest: Placed[] } {
  const groups = new Map<string, Placed[]>()
  items.forEach((f, k) => {
    if (f.kind !== 'image' || !f.caption || ![...LEFT, ...RIGHT].includes(f.caption)) return
    const key = JSON.stringify([f.row, f.view, f.width])
    groups.set(key, [...(groups.get(key) ?? []), { f, k }])
  })
  const side = (g: Placed[], captions: string[]) => g.filter(p => captions.includes(p.f.caption ?? ''))
  const pairs = [...groups.values()]
    .filter(g => side(g, LEFT).length > 0 && side(g, RIGHT).length > 0)
    .map(g => [...side(g, LEFT), ...side(g, RIGHT)])
  const paired = new Set(pairs.flat().map(p => p.k))
  return { pairs, rest: items.map((f, k) => ({ f, k })).filter(p => !paired.has(p.k)) }
}

// A message's files under it, its pairs of shots first. With `link` each opens through the routed href it gives for its
// index; else `onView` opens it in place among the viewable ones. A local document is only the sending state.
export function FileList({
  items,
  link,
  onView,
}: {
  items: Attachment[]
  link?: (k: number) => string
  onView: (items: Attachment[], n: number) => void
}) {
  const [all, setAll] = useState(false)
  if (!items.length) return null
  const viewable = items.filter(g => !(g.local && g.kind === 'doc'))
  const { pairs, rest } = pairsOf(items)
  const shown = all ? pairs : pairs.slice(0, PAIRS_SHOWN)
  const Tag = link ? 'a' : 'button'
  const pick = ({ f, k }: Placed) => ({
    title: f.name,
    type: link ? undefined : ('button' as const),
    ...(link ? { href: link(k) } : { onClick: () => onView(viewable, viewable.indexOf(f) + 1) }),
  })
  const image = (p: Placed, size: string) => {
    const thumb = (
      <Tag key={p.k} ref={markShot(p.f)} className="cursor-pointer" {...pick(p)}>
        <FileImg
          src={p.f.url}
          alt={p.f.name}
          className={clsx('h-24 rounded-md border border-line object-cover transition-colors hover:border-mute', size)}
        />
      </Tag>
    )
    return p.f.caption ? (
      <figure key={p.k} className="flex min-w-0 flex-col gap-1">
        {thumb}
        <figcaption className="text-time text-mute">{p.f.caption}</figcaption>
      </figure>
    ) : (
      thumb
    )
  }
  return (
    <div className="flex flex-col items-start gap-3">
      {pairs.length > 0 && (
        <div className="grid w-full max-w-[36rem] grid-cols-[repeat(auto-fill,minmax(min(100%,16rem),1fr))] gap-x-5 gap-y-3">
          {shown.map(pair => {
            const { view, width } = pair[0].f
            return (
              <div key={pair[0].k} data-shot-pair className="flex min-w-0 flex-col gap-1">
                <div className="truncate text-12 text-mute">
                  {[view?.replaceAll('-', ' '), width].filter(Boolean).join(' · ')}
                </div>
                <div className="grid grid-cols-2 gap-2">{pair.map(p => image(p, 'w-full object-top'))}</div>
              </div>
            )
          })}
        </div>
      )}
      {shown.length < pairs.length && (
        <button
          type="button"
          onClick={() => setAll(true)}
          className="min-h-6 cursor-pointer text-12 text-accent hover:underline phone:min-h-11"
        >
          Show {pairs.length - shown.length} more
        </button>
      )}
      {rest.length > 0 && (
        <div className="flex max-w-full flex-wrap gap-2">
          {rest.map(p => {
            const { f, k } = p
            if (f.local && f.kind === 'doc')
              return (
                <span key={k} title={`${f.name} · sending`} className={fileCls.replace('hover:bg-hover', '')}>
                  <Loader2 className="size-3.5 flex-none animate-spin text-mute" />
                  <span className="min-w-0 truncate">{f.name}</span>
                </span>
              )
            if (f.kind === 'image') return image(p, 'max-w-48')
            return (
              <Tag key={k} className={fileCls} {...pick(p)}>
                <FileText className="size-3.5 flex-none text-mute" />
                <span className="min-w-0 truncate">{f.name}</span>
              </Tag>
            )
          })}
        </div>
      )}
    </div>
  )
}
