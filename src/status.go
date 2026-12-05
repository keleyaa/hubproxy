package main

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"hubproxy/utils"
)

func registerStatusRoutes(router *gin.Engine, enabled, frontend bool) {
	page := func(c *gin.Context) { c.Status(http.StatusNotFound) }
	if enabled && frontend {
		page = serveSPA
	}
	registerFrontendRoute(router, "/status", page)
	router.GET("/api/status", func(c *gin.Context) {
		if !enabled {
			c.Status(http.StatusNotFound)
			return
		}
		_, uptime, _ := getUptimeInfo()
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{"version": Version, "uptime_sec": uptime, "upstreams": utils.PublicUpstreamStatus()})
	})
}
