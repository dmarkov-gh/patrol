import { useState } from 'react'

import { Md, SettingChangeLine, ShowMore } from '../../sdk'

import type { Ask, ItemView } from '../../sdk'

const DEFAULTS_SHOWN = 10

// The question cut where the list items the rows of defaults repeat stood, those items left out.
const aroundDefaults = (question: string, defaults: { feature: string; key: string }[]) => {
  const items = defaults.map(c => `  - \`${c.feature}.${c.key}: `)
  const repeats = (line: string) => items.some(item => line.startsWith(item))
  const lines = question.split('\n')
  const first = lines.findIndex(repeats)
  const cut = first < 0 ? lines.length : first
  const join = (part: string[]) =>
    part
      .filter(line => !repeats(line))
      .join('\n')
      .trim()
  return [join(lines.slice(0, cut)), join(lines.slice(cut))]
}

function Question({ text }: { text: string }) {
  return (
    text !== '' && (
      <Md issueLinks breaks className="max-w-[60rem] text-body leading-relaxed break-words">
        {text}
      </Md>
    )
  )
}

// The issue's question and, under a land ask, the defaults the land changes. Key it by the ask: the fold is of one ask.
export function AskQuestion({ ask, extra }: { ask?: Pick<Ask, 'question' | 'options'>; extra?: ItemView['extra'] }) {
  const [unfolded, setUnfolded] = useState(false)
  const lands = ask?.options?.some(o => o.action === 'land')
  const defaults = (lands && extra?.gate_replay?.defaults) || []
  const rows = unfolded ? defaults : defaults.slice(0, DEFAULTS_SHOWN)
  const [before, after] = aroundDefaults(ask?.question ?? '', defaults)

  return (
    <>
      <Question text={before} />
      {rows.length > 0 && (
        <div className="-mx-3 max-w-[60rem]">
          {rows.map(c => (
            <div key={c.feature + '.' + c.key} className="border-t border-line">
              <SettingChangeLine c={c} unset="empty" />
            </div>
          ))}
        </div>
      )}
      <ShowMore flush hidden={defaults.length - rows.length} onShow={() => setUnfolded(true)} />
      <Question text={after} />
    </>
  )
}
