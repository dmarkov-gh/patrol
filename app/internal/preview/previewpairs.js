// One shot of `patrol preview diff --pairs`; Go calls it with {page, route, width, height, path, mask, nonce}.
await (async args => {
  page.setDefaultTimeout(5000)
  page.setDefaultNavigationTimeout(15000)
  const url = args.page + args.route
  const body = page.locator('body')

  // Runs in the page.
  const read = () => {
    for (const a of document.getAnimations()) if (a.animationName === 'enter') a.finish()
    const text = document.body.innerText
    const boxes = [...document.querySelectorAll('section[id],main [id]')]
      .filter(el => !el.closest('svg'))
      .map(el => {
        const r = el.getBoundingClientRect()
        return [el.id, r.x, r.y, r.width, r.height].join(' ')
      })
    return {
      width: innerWidth,
      busy:
        !text.trim() ||
        /Loading the board…|Waiting for patrol…|^Loading…$/m.test(text) ||
        document.fonts.status === 'loading' ||
        document.documentElement.dataset.fetching > 0,
      boxes: boxes.join('\n'),
    }
  }

  // Runs in the page: the text previewdiff.js takes as live, which two loads of one page never share.
  const mask = ([top], origin) => {
    // The page's own timers would draw the text again.
    for (let i = setTimeout(() => {}); i > 0; i--) clearTimeout(i)
    const ages = /(?<![\w.#-])\d+(?:s|m|h|d| min)(?![\w-])/g
    const upd = /^(?:New|Installed|Available)(?:: \d+)?$/
    for (const el of top.querySelectorAll('*')) {
      if (el.closest('[data-testid=scene],script,style')) continue
      if (el.matches('time,[data-live]')) {
        el.textContent = 'LIVE'
        continue
      }
      // React splits one string into several text nodes.
      let run = []
      for (const c of [...el.childNodes, null]) {
        if (c?.nodeType === 3) run.push(c)
        else {
          const was = run.map(n => n.data).join('')
          let now = was.split(origin).join('ORIGIN').replace(ages, 'AGE')
          if (/^\s*\d\d:\d\d:\d\d\s*$/.test(was)) now = 'CLOCK'
          if (was.trim() && el.closest('.mechanic-phase-3')) now = 'WORD'
          if (upd.test(el.closest('button')?.title)) now = now.replace(/↑\d*/g, '↑N')
          if (now !== was) run.forEach((n, i) => (n.data = i ? '' : now))
          run = []
        }
      }
    }
  }

  // What the script waits for; giving up drops p, so the abandoned work cannot move the page.
  let p = page, at, t
  const go = u => ((at = 'page load ' + u), p.goto(u))
  const shoot = async () => {
    // A layout drawn at another size would stay in the shot.
    await p.setViewportSize({ width: args.width, height: args.height })
    await go(url)
    await body.evaluateAll(() => {
      localStorage.clear(), sessionStorage.clear()
      const r = indexedDB.deleteDatabase('patrol-drafts')
      // An open connection of a cut call holds the delete with no event.
      return new Promise(d => setTimeout((r.onsuccess = r.onerror = r.onblocked = d), 2e3))
    })
    // A change of the hash alone would keep the document.
    await go('about:blank')
    await go(url)
    at = 'data request ' + url
    let was
    for (let i = 0; i < 40; i++) {
      await p.waitForTimeout(300)
      const now = await body.evaluateAll(read)
      const ready = now.width === args.width && !now.busy
      if (ready && now.boxes === was) {
        at = 'screenshot ' + url
        await p.screenshot({ path: args.path })
        await body.evaluateAll(mask, new URL(args.page).origin)
        await p.screenshot({ path: args.mask })
        return
      }
      was = ready ? now.boxes : null
    }
    throw new Error('the page did not settle: ' + url)
  }
  const late = new Promise((_, no) => (t = setTimeout(() => no(Error('gave up on ' + at, (p = 0))), 5e4)))
  await Promise.race([late, shoot()]).finally(() => clearTimeout(t))

  const payload = await body.evaluateAll(() => btoa(JSON.stringify({ width: innerWidth })))
  // Joined at run time: an echo of this source holds no whole marker.
  const mark = end => ['<<patrol-diff', args.nonce, end + '>>'].join(':')
  console.log(mark('begin') + payload + mark('end'))
})
