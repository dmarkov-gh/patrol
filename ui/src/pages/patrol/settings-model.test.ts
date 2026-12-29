import { describe, expect, it } from 'vitest'

import { testBoard } from '../../fixtures/test-board'
import { KIT_CONFIG, KIT_SWITCHES, kitKey } from '../kit/setting-fixtures'
import {
  defaultOf,
  findSettings,
  foldEntries,
  setCount,
  settingCount,
  settingGroups,
  shownValue,
  signsOf,
  switchValue,
  valueText,
  waitCount,
} from './settings-model'

import type { SwitchRow } from '../../api/web'
import type { Board } from '../../lib/types'

const groups = settingGroups(KIT_CONFIG)
const keysOf = (...names: string[]) => names.map(n => kitKey(n, 'v'))

describe('foldEntries', () => {
  const list = keysOf('hosts[0].name', 'hosts[0].url', 'hosts[1].name', 'hosts[1].url', 'db.shop.dsn', 'db.shop.role')

  it('folds the entries of a long list one by one and leaves short names alone', () => {
    const folds = foldEntries([...list, ...keysOf('depth', 'db.solo.dsn', 'db.keep')], 20)
    expect(folds.map(f => [f.entry, f.folded, f.rows.length])).toEqual([
      ['hosts[0]', true, 2],
      ['hosts[1]', true, 2],
      ['db.shop', true, 2],
      [undefined, false, 1],
      [undefined, false, 1],
      [undefined, false, 1],
    ])
  })

  it('counts what is set and what waits in an entry', () => {
    const rows = [kitKey('jobs.sweep.every', '5m', { set: true, pending: true }), kitKey('jobs.sweep.owner', 'patrol')]
    expect(foldEntries(rows, 20)).toMatchObject([{ entry: 'jobs.sweep', set: 1, pending: 1 }])
  })

  it('folds nothing of a feature with few keys', () => {
    expect(foldEntries(list, 19).every(f => !f.entry && !f.folded)).toBe(true)
  })
})

describe('settingGroups', () => {
  it('puts everything a feature is set by under it and counts its switches and keys', () => {
    expect(groups.map(g => [g.feature, settingCount(g), setCount(g), waitCount(g)])).toEqual([
      ['claude', 0, 0, 0],
      ['docker', 1, 0, 0],
      ['issues', 24, 2, 1],
      ['kube', 3, 1, 0],
      ['network', 1, 0, 0],
      ['os', 1, 0, 0],
      ['page', 2, 0, 0],
      ['pins', 1, 0, 0],
      ['remote', 2, 1, 0],
      ['reviews', 0, 0, 0],
    ])
    const page = groups.filter(g => g.theme)
    expect(page.map(g => setCount(g, true))).toEqual([1])
  })

  it.each([
    ['deputy level', {}, ['issues']],
    ['deputy-level', {}, ['issues']],
    ['granted capabilities', {}, ['docker']],
    ['paired devices', {}, ['remote']],
    ['', { onlySet: true }, ['issues', 'kube', 'remote']],
    ['', { onlySet: true, themed: true }, ['issues', 'kube', 'page', 'remote']],
    ['', { onlySet: true, at: { section: 'network', key: 'hosts' } }, ['issues', 'kube', 'network', 'remote']],
  ])('finds %j with %j', (q, by, want) => {
    expect(findSettings(groups, { q, ...by }).map(g => g.feature)).toEqual(want)
  })
})

