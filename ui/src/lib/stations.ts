import { Container, GitMerge, SquareTerminal, Ticket, Wrench } from 'lucide-react'

const SCENE_STATIONS = [
  ['Jira', Ticket],
  ['GitLab', GitMerge],
  ['Kubernetes', Container],
  ['cmux', SquareTerminal],
  ['Steward', Wrench],
] as const
export const stations = SCENE_STATIONS.map(([label, icon]) => ({ key: label, label, icon }))
// cmux and Steward stay live in a pause.
export const pausedStations = () => stations.map(s => ({ ...s, paused: s.key !== 'cmux' && s.key !== 'Steward' }))
