export type PaymentAmountUnit = 'minor' | 'major'

function canonicalAmount(raw: string): string {
  if (raw.length > 80 || !/^(0|[1-9]\d*)(\.\d+)?$/.test(raw)) {
    throw new Error('Invalid payment amount')
  }
  return raw.includes('.') ? raw.replace(/0+$/, '').replace(/\.$/, '') : raw
}

function validateUnit(unit: PaymentAmountUnit, exponent: number) {
  if (
    (unit !== 'minor' && unit !== 'major') ||
    !Number.isInteger(exponent) ||
    exponent < 0 ||
    exponent > 3
  ) {
    throw new Error('Invalid payment amount unit')
  }
}

export function nativeToDisplayAmount(
  raw: string,
  unit: PaymentAmountUnit,
  exponent: number
): string {
  validateUnit(unit, exponent)
  const amount = canonicalAmount(raw)
  if (unit === 'major' || exponent === 0) return amount
  if (amount.includes('.')) throw new Error('Invalid minor payment amount')
  const padded = amount.padStart(exponent + 1, '0')
  return canonicalAmount(
    `${padded.slice(0, -exponent)}.${padded.slice(-exponent)}`
  )
}

export function displayToNativeAmount(
  raw: string,
  unit: PaymentAmountUnit,
  exponent: number
): string {
  validateUnit(unit, exponent)
  const amount = canonicalAmount(raw)
  if (unit === 'major') return amount
  const [whole, fraction = ''] = amount.split('.')
  if (fraction.length > exponent) {
    throw new Error('Payment amount has excess precision')
  }
  return BigInt(`${whole}${fraction.padEnd(exponent, '0')}`).toString()
}
