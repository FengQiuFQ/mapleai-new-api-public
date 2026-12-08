package middleware

import "github.com/gin-gonic/gin"

// AppHumanCheckHeaders isolates the public native verification bridge document.
// It serves no inline scripts, analytics, account data, forms or external links.
func AppHumanCheckHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Content-Security-Policy", "default-src 'none'; script-src 'self' 'wasm-unsafe-eval' https://challenges.cloudflare.com; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self' https://challenges.cloudflare.com; frame-src https://challenges.cloudflare.com; worker-src 'self' blob:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	c.Next()
}
