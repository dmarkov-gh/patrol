import type { ReactNode } from 'react'

import * as DM from '@radix-ui/react-dropdown-menu'
import clsx from 'clsx'
import { Check, MoreHorizontal } from 'lucide-react'
import { Fragment, useEffect, useRef, useState } from 'react'

import { run } from '../lib/api'
import { useAvailable, type StartScope } from '../lib/store'
import { copyToClipboard } from './clipboard'
import { useArm, type CommandCall } from './cmd'

import type { Tone } from '../lib/types'

export type MenuItem = (CommandCall | { cmd?: undefined; args?: undefined }) & {
  label: string
  icon?: ReactNode
  confirm?: string
  tone?: Tone
  href?: string
  onSelect?: () => void
  info?: boolean
  checked?: boolean
  radio?: boolean
  keepOpen?: boolean
  // copy writes this text to the clipboard and keeps the menu open, the item turning to a "Copied" check for a moment.
  copy?: string
  sends?: boolean // an `onSelect` that leads to a command
  start?: StartScope // a `cmd` or `sends` item: disabled, the reason as its title, while useAvailable says no
  disabled?: string // the row is greyed out, this reason as its title
  title?: string // the tip of an enabled row
  opens?: boolean // `onSelect` opens a popover of its own: focus stays there, not back on the trigger
}

// One action of a `⋯` beside buttons: `button` is its visible form, and `⋯` lists it first with the item's icon and label.
// anchor: mounted beside `⋯`, not drawn; id: keeps the button mounted when the label follows a state
export type Act = MenuItem & { button?: ReactNode; anchor?: ReactNode; id?: string }
export type ActList = (Act | false | '' | undefined | null)[]

// The `⋯` items of an action list: the button acts, then the rest minus any that repeat a button's label and command.
export function actMenu(acts: ActList): MenuItem[] {
  const list = acts.filter((x): x is Act => !!x)
  const buttons = list.filter(a => !!a.button)
  const same = (a: Act) =>
    buttons.some(b => b.label === a.label && b.cmd === a.cmd && JSON.stringify(b.args) === JSON.stringify(a.args))
  return [...buttons, ...list.filter(a => !a.button && !same(a))]
}

// The buttons (at most `max`), then `⋯` listing every button first: only with an action beyond them, or `always`; else the empty slot, or nothing with `spacer` off.
export function Actions({
  acts,
  max,
  before,
  spacer = true,
  always,
  onMenuClose,
  onOpenChange,
  triggerClass,
}: {
  acts: ActList
  max?: number
  // Between the buttons and `⋯`.
  before?: ReactNode
  spacer?: boolean
  always?: boolean
  onMenuClose?: (e: Event) => void
  onOpenChange?: (open: boolean) => void
  triggerClass?: string
}) {
  const buttons = acts.filter((a): a is Act => !!a && !!a.button).slice(0, max)
  const rows = actMenu(acts)
  const more = always || rows.length > buttons.length
  return (
    <>
      {buttons.map(a => (
        <Fragment key={a.id ?? a.label}>{a.button}</Fragment>
      ))}
      {acts.map(a => a && a.anchor && <Fragment key={a.id ?? a.label}>{a.anchor}</Fragment>)}
      {before}
      {(more || spacer) && (
        <Menu
          items={more ? rows : []}
          onCloseAutoFocus={onMenuClose}
          onOpenChange={onOpenChange}
          triggerClass={triggerClass}
        />
      )}
    </>
  )
}

