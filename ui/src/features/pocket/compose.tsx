import * as DM from '@radix-ui/react-dropdown-menu'
import { Check, ChevronDown } from 'lucide-react'
import { useState } from 'react'

import { ISSUE_CATEGORIES, Menu, sendComment, sendIssue, type IssueCategory, type Sent } from '../../sdk'
import { Btn, Confirm, Count, failureOf, overWhy, TextField, typedOf, Whys, type ActState, type Armed } from './act'

// patrol refuses a longer issue or comment from a phone.
const ISSUE_MAX = 2000

type Draft = { text: string; kind: IssueCategory; armed?: Armed; sent: boolean; refused: string }
const EMPTY: Draft = { text: '', kind: ISSUE_CATEGORIES[0], sent: false, refused: '' }

export type DraftState = ActState & { kind: IssueCategory; setKind: (kind: IssueCategory) => void }

// The unsent texts, one for the new issue and one per issue id, kept while the page is open. An accepted send empties
// its own; any other keeps the text, and nothing goes again by itself.
export function useDrafts() {
  const [drafts, setDrafts] = useState<Partial<Record<string, Draft>>>({})
  return (key: 'new' | number): DraftState => {
    const draft = drafts[key] ?? EMPTY
    const patch = (over: Partial<Draft>) => setDrafts(all => ({ ...all, [key]: { ...(all[key] ?? EMPTY), ...over } }))
    return {
      ...draft,
      setText: text => patch({ text }),
      setKind: kind => patch({ kind }),
      setArmed: armed => patch({ armed }),
      send: async go => {
        patch({ armed: undefined, refused: '', sent: true })
        const a = await go()
        patch(a.ok ? EMPTY : { sent: false, refused: failureOf(a) })
      },
    }
  }
}

function KindMenu({ s }: { s: DraftState }) {
  return (
    <Menu
      items={[]}
      labelled
      title="Kind"
      align="start"
      triggerClass="min-h-10 w-40 justify-between border border-line bg-raised px-3 text-[13px]"
      trigger={
        <>
          <span>
            Kind: <span className="text-fg">{s.kind}</span>
          </span>
          <ChevronDown aria-hidden className="size-3.5" />
        </>
      }
      panel={() =>
        ISSUE_CATEGORIES.map(kind => (
          <DM.Item
            key={kind}
            role="menuitemradio"
            aria-checked={kind === s.kind}
            className="flex min-h-10 cursor-pointer items-center justify-between rounded-lg px-2.5 text-[13px] outline-none select-none data-[highlighted]:bg-hover"
            onSelect={() => s.setKind(kind)}
          >
            {kind}
            {kind === s.kind && <Check aria-hidden className="size-3.5 text-accent" />}
          </DM.Item>
        ))
      }
    />
  )
}

// The count and the first press, which only shows what would go.
function Foot({ s, label, option, send }: { s: DraftState; label: string; option: string; send: Send }) {
  const text = typedOf(s.text)
  return (
    <div className="flex min-w-0 items-center justify-between gap-2">
      <Count text={text} max={ISSUE_MAX} />
      <Btn
        s={s}
        label={label}
        why={overWhy(text, ISSUE_MAX) ?? (text ? undefined : 'Type a text first')}
        onPress={() => s.setArmed({ option, text, go: () => send(text) })}
      />
    </div>
  )
}

type Send = (text: string) => Promise<Sent>

const STEWARD = 'the steward'
const FORM = 'flex min-w-0 flex-col gap-2 px-3 py-4 text-[13px] text-mute'

// The new issue's form; `onFiled` gets the id of the issue patrol filed.
export function NewIssue({ s, onFiled }: { s: DraftState; onFiled: (id: number) => void }) {
  const send = async (text: string) => {
    const a = await sendIssue(s.kind, text)
    if (a.ok && a.issue) onFiled(a.issue)
    return a
  }
  return (
    <div className={FORM}>
      {s.armed ? (
        <Confirm s={s} armed={s.armed} to={STEWARD} reader={STEWARD} max={ISSUE_MAX} />
      ) : (
        <>
          <KindMenu s={s} />
          <TextField s={s} label="First line is the title" tall />
          <Foot s={s} label="File issue" option={'New issue · ' + s.kind} send={send} />
        </>
      )}
      <Whys s={s} />
    </div>
  )
}

export function CommentField({ id, s }: { id: number; s: DraftState }) {
  const label = 'Comment on #' + id
  return (
    <section className={'border-t border-line ' + FORM}>
      {s.armed ? (
        <Confirm s={s} armed={s.armed} to={STEWARD} reader={STEWARD} max={ISSUE_MAX} />
      ) : (
        <>
          <TextField s={s} label={label} />
          <Foot s={s} label="Comment" option={label} send={text => sendComment(id, text)} />
        </>
      )}
      <Whys s={s} />
    </section>
  )
}
