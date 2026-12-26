import { describe, expect, it, vi } from 'vitest'

import config, { vitestWorkers } from '../vite.config'

// vite.config.ts imports the build plugins; tailwind's loader cannot start inside vitest.
vi.mock('@tailwindcss/vite', () => ({ default: () => ({ name: 'tailwind-stub' }) }))

describe('test reporters', () => {
  const testConfig = (json: string) => {
    vi.stubEnv('PATROL_VITEST_JSON', json)
    const { test } = config({ command: 'serve', mode: 'test' })
    vi.unstubAllEnvs()
    return test
  }

  it('leaves reporters to vitest without PATROL_VITEST_JSON', () => {
    expect(testConfig('')).not.toHaveProperty('reporters')
    expect(testConfig('times.json')?.reporters).toEqual(['default', './src/times-reporter.ts'])
  })
})

describe('vm workers', () => {
  it('bounds each VM worker by a fixed size', () => {
    vi.stubEnv('PATROL_SESSION', 's')
    vi.stubEnv('PATROL_CPUS', '4')
    vi.stubEnv('PATROL_MEMORY_GIB', '')
    const { test } = config({ command: 'serve', mode: 'test' })
    vi.unstubAllEnvs()
    expect(test).toMatchObject({ pool: 'vmThreads', maxWorkers: 2, testTimeout: 120000, hookTimeout: 120000 })
    expect(test?.vmMemoryLimit).toMatch(/^(1(\.\d+)?|2)GiB$/)
  })

  it('sets the same timeouts without PATROL_SESSION', () => {
    vi.stubEnv('PATROL_SESSION', '')
    vi.stubEnv('PATROL_CHECKS', '')
    const { test } = config({ command: 'serve', mode: 'test' })
    vi.unstubAllEnvs()
    expect(test).toMatchObject({ testTimeout: 120000, hookTimeout: 120000 })
  })
})

describe('vitestWorkers', () => {
  it('takes at most 2 workers under a patrol session', () => {
    expect(vitestWorkers({ PATROL_SESSION: 's', PATROL_CPUS: '4' })).toBe(2)
    expect(vitestWorkers({ PATROL_SESSION: 's' })).toBe(2)
    expect(vitestWorkers({ PATROL_SESSION: 's', PATROL_CPUS: '' })).toBe(2)
    expect(vitestWorkers({ PATROL_SESSION: 's', PATROL_CPUS: '1' })).toBe(1)
  })

  it('takes the whole share outside a session', () => {
    expect(vitestWorkers({ PATROL_CPUS: '6' })).toBe(6)
  })

  it('keeps vitest default without both', () => {
    expect(vitestWorkers({})).toBeUndefined()
  })

  it.each([
    { env: { PATROL_CPUS: '6', PATROL_MEMORY_GIB: '4' }, want: 2 },
    { env: { PATROL_CPUS: '2', PATROL_MEMORY_GIB: '8' }, want: 2 },
    { env: { PATROL_CPUS: '6', PATROL_MEMORY_GIB: '1' }, want: 1 },
    { env: { PATROL_MEMORY_GIB: '6' }, want: 3 },
    { env: { PATROL_CPUS: '6', PATROL_MEMORY_GIB: '4GiB' }, want: 6 },
    { env: { PATROL_MEMORY_GIB: '0' }, want: undefined },
  ])('takes a worker per 2 GiB of $env', ({ env, want }) => {
    expect(vitestWorkers(env)).toBe(want)
  })
})
