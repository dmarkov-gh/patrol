// The ui has no @types/node; this is the part of node the reporter uses.
declare const process: {
  env: Record<string, string | undefined>
  stderr: { write(text: string): void }
  getBuiltinModule(id: 'node:fs'): { writeFileSync(path: string, data: string): void }
}

type Failure = { name: string; error: string }

// The part of vitest's TestModule the reporter reads.
type TimedModule = {
  relativeModuleId: string
  state(): string
  children?: {
    allTests(state: 'failed'): Iterable<{
      fullName: string
      result(): { errors?: ReadonlyArray<{ message: string }> }
    }>
  }
  errors?(): ReadonlyArray<{ message: string }>
  diagnostic(): {
    environmentSetupDuration: number
    prepareDuration: number
    collectDuration: number
    setupDuration: number
    duration: number
  }
}

const writeFile = (path: string, data: string) => process.getBuiltinModule('node:fs').writeFileSync(path, data)

const writeStderr = (line: string) => process.stderr.write(line)

const failuresOf = (m: TimedModule): { failures?: Failure[]; errors?: string[] } => {
  if (m.state() !== 'failed') return {}
  const failures = [...(m.children?.allTests('failed') ?? [])].map(t => ({
    name: t.fullName,
    error: (t.result().errors ?? []).map(e => e.message).join('\n'),
  }))
  const errors = (m.errors?.() ?? []).map(e => e.message)
  return { ...(failures.length > 0 ? { failures } : {}), ...(errors.length > 0 ? { errors } : {}) }
}

// Says each finished test file and writes their times in ms to the file PATROL_VITEST_JSON names; no-op without it.
// eslint-disable-next-line no-restricted-syntax -- vitest loads a reporter from its default export
export default class TimesReporter {
  // vitest passes the reporter options first; the writers are for tests.
  constructor(
    _options?: unknown,
    private readonly write: (path: string, data: string) => void = writeFile,
    private readonly say: (line: string) => void = writeStderr,
  ) {}

  onTestModuleEnd(testModule: { relativeModuleId: string }): void {
    if (process.env.PATROL_VITEST_JSON) this.say(`vitest file done: ${testModule.relativeModuleId}\n`)
  }

  onTestRunEnd(
    testModules: ReadonlyArray<TimedModule>,
    unhandledErrors: ReadonlyArray<unknown>,
    reason: 'passed' | 'interrupted' | 'failed',
  ): void {
    const path = process.env.PATROL_VITEST_JSON
    if (!path) return
    const files = testModules.map(m => {
      const d = m.diagnostic()
      const environment = Math.round(d.environmentSetupDuration)
      const prepare = Math.round(d.prepareDuration)
      const collect = Math.round(d.collectDuration)
      const setup = Math.round(d.setupDuration)
      const tests = Math.round(d.duration)
      return {
        file: m.relativeModuleId,
        environment,
        prepare,
        collect,
        setup,
        tests,
        duration: environment + prepare + collect + setup + tests,
        failed: m.state() === 'failed',
        state: m.state(),
        unhandledErrors: unhandledErrors.length,
        reason,
        ...failuresOf(m),
      }
    })
    try {
      this.write(path, JSON.stringify(files))
    } catch {
      // the checks step reads no times then
    }
  }
}
