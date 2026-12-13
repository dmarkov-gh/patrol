import { FileText, Loader2 } from 'lucide-react'

import type { Attachment } from '../lib/types'

const fileCls =
  'inline-flex h-7 max-w-full items-center gap-1.5 rounded-lg border border-line bg-panel px-2.5 text-[12px] hover:bg-hover'

// A message's files under it. With `link` each opens through the routed href it gives for its index; else `onView`
// opens it in place among the viewable ones. A local document is only the sending state.
export function FileList({
  items,
  link,
  onView,
}: {
  items: Attachment[]
  link?: (k: number) => string
  onView: (items: Attachment[], n: number) => void
}) {
  if (!items.length) return null
  const viewable = items.filter(g => !(g.local && g.kind === 'doc'))
  return (
    <div className="flex flex-wrap gap-2">
      {items.map((f, k) => {
        const pick = link ? { href: link(k) } : { onClick: () => onView(viewable, viewable.indexOf(f) + 1) }
        const Tag = link ? 'a' : 'button'
        if (f.local && f.kind === 'doc')
          return (
            <span key={k} title={`${f.name} · sending`} className={fileCls.replace('hover:bg-hover', '')}>
              <Loader2 className="size-3.5 flex-none animate-spin text-mute" />
              <span className="min-w-0 truncate">{f.name}</span>
            </span>
          )
        if (f.kind === 'image') {
          const thumb = (
            <Tag key={k} type={link ? undefined : 'button'} title={f.name} className="cursor-pointer" {...pick}>
              <img
                src={f.url}
                alt={f.name}
                className="h-24 max-w-48 rounded-md border border-line object-cover transition-colors hover:border-mute"
              />
            </Tag>
          )
          return f.caption ? (
            <figure key={k} className="flex flex-col gap-1">
              {thumb}
              <figcaption className="text-[11px] text-mute">{f.caption}</figcaption>
            </figure>
          ) : (
            thumb
          )
        }
        return (
          <Tag key={k} type={link ? undefined : 'button'} title={f.name} className={fileCls} {...pick}>
            <FileText className="size-3.5 flex-none text-mute" />
            <span className="min-w-0 truncate">{f.name}</span>
          </Tag>
        )
      })}
    </div>
  )
}
