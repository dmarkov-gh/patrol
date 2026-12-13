// @vitest-environment node
import { describe, expect, it } from 'vitest'

import { familyOf } from './actors'

describe('familyOf', () => {
  it('keeps a task planner and chat line in Sessions', () => {
    expect(familyOf('task.session')).toBe('sessions')
    expect(familyOf('worker')).toBe('sessions')
  })
})
