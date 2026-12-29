import type { Named } from './types'

export const ROW_ITEMS: Named[] = [
  { name: 'TaskLine', note: 'a task: state, key, planner, repos' },
  { name: 'MRLine', note: 'an MR: state, approvals, reviewers, threads' },
  {
    name: 'MergeTagBody',
    note: 'the Merge & tag window: next patch prefilled, minor as the second choice',
  },
  {
    name: 'Merge & tag with a changed version',
    note: 'the window with a typed version and a newer suggestion',
  },
  { name: 'Stage waits for the head pipeline', note: 'an MR row, Stage inert while CI runs' },
  {
    name: 'A part resolves a rebase',
    note: 'an MR row without Rebase: the part’s step, or the part asking',
  },
  { name: 'ReleaseLine', note: 'a release: tag, pipeline, stage, prod' },
  { name: 'DevkubeLine', note: 'a devkube namespace: holder, age, queue; stale reads idle' },
  { name: 'DevkubeWideRow', note: 'wide devkube: namespace shrinks, holder and queue stay' },
  {
    name: 'UnitLine',
    note: 'the power row of a feature: state (awake, asleep, waking, stopping), needs, idle stop; icon idle, working or failed',
  },
  { name: 'AutoToggle', note: 'auto: lit while on, unlit while off, inert with no unit or reading' },
  { name: 'DevkubeStatusLine', note: 'a task’s place in a devkube, under its repo row' },
  {
    name: 'ProposalMark',
    note: 'a proposed file under its path in Changes: waiting, open, applied',
    covers: ['ProposalActions', 'ProposalSummary', 'ProposalCounts', 'TargetTag'],
  },
  {
    name: 'SettingProposal',
    note: 'a proposed config.yml as the Settings rows it changes, with the switch to the file’s diff: a recommendation with the agent’s case, a new key beside another difference, only another difference, rows not read yet, a build that cannot read them, one that waits for reload',
    covers: ['SettingChangeLine'],
  },
  {
    name: 'FeatureMoveCard',
    note: 'a new feature in Your move: what it does, its first three settings with a link to the rest, Turn on and Keep off; without settings, while they are read and when they cannot be',
    covers: ['SettingReadLine'],
  },
]
