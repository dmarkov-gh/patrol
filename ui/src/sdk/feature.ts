import { type LucideIcon } from 'lucide-react'

export { BOARD_ID, FOREMAN, INSPECTOR, STEWARD } from '../pages/leader/leader'

// `meta` and `icon` draw the page's row in the Pages block of the feature page.
export type FeatureNav = { id: string; label: string; order: number; leader?: string; meta: string; icon: LucideIcon }
export type FeaturePage =
  | { id: string; inline: true; label?: string }
  | { id: string; inline?: false; label: string; meta: string; icon: LucideIcon }

export type FeatureUi = {
  name: string
  nav?: FeatureNav
  pages?: FeaturePage[]
}

export const defineFeature = (f: FeatureUi): FeatureUi => f
