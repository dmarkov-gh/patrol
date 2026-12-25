import clsx from 'clsx'
import { History, MessageCircle, MessagesSquare, PencilRuler, Play, SquareTerminal, X } from 'lucide-react'
import { useState, type ReactNode } from 'react'

import { limitWhy } from '../lib/board'
import { kilo } from '../lib/cards'
import { usePanel } from '../lib/route'
import { useAvailable, useBoard } from '../lib/store'
import { ToneText } from '../rows/parts'
import { ChatLaunch, type ChatCommand } from '../ui/chat-launch'
import { Cmd, useAction } from '../ui/cmd'
import { Age } from '../ui/marks'
import { type Act, type ActList, type MenuItem } from '../ui/menu'
import { ShowMore, useShown } from '../ui/windowed-list'
import { KIND_TEXT, openRun, runView } from './areas/areas'
import { memberHref } from './patrol/feature-pages'
import { CHAT_CLOSE_CONFIRM } from './task/chat-open'

import type { Member } from '../api/roster'
import type { AreaCard } from '../lib/types'

function deepReason(c: AreaCard) {
  if (c.deep_due) return 'deep pass queued'
  if (openRun(c)?.kind === 'deep') return 'deep pass running'
}

const SKETCH_TITLE = 'Sketch a UI idea in a worktree at HEAD with a live page'

// The buttons the hero's title line draws.
const TITLE_SLOTS = 3

function hasAgentFile(m: Member): boolean {
  return (m.prompts ?? []).includes('.claude/agents/' + m.role + '.md')
}

const BTN =
  'inline-flex h-7 items-center justify-center gap-1.5 rounded-lg border border-line bg-panel text-12 font-medium whitespace-nowrap text-fg hover:bg-hover'

const ICON = 'size-3.5'
const SQUARE = 'size-7 justify-center !px-0'

// The key drawn beside an action's label; without it a hero's buttons are icons, launches only in its title slots.
type CapOf = (label: string) => ReactNode

function ActionLink({
  to,
  icon,
  label,
  iconOnly,
  cap,
}: {
  to: string
  icon: ReactNode
  label: string
  iconOnly?: boolean
  cap?: ReactNode
}) {
  return (
    <a
      href={to}
      title={label}
      aria-label={iconOnly ? label : undefined}
      className={clsx(BTN, iconOnly ? 'size-7 !px-0' : 'px-2.5')}
    >
      {icon}
      {!iconOnly && label}
      {!iconOnly && cap}
    </a>
  )
}

type OnClose = (cancelled: boolean) => void

type Launch = { open?: boolean; onOpenChange?: (open: boolean) => void; onClose?: OnClose; anchor?: boolean }

type MemberAct = MenuItem & { draw: (iconOnly?: boolean, launch?: Launch) => ReactNode }

