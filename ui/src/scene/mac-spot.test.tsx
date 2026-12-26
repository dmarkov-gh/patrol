import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'

import { macSpot } from './mac-spot'
import { FullSpot } from './spots'

import type { MacHolder, MacView } from '../api/web'

afterEach(cleanup)

const ago = (min: number) => Math.floor(Date.now() / 1000) - min * 60
const cmux: MacHolder = { process: 'cmux', name: 'cmux Keep Mac Awake', cause: 'cmux', since: ago(125) }
const mode: MacHolder = { process: 'caffeinate', cause: 'mode', since: ago(12) }
const battery = { percent: 18, left: 25 }

// The spot's lines from the top with their tips.
const linesOf = (view: MacView) => {
  const { unmount } = render(<FullSpot spot={macSpot(view)} />)
  const spot = screen.getByTestId('spot')
  const lines = [...spot.querySelectorAll('span[title]')].map(el => ({
    text: el.textContent,
    tip: el.getAttribute('title') ?? '',
    fail: el.classList.contains('text-fail'),
  }))
  const link = spot.querySelector('a')?.getAttribute('href')
  unmount()
  return { lines, link }
}

describe('the Mac spot', () => {
  it('says the battery, the mode and the holder in this order and leads to the Mac block', () => {
    const { lines, link } = linesOf({ battery, low_power: true, sleep: 'may', holders: [cmux] })
    expect(lines.map(l => l.text)).toEqual([
      'Battery 18% · 25m left',
      'Low Power: slower, may sleep',
      'cmux button holds it · 2h',
    ])
    expect(lines.map(l => l.fail)).toEqual([true, false, false])
    expect(link).toBe('#/patrol/feature/os#os-mac')
  })

  it.each([
    [{ percent: 9 }, 'Battery 9%', '9%'],
    [{ percent: 20, left: 60 }, 'Battery 20% · 1h left', '20% 1h'],
    [{ percent: 20, left: 95 }, 'Battery 20% · 1h 35m left', '20% 1h 35m'],
  ])('says the battery %o as "%s"', (low, text, chip) => {
    expect(linesOf({ battery: low }).lines.map(l => l.text)).toEqual([text])
    expect(macSpot({ battery: low }).chip).toEqual({ text: chip, tone: 'fail' })
  })

  it.each([
    ['may', 'Low Power: slower, may sleep', /may fall asleep during work/],
    ['runs', 'Low Power: slower, awake until runs end', /awake until the runs already started finish/],
    [undefined, 'Low Power: slower', /work takes longer\.$/],
  ])('speaks of sleep in Low Power Mode only when the board does: %s', (sleep, text, tip) => {
    const { lines } = linesOf({ low_power: true, sleep })
    expect(lines.map(l => l.text)).toEqual([text])
    expect(lines[0].tip).toMatch(tip)
  })

  it('names the first of several holders with its age and counts the others, all named in the tip', () => {
    const [line] = linesOf({ holders: [cmux, mode, { process: 'caffeinate', for: 'rsync' }] }).lines
    expect(line.text).toBe('held by cmux button 2h +2')
    expect(line.tip).toBe(
      'Keeps the Mac awake: cmux Keep Mac Awake button 2h, Your Awake mode 12m, caffeinate for rsync',
    )
    expect(linesOf({ holders: [{ process: 'caffeinate' }] }).lines[0].text).toBe('caffeinate, unrecognised holds it')
  })

  it('says the most important line on its chip', () => {
    const chip = (view: MacView) => macSpot(view).chip?.text
    expect(chip({ battery, low_power: true, holders: [cmux] })).toBe('18% 25m')
    expect(chip({ low_power: true, holders: [cmux] })).toBe('Low Power')
    expect(chip({ holders: [cmux, mode] })).toBe('cmux')
    expect(chip({ holders: [mode] })).toBe('Awake')
  })
})
