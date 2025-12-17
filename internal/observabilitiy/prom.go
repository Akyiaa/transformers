package telemetry

import (
    "net/http"
    "time"

    "github.com/gin-gonic/gin"
    "github.com/prometheus/client_golang/prometheus"
)

var httpRequests = prometheus.NewCounterVec(
    prometheus.CounterOpts{
        Name: "http_requests_total",
        Help: "Total HTTP requests",
    },
    []string{"path", "method", "status"},
)

func init() {
    prometheus.MustRegister(httpRequests)
}

func PromMiddleware() gin.HandlerFunc {
    return func(c *gin.Context) {
        start := time.Now()
        c.Next()
        status := c.Writer.Status()
        httpRequests.WithLabelValues(c.FullPath(), c.Request.Method, http.StatusText(status)).Inc()
        _ = time.Since(start)
    }
}
