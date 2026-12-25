// The body of `patrol preview diff` for one route; Go calls it with {before, after, route, nonce}.
await (async args => {
  page.setDefaultTimeout(5000)
  page.setDefaultNavigationTimeout(15000)

  // Runs in the page: one line per node, the live parts masked.
  const serialize = (bodies, origin) => {
    const ids = /:r[0-9a-z]+:|«r[0-9a-z]+»|_[rR]_[0-9a-z]+_/g
    const ages = /(?<![\w.#-])\d+(?:s|m|h|d| min)(?![\w-])/g
    const updates = /^(?:New|Installed|Available)(?:: \d+)?$/
    const clock = /^([01]\d|2[0-3]):[0-5]\d:[0-5]\d$/
    const clean = s => s.split(origin).join('ORIGIN').replace(ids, 'ID')
    const lines = []
    const walk = (el, depth, inUpdates, inWord) => {
      const pad = ' '.repeat(depth)
      const tag = el.tagName.toLowerCase()
      const isTime = tag === 'time'
      const isLive = el.hasAttribute('data-live')
      const isUpdates = tag === 'button' && updates.test(el.getAttribute('title') || '')
      const isWord = el.classList.contains('mechanic-phase-3')
      const isClock = tag === 'span' && el.classList.contains('tabular-nums')
      const attrs = Array.from(el.attributes)
        .filter(a => a.name !== 'style' && !(isLive && a.name === 'title'))
        .map(a => {
          let v = clean(a.value)
          if (isTime && (a.name === 'title' || a.name === 'datetime')) v = 'TIME'
          else if (isUpdates && (a.name === 'title' || a.name === 'aria-label')) v = v.replace(updates, 'UPDATES')
          else if (isWord && a.name === 'title') v = 'WORD'
          else if (a.name === 'title') v = v.replace(ages, 'AGE')
          return a.name + '=' + JSON.stringify(v)
        })
        .sort()
      lines.push(pad + [tag, ...attrs].join(' '))
      if (el.getAttribute('data-testid') === 'scene') return
      if (isTime || isLive) {
        lines.push(pad + (isTime ? ' "TIME"' : ' "LIVE"'))
        return
      }
      const live = inUpdates || isUpdates
      const word = inWord || isWord
      // React splits one string into several text nodes.
      let text = ''
      const flush = () => {
        let t = clean(text).trim()
        text = ''
        if (!t) return
        if (word) t = 'WORD'
        else if (isClock && clock.test(t)) t = 'CLOCK'
        if (live) t = t.replace(/↑\d*/g, '↑N')
        lines.push(pad + ' ' + JSON.stringify(t.replace(ages, 'AGE')))
      }
      for (const child of el.childNodes) {
        if (child.nodeType === 3) text += child.textContent
        else if (child.nodeType === 1) {
          flush()
          if (!['SCRIPT', 'STYLE'].includes(child.tagName)) walk(child, depth + 1, live, word)
        }
      }
      flush()
    }
    if (bodies[0] && bodies[0].childElementCount) walk(bodies[0], 0, false, false)
    return lines.join('\n')
  }

  const tree = async base => {
    const url = base + args.route
    await page.goto(url)
    // A picked tab and drafts stay in the origin's storage; a blocked delete ends at about:blank.
    await page.locator('body').evaluateAll(() => {
      localStorage.clear()
      const r = indexedDB.deleteDatabase('patrol-drafts')
      return new Promise(done => (r.onsuccess = r.onerror = r.onblocked = () => done()))
    })
    // A change of the hash alone would keep the document.
    await page.goto('about:blank')
    await page.goto(url)
    let last = null
    for (let i = 0; i < 30; i++) {
      await page.waitForTimeout(400)
      const now = await page.locator('body').evaluateAll(serialize, new URL(base).origin)
      const loading = /Loading the board…|Waiting for patrol…|^ +"Loading…"$/m.test(now)
      if (now === last && !loading) return now
      last = now
    }
    throw new Error('the page did not settle: ' + url)
  }

  const trees = JSON.stringify({ before: await tree(args.before), after: await tree(args.after) })
  const payload = await page
    .locator('body')
    .evaluateAll((_, s) => btoa(Array.from(new TextEncoder().encode(s), b => String.fromCharCode(b)).join('')), trees)
  // Joined at run time: an echo of this source holds no whole marker.
  const mark = end => ['<<patrol-diff', args.nonce, end + '>>'].join(':')
  console.log(mark('begin') + payload + mark('end'))
})
