import { testBoard } from '../../fixtures/test-board'
import { LONG_TEXT } from './fixtures'

import type { ConfigRow, ConfigSection, ConfigView, SwitchRow } from '../../api/web'
import type { Fixture } from '../../features/page'
import type { Board } from '../../lib/types'

type SwitchIn = Pick<SwitchRow, 'feature' | 'key' | 'doc' | 'default' | 'store'> & Partial<SwitchRow>

export const kitSwitch = (row: SwitchIn, values: string[], command: string, arg: string, fixed = {}): SwitchRow => ({
  set: false,
  live: true,
  ...row,
  values: [
    ...(row.default ? [] : [{ value: '' }]),
    ...values.map(value => ({ value, command, args: { ...fixed, [arg]: value } })),
  ],
})

const FLIP = ['on', 'off']

const enableSwitch = (feature: string): SwitchRow =>
  kitSwitch(
    {
      feature,
      key: 'enable',
      doc: 'Whether the feature runs, with the features that need it; its config stays',
      default: 'on',
      store: 'patrol.db: feature_off',
    },
    FLIP,
    'feature',
    'state',
    { name: feature },
  )

const entrySwitch = (key: string, store: string, on: string, set: boolean): SwitchRow => ({
  feature: 'remote',
  key,
  doc: 'Whether paired phones open the page through this entry',
  default: on,
  values: FLIP.map(value => ({ value, command: `${key}-${value}` })),
  store,
  set,
  live: true,
})

export const KIT_SWITCHES: SwitchRow[] = [
  kitSwitch(
    {
      feature: 'docker',
      key: 'docker-power',
      doc: 'Whether patrol starts docker when work needs it and stops it when idle',
      default: 'off',
      store: 'patrol.db: power',
    },
    FLIP,
    'power',
    'action',
    { feature: 'docker' },
  ),
  kitSwitch(
    {
      feature: 'issues',
      key: 'steward-intake',
      doc: 'Whether the steward takes new issues into work',
      default: 'off',
      store: 'patrol.db: intake',
      set: true,
    },
    FLIP,
    'intake',
    'state',
    { leader: 'steward' },
  ),
  kitSwitch(
    {
      feature: 'issues',
      key: 'deputy-level',
      doc: 'Which asks the deputy answers for you; until you choose a level it answers none',
      default: '',
      store: 'patrol.db: deputy_level',
    },
    ['off', '1', '2', '3'],
    'deputy',
    'level',
  ),
  enableSwitch('issues'),
  enableSwitch('kube'),
  kitSwitch(
    {
      feature: 'os',
      key: 'awake-mode',
      doc: 'What patrol keeps awake until you turn it off: nothing, the Mac or its display too',
      default: 'off',
      store: 'patrol.db: awake_mode',
    },
    ['off', 'system', 'display'],
    'awake-mode',
    'mode',
    { hours: '0' },
  ),
  kitSwitch(
    {
      feature: 'page',
      key: 'text-size',
      doc: 'How large the page’s text is',
      default: 'default',
      store: 'patrol.db: text_size',
    },
    ['default', 'large', 'larger'],
    'text-size',
    'size',
  ),
  kitSwitch(
    {
      feature: 'pins',
      key: 'pins-place',
      doc: 'Where the Pins block sits',
      default: 'top',
      store: 'patrol.db: pin_setting',
    },
    ['top', 'bottom'],
    'pins-place',
    'place',
  ),
  entrySwitch('remote-tailnet', '.run/remote-tailnet.off', 'on', true),
  entrySwitch('remote-lan', '.run/remote-lan/entry.json', 'off', false),
]

export const kitKey = (key: string, value: string, over: Partial<ConfigRow> = {}): ConfigRow => ({
  key,
  value,
  set: false,
  builtin: value,
  store: 'config.yml',
  ...over,
})

const JOBS = ['deputy', 'issue-prune', 'pulls-check', 'stuck', 'sweep', 'triage']

const jobKeys = (job: string): ConfigRow[] => [
  kitKey(`jobs.${job}.owner`, 'patrol', { doc: 'patrol or the agent that owns the job' }),
  kitKey(`jobs.${job}.every`, '5m', { doc: "the job's interval", pending: job === 'deputy' }),
  kitKey(`jobs.${job}.timeout`, '1m', { doc: 'how long a run of the job may take' }),
]

