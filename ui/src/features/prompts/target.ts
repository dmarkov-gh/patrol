import type { InstructionRow } from '../../sdk'

export const REPO = 'repo:'
export const AGENT = 'agent:'
export const EVERYONE = 'everyone'

export function parseTarget(target: string): { repos: string[]; agents: string[] } {
  const items = target.split(/\s+/).filter(Boolean)
  return {
    repos: items.filter(t => t.startsWith(REPO)).map(t => t.slice(REPO.length)),
    agents: items.filter(t => t.startsWith(AGENT)).map(t => t.slice(AGENT.length)),
  }
}

// Whom an instruction is for, as the For filter names them.
export const forOf = (w: InstructionRow) => {
  const { agents } = parseTarget(w.target)
  return agents.length ? agents : [EVERYONE]
}
