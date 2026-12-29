import type { ReactNode } from 'react'

import { FeatureMoveCard } from '../../app/feature-move'
import { ProposalMark, SettingProposal } from '../../features/security'
import { MergeTagBody } from '../../rows/merge-tag'
import { MRLine } from '../../rows/mr-row'
import { ReleaseLine } from '../../rows/release-row'
import { TaskLine } from '../../rows/task-row'
import { DevkubeStatusLine } from '../../rows/status-line'
import { DevkubeLine, DevkubeWideRow } from '../../features/kind'
import { AutoToggle, CHILDREN, UnitLine } from '../../features/docker'
import { ROW_ITEMS, type Fixture } from '../../features/page'
import { Item, KitSection } from './item'
import { kitRows, kitUnits, KIT_PROPOSALS } from './fixtures'
import { KIT_CONFIG } from './setting-fixtures'

import type { ConfigView, ProposalChanges, SettingChange } from '../../api/web'
import type { Proposal } from '../../lib/types'

const changed = (key: string, was: string, value: string, over: Partial<SettingChange> = {}): SettingChange => ({
  feature: 'issues',
  key,
  was,
  value,
  set: true,
  builtin: '1',
  doc: 'how many times a failed step runs again',
  store: 'config.yml',
  ...over,
})

const configFile = (id: number, changes: ProposalChanges, over: Partial<Proposal> = {}): Proposal => ({
  id,
  owner: 'issue:94',
  author: 'item:94:coder:2',
  target: 'file',
  path: '/w/patrol/config.yml',
  why: 'set the retry budget',
  state: 'waiting',
  at: Math.floor(Date.now() / 1000) - 120,
  current: '',
  patch:
    'diff --git a/config.yml b/config.yml\n--- a/config.yml\n+++ b/config.yml\n@@ -1,2 +1,3 @@\n issues:\n+  retry_budget: 3\n   parallel: 2\n',
  changes,
  ...over,
})

// A config.yml proposal in each state of its settings.
const KIT_SETTING_PROPOSALS: Proposal[] = [
  configFile(
    11,
    { rows: [changed('parallel', '2', '3', { doc: 'the shared slots the issues’ steps take', builtin: '4' })] },
    {
      state: 'open',
      setting: {
        agent: 'renovator',
        key: 'issues.parallel',
        now: '2',
        value: '3',
        why: 'Issues wait for a slot while the machine is free.',
        reading: '14 queued, median wait 3h 40m',
        expect: 'the median wait falls below 1h 30m',
        risk: 'three coders at once take more memory',
        read_after: '24h',
      },
    },
  ),
  configFile(12, { rows: [changed('retry_budget', '', '3', { new: true })], other: true }),
  configFile(13, { rows: [], other: true }),
  configFile(14, { rows: [], waits: 'The rows come after the code step.' }),
  configFile(15, { rows: [], error: 'This issue’s build does not read this file, so there are no rows.' }),
  configFile(16, { rows: [changed('steps.code.parallel', '1', '2', { pending: true })] }, { state: 'applied' }),
  configFile(17, { rows: [changed('retry_budget', '1', '3')] }, { card: true }),
  configFile(18, { rows: [changed('retry_budget', '1', '3')] }, { state: 'open', card: true }),
  configFile(
    19,
    { rows: [changed('retry_budget', '1', '3')] },
    { state: 'open', card: true, conflict: true, error: 'the part of the file this change edits is different now' },
  ),
  configFile(
    20,
    { rows: [changed('retry_budget', '', '3', { new: true })] },
    { state: 'open', card: true, agreed: true },
  ),
]

// A new feature with many settings, with few, with none, while they are read and when they cannot be.
const NEW_FEATURES: [string, string, { view: ConfigView | null; err: string }][] = [
  ['issues', 'Takes issues into work and lands them.', { view: KIT_CONFIG, err: '' }],
  ['kube', 'Reads the clusters.', { view: KIT_CONFIG, err: '' }],
  ['echo', 'Replays a failed command once the service is back.', { view: KIT_CONFIG, err: '' }],
  ['courier', 'Carries the answers of a session to your phone.', { view: null, err: '' }],
  ['pantry', 'Keeps the last builds at hand.', { view: null, err: 'patrol does not answer' }],
]

