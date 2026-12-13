import type { ReactNode } from 'react'

import { ProposalMark } from '../../features/security'
import { MergeTagBody } from '../../rows/merge-tag'
import { MRLine } from '../../rows/mr-row'
import { ReleaseLine } from '../../rows/release-row'
import { TaskLine } from '../../rows/task-row'
import { DevkubeStatusLine } from '../../rows/status-line'
import { ConfigBody, ConfigLoad } from '../../features/app'
import { DevkubeLine, DevkubeWideRow } from '../../features/kind'
import { AutoToggle, CHILDREN, UnitLine } from '../../features/docker'
import { ROW_ITEMS, type Fixture } from '../../features/page'
import { Item, KitSection } from './item'
import { kitRows, kitUnits, KIT_CONFIG, KIT_CONFIG_EMPTY, KIT_PROPOSALS } from './fixtures'

function Config({ fixture }: { fixture: Fixture }) {
  if (fixture === 'loading') return <ConfigLoad view={null} err="" />
  if (fixture === 'empty') return <ConfigBody view={KIT_CONFIG_EMPTY} mode="set" />
  return <ConfigBody view={KIT_CONFIG} opened />
}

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
    ConfigGroup: <Config fixture={fixture} />,
    ProposalMark: (
      <div className="flex flex-col gap-3 p-3">
        {KIT_PROPOSALS.map(p => (
          <ProposalMark key={p.id} p={p} />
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