describe('the YAML pieces', () => {
  const rows = [
    kitKey('checks.vpn.run', '[x]', { set: true, doc: 'argv of the probe' }),
    kitKey('checks.vpn.timeout', '20s'),
    kitKey('checks.vpn.type', 'cmd', { set: true }),
    kitKey('checks.vpnish', 'a', { set: true }),
    kitKey('hosts[0].name', 'a', { set: true }),
    kitKey('depth', '3', { set: true, edit: 'int' }),
  ]
  const pieces = [
    { key: 'checks.vpn', text: 'vpn: {type: cmd, run: [x]}', line: 3 },
    { key: 'hosts', text: 'hosts:\n  - name: a', line: 7, own: true, pending: true },
    { key: 'depth', text: 'depth: 3', line: 9 },
  ]
  const view = { ...KIT_CONFIG, switches: [], links: [], allowed: [], sections: [{ name: 'demo', rows, pieces }] }
  const [demo] = settingGroups(view).filter(g => g.feature === 'demo')

  it('puts a piece in place of the set rows it holds', () => {
    expect(demo.keys.map(k => [k.key, k.line])).toEqual([
      ['checks.vpn', 3],
      ['checks.vpn.timeout', undefined],
      ['checks.vpnish', undefined],
      ['hosts', 7],
      ['depth', undefined],
      ['depth', 9],
    ])
    expect([settingCount(demo), setCount(demo), waitCount(demo)]).toEqual([6, 5, 1])
  })

  it('folds a piece into the entry it is', () => {
    expect(foldEntries(demo.keys, 20)[0]).toMatchObject({ entry: 'checks.vpn', set: 1, rows: [{ line: 3 }, {}] })
  })

  it.each([
    ['argv of the probe', undefined, 'checks.vpn'],
    ['type: cmd', undefined, 'checks.vpn'],
    ['', { section: 'demo', key: 'checks.vpn.type' }, 'checks.vpn'],
  ])('finds the piece by what it holds: %j at %j', (q, at, want) => {
    const [found] = findSettings([demo], { q: q || 'nothing such', at })
    expect(found.keys.map(k => k.key)).toEqual([want])
  })
})

describe('the words of a row', () => {
  it.each(['', '[]', '{}', '""', 'null', undefined])('names %j empty', v => {
    expect(valueText(v)).toBe('empty')
  })

  it('says what 0 means only for a key that declares it', () => {
    expect(shownValue(kitKey('depth', '0', { zero: 'off' }), '0')).toBe('0 — off')
    expect(shownValue(kitKey('keep', '0s', { zero: 'one query' }), '0s')).toBe('0s — one query')
    expect(shownValue(kitKey('depth', '0'), '0')).toBe('0')
  })

  it('says the default the key falls back to', () => {
    expect(defaultOf(kitKey('depth', '3', { set: true, builtin: '2' }))).toBe('2')
    expect(defaultOf(kitKey('depth', '3', { builtin: '' }))).toBe('3')
  })

  it.each([
    [kitKey('needs', '[]'), 'after reload', { kind: 'config', text: 'config.yml' }, true],
    [kitKey('depth', '3', { live: true, edit: 'int' }), 'instantly', { kind: 'config', text: 'config.yml' }, false],
    ['steward-intake', 'instantly', { kind: 'database', text: 'patrol.db' }, false],
    ['remote-tailnet', 'instantly', { kind: 'file', text: '.run/remote-tailnet.off' }, false],
  ])('signs %j', (row, acts, store, edit) => {
    const at = typeof row === 'string' ? switchOf(row) : row
    expect(signsOf(at)).toEqual({ set: at.set, acts, store, edit })
  })
})

function switchOf(key: string, over: Partial<SwitchRow> = {}): SwitchRow {
  const row = KIT_SWITCHES.find(s => s.key === key)
  if (!row) throw new Error('no switch ' + key)
  return { ...row, ...over }
}

describe('switchValue', () => {
  const board: Board = testBoard({
    features: [{ name: 'issues', live: false, ready: false, off_by: 'issues' }],
    pins: { items: [], place: 'bottom', fold: 'folds' },
  })

  it.each<[string, Partial<SwitchRow>, string]>([
    ['steward-intake', {}, 'on'],
    ['enable', {}, 'off'],
    ['pins-place', {}, 'bottom'],
    ['pins-place', { value: 'top' }, 'top'],
    ['deputy-level', { value: '2', set: true }, '2'],
    ['deputy-level', {}, ''],
    ['deputy-level', { set: true }, 'set'],
  ])('reads %s with %j', (key, over, want) => {
    expect(switchValue(board, switchOf(key, over))).toBe(want)
  })
})
