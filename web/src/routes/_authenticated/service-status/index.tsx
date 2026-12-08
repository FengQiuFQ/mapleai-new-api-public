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

import { ServiceStatus } from '@/features/service-status'
import {
  DEFAULT_SERVICE_STATUS_RANGE,
  SERVICE_STATUS_RANGES,
} from '@/features/service-status/types'

const serviceStatusSearchSchema = z.object({
  range: z.enum(SERVICE_STATUS_RANGES).optional().catch(undefined),
})

export const Route = createFileRoute('/_authenticated/service-status/')({
  component: RouteComponent,
  validateSearch: serviceStatusSearchSchema,
})

function RouteComponent() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <ServiceStatus
      range={search.range ?? DEFAULT_SERVICE_STATUS_RANGE}
      onRangeChange={(range) =>
        void navigate({ search: { range }, replace: true })
      }
    />
  )
}
