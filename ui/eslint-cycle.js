import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, posix, relative, resolve, sep } from 'node:path'

import ts from 'typescript'

const UI_DIR = import.meta.dirname
const SDK = ['src/sdk/index.ts', 'src/sdk/patrol.ts']
const SYNC_METHODS = new Set(
  'map flatMap filter forEach reduce reduceRight find findIndex findLast findLastIndex some every sort toSorted'.split(
    ' ',
  ),
)
// TS nodes that hold runtime code.
const TS_VALUES = new Set(
  [
    'AsExpression SatisfiesExpression NonNullExpression TypeAssertion InstantiationExpression ParameterProperty',
    'EnumDeclaration EnumBody EnumMember ModuleDeclaration ModuleBlock ExportAssignment',
  ]
    .join(' ')
    .split(' ')
    .map(name => `TS${name}`),
)

function sourcesOnDisk() {
  const out = {}
  for (const entry of readdirSync(join(UI_DIR, 'src'), { recursive: true })) {
    const file = posix.join('src', String(entry).split(sep).join('/'))
    if (/\.tsx?$/.test(file) && statSync(join(UI_DIR, file)).isFile())
      out[file] = readFileSync(join(UI_DIR, file), 'utf8')
  }
  return out
}

function resolveImport(sources, from, spec) {
  if (!spec.startsWith('.')) return undefined
  const base = posix.join(posix.dirname(from), spec)
  return [base, `${base}.ts`, `${base}.tsx`, `${base}/index.ts`, `${base}/index.tsx`].find(f =>
    Object.hasOwn(sources, f),
  )
}

function importsAtRuntime({ importClause: clause }) {
  if (!clause) return true
  if (clause.isTypeOnly) return false
  const named = clause.namedBindings
  if (clause.name || !named || !ts.isNamedImports(named) || !named.elements.length) return true
  return named.elements.some(e => !e.isTypeOnly)
}

function exportsAtRuntime({ isTypeOnly, exportClause: clause }) {
  if (isTypeOnly) return false
  if (!clause || !ts.isNamedExports(clause) || !clause.elements.length) return true
  return clause.elements.some(e => !e.isTypeOnly)
}

function eagerGlob(node) {
  if (!ts.isCallExpression(node) || node.expression.getText() !== 'import.meta.glob') return undefined
  const [first, options] = node.arguments
  if (!first || !options || !ts.isObjectLiteralExpression(options)) return undefined
  const eager = options.properties.some(
    p => ts.isPropertyAssignment(p) && p.name.getText() === 'eager' && p.initializer.kind === ts.SyntaxKind.TrueKeyword,
  )
  if (!eager) return undefined
  const patterns = ts.isArrayLiteralExpression(first) ? [...first.elements] : [first]
  return patterns.filter(p => ts.isStringLiteralLike(p)).map(p => p.text)
}

function globbed(sources, from, patterns) {
  const matches = (file, pattern) => posix.matchesGlob(file, posix.join(posix.dirname(from), pattern))
  const include = patterns.filter(p => p.startsWith('.'))
  const exclude = patterns.filter(p => p.startsWith('!')).map(p => p.slice(1))
  return Object.keys(sources).filter(
    f => f !== from && include.some(p => matches(f, p)) && !exclude.some(p => matches(f, p)),
  )
}

function edgesOf(sources, file) {
  const kind = file.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS
  const tree = ts.createSourceFile(file, sources[file], ts.ScriptTarget.Latest, true, kind)
  const out = new Set()
  const add = spec => {
    const target = resolveImport(sources, file, spec.text)
    if (target) out.add(target)
  }
  for (const s of tree.statements) {
    if (ts.isImportDeclaration(s) && importsAtRuntime(s)) add(s.moduleSpecifier)
    if (ts.isExportDeclaration(s) && s.moduleSpecifier && exportsAtRuntime(s)) add(s.moduleSpecifier)
  }
  const visit = node => {
    const patterns = eagerGlob(node)
    if (patterns) for (const target of globbed(sources, file, patterns)) out.add(target)
    ts.forEachChild(node, visit)
  }
  if (sources[file].includes('import.meta.glob')) visit(tree)
  return out
}

function graphOf(sources) {
  const graph = new Map(Object.keys(sources).map(file => [file, edgesOf(sources, file)]))
  const reached = new Map()
  const reaches = (from, to) => {
    let seen = reached.get(from)
    if (!seen) {
      seen = new Set(graph.get(from))
      for (const file of seen) for (const next of graph.get(file) ?? []) seen.add(next)
      reached.set(from, seen)
    }
    return seen.has(to)
  }
  return { reaches, resolve: (from, spec) => resolveImport(sources, from, spec) }
}

