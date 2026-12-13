export type Species =
  | 'dog'
  | 'cat'
  | 'owl'
  | 'fox'
  | 'beaver'
  | 'robot'
  | 'gopher'
  | 'raccoon'
  | 'meerkat'
  | 'bear'
  | 'sloth'
  | 'hedgehog'
  | 'otter'
  | 'badger'
  | 'squirrel'
  | 'magpie'
  | 'monkey'
  | 'capuchin'
  | 'lemur'
  | 'mouse'
  | 'tortoise'
  | 'pelican'
  | 'chameleon'
  | 'giraffe'
  | 'parrot'

export type Coat = { body: string; dark: string; light: string; lb?: string; db?: string }

export const COATS: Record<Species, Coat[]> = {
  dog: [
    { body: '#c98b52', dark: '#8a5a33', light: '#f4e6d0', lb: '#9c6236' },
    { body: '#e9cf9f', dark: '#b48a55', light: '#fff6e6', lb: '#b18129' },
    { body: '#9a9aa8', dark: '#5d5d6b', light: '#eeeef3', lb: '#888898' },
  ],
  cat: [
    { body: '#f0a35e', dark: '#d27b33', light: '#fde9d3', lb: '#d36e14' },
    { body: '#a7abb8', dark: '#717685', light: '#eef0f4', lb: '#84899c' },
    { body: '#3d3d49', dark: '#25252d', light: '#9a9aa8', db: '#6c6c80' },
  ],
  owl: [{ body: '#8b6f5a', dark: '#5e4a3b', light: '#eadcc8' }],
  fox: [{ body: '#ee7a35', dark: '#3a2a22', light: '#fff3e8', lb: '#e0581c' }],
  beaver: [
    { body: '#a8703f', dark: '#5e3b20', light: '#f0dcbd' },
    { body: '#c28a58', dark: '#5e3b20', light: '#f0dcbd' },
  ],
  robot: [
    { body: '#8e9bb4', dark: '#566178', light: '#e1e7f1', lb: '#7b8aa8' },
    { body: '#c4cde0', dark: '#8591ab', light: '#f1f4fa', lb: '#5d6b88' },
    { body: '#9fb8a8', dark: '#5e7a68', light: '#e3efe7', lb: '#6f9580' },
    { body: '#c2a6c9', dark: '#7d6585', light: '#f2e8f4', lb: '#9a7aa3' },
    { body: '#d0b48a', dark: '#8a7148', light: '#f5ecdc', lb: '#a88850' },
  ],
  gopher: [{ body: '#8fd3ec', dark: '#4a9fc4', light: '#e3f5fb', lb: '#3a92b9' }],
  raccoon: [{ body: '#9a9ca6', dark: '#2b2b33', light: '#eceef2', lb: '#878995' }],
  meerkat: [{ body: '#cfa66b', dark: '#4f3b2a', light: '#f3e4c4', lb: '#b18039' }],
  bear: [{ body: '#6f9fe0', dark: '#3d68b0', light: '#dce9fa', lb: '#3f78cc' }],
  sloth: [{ body: '#a48b72', dark: '#5a4636', light: '#efe2cc', lb: '#8f7458' }],
  hedgehog: [{ body: '#c9a57c', dark: '#5b4130', light: '#f6e8d2', lb: '#a87f52' }],
  otter: [{ body: '#8d6748', dark: '#4e3727', light: '#e9d6bd', lb: '#7d5536', db: '#a27a58' }],
  badger: [{ body: '#8f8f99', dark: '#26262c', light: '#f2f2f4', lb: '#7c7c87' }],
  squirrel: [{ body: '#b8642c', dark: '#6e3a18', light: '#f8e4cb', lb: '#a85623' }],
  magpie: [{ body: '#26262e', dark: '#121218', light: '#f4f4f7', db: '#33333e' }],
  monkey: [{ body: '#a8693a', dark: '#6b3f1f', light: '#f3dcbc', lb: '#8f5a30' }],
  capuchin: [
    { body: '#4a3a30', dark: '#2a1f19', light: '#f1e2c4', db: '#6b574a' },
    { body: '#5a4a40', dark: '#33271f', light: '#f4e8cf', db: '#7a665a' },
    { body: '#3a3a44', dark: '#1f1f26', light: '#efe6d2', db: '#62626f' },
  ],
  lemur: [{ body: '#a3a3ae', dark: '#2e2e36', light: '#f4f4f6', lb: '#8d8d99' }],
  mouse: [{ body: '#b3afc0', dark: '#6d6a7c', light: '#f3f1f7', lb: '#9a96aa' }],
  tortoise: [{ body: '#a87d4a', dark: '#6b4d2a', light: '#e4efd6', lb: '#99703c' }],
  pelican: [{ body: '#8f8b84', dark: '#3e3a36', light: '#fbf7ee', db: '#d9d5cc' }],
  chameleon: [{ body: '#5aa047', dark: '#2f6a2a', light: '#d8efb8', lb: '#478d3a', db: '#6cb854' }],
  giraffe: [{ body: '#e3b45a', dark: '#7a4a22', light: '#f6e7c4', lb: '#b6802a' }],
  parrot: [
    { body: '#4fae5c', dark: '#2c7a3a', light: '#f3ecb0', lb: '#2f8f40' },
    { body: '#e0503f', dark: '#a82f26', light: '#f7e3a8', lb: '#c23a2b' },
    { body: '#4f86d8', dark: '#2f5aa6', light: '#f4e68a', lb: '#3a6fc4' },
  ],
}

const TORTOISE_SKIN = '#86b26e'
const PELICAN_BILL = '#f2b33d'
const HOODIE = '#5a6f9a'
const GINGER = '#f0a35e'

export const EYES: Partial<Record<Species, { er: number; pr: number }>> = {
  owl: { er: 3.4, pr: 2 },
  gopher: { er: 4.2, pr: 1.9 },
  chameleon: { er: 2.3, pr: 1.3 },
  giraffe: { er: 2.8, pr: 1.8 },
}

