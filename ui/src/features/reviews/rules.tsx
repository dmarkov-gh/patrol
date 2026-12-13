import type { RefObject } from 'react'

import * as DM from '@radix-ui/react-dropdown-menu'
import clsx from 'clsx'
import { Command } from 'cmdk'
import { ArrowRight, Check, ListFilter, Pencil, Plus, Trash2 } from 'lucide-react'
import { useRef, useState } from 'react'

import {
  Age,
  Cmd,
  Empty,
  INSPECTOR,
  LevelApprove,
  LevelComment,
  LevelReview,
  Menu,
  MENU_BTN,
  MenuLabel,
  Meta,
  oneOf,
  roleName,
  RowFrame,
  Section,
  Tag,
  useLoadedBoard,
} from '../../sdk'

import type { CommandArgs, CommandCall, RuleRow, Tone } from '../../sdk'

const LEVELS = [LevelReview, LevelComment, LevelApprove] as const

export const LEVEL_TONE: Record<string, Tone> = {
  [LevelReview]: 'idle',
  [LevelComment]: 'claude',
  [LevelApprove]: 'claude',
}

export const LEVEL_DOES: Record<string, string> = {
  [LevelReview]: 'starts the review',
  [LevelComment]: 'also posts the standing blockers, shoulds and questions; a blocker or should requests changes',
  [LevelApprove]: 'also sets ✓ when no blocker, should or question stands',
}

const PRECEDENCE = 'The most specific rule wins (author + repo over either); a tie takes the more cautious level.'

// `author anna + repo core`; several of one kind read `authors anna, bob`.
export function ruleWho(r: Pick<RuleRow, 'authors' | 'repos'>): string {
  const part = (one: string, list: string[]) => list.length && `${one}${list.length > 1 ? 's' : ''} ${list.join(', ')}`
  return [part('author', r.authors ?? []), part('repo', r.repos ?? [])].filter(Boolean).join(' + ')
}

// Like `ruleWho`, but a list over 3 names reads `N authors` / `N repos`.
export function ruleBrief(r: Pick<RuleRow, 'authors' | 'repos'>): string {
  const part = (one: string, list: string[]) => {
    if (!list.length) return ''
    if (list.length <= 3) return `${one}${list.length > 1 ? 's' : ''} ${list.join(', ')}`
    return `${list.length} ${one}s`
  }
  return [part('author', r.authors ?? []), part('repo', r.repos ?? [])].filter(Boolean).join(' + ')
}

// The `rule-add` args with comma lists and `-` for none; undefined when both are empty.
export function ruleArgs(level: string, authors: string[], repos: string[]): CommandArgs['rule-add'] | undefined {
  const lv = oneOf(LEVELS, level)
  if ((!authors.length && !repos.length) || !lv) return undefined
  return {
    level: lv,
    authors: authors.join(',') || '-',
    repos: repos.join(',') || '-',
  }
}

// The `rule-add` or, for a rule, `rule-edit` call; its args undefined when both lists are empty.
export function ruleCall(rule: RuleRow | undefined, level: string, authors: string[], repos: string[]): CommandCall {
  const args = ruleArgs(level, authors, repos)
  if (!rule) return { cmd: 'rule-add', args }
  return { cmd: 'rule-edit', args: args && { id: rule.id, ...args } }
}

