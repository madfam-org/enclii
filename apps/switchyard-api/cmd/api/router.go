package main

import (
	"fmt"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/middleware"
)

// newRouter builds the engine that serves every request, with the middleware
// that applies to all of them. api.SetupRoutes adds the routes; the caller
// stops the security middleware when the server ends.
func newRouter(logger logging.Logger, trustedProxies []string) (*gin.Engine, *middleware.SecurityMiddleware, error) {
	router := gin.New()
	// c.ClientIP() must believe forwarded headers only from trusted proxies,
	// exactly like the security middleware (ENCLII_TRUSTED_PROXY_CIDRS).
	if err := middleware.ConfigureClientIP(router, trustedProxies); err != nil {
		return nil, nil, fmt.Errorf("configure trusted proxies: %w", err)
	}
	if len(trustedProxies) == 0 {
		logrus.Warn("ENCLII_TRUSTED_PROXY_CIDRS is unset: client IPs are the TCP peer (behind the tunnel, the cloudflared pod)")
	} else {
		logrus.WithField("trusted_proxies", trustedProxies).Info("✓ Client IP: forwarded headers believed only from trusted proxies")
	}
	router.Use(gin.Logger())
	// Use custom recovery middleware that logs panics with full stack trace
	// and returns proper JSON error responses instead of empty body
	router.Use(middleware.RecoveryMiddleware(logger))
	// OTel HTTP tracing — creates spans for every request when tracing is enabled
	router.Use(otelgin.Middleware("switchyard-api"))

	securityMiddleware := middleware.NewSecurityMiddleware(nil) // Uses default config with CORS
	// Before anything that can answer by itself (a preflight, a refused
	// request), so every response carries the headers.
	router.Use(securityMiddleware.SecurityHeadersMiddleware())
	logrus.Info("✓ Security headers enabled")

	router.Use(securityMiddleware.CORSMiddleware())
	logrus.Info("✓ CORS middleware enabled")

	// Global IP-based rate limiting (complements per-endpoint auth rate limits)
	router.Use(securityMiddleware.RateLimitMiddleware())
	logrus.Info("✓ Global rate limiter enabled")

	return router, securityMiddleware, nil
}
