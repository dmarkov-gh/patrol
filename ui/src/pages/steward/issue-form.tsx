import clsx from 'clsx'
import { ChevronsUpDown, Send, X } from 'lucide-react'
import { useEffect, useRef, useState, type ClipboardEvent, type DragEvent, type ReactNode } from 'react'
import { toast } from 'sonner'

import { CategoryBug, CategoryFriction } from '../../api/tracker'
import { newIssue } from '../../lib/api'
import { clearDraft, loadFiles, saveFiles } from '../../lib/drafts'
import { usePersistent } from '../../lib/store'
import { ISSUE_CATEGORIES, type IssueCategory } from '../../lib/types'
import { Cmd, oneOf } from '../../ui/cmd'
import { FormKeys } from '../../ui/form-keys'
import { UploadThumbs } from '../../ui/uploads'
import { dataUrl } from '../../ui/viewer'

const MAX_ISSUE = 8000
const MAX_IMAGES = 6
const MAX_IMAGE = 5 << 20
const MAX_DOC = 256 << 10
const MAX_DOCS = 6
const isImage = (f: File) => f.type.startsWith('image/')
const MAIN_KINDS = [
  { kind: CategoryFriction, tone: 't-accent' },
  { kind: CategoryBug, tone: 't-fail' },
] as const
const OTHER_KINDS = ISSUE_CATEGORIES.filter(k => !MAIN_KINDS.some(m => m.kind === k))
export const bytes = (t: string) => new TextEncoder().encode(t).length
export const field = 'rounded-lg border border-line bg-raised px-3 text-body outline-none focus:border-accent'
export const area = field + ' w-full py-2 resize-y'
export const grow = 'field-sizing-content min-h-[5.5rem] max-h-[18rem] overflow-y-auto'

export function FormShell({
  title,
  onClose,
  onDrop,
  unsent,
  children,
}: {
  title: ReactNode
  onClose: () => void
  onDrop?: (e: DragEvent) => void
  unsent?: boolean // holds keyboard navigation
  children: ReactNode
}) {
  return (
    <div
      data-unsent={unsent || undefined}
      onDrop={onDrop}
      onDragOver={
        onDrop &&
        (e => {
          if (e.dataTransfer.types.includes('Files')) e.preventDefault()
        })
      }
      className="flex min-w-0 flex-col gap-2 rounded-xl border border-line bg-panel p-3"
    >
      <div className="flex items-center gap-2">
        <div className="flex-1 text-12h font-semibold">{title}</div>
        <button
          type="button"
          title="Close"
          aria-label="Close"
          onClick={onClose}
          data-desk-close
          className="grid size-6 cursor-pointer place-items-center rounded-lg text-mute outline-none hover:bg-hover hover:text-fg focus-visible:ring-2 focus-visible:ring-accent"
        >
          <X className="size-3.5" />
        </button>
      </div>
      {children}
    </div>
  )
}

// With a `key` the files live in IndexedDB too and come back after a reload.
export function useUploads(docs = false, key?: string) {
  const [files, setFiles] = useState<File[]>([])
  const [thumbs, setThumbs] = useState<string[]>([])
  const loaded = useRef(!key)
  useEffect(() => {
    if (!key) return
    let live = true
    loaded.current = false
    void loadFiles(key).then(got => {
      if (!live) return
      if (got.length) setFiles(cur => (cur.length ? cur : got))
      loaded.current = true
    })
    return () => {
      live = false
    }
  }, [key])
  useEffect(() => {
    if (key && loaded.current) void saveFiles(key, files)
  }, [key, files])
  useEffect(() => {
    let live = true
    void Promise.all(files.map(f => (isImage(f) ? dataUrl(f) : ''))).then(t => live && setThumbs(t))
    return () => {
      live = false
    }
  }, [files])
  const add = (list: File[]) => {
    const pics = list.filter(isImage)
    const rest = docs ? list.filter(f => !isImage(f)) : []
    const png = pics.filter(f => f.type === 'image/png' || f.type === 'image/jpeg')
    if (png.length < pics.length || (!docs && pics.length < list.length)) toast.error('only png and jpeg images')
    const ok = png.filter(f => f.size <= MAX_IMAGE)
    if (ok.length < png.length) toast.error('an image is over 5 MB')
    const okDocs = rest.filter(f => f.size <= MAX_DOC)
    if (okDocs.length < rest.length) toast.error('a document is over 256 KB')
    const have = (t: boolean) => files.filter(f => isImage(f) === t).length
    if (have(true) + ok.length > MAX_IMAGES) toast.error('at most ' + MAX_IMAGES + ' images')
    if (have(false) + okDocs.length > MAX_DOCS) toast.error('at most ' + MAX_DOCS + ' documents')
    const next = [...ok.slice(0, MAX_IMAGES - have(true)), ...okDocs.slice(0, MAX_DOCS - have(false))]
    if (next.length) setFiles(cur => [...cur, ...next])
  }
  const paste = (e: ClipboardEvent) => {
    const got = [...e.clipboardData.items]
      .filter(it => it.type.startsWith('image/'))
      .flatMap(it => it.getAsFile() ?? [])
    if (got.length) {
      e.preventDefault()
      add(got)
    }
  }
  const drop = (e: DragEvent) => {
    if (!e.dataTransfer.types.includes('Files')) return
    e.preventDefault()
    add([...e.dataTransfer.files])
  }
  return { files, setFiles, thumbs, add, paste, drop }
}