export function RuleLine({ r }: { r: RuleRow }) {
  const [editing, setEditing] = useState(false)
  const level = <Tag tone={LEVEL_TONE[r.level] ?? 'idle'}>{r.level}</Tag>
  const who = (
    <span className="inline-flex min-w-0 flex-wrap items-center gap-x-1.5">
      <span className="font-mono" title={ruleWho(r)}>
        {ruleBrief(r)}
      </span>
      <ArrowRight className="size-3.5 flex-none text-faint" aria-label="takes" />
      {level}
    </span>
  )
  const matched = r.matched > 0 && `${r.matched} matched`
  const notes = r.notes?.length ? <span className="text-fail">{r.notes.join('; ')}</span> : null
  const menu = (
    <Menu
      items={[
        { label: 'Edit rule', icon: <Pencil className="size-3.5" />, onSelect: () => setEditing(true), sends: true },
        {
          label: 'Delete rule',
          icon: <Trash2 className="size-3.5" />,
          cmd: 'rule-drop',
          args: { id: r.id },
          confirm: 'Delete rule',
          tone: 'fail',
        },
      ]}
    />
  )
  return (
    <RowFrame id={'rule-' + r.id} lead={<ListFilter className="size-4 text-faint" />} title={who} beforeMenu={menu}>
      {editing ? (
        <div className="mt-1.5">
          <RuleForm rule={r} onDone={() => setEditing(false)} />
        </div>
      ) : (
        <Meta
          className="mt-0.5"
          items={[
            LEVEL_DOES[r.level],
            notes,
            r.overridden_by ? (
              <span key="over" className="text-fail">
                overridden by #{r.overridden_by}, never applies
              </span>
            ) : null,
            matched,
            <Age key="age" epoch={r.created} className="text-[11px] text-faint" />,
          ]}
        />
      )}
    </RowFrame>
  )
}

const toggle = (list: string[], name: string) => (list.includes(name) ? list.filter(x => x !== name) : [...list, name])

const PICK_LIMIT = 3
const SEARCH_LIMIT = 10

const NOTE = 'px-2.5 py-1.5 font-mono text-[11.5px] text-faint'

// Picks first, then unpicked matches: PICK_LIMIT for an empty query, else SEARCH_LIMIT; `more` counts the rest.
export function pickShown(all: string[], picked: string[], query: string): { shown: string[]; more: number } {
  const q = query.trim().toLowerCase()
  const hits = all.filter(x => !picked.includes(x) && x.toLowerCase().includes(q))
  const limit = q ? SEARCH_LIMIT : PICK_LIMIT
  return { shown: [...picked, ...hits.slice(0, limit)], more: Math.max(0, hits.length - limit) }
}

type PickProps = {
  name: string
  all: string[]
  picked: string[]
  onPick: (next: string[]) => void
  empty: string
}

function PickPanel({
  name,
  all,
  picked,
  onPick,
  empty,
  input,
}: PickProps & { input: RefObject<HTMLInputElement | null> }) {
  const [query, setQuery] = useState('')
  const { shown, more } = pickShown(all, picked, query)
  const noMatch = !!query.trim() && shown.length === picked.length
  return (
    <div role="presentation" onKeyDown={e => e.stopPropagation()}>
      <Command shouldFilter={false} label={name}>
        <Command.Input
          ref={input}
          value={query}
          onValueChange={setQuery}
          placeholder={`Search ${name.toLowerCase()}…`}
          className="mb-1 h-8 w-full rounded-lg border border-line bg-transparent px-2.5 text-[13px] outline-none"
        />
        <Command.List>
          {all.length ? (
            shown.map(x => (
              <Command.Item
                key={x}
                value={x}
                data-checked={picked.includes(x)}
                onSelect={() => onPick(toggle(picked, x))}
                className="flex cursor-pointer items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-[13px] outline-none select-none data-[selected=true]:bg-hover"
              >
                <Check className={clsx('size-3.5 flex-none', !picked.includes(x) && 'invisible')} />
                {x}
              </Command.Item>
            ))
          ) : (
            <div className={NOTE}>{empty}</div>
          )}
        </Command.List>
        {noMatch && <div className={NOTE}>No match</div>}
        {more > 0 && <div className={NOTE}>{`+${more} more, type to narrow`}</div>}
      </Command>
    </div>
  )
}

