package middleware

import "github.com/gin-gonic/gin"

func AppDeviceCodeRateLimit() gin.HandlerFunc    { return rateLimitFactory(10, 60, "ADC") }
func AppDevicePollRateLimit() gin.HandlerFunc    { return rateLimitFactory(300, 60, "ADP") }
func AppDeviceInspectRateLimit() gin.HandlerFunc { return userRateLimitFactory(30, 60, "ADI") }
