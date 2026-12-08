import { zodResolver } from '@hookform/resolvers/zod'
import { useEffect, useId, useRef } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'

import type { SubsiteAction } from '../api'
import { subsiteFormSchema, type SubsiteField } from './form-schema'

export type { SubsiteField } from './form-schema'

export type SubsiteFormAction = {
  title: string
  description?: string
  fields: SubsiteField[]
  build: (values: Record<string, string>) => SubsiteAction
}

export function SubsiteActionForm(props: {
  action: SubsiteFormAction
  busy: boolean
  onClose: () => void
  onSubmit: (action: SubsiteAction) => Promise<boolean>
}) {
  const { t } = useTranslation()
  const id = useId()
  const form = useForm<Record<string, string>>({
    resolver: zodResolver(subsiteFormSchema(props.action.fields)),
    defaultValues: Object.fromEntries(
      props.action.fields.map((field) => [field.name, field.value ?? ''])
    ),
  })
  const mounted = useRef(true)
  const close = useRef(props.onClose)
  close.current = props.onClose
  const setValue = form.setValue
  const fields = props.action.fields
  useEffect(() => {
    mounted.current = true
    const clear = () => {
      for (const field of fields) {
        if (field.type === 'password') setValue(field.name, '')
      }
    }
    const hidden = () => {
      if (document.visibilityState !== 'hidden') return
      clear()
      close.current()
    }
    document.addEventListener('visibilitychange', hidden)
    return () => {
      mounted.current = false
      clear()
      document.removeEventListener('visibilitychange', hidden)
    }
  }, [fields, setValue])
  const submit = form.handleSubmit(async (values) => {
    try {
      if (await props.onSubmit(props.action.build(values))) {
        if (mounted.current) props.onClose()
      }
    } finally {
      for (const field of fields) {
        if (field.type !== 'password') continue
        values[field.name] = ''
        if (mounted.current) setValue(field.name, '')
      }
    }
  })
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !props.busy) props.onClose()
      }}
      title={t(props.action.title)}
      description={
        props.action.description ? t(props.action.description) : undefined
      }
      footer={
        <>
          <Button
            variant='outline'
            disabled={props.busy}
            onClick={props.onClose}
          >
            {t('Cancel')}
          </Button>
          <Button type='submit' form={id} disabled={props.busy}>
            {t('Save changes')}
          </Button>
        </>
      }
    >
      <form id={id} onSubmit={submit} className='space-y-4'>
        {props.action.fields.map((field) => {
          const fieldID = `${id}-${field.name}`
          const error = form.formState.errors[field.name]
          let input
          if (field.options) {
            input = (
              <NativeSelect
                id={fieldID}
                {...form.register(field.name)}
                aria-invalid={Boolean(error)}
              >
                {field.options.map((option) => (
                  <NativeSelectOption key={option.value} value={option.value}>
                    {t(option.label)}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            )
          } else if (field.type === 'textarea') {
            input = (
              <Textarea
                id={fieldID}
                {...form.register(field.name)}
                aria-invalid={Boolean(error)}
              />
            )
          } else {
            input = (
              <Input
                id={fieldID}
                type={field.type ?? 'text'}
                step={
                  field.type === 'number' && !field.integer ? 'any' : undefined
                }
                min={field.min}
                max={field.max}
                autoComplete={
                  field.type === 'password' ? 'new-password' : 'off'
                }
                {...form.register(field.name)}
                aria-invalid={Boolean(error)}
              />
            )
          }
          return (
            <div className='space-y-2' key={field.name}>
              <Label htmlFor={fieldID}>{t(field.label)}</Label>
              {input}
              {error?.message && (
                <p role='alert' className='text-destructive text-sm'>
                  {t(error.message)}
                </p>
              )}
            </div>
          )
        })}
      </form>
    </Dialog>
  )
}
