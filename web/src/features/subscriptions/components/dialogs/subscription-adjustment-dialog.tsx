import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { extendUserSubscription, resetSubscriptionWindows } from '../../api'
import type { UserSubscription } from '../../types'

export type SubscriptionAdjustment = {
  type: 'windows' | 'extend'
  subscription: UserSubscription
}

export function SubscriptionAdjustmentDialog(props: {
  action: SubscriptionAdjustment
  onClose: () => void
  onChanged: () => Promise<void>
}) {
  const { t } = useTranslation()
  const [windows, setWindows] = useState({
    daily: false,
    weekly: false,
    monthly: false,
  })
  const [seconds, setSeconds] = useState('86400')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const active = useRef<AbortController | null>(null)
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
      active.current?.abort()
    }
  }, [])
  const isWindows = props.action.type === 'windows'
  const submit = async () => {
    if (active.current || !mounted.current) return
    if (isWindows && !Object.values(windows).some(Boolean)) {
      setError('Select at least one quota window')
      return
    }
    const duration = Number(seconds)
    if (
      !isWindows &&
      (seconds.trim() === '' ||
        !Number.isSafeInteger(duration) ||
        duration <= 0 ||
        duration > 316224000)
    ) {
      setError('Enter whole seconds from 1 to 316224000')
      return
    }
    const attempt = new AbortController()
    active.current = attempt
    setError('')
    setBusy(true)
    try {
      const result = isWindows
        ? await resetSubscriptionWindows(
            props.action.subscription.id,
            windows,
            attempt.signal
          )
        : await extendUserSubscription(
            props.action.subscription.id,
            duration,
            attempt.signal
          )
      if (!mounted.current || active.current !== attempt) return
      requireServerSuccess(result)
      toast.success(t('Changes saved'))
      await props.onChanged()
      if (mounted.current && active.current === attempt) props.onClose()
    } catch (cause) {
      if (mounted.current && active.current === attempt) {
        handleServerError(cause)
      }
    } finally {
      if (active.current === attempt) {
        active.current = null
        if (mounted.current) setBusy(false)
      }
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) props.onClose()
      }}
      title={t(
        isWindows ? 'Reset selected quota windows' : 'Extend subscription'
      )}
      description={`#${props.action.subscription.id}`}
      footer={
        <>
          <Button variant='outline' disabled={busy} onClick={props.onClose}>
            {t('Cancel')}
          </Button>
          <Button disabled={busy} onClick={() => void submit()}>
            {t('Confirm')}
          </Button>
        </>
      }
    >
      <div className='space-y-4'>
        {isWindows ? (
          <>
            <p className='text-muted-foreground text-sm'>
              {t(
                'Only selected windows are reset. The purchased limits stay unchanged.'
              )}
            </p>
            {(['daily', 'weekly', 'monthly'] as const).map((window) => (
              <Label key={window} className='flex items-center gap-2'>
                <Checkbox
                  checked={windows[window]}
                  disabled={busy}
                  onCheckedChange={(value) =>
                    setWindows((previous) => ({
                      ...previous,
                      [window]: value === true,
                    }))
                  }
                />
                {t(
                  {
                    daily: 'Daily quota window',
                    weekly: 'Weekly quota window',
                    monthly: 'Monthly quota window',
                  }[window]
                )}
              </Label>
            ))}
          </>
        ) : (
          <>
            <p className='text-muted-foreground text-sm'>
              {t(
                'Active subscriptions keep their quota cadence. Expired subscriptions restart with fresh quota windows.'
              )}
            </p>
            <Label htmlFor='subscription-extension-seconds'>
              {t('Extension seconds')}
            </Label>
            <Input
              id='subscription-extension-seconds'
              type='number'
              min={1}
              max={316224000}
              step={1}
              value={seconds}
              disabled={busy}
              onChange={(event) => setSeconds(event.target.value)}
            />
          </>
        )}
        {error && (
          <p role='alert' className='text-destructive text-sm'>
            {t(error)}
          </p>
        )}
      </div>
    </Dialog>
  )
}
