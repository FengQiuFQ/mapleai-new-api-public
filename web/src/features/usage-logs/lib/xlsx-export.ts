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

export const XLSX_LIMIT_MESSAGE =
  'The Excel worksheet is too large. Export as CSV instead.'

const XML_PREFIX = '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
const SPREADSHEET_NS =
  'http://schemas.openxmlformats.org/spreadsheetml/2006/main'
const RELATIONSHIPS_NS =
  'http://schemas.openxmlformats.org/officeDocument/2006/relationships'
const PACKAGE_RELATIONSHIPS_NS =
  'http://schemas.openxmlformats.org/package/2006/relationships'

function cellXml(value: string): string {
  if (value.length > 32767) throw new Error(XLSX_LIMIT_MESSAGE)
  // XML 1.0 excludes these control characters. Literal CR is encoded so XML
  // newline normalisation does not change the exported cell's value.
  const text = value
    // eslint-disable-next-line no-control-regex -- Strip XML 1.0 forbidden code points.
    .replaceAll(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\ufffe\uffff]/g, '')
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('\r', '&#13;')
  // Every value is an inline string, including text beginning with = or +.
  // There is deliberately no spreadsheet formula or external-link writer.
  return `<c t="inlineStr"><is><t xml:space="preserve">${text}</t></is></c>`
}

/** Write-only OOXML export; the ZIP dependency loads only after export succeeds. */
export function createXlsxExport(header: string[]) {
  const rows: string[] = []
  const appendRow = (cells: string[]) => {
    if (rows.length >= 1048576 || cells.length > 16384) {
      throw new Error(XLSX_LIMIT_MESSAGE)
    }
    rows.push(`<row>${cells.map(cellXml).join('')}</row>`)
  }
  appendRow(header)

  return {
    appendRow,
    async toBlob(): Promise<Blob> {
      const { strToU8, zipSync } = await import('fflate')
      const files = {
        '[Content_Types].xml':
          '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>',
        '_rels/.rels': `<Relationships xmlns="${PACKAGE_RELATIONSHIPS_NS}"><Relationship Id="rId1" Type="${RELATIONSHIPS_NS}/officeDocument" Target="xl/workbook.xml"/></Relationships>`,
        'xl/workbook.xml': `<workbook xmlns="${SPREADSHEET_NS}" xmlns:r="${RELATIONSHIPS_NS}"><sheets><sheet name="Usage" sheetId="1" r:id="rId1"/></sheets></workbook>`,
        'xl/_rels/workbook.xml.rels': `<Relationships xmlns="${PACKAGE_RELATIONSHIPS_NS}"><Relationship Id="rId1" Type="${RELATIONSHIPS_NS}/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
        'xl/worksheets/sheet1.xml': `<worksheet xmlns="${SPREADSHEET_NS}"><sheetData>${rows.join('')}</sheetData></worksheet>`,
      }
      const archive = zipSync(
        Object.fromEntries(
          Object.entries(files).map(([path, xml]) => [
            path,
            new Uint8Array(strToU8(XML_PREFIX + xml)),
          ])
        )
      )
      return new Blob([new Uint8Array(archive)], {
        type: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
      })
    },
  }
}

export function downloadXlsx(filename: string, blob: Blob): void {
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = filename
  anchor.click()
  URL.revokeObjectURL(url)
}
