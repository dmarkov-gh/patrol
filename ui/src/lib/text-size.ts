import { fixtureState } from '../fixtures/fixture'
import { fullPhone } from './entry'
import { useBoardSlice } from './store'

const SCALES: { [size: string]: number } = { large: 1.15, larger: 1.3 }

const FIXTURE_SIZES: { [state: string]: string } = { 'text-large': 'large', 'text-larger': 'larger' }

export const textSize = (stored = 'default') => FIXTURE_SIZES[fixtureState() ?? ''] ?? stored

// A paired phone's size is the system's.
export const textScale = (size?: string): number => (fullPhone() ? 1 : (SCALES[textSize(size)] ?? 1))

export const useTextScale = () => useBoardSlice(b => textScale(b?.text_size?.size))