function issueReason(n: number) {
  if (n === 0) return 'No text'
  if (n > MAX_ISSUE) return `Text is over ${MAX_ISSUE} bytes`
  return undefined
}

type IssueFormProps = {
  onClose: () => void
  onFiled?: (id: number) => void
  escapes?: boolean // Esc calls `onClose`, not the dialog around it
}

export function IssueForm({ onClose, onFiled, escapes }: IssueFormProps) {
  const [kind, setKind] = usePersistent<IssueCategory>('draft:issue:new:picked', CategoryFriction)
  const other = oneOf(OTHER_KINDS, kind)
  const [text, setText] = usePersistent('draft:issue:new', '')
  const [busy, setBusy] = useState(false)
  const { files, setFiles, thumbs, paste, drop } = useUploads(true, 'issue:new')
  const n = bytes(text.trim())
  const reason = issueReason(n)
  const send = async () => {
    setBusy(true)
    const done = await newIssue(kind, text, files)
    setBusy(false)
    if (done !== false) {
      setFiles([])
      void clearDraft('issue:new:picked')
      void clearDraft('issue:new')
      if (onFiled) onFiled(done)
      else onClose()
    }
  }
  const form = (
    <FormShell title="New issue" onClose={onClose} onDrop={drop} unsent={!!text.trim() || files.length > 0}>
      <div className="flex max-w-[60rem] flex-col gap-2">
        <textarea
          value={text}
          onChange={e => setText(e.target.value)}
          onPaste={paste}
          rows={4}
          placeholder="What is wrong, or what is missing; paste or drop screenshots and files"
          className={clsx(area, grow)}
        />
        <UploadThumbs files={files} thumbs={thumbs} onRemove={f => setFiles(files.filter(g => g !== f))} />
        <div className="flex flex-wrap items-center gap-3">
          <div data-form-row className="contents">
            <div role="radiogroup" aria-label="Kind" className="flex gap-2">
              {MAIN_KINDS.map(m => (
                <button
                  key={m.kind}
                  type="button"
                  role="radio"
                  aria-checked={m.kind === kind}
                  onClick={() => setKind(m.kind)}
                  className={clsx(
                    m.tone,
                    'h-8 cursor-pointer rounded-lg border px-3 text-12 outline-none focus-visible:ring-2 focus-visible:ring-accent/60 phone:h-[44px]',
                    m.kind === kind ? 'chip-t border-(--t) font-semibold' : 'tone border-line hover:bg-hover',
                  )}
                >
                  {m.kind}
                </button>
              ))}
            </div>
            <span className="relative flex">
              <select
                aria-label="Other kind"
                value={other ?? ''}
                onChange={e => {
                  const picked = oneOf(OTHER_KINDS, e.target.value)
                  if (picked) setKind(picked)
                }}
                // WebKit ignores a height on a native menulist.
                className={clsx(
                  'h-8 cursor-pointer rounded-lg border px-2 text-12 outline-none focus:border-accent/60 phone:h-[44px] phone:appearance-none phone:pr-8',
                  other ? 'border-fg bg-hover font-semibold' : 'border-line bg-bg text-mute',
                )}
              >
                <option value="" disabled>
                  other
                </option>
                {OTHER_KINDS.map(k => (
                  <option key={k} value={k}>
                    {k}
                  </option>
                ))}
              </select>
              <ChevronsUpDown
                aria-hidden
                className="pointer-events-none absolute top-1/2 right-2 hidden size-4 -translate-y-1/2 phone:block"
              />
            </span>
          </div>
          <span data-form-send className="contents">
            <Cmd
              cmd=""
              onPress={() => void send()}
              solid
              size="md"
              tone="accent"
              icon={<Send className="size-3.5" />}
              label="File issue"
              busy={busy}
              inert={!!reason}
              title={reason}
            />
          </span>
          <span className="flex gap-3 text-meta tabular-nums">
            <span className={n > MAX_ISSUE ? 't-fail tone' : 'text-faint'}>
              {n} / {MAX_ISSUE} bytes
            </span>
            <span className="text-faint">
              {files.length} {files.length === 1 ? 'file' : 'files'}
            </span>
          </span>
        </div>
      </div>
    </FormShell>
  )
  return (
    <FormKeys send="file" esc={escapes ? 'back' : 'close'} onEscape={escapes ? onClose : undefined}>
      {form}
    </FormKeys>
  )
}
