// The display names of roles and agents; ids stay in routes, sessions and the db.
import { memberOf } from './roster'
import { roleInfo } from './registry'

import type { Area } from '../api/area'

export const roleName = (role: string) => roleInfo(role)?.name || role
export const agentName = (agent: string) => memberOf(agent)?.nick || agent
export const areaLabel = (a: Pick<Area, 'name' | 'title'>) => `${a.name} · ${a.title}`
