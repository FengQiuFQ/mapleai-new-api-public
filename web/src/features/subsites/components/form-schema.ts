import { z } from 'zod'

export type SubsiteField = {
  name: string
  label: string
  value?: string
  type?: 'text' | 'number' | 'textarea' | 'url' | 'password' | 'datetime-local'
  options?: { value: string; label: string }[]
  required?: boolean
  min?: number
  max?: number
  integer?: boolean
}

export function subsiteFormSchema(fields: SubsiteField[]) {
  return z.record(z.string(), z.string()).superRefine((values, context) => {
    for (const field of fields) {
      const value = values[field.name] ?? ''
      if (field.required && value.trim() === '') {
        context.addIssue({
          code: 'custom',
          path: [field.name],
          message: 'This field is required',
        })
        continue
      }
      if (
        field.options &&
        !field.options.some((option) => option.value === value)
      ) {
        context.addIssue({
          code: 'custom',
          path: [field.name],
          message: 'Invalid value',
        })
      }
      if (field.type === 'number') {
        const number = Number(value)
        if (
          value.trim() === '' ||
          !Number.isFinite(number) ||
          (field.integer && !Number.isSafeInteger(number)) ||
          (field.min !== undefined && number < field.min) ||
          (field.max !== undefined && number > field.max)
        ) {
          context.addIssue({
            code: 'custom',
            path: [field.name],
            message: 'Invalid value',
          })
        }
      }
      if (
        field.type === 'datetime-local' &&
        value &&
        !Number.isFinite(new Date(value).getTime())
      ) {
        context.addIssue({
          code: 'custom',
          path: [field.name],
          message: 'Invalid value',
        })
      }
      if (value.length > 10000) {
        context.addIssue({
          code: 'custom',
          path: [field.name],
          message: 'Value is too long',
        })
      }
    }
  })
}
