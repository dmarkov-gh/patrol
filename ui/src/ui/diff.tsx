import clsx from 'clsx'
import {
  ChevronRight,
  Columns2,
  FilePlus2,
  FileMinus2,
  FileDiff,
  GitCommitHorizontal,
  Rows2,
  TriangleAlert,
} from 'lucide-react'
import { type ReactNode, useMemo, useState } from 'react'

import { usePersistent } from '../lib/store'
import { Tag } from './marks'
import { Pane } from './widget'

import type { Diff, Tone } from '../lib/types'

type Line = { kind: 'add' | 'del' | 'ctx' | 'hunk' | 'note'; text: string; a?: number; b?: number }
type File = {
  path: string
  from?: string
  status: 'added' | 'deleted' | 'renamed' | 'modified'
  binary: boolean
  add: number
  del: number
  lines: Line[]
}

function parsePatch(patch: string): File[] {
  const files: File[] = []
  let f: File | null = null
  let a = 0,
    b = 0
  const rows = patch.split('\n')
  if (rows.at(-1) === '') rows.pop()
  for (const raw of rows) {
    if (raw.startsWith('diff --git ')) {
      const m = raw.match(/^diff --git a\/(.*) b\/(.*)$/)
      f = { path: m?.[2] ?? raw.slice(11), status: 'modified', binary: false, add: 0, del: 0, lines: [] }
      files.push(f)
      continue
    }
    if (!f) continue
    if (raw.startsWith('new file mode')) f.status = 'added'
    else if (raw.startsWith('deleted file mode')) f.status = 'deleted'
    else if (raw.startsWith('rename from ')) {
      f.status = 'renamed'
      f.from = raw.slice(12)
    } else if (raw.startsWith('Binary files')) f.binary = true
    else if (raw.startsWith('@@')) {
      const m = raw.match(/^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@(.*)$/)
      a = Number(m?.[1] ?? 0)
      b = Number(m?.[2] ?? 0)
      f.lines.push({ kind: 'hunk', text: raw })
    } else if (
      raw.startsWith('+++') ||
      raw.startsWith('---') ||
      raw.startsWith('index ') ||
      raw.startsWith('similarity') ||
      raw.startsWith('rename to') ||
      raw.startsWith('old mode') ||
      raw.startsWith('new mode')
    ) {
      continue
    } else if (raw.startsWith('+')) {
      f.lines.push({ kind: 'add', text: raw.slice(1), b: b++ })
      f.add++
    } else if (raw.startsWith('-')) {
      f.lines.push({ kind: 'del', text: raw.slice(1), a: a++ })
      f.del++
    } else if (raw.startsWith('\\')) f.lines.push({ kind: 'note', text: raw })
    else if (f.lines.length) f.lines.push({ kind: 'ctx', text: raw.slice(1), a: a++, b: b++ })
  }
  return files
}

// What a patch adds and removes in total.
export function patchCounts(patch: string) {
  const files = parsePatch(patch)
  return { add: files.reduce((n, f) => n + f.add, 0), del: files.reduce((n, f) => n + f.del, 0) }
}

// The files a patch changes, in order.
export const patchFiles = (patch: string) =>
  parsePatch(patch).map(({ path, from, status, add, del }) => ({ path, from, status, add, del }))

// `+N −N`; a zero is muted.
export function Counts({ add, del, className }: { add: number; del: number; className?: string }) {
  return (
    <span className={clsx('font-mono whitespace-nowrap', className)}>
      <span className={add ? 'text-done' : 'text-faint'}>+{add}</span>{' '}
      <span className={del ? 'text-fail' : 'text-faint'}>−{del}</span>
    </span>
  )
}

const statusIcon = { added: FilePlus2, deleted: FileMinus2, renamed: FileDiff, modified: FileDiff }
const statusTone = { added: 't-done', deleted: 't-fail', renamed: 't-claude', modified: 't-work' }
const statusTag: Record<File['status'], Tone> = { added: 'done', deleted: 'fail', renamed: 'idle', modified: 'idle' }

function ModeToggle({ mode, onChange }: { mode: 'unified' | 'split'; onChange: (m: 'unified' | 'split') => void }) {
  return (
    <div className="flex overflow-hidden rounded-lg border border-line">
      {(['unified', 'split'] as const).map(m => (
        <button
          key={m}
          type="button"
          onClick={() => onChange(m)}
          title={m}
          aria-label={m}
          aria-pressed={mode === m}
          className={clsx('h-7 cursor-pointer px-2', mode === m ? 'bg-hover text-fg' : 'text-faint hover:text-fg')}
        >
          {m === 'unified' ? <Rows2 className="size-3.5" /> : <Columns2 className="size-3.5" />}
        </button>
      ))}
    </div>
  )
}

