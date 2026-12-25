import { Children, type ReactNode } from 'react'

import { usePanel } from '../lib/route'
import { HeroHead } from '../scene/hero'
import { FlatBlocks } from './section'

// Flat Sections under a hero. Bridge columns (`list`, `activity`): `side` or the second half on the right,
// `full` under both.
export function PageBody({ side, full, children }: { side?: ReactNode; full?: ReactNode; children: ReactNode }) {
  const panel = usePanel()
  let body: ReactNode
  if (panel)
    body = (
      <div className="flex min-w-0 flex-col">
        {children}
        {full}
        {side}
      </div>
    )
  else {
    const blocks = Children.toArray(children)
    const split = Math.ceil(blocks.length / 2)
    const [left, right] = side ? [blocks, side] : [blocks.slice(0, split), blocks.slice(split)]
    body = (
      <div className="grid min-w-0 grid-cols-2 items-start px-3">
        <div data-page-block="list" className="flex min-w-0 flex-col border-r border-line">
          {left}
        </div>
        <div data-page-block="activity" className="flex min-w-0 flex-col">
          {right}
        </div>
        {full && <div className="col-span-2 -mt-px min-w-0 border-t border-line empty:hidden">{full}</div>}
      </div>
    )
  }
  return <FlatBlocks.Provider value>{body}</FlatBlocks.Provider>
}

// A page's head and its hero: in Bridge the hero draws the head in its band, in Lookout the head stands above it.
export function PageTop({ head, hero }: { head: ReactNode; hero?: ReactNode }) {
  const panel = usePanel()
  if (!hero) return panel ? head : <div className="border-b border-line px-6 py-4">{head}</div>
  if (panel)
    return (
      <>
        {head}
        {hero}
      </>
    )
  return <HeroHead.Provider value={head}>{hero}</HeroHead.Provider>
}