export const EYE = { er: 2.5, pr: 1.6 }

// Where each eye looks, as a shift of left and right; the chameleon's roll apart.
export const LOOK: Partial<Record<Species, [string, string]>> = {
  chameleon: ['translate(-1.2 -1)', 'translate(1.3 .9)'],
}

export const SAGE: Coat = { body: '#958a80', dark: '#5f574f', light: '#efe8dc' }

export const hash = (s: string) => [...s].reduce((h, c) => (h * 31 + c.charCodeAt(0)) >>> 0, 7)

export type Box = [number, number, number, number]

// The square viewBox of every head crop.
export const HEAD_BOX: Box = [10, -4, 44, 44]

// The drawn extent of each species' head: ears, marks, eyes and face, the chameleon's tongue included, no hat.
export const HEAD_EXTENT: Record<Species, Box> = {
  dog: [13.7, 10, 36.6, 24],
  cat: [17, 4, 30, 30],
  owl: [18, 10, 28, 24],
  fox: [18, 2, 28, 32],
  beaver: [16.1, 10, 31.8, 24],
  robot: [14.5, 1.6, 35, 30.9],
  gopher: [15.9, 9.5, 32.2, 25],
  raccoon: [16.1, 8.1, 31.8, 25.9],
  meerkat: [18.6, 8.5, 26.9, 26],
  bear: [15.1, 9.6, 33.8, 24.4],
  sloth: [15.5, 7, 33, 29],
  hedgehog: [12.5, 2.5, 39.5, 31.5],
  otter: [16.7, 10, 30.6, 24],
  badger: [17, 9.1, 30, 24.9],
  squirrel: [17, 2.6, 30, 31.4],
  magpie: [18, 6.5, 28, 27.5],
  monkey: [12.4, 10, 39.2, 24],
  capuchin: [14.4, 9, 35.2, 26],
  lemur: [17, 6, 30, 28],
  mouse: [12.1, 5.6, 39.8, 28.4],
  tortoise: [19, 11, 26, 23],
  pelican: [18, 10, 28, 24],
  chameleon: [8, 1.5, 38, 32.5],
  giraffe: [13.2, 1.8, 37.6, 29.8],
  parrot: [18, 3.5, 28, 30.5],
}

export function union(a: Box, b?: Box): Box {
  if (!b) return a
  const x = Math.min(a[0], b[0])
  const y = Math.min(a[1], b[1])
  return [x, y, Math.max(a[0] + a[2], b[0] + b[2]) - x, Math.max(a[1] + a[3], b[1] + b[3]) - y]
}

// The transform that centres an extent in HEAD_BOX at 92% of its side.
export function headFit([x, y, w, h]: Box): string {
  const k = Math.round((0.92 * HEAD_BOX[2] * 1e4) / Math.max(w, h)) / 1e4
  return `translate(${HEAD_BOX[0] + HEAD_BOX[2] / 2} ${HEAD_BOX[1] + HEAD_BOX[3] / 2}) scale(${k}) translate(${-(x + w / 2)} ${-(y + h / 2)})`
}

export function TailBits({ species }: { species: Species }) {
  return species === 'fox' ? <path d="M51 24 Q55 22 56 28 Q54 27 52 27 Z" fill="#fff" /> : null
}

// The body under the head, with the owl's, the magpie's and the parrot's light belly.
export function Torso({ species, c }: { species: Species; c: Coat }) {
  return (
    <>
      {species === 'meerkat' ? (
        <ellipse cx="32" cy="40" rx="10.5" ry="11" fill={c.body} />
      ) : (
        <ellipse cx="32" cy="41" rx="15" ry="10" fill={species === 'sloth' ? HOODIE : c.body} />
      )}
      {(species === 'owl' || species === 'magpie' || species === 'parrot') && (
        <ellipse cx="32" cy="42" rx="9" ry="8" fill={c.light} />
      )}
      {species === 'capuchin' && <ellipse cx="32" cy="36" rx="13" ry="5.5" fill={c.light} />}
    </>
  )
}

export function UnderEars({ species }: { species: Species }) {
  return species === 'sloth' ? <ellipse cx="32" cy="21.5" rx="16.5" ry="14.5" fill={HOODIE} /> : null
}

// Drawn over the head and under the marks; `raw` is the coat before the theme swaps its body colour.
export function OverHead({ species, c, raw }: { species: Species; c: Coat; raw: Coat }) {
  switch (species) {
    case 'owl':
      return (
        <>
          <circle cx="26.5" cy="21" r="5.2" fill={c.light} />
          <circle cx="37.5" cy="21" r="5.2" fill={c.light} />
        </>
      )
    case 'fox':
      return <path d="M18 24 Q24 32 32 30 Q40 32 46 24 Q42 33 32 34 Q22 33 18 24 Z" fill={c.light} />
    case 'cat':
      return raw.body === GINGER ? (
        <g stroke={c.dark} strokeWidth="1.4" strokeLinecap="round">
          <path d="M28 11.5 L29 14.5" />
          <path d="M32 11 L32 14.2" />
          <path d="M36 11.5 L35 14.5" />
        </g>
      ) : null
    case 'raccoon':
      return (
        <path
          d="M18.5 20 Q22 15.5 32 18.5 Q42 15.5 45.5 20 Q46.5 26 40 25.5 Q36 24 32 23 Q28 24 24 25.5 Q17.5 26 18.5 20 Z"
          fill={c.dark}
        />
      )
  }
  return null
}