// A searchable multi-select over a closed list; the trigger names the picks or `Any`.
function Pick(props: PickProps) {
  const { name, picked } = props
  const input = useRef<HTMLInputElement>(null)
  return (
    <DM.Root modal={false}>
      <DM.Trigger asChild>
        <button
          type="button"
          title={name}
          className={clsx(
            MENU_BTN,
            'inline-flex cursor-pointer items-center rounded-lg text-mute hover:bg-hover hover:text-fg data-[state=open]:bg-hover',
            'min-w-0 flex-1 basis-40',
          )}
        >
          <MenuLabel name={name} value={picked.length ? picked.join(', ') : 'Any'} />
        </button>
      </DM.Trigger>
      <DM.Portal>
        <DM.Content
          align="start"
          sideOffset={6}
          collisionPadding={8}
          onFocus={e => {
            if (e.target === e.currentTarget) input.current?.focus()
          }}
          onClick={e => e.stopPropagation()}
          className="z-50 min-w-56 rounded-xl border border-line bg-panel p-1.5 shadow-2xl shadow-black/20 data-[state=open]:animate-[pop_.12s_ease-out]"
        >
          <PickPanel {...props} input={input} />
        </DM.Content>
      </DM.Portal>
    </DM.Root>
  )
}

// The rule form line: authors, repos, the level and a button; with `rule` it starts from that rule and saves it.
function RuleForm({ rule, onDone }: { rule?: RuleRow; onDone?: () => void }) {
  const board = useLoadedBoard()
  const developers = board.developers ?? []
  const repoNames = (board.repos ?? []).filter(r => r !== 'patrol')
  const [authors, setAuthors] = useState<string[]>(rule?.authors ?? [])
  const [repos, setRepos] = useState<string[]>(rule?.repos ?? [])
  const [level, setLevel] = useState(rule?.level ?? LevelReview)
  const call = ruleCall(rule, level, authors, repos)
  const verb = rule ? 'Save' : 'Add'
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-2">
      <Pick name="Authors" all={developers} picked={authors} onPick={setAuthors} empty="No team.developers in config" />
      <Pick name="Repos" all={repoNames} picked={repos} onPick={setRepos} empty="No repos" />
      <ArrowRight className="size-3.5 flex-none text-faint" aria-hidden />
      <Menu
        title="Level"
        labelled
        align="start"
        triggerClass={clsx(MENU_BTN, 'w-36')}
        trigger={<MenuLabel name="Level" value={level} />}
        items={LEVELS.map(l => ({
          label: `${l} · ${LEVEL_DOES[l]}`,
          checked: l === level,
          radio: true,
          onSelect: () => setLevel(l),
        }))}
      />
      <Cmd
        {...call}
        icon={rule ? <Check className="size-3.5" /> : <Plus className="size-3.5" />}
        label={`${verb} rule`}
        inert={!call.args}
        title={call.args ? `${verb}: ${ruleWho({ authors, repos })} → ${level}` : 'Pick an author or a repo'}
        onDone={ok => {
          if (!ok) return
          if (!rule) {
            setAuthors([])
            setRepos([])
          }
          onDone?.()
        }}
      />
      {rule && (
        <button
          type="button"
          onClick={onDone}
          className={clsx(MENU_BTN, 'cursor-pointer rounded-lg text-mute hover:bg-hover hover:text-fg')}
        >
          Cancel
        </button>
      )}
    </div>
  )
}

// The add-rule line, then how rules combine.
export function AddRule() {
  return (
    <form className="flex flex-col gap-1.5 border-t border-line px-3 py-2" onSubmit={e => e.preventDefault()}>
      <RuleForm />
      <p className="text-[11.5px] text-mute">{PRECEDENCE}</p>
    </form>
  )
}

// The inspector's rules: which MRs it takes and how far it goes with them.
export function Rules() {
  const rules = useLoadedBoard().rules ?? []
  return (
    <Section id="sq-rules" title="Rules" count={rules.length}>
      {rules.length ? (
        rules.map(r => <RuleLine key={r.id} r={r} />)
      ) : (
        <Empty compact>No rules: {roleName(INSPECTOR)} takes no MR.</Empty>
      )}
      <AddRule />
    </Section>
  )
}
