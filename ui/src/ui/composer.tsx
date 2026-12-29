import clsx from 'clsx'
import { Send as SendIcon } from 'lucide-react'
import { useContext, useState, type ReactNode } from 'react'

import { clearDraft } from '../lib/drafts'
import { usePanel } from '../lib/route'
import { useAvailable, usePersistent } from '../lib/store'
import { useUploads } from '../pages/steward/issue-form'
import { Cmd, OutwardConfirm } from './cmd'
import { useHeld, type Kept } from './held'
import { UploadThumbs } from './uploads'

// Says whether the message went; only then the draft clears, and an answer to an `ask` keeps the box held.
export type Send = (text: string, files: File[]) => Promise<boolean>

// The box's draft for the buttons in its `actions` slot; `submit` runs one send with the busy state and the clearing.
export type Draft = {
  text: string
  files: File[]
  empty: boolean
  busy: boolean
  submit: (go: Send, kept?: Kept) => void // `kept`: what the caller's own controls sent with it
}

const FIELD = 'w-full [scrollbar-gutter:stable] rounded-lg border border-line px-3 py-2 text-body'

// The one box for writing to an agent: text with pasted or dropped files, ⌘↵ or Send posts it. Without `onSend` the
// buttons in `actions` post. `bare` leaves the frame to the caller, `tight` keeps the narrow inset at wide too.
export function Composer({
  label,
  placeholder,
  onSend,
  sendLabel = 'Send',
  sendTip,
  actions,
  bare,
  tight,
  inline,
  disabled,
  draft: draftKey,
  ask,
}: {
  // Names the box's draft, kept in localStorage and IndexedDB until a send succeeds: one key per form and object.
  draft: string
  label: string
  placeholder?: string
  onSend?: Send
  sendLabel?: string
  sendTip?: (empty: boolean) => string | undefined
  actions?: (d: Draft) => ReactNode
  bare?: boolean
  tight?: boolean
  inline?: boolean // one line high, the buttons beside the field
  // The reason the box takes nothing now: it shows as the placeholder and the title of Send.
  disabled?: string
  // The open ask the buttons in `actions` answer: an ok answer holds the box until it changes. `onSend` never holds.
  ask?: number | string
}) {
  const panel = usePanel()
  const desk = useContext(OutwardConfirm) // an empty box is as high there as its whole placeholder
  const [draftText, setText] = usePersistent('draft:' + draftKey, '')
  const [sending, setSending] = useState(false)
  const uploads = useUploads(true, draftKey)
  const { setFiles, paste, drop } = uploads
  const hold = useHeld(ask)
  // Only an answer of a box keeps files: another holder of the ask leaves this box editable.
  const kept = ask !== undefined && hold.kept?.files ? hold.kept : undefined
  const frozen = !!kept
  const text = kept ? (kept.text ?? '') : draftText
  const files = kept?.files ?? uploads.files
  const thumbs = kept ? (kept.thumbs ?? []) : uploads.thumbs
  const busy = sending || hold.held
  const empty = !!disabled || (!text.trim() && !files.length)
  const can = useAvailable()
  const post = async (go: Send) => {
    const ok = await go(text.trim(), files)
    if (ok) {
      setFiles([])
      void clearDraft(draftKey)
    }
    return ok
  }
  const send = async (go: Send) => {
    if (busy || !can.ok) return
    setSending(true)
    await post(go)
    setSending(false)
  }
  const answer = (go: Send, more?: Kept) => {
    if (busy || !can.ok) return
    void hold.send(() => post(go), { ...more, text, files, thumbs })
  }
  const closed = !!disabled || frozen
  const hint = onSend ? '⌘↵ sends; paste or drop files' : 'paste or drop files'
  const draft: Draft = { text: text.trim(), files, empty, busy, submit: answer }
  const says = disabled ?? [label, placeholder, hint].filter(Boolean).join(' · ')
  // Without the stable gutter a late scrollbar rewraps the text and the field grows over the buttons below.
  const field = (
    <textarea
      value={text}
      onChange={e => setText(e.target.value)}
      onPaste={closed ? undefined : paste}
      onKeyDown={e => {
        if (onSend && e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
          e.preventDefault()
          if (!empty) void send(onSend)
        }
      }}
      rows={inline ? 1 : 2}
      readOnly={frozen}
      disabled={!!disabled}
      placeholder={says}
      aria-label={label}
      className={clsx(
        FIELD,
        'field-sizing-content bg-raised outline-none focus:border-accent',
        inline ? 'block max-h-40 resize-none' : 'min-h-[3.25rem] resize-y',
        desk && 'h-full',
      )}
    />
  )
  const sized = inline ? <div className="min-w-0 flex-1">{field}</div> : field
  return (
    <div
      // A closed box cannot be cleared, so it holds no navigation.
      data-unsent={(!closed && (!!text.trim() || files.length > 0)) || undefined}
      onDrop={closed ? undefined : drop}
      onDragOver={e => {
        if (!closed && e.dataTransfer.types.includes('Files')) e.preventDefault()
      }}
      className={clsx(!bare && 'border-b border-line py-2.5', !bare && (panel || tight ? 'px-3' : 'px-4'))}
    >
      <div className={clsx('flex max-w-[60rem] gap-2', inline ? 'flex-wrap items-center' : 'flex-col')}>
        {desk ? (
          <div className={clsx('grid min-w-0 *:col-start-1 *:row-start-1', inline && 'flex-1')}>
            {field}
            {!text && (
              <div
                aria-hidden
                className={clsx(
                  FIELD,
                  'pointer-events-none invisible overflow-y-hidden break-words whitespace-pre-wrap',
                )}
              >
                {says}
              </div>
            )}
          </div>
        ) : (
          sized
        )}
        <div className={inline ? 'order-last w-full empty:hidden' : 'contents'}>
          <UploadThumbs
            files={files}
            thumbs={thumbs}
            onRemove={f => {
              if (!frozen) setFiles(files.filter(g => g !== f))
            }}
          />
        </div>
        {(onSend || actions) && (
          <div className="flex flex-wrap items-center gap-2">
            {onSend && (
              <Cmd
                cmd=""
                size="md"
                label={sendLabel}
                icon={<SendIcon className="size-3.5" />}
                busy={busy}
                inert={empty}
                title={disabled ?? sendTip?.(empty) ?? (empty ? 'Empty · type a message' : undefined)}
                onPress={() => void send(onSend)}
              />
            )}
            {actions?.(draft)}
          </div>
        )}
      </div>
    </div>
  )
}
