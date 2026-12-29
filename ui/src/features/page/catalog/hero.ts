import type { Named } from './types'

const hero = (name: string, note: string, covers?: string[]): Named => ({ name, note, covers })

export const HERO_ITEMS: Named[] = [
  hero('Off', 'the agent is off: an unlit lamp, Lights out.; its switch lights it, Still nobody.'),
  hero('Away', "no run for 15 minutes: the role's garage, board or mug answers a click; the state reads away"),
  hero('Idle', 'on hand with nothing to do: All clear'),
  hero('Working', 'On it, the canvas light shimmers in work and the dot after the name pulses'),
  hero('Waiting', 'its turn ended, waiting on another'),
  hero('Asks you', 'Waits only for you, the canvas light pulses in you'),
  hero('Finishing', 'intake paused: the pause mark on its shoulder, On a break'),
  hero('Stopping', 'sessions are saving'),
  hero('Not responding', 'state unavailable, the canvas light interferes in fail'),
  hero(
    'Patrol',
    'the live robot by state and tone, its head by state, the page’s hero idle and busy, Watching, Away and Disconnected',
    ['PatrolHero'],
  ),
  hero(
    'Live heroes',
    'planner, chat, review, rollout, scout, kitten, user, the area critters, the chameleon, supervisor, pipeline and shell by tone',
  ),
  hero('Light', 'the canvas light in work, you, fail, done and idle'),
  hero(
    'Cast',
    'every kind at a glance, the picked kind in every body and head pose, moods and every kind’s head in its square box',
    ['CastBlock'],
  ),
  hero('Home zone', 'state marks on the shoulder, guests and an expert along the bottom'),
  hero('Fixed scene', 'two rows of two: none to four spots'),
  hero('Patrol grid', 'one big, two medium, three and four small, 2+1, 1+2, a lone one at its own size'),
  hero('Mini strip', 'icons only, from the left: two chips, eight, and +N'),
  hero('Patrol acts', 'query, planner, steward, idle, paused'),
  hero('Steward acts', 'wrap, sage, review, design, code, duty, idle'),
  hero('View acts', 'task, review, tasks and reviews heroes'),
  hero('Reactions', 'a played event flashes the spot it concerns'),
  hero(
    'Events',
    'a run ends: a particle from its spot to the critter, green or red; a your-move row: the critter turns and points; sockets of the slot holders fill and free on a spring; the steward’s groom and land items drop into the outside spot; reduced motion: end state only',
  ),
  hero(
    'Spot kinds',
    'every registry kind of the Patrol, leader and item sets at each size it takes, its max down to its min, then its mini chip; a shrunk size and the chip open the card of the full size; the devkube kind lists the held namespaces with their holders and the tasks waiting; the power kind lists docker and kind in motion, a line each linking to its feature page',
    ['Heroes', 'DevkubeSpot', 'PowerSpot', 'DeliveriesSpot', 'MREventsSpot'],
  ),
  hero('Long title line', 'a long nick, work dot, state, slots, two icon buttons and ⋯ at 430'),
  hero('Long state', 'a long state cut to one line with its tip, the title and two icon buttons kept at 430'),
  hero('Long act line', 'an act line of many #IDs and a wait on you'),
  hero('Long spots', 'spots and says with long text, cut where they must'),
  hero('Helper tiles', 'crew as critter heads, by the fixture: nobody, long names, a failing and an asking helper'),
]

// The Hero pages: each a group of hero items, nested under Hero in the tree.
export const HERO_PAGES: [string, string, string[]][] = [
  [
    'states',
    'States',
    [
      'Off',
      'Away',
      'Idle',
      'Working',
      'Waiting',
      'Asks you',
      'Finishing',
      'Stopping',
      'Not responding',
      'Patrol',
      'Live heroes',
      'Light',
    ],
  ],
  ['critter', 'Critter', ['Cast', 'Home zone']],
  ['layout', 'Layout', ['Fixed scene', 'Patrol grid', 'Mini strip']],
  ['spots', 'Spots', ['Spot kinds']],
  ['acts', 'Acts', ['Patrol acts', 'Steward acts', 'View acts', 'Reactions', 'Events']],
  ['long', 'Long text', ['Long title line', 'Long state', 'Long act line', 'Long spots']],
]
export const CREW_NAMES = ['Helper tiles']
