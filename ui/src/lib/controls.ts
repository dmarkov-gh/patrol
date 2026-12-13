import { useBoard } from './store'

import type { ControlRow } from '../api/web'

// `name: does` of the issue control whose page commands hold cmd.
export const controlTip = (controls: ControlRow[] | undefined, cmd: string): string | undefined => {
  const c = controls?.find(c => c.page.includes(cmd))
  return c && `${c.name}: ${c.does}`
}

// A title with the control tip on its own line; the tip alone where there is no other title.
export const tipped = (title: string | undefined, tip: string | undefined): string | undefined =>
  [title, tip].filter(Boolean).join('\n') || undefined

// The tip of the control that holds cmd, from the board.
export const useControlTip = (cmd: string) => controlTip(useBoard()?.controls, cmd)
