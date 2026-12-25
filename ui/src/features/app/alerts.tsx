import { X } from 'lucide-react'

import { Cmd, Dot, PatrolRow, RowAge, Section } from '../../sdk'

import type { Act, Board } from '../../sdk'

type Notice = Board['alerts'][number]

// The alerts without another place on the page.
export const noticesOf = (b: Board): Notice[] => (b.alerts ?? []).filter(a => a.notice || !a.id)

// Dismiss, only with an id.
export function noticeActs(a: Notice): Act[] {
  if (!a.id) return []
  const call = { cmd: 'dismiss', args: { name: a.id } } as const
  const button = <Cmd {...call} label="Dismiss" title="Dismiss" />
  return [{ id: 'dismiss', ...call, label: 'Dismiss', icon: <X className="size-3.5" />, button }]
}

// Each notice in full.
export function NoticeAlerts({ b }: { b: Board }) {
  const notices = noticesOf(b)
  if (!notices.length) return null
  return (
    <Section id="patrol-notices" title="Notices" count={notices.length}>
      {notices.map((a, i) => (
        <PatrolRow
          key={a.id ?? `${i}:${a.text}`}
          lead={<Dot tone="idle" />}
          title={null}
          right={
            <>
              <RowAge ts={a.ts} className="text-meta text-faint" />
              {noticeActs(a).at(0)?.button}
            </>
          }
        >
          <div className="text-title leading-snug font-medium break-words">{a.text}</div>
        </PatrolRow>
      ))}
    </Section>
  )
}
