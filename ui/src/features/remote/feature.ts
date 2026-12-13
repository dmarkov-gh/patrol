import { defineFeature } from '../../sdk/feature'

export const feature = defineFeature({
  name: 'remote',
  pages: [
    { id: 'tailnet', label: 'Tailnet', inline: true },
    { id: 'lan', label: 'LAN', inline: true },
    { id: 'desktop', label: 'Desktop', inline: true },
  ],
})
