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
import { getRouteApi } from '@tanstack/react-router'
import { Loader2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { actorScope, useActorScope } from '@/hooks/use-actor-scope'
import { useStatus } from '@/hooks/use-status'
import dayjs from '@/lib/dayjs'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import { exportLogs } from '../../api'
import {
  downloadCsv,
  getLogCsvHeader,
  getLogCsvRow,
  toCsvLine,
} from '../../lib/export'
import { buildApiParams, getDefaultTimeRange } from '../../lib/utils'
import {
  createXlsxExport,
  downloadXlsx,
  XLSX_LIMIT_MESSAGE,
} from '../../lib/xlsx-export'
import { CompactDateTimeRangePicker } from '../compact-date-time-range-picker'
import { useLogsViewScope } from '../usage-logs-provider'

const route = getRouteApi('/_authenticated/usage-logs/$section')
const DAY_MS = 24 * 60 * 60 * 1000
const DEFAULT_MAX_RANGE_DAYS = 365

/**
 * Export button for the common logs page. It asks for the time range, then
 * downloads the logs of the current view with the page's other filters as a
 * CSV or Excel file. Administrators in the all-users view export every user's logs.
 */
export function ExportLogsDialog() {
  const { t } = useTranslation()
  const actor = useActorScope()
  const searchParams = route.useSearch()
  const { canManageScope, isAdminView } = useLogsViewScope()
  const { status } = useStatus()
  const [open, setOpen] = useState(false)
  const [range, setRange] = useState<{ start?: Date; end?: Date }>({})
  const [exportedCount, setExportedCount] = useState<number | null>(null)
  const abortRef = useRef<AbortController | null>(null)

  useEffect(() => () => abortRef.current?.abort(), [])
  useEffect(() => {
    abortRef.current?.abort()
    abortRef.current = null
    setExportedCount(null)
    setOpen(false)
    return () => abortRef.current?.abort()
  }, [actor, isAdminView])

  if (!canManageScope && status?.log_export_enabled === false) return null

  const maxDays = status?.log_max_range_days || DEFAULT_MAX_RANGE_DAYS
  const startMs = range.start?.getTime()
  const endMs = range.end?.getTime()
  let rangeError: string | null = null
  if (startMs !== undefined && endMs !== undefined) {
    if (endMs < startMs) {
      rangeError = t('End time must be after start time')
    } else if (Math.min(endMs, Date.now()) - startMs > maxDays * DAY_MS) {
      rangeError = t('The time range cannot exceed {{days}} days', {
        days: maxDays,
      })
    }
  }
  const exporting = exportedCount !== null
  const canExport =
    startMs !== undefined && endMs !== undefined && !rangeError && !exporting

  const handleOpenChange = (nextOpen: boolean) => {
    if (nextOpen) {
      const defaults = getDefaultTimeRange()
      setRange({
        start: searchParams.startTime
          ? new Date(searchParams.startTime)
          : defaults.start,
        end: searchParams.endTime
          ? new Date(searchParams.endTime)
          : defaults.end,
      })
    } else {
      abortRef.current?.abort()
      abortRef.current = null
      setExportedCount(null)
    }
    setOpen(nextOpen)
  }

  const handleExport = async (format: 'csv' | 'xlsx') => {
    if (!canExport || !range.start || !range.end || abortRef.current) return
    const controller = new AbortController()
    const checkCurrent = () => {
      if (actorScope(useAuthStore.getState().auth) !== actor) controller.abort()
      controller.signal.throwIfAborted()
    }
    abortRef.current = controller
    const header = getLogCsvHeader(isAdminView, t)
    const lines = format === 'csv' ? [toCsvLine(header)] : []
    const workbook = format === 'xlsx' ? createXlsxExport(header) : null
    let processed = 0
    setExportedCount(0)
    try {
      const count = await exportLogs(
        {
          ...buildApiParams({
            page: 1,
            pageSize: 1,
            searchParams,
            isAdmin: isAdminView,
          }),
          p: undefined,
          page_size: undefined,
          start_timestamp: Math.floor(range.start.getTime() / 1000),
          end_timestamp: Math.floor(range.end.getTime() / 1000),
        },
        isAdminView,
        {
          signal: controller.signal,
          onLog: (log) => {
            checkCurrent()
            const cells = getLogCsvRow(log, isAdminView, t)
            if (workbook) workbook.appendRow(cells)
            else lines.push(toCsvLine(cells))
            processed++
            if (processed % 500 === 0) setExportedCount(processed)
          },
        }
      )
      checkCurrent()
      const filename = `usage-logs-${dayjs(range.start).format('YYYYMMDD')}-${dayjs(range.end).format('YYYYMMDD')}`
      if (workbook) {
        const blob = await workbook.toBlob()
        checkCurrent()
        downloadXlsx(`${filename}.xlsx`, blob)
      } else downloadCsv(`${filename}.csv`, lines)
      toast.success(t('Exported {{count}} logs', { count }))
      setOpen(false)
    } catch (error) {
      if (!controller.signal.aborted) {
        if (error instanceof Error && error.message === XLSX_LIMIT_MESSAGE) {
          toast.error(t(XLSX_LIMIT_MESSAGE))
        } else handleServerError(error, t('Failed to export logs'))
      }
    } finally {
      if (abortRef.current === controller) {
        abortRef.current = null
        setExportedCount(null)
      }
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={handleOpenChange}
      trigger={
        <Button type='button' variant='outline'>
          {t('Export')}
        </Button>
      }
      title={t('Export logs')}
      description={t(
        'Choose a time range of up to {{days}} days. The other filters on this page also apply.',
        { days: maxDays }
      )}
      contentClassName='sm:max-w-md'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => handleOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='button'
            variant='outline'
            onClick={() => handleExport('csv')}
            disabled={!canExport}
            aria-busy={exporting}
          >
            {t('Export CSV')}
          </Button>
          <Button
            type='button'
            onClick={() => handleExport('xlsx')}
            disabled={!canExport}
            aria-busy={exporting}
          >
            {exporting && <Loader2 className='animate-spin' />}
            {t('Export Excel')}
          </Button>
        </>
      }
    >
      <div className='space-y-2'>
        <CompactDateTimeRangePicker
          start={range.start}
          end={range.end}
          onChange={setRange}
        />
        {rangeError && (
          <p role='alert' className='text-destructive text-sm'>
            {rangeError}
          </p>
        )}
        {exporting && (
          <p aria-live='polite' className='text-muted-foreground text-sm'>
            {t('Exported {{count}} logs', { count: exportedCount })}
          </p>
        )}
      </div>
    </Dialog>
  )
}
