/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useMemo } from 'react'

import { Footer } from '@/components/layout/components/footer'
import { resolveSiteOrigin } from '@/features/connect/lib/site-origin'
import { SORT_OPTIONS } from '@/features/pricing/constants'
import { usePricingData } from '@/features/pricing/hooks/use-pricing-data'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'

import {
  orderShowcaseModels,
  orderShowcaseVendors,
} from '../lib/showcase-models'
import { MapleClosing } from './closing'
import { MapleConnect } from './connect'
import { MapleConsole } from './console'
import { MapleFaq } from './faq'
import { MapleHero } from './hero'
import { MapleModelShowcase } from './model-showcase'

/**
 * Default landing page, shown when the operator has not set custom content.
 * It reads in the order a visitor decides: what it is, what it costs, how to
 * connect, what the console gives them, the remaining questions, then go.
 */
export function MapleHome(props: { isAuthenticated: boolean }) {
  const { status } = useStatus()
  const { systemName } = useSystemConfig()
  const pricing = usePricingData()

  const origin = resolveSiteOrigin(
    status?.server_address,
    window.location.origin
  )
  const showcase = useMemo(
    () => orderShowcaseModels(pricing.models, pricing.modelOrder),
    [pricing.models, pricing.modelOrder]
  )
  const vendors = useMemo(
    () => orderShowcaseVendors(pricing.vendors, showcase.models),
    [pricing.vendors, showcase.models]
  )
  const modelNames = useMemo(
    () => showcase.models.map((model) => model.model_name),
    [showcase.models]
  )

  return (
    <>
      <MapleHero isAuthenticated={props.isAuthenticated} origin={origin} />
      <MapleModelShowcase
        models={showcase.models}
        vendors={vendors}
        orderedByDemand={showcase.orderedBy === SORT_OPTIONS.MOST_REQUESTS}
        priceRate={pricing.priceRate}
        usdExchangeRate={pricing.usdExchangeRate}
        siteName={systemName}
      />
      <MapleConnect
        isAuthenticated={props.isAuthenticated}
        origin={origin}
        siteName={systemName}
        modelNames={modelNames}
      />
      <MapleConsole modelNames={modelNames} />
      <MapleFaq />
      <MapleClosing isAuthenticated={props.isAuthenticated} />
      <Footer />
    </>
  )
}