const isFunction = node => /^(FunctionDeclaration|FunctionExpression|ArrowFunctionExpression)$/.test(node.type)

function isCallback(call, node) {
  const { callee } = call
  if (call.type !== 'CallExpression' || callee.type !== 'MemberExpression' || callee.computed) return false
  if (callee.object.name === 'Array' && callee.property.name === 'from') return call.arguments[1] === node
  return SYNC_METHODS.has(callee.property.name) && call.arguments[0] === node
}

function loadChecker(sourceCode) {
  function runsAtLoad(node, seen = new Set()) {
    for (let child = node, parent = node.parent; parent; child = parent, parent = parent.parent) {
      if (isFunction(child)) return functionRuns(child, seen)
      const field = parent.type === 'PropertyDefinition' || parent.type === 'AccessorProperty'
      if (field && !parent.static && parent.value === child) return classConstructed(parent.parent.parent, seen)
    }
    return true
  }

  function functionRuns(fn, seen) {
    if (seen.has(fn)) return false
    seen.add(fn)
    const { parent } = fn
    if (parent.type === 'MethodDefinition')
      return parent.kind === 'constructor' && classConstructed(parent.parent.parent, seen)
    if (parent.type === 'Property' && (parent.method || parent.kind !== 'init')) return false
    if (parent.callee === fn || isCallback(parent, fn)) return runsAtLoad(parent, new Set(seen))
    return usesOf(fn).some(id => {
      const use = id.parent
      return (use.callee === id || isCallback(use, id)) && runsAtLoad(use, new Set(seen))
    })
  }

  function classConstructed(cls, seen) {
    if (seen.has(cls)) return false
    seen.add(cls)
    if (cls.parent.type === 'NewExpression' && cls.parent.callee === cls) return runsAtLoad(cls.parent, new Set(seen))
    return usesOf(cls).some(id => {
      const use = id.parent
      if (use.superClass === id) return classConstructed(use, new Set(seen))
      return use.type === 'NewExpression' && use.callee === id && runsAtLoad(use, new Set(seen))
    })
  }

  // The references to the names a function or class is bound to.
  function usesOf(node) {
    const declarator = node.parent.type === 'VariableDeclarator' && node.parent.init === node ? node.parent : undefined
    return [node, declarator].flatMap(decl => {
      const name = decl?.id?.name
      if (!name) return []
      return sourceCode
        .getDeclaredVariables(decl)
        .filter(v => v.name === name)
        .flatMap(v => v.references.map(r => r.identifier))
    })
  }

  return runsAtLoad
}

function inTypePosition(id) {
  for (let node = id.parent; node; node = node.parent)
    if (node.type.startsWith('TS') && !TS_VALUES.has(node.type)) return true
  return false
}

function inClosingTag(id) {
  let node = id.parent
  while (node.type === 'JSXMemberExpression') node = node.parent
  return node.type === 'JSXClosingElement'
}

export function cycleRule(sources) {
  let graph
  return {
    meta: {
      type: 'problem',
      schema: [],
      messages: { read: '{{file}} reads {{name}} from {{module}} at module load; the two import each other' },
    },
    create(context) {
      graph ??= graphOf(sources ?? sourcesOnDisk())
      const { sourceCode } = context
      const file = relative(UI_DIR, resolve(UI_DIR, context.filename)).split(sep).join('/')
      const runsAtLoad = loadChecker(sourceCode)

      const report = (node, { imported, module }) => {
        const member = node.parent.type.endsWith('MemberExpression') ? node.parent : undefined
        const property = member?.object === node ? member.property.name : undefined
        const name = imported ?? property ?? node.name
        context.report({ node, messageId: 'read', data: { file, name, module } })
      }

      return {
        ImportDeclaration(node) {
          if (node.importKind === 'type') return
          const module = graph.resolve(file, node.source.value)
          if (!SDK.includes(module) || !graph.reaches(file, module) || !graph.reaches(module, file)) return
          for (const specifier of node.specifiers) {
            if (specifier.importKind === 'type') continue
            const [variable] = sourceCode.getDeclaredVariables(specifier)
            const binding = { imported: specifier.imported?.name, module }
            for (const { identifier } of variable.references) {
              if (identifier.parent.type === 'ExportSpecifier' || inClosingTag(identifier)) continue
              if (!inTypePosition(identifier) && runsAtLoad(identifier)) report(identifier, binding)
            }
          }
        },
      }
    },
  }
}

export const cyclePlugin = { rules: { 'no-cycle-load-read': cycleRule() } }
