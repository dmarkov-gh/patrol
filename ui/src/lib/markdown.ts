const FENCE = /^\s*(`{3,}(?=[^`]*$)|~{3,})/
const RULE = /^\s*([-*_])(\s*\1){2,}\s*$/
const BLOCK = /^\s*(?:>|(?:#{1,6}|[-*+]|\d{1,3}[.)])(?:\s+|$))\s*/
const CODE = /(?<!`)(`+)(?!`)(.+?)(?<!`)\1(?!`)/g
const LINK = /!?\[((?:[^[\]]|\[[^[\]]*\])*)\]\((?:[^()]|\([^()]*\))*\)/g
// A run next to a letter, digit or slash is a name or a glob, not emphasis.
const PAIR = /(?<![\p{L}\p{N}/*_~])(~~(?!~)|([*_])\2{0,2}(?!\2))(?!\s)(.+?)(?<!\s)\1(?![\p{L}\p{N}/*_~])/gu
// A code span sits out the other passes as its index between two private-use characters.
const MARK = String.fromCharCode(0xe000)
const HELD = new RegExp(`${MARK}(\\d+)${MARK}`, 'g')

function inline(line: string) {
  const code: string[] = []
  let s = line.replace(CODE, (_, _ticks, body: string) => `${MARK}${code.push(body.trim()) - 1}${MARK}`)
  s = s.replace(LINK, '$1')
  for (let prev = ''; prev !== s;) {
    prev = s
    s = s.replace(PAIR, '$3')
  }
  return s.replace(HELD, (_, n: string) => code[Number(n)]).trim()
}

function unblock(line: string) {
  let s = line
  while (BLOCK.test(s)) s = s.replace(BLOCK, '')
  return s
}

// The first line of a markdown text that still has content without its markup; empty when none has.
export function plainLine(text: string): string {
  let fence = ''
  for (const line of text.split('\n')) {
    const mark = FENCE.exec(line)?.[1]
    if (fence) {
      if (mark?.startsWith(fence) && line.trim() === mark) fence = ''
      else if (line.trim()) return line.trim()
      continue
    }
    if (mark) {
      fence = mark
      continue
    }
    const plain = RULE.test(line) ? '' : inline(unblock(line))
    if (plain) return plain
  }
  return ''
}
