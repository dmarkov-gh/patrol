import { Activity, Container, GitMerge, type LucideIcon } from 'lucide-react'
import { useEffect, useState } from 'react'

import type { SceneJob } from './scene'
import type { Job } from '../lib/types'

export type JobLike = Pick<Job, 'name' | 'label' | 'service' | 'ran'> & { state: string }

const SERVICE_ICON: Record<string, LucideIcon> = { GitLab: GitMerge, Kubernetes: Container }

// A job calling a service reads `service · label`; the label is unique, so two jobs of a service stay two chips.
export const jobOf = (j: JobLike, state: string): SceneJob => ({
  key: j.name,
  label: j.service ? j.service + ' · ' + j.label : j.label,
  icon: SERVICE_ICON[j.service ?? ''] ?? Activity,
  state,
})

const BLIP_MS = 300

// A job that ran and ended between two boards, as the quick local ones do, shows as a short run.
function useBlips(jobs: JobLike[]) {
  const [seen, setSeen] = useState<Record<string, number>>({})
  const [blips, setBlips] = useState<Record<string, number>>({})
  const ran = Object.fromEntries(jobs.map(j => [j.name, j.ran ?? 0]))
  if (jobs.some(j => seen[j.name] !== ran[j.name])) {
    const fresh = jobs.filter(j => seen[j.name] !== undefined && ran[j.name] > seen[j.name] && j.state !== 'running')
    setSeen(ran)
    if (fresh.length) setBlips(b => ({ ...b, ...Object.fromEntries(fresh.map(j => [j.name, ran[j.name]])) }))
  }
  useEffect(() => {
    if (!Object.keys(blips).length) return
    const t = setTimeout(() => setBlips({}), BLIP_MS)
    return () => clearTimeout(t)
  }, [blips])
  return blips
}

// The query scene's chips and its line; the line names the service of a running job, else its label.
export function useQueryScene(list: JobLike[]) {
  const blips = useBlips(list)
  const jobs = list.map(j => jobOf(j, blips[j.name] ? 'running' : j.state))
  const live = new Set(list.filter(j => j.state === 'running').map(j => j.service || j.label))
  const [order, setOrder] = useState<string[]>([])
  const added = [...live].filter(s => !order.includes(s)).sort((a, b) => a.localeCompare(b))
  const next = [...order.filter(s => live.has(s)), ...added]
  if (next.join() !== order.join()) setOrder(next)
  const line = useHeld(next.join(', ') || undefined, 2400)
  return {
    jobs,
    running: live.size > 0,
    active: live.size > 0 || Object.keys(blips).length > 0,
    line: line && 'checking ' + line,
  }
}

// `n`, held at its highest for `ms` after it falls.
export function usePeak(n: number, ms: number): number {
  const [peak, setPeak] = useState(n)
  if (n > peak) setPeak(n)
  useEffect(() => {
    if (n >= peak) return
    const t = setTimeout(() => setPeak(n), ms)
    return () => clearTimeout(t)
  }, [n, peak, ms])
  return Math.max(n, peak)
}

export function useHeld<T>(v: T | undefined, ms: number): T | undefined {
  const [last, setLast] = useState<{ v: T; gone: boolean } | undefined>(undefined)
  if (v && (last?.v !== v || last.gone)) setLast({ v, gone: false })
  useEffect(() => {
    if (v) return
    const t = setTimeout(() => setLast(l => l && { ...l, gone: true }), ms)
    return () => clearTimeout(t)
  }, [v, ms])
  return v || (last?.gone ? undefined : last?.v)
}
