package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

// SetUsageRouter registers the API-key usage and billing queries. They read
// logs only, so they skip channel distribution and model rate limits and use
// a per-token limit instead of the per-IP critical limit.
func SetUsageRouter(router *gin.Engine) {
	usageRouter := router.Group("/v1/usage")
	usageRouter.Use(
		middleware.RouteTag("api"),
		middleware.TokenAuthReadOnly(),
		middleware.TokenRateLimit(60, 60, "USG"),
	)
	{
		usageRouter.GET("/summary", controller.GetUsageSummary)
		usageRouter.GET("/records", controller.GetUsageRecords)
	}
}
