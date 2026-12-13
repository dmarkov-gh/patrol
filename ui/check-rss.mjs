// treeRSS is the RSS in KiB of root and its descendants in the output of `ps -A -o pid=,ppid=,rss=`.
export function treeRSS(psOutput, root) {
  const rss = new Map()
  const children = new Map()
  for (const line of psOutput.split('\n')) {
    const [pid, ppid, kib] = line.trim().split(/\s+/).map(Number)
    if (!Number.isFinite(kib)) continue
    rss.set(pid, kib)
    if (!children.has(ppid)) children.set(ppid, [])
    children.get(ppid).push(pid)
  }

  let sum = 0
  const seen = new Set()
  const queue = [root]
  while (queue.length) {
    const pid = queue.pop()
    if (seen.has(pid) || !rss.has(pid)) continue
    seen.add(pid)
    sum += rss.get(pid)
    queue.push(...(children.get(pid) ?? []))
  }
  return sum
}
