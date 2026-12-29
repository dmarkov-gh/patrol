import { Age, GainWord, gotWords, overWords, type IssueRow } from '../../sdk'

// The gain the issue promises by a Health figure, and once due what came of it.
export function IssueExpect({ i }: { i: IssueRow }) {
  const e = i.flow?.expect
  if (!e) return null
  const got = gotWords(e)
  return (
    <div className="flex min-w-0 flex-col gap-1.5 px-1 text-mute">
      <div className="flex flex-wrap items-center gap-x-1.5 text-12 leading-4 font-medium text-faint *:whitespace-nowrap">
        <span>expected gain</span>
        {!!e.due && (
          <span>
            · <GainWord e={e} />
          </span>
        )}
        {!!e.settled && (
          <span>
            · <Age epoch={e.settled} />
          </span>
        )}
      </div>
      <div className="max-w-[60rem] text-12h leading-relaxed break-words">
        {e.label}: {e.from} → {e.to} within {e.days}d after land
        {got && ` · ${got} ${overWords(e)}`}
      </div>
    </div>
  )
}