// Drawn over the marks and under the eyes.
export function OverMarks({ species, c }: { species: Species; c: Coat }) {
  switch (species) {
    case 'meerkat':
      return (
        <g fill={c.dark}>
          <ellipse cx="26.5" cy="21.5" rx="4.6" ry="4" transform="rotate(-18 26.5 21.5)" />
          <ellipse cx="37.5" cy="21.5" rx="4.6" ry="4" transform="rotate(18 37.5 21.5)" />
        </g>
      )
    case 'sloth':
      return (
        <>
          <ellipse cx="32" cy="23" rx="11.5" ry="9.5" fill={c.light} />
          <g fill={c.dark}>
            <ellipse cx="25.8" cy="22" rx="5" ry="2.9" transform="rotate(22 25.8 22)" />
            <ellipse cx="38.2" cy="22" rx="5" ry="2.9" transform="rotate(-22 38.2 22)" />
          </g>
        </>
      )
    case 'hedgehog':
      return <ellipse cx="32" cy="24" rx="10.5" ry="8.5" fill={c.light} />
  }
  return null
}

// The chameleon's tongue, out to catch a bug.
export function Tongue() {
  return (
    <g>
      <path d="M25 28 Q17 29 12.5 24" stroke="#e8708a" strokeWidth="1.3" strokeLinecap="round" fill="none" />
      <circle cx="12" cy="23.4" r="1.7" fill="#e8708a" />
      <ellipse cx="10.4" cy="21.6" rx="2" ry="1.5" fill="#2b2b33" transform="rotate(-30 10.4 21.6)" />
      <path d="M9.6 20.2 L8 18.6 M11.2 20 L11.6 17.8" stroke="#2b2b33" strokeWidth=".5" strokeLinecap="round" />
    </g>
  )
}

export function Tail({ species, c }: { species: Species; c: Coat }) {
  switch (species) {
    case 'fox':
      return <path d="M46 44 Q58 40 56 28 Q55 22 51 24 Q53 34 44 40 Z" fill={c.body} />
    case 'beaver':
      return (
        <g transform="rotate(-38 48 40)">
          <rect x="46" y="35" width="16" height="9" rx="4.5" fill={c.dark} />
          <path
            d="M50 36 L50 43 M54 36 L54 43 M58 36 L58 43 M47 39.5 L61 39.5"
            stroke={c.body}
            strokeWidth=".7"
            opacity=".55"
          />
        </g>
      )
    case 'raccoon':
      return (
        <>
          <path d="M45 43 Q57 42 55 28" stroke={c.body} strokeWidth="6" strokeLinecap="round" fill="none" />
          <path d="M49.5 38.3 L53.3 43.5 M51.7 35.1 L57.9 36.9" stroke={c.dark} strokeWidth="1.8" fill="none" />
          <circle cx="55" cy="28.3" r="2.8" fill={c.dark} />
        </>
      )
    case 'meerkat':
      return <path d="M45 44 Q54 44 56 35" stroke={c.body} strokeWidth="2.8" strokeLinecap="round" fill="none" />
    case 'gopher':
      return <path d="M45 44 Q51 44 52 39" stroke={c.body} strokeWidth="4" strokeLinecap="round" fill="none" />
    case 'bear':
      return <circle cx="47.5" cy="42" r="3" fill={c.body} />
    case 'otter':
      return <path d="M45 44 Q57 45 59 34" stroke={c.body} strokeWidth="5" strokeLinecap="round" fill="none" />
    case 'badger':
      return <ellipse cx="47" cy="42.5" rx="3.6" ry="2.6" fill={c.body} transform="rotate(-25 47 42.5)" />
    case 'squirrel':
      return (
        <>
          <path d="M43 45 Q64 47 62 27 Q61 9 47 7 Q38 7 40 14 Q50 12 53 22 Q55 34 43 39 Z" fill={c.body} />
          <path d="M48 41 Q59 39 58.5 26 Q58 13 47.5 11" stroke={c.light} strokeWidth="1.4" fill="none" opacity=".45" />
        </>
      )
    case 'magpie':
      return (
        <>
          <path d="M45 42 L60 30 L61.5 32.5 L47 45 Z" fill={c.dark} />
          <path d="M52 37.5 L60 30 L61.5 32.5 L54 39 Z" fill="#3b5bb5" opacity=".8" />
        </>
      )
    case 'monkey':
      return (
        <path
          d="M45 44 Q58 46 58 35 Q58 25 51.5 26 Q47 27 49 31 Q50.5 33 52.6 31"
          stroke={c.body}
          strokeWidth="3"
          strokeLinecap="round"
          fill="none"
        />
      )
    case 'capuchin':
      return (
        <path
          d="M45 44 Q58 46 58 35 Q58 25 51.5 26 Q47 27 49 31 Q50.5 33 52.6 31"
          stroke={c.dark}
          strokeWidth="3"
          strokeLinecap="round"
          fill="none"
        />
      )
    case 'lemur':
      return (
        <>
          <path
            d="M45 44 Q58 45 58 33 Q58 22 51 18"
            stroke={c.light}
            strokeWidth="4.2"
            strokeLinecap="round"
            fill="none"
          />
          <path
            d="M45 44 Q58 45 58 33 Q58 22 51 18"
            stroke={c.dark}
            strokeWidth="4.2"
            strokeDasharray="3 3"
            fill="none"
          />
        </>
      )
    case 'mouse':
      return (
        <path
          d="M45 44 Q56 46 57 38 Q58 31 53 31"
          stroke="#e8a3b3"
          strokeWidth="1.4"
          strokeLinecap="round"
          fill="none"
        />
      )
    case 'pelican':
      return <path d="M44.5 41 L52 37.5 L51 40.5 L53.5 41.5 L46 45.5 Z" fill={c.body} />
    case 'parrot':
      return (
        <>
          <path d="M45 42 L61 36 L60.5 39.5 L46 46 Z" fill={c.body} />
          <path d="M52 39.2 L61 36 L60.5 39.5 L53 42 Z" fill={c.dark} />
        </>
      )
    case 'chameleon':
      return (
        <path
          d="M45 43.5 Q55.5 44 56 36.5 Q56 31 51.5 31 Q48 31 48 34.2 Q48 37 50.8 37 Q52.6 37 52.6 35.2"
          stroke={c.body}
          strokeWidth="3.4"
          strokeLinecap="round"
          fill="none"
        />
      )
    case 'tortoise':
      return <path d="M46 46 L50 45" stroke={TORTOISE_SKIN} strokeWidth="2.4" strokeLinecap="round" />
    case 'giraffe':
      return (
        <>
          <path d="M45 44 Q55 44 56 33" stroke={c.body} strokeWidth="2" strokeLinecap="round" fill="none" />
          <ellipse cx="56" cy="31" rx="2" ry="3.4" fill={c.dark} />
        </>
      )
    case 'owl':
    case 'robot':
    case 'sloth':
    case 'hedgehog':
      return null
    case 'cat':
    case 'dog':
      return (
        <path
          d={species === 'cat' ? 'M45 44 Q56 42 54 30 Q53 26 51 27' : 'M45 43 Q53 40 54 32'}
          stroke={c.body}
          strokeWidth="4"
          strokeLinecap="round"
          fill="none"
        />
      )
  }
}

