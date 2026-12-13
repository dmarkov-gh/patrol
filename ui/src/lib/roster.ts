// patrol's roster of every role by department, set from each board.
import type { Dept, Member } from '../api/roster'

let team: Dept[] = []

export function setTeam(t: Dept[]) {
  if (t.length) team = t
}

export const members = () => team.flatMap(d => d.members.map(m => ({ ...m, dept: d })))

export const memberOf = (role: string) => members().find(m => m.role === role)

const memberTitle = (m: Member) => (m.nick ? `${m.nick} · ${m.title}` : m.title)

export function memberTip(role: string) {
  const m = memberOf(role)
  return m ? `${memberTitle(m)}\n\n${m.what}` : undefined
}
