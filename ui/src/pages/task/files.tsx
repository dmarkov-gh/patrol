import clsx from 'clsx'
import { FileText, Loader2 } from 'lucide-react'
import { useContext, useEffect, useState } from 'react'

import { getFile } from '../../lib/api'
import { Md } from '../../ui/chat'
import { errorText } from '../../lib/error'
import { RowFrame } from '../../rows/parts'
import { Age } from '../../ui/marks'
import { Empty } from '../../ui/section'
import { Skeleton } from '../../ui/skeleton'
import { TaskFixture } from './shared'

import type { TaskDetail } from '../../lib/types'

const CARD = 'task.md'

// The card is always the first row, so it is what opens by default.
export const listedFiles = (detail?: TaskDetail | null) => {
  const files = detail?.files ?? []
  return [...files.filter(f => f.name === CARD), ...files.filter(f => f.name !== CARD)]
}

// The card's header is patrol's render of patrol.db; the page shows those facts itself, and its title too.
const headerEnd = '<!-- /patrol -->'
export const cardBody = (card: string, taskKey: string, summary?: string) => {
  const nl = card.indexOf('\n')
  const first = nl >= 0 ? card.slice(0, nl) : card
  const repeats = first.startsWith('# ') && (first.includes(taskKey) || (!!summary && first.includes(summary)))
  const i = card.indexOf(headerEnd)
  if (i >= 0) return (repeats ? '' : card.slice(0, nl + 1)) + card.slice(i + headerEnd.length)
  return repeats ? card.slice(nl + 1) : card
}

const TONES: [(n: string) => boolean, string][] = [
  [n => n.startsWith('plan'), 'text-work'],
  [n => n.startsWith('report'), 'text-done'],
  [n => n.startsWith('review'), 'text-claude'],
  [n => n.startsWith('ci'), 'text-fail'],
]

export const fileTone = (n: string) => TONES.find(([test]) => test(n))?.[1] ?? 'text-faint'

function stem(s: string, taskKey: string) {
  const base = s.trim().toLowerCase().replace(/\.md$/, '')
  const suffix = '-' + taskKey.toLowerCase()
  return base.endsWith(suffix) ? base.slice(0, -suffix.length) : base
}

// The list row already names the file, so a first heading that repeats it is dropped.
export function withoutTitle(text: string, name: string, taskKey: string) {
  const nl = text.indexOf('\n')
  const first = nl >= 0 ? text.slice(0, nl) : text
  if (!first.startsWith('# ') || stem(first.slice(2), taskKey) !== stem(name, taskKey)) return text
  return nl >= 0 ? text.slice(nl + 1).replace(/^\s*\n/, '') : ''
}

export function FileBody({
  name,
  text,
  taskKey,
  summary,
}: {
  name?: string
  text: string | null
  taskKey: string
  summary?: string
}) {
  if (text === null) return <Loader2 className="size-4 animate-spin text-faint" />
  if (name === CARD) return <Md className="max-w-[60rem]">{cardBody(text, taskKey, summary)}</Md>
  if (!name?.endsWith('.md'))
    return <pre className="font-mono text-[12px] leading-relaxed break-words whitespace-pre-wrap">{text}</pre>
  return (
    <Md breaks={name.startsWith('review')} className="max-w-[60rem]">
      {withoutTitle(text, name, taskKey)}
    </Md>
  )
}

// A card file's text, null until it arrives.
export function useFileText(taskKey: string, name: string | undefined, fileAt: number | undefined) {
  const fixed = useContext(TaskFixture)?.files
  const [got, setGot] = useState<{ k: string; text: string } | null>(null)
  const k = [taskKey, name, fileAt].join('\0')
  useEffect(() => {
    if (!name) return
    const ctl = new AbortController()
    getFile(taskKey, name, ctl.signal)
      .then(t => {
        if (!ctl.signal.aborted) setGot({ k, text: t })
      })
      .catch((e: unknown) => {
        if (!ctl.signal.aborted) setGot({ k, text: 'error: ' + errorText(e) })
      })
    return () => ctl.abort()
  }, [taskKey, name, k])
  if (fixed) return fixed[name ?? ''] ?? null
  return got?.k === k ? got.text : null
}

export function Files({
  taskKey,
  summary,
  detail,
  sel,
  onSel,
  failed,
}: {
  failed?: boolean
  taskKey: string
  summary?: string
  detail: TaskDetail | null
  sel?: string
  onSel: (n: string) => void
}) {
  const files = listedFiles(detail)
  const name = sel ?? files[0]?.name
  const fileAt = files.find(f => f.name === name)?.at
  const text = useFileText(taskKey, name, fileAt)
  if (!detail) return <Skeleton failed={failed} />
  if (!files.length)
    return (
      <div className="card">
        <Empty>No card yet.</Empty>
      </div>
    )
  return (
    <div className="grid grid-cols-[minmax(0,1fr)] items-start gap-4 @5xl:grid-cols-[18rem_minmax(0,1fr)]">
      <nav>
        {files.map(f => (
          <RowFrame
            key={f.name}
            compact
            lead={<FileText className={clsx('size-4', fileTone(f.name))} />}
            title={f.name.replace('-' + taskKey, '')}
            titleClass="block truncate font-mono text-[12px] font-normal"
            hint={f.name}
            onOpen={() => onSel(f.name)}
            className={f.name === name ? 'bg-accent/10 shadow-[inset_2px_0_0_0] shadow-accent' : undefined}
            end={
              <span className="text-[11px] whitespace-nowrap text-faint">
                <Age epoch={f.at} />
              </span>
            }
          />
        ))}
      </nav>
      <div className="card min-w-0 px-6 py-5">
        <FileBody name={name} text={text} taskKey={taskKey} summary={summary} />
      </div>
    </div>
  )
}