export function Menu({
  items,
  trigger,
  title = 'More',
  triggerClass = 'size-7 justify-center',
  align = 'end',
  labelled,
  onCloseAutoFocus,
  onOpenChange,
  panel,
}: {
  items: (MenuItem | false | '' | undefined | null)[]
  trigger?: ReactNode
  title?: string
  triggerClass?: string
  align?: 'start' | 'end'
  labelled?: boolean
  // preventDefault keeps focus from returning to the trigger.
  onCloseAutoFocus?: (e: Event) => void
  onOpenChange?: (open: boolean) => void
  // The content in place of `items`.
  panel?: (close: () => void) => ReactNode
}) {
  const [open, setOpen] = useState(false)
  const opened = useRef(false)
  const list = items.filter((x): x is MenuItem => !!x)
  if (!list.length && !panel) return <span aria-hidden className="size-7 flex-none" />
  return (
    <DM.Root
      modal={false}
      open={panel ? open : undefined}
      onOpenChange={o => {
        if (panel) setOpen(o)
        onOpenChange?.(o)
      }}
    >
      <DM.Trigger asChild>
        <button
          type="button"
          onClick={e => e.stopPropagation()}
          title={title}
          aria-label={labelled ? undefined : title}
          className={clsx(
            'inline-flex cursor-pointer items-center rounded-lg text-mute hover:bg-hover hover:text-fg data-[state=open]:bg-hover',
            triggerClass,
          )}
        >
          {trigger ?? <MoreHorizontal className="size-4" />}
        </button>
      </DM.Trigger>
      <DM.Portal>
        <DM.Content
          align={align}
          sideOffset={6}
          collisionPadding={8}
          onCloseAutoFocus={e => {
            if (opened.current) e.preventDefault()
            else onCloseAutoFocus?.(e)
            opened.current = false
          }}
          onClick={e => e.stopPropagation()}
          className={clsx(
            'z-50 min-w-56 rounded-xl border border-line bg-panel p-1.5 shadow-2xl shadow-black/20 data-[state=open]:animate-[pop_.12s_ease-out]',
            !panel && 'max-w-[min(20rem,var(--radix-dropdown-menu-content-available-width))]',
          )}
        >
          {panel
            ? panel(() => setOpen(false))
            : list.map((it, i) => (
                <MenuRow
                  key={i}
                  it={it}
                  onPick={() => {
                    opened.current = !!it.opens
                  }}
                />
              ))}
        </DM.Content>
      </DM.Portal>
    </DM.Root>
  )
}

const checkRole = (it: MenuItem) => {
  if (it.checked === undefined) return undefined
  return it.radio ? 'menuitemradio' : 'menuitemcheckbox'
}

const COPIED_MS = 1500

function MenuRow({ it, onPick }: { it: MenuItem; onPick: () => void }) {
  const { armed, needs, arm, disarm } = useArm(it.confirm)
  const [copied, setCopied] = useState(false)
  const can = useAvailable(it.start)
  const blocked = (it.sends || (!!it.cmd && !it.onSelect && it.copy === undefined)) && !can.ok
  useEffect(() => {
    if (!copied) return
    const t = setTimeout(() => setCopied(false), COPIED_MS)
    return () => clearTimeout(t)
  }, [copied])
  if (it.info)
    return (
      <DM.Label className="mt-1 border-t border-line px-2.5 py-1.5 pt-1.5 font-mono text-[11.5px] text-faint">
        {it.label}
      </DM.Label>
    )
  const cls = clsx(
    'flex cursor-pointer items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-[13px] outline-none select-none',
    'data-[highlighted]:bg-hover [&>svg]:flex-none',
    it.tone ? ['t-' + it.tone, 'tone'] : armed && 't-fail',
    armed && '!bg-[var(--t)] !text-[var(--on-t)]',
  )
  if (it.href)
    return (
      <DM.Item asChild className={cls}>
        <a
          href={it.href}
          title={it.title}
          target={it.href.startsWith('#') ? undefined : '_blank'}
          rel="noopener noreferrer"
        >
          {it.icon}
          {it.label}
        </a>
      </DM.Item>
    )
  if (blocked || it.disabled)
    return (
      <DM.Item disabled title={it.disabled ?? can.reason} className={clsx(cls, 'cursor-not-allowed opacity-60')}>
        {it.icon}
        {it.label}
      </DM.Item>
    )
  return (
    <DM.Item
      className={cls}
      title={it.title}
      role={checkRole(it)}
      aria-checked={it.checked}
      aria-label={armed ? `${it.label}: ${it.confirm}` : undefined}
      onSelect={e => {
        if (needs) {
          e.preventDefault()
          return arm()
        }
        disarm()
        onPick()
        if (it.keepOpen || it.copy !== undefined) e.preventDefault()
        if (it.copy !== undefined) {
          void copyToClipboard(it.copy, () => setCopied(true))
        } else if (it.onSelect) it.onSelect()
        else if (it.cmd) void run(it.cmd, it.args)
      }}
    >
      {it.checked !== undefined && <Check className={clsx('size-3.5 flex-none', !it.checked && 'invisible')} />}
      {copied ? <Check className="size-4 text-done" /> : it.icon}
      {copied ? 'Copied' : it.label}
    </DM.Item>
  )
}
