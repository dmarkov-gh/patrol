import { describe, expect, it } from 'vitest'

import { releaseState } from './release'

import type { ReleaseRow } from './types'

const row: ReleaseRow = {
  name: 'r',
  url: '',
  title: '',
  tag: 'v1.0.0',
  pipeline: '',
  stage: '',
  prod: '',
  tone: 'work',
  can: {},
}

describe('releaseState', () => {
  it.each([
    ['running', 'created', 'created', 'building the tag'],
    ['running', 'running', 'created', 'deploying to stage'],
    ['running', 'success', 'running', 'deploying to prod'],
    ['success', 'success', 'created', 'on stage'],
  ])('pipeline %s, stage %s, prod %s: %s', (pipeline, stage, prod, want) => {
    expect(releaseState({ ...row, pipeline, stage, prod })).toBe(want)
  })
})
