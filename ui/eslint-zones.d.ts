export function needsOfManifest(): Record<string, string[]>
export function featureZones(needsOf: Record<string, string[]>): { target: string; from: string; except: string[] }[]
export function outsideZones(): { target: string[]; from: string; except: string[] }[]
