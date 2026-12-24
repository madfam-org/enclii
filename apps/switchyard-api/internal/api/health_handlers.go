package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/buildinfo"
	"github.com/madfam-org/enclii/apps/switchyard-api/internal/logging"
)

// ComponentHealth represents the health status of a component
type ComponentHealth struct {
	Status    string `json:"status"`
	LatencyMs int64  `json:"latency_ms,omitempty"`
	Error     string `json:"error,omitempty"`
}

// HealthResponse represents the detailed health response
type HealthResponse struct {
	Status     string                     `json:"status"`
	Service    string                     `json:"service"`
	Version    string                     `json:"version"`
	Components map[string]ComponentHealth `json:"components"`
}

// Health returns the health status of the API with component details
func (h *Handler) Health(c *gin.Context) {
	ctx := c.Request.Context()

	// Check each component's health
	dbHealth := h.checkDatabaseHealth(ctx)
	cacheHealth := h.checkCacheHealth(ctx)
	k8sHealth := h.checkK8sHealth(ctx)

	// Determine overall status
	// Note: Cache degraded/disabled does NOT affect overall status
	// because graceful degradation is a feature, not a failure (API works without Redis)
	overallStatus := "healthy"
	if dbHealth.Status == "unhealthy" {
		overallStatus = "unhealthy"
	} else if k8sHealth.Status == "unhealthy" {
		overallStatus = "degraded"
	}

	// Build response
	response := HealthResponse{
		Status:  overallStatus,
		Service: "switchyard-api",
		Version: "0.1.0",
		Components: map[string]ComponentHealth{
			"database":   dbHealth,
			"cache":      cacheHealth,
			"kubernetes": k8sHealth,
		},
	}

	// Return appropriate HTTP status
	statusCode := http.StatusOK
	if overallStatus == "unhealthy" {
		statusCode = http.StatusServiceUnavailable
	}

	c.JSON(statusCode, response)
}

// componentFailure logs why a component's check failed and returns the fixed
// words the response carries for it. The cause goes to the log only: the
// response says which component failed, the log says why.
func (h *Handler) componentFailure(ctx context.Context, component, text string, cause error) string {
	if h.logger != nil {
		h.logger.Warn(ctx, "Component health check failed",
			logging.String("component", component),
			logging.Error("error", cause))
	}
	return text
}