function Commits({ diff, className }: { diff: Diff; className?: string }) {
  return (
    <ol className={clsx('flex flex-col', className)}>
      {diff.commits.map(c => (
        <li key={c.sha} className="flex items-center gap-2 text-[12.5px]">
          <GitCommitHorizontal className="size-3.5 text-faint" />
          <span className="font-mono text-[11.5px] text-accent">{c.sha}</span>
          <span className="truncate">{c.subject}</span>
          <span className="ml-auto text-[11.5px] whitespace-nowrap text-faint">{c.author}</span>
        </li>
      ))}
    </ol>
  )
}

function DiffTags({ diff, className }: { diff: Diff; className?: string }) {
  return (
    <div className={clsx('flex flex-wrap gap-1.5', className)}>
      {diff.dirty && <Tag tone="idle">uncommitted edits included</Tag>}
      {(diff.untracked?.length ?? 0) > 0 && (
        <Tag tone="idle" title={diff.untracked.join('\n')}>
          {diff.untracked.length} untracked, not shown
        </Tag>
      )}
      {!diff.commits?.length && !diff.dirty && <Tag>no commits yet</Tag>}
      {diff.truncated && (
        <Tag tone="fail">
          <TriangleAlert className="size-3" /> truncated
        </Tag>
      )}
    </div>
  )
}

// A worktree's diff card in the wide tab: branch line, commits and each file's hunks; `scope` joins the header.
export function DiffPane({ diff, scope }: { diff: Diff; scope?: ReactNode }) {
  const files = useMemo(() => parsePatch(diff.patch), [diff.patch])
  const [mode, setMode] = usePersistent<'unified' | 'split'>('diff:mode', 'unified')
  const [folded, setFolded] = useState<Record<string, boolean>>({})
  const add = files.reduce((n, f) => n + f.add, 0),
    del = files.reduce((n, f) => n + f.del, 0)
  return (
    <Pane
      className="min-h-[15.5rem] flex-1"
      title="Diff"
      count={
        <>
          <span className="font-mono text-mute">{diff.repo.slice(diff.repo.lastIndexOf('/') + 1)}</span>{' '}
          <Counts add={add} del={del} /> · {files.length} files
        </>
      }
      right={
        <>
          {scope}
          <ModeToggle mode={mode} onChange={setMode} />
        </>
      }
    >
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 border-b border-line px-3 py-2 text-[12px]">
        <span className="font-mono text-mute">
          {diff.repo} ⎇ {diff.branch}
        </span>
        <span className="text-faint">
          {diff.scope === 'round' ? 'since push' : 'from'} {diff.base}
        </span>
        <DiffTags diff={diff} className="ml-auto" />
      </div>
      {(diff.commits?.length ?? 0) > 0 && <Commits diff={diff} className="gap-1.5 border-b border-line px-3 py-2" />}
      {files.map(f => (
        <div key={f.path} id={'f:' + f.path} className="min-w-0 scroll-mt-2 border-b border-line last:border-b-0">
          <button
            type="button"
            onClick={() => setFolded({ ...folded, [f.path]: !folded[f.path] })}
            className="flex h-9 w-full cursor-pointer items-center gap-2 bg-raised px-3 text-left"
          >
            <ChevronRight
              className={clsx('size-3.5 text-faint transition-transform', !folded[f.path] && 'rotate-90')}
            />
            <span className="truncate font-mono text-[12px]">
              {f.from ? f.from + ' → ' : ''}
              {f.path}
            </span>
            <Tag tone={statusTag[f.status]}>{f.status}</Tag>
            <span className="flex-1" />
            <Counts add={f.add} del={f.del} className="text-[11px]" />
          </button>
          {!folded[f.path] && <FileBody file={f} mode={mode} />}
        </div>
      ))}
      {!files.length && (
        <p className="px-3 py-6 text-center text-[12.5px] text-faint">No changes against {diff.base}.</p>
      )}
    </Pane>
  )
}

