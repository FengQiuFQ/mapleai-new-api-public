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
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'

import { Wallet } from '@/features/wallet'
import { WALLET_SECTIONS } from '@/features/wallet/constants'

const walletSearchSchema = z.object({
  show_history: z.boolean().optional(),
  section: z.enum(WALLET_SECTIONS).optional().catch(undefined),
  crypto_order: z
    .string()
    .regex(/^[a-zA-Z0-9_-]{1,100}$/)
    .optional()
    .catch(undefined),
})

export const Route = createFileRoute('/_authenticated/wallet/')({
  component: RouteComponent,
  validateSearch: walletSearchSchema,
})

function RouteComponent() {
  const search = Route.useSearch()
  return (
    <Wallet
      initialShowHistory={search.show_history}
      section={search.section}
      resumeCryptoOrderId={search.crypto_order}
    />
  )
}
