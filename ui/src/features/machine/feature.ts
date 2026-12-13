import { defineFeature } from '../../sdk/feature'

export const feature = defineFeature({
  name: 'machine',
  pages: [{ id: 'load', label: 'Load', inline: true }],
})