// `bare` drops the cards for a panel; `hunks` also each file's name line; `mark` notes a file under that line;
// `fold` starts the files folded.
export function DiffView({
  diff,
  bare,
  hunks,
  mark,
  fold,
}: {
  diff: Diff
  bare?: boolean
  hunks?: boolean
  mark?: (path: string) => ReactNode
  fold?: boolean
}) {
  const files = useMemo(() => parsePatch(diff.patch), [diff.patch])
  const [mode, setMode] = usePersistent<'unified' | 'split'>('diff:mode', 'unified')
  const [folded, setFolded] = useState<Record<string, boolean>>({})
  const isFolded = (path: string) => folded[path] ?? !!fold
  const add = files.reduce((n, f) => n + f.add, 0),
    del = files.reduce((n, f) => n + f.del, 0)
  if ((bare || hunks) && fold && !hunks)
    return (
      <div className="flex flex-col gap-2">
        {files.map(f => (
          <div key={f.path} className="min-w-0">
            <button
              type="button"
              aria-expanded={!isFolded(f.path)}
              onClick={() => setFolded({ ...folded, [f.path]: !isFolded(f.path) })}
              className="flex w-full min-w-0 cursor-pointer items-center gap-1.5 py-1 text-left font-mono text-[11.5px] text-mute"
            >
              <ChevronRight
                className={clsx('size-3.5 flex-none text-faint transition-transform', !isFolded(f.path) && 'rotate-90')}
              />
              <span className="min-w-0 truncate" title={f.path}>
                {f.path}
              </span>
              <Counts add={f.add} del={f.del} className="flex-none" />
            </button>
            <MarkSlot note={mark?.(f.path)} className="pb-1.5" />
            {!isFolded(f.path) &&
              (f.binary ? <div className="py-2 text-faint">binary file</div> : <Unified lines={f.lines} wrap />)}
          </div>
        ))}
      </div>
    )
  if (bare || hunks)
    return (
      <div className="flex flex-col gap-2">
        {files.map(f => (
          <div key={f.path} className="min-w-0">
            {!hunks && (
              <div className="flex min-w-0 items-baseline gap-2 py-1 font-mono text-[11.5px] text-mute">
                <span className="min-w-0 truncate" title={f.path}>
                  {f.path}
                </span>
                <Counts add={f.add} del={f.del} className="flex-none" />
              </div>
            )}
            {!hunks && <MarkSlot note={mark?.(f.path)} className="pb-1.5" />}
            {f.binary ? <div className="py-2 text-faint">binary file</div> : <Unified lines={f.lines} wrap />}
          </div>
        ))}
      </div>
    )
  return (
    <div className="flex flex-col gap-4">
      <div className="card p-4">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-mono text-[12px] text-mute">
            {diff.repo} ⎇ {diff.branch}
          </span>
          <span className="text-[12px] text-faint">
            {diff.scope === 'round' ? 'since push' : 'from'} {diff.base}
          </span>
          <span className="flex-1" />
          <span className="font-mono text-[12px]">
            <Counts add={add} del={del} /> · {files.length} files
          </span>
          <ModeToggle mode={mode} onChange={setMode} />
        </div>
        {(diff.commits?.length ?? 0) > 0 && <Commits diff={diff} className="mt-3 gap-1" />}
        <DiffTags diff={diff} className="mt-3" />
      </div>

      <div className="grid grid-cols-[minmax(0,1fr)] items-start gap-4 @5xl:grid-cols-[15rem_minmax(0,1fr)]">
        <nav className="card hidden max-h-[70vh] overflow-auto p-2 @5xl:sticky @5xl:top-2 @5xl:block">
          {files.map(f => {
            const Icon = statusIcon[f.status]
            return (
              <button
                key={f.path}
                type="button"
                onClick={() => {
                  document.getElementById('f:' + f.path)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
                }}
                className="flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left text-[12px] hover:bg-hover"
                title={f.path}
              >
                <Icon className={clsx('tone size-3.5 flex-none', statusTone[f.status])} />
                <span className="flex-1 truncate font-mono text-[11.5px]">{f.path.split('/').pop()}</span>
                <Counts add={f.add} del={f.del} className="text-[10.5px]" />
              </button>
            )
          })}
        </nav>
        <div className="flex min-w-0 flex-col gap-3">
          {files.map(f => (
            <div key={f.path} id={'f:' + f.path} className="card scroll-mt-16 overflow-hidden">
              <button
                type="button"
                onClick={() => setFolded({ ...folded, [f.path]: !isFolded(f.path) })}
                className="sticky top-0 z-[1] flex h-9 w-full cursor-pointer items-center gap-2 border-b border-line bg-raised px-3 text-left"
              >
                <ChevronRight
                  className={clsx('size-3.5 text-faint transition-transform', !isFolded(f.path) && 'rotate-90')}
                />
                <span className="truncate font-mono text-[12px]">
                  {f.from ? f.from + ' → ' : ''}
                  {f.path}
                </span>
                <Tag tone={statusTag[f.status]}>{f.status}</Tag>
                <span className="flex-1" />
                <Counts add={f.add} del={f.del} className="text-[11px]" />
              </button>
              <MarkSlot note={mark?.(f.path)} className="border-b border-line px-3 py-1.5" />
              {!isFolded(f.path) && <FileBody file={f} mode={mode} />}
            </div>
          ))}
          {!files.length && (
            <div className="card px-4 py-10 text-center text-faint">No changes against {diff.base}.</div>
          )}
        </div>
      </div>
    </div>
  )
}

