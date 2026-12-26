// Served without a cookie: it names no host or user. Nothing is stored, as the page carries the phone's token.
const OFFLINE = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<title>patrol</title>
<style>
:root { color-scheme: dark light; --bg: #1e1e2e; --fg: #cdd6f4; --mute: #9399b2; --accent: #89b4fa; }
@media (prefers-color-scheme: light) {
  :root { --bg: #eff1f5; --fg: #4c4f69; --mute: #5c5f77; --accent: #1e66f5; }
}
body { margin: 0; min-height: 100vh; min-height: 100dvh; display: flex; flex-direction: column; align-items: center;
  justify-content: center; gap: 12px; padding: 0 24px; box-sizing: border-box; background: var(--bg);
  color: var(--fg); font: -apple-system-body; font-family: -apple-system, system-ui, sans-serif; text-align: center; }
h1 { margin: 8px 0 0; font-size: 1.1em; }
p { margin: 0; max-width: 20em; color: var(--mute); }
a { margin-top: 8px; display: flex; align-items: center; justify-content: center; width: 176px; height: 48px;
  border-radius: 8px; background: var(--accent); color: var(--bg); font-weight: 600; text-decoration: none; }
</style>
</head>
<body>
<svg width="96" height="112" viewBox="0 0 96 112" aria-hidden="true">
<path d="M48 8v18" stroke="#6c7493" stroke-width="4"/><circle cx="48" cy="8" r="6" fill="#89b4fa"/>
<rect x="10" y="38" width="10" height="22" rx="4" fill="#585f7a"/><rect x="76" y="38" width="10" height="22" rx="4" fill="#585f7a"/>
<rect x="17" y="24" width="62" height="50" rx="16" fill="#8f9bb3"/>
<circle cx="35" cy="45" r="6" fill="#fff"/><circle cx="61" cy="45" r="6" fill="#fff"/>
<circle cx="36" cy="46" r="3" fill="#1e1e2e"/><circle cx="60" cy="46" r="3" fill="#1e1e2e"/>
<circle cx="26" cy="57" r="5" fill="#f5a9b8" opacity=".6"/><circle cx="70" cy="57" r="5" fill="#f5a9b8" opacity=".6"/>
<rect x="34" y="54" width="28" height="11" rx="4" fill="#585f7a"/>
<path d="M41 55v9M48 55v9M55 55v9" stroke="#cdd6f4" stroke-width="2"/>
<rect x="25" y="72" width="46" height="30" rx="9" fill="#8f9bb3"/>
<rect x="33" y="80" width="30" height="13" rx="5" fill="#585f7a"/>
<circle cx="40" cy="86" r="3" fill="#f9e2af"/><circle cx="48" cy="86" r="3" fill="#f9e2af"/><circle cx="56" cy="86" r="3" fill="#f9e2af"/>
<rect x="73" y="74" width="9" height="22" rx="4" fill="#585f7a"/><rect x="14" y="74" width="9" height="22" rx="4" fill="#585f7a"/>
<rect x="32" y="101" width="11" height="9" rx="3" fill="#585f7a"/><rect x="53" y="101" width="11" height="9" rx="3" fill="#585f7a"/>
</svg>
<h1>No connection to patrol</h1>
<p>Check that the phone is online and patrol is running on the Mac.</p>
<a href="/patrol">&#8635;&nbsp;Retry</a>
</body>
</html>`

const offline = () =>
  new Response(OFFLINE, {
    status: 503,
    headers: { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' },
  })

self.addEventListener('install', () => self.skipWaiting())

self.addEventListener('fetch', e => {
  if (e.request.mode !== 'navigate') return
  e.respondWith(fetch(e.request).then(r => ([502, 503, 504].includes(r.status) ? offline() : r), offline))
})
