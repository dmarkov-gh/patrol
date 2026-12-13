import { Palette } from 'lucide-react'

import { defineFeature } from '../../sdk/feature'

export const feature = defineFeature({
  name: 'page',
  pages: [{ id: 'ui-kit', label: 'UI kit', meta: 'Every element of the page, in its own tab', icon: Palette }],
})
