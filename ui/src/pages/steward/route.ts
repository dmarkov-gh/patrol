// The route the steward's page shows for `route`: the old issue list is the Board, an unknown sub-route the overview.
export function stewardRoute(route: string[]): string[] {
  const [, view, sub] = route
  if (view === 'board' || view === 'all' || view === 'done') return ['issues', 'board']
  if (view === 'banter') return ['issues', 'banter']
  if (view === 'issue' && sub) return route
  return ['issues']
}
