package telemetry

import (
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
)

var (
	httpRequests = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Total HTTP requests",
		},
		[]string{"path", "method", "status_code"},
	)

	httpRequestDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request duration in seconds",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"path", "method", "status_code"},
	)

	httpInFlight = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "http_inflight_requests",
			Help: "Current in-flight HTTP requests",
		},
		[]string{"path", "method"},
	)
)

func init() {
	prometheus.MustRegister(httpRequests, httpRequestDuration, httpInFlight)
}

func PromMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.FullPath()
		method := c.Request.Method

		// Track in-flight saturation
		httpInFlight.WithLabelValues(path, method).Inc()

		c.Next()

		status := c.Writer.Status()
		statusCode := strconv.Itoa(status)
		duration := time.Since(start).Seconds()

		httpRequests.WithLabelValues(path, method, statusCode).Inc()
		httpRequestDuration.WithLabelValues(path, method, statusCode).Observe(duration)
		httpInFlight.WithLabelValues(path, method).Dec()
	}
}
