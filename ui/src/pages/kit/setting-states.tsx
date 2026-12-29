import { useEffect, useRef, type ReactNode } from 'react'

import { DeskRecordRows, type RecordRowsApi } from '../../ui/desk-keys'
import { FeatureSettings, SettingRows, SettingsHead } from '../patrol/setting-row'
import { settingGroups, type SettingGroup } from '../patrol/settings-model'
import { OnBoard, State } from './leaders'
import { KIT_FORMS, patrolConfig, settingBoard } from './setting-fixtures'

import type { ConfigRead } from '../../features/app'
import type { Fixture } from '../../features/page'

const LOAD_ERROR = 'patrol not answering: Failed to fetch'
const NO_KEYS: RecordRowsApi = { set: () => undefined, turn: () => undefined }

// Clicks what `press` names once drawn.
function Box({ press, children }: { press?: string; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (press) box.current?.querySelector<HTMLElement>(press)?.click()
  }, [press])
  return (
    <div ref={box} className="min-w-0 overflow-hidden rounded-lg border border-line">
      {children}
    </div>
  )
}

type Picks = { feature: string; switches?: string[]; keys?: string[] }
type Shown = [name: string, picks: Picks, press?: string]

const PRESS_SWITCH = '[role="switch"]'

const SHOWN: Shown[] = [
  ['a switch, a choice nobody made, a feature that asks before off', { feature: 'issues', keys: [] }],
  ['a choice', { feature: 'os' }],
  ['the tailnet entry off and set, the LAN entry off by default', { feature: 'remote' }],
  ['the tailnet entry before its second press', { feature: 'remote', switches: ['remote-tailnet'] }, PRESS_SWITCH],
  ['the LAN entry before its second press', { feature: 'remote', switches: ['remote-lan'] }, PRESS_SWITCH],
  ['keys: of the file, live and set, empty, entries folded', { feature: 'issues', switches: [] }],
  [
    'a live key open',
    { feature: 'issues', switches: [], keys: ['max_parallel'] },
    '[data-setting="issues.max_parallel"] button',
  ],
  [
    'an entry open, a key in it waits for reload',
    { feature: 'issues', switches: [] },
    '[data-act-name="jobs.deputy"] button',
  ],
  [
    'a yes/no key that waits, one by default, a duration that waits, one at a 0 with a meaning, the YAML of the file',
    { feature: KIT_FORMS.name },
  ],
  ['the theme', { feature: 'page' }],
  ['profiles by session', { feature: 'claude' }],
  ['a granted capability', { feature: 'docker' }],
]

function pickOf(groups: SettingGroup[], { feature, switches, keys }: Picks): SettingGroup | undefined {
  const g = groups.find(x => x.feature === feature)
  return (
    g && {
      ...g,
      switches: g.switches.filter(s => !switches || switches.includes(s.key)),
      keys: g.keys.filter(k => !keys || keys.includes(k.key)),
    }
  )
}

const readOf = (view: ConfigRead['view'], err = ''): ConfigRead => ({
  view,
  err,
  reload: () => (view ? Promise.resolve(view) : Promise.reject(new Error(err))),
})

// The settings of a feature in the states a row has, first as Bridge draws them, then as Lookout does.
export function SettingStates({ fixture }: { fixture: Fixture }) {
  const view = patrolConfig(fixture)
  const b = settingBoard()
  if (!view)
    return (
      <State name={fixture === 'loading' ? 'FeatureSettings: loading' : 'FeatureSettings: the read failed'}>
        <Box>
          <FeatureSettings b={b} name="issues" config={readOf(null, fixture === 'loading' ? '' : LOAD_ERROR)} />
        </Box>
      </State>
    )
  const groups = settingGroups(view.sections.length ? { ...view, sections: [...view.sections, KIT_FORMS] } : view)
  const { reload } = readOf(view)
  const drawn = (layout: string) =>
    SHOWN.flatMap(([name, picks, press]) => {
      const group = pickOf(groups, picks)
      if (!group) return []
      return [
        <State key={name} name={`${layout}: ${name}`}>
          <Box press={press}>
            <SettingsHead>{picks.feature}</SettingsHead>
            <SettingRows b={b} group={group} total={group.keys.length} hash={view.hash} reload={reload} />
          </Box>
        </State>,
      ]
    })
  return (
    <OnBoard b={b}>
      <DeskRecordRows value={NO_KEYS}>
        <div className="flex max-w-[50rem] min-w-0 flex-col gap-3 font-mono">{drawn('Bridge')}</div>
      </DeskRecordRows>
      <div className="flex max-w-[390px] min-w-0 flex-col gap-3">{drawn('Lookout')}</div>
      <State name="a feature with nothing to set">
        <Box>
          <FeatureSettings b={b} name="none" config={readOf(view)} />
        </Box>
      </State>
    </OnBoard>
  )
}
