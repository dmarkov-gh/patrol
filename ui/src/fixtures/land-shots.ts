import type { BanterPage } from '../api/web'
import type { Attachment } from '../lib/types'

export function demoShot(view: string, width: number, caption: string, fill: string): Attachment {
  const height = width < 600 ? width * 2 : width / 2
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}"><rect width="100%" height="100%" fill="${fill}"/><text x="24" y="48" font-size="32" fill="#fff">${caption} · ${width}</text></svg>`
  return {
    kind: 'image',
    url: 'data:image/svg+xml,' + encodeURIComponent(svg),
    name: `${caption} · ${view}-${width}.svg`,
    caption,
    view,
    width,
    row: 1,
  }
}

const pair = (view: string, width: number) => [
  demoShot(view, width, 'Before', '#5a5f73'),
  demoShot(view, width, 'After', '#3d4a8f'),
]
const drawn = (view: string, width: number) => [
  demoShot(view, width, 'Mockup', '#6b4a7a'),
  demoShot(view, width, 'Result', '#3f6b4a'),
]

const SHOTS: Record<string, { files: Attachment[]; note?: string }> = {
  'land-pairs': {
    files: ['issues', 'tasks', 'reviews'].flatMap(view => [...pair(view, 390), ...pair(view, 1280)]),
    note: '4 more views differ, not shot',
  },
  'land-mockup-result': { files: [...drawn('done-when-6', 390), ...pair('issues', 390)] },
  'land-no-pairs': { files: [], note: 'No screenshots: main and the change draw the same pages' },
}

export const DEMO_PAIRS: Attachment[] = [...drawn('done-when-6', 390), ...SHOTS['land-pairs'].files]

// The Land question's pictures in the states land-pairs, land-mockup-result and land-no-pairs.
export function withLandShots(state: string, page: BanterPage): BanterPage {
  const over = SHOTS[state]
  if (!over || !page.shots) return page
  const held = page.files ?? []
  const view = held.length + 1
  const files = over.files.map(f => ({ ...f, row: view }))
  return {
    ...page,
    files: [...held, ...files],
    shots: { ...page.shots, files, note: over.note, view: files.length ? view : undefined },
  }
}
