import type { ReactNode } from 'react'

import clsx from 'clsx'
import { AppWindow } from 'lucide-react'

import { onTailnet, onView } from '../lib/entry'
import { useBoard } from '../lib/store'
import { Cmd } from './cmd'

import type { LivePage } from '../api/tracker'
import type { Act } from './menu'

const LABEL = 'Open live page'

function titleOf({ state, reason }: LivePage): string {
  if (state === 'up') return 'The issue’s own page, on its worktree’s code over the demo data'
  if (state === 'starting') return 'The live page is starting'
  if (state === 'failed') return `The live page failed, start it again: ${reason ?? 'no reason given'}`
  return `The live page is down, start it${reason ? `: ${reason}` : ''}`
}

// `cue` is the key cap of the button where the parent presses it.
type Look = { iconOnly?: boolean; cue?: ReactNode; className?: string }

// The page listens on this Mac alone: neither a phone nor the read-only view reaches it.
const shown = (page?: LivePage) => (page && !onTailnet() && !onView() ? page : undefined)

export function LivePageButton({ issue, page, iconOnly, cue, className }: { issue: number; page: LivePage } & Look) {
  const title = titleOf(page)
  const icon = <AppWindow className="size-3.5 flex-none" />
  const square = iconOnly && 'size-7 justify-center !px-0'
  if (page.state === 'up' && page.url)
    return (
      <a
        href={page.url}
        target="_blank"
        rel="noopener noreferrer"
        title={title}
        aria-label={iconOnly ? LABEL : undefined}
        data-page-act
        onClick={e => e.stopPropagation()}
        className={clsx(
          'inline-flex h-7 items-center gap-1.5 rounded-lg border border-line bg-panel px-2.5 text-12 font-medium whitespace-nowrap text-fg transition-all select-none hover:bg-hover',
          square,
          className,
        )}
      >
        {icon}
        {!iconOnly && LABEL}
        {cue}
      </a>
    )
  return (
    <Cmd
      cmd="issue-live"
      args={{ id: issue }}
      icon={icon}
      cue={cue}
      {...(iconOnly ? { ariaLabel: LABEL } : { label: LABEL })}
      title={title}
      tone={page.state === 'failed' ? 'fail' : undefined}
      busy={page.state === 'starting'}
      className={clsx(square, className)}
    />
  )
}

// Opens the issue's live page in a new tab, or starts it while it is down; nothing for an issue without one.
export function OpenLivePage({ issue, ...look }: { issue: number } & Look) {
  const page = shown(useBoard()?.steward?.issues.find(i => i.id === issue)?.flow?.live_page)
  return page ? <LivePageButton issue={issue} page={page} {...look} /> : null
}

// The same button among an issue's acts.
export function livePageAct(issue: number, live?: LivePage, iconOnly?: boolean): Act | undefined {
  const page = shown(live)
  if (!page) return undefined
  const act = {
    id: 'live-page',
    label: LABEL,
    icon: <AppWindow className="size-3.5" />,
    title: titleOf(page),
    button: <LivePageButton issue={issue} page={page} iconOnly={iconOnly} />,
  }
  if (page.state === 'up') return { ...act, href: page.url }
  if (page.state === 'starting') return { ...act, disabled: titleOf(page) }
  return { ...act, cmd: 'issue-live', args: { id: issue } }
}
