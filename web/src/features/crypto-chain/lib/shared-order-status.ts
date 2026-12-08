import type { TFunction } from 'i18next'

export function sharedOrderStatusLabel(status: string, t: TFunction) {
  const labels: Record<string, string> = {
    pending: t('Pending'),
    confirming: t('Confirming'),
    paid: t('Paid'),
    expired: t('Expired'),
    cancelled: t('Cancelled'),
    manual_review: t('Needs review'),
  }
  return labels[status] ?? status
}
