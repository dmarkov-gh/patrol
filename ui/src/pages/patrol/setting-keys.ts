import { useState } from 'react'

import { disarmDrawn } from '../../ui/cmd'
import { focusColumn } from '../columns-parts'
import { THEME_NAME } from './settings-model'

import type { ConfigView } from '../../api/web'
import type { ConfigRead } from '../../features/app'
import type { ColumnKey } from '../../ui/columns'
import type { SettingGroup } from './settings-model'

export type SettingPress = { id: string; act: 'edit' | 'default' }

// What the rows need of the column whose letters edit them.
export type SettingEditing = {
  press?: SettingPress // a letter pressed on a row, until the row took it
  onPressed: () => void
  onArm: (on: boolean) => void
  onFocus: (id: string) => void
}

export const settingId = (feature: string, key: string) => feature + '.' + key

const FILE_ONLY = 'This key is changed only in the file'
const NOT_SET = 'The file does not set this key'
const A_SWITCH = 'This is a switch: ⏎ changes it'

// The first drawn row takes the keys when the focused one left the column.
export const refocusSetting = () =>
  requestAnimationFrame(() => {
    const held = document.activeElement
    if (held !== document.body && !held?.matches('[data-desk-detail]')) return
    const row = document.querySelector<HTMLElement>('[data-desk-detail]:has([data-on]) [data-record-row]')
    if (!row) return void focusColumn()
    row.focus({ preventScroll: true })
    row.scrollIntoView?.({ block: 'nearest' })
  })

// `e` and `x` of a column of settings: they act on the row that had the focus last.
export function useSettingKeys(groups: SettingGroup[], config: ConfigRead) {
  const [on, setOn] = useState('')
  const [press, setPress] = useState<SettingPress>()
  const [armed, setArmed] = useState(false)
  const row = groups.flatMap(g => g.keys.filter(r => settingId(g.feature, r.key) === on)).at(0)
  const isSwitch = groups.some(g =>
    [...g.switches.map(s => s.key), ...(g.theme ? [THEME_NAME] : [])].some(key => settingId(g.feature, key) === on),
  )
  const why = () => {
    if (!on) return 'Select a setting first'
    if (!row) return isSwitch ? A_SWITCH : 'This row holds no value'
    return row.edit && config.view?.hash ? undefined : FILE_ONLY
  }
  const drop = () => {
    const pane = document.querySelector('[data-desk-detail]')
    if (pane) disarmDrawn(pane)
  }
  const keys: ColumnKey[] = [
    {
      letter: 'e',
      label: 'edit',
      hint: true,
      run: () => why() ?? setPress({ id: on, act: 'edit' }),
    },
    {
      letter: 'x',
      label: 'default',
      hint: true,
      wait: armed ? { confirm: 'back to default', drop } : undefined,
      run: () => why() ?? (row?.set ? setPress({ id: on, act: 'default' }) : NOT_SET),
    },
  ]
  // A key back at its default may leave the shown rows, and its row the focus.
  const reload = async (): Promise<ConfigView> => {
    const now = await config.reload()
    refocusSetting()
    return now
  }
  const editing: SettingEditing = {
    press,
    onPressed: () => setPress(undefined),
    onArm: setArmed,
    onFocus: setOn,
  }
  return { keys, editing, reload }
}