// The actions of a member that both its hero and its feature row offer, each only where it applies.
function useMemberActs(m: Member, card?: AreaCard, capOf?: CapOf) {
  const b = useBoard()
  const nick = m.nick || m.title
  const chat = hasAgentFile(m)
  const chatWhy = limitWhy(b ?? null, card?.profile)
  const chatOpen = !!card && openRun(card)?.kind === 'chat'
  const chatName = 'chat-agent-' + m.role

  const talkTo = memberHref(m.role) + '#st-area-talk'
  const talkIcon = <MessagesSquare className={ICON} />
  const message: MemberAct | false = !!card && {
    label: 'Message',
    icon: talkIcon,
    href: talkTo,
    draw: iconOnly => (
      <ActionLink to={talkTo} icon={talkIcon} label="Message" iconOnly={iconOnly} cap={capOf?.('Message')} />
    ),
  }

  const goIcon = <SquareTerminal className={ICON} />
  const go: MemberAct | false = chat &&
    chatOpen && {
      cmd: 'focus',
      args: { name: chatName },
      label: 'Go to chat',
      icon: goIcon,
      draw: iconOnly => (
        <Cmd
          cmd="focus"
          args={{ name: chatName }}
          icon={goIcon}
          label={iconOnly ? undefined : 'Go to chat'}
          cue={iconOnly ? undefined : capOf?.('Go to chat')}
          ariaLabel="Go to chat"
          title={`Bring the chat with ${nick} forward`}
          className={iconOnly ? SQUARE : undefined}
        />
      ),
    }

  const closeIcon = <X className={ICON} />
  const close: MemberAct | false = chat &&
    chatOpen && {
      cmd: 'session-stop',
      args: { name: chatName },
      label: 'Close chat',
      icon: closeIcon,
      tone: 'fail',
      confirm: CHAT_CLOSE_CONFIRM,
      draw: iconOnly => (
        <Cmd
          cmd="session-stop"
          args={{ name: chatName }}
          icon={closeIcon}
          tone="fail"
          label={iconOnly ? undefined : 'Close chat'}
          ariaLabel="Close chat"
          title="Ask the chat to hand in with /chat-done, then close it"
          confirm={CHAT_CLOSE_CONFIRM}
          className={iconOnly ? SQUARE : undefined}
        />
      ),
    }

  const launcher = (cmd: ChatCommand, label: string, icon: ReactNode, title: string, why?: string): MemberAct => ({
    label,
    icon,
    disabled: why,
    draw: (iconOnly, launch) => (
      <ChatLaunch
        {...launch}
        cap={capOf?.(label)}
        cmd={cmd}
        args={{ name: m.role }}
        icon={icon}
        label={label}
        iconOnly={iconOnly}
        launch={m.chat}
        resume={!!b?.agent_chats?.includes(m.role)}
        title={why ?? title}
        inert={!!why}
      />
    ),
  })

  const talk: MemberAct | false =
    chat &&
    !chatOpen &&
    launcher('agent-chat', 'Chat', <MessageCircle className={ICON} />, 'Open a chat with this agent', chatWhy)

  const sketch: MemberAct | false =
    chat &&
    m.role === 'designer' &&
    launcher(
      'agent-sketch',
      'Sketch',
      <PencilRuler className={ICON} />,
      SKETCH_TITLE,
      chatWhy ?? (chatOpen ? `The chat with ${nick} is open · close it first` : undefined),
    )

  return { message, go, close, chat: talk, sketch }
}

// A launch's popover held by the hero; `at` is its place while open: true for a title button, false for an anchor.
function useLaunch(cmd: 'agent-chat' | 'agent-sketch', m: Member, act: MemberAct | false) {
  const can = useAvailable()
  const { model, effort } = m.chat ?? {}
  // The args of a Start with the default picks, so this reads busy together with the launch's own button.
  const { busy } = useAction(cmd, { name: m.role, ...(model && { model }), ...(effort && { effort }) })
  const [at, setAt] = useState<boolean>()
  if (at !== undefined && (!act || act.disabled || !can.ok || busy)) setAt(undefined)
  return { at, setAt, busy }
}

