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
import { zodResolver } from '@hookform/resolvers/zod'
import { Loader2 } from 'lucide-react'
import { useEffect, useId, useMemo, useState, type ReactNode } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { Trans, useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import type { z } from 'zod'

import { Dialog } from '@/components/dialog'
import {
  HumanVerification,
  useHumanVerification,
} from '@/components/human-verification'
import { PasswordInput } from '@/components/password-input'
import {
  PasswordConfirmationStatus,
  PasswordStrength,
} from '@/components/password-strength'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  InputOTP,
  InputOTPGroup,
  InputOTPSlot,
} from '@/components/ui/input-otp'
import { Label } from '@/components/ui/label'
import { register, wechatLoginByCode } from '@/features/auth/api'
import { LegalConsent } from '@/features/auth/components/legal-consent'
import { OAuthProviders } from '@/features/auth/components/oauth-providers'
import { registerFormSchema } from '@/features/auth/constants'
import { useAuthRedirect } from '@/features/auth/hooks/use-auth-redirect'
import { useEmailVerification } from '@/features/auth/hooks/use-email-verification'
import {
  getAffiliateCode,
  saveAffiliateCode,
} from '@/features/auth/lib/storage'
import { useStatus } from '@/hooks/use-status'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { createServerError } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

export function SignUpForm({
  className,
  ...props
}: React.HTMLAttributes<HTMLFormElement>) {
  const { t } = useTranslation()
  const [isLoading, setIsLoading] = useState(false)
  const [step, setStep] = useState<'account' | 'verification'>('account')
  const [verificationCode, setVerificationCode] = useState('')
  const [invitationCode, setInvitationCode] = useState('')
  const [invitationError, setInvitationError] = useState('')
  const [agreedToLegal, setAgreedToLegal] = useState(false)
  const [agreedToRegions, setAgreedToRegions] = useState(false)
  const regionsConsentId = useId()
  const [wechatCode, setWeChatCode] = useState('')
  const [isWeChatDialogOpen, setIsWeChatDialogOpen] = useState(false)
  const [isWeChatSubmitting, setIsWeChatSubmitting] = useState(false)
  // Cap tokens are bound to one action, so the widget solves for the action
  // the visitor is expected to take next: sending the code, then registering.
  const [nextAction, setNextAction] = useState<'email' | 'register'>('email')
  const legalConsentErrorMessage = t('Please agree to the legal terms first')

  const { status } = useStatus()
  const emailVerificationRequired = !!status?.email_verification
  const invitationRequired = !!status?.registration_invitation_required
  const isVerificationStep =
    emailVerificationRequired && step === 'verification'
  const verificationScope =
    emailVerificationRequired && nextAction === 'email' ? 'email' : 'register'
  const verification = useHumanVerification(verificationScope)
  const oauthVerification = useHumanVerification('login')
  const wechatVerification = useHumanVerification('login')
  const { redirectToLogin, handleLoginResult } = useAuthRedirect()
  const {
    isSending: isSendingCode,
    secondsLeft,
    isActive,
    sendCode,
  } = useEmailVerification({ verification })

  const form = useForm<z.infer<typeof registerFormSchema>>({
    resolver: zodResolver(registerFormSchema),
    defaultValues: {
      username: '',
      email: '',
      password: '',
      confirmPassword: '',
    },
  })
  const passwordValue = useWatch({ control: form.control, name: 'password' })

  useEffect(() => {
    if (isVerificationStep) form.setFocus('email')
  }, [form, isVerificationStep])
  const confirmationValue = useWatch({
    control: form.control,
    name: 'confirmPassword',
  })

  const emailValue = form.watch('email')
  const hasUserAgreement = Boolean(status?.user_agreement_enabled)
  const hasPrivacyPolicy = Boolean(status?.privacy_policy_enabled)
  const requiresLegalConsent = hasUserAgreement || hasPrivacyPolicy
  const hasRegistrationConsent =
    (!requiresLegalConsent || agreedToLegal) && agreedToRegions
  const oauthRegisterEnabled =
    status?.oauth_register_enabled ??
    status?.data?.oauth_register_enabled ??
    true
  const hasWeChatLogin = Boolean(status?.wechat_login)

  const wechatQrCodeUrl = useMemo(() => {
    return (
      status?.wechat_qrcode ||
      status?.wechat_qr_code ||
      status?.wechat_qrcode_image_url ||
      status?.wechat_qr_code_image_url ||
      status?.wechat_account_qrcode_image_url ||
      status?.WeChatAccountQRCodeImageURL ||
      status?.data?.wechat_qrcode ||
      status?.data?.WeChatAccountQRCodeImageURL ||
      ''
    )
  }, [status])

  useEffect(() => {
    const aff = new URLSearchParams(window.location.search).get('aff')?.trim()
    if (aff) {
      saveAffiliateCode(aff)
    }
  }, [])

  async function onSubmit(data: z.infer<typeof registerFormSchema>) {
    if (invitationRequired && !invitationCode.trim()) {
      setInvitationError('Please enter a registration invitation code')
      return
    }
    setInvitationError('')
    if (emailVerificationRequired && !isVerificationStep) {
      setStep('verification')
      return
    }
    if (requiresLegalConsent && !agreedToLegal) {
      toast.error(legalConsentErrorMessage)
      return
    }
    if (!agreedToRegions) {
      toast.error(
        t('Please confirm that you are in a supported country or region')
      )
      return
    }

    // Validate email verification if required
    if (emailVerificationRequired) {
      if (!data.email) {
        toast.error(t('Please enter your email'))
        return
      }
      if (!verificationCode) {
        toast.error(t('Please enter the verification code'))
        return
      }
    }

    if (!switchVerificationTo('register')) return
    if (!verification.validate()) return

    // Both tokens are single-use: fresh widgets start for the next attempt.
    const verificationRequest = verification.request
    verification.reset()

    setIsLoading(true)
    try {
      const res = await register(
        {
          username: data.username,
          password: data.password,
          email: data.email || undefined,
          verification_code: verificationCode || undefined,
          aff_code: getAffiliateCode(),
          ...(invitationRequired
            ? { invitation_code: invitationCode.trim() }
            : {}),
        },
        verificationRequest
      )

      if (res?.success) {
        toast.success(t('Account created! Please sign in'))
        redirectToLogin()
      } else {
        verification.handleFailure(res)
        handleServerError(createServerError(res, t('Failed to create account')))
      }
    } catch (error) {
      verification.handleFailure(error)
      handleServerError(
        AuthOperationError.from(error, t('Failed to create account'))
      )
    } finally {
      setIsLoading(false)
    }
  }

  /**
   * Point the verification at `action`. Returns false when Cap has to solve a
   * new puzzle for it first; the widget starts on the next render.
   */
  function switchVerificationTo(action: 'email' | 'register') {
    const scope =
      emailVerificationRequired && action === 'email' ? 'email' : 'register'
    if (scope === verificationScope) return true
    setNextAction(action)
    if (!verification.widget.capEnabled) return true
    toast.info(t('Please wait a moment, human check is initializing...'))
    return false
  }

  async function handleSendVerificationCode() {
    if (!switchVerificationTo('email')) return
    if (await sendCode(emailValue || '')) setNextAction('register')
  }

  const handleOpenWeChatDialog = () => {
    if (!hasRegistrationConsent) {
      toast.error(
        t('Please agree to the terms and confirm your supported region first')
      )
      return
    }

    setIsWeChatDialogOpen(true)
  }

  const handleWeChatDialogChange = (open: boolean) => {
    setIsWeChatDialogOpen(open)
    if (!open) {
      wechatVerification.reset()
      setWeChatCode('')
      setIsWeChatSubmitting(false)
    }
  }

  async function handleWeChatLogin() {
    if (!wechatCode.trim()) {
      toast.error(t('Please enter the verification code'))
      return
    }
    if (!wechatVerification.validate()) return

    const verificationRequest = wechatVerification.request
    wechatVerification.reset()
    setIsWeChatSubmitting(true)
    try {
      const res = await wechatLoginByCode(
        wechatCode,
        invitationRequired ? invitationCode.trim() : undefined,
        verificationRequest
      )
      if (res?.success) {
        handleWeChatDialogChange(false)
        if (await handleLoginResult(res.data)) {
          toast.success(t('Signed in via WeChat'))
        }
      } else {
        wechatVerification.handleFailure(res)
        handleServerError(createServerError(res, t('Login failed')))
      }
    } catch (error: unknown) {
      wechatVerification.handleFailure(error)
      handleServerError(
        new AuthOperationError(t('Login failed'), undefined, { cause: error })
      )
    } finally {
      setIsWeChatSubmitting(false)
    }
  }

  let verificationCodeAction: ReactNode = t('Send code')
  if (isActive) {
    verificationCodeAction = t('Resend ({{seconds}}s)', {
      seconds: secondsLeft,
    })
  } else if (isSendingCode) {
    verificationCodeAction = <Loader2 className='h-4 w-4 animate-spin' />
  }

  return (
    <Form {...form}>
      <form
        onSubmit={form.handleSubmit(onSubmit)}
        className={cn('grid gap-5', className)}
        {...props}
      >
        {emailVerificationRequired && (
          <ol
            className='text-muted-foreground flex items-center gap-3 text-xs'
            aria-label={t('Registration progress')}
          >
            <li
              aria-current={!isVerificationStep ? 'step' : undefined}
              className={cn(
                'flex-1 border-t-2 pt-2',
                !isVerificationStep
                  ? 'border-primary text-foreground'
                  : 'border-border'
              )}
            >
              {t('Account information')}
            </li>
            <li
              aria-current={isVerificationStep ? 'step' : undefined}
              className={cn(
                'flex-1 border-t-2 pt-2',
                isVerificationStep
                  ? 'border-primary text-foreground'
                  : 'border-border'
              )}
            >
              {t('Email verification')}
            </li>
          </ol>
        )}
        <div
          hidden={isVerificationStep}
          className={isVerificationStep ? 'hidden' : 'grid gap-5'}
        >
          {invitationRequired && (
            <div className='grid gap-1.5'>
              <Label htmlFor='registration-invitation'>
                {t('Registration invitation code')}
              </Label>
              <Input
                id='registration-invitation'
                value={invitationCode}
                onChange={(event) => {
                  setInvitationCode(event.target.value)
                  setInvitationError('')
                }}
                autoComplete='off'
                spellCheck={false}
                maxLength={128}
                aria-invalid={Boolean(invitationError)}
                aria-describedby={
                  invitationError ? 'registration-invitation-error' : undefined
                }
                className='h-10'
              />
              {invitationError && (
                <p
                  id='registration-invitation-error'
                  role='alert'
                  className='text-destructive text-sm'
                >
                  {t(invitationError)}
                </p>
              )}
            </div>
          )}
          {/* Username Field */}
          <FormField
            control={form.control}
            name='username'
            render={({ field }) => (
              <FormItem className='gap-1.5'>
                <FormLabel className='text-[13px]'>{t('Username')}</FormLabel>
                <FormControl>
                  <Input
                    placeholder={t('Enter your username')}
                    autoComplete='username'
                    className='h-10'
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          {/* Password Field */}
          <FormField
            control={form.control}
            name='password'
            render={({ field }) => (
              <FormItem className='gap-1.5'>
                <FormLabel className='text-[13px]'>{t('Password')}</FormLabel>
                <FormControl describedBy='sign-up-password-strength'>
                  <PasswordInput
                    placeholder={t('Enter password (8–128 characters)')}
                    autoComplete='new-password'
                    className='[&_input]:h-10'
                    {...field}
                  />
                </FormControl>
                <PasswordStrength
                  id='sign-up-password-strength'
                  value={passwordValue}
                />
                <FormMessage />
              </FormItem>
            )}
          />

          {/* Confirm Password Field */}
          <FormField
            control={form.control}
            name='confirmPassword'
            render={({ field, fieldState }) => (
              <FormItem className='gap-1.5'>
                <FormLabel className='text-[13px]'>
                  {t('Confirm password')}
                </FormLabel>
                <FormControl describedBy='sign-up-password-confirmation-status'>
                  <PasswordInput
                    placeholder={t('Confirm password')}
                    autoComplete='new-password'
                    className='[&_input]:h-10'
                    {...field}
                  />
                </FormControl>
                <PasswordConfirmationStatus
                  id='sign-up-password-confirmation-status'
                  password={passwordValue}
                  confirmation={confirmationValue}
                  hasFieldError={!!fieldState.error}
                />
                <FormMessage />
              </FormItem>
            )}
          />
        </div>

        {/* Email Verification Section */}
        {emailVerificationRequired && (
          <div
            hidden={!isVerificationStep}
            className={isVerificationStep ? 'grid gap-5' : 'hidden'}
          >
            {/* Email Field */}
            <FormField
              control={form.control}
              name='email'
              render={({ field }) => (
                <FormItem className='gap-1.5'>
                  <FormLabel className='text-[13px]'>
                    {t('Email (required for verification)')}
                  </FormLabel>
                  <FormControl>
                    <Input
                      placeholder={t('name@example.com')}
                      type='email'
                      autoComplete='email'
                      className='h-10'
                      {...field}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />

            {/* Verification Code Field */}
            <div className='grid gap-1.5'>
              <Label
                htmlFor='sign-up-verification-code'
                className='text-[13px]'
              >
                {t('Verification code')}
              </Label>
              <div className='flex flex-col gap-3 sm:flex-row sm:items-center'>
                <InputOTP
                  id='sign-up-verification-code'
                  aria-label={t('Verification code')}
                  maxLength={6}
                  pattern='^[0-9a-fA-F]*$'
                  inputMode='text'
                  autoComplete='one-time-code'
                  value={verificationCode}
                  onChange={(value) => setVerificationCode(value.toLowerCase())}
                >
                  <InputOTPGroup>
                    {Array.from({ length: 6 }, (_, index) => (
                      <InputOTPSlot
                        key={index}
                        index={index}
                        className='size-10 font-mono text-base'
                      />
                    ))}
                  </InputOTPGroup>
                </InputOTP>
                <Button
                  variant='outline'
                  type='button'
                  className='h-10 shrink-0 px-3 sm:ms-auto'
                  disabled={
                    isLoading ||
                    isSendingCode ||
                    isActive ||
                    !emailValue ||
                    (verificationScope === 'email' && !verification.ready)
                  }
                  onClick={handleSendVerificationCode}
                >
                  {verificationCodeAction}
                </Button>
              </div>
            </div>
          </div>
        )}

        <div hidden={emailVerificationRequired && !isVerificationStep}>
          <HumanVerification verification={verification} />
        </div>

        <div className='grid gap-3'>
          <LegalConsent
            status={status}
            checked={agreedToLegal}
            onCheckedChange={setAgreedToLegal}
          />
          <div className='flex items-start gap-2'>
            <Checkbox
              id={regionsConsentId}
              checked={agreedToRegions}
              onCheckedChange={(checked) =>
                setAgreedToRegions(checked === true)
              }
              className='mt-0.5'
            />
            <Label
              htmlFor={regionsConsentId}
              className='text-muted-foreground inline min-w-0 flex-1 text-[13px] leading-5 font-normal'
            >
              <Trans
                i18nKey='I have read the <regions>Supported Regions</regions> and confirm that I am in a supported country or region.'
                components={{
                  regions: (
                    <a
                      href='/legal/supported-regions'
                      target='_blank'
                      rel='noopener noreferrer'
                      onClick={(event) => event.stopPropagation()}
                      className='text-foreground font-medium underline-offset-4 hover:underline'
                    />
                  ),
                }}
              />
            </Label>
          </div>
        </div>

        {/* Submit Button */}
        <Button
          type='submit'
          className='h-10 w-full justify-center gap-2'
          disabled={
            isLoading ||
            ((!emailVerificationRequired || isVerificationStep) &&
              (!hasRegistrationConsent ||
                (verificationScope === 'register' && !verification.ready)))
          }
        >
          {isLoading ? <Loader2 className='h-4 w-4 animate-spin' /> : null}
          {emailVerificationRequired && !isVerificationStep
            ? t('Continue')
            : t('Create account')}
        </Button>

        {isVerificationStep && (
          <Button
            type='button'
            variant='ghost'
            disabled={isLoading}
            onClick={() => setStep('account')}
          >
            {t('Back')}
          </Button>
        )}

        {oauthRegisterEnabled && (
          <OAuthProviders
            status={status}
            verification={oauthVerification}
            disabled={
              isLoading ||
              !hasRegistrationConsent ||
              (invitationRequired && !invitationCode.trim())
            }
            registrationInvitation={
              invitationRequired ? invitationCode.trim() : undefined
            }
            onWeChatLogin={hasWeChatLogin ? handleOpenWeChatDialog : undefined}
            isWeChatLoading={isWeChatSubmitting}
          />
        )}
      </form>

      {hasWeChatLogin && (
        <Dialog
          open={isWeChatDialogOpen}
          onOpenChange={handleWeChatDialogChange}
          title={t('WeChat sign in')}
          description={t(
            'Scan the QR code to follow the official account and reply with “验证码” to receive your verification code.'
          )}
          contentClassName='max-w-sm'
          headerClassName='text-left'
          contentHeight='auto'
          bodyClassName='space-y-4'
          footer={
            <>
              <Button
                type='button'
                variant='outline'
                onClick={() => handleWeChatDialogChange(false)}
                disabled={isWeChatSubmitting}
              >
                {t('Cancel')}
              </Button>
              <Button
                type='button'
                onClick={handleWeChatLogin}
                disabled={
                  isWeChatSubmitting ||
                  !wechatCode.trim() ||
                  !hasRegistrationConsent
                }
                className='gap-2'
              >
                {isWeChatSubmitting ? (
                  <Loader2 className='h-4 w-4 animate-spin' />
                ) : null}
                {t('Confirm')}
              </Button>
            </>
          }
        >
          {wechatQrCodeUrl ? (
            <div className='flex justify-center'>
              <img
                src={wechatQrCodeUrl}
                alt={t('WeChat login QR code')}
                className='h-40 w-40 rounded-md border object-contain'
              />
            </div>
          ) : (
            <p className='text-muted-foreground text-sm'>
              {t('QR code is not configured. Please contact support.')}
            </p>
          )}
          <div className='grid gap-2'>
            <Label htmlFor='wechat-code'>{t('Verification code')}</Label>
            <Input
              id='wechat-code'
              placeholder={t('Enter the verification code')}
              value={wechatCode}
              onChange={(event) => setWeChatCode(event.target.value)}
              autoComplete='one-time-code'
            />
          </div>
          <HumanVerification verification={wechatVerification} />
        </Dialog>
      )}
    </Form>
  )
}
