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
import { useAuthStore } from '@/stores/auth-store'

import type { NativePaymentOrder } from '../types'

export function nativePaymentIdentity(
  auth = useAuthStore.getState().auth
): string {
  return [auth.user?.id, auth.user?.subsite_id ?? 0, auth.session?.sid].join(
    ':'
  )
}

export function isEpayCheckoutURL(value: string): boolean {
  if (!value || value.length > 8192 || value.trim() !== value) return false
  try {
    const url = new URL(value)
    return (
      url.protocol === 'https:' &&
      !url.username &&
      !url.password &&
      !url.hash &&
      !url.port &&
      url.hostname !== 'localhost' &&
      !url.hostname.endsWith('.localhost') &&
      !url.hostname.endsWith('.local') &&
      !/^[\d.]+$/.test(url.hostname) &&
      !url.hostname.includes(':')
    )
  } catch {
    return false
  }
}

export function isNativePaymentQR(method: string, value: string): boolean {
  if (!value || value.length > 2048 || value.trim() !== value) return false
  try {
    const url = new URL(value)
    if (url.username || url.password || url.hash || url.href !== value) {
      return false
    }
    if (method === 'alipay') {
      return (
        url.protocol === 'https:' &&
        url.host === 'qr.alipay.com' &&
        !url.search &&
        /^[A-Za-z0-9_/-]+$/.test(url.pathname.slice(1))
      )
    }
    const keys = [...url.searchParams.keys()]
    if (method !== 'wxpay') return false
    if (
      url.protocol === 'https:' &&
      ['wxaurl.cn', 'wxmpurl.cn'].includes(url.host)
    ) {
      return !url.search && /^[A-Za-z0-9_/-]+$/.test(url.pathname.slice(1))
    }
    if (url.protocol === 'https:' && url.host === 'weixin.qq.com') {
      return !url.search && /^\/q\/[A-Za-z0-9_-]+$/.test(url.pathname)
    }
    if (
      (url.protocol === 'https:' &&
        url.host === 'wxp.tenpay.com' &&
        url.pathname === '/f2f') ||
      (url.protocol === 'weixin:' &&
        url.host === 'dl' &&
        url.pathname === '/business/')
    ) {
      return (
        keys.length === 1 &&
        keys[0] === 't' &&
        /^[A-Za-z0-9_-]+$/.test(url.searchParams.get('t') || '')
      )
    }
    return (
      url.protocol === 'weixin:' &&
      url.host === 'wxpay' &&
      url.pathname === '/bizpayurl' &&
      keys.length === 1 &&
      keys[0] === 'pr' &&
      /^[A-Za-z0-9_-]+$/.test(url.searchParams.get('pr') || '')
    )
  } catch {
    return false
  }
}

export function isUSDTPaymentTransfer(
  transfer: NativePaymentOrder['usdt']
): transfer is NonNullable<NativePaymentOrder['usdt']> {
  return Boolean(
    transfer &&
    transfer.network === 'TRC20' &&
    /^T[1-9A-HJ-NP-Za-km-z]{33}$/.test(transfer.address) &&
    /^[0-9]{1,12}(?:\.[0-9]{1,6})?$/.test(transfer.amount) &&
    Number(transfer.amount) > 0 &&
    Number.isSafeInteger(transfer.expires_at) &&
    transfer.expires_at > 0
  )
}