export function Head({ species, c }: { species: Species; c: Coat }) {
  switch (species) {
    case 'robot':
      return <rect x="18.5" y="10.5" width="27" height="22" rx="6" fill={c.body} />
    case 'meerkat':
      return <ellipse cx="32" cy="21.5" rx="11.5" ry="13" fill={c.body} />
    case 'gopher':
      return <ellipse cx="32" cy="22" rx="15" ry="12.5" fill={c.body} />
    case 'tortoise':
      return <ellipse cx="32" cy="22.5" rx="13" ry="11.5" fill={TORTOISE_SKIN} />
    case 'giraffe':
      return (
        <path
          d="M20.5 19 Q20.5 8.5 32 8.5 Q43.5 8.5 43.5 19 Q43.5 25 40 28.5 Q36.5 31.5 32 31.5 Q27.5 31.5 24 28.5 Q20.5 25 20.5 19 Z"
          fill={c.body}
        />
      )
    case 'capuchin':
      return <circle cx="32" cy="22" r="13" fill={c.body} />
    default:
      return <ellipse cx="32" cy="22" rx="14" ry="12" fill={c.body} />
  }
}

export function Ears({ species, c, antenna }: { species: Species; c: Coat; antenna?: boolean }) {
  switch (species) {
    case 'sloth':
      return null
    case 'hedgehog':
      return (
        <>
          <path
            d="M15.5 28 L12.5 22 L16.5 20.5 L14 13.5 L19.5 14 L18.5 7.5 L24.5 9.5 L26 3 L30.5 7.5 L34 2.5 L37 8.5 L42.5 5 L43 11.5 L49 10.5 L47.5 16.5 L52 19 L48.5 23 L51.5 28 Z"
            fill={c.dark}
          />
          <circle cx="20.5" cy="14" r="2.6" fill={c.body} />
          <circle cx="43.5" cy="14" r="2.6" fill={c.body} />
        </>
      )
    case 'otter':
      return (
        <>
          <circle cx="19.5" cy="16.5" r="2.8" fill={c.body} />
          <circle cx="19.7" cy="16.7" r="1.4" fill={c.dark} />
          <circle cx="44.5" cy="16.5" r="2.8" fill={c.body} />
          <circle cx="44.3" cy="16.7" r="1.4" fill={c.dark} />
        </>
      )
    case 'dog':
      return (
        <>
          <ellipse
            cx="18.5"
            cy="22"
            rx="4.2"
            ry="8.5"
            transform="rotate(18 18.5 22)"
            style={{ fill: `var(--dog-ear, ${c.dark})` }}
          />
          <ellipse
            cx="45.5"
            cy="22"
            rx="4.2"
            ry="8.5"
            transform="rotate(-18 45.5 22)"
            style={{ fill: `var(--dog-ear, ${c.dark})` }}
          />
        </>
      )
    case 'cat':
      return (
        <>
          <path d="M19 17 L21 4 L30 12 Z" fill={c.body} />
          <path d="M21.5 14 L22.5 7.5 L27 12 Z" fill="#ffb3c1" />
          <path d="M45 17 L43 4 L34 12 Z" fill={c.body} />
          <path d="M42.5 14 L41.5 7.5 L37 12 Z" fill="#ffb3c1" />
        </>
      )
    case 'fox':
      return (
        <>
          <path d="M18 18 L19 2 L30 11 Z" fill={c.body} />
          <path d="M18.6 9 L19 2 L23.5 6 Z" fill={c.dark} />
          <path d="M46 18 L45 2 L34 11 Z" fill={c.body} />
          <path d="M45.4 9 L45 2 L40.5 6 Z" fill={c.dark} />
        </>
      )
    case 'beaver':
      return (
        <>
          <circle cx="19.5" cy="16" r="3.4" fill={c.dark} />
          <circle cx="19.7" cy="16.2" r="1.6" fill="#c98f7a" />
          <circle cx="44.5" cy="16" r="3.4" fill={c.dark} />
          <circle cx="44.3" cy="16.2" r="1.6" fill="#c98f7a" />
        </>
      )
    case 'gopher':
      return (
        <>
          <circle cx="19.5" cy="13.5" r="3.6" fill={c.body} />
          <circle cx="19.7" cy="13.7" r="1.8" fill={c.dark} />
          <circle cx="44.5" cy="13.5" r="3.6" fill={c.body} />
          <circle cx="44.3" cy="13.7" r="1.8" fill={c.dark} />
        </>
      )
    case 'bear':
      return (
        <>
          <circle cx="19.5" cy="14" r="4.4" fill={c.body} />
          <circle cx="19.8" cy="14.3" r="2.3" fill={c.dark} />
          <circle cx="44.5" cy="14" r="4.4" fill={c.body} />
          <circle cx="44.2" cy="14.3" r="2.3" fill={c.dark} />
        </>
      )
    case 'raccoon':
      return (
        <>
          <circle cx="20.5" cy="12.5" r="4.4" fill={c.body} />
          <circle cx="20.8" cy="12.9" r="2.4" fill={c.dark} />
          <circle cx="43.5" cy="12.5" r="4.4" fill={c.body} />
          <circle cx="43.2" cy="12.9" r="2.4" fill={c.dark} />
        </>
      )
    case 'meerkat':
      return (
        <>
          <ellipse cx="21" cy="17.5" rx="2.4" ry="3.2" transform="rotate(-12 21 17.5)" fill={c.dark} />
          <ellipse cx="43" cy="17.5" rx="2.4" ry="3.2" transform="rotate(12 43 17.5)" fill={c.dark} />
        </>
      )
    case 'robot':
      return (
        <>
          {antenna && (
            <>
              <path d="M32 11 L32 4.5" stroke={c.dark} strokeWidth="1.6" strokeLinecap="round" />
              <circle className="antenna" cx="32" cy="4" r="2.4" fill="var(--accent)" />
            </>
          )}
          <rect x="14.5" y="17" width="5" height="9" rx="2" fill={c.dark} />
          <rect x="44.5" y="17" width="5" height="9" rx="2" fill={c.dark} />
        </>
      )
    case 'owl':
      return (
        <>
          <path d="M20 14 L19 7 L26 11 Z" fill={c.dark} />
          <path d="M44 14 L45 7 L38 11 Z" fill={c.dark} />
        </>
      )
    case 'badger':
      return (
        <>
          <circle cx="20" cy="15.5" r="3" fill={c.dark} />
          <circle cx="20.2" cy="15.7" r="1.5" fill={c.light} />
          <circle cx="44" cy="15.5" r="3" fill={c.dark} />
          <circle cx="43.8" cy="15.7" r="1.5" fill={c.light} />
        </>
      )
    case 'squirrel':
      return (
        <>
          <ellipse cx="21.5" cy="11.5" rx="3.2" ry="4.6" transform="rotate(-14 21.5 11.5)" fill={c.body} />
          <path
            d="M20.6 7.4 L19 3.2 M21.4 7 L21.6 2.6 M22.2 7.3 L24 3.6"
            stroke={c.dark}
            strokeWidth=".9"
            strokeLinecap="round"
          />
          <ellipse cx="42.5" cy="11.5" rx="3.2" ry="4.6" transform="rotate(14 42.5 11.5)" fill={c.body} />
          <path
            d="M43.4 7.4 L45 3.2 M42.6 7 L42.4 2.6 M41.8 7.3 L40 3.6"
            stroke={c.dark}
            strokeWidth=".9"
            strokeLinecap="round"
          />
        </>
      )
    case 'monkey':
      return (
        <>
          <circle cx="17" cy="23" r="4.6" fill={c.body} />
          <circle cx="17.4" cy="23" r="2.8" fill={c.light} />
          <circle cx="47" cy="23" r="4.6" fill={c.body} />
          <circle cx="46.6" cy="23" r="2.8" fill={c.light} />
        </>
      )
    case 'capuchin':
      return (
        <>
          <circle cx="18" cy="21" r="3.6" fill={c.dark} />
          <circle cx="18.4" cy="21" r="2" fill={c.light} />
          <circle cx="46" cy="21" r="3.6" fill={c.dark} />
          <circle cx="45.6" cy="21" r="2" fill={c.light} />
        </>
      )
    case 'lemur':
      return (
        <>
          <path d="M18 15 L17 6 L26 11 Z" fill={c.body} />
          <path d="M19 13 L18.6 8.6 L23.6 11.4 Z" fill={c.light} />
          <path d="M46 15 L47 6 L38 11 Z" fill={c.body} />
          <path d="M45 13 L45.4 8.6 L40.4 11.4 Z" fill={c.light} />
        </>
      )
    case 'mouse':
      return (
        <>
          <circle cx="18.5" cy="12" r="6.4" fill={c.body} />
          <circle cx="18.8" cy="12.3" r="4.2" fill="#f2b6c4" />
          <circle cx="45.5" cy="12" r="6.4" fill={c.body} />
          <circle cx="45.2" cy="12.3" r="4.2" fill="#f2b6c4" />
        </>
      )
    case 'chameleon':
      return (
        <>
          <path d="M19.5 17 Q22 5 32 1.5 Q42 5 44.5 17 Z" fill={c.body} />
          <path d="M32 2.5 Q31.4 9 32 15" stroke={c.dark} strokeWidth=".9" fill="none" opacity=".6" />
        </>
      )
    case 'giraffe':
      return (
        <>
          <ellipse cx="17.5" cy="16" rx="4.6" ry="2.4" transform="rotate(-24 17.5 16)" fill={c.body} />
          <ellipse cx="17.9" cy="16.2" rx="2.4" ry="1.1" transform="rotate(-24 17.9 16.2)" fill={c.dark} opacity=".6" />
          <ellipse cx="46.5" cy="16" rx="4.6" ry="2.4" transform="rotate(24 46.5 16)" fill={c.body} />
          <ellipse cx="46.1" cy="16.2" rx="2.4" ry="1.1" transform="rotate(24 46.1 16.2)" fill={c.dark} opacity=".6" />
          <path d="M27.5 11 L26.5 4.6 M36.5 11 L37.5 4.6" stroke={c.body} strokeWidth="2" strokeLinecap="round" />
          <circle cx="26.4" cy="3.6" r="1.8" fill={c.dark} />
          <circle cx="37.6" cy="3.6" r="1.8" fill={c.dark} />
        </>
      )
    case 'parrot':
      return (
        <>
          <path d="M28 11 Q27 5 31 3.5 Q31 8 33 10.5 Z" fill={c.dark} />
          <path d="M32.5 10.5 Q33.5 5 38 5 Q36 8.5 36 11.5 Z" fill={c.body} />
        </>
      )
    case 'magpie':
    case 'tortoise':
    case 'pelican':
      return null
  }
}

