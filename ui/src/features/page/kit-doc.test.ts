// patrol:quick
import { describe, expect, it } from 'vitest'

import { GROUPS, SECTIONS, type GroupInfo } from './catalog'

const REGEN = 'npm --prefix ui run test -- src/features/page/kit-doc.test.ts -u'

function kitDoc(groups: GroupInfo[]): string {
  const title = (id: string) => SECTIONS.find(([s]) => s === id)?.[1] ?? id
  const blocks = groups.map(g =>
    [`## ${title(g.section)} · ${g.title}`, '', ...g.names().map(i => `- ${i.name}: ${i.note}`)].join('\n'),
  )
  return [
    `Owner: designer; generated from ui/src/features/page/catalog/ by \`${REGEN}\`, never edited by hand.`,
    '',
    '# UI kit',
    '',
    blocks.join('\n\n'),
    '',
  ].join('\n')
}

const docs = import.meta.glob<string>('../../../../docs/ui/**/*.md', { query: '?raw', import: 'default', eager: true })

describe('docs/ui', () => {
  it('docs/ui/kit.md matches the catalog', async () => {
    await expect(kitDoc(GROUPS)).toMatchFileSnapshot('../../../../docs/ui/kit.md')
  })

  it('every docs/ui file names its owner', () => {
    expect(Object.keys(docs).length).toBeGreaterThan(3)
    for (const [path, md] of Object.entries(docs)) expect(md.startsWith('Owner:'), path).toBe(true)
  })
})
