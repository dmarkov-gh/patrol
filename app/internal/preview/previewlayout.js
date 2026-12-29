// Installs patrolLayout(page) for `patrol preview diff --layout`: what a settled page measures at three window sizes.
// It uses patrolLayoutLines of previewlayoutlines.js and patrolLayoutBoxes of previewlayoutboxes.js, and sets the size
// the trees are read at.
(async () => {
  // Runs in the page: leaves the list and its helpers for the other two passes, with every title measured.
  const start = (_, size) => {
    const list = []
    const css = getComputedStyle
    const box = el => el.getBoundingClientRect()
    const shown = (el, b) => b.width > 1 && b.height > 1 && el.checkVisibility({ visibilityProperty: true })
    const clean = s =>
      s
        .replace(/:r[0-9a-z]+:|«r[0-9a-z]+»|_[rR]_[0-9a-z]+_/g, 'ID')
        .replace(/\d+/g, 'N')
        .replace(/\s+/g, ' ')
        .trim()
        .slice(0, 60)
    const add = (rule, el, more) => {
      const id = el.closest('[id]')?.id
      const name = el.getAttribute('aria-label') || (rule !== 'fade' && rule !== 'separator' && el.textContent) || ''
      const key = [id && '#' + clean(id), el.tagName.toLowerCase(), clean(name)].filter(Boolean).join(' ')
      list.push({ rule, size, key, ...more })
    }
    // Their controls and titles keep the Mac's sizes on a phone.
    const still = '[data-testid=scene],[data-testid=spot-card],[data-track],[data-stepper]'
    window.patrolTools = { list, css, box, shown, add, still }

    const titles = 'h1,h2,h3,h4,.text-title'
    for (const el of document.querySelectorAll(titles)) {
      const b = box(el)
      const clamp = +css(el).webkitLineClamp || 0
      if (!shown(el, b) || el.closest('.md,' + still) || el.parentElement.closest(titles)) continue
      // A title that breaks its words is drawn to wrap.
      if (!clamp && el.matches('.break-words')) continue
      const walk = document.createTreeWalker(el, 4)
      const range = document.createRange()
      const rows = []
      while (walk.nextNode()) {
        range.selectNodeContents(walk.currentNode)
        rows.push(...range.getClientRects())
      }
      let lines = 0, low = -1e9
      for (const r of rows.sort((x, y) => x.top - y.top)) {
        if (!r.width || r.top < low - 3 || r.top > b.bottom - 3) continue
        lines++
        low = r.bottom
      }
      const cuts = [el, ...el.querySelectorAll('.truncate')].map(e => e.scrollWidth - e.clientWidth)
      // Descenders reach a few pixels past a clamped box.
      if (clamp) cuts.push(el.scrollHeight - el.clientHeight - 4)
      add('title', el, { lines, clamp, over: Math.max(...cuts) })
    }
  }

  const loaders = () => document.querySelectorAll('.shimmer').length
  // Runs in the page: whether it has loaded in the size's layout. The kit draws desks at every width.
  const drawn = (_, [w, most]) => document.querySelectorAll('.shimmer').length <= most
    && (w >= 1280 || location.hash.includes('/ui-kit/') || !document.querySelector('[data-desk]'))
  // A live text changes between two reads of a still page.
  const still = (k, v) => (k === 'text' ? '' : typeof v === 'number' ? Math.round(v) : v)

  const resize = (page, width, height) => page.setViewportSize({ width, height })
  globalThis.patrolLayout = async page => {
    const list = []
    let failed = '', t
    const run = async () => {
      const body = page.locator('body')
      // The first size is the one the settled page has.
      const most = await body.evaluateAll(loaders)
      for (const [w, h] of [[1280, 800], [1488, 994], [390, 844]]) {
        if (w !== 1280) await resize(page, w, h)
        let was, got
        while (!failed) {
          await page.waitForTimeout(60)
          if (!(await body.evaluateAll(drawn, [w, most]))) {
            was = ''
            continue
          }
          await body.evaluateAll(start, w + 'x' + h)
          await body.evaluateAll(patrolLayoutLines)
          got = await body.evaluateAll(patrolLayoutBoxes)
          const now = JSON.stringify(got, still)
          if (now === was) break
          was = now
        }
        if (failed) return
        list.push(...got)
      }
    }
    const end = new Promise((_, no) => (t = setTimeout(() => no(Error('measuring took over 5 s')), 5000)))
    try {
      await Promise.race([run(), end])
    } catch (e) {
      failed = String(e)
    }
    clearTimeout(t)
    await resize(page, 1280, 800).catch(e => (failed ||= String(e)))
    return { list, failed }
  }
  await resize(page, 1280, 800)
})