export const KIT_CONFIG: ConfigView = {
  file: '/w/patrol/config.yml',
  hash: 'h1',
  routes: [
    { sessions: 'planner, chat', profile: 'work', dir: '' },
    { sessions: 'item:*', profile: 'worker', dir: '~/.claude-seconder' },
  ],
  switches: KIT_SWITCHES,
  links: [
    { feature: 'remote', key: 'remote-devices', doc: 'The paired phones', to: '#/patrol/feature/remote#page-tailnet' },
    { feature: 'reviews', key: 'review-rules', doc: 'Which MRs the inspector takes', to: '#/reviews#sq-rules' },
  ],
  allowed: [{ feature: 'docker', capability: 'engine', does: 'Runs commands of the docker engine' }],
  sections: [
    {
      name: 'issues',
      rows: [
        kitKey('needs', '[net, store]', { doc: 'the features and checks it needs' }),
        kitKey('max_parallel', '4', {
          doc: 'how many issues run at once',
          edit: 'int',
          live: true,
          set: true,
          builtin: '2',
        }),
        kitKey('hosts', '[]', { doc: 'the hosts its checks reach' }),
        ...JOBS.flatMap(jobKeys),
      ],
    },
    {
      name: 'kube',
      rows: [
        kitKey('contexts.stage', 'stage-ctx', { set: true, builtin: 'kind-patrol' }),
        kitKey('timeout', '30s', { doc: 'how long a call may take' }),
      ],
    },
    { name: 'network', rows: [kitKey('hosts', '[]')] },
  ],
}

// The forms and the YAML of a feature apart from KIT_CONFIG, whose keys tests count.
export const KIT_FORMS: ConfigSection = {
  name: 'demo',
  rows: [
    kitKey('shared', 'true', {
      doc: 'whether its runs take a shared slot',
      edit: 'bool',
      set: true,
      builtin: 'false',
      pending: true,
      running: 'false',
    }),
    kitKey('quiet', 'false', { doc: 'whether it keeps silent at night', edit: 'bool' }),
    kitKey('every', '2m', {
      doc: 'how often it runs',
      edit: 'duration',
      set: true,
      builtin: '5m',
      pending: true,
      running: '5m',
    }),
    kitKey('keep', '0s', {
      doc: 'how long its tunnel stays open',
      edit: 'duration',
      set: true,
      builtin: '5m',
      zero: 'one query',
    }),
    kitKey('level', 'WARN', { doc: 'the log level', set: true, builtin: 'INFO' }),
    kitKey('clusters.stage.env', 'stage', { doc: 'the env it serves', set: true, builtin: '' }),
    kitKey('clusters.stage.host', 'stage.example', { set: true, builtin: '' }),
    kitKey('clusters.stage.proxy', '', { doc: 'the proxy in front of it' }),
  ],
  pieces: [
    { key: 'level', text: 'level: WARN  # quieter at night', doc: 'the log level', line: 4, own: true },
    {
      key: 'clusters',
      text: [
        'clusters:',
        '  stage:',
        '    env: stage',
        '    host: stage.example',
        '    namespaces: [demo-stage]',
        '    auth:',
        '      headers: [<redacted>]',
        '    tools:',
        '      grafana:',
        '        url: https://grafana.stage.example/api/datasources/proxy/uid/demo-metrics',
      ].join('\n'),
      doc: 'the clusters by name',
      line: 9,
      own: true,
    },
  ],
}

const KIT_CONFIG_EMPTY: ConfigView = {
  ...KIT_CONFIG,
  routes: [],
  switches: [],
  links: [],
  allowed: [],
  sections: [],
}

const LONG_NAME = 'lesson-reconciliation-sandbox-eu-central'

// The config view; null while it loads or when it fails.
export function patrolConfig(f: Fixture): ConfigView | null {
  if (f === 'loading' || f === 'failing') return null
  if (f === 'empty') return KIT_CONFIG_EMPTY
  if (f === 'long')
    return {
      ...KIT_CONFIG,
      file: '/Users/demo/projects/' + LONG_NAME + '/patrol/config.yml',
      sections: [
        ...KIT_CONFIG.sections,
        { name: LONG_NAME, rows: [kitKey('power.start', LONG_TEXT, { set: true, builtin: '', doc: LONG_TEXT })] },
      ],
    }
  return KIT_CONFIG
}

// A board whose remote entries are off and can be turned on.
export const settingBoard = (over: Partial<Board> = {}): Board =>
  testBoard({
    remote: {
      state: 'off',
      enabled: false,
      host: 'mac.example.ts.net',
      addr: '127.0.0.1:7306',
      serve: '',
      on: '',
      off: '',
      devices: [],
      pairing: { open: false },
      lan: { made: true, steps: [], entry: { on: false, state: 'off' } },
    },
    power: { units: [{ name: 'docker', on: true, managed: true }] },
    pins: { place: 'top', fold: 'folds', items: [] },
    ...over,
  })