// checkDatabaseHealth checks database connectivity with timeout
func (h *Handler) checkDatabaseHealth(ctx context.Context) (result ComponentHealth) {
	// Recover from any panics
	defer func() {
		if r := recover(); r != nil {
			result = ComponentHealth{
				Status: "unhealthy",
				Error:  h.componentFailure(ctx, "database", "database health check failed", fmt.Errorf("panic: %v", r)),
			}
		}
	}()

	// Defensive nil check - prevent panic if repos not initialized
	if h.repos == nil {
		return ComponentHealth{
			Status: "unhealthy",
			Error:  "database connection not initialized",
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	start := time.Now()
	err := h.repos.Ping(ctx)
	latency := time.Since(start).Milliseconds()

	if err != nil {
		return ComponentHealth{
			Status:    "unhealthy",
			LatencyMs: latency,
			Error:     h.componentFailure(ctx, "database", "database unreachable", err),
		}
	}

	return ComponentHealth{
		Status:    "healthy",
		LatencyMs: latency,
	}
}

// checkCacheHealth checks Redis cache connectivity with timeout
// Returns "degraded" (not "unhealthy") when Redis unavailable because the API
// still works without Redis - session revocation is disabled but core functionality continues.
func (h *Handler) checkCacheHealth(ctx context.Context) (result ComponentHealth) {
	// Recover from any panics
	defer func() {
		if r := recover(); r != nil {
			result = ComponentHealth{
				Status: "degraded",
				Error:  h.componentFailure(ctx, "cache", "cache health check failed", fmt.Errorf("panic: %v", r)),
			}
		}
	}()

	// Intentionally not configured
	if h.cache == nil {
		return ComponentHealth{
			Status: "disabled",
			Error:  "cache not configured (session revocation unavailable)",
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	start := time.Now()
	err := h.cache.Ping(ctx)
	latency := time.Since(start).Milliseconds()

	if err != nil {
		// Return "degraded" not "unhealthy" - API still works without Redis
		return ComponentHealth{
			Status:    "degraded",
			LatencyMs: latency,
			Error:     h.componentFailure(ctx, "cache", "cache unavailable (session revocation disabled)", err),
		}
	}

	return ComponentHealth{
		Status:    "healthy",
		LatencyMs: latency,
	}
}

// checkK8sHealth checks Kubernetes API connectivity
// This function includes panic recovery to handle unexpected errors from the K8s client
func (h *Handler) checkK8sHealth(ctx context.Context) (result ComponentHealth) {
	// Recover from any panics in the K8s client calls
	defer func() {
		if r := recover(); r != nil {
			result = ComponentHealth{
				Status: "unhealthy",
				Error:  h.componentFailure(ctx, "kubernetes", "kubernetes health check failed", fmt.Errorf("panic: %v", r)),
			}
		}
	}()

	if h.k8sClient == nil {
		return ComponentHealth{
			Status: "disabled",
			Error:  "kubernetes client not configured",
		}
	}

	if !h.k8sClient.IsValid() {
		return ComponentHealth{
			Status: "unhealthy",
			Error:  "kubernetes client not properly initialized",
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	start := time.Now()
	// Use MetricsServerAvailable as a proxy for K8s API health
	// It makes an API call to check the metrics server
	available := h.k8sClient.MetricsServerAvailable(ctx)
	latency := time.Since(start).Milliseconds()

	// If metrics server is available, K8s API is definitely reachable
	if available {
		return ComponentHealth{
			Status:    "healthy",
			LatencyMs: latency,
		}
	}

	// If not, K8s API might still be reachable but metrics-server isn't installed
	// Try a simple pod list to verify K8s connectivity
	_, err := h.k8sClient.ListPods(ctx, "default", "")
	if err != nil {
		return ComponentHealth{
			Status:    "unhealthy",
			LatencyMs: latency,
			Error:     h.componentFailure(ctx, "kubernetes", "kubernetes API unreachable", err),
		}
	}

	// K8s API is reachable, just metrics-server is missing
	return ComponentHealth{
		Status:    "healthy",
		LatencyMs: latency,
	}
}

// LivenessProbe returns a simple health check for Kubernetes liveness probe
// This checks if the process is running - it doesn't check dependencies
func (h *Handler) LivenessProbe(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status": "ok",
	})
}

// PublicHealth is the anonymous, dependency-free liveness signal exposed for
// status-page probes (status.enclii.dev / status.madfam.io). It must:
//
//   - never require auth, cookies, or CSRF
//   - never reach into the database, cache, or kubernetes API
//   - never leak diagnostic detail an attacker could fingerprint
//
// We deliberately do NOT call h.repos / h.cache / h.k8sClient here. Those
// readiness signals belong on /health/ready (deep) and /health (component
// breakdown), both of which require the API process to also have its
// downstreams up. /health/public answers exactly one question: "is the API
// HTTP server itself up and serving anonymous requests?" That is what a
// public status page should claim about a backend, and nothing more.
//
// Returning {ok, service, version, commit, time} keeps the response small,
// gives operators a way to verify which build answered, and avoids any
// information disclosure that a deeper health check would expose.
//
// commit is the git SHA the image was built from, and is left out of a binary
// the image build did not make. The deploy pipeline reads it to tell that a
// pinned image is the one running (scripts/verify-api-rollout.sh). It says
// nothing this repository does not: the deployed digest is pinned in
// infra/k8s/production, in the open, by a commit that follows the build's.
func (h *Handler) PublicHealth(c *gin.Context) {
	body := gin.H{
		"ok":      true,
		"service": "switchyard-api",
		"version": "0.1.0",
		"time":    time.Now().UTC().Format(time.RFC3339),
	}
	if buildinfo.Commit != "" {
		body["commit"] = buildinfo.Commit
	}
	c.JSON(http.StatusOK, body)
}

// ReadinessProbe checks if the service is ready to accept traffic
// This checks critical dependencies (database) before returning healthy
func (h *Handler) ReadinessProbe(c *gin.Context) {
	// Defensive nil check - return 503 if dependencies not initialized
	if h.repos == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"status":  "unhealthy",
			"error":   "database connection not initialized",
			"message": "service initialization incomplete",
		})
		return
	}

	// Check database connectivity via a simple query
	ctx := c.Request.Context()
	if err := h.repos.Ping(ctx); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"status":  "unavailable",
			"message": "database not ready",
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status": "ready",
	})
}

// GetBuildStatus returns the status of the build pipeline and available tools
func (h *Handler) GetBuildStatus(c *gin.Context) {
	// Defensive nil check
	if h.builder == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"status":  "unavailable",
			"error":   "build service not initialized",
			"message": "Build pipeline is not configured",
		})
		return
	}

	status := h.builder.GetBuildStatus()

	// Determine overall health
	toolsAvailable, _ := status["tools_available"].(bool)
	overallStatus := "healthy"
	if !toolsAvailable {
		overallStatus = "degraded"
	}

	c.JSON(http.StatusOK, gin.H{
		"status":         overallStatus,
		"build_pipeline": status,
		"message": func() string {
			if toolsAvailable {
				return "Build pipeline is ready"
			}
			return "Build tools not available. Run: ./scripts/setup-build-tools.sh"
		}(),
	})
}
