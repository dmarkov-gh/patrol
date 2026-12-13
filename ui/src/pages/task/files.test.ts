import { describe, expect, it } from 'vitest'

import { cardBody, listedFiles, withoutTitle } from './files'

import type { TaskDetail } from '../../lib/types'

const detailOf = (...names: string[]): TaskDetail => ({
  key: 'K-1',
  card: '',
  files: names.map((name, at) => ({ name, size: 1, at })),
  journal: [],
  trees: [],
})

describe('listedFiles', () => {
  it('puts task.md first whatever the order of the others', () => {
    expect(listedFiles(detailOf('report-K-1.md', 'task.md', 'plan-K-1.md')).map(f => f.name)).toEqual([
      'task.md',
      'report-K-1.md',
      'plan-K-1.md',
    ])
  })

  it('is empty without details', () => {
    expect(listedFiles(null)).toEqual([])
  })
})

describe('cardBody', () => {
  it('strips the patrol header and a title that repeats the key', () => {
    const card = '# K-1 Pay\n\nfacts\n<!-- /patrol -->\n\nprose\n'
    expect(cardBody(card, 'K-1', 'Pay')).toBe('\n\nprose\n')
  })

  it('keeps a title that differs from the key and summary', () => {
    expect(cardBody('# Other\n<!-- /patrol -->\nprose', 'K-1', 'Pay')).toBe('# Other\n\nprose')
  })
})

describe('withoutTitle', () => {
  it('drops a first heading that repeats the file name, with or without .md and the -KEY suffix', () => {
    const body = '1. change\n2. test\n'
    expect(withoutTitle('# plan-pictures\n\n' + body, 'plan-pictures.md', 'K-1')).toBe(body)
    expect(withoutTitle('# plan-pictures.md\n\n' + body, 'plan-pictures.md', 'K-1')).toBe(body)
    expect(withoutTitle('# plan-pictures\n\n' + body, 'plan-pictures-K-1.md', 'K-1')).toBe(body)
    expect(withoutTitle('# Plan-Pictures-k-1.md\n' + body, 'plan-pictures.md', 'K-1')).toBe(body)
  })

  it('keeps a different first heading, a deeper heading and a heading past the first line', () => {
    expect(withoutTitle('# Posters\n\nx', 'plan-pictures.md', 'K-1')).toBe('# Posters\n\nx')
    expect(withoutTitle('## plan-pictures\nx', 'plan-pictures.md', 'K-1')).toBe('## plan-pictures\nx')
    expect(withoutTitle('intro\n# plan-pictures\n', 'plan-pictures.md', 'K-1')).toBe('intro\n# plan-pictures\n')
  })

  it('returns an empty body when the heading is the only line', () => {
    expect(withoutTitle('# plan-pictures', 'plan-pictures.md', 'K-1')).toBe('')
  })
})
