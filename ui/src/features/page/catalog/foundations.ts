import type { Tone } from '../../../sdk'
import type { Named } from './types'

export const SURFACES: Named[] = [
  { name: '--bg', note: 'page' },
  { name: '--panel', note: 'cards, sidebar' },
  { name: '--raised', note: 'inputs, code, tiles' },
  { name: '--hover', note: 'row hover, chips' },
  { name: '--line', note: 'separators' },
  { name: '--fg', note: 'body text' },
  { name: '--mute', note: 'meta, 4.5:1 on panel' },
  { name: '--faint', note: 'timestamps' },
]

export type ToneItem = Named & { tone: Tone; sample: string }

export const TONES: ToneItem[] = [
  { name: 'work', tone: 'work', note: 'running', sample: 'working' },
  { name: 'you', tone: 'you', note: 'waits for the user', sample: 'asks you' },
  { name: 'fail', tone: 'fail', note: 'failed or destructive', sample: 'failed' },
  { name: 'done', tone: 'done', note: 'succeeded', sample: 'landed' },
  { name: 'claude', tone: 'claude', note: "Claude's own, review should", sample: 'should' },
  { name: 'team', tone: 'team', note: 'department chips', sample: 'team' },
  { name: 'idle', tone: 'idle', note: 'parked, paused, closed', sample: 'idle' },
  { name: 'accent', tone: 'accent', note: 'links, keys, selection', sample: 'link' },
]

type TypeItem = Named & { spec: string; cls: string; sample: string }

export const TYPES: TypeItem[] = [
  { name: 'body', spec: '13px', cls: 'text-body', sample: 'Gate env -S arguments', note: '13px' },
  {
    name: 'page title',
    spec: '15px font-semibold',
    cls: 'text-15 font-semibold tracking-tight',
    sample: 'Design walk',
    note: 'PageHead',
  },
  {
    name: 'row title',
    spec: '13px font-medium',
    cls: 'text-title font-medium',
    sample: 'Split env -S in the gate',
    note: '13px font-medium, two-line clamp',
  },
  {
    name: 'meta',
    spec: '11.5px text-mute',
    cls: 'text-meta text-mute',
    sample: 'working · DEMO-101 · pictures',
    note: '11.5px mute, joined by " · "',
  },
  {
    name: 'timestamp',
    spec: '11px text-faint',
    cls: 'text-time text-faint',
    sample: '12m',
    note: '11px faint; ages read 5m, 3h, 2d',
  },
  {
    name: 'section title',
    spec: '11px uppercase tracking-wide text-mute',
    cls: 'text-label font-semibold tracking-wide text-mute uppercase',
    sample: 'In progress',
    note: 'every small uppercase label',
  },
  {
    name: 'mono',
    spec: 'font-mono',
    cls: 'font-mono text-body',
    sample: 'DEMO-101 · !92 pictures · v1.4.2',
    note: 'keys, ids, repos, refs',
  },
  {
    name: 'state word',
    spec: '12px font-medium, in its tone',
    cls: 't-work tone text-12 font-medium',
    sample: 'working',
    note: 'a state, never a verb',
  },
]
