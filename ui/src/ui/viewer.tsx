import clsx from 'clsx'
import { ArrowUpRight, ChevronLeft, ChevronRight, ExternalLink, Loader2, X } from 'lucide-react'
import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'

import { Md } from './chat'
import { usePanel } from '../lib/route'
import { Cmd } from './cmd'

import type { Attachment } from '../lib/types'

export const dataUrl = (f: Blob) =>
  new Promise<string>(res => {
    const r = new FileReader()
    r.onload = () => res(String(r.result))
    r.onerror = () => res('')
    r.readAsDataURL(f)
  })

const btn =
  'inline-flex items-center justify-center size-8 rounded-lg text-fg hover:bg-hover transition-colors aria-disabled:opacity-40 aria-disabled:cursor-not-allowed aria-disabled:hover:bg-transparent cursor-pointer'

function DocBody({ url }: { url: string }) {
  const [text, setText] = useState<string | null>(null)
  useEffect(() => {
    let live = true
    void fetch(url)
      .then(r => (r.ok ? r.text() : 'Cannot load the document.'))
      .catch(() => 'Cannot load the document.')
      .then(t => {
        if (live) setText(t)
      })
    return () => {
      live = false
    }
  }, [url])
  if (text === null) return <Loader2 className="m-auto size-5 animate-spin text-mute" />
  return <Doc text={text} />
}

const Doc = ({ text }: { text: string }) => <Md className="w-full px-4 py-3 text-[13px]">{text}</Md>

// An in-page overlay over an issue's attachments; n is 1-based, `onStep` and `onClose` change the route.
export function Viewer(props: ViewerProps) {
  return <ViewerBody key={props.n} {...props} />
}

type ViewerProps = {
  items: Attachment[]
  n: number
  onStep: (n: number) => void
  onClose: () => void
  wideArg?: string
  phone?: boolean // Prev and Next in a bar at the thumb, no raw file and no wide tab
}

type Steps = { prev?: () => void; next?: () => void }

const phoneStep =
  'flex min-h-11 cursor-pointer items-center gap-1 px-1 text-[14px] text-accent aria-disabled:cursor-default aria-disabled:text-faint'

function PhoneBar({ prev, next }: Steps) {
  return (
    <div className="flex flex-none items-center justify-between border-t border-line px-3 py-1 pb-[calc(0.25rem+var(--safe-bottom))]">
      <button
        type="button"
        aria-label="Previous"
        aria-disabled={!prev || undefined}
        onClick={prev}
        className={phoneStep}
      >
        <ChevronLeft className="size-4" /> Prev
      </button>
      <button type="button" aria-label="Next" aria-disabled={!next || undefined} onClick={next} className={phoneStep}>
        Next <ChevronRight className="size-4" />
      </button>
    </div>
  )
}

function PhoneHead({ name, at, onClose }: { name: string; at: string; onClose: () => void }) {
  return (
    <div className="flex min-h-11 flex-none items-center gap-2 border-b border-line pt-[var(--safe-top)] pr-1 pl-3">
      <span className="flex min-w-0 flex-1 font-mono text-[12px] text-mute">
        <span className="min-w-0 truncate">{name}</span>
        <span className="flex-none tabular-nums">&nbsp;· {at}</span>
      </span>
      <button
        type="button"
        aria-label="Close"
        onClick={onClose}
        className="grid size-11 flex-none cursor-pointer place-items-center"
      >
        <X className="size-4" />
      </button>
    </div>
  )
}

function DeskHead({
  it,
  at,
  wideArg,
  onClose,
  prev,
  next,
}: Steps & { it: Attachment; at: string; wideArg?: string; onClose: () => void }) {
  return (
    <div className="flex h-[49px] flex-none items-center gap-2 border-b border-line bg-bg px-3">
      <button
        type="button"
        title="Previous"
        aria-label="Previous"
        aria-disabled={!prev || undefined}
        onClick={prev}
        className={btn}
      >
        <ChevronLeft className="size-4" />
      </button>
      <span className="flex-none text-[12px] text-mute tabular-nums">{at}</span>
      <button
        type="button"
        title="Next"
        aria-label="Next"
        aria-disabled={!next || undefined}
        onClick={next}
        className={btn}
      >
        <ChevronRight className="size-4" />
      </button>
      <span className="min-w-0 flex-1 truncate text-[12.5px] font-medium">{it.name}</span>
      {wideArg && (
        <Cmd
          cmd="wide"
          args={{ route: wideArg }}
          size="md"
          icon={<ArrowUpRight className="size-4" />}
          label="Open wide"
          ariaLabel="Open wide"
          title="Open this view as a wide tab"
        />
      )}
      {!it.local && (
        <a
          href={it.url}
          target="_blank"
          rel="noreferrer"
          title="Open the raw file"
          aria-label="Open the raw file"
          className={btn}
        >
          <ExternalLink className="size-4" />
        </a>
      )}
      <button type="button" title="Close" aria-label="Close" onClick={onClose} className={btn}>
        <X className="size-4" />
      </button>
    </div>
  )
}

