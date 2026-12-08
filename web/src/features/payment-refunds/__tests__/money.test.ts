import { describe, expect, it } from 'vitest'

import { displayToNativeAmount, nativeToDisplayAmount } from '../money'

describe('exact payment units', () => {
  it.each([
    ['12345', 'minor', 2, '123.45'],
    ['1', 'minor', 2, '0.01'],
    ['12345', 'minor', 3, '12.345'],
    ['12345', 'minor', 0, '12345'],
    ['12.34', 'major', 0, '12.34'],
    ['900719925474099123', 'minor', 2, '9007199254740991.23'],
  ] as const)(
    'preserves %s %s units with exponent %i',
    (raw, unit, exponent, display) => {
      expect(nativeToDisplayAmount(raw, unit, exponent)).toBe(display)
      expect(displayToNativeAmount(display, unit, exponent)).toBe(raw)
    }
  )

  it.each(['NaN', '1e2', '-1', '+1', ' 1', '01', '1.', 'Infinity'])(
    'rejects invalid input %s',
    (raw) => {
      expect(() => displayToNativeAmount(raw, 'minor', 2)).toThrow()
    }
  )

  it('rejects unsupported precision without rounding a refund', () => {
    expect(() => displayToNativeAmount('1.001', 'minor', 2)).toThrow()
    expect(() => displayToNativeAmount('1.1', 'minor', 0)).toThrow()
    expect(displayToNativeAmount('1.000', 'minor', 2)).toBe('100')
  })
})