// What a species wears on its head and face beyond ears: stripes, a mask, ruffs, spots.
export function Marks({ species, c, head }: { species: Species; c: Coat; head: boolean }) {
  switch (species) {
    case 'badger':
      return (
        <>
          <ellipse cx="25.5" cy="18" rx="4.4" ry="9" transform="rotate(10 25.5 18)" fill={c.dark} />
          <ellipse cx="38.5" cy="18" rx="4.4" ry="9" transform="rotate(-10 38.5 18)" fill={c.dark} />
          <path d="M32 10 Q34.5 16 34 23 L30 23 Q29.5 16 32 10 Z" fill={c.light} />
        </>
      )
    case 'monkey':
      return (
        <path
          d="M32 21 Q30 15.5 25 16 Q19.5 17 20.5 22.5 Q21.5 27.5 27 30.5 Q30 32.2 32 33 Q34 32.2 37 30.5 Q42.5 27.5 43.5 22.5 Q44.5 17 39 16 Q34 15.5 32 21 Z"
          fill={c.light}
        />
      )
    case 'capuchin':
      return (
        <>
          <path d="M19.2 20 Q19.5 9.5 32 9 Q44.5 9.5 44.8 20 Q38 14.5 32 16.5 Q26 14.5 19.2 20 Z" fill={c.dark} />
          <ellipse cx="32" cy="24.5" rx="9.5" ry="8" fill={c.light} />
        </>
      )
    case 'lemur':
      return (
        <>
          <ellipse cx="32" cy="23.5" rx="10.5" ry="8.5" fill={c.light} />
          <path d="M22.5 18 L30 20.5 L28.5 25.5 L23 24 Z" fill={c.dark} />
          <path d="M41.5 18 L34 20.5 L35.5 25.5 L41 24 Z" fill={c.dark} />
        </>
      )
    case 'squirrel':
    case 'mouse':
      return <ellipse cx="32" cy="27" rx="6.6" ry="4.6" fill={c.light} />
    case 'magpie':
      return (
        <>
          {!head && (
            <>
              <ellipse cx="12.5" cy="35" rx="3" ry="6.5" transform="rotate(-12 12.5 35)" fill={c.light} />
              <ellipse cx="51.5" cy="35" rx="3" ry="6.5" transform="rotate(12 51.5 35)" fill={c.light} />
            </>
          )}
          <path
            d="M21.5 15 Q32 6.5 42.5 15"
            stroke="#4f74d6"
            strokeWidth="1.4"
            fill="none"
            opacity=".7"
            strokeLinecap="round"
          />
        </>
      )
    case 'parrot':
      return (
        <>
          <ellipse cx="23.5" cy="25" rx="3.6" ry="3" fill={c.light} />
          <ellipse cx="40.5" cy="25" rx="3.6" ry="3" fill={c.light} />
          {!head && (
            <>
              <ellipse cx="12.5" cy="38" rx="3" ry="7" transform="rotate(-10 12.5 38)" fill={c.dark} />
              <ellipse cx="51.5" cy="38" rx="3" ry="7" transform="rotate(10 51.5 38)" fill={c.dark} />
            </>
          )}
        </>
      )
    case 'pelican':
      return (
        <>
          {!head && (
            <>
              <ellipse cx="11.5" cy="38" rx="3.4" ry="7.5" transform="rotate(-10 11.5 38)" fill={c.body} />
              <ellipse cx="52.5" cy="38" rx="3.4" ry="7.5" transform="rotate(10 52.5 38)" fill={c.body} />
            </>
          )}
          <ellipse cx="32" cy="20" rx="12.5" ry="10" fill={c.light} />
        </>
      )
    case 'chameleon':
      return (
        <>
          <path
            d="M19 26.5 Q26 30.5 32 30.5 Q38 30.5 45 26.5"
            stroke={c.light}
            strokeWidth="1.6"
            fill="none"
            opacity=".8"
          />
          <g fill={c.dark} opacity=".45">
            <circle cx="24" cy="12.5" r="1" />
            <circle cx="40" cy="12.5" r="1" />
            <circle cx="28" cy="8.5" r=".8" />
            <circle cx="36" cy="8.5" r=".8" />
          </g>
          <g fill={c.body} stroke={c.dark} strokeWidth=".6">
            <circle cx="26.5" cy="21" r="5.2" />
            <circle cx="37.5" cy="21" r="5.2" />
          </g>
          <g fill="none" stroke={c.dark} strokeWidth=".5" opacity=".55">
            <circle cx="26.5" cy="21" r="3.8" />
            <circle cx="37.5" cy="21" r="3.8" />
          </g>
        </>
      )
    case 'tortoise':
      return (
        <g fill="#5f8a4c" opacity=".55">
          <circle cx="27" cy="14.5" r="1" />
          <circle cx="37" cy="14.5" r="1" />
          <circle cx="32" cy="12.5" r=".9" />
        </g>
      )
    case 'giraffe':
      return (
        <g fill={c.dark} opacity=".8">
          <path d="M29.4 12.4 L34.6 12 L35.4 15.6 L31 16.8 Z" />
          <circle cx="24.2" cy="14.4" r="1.6" />
          <circle cx="39.8" cy="14.4" r="1.6" />
          <ellipse cx="22" cy="22.4" rx="1.9" ry="2.6" transform="rotate(12 22 22.4)" />
          <ellipse cx="42" cy="22.4" rx="1.9" ry="2.6" transform="rotate(-12 42 22.4)" />
        </g>
      )
  }
  return null
}

