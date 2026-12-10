package handlers

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/lathief/Antriaga/internal/adapters/inbound/http/dto"
)

// ReadinessChecker probes critical and optional dependencies for /health/ready.
type ReadinessChecker struct {
	MySQLPing func(ctx context.Context) error
	RedisPing func(ctx context.Context) error
	Draining  *atomic.Bool
}

// HealthHandler serves /health/live and /health/ready endpoints (§12.1).
type HealthHandler struct {
	checker ReadinessChecker
}

// NewHealthHandler constructs a HealthHandler.
func NewHealthHandler(checker ReadinessChecker) *HealthHandler {
	return &HealthHandler{checker: checker}
}

// Live handles GET /health/live.
//
// @Summary Liveness probe
// @Description Returns 200 OK when the API process is alive (independent of MySQL and Redis).
// @Tags Health
// @Produce json
// @Success 200 {object} dto.HealthLiveResponse
// @Router /health/live [get]
func (h *HealthHandler) Live(c fiber.Ctx) error {
	return c.Status(fiber.StatusOK).JSON(dto.HealthLiveResponse{Status: "ok"})
}

// Ready handles GET /health/ready.
//
// @Summary Readiness probe
// @Description Checks MySQL connectivity and shutdown draining state. Redis degradation returns 200 degraded because API submission remains available via MySQL outbox.
// @Tags Health
// @Produce json
// @Success 200 {object} dto.HealthReadyResponse
// @Failure 503 {object} dto.HealthReadyResponse
// @Router /health/ready [get]
func (h *HealthHandler) Ready(c fiber.Ctx) error {
	if h.checker.Draining != nil && h.checker.Draining.Load() {
		return c.Status(fiber.StatusServiceUnavailable).JSON(dto.HealthReadyResponse{
			Status:       "unavailable",
			Dependencies: dto.HealthReadyDependencies{MySQL: "down", Redis: "degraded"},
		})
	}

	probeCtx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
	defer cancel()

	mysqlStatus := "ok"
	if h.checker.MySQLPing == nil || h.checker.MySQLPing(probeCtx) != nil {
		mysqlStatus = "down"
	}

	redisStatus := "degraded"
	if h.checker.RedisPing != nil && h.checker.RedisPing(probeCtx) == nil {
		redisStatus = "ok"
	}

	if mysqlStatus != "ok" {
		return c.Status(fiber.StatusServiceUnavailable).JSON(dto.HealthReadyResponse{
			Status:       "unavailable",
			Dependencies: dto.HealthReadyDependencies{MySQL: mysqlStatus, Redis: redisStatus},
		})
	}

	overall := "ok"
	if redisStatus != "ok" {
		overall = "degraded"
	}
	return c.Status(fiber.StatusOK).JSON(dto.HealthReadyResponse{
		Status:       overall,
		Dependencies: dto.HealthReadyDependencies{MySQL: mysqlStatus, Redis: redisStatus},
	})
}
