// patrol's registry of steward roles, steps and stepper stages, set from each board.
import type { Registry } from '../api/tracker'

let reg: Registry = { roles: [], steps: [], stages: [], routes: [], moved: {} }

export function setRegistry(r: Registry) {
  if (r.stages.length) reg = r
}

export const stages = () => reg.stages
export const roleInfo = (key: string) => reg.roles.find(r => r.key === key)
export const roleByCritter = (critter: string) => reg.roles.find(r => r.critter === critter)
export const stepStage = (step: string) => reg.steps.find(s => s.key === step)?.stage ?? ''
export const stepRole = (step: string) => reg.steps.find(s => s.key === step)?.role ?? ''
// The stage a critter works at, else at.
export const critterStage = (critter: string, at: string) => roleByCritter(critter)?.stage || at
// Old page routes and the page each moved to.
export const moved = () => reg.moved
// Whether a board has set the registry yet.
export const registryLoaded = () => reg.stages.length > 0
