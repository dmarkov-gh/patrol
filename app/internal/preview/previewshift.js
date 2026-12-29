// The body of `patrol preview shift` for one route; Go calls it with {page, route, nonce}.
await (async args => {
  page.setDefaultTimeout(5000)
  page.setDefaultNavigationTimeout(15000)

  // Runs in the page: the box of every `section[id]`, and of every HTML element with an id inside `main`.
  const boxes = () =>
    page.locator('body').evaluateAll(() => {
      for (const a of document.getAnimations()) if (a.animationName === 'enter') a.finish()
      const round = v => Math.round(v * 10) / 10
      const measure = (selector, keep) => {
        const out = {}
        for (const el of document.querySelectorAll(selector)) {
          const r = el.getBoundingClientRect()
          if (keep(el, r)) out['#' + el.id] = [round(r.x), round(r.y), round(r.width), round(r.height)]
        }
        return out
      }
      const loading = /Loading the board…|Waiting for patrol…/.test(document.body.innerText)
      const fetching = document.documentElement.dataset.fetching > 0
      // A panel still fetching its own data.
      const pending = fetching || document.body.innerText.split('\n').includes('Loading…')
      return {
        sections: measure('section[id]', () => true),
        ids: measure('main [id]', (el, r) => el instanceof HTMLElement && !el.closest('svg') && r.width > 0 && r.height > 0),
        loading,
        fetching,
        pending,
        drawn: !loading && !!document.querySelector('main')?.innerText.trim(),
      }
    })
  const count = set => Object.keys(set).length
  const both = read => JSON.stringify([read.sections, read.ids])

  // What the script waits for; giving up drops p, so the abandoned work cannot move the page.
  let p = page, at, t
  const go = u => ((at = 'page load ' + u), p.goto(u))
  // A change of the hash alone would keep the document.
  const load = async () => {
    await go('about:blank')
    await go(args.page + args.route)
  }
  const measured = async () => {
    await load()
    await page.locator('body').evaluateAll(() => {
      localStorage.clear()
      sessionStorage.clear()
    })
    await load()
    at = 'data request ' + args.page + args.route
    let now = await boxes()
    // The first read waits for the data: no loading text, and blocks that held for 5 polls.
    let held = 0
    const waiting = () => now.loading || now.pending || held < 5 || (!count(now.sections) && !count(now.ids))
    for (let i = 0; i < 30 && waiting(); i++) {
      await p.waitForTimeout(200)
      const next = await boxes()
      held = both(next) === both(now) ? held + 1 : 0
      now = next
    }
    const first = now
    let last = both(first)
    let settled = 0
    for (let i = 0; i < 30 && settled < 2; i++) {
      await p.waitForTimeout(400)
      now = await boxes()
      const cur = both(now)
      settled = cur === last && !now.loading && !now.fetching ? settled + 1 : 0
      last = cur
    }
    const set = count(first.sections) || count(now.sections) ? 'sections' : 'ids'
    return JSON.stringify({ first: first[set], second: now[set], drawn: now.drawn })
  }
  const late = new Promise((_, no) => (t = setTimeout(() => no(Error('gave up on ' + at, (p = 0))), 5e4)))
  const json = await Promise.race([late, measured()]).finally(() => clearTimeout(t))
  const payload = await page
    .locator('body')
    .evaluateAll(
      (_, s) => btoa(Array.from(new TextEncoder().encode(s), b => String.fromCharCode(b)).join('')),
      json,
    )
  // Joined at run time: an echo of this source holds no whole marker.
  const mark = end => ['<<patrol-diff', args.nonce, end + '>>'].join(':')
  console.log(mark('begin') + payload + mark('end'))
})
