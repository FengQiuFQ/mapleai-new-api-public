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
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'

import type { InvoiceStatus } from './types'

const labels: Record<InvoiceStatus, string> = {
  PENDING_REVIEW: 'Awaiting invoice review',
  SUBMITTING: 'Submitting invoice',
  QUEUED: 'Invoice queued',
  UNKNOWN: 'Invoice reconciliation required',
  PENDING: 'Invoice processing',
  COMPLETED: 'Invoice issued',
  REJECTED: 'Invoice rejected',
  CANCELLED: 'Invoice cancelled',
}

export function InvoiceStatusBadge({
  status,
  redFlushStatus,
}: {
  status: InvoiceStatus
  redFlushStatus?: string
}) {
  const { t } = useTranslation()
  let variant: 'success' | 'warning' | 'neutral' = 'neutral'
  if (status === 'COMPLETED') variant = 'success'
  if (status === 'UNKNOWN') variant = 'warning'
  if (redFlushStatus === 'COMPLETED') variant = 'warning'
  return (
    <StatusBadge
      copyable={false}
      variant={variant}
      label={t(
        redFlushStatus === 'COMPLETED'
          ? 'Invoice red-flushed'
          : (labels[status] ?? 'Unknown')
      )}
    />
  )
}
