export function bashString(value: string): string {
  return `"${value.replaceAll(/[\\"$`]/g, '\\$&')}"`
}

export function powershellString(value: string): string {
  return `"${value.replaceAll(/[`"$]/g, '`$&')}"`
}

export function literalString(value: string): string {
  return JSON.stringify(value)
}

export function javascriptString(value: string): string {
  return `'${value.replaceAll('\\', '\\\\').replaceAll("'", "\\'").replaceAll('\r', '\\r').replaceAll('\n', '\\n')}'`
}

export function gatewayOrigin(value: string): string {
  return value.replace(/\/+$/, '').replace(/(?:\/v1)+$/, '')
}

export function openAIBaseUrl(value: string): string {
  return `${gatewayOrigin(value)}/v1`
}

export function bashSingleString(value: string): string {
  return `'${value.replaceAll("'", "'\"'\"'")}'`
}