// The hero's actions behind `stop`, the one live run's; a launch past the title slots keeps a hidden anchor for its `⋯` row.
export function useMemberHeroActs(
  m: Member,
  card?: AreaCard,
  stop?: Act,
  capOf?: CapOf,
  onLaunchClose?: OnClose,
): ActList {
  const acts = useMemberActs(m, card, capOf)
  const chat = useLaunch('agent-chat', m, acts.chat)
  const sketch = useLaunch('agent-sketch', m, acts.sketch)
  const launches = new Map([
    ['Chat', chat],
    ['Sketch', sketch],
  ])
  // Stopping the member's own chat is Close chat, which lets it hand in.
  const closes = !!acts.close && stop?.cmd === 'session-stop' && stop.args?.name === 'chat-agent-' + m.role
  const ahead = stop && !closes ? 1 : 0
  const order = closes
    ? [acts.close, acts.message, acts.go]
    : [acts.message, acts.go, acts.close, acts.chat, acts.sketch]
  const list = order.filter((a): a is MemberAct => !!a)
  if (closes && acts.sketch) list.push(acts.sketch)
  const slots = capOf ? list.length : TITLE_SLOTS - ahead
  const held = list.findIndex(a => launches.get(a.label)?.at === true)
  if (held >= slots) list.splice(slots - 1, 0, ...list.splice(held, 1))
  const own = list.map(({ draw, ...a }, i): Act => {
    const launch = launches.get(a.label)
    if (!launch) return { ...a, button: draw(!capOf) }
    const inTitle = launch.at ?? i < slots
    const setOpen = (open: boolean) => launch.setAt(open ? inTitle : undefined)
    const node = draw(!capOf, {
      open: launch.at !== undefined,
      onOpenChange: setOpen,
      onClose: onLaunchClose,
      anchor: !inTitle,
    })
    const place = inTitle ? { button: node } : { anchor: node }
    const disabled = a.disabled ?? (launch.busy ? 'starting' : undefined)
    return { ...a, ...place, disabled, sends: true, onSelect: () => setOpen(true), opens: true }
  })
  return ahead ? [stop, ...own] : own
}

// One row of a member's actions: Message and History link to its page, Deep pass, Chat and Sketch run; each only where it applies.
export function MemberActions({
  m,
  card,
  iconOnly,
  history,
}: {
  m: Member
  card?: AreaCard
  iconOnly?: boolean
  history?: boolean
}) {
  const acts = useMemberActs(m, card)
  const deepWhy = card && deepReason(card)
  return (
    <div role="group" aria-label="Actions" className="flex flex-wrap items-center gap-1.5">
      {acts.message && acts.message.draw(iconOnly)}
      {!!card?.deep_every && (
        <Cmd
          cmd="area-deep"
          args={{ name: m.role }}
          icon={<Play className={ICON} />}
          label={iconOnly ? undefined : 'Deep pass'}
          ariaLabel="Deep pass"
          title={deepWhy ?? 'Queue a deep pass'}
          inert={!!deepWhy}
          className={iconOnly ? SQUARE : undefined}
        />
      )}
      {history && !!card && (
        <ActionLink
          to={memberHref(m.role) + '#st-area-history'}
          icon={<History className={ICON} />}
          label="History"
          iconOnly={iconOnly}
        />
      )}
      {acts.go && acts.go.draw(iconOnly)}
      {acts.close && acts.close.draw(iconOnly)}
      {acts.chat && acts.chat.draw(iconOnly)}
      {acts.sketch && acts.sketch.draw(iconOnly)}
    </div>
  )
}

// The History tab: the card's runs, newest first, in a window with Show more M.
export function MemberHistory({ card }: { card: AreaCard }) {
  const panel = usePanel()
  const runs = [...(card.runs ?? [])].sort((x, y) => y.started - x.started || y.id - x.id)
  const { shown, hidden, more } = useShown(runs)
  return (
    <div id="st-area-history" className={clsx('max-w-[60rem]', !panel && 'card overflow-hidden')}>
      <ul className="flex flex-col">
        {shown.map(r => {
          const v = runView(r)
          return (
            <li key={r.id} className="border-t border-line first:border-t-0">
              <a
                href={memberHref(card.area.agent) + '#run-' + r.id}
                className="flex min-w-0 flex-wrap items-baseline gap-x-2 px-3 py-1.5 text-12h hover:bg-hover/70"
              >
                <span className="flex-none">{KIND_TEXT[r.kind] ?? r.kind}</span>
                <ToneText tone={v.tone}>{v.text}</ToneText>
                {!!r.tokens && <span className="text-meta text-mute">{kilo(r.tokens)} tokens</span>}
                {!!r.minutes && <span className="text-meta text-mute">{r.minutes} min</span>}
                <Age epoch={r.started} className="ml-auto flex-none text-time text-faint" />
              </a>
            </li>
          )
        })}
      </ul>
      <ShowMore hidden={hidden} onShow={more} />
    </div>
  )
}
