import { afterEach, describe, expect, it, vi } from 'vitest'

import TimesReporter from './times-reporter'

const fake = (file: string, ms: number, state = 'passed') => ({
  relativeModuleId: file,
  state: () => state,
  diagnostic: () => ({
    environmentSetupDuration: ms,
    prepareDuration: 1,
    collectDuration: 2,
    setupDuration: 3,
    duration: 4,
  }),
})

describe('TimesReporter', () => {
  afterEach(() => vi.unstubAllEnvs())

  it('writes the modules times to the file the env names', () => {
    vi.stubEnv('PATROL_VITEST_JSON', '/d/out.json')
    const write = vi.fn<(path: string, data: string) => void>()
    new TimesReporter(undefined, write).onTestRunEnd([fake('src/a.test.ts', 100)], [], 'passed')
    expect(write).toHaveBeenCalledTimes(1)
    const [path, data] = write.mock.calls[0] ?? []
    expect(path).toBe('/d/out.json')
    expect(JSON.parse(data ?? '')).toEqual([
      {
        file: 'src/a.test.ts',
        environment: 100,
        prepare: 1,
        collect: 2,
        setup: 3,
        tests: 4,
        duration: 110,
        failed: false,
        state: 'passed',
        unhandledErrors: 0,
        reason: 'passed',
      },
    ])
  })

  it('writes failed true for a failed module', () => {
    vi.stubEnv('PATROL_VITEST_JSON', '/d/out.json')
    const write = vi.fn<(path: string, data: string) => void>()
    new TimesReporter(undefined, write).onTestRunEnd(
      [fake('src/a.test.ts', 1, 'failed'), fake('src/b.test.ts', 1)],
      [],
      'failed',
    )
    expect(JSON.parse(write.mock.calls[0]?.[1] ?? '')).toMatchObject([
      { file: 'src/a.test.ts', failed: true, state: 'failed' },
      { file: 'src/b.test.ts', failed: false, state: 'passed' },
    ])
  })

  it('writes the unhandled errors of the run', () => {
    vi.stubEnv('PATROL_VITEST_JSON', '/d/out.json')
    const write = vi.fn<(path: string, data: string) => void>()
    new TimesReporter(undefined, write).onTestRunEnd(
      [fake('src/a.test.ts', 1), fake('src/b.test.ts', 1)],
      [new Error('worker exited')],
      'failed',
    )
    expect(JSON.parse(write.mock.calls[0]?.[1] ?? '')).toMatchObject([
      { file: 'src/a.test.ts', failed: false, state: 'passed', unhandledErrors: 1, reason: 'failed' },
      { file: 'src/b.test.ts', failed: false, state: 'passed', unhandledErrors: 1, reason: 'failed' },
    ])
  })

  it('writes an interrupted run', () => {
    vi.stubEnv('PATROL_VITEST_JSON', '/d/out.json')
    const write = vi.fn<(path: string, data: string) => void>()
    new TimesReporter(undefined, write).onTestRunEnd([fake('src/a.test.ts', 1, 'pending')], [], 'interrupted')
    expect(JSON.parse(write.mock.calls[0]?.[1] ?? '')).toMatchObject([
      { file: 'src/a.test.ts', failed: false, state: 'pending', unhandledErrors: 0, reason: 'interrupted' },
    ])
  })

  it('says each finished file', () => {
    const say = vi.fn<(line: string) => void>()
    const reporter = new TimesReporter(undefined, vi.fn(), say)
    vi.stubEnv('PATROL_VITEST_JSON', '')
    reporter.onTestModuleEnd(fake('src/a.test.ts', 1))
    expect(say).not.toHaveBeenCalled()
    vi.stubEnv('PATROL_VITEST_JSON', '/d/out.json')
    reporter.onTestModuleEnd(fake('src/a.test.ts', 1))
    reporter.onTestModuleEnd(fake('src/b.test.ts', 1))
    expect(say.mock.calls).toEqual([['vitest file done: src/a.test.ts\n'], ['vitest file done: src/b.test.ts\n']])
  })

  it('writes nothing without the env', () => {
    vi.stubEnv('PATROL_VITEST_JSON', '')
    const write = vi.fn()
    new TimesReporter(undefined, write).onTestRunEnd([fake('src/a.test.ts', 1)], [], 'passed')
    expect(write).not.toHaveBeenCalled()
  })

  it('swallows a write error', () => {
    vi.stubEnv('PATROL_VITEST_JSON', '/d/out.json')
    const write = vi.fn(() => {
      throw new Error('disk full')
    })
    expect(() =>
      new TimesReporter(undefined, write).onTestRunEnd([fake('src/a.test.ts', 1)], [], 'passed'),
    ).not.toThrow()
  })

  it('writes the failed tests with their errors and the module errors', () => {
    vi.stubEnv('PATROL_VITEST_JSON', '/d/out.json')
    const write = vi.fn<(path: string, data: string) => void>()
    const module = {
      ...fake('src/a.test.ts', 1, 'failed'),
      children: {
        allTests: () => [{ fullName: 'a > b', result: () => ({ errors: [{ message: 'expected 1 to be 2' }] }) }],
      },
      errors: () => [{ message: 'import failed' }],
    }
    new TimesReporter(undefined, write).onTestRunEnd([module], [], 'failed')
    expect(JSON.parse(write.mock.calls[0]?.[1] ?? '')).toMatchObject([
      {
        file: 'src/a.test.ts',
        failed: true,
        failures: [{ name: 'a > b', error: 'expected 1 to be 2' }],
        errors: ['import failed'],
      },
    ])
  })
})
