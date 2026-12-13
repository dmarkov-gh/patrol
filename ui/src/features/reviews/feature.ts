import { ScanEye } from 'lucide-react'

import { defineFeature, INSPECTOR } from '../../sdk/feature'

export const feature = defineFeature({
  name: 'reviews',
  nav: { id: 'reviews', label: 'Reviews', order: 40, leader: INSPECTOR, meta: 'MRs under review', icon: ScanEye },
})