export function Rows({ fixture }: { fixture: Fixture }) {
  const { task, mr, release, devkube, devkubeLine } = kitRows(fixture)
  const units = kitUnits(fixture)
  const lines: Record<string, ReactNode> = {
    TaskLine: <TaskLine t={task} />,
    MRLine: <MRLine m={mr} />,
    'Stage waits for the head pipeline': (
      <MRLine m={{ ...mr, can: { rebase: false }, stage_wait: true, ci_running: true }} />
    ),
    'A part resolves a rebase': (
      <>
        {[false, true].map(asks => (
          <MRLine
            key={String(asks)}
            m={{ ...mr, tone: 'work', can: { rebase: false }, part: { id: 1, step: 'code', asks, rebase: true } }}
          />
        ))}
      </>
    ),
    MergeTagBody: (
      <div className="max-w-sm p-3">
        <MergeTagBody
          next="v1.4.3"
          minor="v1.5.0"
          value="v1.4.3"
          onValue={() => {}}
          onCancel={() => {}}
          onConfirm={() => {}}
        />
      </div>
    ),
    'Merge & tag with a changed version': (
      <div className="max-w-sm p-3">
        <MergeTagBody
          next="v1.4.3"
          minor="v1.5.0"
          proposed="v1.4.5"
          value="v1.4.9"
          onValue={() => {}}
          onCancel={() => {}}
          onConfirm={() => {}}
        />
      </div>
    ),
    ReleaseLine: <ReleaseLine r={release} />,
    DevkubeLine: (
      <div className={CHILDREN}>
        <DevkubeLine r={devkube} />
      </div>
    ),
    DevkubeWideRow: (
      <div className={CHILDREN}>
        <DevkubeWideRow r={devkube} />
      </div>
    ),
    UnitLine: (
      <>
        <UnitLine b={units.off} name="docker" />
        <UnitLine b={units.on} name="kind" />
        <UnitLine b={units.on} name="gauge" />
        <UnitLine b={units.off} name="gauge" />
        <UnitLine b={units.failed} name="gauge" />
      </>
    ),
    AutoToggle: (
      <div className="flex items-center gap-3 p-3">
        <AutoToggle b={units.on} />
        <AutoToggle b={units.off} />
        <AutoToggle b={units.blank} />
      </div>
    ),
    DevkubeStatusLine: (
      <div className="px-4 py-2.5 pl-11">
        <DevkubeStatusLine l={devkubeLine} />
      </div>
    ),
    ProposalMark: (
      <div className="flex flex-col gap-3 p-3">
        {KIT_PROPOSALS.map(p => (
          <ProposalMark key={p.id} p={p} />
        ))}
      </div>
    ),
    SettingProposal: (
      <div className="flex flex-col gap-3 p-3">
        {KIT_SETTING_PROPOSALS.map(p => (
          <SettingProposal key={p.id} p={p} />
        ))}
      </div>
    ),
    FeatureMoveCard: (
      <div className="flex flex-col gap-4 p-3">
        {NEW_FEATURES.map(([name, what, read]) => (
          <FeatureMoveCard
            key={name}
            f={{ name, what, live: false, ready: false, off_by: name, new: true, switch: true }}
            read={read}
          />
        ))}
      </div>
    ),
  }
  return (
    <KitSection names={ROW_ITEMS.map(i => i.name)} id="kit-rows" title="Row components" fixed flush>
      {ROW_ITEMS.map(i => (
        <Item key={i.name} {...i}>
          <div className="overflow-hidden rounded-lg border border-line">{lines[i.name]}</div>
        </Item>
      ))}
    </KitSection>
  )
}
