import babel from '@rolldown/plugin-babel'
import { describe, expect, it, vi } from 'vitest'

import config, { babelOptions, chunkMap, strictBundleLog } from '../vite.config'

// vite.config.ts imports the build plugins; tailwind's loader cannot start inside vitest.
vi.mock('@tailwindcss/vite', () => ({ default: () => ({ name: 'tailwind-stub' }) }))

const ineffective = { code: 'INEFFECTIVE_DYNAMIC_IMPORT', message: 'src/pages/Foo.tsx is dynamically imported' }

declare const process: { cwd: () => string }

describe('chunkMap', () => {
  it("emits each chunk's static imports and repo-relative modules", () => {
    const root = process.cwd().replace(/ui$/, '')
    const emitFile = vi.fn<(file: { fileName: string; source: string }) => void>()
    const hook = chunkMap.generateBundle
    if (typeof hook !== 'function') throw new Error('generateBundle is not a function')
    const bundle = {
      'assets/index.js': {
        type: 'chunk',
        fileName: 'assets/index.js',
        isEntry: true,
        imports: ['assets/react.js'],
        dynamicImports: ['assets/lazy.js'],
        moduleIds: [`${root}ui/src/main.tsx`, `\0${root}ui/src/virtual.ts`, '\0virtual:local-pages', '/elsewhere/a.ts'],
      },
      'assets/index.css': { type: 'asset', fileName: 'assets/index.css' },
    }
    Reflect.apply(hook, { emitFile }, [{}, bundle])
    expect(emitFile.mock.calls[0][0].fileName).toBe('chunks.json')
    expect(JSON.parse(emitFile.mock.calls[0][0].source)).toEqual([
      {
        file: 'assets/index.js',
        isEntry: true,
        imports: ['assets/react.js'],
        modules: ['ui/src/main.tsx', 'ui/src/virtual.ts', 'virtual:local-pages', '/elsewhere/a.ts'],
      },
    ])
  })
})

describe('build config', () => {
  it('has inline PostCSS options, so no PostCSS config above ui/ is searched', async () => {
    const built = await config({ command: 'build', mode: 'production' })
    expect(built.css?.postcss).toEqual({})
  })

  it('has babel skip the browserslist lookup', async () => {
    vi.stubEnv('BROWSERSLIST', 'no such browser query')
    const plugin = await babel({ ...babelOptions, parallel: false })
    const { outputOptions, transform } = plugin
    if (typeof outputOptions !== 'function' || typeof transform !== 'object') throw new Error('unexpected hooks')
    Reflect.apply(outputOptions, { meta: {} }, [{}])
    const fail = (err: { message: string }) => {
      throw new Error(err.message)
    }
    const code = 'export const App = ({ name }: { name: string }) => <p>{name}</p>'
    const out: unknown = await Reflect.apply(transform.handler, { error: fail }, [
      code,
      'App.tsx',
      { moduleType: 'tsx' },
    ])
    expect(out).toHaveProperty('code')
    vi.unstubAllEnvs()
  })
})

describe('strictBundleLog', () => {
  it('raises an ineffective dynamic import to an error, keeping the module name', () => {
    const handler = vi.fn()
    strictBundleLog(true)('warn', ineffective, handler)
    expect(handler).toHaveBeenCalledWith('error', ineffective)
    expect(handler.mock.calls[0][1].message).toContain('src/pages/Foo.tsx')
  })

  it('leaves it a warning outside strict mode', () => {
    const handler = vi.fn()
    strictBundleLog(false)('warn', ineffective, handler)
    expect(handler).toHaveBeenCalledWith('warn', ineffective)
  })

  it('does not touch other codes', () => {
    const handler = vi.fn()
    const other = { code: 'EMPTY_BUNDLE', message: 'x' }
    strictBundleLog(true)('warn', other, handler)
    expect(handler).toHaveBeenCalledWith('warn', other)
  })
})