function ViewerBody({ items, n, onStep, onClose, wideArg, phone }: ViewerProps) {
  const root = useRef<HTMLDivElement>(null)
  const [zoom, setZoom] = useState(false)
  const scroller = useRef<HTMLDivElement>(null)
  const img = useRef<HTMLImageElement>(null)
  const anchor = useRef<{ fx: number; fy: number; cx: number; cy: number } | null>(null)
  const panel = usePanel()
  const it = items[n - 1]
  const prev = n > 1 ? n - 1 : undefined
  const next = n < items.length ? n + 1 : undefined

  useEffect(() => {
    const was = document.activeElement instanceof HTMLElement ? document.activeElement : null
    root.current?.focus()
    return () => was?.focus()
  }, [])

  // Escape does what Close does, whatever holds the focus.
  const close = useEffectEvent(onClose)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return
      e.preventDefault()
      close()
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [])

  useLayoutEffect(() => {
    const a = anchor.current,
      sc = scroller.current,
      im = img.current
    anchor.current = null
    if (!a || !sc || !im) return
    sc.scrollLeft = a.fx * im.offsetWidth - a.cx
    sc.scrollTop = a.fy * im.offsetHeight - a.cy
  }, [zoom])

  if (!it) return null

  const at = `${n} / ${items.length}`
  const steps: Steps = {
    prev: prev === undefined ? undefined : () => onStep(prev),
    next: next === undefined ? undefined : () => onStep(next),
  }

  const toggleZoom = (e: React.MouseEvent) => {
    e.stopPropagation()
    const sc = scroller.current?.getBoundingClientRect()
    const r = img.current?.getBoundingClientRect()
    if (!sc || !r) return
    const keyboard = e.detail === 0
    const x = keyboard ? r.left + r.width / 2 : e.clientX
    const y = keyboard ? r.top + r.height / 2 : e.clientY
    anchor.current = {
      fx: (x - r.left) / r.width,
      fy: (y - r.top) / r.height,
      cx: x - sc.left,
      cy: y - sc.top,
    }
    setZoom(!zoom)
  }

  const key = (e: React.KeyboardEvent) => {
    if (e.key === 'Escape') return
    e.stopPropagation()
    if (e.key === 'ArrowLeft' && prev) onStep(prev)
    else if (e.key === 'ArrowRight' && next) onStep(next)
    else if (e.key === 'Tab') {
      const f = [
        ...(root.current?.querySelectorAll<HTMLElement>('a[href],button:not([disabled],[aria-disabled])') ?? []),
      ]
      if (!f.length) return e.preventDefault()
      const at = f.findIndex(x => x === document.activeElement)
      let to = at === f.length - 1 ? 0 : at + 1
      if (e.shiftKey) to = at <= 0 ? f.length - 1 : at - 1
      e.preventDefault()
      f[to].focus()
    } else return
    if (e.key !== 'Tab') e.preventDefault()
  }

  return createPortal(
    <div role="presentation" onKeyDown={key} className="fixed inset-0 z-50">
      <div
        ref={root}
        role="dialog"
        aria-modal="true"
        aria-label={it.name}
        tabIndex={-1}
        className="flex size-full flex-col bg-bg outline-none"
      >
        {phone ? (
          <PhoneHead name={it.name} at={at} onClose={onClose} />
        ) : (
          <DeskHead it={it} at={at} wideArg={wideArg} onClose={onClose} {...steps} />
        )}
        <div
          ref={scroller}
          role="presentation"
          onClick={e => {
            e.stopPropagation()
            if (e.target === e.currentTarget) onClose()
          }}
          className={clsx(
            'flex min-h-0 flex-1 overflow-auto',
            it.kind === 'image' ? !zoom && 'items-center justify-center' : 'items-start',
            (it.kind === 'doc' || !zoom) && (panel ? 'p-2' : 'p-4'),
          )}
        >
          {it.kind === 'image' ? (
            <button type="button" onClick={toggleZoom} className="group contents">
              <img
                ref={img}
                src={it.url}
                alt={it.name}
                className={clsx(
                  'rounded-md group-focus-visible:outline-2 group-focus-visible:outline-accent',
                  zoom ? 'm-auto max-w-none cursor-zoom-out' : 'max-h-full max-w-full cursor-zoom-in object-contain',
                )}
              />
            </button>
          ) : (
            <div className="mx-auto flex min-h-24 w-full max-w-3xl rounded-lg border border-line bg-panel">
              {it.text === undefined ? <DocBody key={it.url} url={it.url} /> : <Doc text={it.text} />}
            </div>
          )}
        </div>
        {phone && <PhoneBar {...steps} />}
      </div>
    </div>,
    document.body,
  )
}
