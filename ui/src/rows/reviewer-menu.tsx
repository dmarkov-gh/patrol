import * as DM from '@radix-ui/react-dropdown-menu'
import clsx from 'clsx'
import { Check } from 'lucide-react'
import { useState } from 'react'

import { MENU_BTN, MenuLabel } from '../features/issues'
import { run } from '../lib/api'
import { Menu } from '../ui/menu'

import type { MRRow } from '../lib/types'

function reviewerLabel(chosen: string[]) {
  if (chosen.length === 0) return 'None'
  return chosen.length === 1 ? chosen[0] : `${chosen[0]} +${String(chosen.length - 1)}`
}

const toggled = (chosen: string[], u: string) => (chosen.includes(u) ? chosen.filter(n => n !== u) : [...chosen, u])

// The Ship form's reviewer picker.
export function ReviewerMenu({
  pick,
  chosen,
  onPick,
}: {
  pick: string[]
  chosen: string[]
  onPick: (names: string[]) => void
}) {
  if (pick.length === 0) return null
  return (
    <Menu
      title="Reviewers"
      labelled
      align="start"
      triggerClass={clsx(MENU_BTN, 'w-36')}
      trigger={<MenuLabel name="Reviewer" value={reviewerLabel(chosen)} />}
      items={[
        { label: 'No reviewer', checked: chosen.length === 0, keepOpen: true, onSelect: () => onPick([]) },
        ...pick.map(u => ({
          label: u,
          checked: chosen.includes(u),
          keepOpen: true,
          onSelect: () => onPick(toggled(chosen, u)),
        })),
      ]}
    />
  )
}

const ROW =
  'flex cursor-pointer items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-[13px] outline-none select-none data-[highlighted]:bg-hover'

function Choice({ label, checked, onToggle }: { label: string; checked: boolean; onToggle: () => void }) {
  return (
    <DM.Item
      className={ROW}
      role="menuitemcheckbox"
      aria-checked={checked}
      onSelect={e => {
        e.preventDefault()
        onToggle()
      }}
    >
      <Check className={clsx('size-3.5 flex-none', !checked && 'invisible')} />
      <span className="min-w-0 truncate">{label}</span>
    </DM.Item>
  )
}

const applyLabel = (n: number) => {
  if (n === 0) return 'Remove reviewers'
  return `Set ${String(n)} ${n === 1 ? 'reviewer' : 'reviewers'}`
}

// An MR row's reviewers window, mounted while open: the choice stays here until apply sends it.
export function ReviewersWindow({ m, onClose }: { m: MRRow; onClose: () => void }) {
  const current = m.reviewers ?? []
  const [chosen, setChosen] = useState(current)
  const names = [...new Set([...(m.reviewer_pick ?? []), ...current])]
  const changed = chosen.length !== current.length || chosen.some(n => !current.includes(n))
  return (
    <DM.Root modal={false} open onOpenChange={o => !o && onClose()}>
      <DM.Trigger asChild>
        <button
          type="button"
          aria-hidden
          tabIndex={-1}
          className="pointer-events-none absolute right-0 bottom-0 size-0 opacity-0"
        />
      </DM.Trigger>
      <DM.Portal>
        <DM.Content
          align="end"
          sideOffset={6}
          collisionPadding={8}
          onClick={e => e.stopPropagation()}
          aria-label="Reviewers"
          aria-labelledby={undefined}
          className="z-50 w-64 rounded-xl border border-line bg-panel p-1.5 shadow-2xl shadow-black/20 data-[state=open]:animate-[pop_.12s_ease-out]"
        >
          <DM.Label className="px-2.5 py-1.5 text-[11px] tracking-wide text-mute uppercase">Reviewers</DM.Label>
          <div className="max-h-64 overflow-y-auto">
            <Choice label="No reviewer" checked={chosen.length === 0} onToggle={() => setChosen([])} />
            {names.map(u => (
              <Choice key={u} label={u} checked={chosen.includes(u)} onToggle={() => setChosen(toggled(chosen, u))} />
            ))}
          </div>
          <div className="mt-1.5 flex items-center gap-2 border-t border-line pt-1.5">
            <span className={clsx('flex-none px-2.5 text-[12px] text-faint', !changed && 'invisible')}>
              not sent yet
            </span>
            <DM.Item
              disabled={!changed}
              onSelect={() => void run('mr-reviewers', { mr: m.url, names: chosen.join(',') || undefined })}
              className="flex h-7 flex-1 cursor-pointer items-center justify-center rounded-lg border border-line px-2.5 text-[12px] text-accent outline-none select-none data-[disabled]:cursor-not-allowed data-[disabled]:text-mute data-[highlighted]:bg-hover"
            >
              {applyLabel(chosen.length)}
            </DM.Item>
          </div>
        </DM.Content>
      </DM.Portal>
    </DM.Root>
  )
}
