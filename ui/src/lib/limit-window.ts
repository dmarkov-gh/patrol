const WINDOWS: [string, string][] = [
  ['five_hour', '5h'],
  ['seven_day', '7d'],
  ['seven_day_overage_included', 'Fable 7d'],
  ['seven_day_opus', 'Opus 7d'],
  ['seven_day_sonnet', 'Sonnet 7d'],
  ['seven_day_oauth_apps', 'Apps 7d'],
  ['seven_day_cowork', 'Cowork 7d'],
]

// The short label of a limit window; an unknown name comes back as it is.
export const windowLabel = (name: string): string => WINDOWS.find(([n]) => n === name)?.[1] ?? name

// The place of a window in a row: the known names in order, the unknown after them.
export const windowRank = (name: string): number => {
  const i = WINDOWS.findIndex(([n]) => n === name)
  return i < 0 ? WINDOWS.length : i
}