const MarkSlot = ({ note, className }: { note: ReactNode; className: string }) =>
  note ? <div className={className}>{note}</div> : null

function FileBody({ file, mode }: { file: File; mode: 'unified' | 'split' }) {
  if (file.binary) return <div className="px-4 py-3 text-faint">binary file</div>
  if (mode === 'split') return <Split lines={file.lines} />
  return <Unified lines={file.lines} />
}

const num = 'gut select-none text-right pr-2 pl-2 w-[3.2rem] min-w-[3.2rem] align-top'
const rowClass: Partial<Record<Line['kind'], string>> = { add: 'diff-add', del: 'diff-del' }
const sign: Partial<Record<Line['kind'], string>> = { add: '+', del: '−' }

function Unified({ lines, wrap }: { lines: Line[]; wrap?: boolean }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full border-collapse font-mono text-[12px] leading-[1.55]">
        <tbody>
          {lines.map((l, i) =>
            l.kind === 'hunk' || l.kind === 'note' ? (
              <tr key={i} className="diff-hunk">
                <td colSpan={3} className="px-3 py-0.5 text-[11.5px]">
                  {l.text}
                </td>
              </tr>
            ) : (
              <tr key={i} className={rowClass[l.kind]}>
                <td className={clsx(num, wrap ? 'text-mute' : 'text-faint')}>{l.a ?? ''}</td>
                <td className={clsx(num, wrap ? 'text-mute' : 'text-faint')}>{l.b ?? ''}</td>
                <td
                  className={clsx(
                    'pr-4',
                    wrap
                      ? 'pl-[calc(1ch+1rem)] indent-[calc(-1ch-0.5rem)] break-words whitespace-pre-wrap'
                      : 'pl-2 whitespace-pre',
                  )}
                >
                  <span className="mr-2 text-faint select-none">{sign[l.kind] ?? ' '}</span>
                  {l.text}
                </td>
              </tr>
            ),
          )}
        </tbody>
      </table>
    </div>
  )
}

// Split pairs each run of removals with the additions that follow it.
function Split({ lines }: { lines: Line[] }) {
  const rows: { l?: Line; r?: Line; hunk?: string }[] = []
  for (let i = 0; i < lines.length;) {
    const l = lines[i]
    if (l.kind === 'hunk' || l.kind === 'note') {
      rows.push({ hunk: l.text })
      i++
      continue
    }
    if (l.kind === 'ctx') {
      rows.push({ l, r: l })
      i++
      continue
    }
    const dels: Line[] = [],
      adds: Line[] = []
    while (i < lines.length && lines[i].kind === 'del') dels.push(lines[i++])
    while (i < lines.length && lines[i].kind === 'add') adds.push(lines[i++])
    for (let k = 0; k < Math.max(dels.length, adds.length); k++) rows.push({ l: dels[k], r: adds[k] })
  }
  const cell = (x: Line | undefined, side: 'a' | 'b') => (
    <>
      <td className={clsx(num, x?.kind === 'add' && 'diff-add', x?.kind === 'del' && 'diff-del')}>{x?.[side] ?? ''}</td>
      <td
        className={clsx(
          'w-1/2 max-w-0 overflow-hidden pr-3 pl-2 text-ellipsis whitespace-pre',
          x?.kind === 'add' && 'diff-add',
          x?.kind === 'del' && 'diff-del',
          !x && 'bg-hover/50',
        )}
      >
        {x?.text}
      </td>
    </>
  )
  return (
    <div className="overflow-x-auto">
      <table className="w-full table-fixed border-collapse font-mono text-[12px] leading-[1.55]">
        <colgroup>
          <col className="w-[3.2rem]" />
          <col />
          <col className="w-[3.2rem]" />
          <col />
        </colgroup>
        <tbody>
          {rows.map((r, i) =>
            r.hunk !== undefined ? (
              <tr key={i} className="diff-hunk">
                <td colSpan={4} className="px-3 py-0.5 text-[11.5px]">
                  {r.hunk}
                </td>
              </tr>
            ) : (
              <tr key={i}>
                {cell(r.l, 'a')}
                {cell(r.r, 'b')}
              </tr>
            ),
          )}
        </tbody>
      </table>
    </div>
  )
}
