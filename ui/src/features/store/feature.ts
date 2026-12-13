import { defineFeature } from '../../sdk/feature'

export const feature = defineFeature({
  name: 'store',
  pages: [
    { id: 'disk', inline: true },
    { id: 'tables', label: 'Tables', inline: true },
  ],
})
