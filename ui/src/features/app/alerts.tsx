import { Cmd, Dot, PatrolRow, RowAge } from '../../sdk'

import type { Board } from '../../sdk'

// The alerts without another place on the page, each in full; Dismiss only with an id.
export function NoticeAlerts({ b }: { b: Board }) {
  const notices = (b.alerts ?? []).filter(a => a.notice || !a.id)
  if (!notices.length) return null
  return (
    <div className="flex shrink-0 flex-col border-b border-line">
      {notices.map((a, i) => (
        <PatrolRow
          key={a.id ?? `${i}:${a.text}`}
          lead={<Dot tone="idle" />}
          title={null}
          right={
            <>
              <RowAge ts={a.ts} className="text-[11.5px] text-faint" />
              {a.id && <Cmd cmd="dismiss" args={{ name: a.id }} label="Dismiss" title="Dismiss" />}
            </>
          }
        >
          <div className="text-[13px] leading-snug font-medium break-words">{a.text}</div>
        </PatrolRow>
      ))}
    </div>
  )
}
