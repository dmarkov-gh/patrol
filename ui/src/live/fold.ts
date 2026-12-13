export const RUN = 3

export type More = { kind: 'more'; at: number; n: number }

// A run of more than RUN neighbours with one key folds to its first RUN, unless one is fresh or its fold was opened.
export function foldRuns<T>(
  list: T[],
  open: Set<number>,
  runOf: (t: T) => string,
  fresh: (t: T) => boolean,
): (T | More)[] {
  const out: (T | More)[] = []
  let i = 0
  while (i < list.length) {
    const k = runOf(list[i])
    let j = i + 1
    while (k && j < list.length && runOf(list[j]) === k) j++
    const run = list.slice(i, j)
    if (run.length > RUN + 1 && !open.has(i) && !run.some(fresh)) {
      out.push(...run.slice(0, RUN), { kind: 'more', at: i, n: run.length - RUN })
    } else out.push(...run)
    i = j
  }
  return out
}
