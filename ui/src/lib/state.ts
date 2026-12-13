export const OFFLINE_WHY = 'patrol is not answering'

export type StateTone = 'you' | 'fail' | 'work' | 'idle'

export const STATE_WORD: Record<StateTone, string> = {
  you: 'asks you',
  fail: 'failing',
  work: 'working',
  idle: 'idle',
}
