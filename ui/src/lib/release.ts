import type { ReleaseRow, Tone } from './types'

export const isLive = (v: string) => ['created', 'pending', 'running'].includes(v)

const STEP_TONES: Record<string, Extract<Tone, 'work' | 'done' | 'fail' | 'you'>> = {
  success: 'done',
  failed: 'fail',
  manual: 'you',
}

export const stepTone = (v: string): Extract<Tone, 'work' | 'done' | 'fail' | 'you'> | undefined =>
  isLive(v) ? 'work' : STEP_TONES[v]

// A `created` job still waits for earlier stages.
const isDeploying = (v: string) => v === 'pending' || v === 'running'

export const releaseState = (r: ReleaseRow) => {
  const failed = (['pipeline', 'stage', 'prod'] as const).find(k => r[k] === 'failed')
  if (r.tag === 'not tagged') {
    if (r.pipeline === 'main pipeline pending') return r.pipeline
    return r.pipeline ? 'main pipeline running' : 'waits for a tag'
  }
  if (failed) return failed + ' failed'
  if (r.prod === 'manual') return 'ready for prod'
  if (isDeploying(r.prod)) return 'deploying to prod'
  if (r.prod === 'success') return 'on prod'
  if (isDeploying(r.stage)) return 'deploying to stage'
  if (isLive(r.pipeline)) return 'building the tag'
  return r.stage === 'success' ? 'on stage' : 'tagged'
}
