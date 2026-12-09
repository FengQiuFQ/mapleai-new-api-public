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
export type FreeFastSchedule = {
  free_fast_enabled?: boolean
  free_fast_start_time?: string
  free_fast_end_time?: string
}

const DAY_MS = 24 * 60 * 60 * 1000
const SHANGHAI_OFFSET_MS = 8 * 60 * 60 * 1000

function timeOfDay(value: string): number | null {
  if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(value)) return null
  const [hour, minute] = value.split(':').map(Number)
  return (hour * 60 + minute) * 60 * 1000
}

/** The public daily schedule is always in Asia/Shanghai, independent of the browser zone. */
export function getFreeFastWindow(schedule: FreeFastSchedule, now: number) {
  if (schedule.free_fast_enabled !== true) return null
  const start = timeOfDay(schedule.free_fast_start_time ?? '14:00')
  const end = timeOfDay(schedule.free_fast_end_time ?? '17:00')
  if (start === null || end === null || start === end) return null

  const localTime = (((now + SHANGHAI_OFFSET_MS) % DAY_MS) + DAY_MS) % DAY_MS
  const active =
    start < end
      ? localTime >= start && localTime < end
      : localTime >= start || localTime < end
  const untilStart = (start - localTime + DAY_MS) % DAY_MS || DAY_MS
  const untilEnd = (end - localTime + DAY_MS) % DAY_MS || DAY_MS

  return { active, nextChangeMs: Math.min(untilStart, untilEnd) }
}