// The tortoise's shell, drawn behind it so its rim shows round the laptop.
export function Shell({ c }: { c: Coat }) {
  return (
    <g>
      <ellipse cx="32" cy="36" rx="22" ry="14" fill={c.body} stroke={c.dark} strokeWidth="1" />
      <path
        d="M10.5 33 L17 28 L24 30 M53.5 33 L47 28 L40 30 M12 41 L18 38 M52 41 L46 38"
        stroke={c.dark}
        strokeWidth=".9"
        fill="none"
        opacity=".7"
      />
    </g>
  )
}

export function pawFill(species: Species, c: Coat) {
  if (species === 'owl') return '#e0a84a'
  if (species === 'tortoise') return TORTOISE_SKIN
  if (species === 'magpie') return '#3a3a44'
  if (species === 'pelican') return PELICAN_BILL
  if (species === 'parrot') return '#8a8a94'
  return c.body
}

export function Face({ species, c }: { species: Species; c: Coat }) {
  switch (species) {
    case 'sloth':
      return (
        <>
          <g fill={c.dark}>
            <path d="M23.8 21 A2.7 2.7 0 0 1 29.2 21 Z" />
            <path d="M34.8 21 A2.7 2.7 0 0 1 40.2 21 Z" />
          </g>
          <ellipse cx="32" cy="26" rx="2" ry="1.3" fill="#2a1f18" />
          <path d="M29.6 28 Q32 29.8 34.4 28" stroke="#2a1f18" strokeWidth=".8" fill="none" strokeLinecap="round" />
        </>
      )
    case 'hedgehog':
      return (
        <>
          <ellipse cx="32" cy="27.4" rx="3.8" ry="2.8" fill={c.light} />
          <circle cx="32" cy="26.6" r="1.4" fill="#1b1b22" />
          <path d="M30.4 29 Q32 30.2 33.6 29" stroke="#1b1b22" strokeWidth=".7" fill="none" strokeLinecap="round" />
        </>
      )
    case 'otter':
      return (
        <>
          <ellipse cx="32" cy="27.4" rx="7.5" ry="5" fill={c.light} />
          <ellipse cx="32" cy="25.2" rx="2.4" ry="1.6" fill="#2a1c14" />
          <path d="M30 28.2 Q32 30 34 28.2" stroke="#2a1c14" strokeWidth=".8" fill="none" strokeLinecap="round" />
          <g fill={c.dark}>
            <circle cx="28.4" cy="27.4" r=".45" />
            <circle cx="27.6" cy="28.8" r=".45" />
            <circle cx="35.6" cy="27.4" r=".45" />
            <circle cx="36.4" cy="28.8" r=".45" />
          </g>
        </>
      )
    case 'dog':
      return (
        <>
          <ellipse cx="32" cy="27.5" rx="5.6" ry="4" fill={c.light} />
          <ellipse cx="32" cy="25.6" rx="2" ry="1.4" fill="#1b1b22" />
          <path d="M30 28.5 Q32 30.5 34 28.5" stroke="#1b1b22" strokeWidth=".9" fill="none" strokeLinecap="round" />
          <ellipse cx="32" cy="30.2" rx="1.2" ry="1" fill="#ff7a8a" />
        </>
      )
    case 'gopher':
      return (
        <>
          <ellipse cx="32" cy="28" rx="6.2" ry="4.2" fill={c.light} />
          <ellipse cx="32" cy="25.8" rx="2.2" ry="1.5" fill="#3a2a22" />
          <rect x="30.1" y="28.2" width="1.9" height="3.4" rx=".5" fill="#fff" stroke="#9fb6c0" strokeWidth=".4" />
          <rect x="32" y="28.2" width="1.9" height="3.4" rx=".5" fill="#fff" stroke="#9fb6c0" strokeWidth=".4" />
        </>
      )
    case 'bear':
      return (
        <>
          <ellipse cx="32" cy="27.8" rx="5.8" ry="4" fill={c.light} />
          <ellipse cx="32" cy="25.6" rx="2.2" ry="1.5" fill="#1b1b22" />
          <path d="M30 28.8 Q32 30.8 34 28.8" stroke="#1b1b22" strokeWidth=".9" fill="none" strokeLinecap="round" />
        </>
      )
    case 'raccoon':
      return (
        <>
          <ellipse cx="32" cy="28" rx="5.4" ry="3.6" fill={c.light} />
          <ellipse cx="32" cy="26" rx="2" ry="1.4" fill="#1b1b22" />
          <path d="M30 29 Q32 30.8 34 29" stroke="#1b1b22" strokeWidth=".9" fill="none" strokeLinecap="round" />
        </>
      )
    case 'meerkat':
      return (
        <>
          <ellipse cx="32" cy="27.4" rx="4.4" ry="3.8" fill={c.light} />
          <path d="M30.4 24.8 L33.6 24.8 L32 26.8 Z" fill="#1b1b22" />
          <path d="M30.4 28.6 Q32 30 33.6 28.6" stroke="#1b1b22" strokeWidth=".8" fill="none" strokeLinecap="round" />
        </>
      )
    case 'owl':
      return <path d="M30.3 24.5 L33.7 24.5 L32 28 Z" fill="#e0a84a" />
    case 'robot':
      return (
        <>
          <rect x="26" y="25" width="12" height="4.6" rx="1.4" fill={c.dark} />
          <path d="M29 25.4 L29 29.2 M32 25.4 L32 29.2 M35 25.4 L35 29.2" stroke={c.light} strokeWidth=".8" />
        </>
      )
    case 'magpie':
      return <path d="M29.4 23.8 L34.6 23.8 L32 31 Z" fill="#b9bdc8" stroke="#6d717c" strokeWidth=".5" />
    case 'parrot':
      return (
        <path
          d="M28.6 23.6 Q32 21.8 35.4 23.6 Q35.8 28.5 32.6 31 Q33 28 32 27 Q31 28 31.4 31 Q28.2 28.5 28.6 23.6 Z"
          fill="#f2b33d"
          stroke="#b57a1a"
          strokeWidth=".5"
        />
      )
    case 'badger':
      return (
        <>
          <ellipse cx="32" cy="27.6" rx="5" ry="3.6" fill={c.light} />
          <ellipse cx="32" cy="25.8" rx="2.1" ry="1.5" fill="#1b1b22" />
          <path d="M30 28.6 Q32 30.4 34 28.6" stroke="#1b1b22" strokeWidth=".8" fill="none" strokeLinecap="round" />
        </>
      )
    case 'lemur':
      return (
        <>
          <ellipse cx="32" cy="27.2" rx="2.6" ry="2" fill={c.dark} />
          <path d="M30.2 29.4 Q32 30.6 33.8 29.4" stroke="#1b1b22" strokeWidth=".7" fill="none" strokeLinecap="round" />
        </>
      )
    case 'tortoise':
      return (
        <>
          <ellipse cx="32" cy="27.6" rx="6" ry="3.8" fill={c.light} />
          <circle cx="30.8" cy="25.6" r=".5" fill="#2f4a24" />
          <circle cx="33.2" cy="25.6" r=".5" fill="#2f4a24" />
          <path d="M29.4 28.4 Q32 30.2 34.6 28.4" stroke="#2f4a24" strokeWidth=".8" fill="none" strokeLinecap="round" />
        </>
      )
    case 'pelican':
      return (
        <>
          <path d="M29.4 22 Q24.4 26.5 26.6 30.6 Q32 33.4 37.4 30.6 Q39.6 26.5 34.6 22 Z" fill="#f0875a" />
          <path
            d="M29.6 16.4 Q32 15.2 34.4 16.4 L33.6 30.6 Q32 32.2 30.4 30.6 Z"
            fill={PELICAN_BILL}
            stroke="#c98a1e"
            strokeWidth=".5"
          />
          <path d="M32 17 L32 29.6" stroke="#c98a1e" strokeWidth=".4" opacity=".6" />
          <circle cx="32" cy="30.8" r="1" fill="#d9473f" />
        </>
      )
    case 'chameleon':
      return (
        <>
          <path d="M23.5 27.4 Q32 31.4 40.5 27.4" stroke={c.dark} strokeWidth=".9" fill="none" strokeLinecap="round" />
          <circle cx="30.6" cy="25.2" r=".45" fill={c.dark} />
          <circle cx="33.4" cy="25.2" r=".45" fill={c.dark} />
        </>
      )
    case 'giraffe':
      return (
        <>
          <ellipse cx="32" cy="27.4" rx="7.4" ry="4.2" fill={c.light} />
          <g fill="#4a2f1a">
            <ellipse cx="29.8" cy="26" rx=".8" ry="1.1" />
            <ellipse cx="34.2" cy="26" rx=".8" ry="1.1" />
          </g>
          <path d="M29.8 29.2 Q32 30.6 34.2 29.2" stroke="#4a2f1a" strokeWidth=".7" fill="none" strokeLinecap="round" />
          <path
            d="M24.2 18.6 L22.6 17.2 M25.6 17.9 L24.6 16.2 M39.8 18.6 L41.4 17.2 M38.4 17.9 L39.4 16.2"
            stroke={c.dark}
            strokeWidth=".6"
            strokeLinecap="round"
          />
        </>
      )
    case 'monkey':
      return (
        <>
          <circle cx="30.8" cy="26.2" r=".5" fill={c.dark} />
          <circle cx="33.2" cy="26.2" r=".5" fill={c.dark} />
          <path d="M29.4 28.8 Q32 31 34.6 28.8" stroke="#1b1b22" strokeWidth=".8" fill="none" strokeLinecap="round" />
        </>
      )
    case 'capuchin':
      return (
        <>
          <circle cx="30.8" cy="26.4" r=".5" fill="#1b1b22" />
          <circle cx="33.2" cy="26.4" r=".5" fill="#1b1b22" />
          <ellipse cx="32" cy="28.4" rx="2.6" ry="1.7" fill={c.light} stroke={c.dark} strokeWidth=".4" />
          <path d="M30.6 30 Q32 31.2 33.4 30" stroke="#1b1b22" strokeWidth=".7" fill="none" strokeLinecap="round" />
        </>
      )
    case 'beaver':
      return (
        <>
          <ellipse cx="32" cy="27" rx="7" ry="4.8" fill={c.light} />
          <ellipse cx="32" cy="24.6" rx="2.6" ry="1.8" fill="#2a1c14" />
          <path d="M29.4 27.6 Q32 29.2 34.6 27.6" stroke="#2a1c14" strokeWidth=".8" fill="none" strokeLinecap="round" />
          <rect x="30.1" y="28.4" width="1.8" height="3" rx=".4" fill="#fff" stroke="#d8cbb4" strokeWidth=".4" />
          <rect x="32.1" y="28.4" width="1.8" height="3" rx=".4" fill="#fff" stroke="#d8cbb4" strokeWidth=".4" />
          <g fill="#5e3b20" opacity=".55">
            <circle cx="27.2" cy="27" r=".45" />
            <circle cx="26.4" cy="28.3" r=".45" />
            <circle cx="36.8" cy="27" r=".45" />
            <circle cx="37.6" cy="28.3" r=".45" />
          </g>
        </>
      )
    default:
      return (
        <>
          <path d="M30.8 25 L33.2 25 L32 26.4 Z" fill={species === 'fox' ? '#1b1b22' : '#ff8fa3'} />
          <path
            d="M29.6 27.4 Q30.8 28.6 32 27.4 Q33.2 28.6 34.4 27.4"
            stroke="#1b1b22"
            strokeWidth=".8"
            fill="none"
            strokeLinecap="round"
          />
          {(species === 'cat' || species === 'mouse' || species === 'squirrel') && (
            <g stroke={c.light === '#9a9aa8' ? '#c9c9d3' : '#5a5a66'} strokeWidth=".5" opacity=".7">
              <path d="M24 26 L17 25" />
              <path d="M24 27.2 L17 28" />
              <path d="M40 26 L47 25" />
              <path d="M40 27.2 L47 28" />
            </g>
          )}
        </>
      )
  }
}
