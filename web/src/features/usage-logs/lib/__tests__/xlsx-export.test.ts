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
import { strFromU8, unzipSync } from 'fflate'
import { expect, it } from 'vitest'

import { createXlsxExport, XLSX_LIMIT_MESSAGE } from '../xlsx-export'

it('writes a real OOXML workbook with Unicode, preserved whitespace and text formulas', async () => {
  const writer = createXlsxExport(['时间', 'Details'])
  writer.appendRow([
    ' 中文\r\n<请求>& ',
    '=HYPERLINK("https://example.invalid")',
  ])
  writer.appendRow(['a\u0000b\u000bc', '+SUM(A1)'])
  const blob = await writer.toBlob()
  expect(blob.type).toBe(
    'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'
  )
  const zip = unzipSync(new Uint8Array(await blob.arrayBuffer()))
  expect(Object.keys(zip).sort()).toEqual([
    '[Content_Types].xml',
    '_rels/.rels',
    'xl/_rels/workbook.xml.rels',
    'xl/workbook.xml',
    'xl/worksheets/sheet1.xml',
  ])
  const sheet = new DOMParser().parseFromString(
    strFromU8(zip['xl/worksheets/sheet1.xml']),
    'application/xml'
  )
  expect(sheet.querySelector('parsererror')).toBeNull()
  expect(
    [...sheet.querySelectorAll('t')].map((cell) => cell.textContent)
  ).toEqual([
    '时间',
    'Details',
    ' 中文\r\n<请求>& ',
    '=HYPERLINK("https://example.invalid")',
    'abc',
    '+SUM(A1)',
  ])
  expect(sheet.querySelector('f')).toBeNull()
  expect(sheet.querySelectorAll('c[t="inlineStr"]')).toHaveLength(6)
})

it('rejects oversized cells and columns before producing a truncated workbook', () => {
  const writer = createXlsxExport(['Details'])
  writer.appendRow(['a'.repeat(32767)])
  expect(() => writer.appendRow(['a'.repeat(32768)])).toThrow(
    XLSX_LIMIT_MESSAGE
  )
  expect(() => writer.appendRow(Array<string>(16385).fill(''))).toThrow(
    XLSX_LIMIT_MESSAGE
  )
})
