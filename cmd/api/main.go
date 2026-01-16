package main

import (
	"context"
	"log"
	"net/http"
	"os"

	otelsql "github.com/XSAM/otelsql"
	metrics "github.com/akyiaa/telemetry-playground/internal/observabilitiy"
	telemetry "github.com/akyiaa/telemetry-playground/internal/observabilitiy"
	"github.com/gin-gonic/gin"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
)

type Character struct {
	ID            int64  `db:"id" json:"id"`
	Name          string `db:"name" json:"name"`
	Faction       string `db:"faction" json:"faction"`
	AlternateMode string `db:"alternate_mode" json:"alternate_mode"`
	HP            int    `db:"hp" json:"hp"`
}

var (
	characters = []Character{
		{ID: 1, Name: "Optimus Prime", Faction: "Autobot", AlternateMode: "Truck", HP: 100},
		{ID: 2, Name: "Megatron", Faction: "Decepticon", AlternateMode: "Gun", HP: 100},
	}
	db     *sqlx.DB
	logger *zap.Logger
)

// Production-grade logger that outputs JSON-formatted logs with timestamps and log levels.
func initLogger() {
	var err error
	logger, err = zap.NewProduction()
	if err != nil {
		log.Fatalf("failed to initialize logger: %v", err)
	}
}

func main() {
	initLogger()
	defer logger.Sync()

	// Telemetry setup
	// Connects to OTEL Collector at localhost:4317
	// Starts trace exporter (sends spans to Jaeger)
	// Enables auto-instrumented HTTP tracing via otelgin.
	// Enables DB query tracing via otelsql.
	// Exposes metrics via the global meter; Prometheus scrapes /metrics.
	// Correlates logs and traces using the same trace_id extracted from request context.
	// Returns a shutdown function to gracefully close connections
	ctx := context.Background()
	shutdown, err := telemetry.Init(ctx)
	if err != nil {
		log.Fatalf("failed to initialize telemetry: %v", err)
	}
	defer func() {
		if err := shutdown(ctx); err != nil {
			log.Fatalf("failed to shutdown observability: %v", err)
		}
	}()

	// HTTP Gin Router setup
	r := gin.New()
	r.Use(gin.Recovery())
	// Midleware automatically creates spans for incoming requests with tracing metadata
	// Prometheus middleware to track HTTP request metrics by incrementing counters
	r.Use(otelgin.Middleware("transformers-api"), metrics.PromMiddleware())

	// DB setup
	db = initDB()
	defer db.Close()

	// API routes
	// Health & readiness
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	r.GET("/ready", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ready"})
	})

	// Test 500 error endpoint
	r.GET("/test-500", func(c *gin.Context) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "intentional 500 for testing"})
	})
	
	// Prometheus scrapes metrics from this endpoint
	r.GET("/metrics", gin.WrapH(promhttp.Handler()))

	// GET all characters
	r.GET("/get-characters", func(c *gin.Context) {
		// Trace ID extraction: Gets the current span from the
		// request context (created by otelgin middleware)
		span := trace.SpanFromContext(c.Request.Context())
		traceID := span.SpanContext().TraceID().String()

		var chars []Character
		if err := db.Select(&chars, `
            SELECT id, name, faction, alternate_mode, hp
            FROM characters
            ORDER BY id
        `); err != nil {
			logger.Error("failed to fetch characters",
				zap.String("trace_id", traceID),
				zap.Error(err),
			)
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		logger.Info("characters fetched successfully",
			zap.String("trace_id", traceID),
			zap.Int("count", len(chars)),
		)
		c.JSON(http.StatusOK, chars)
	})

	// POST create character
	r.POST("/create-character", func(c *gin.Context) {
		span := trace.SpanFromContext(c.Request.Context())
		traceID := span.SpanContext().TraceID().String()

		var input Character
		input = characters[0]
		if err := c.ShouldBindJSON(&input); err != nil {
			logger.Warn("invalid character input",
				zap.String("trace_id", traceID),
				zap.Error(err),
			)
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		query := `
        INSERT INTO characters (name, faction, alternate_mode, hp)
        VALUES ($1, $2, $3, $4)
        RETURNING id
        `

		if err := db.QueryRow(
			query,
			input.Name,
			input.Faction,
			input.AlternateMode,
			input.HP,
		).Scan(&input.ID); err != nil {
			logger.Error("failed to create character",
				zap.String("trace_id", traceID),
				zap.String("name", input.Name),
				zap.Error(err),
			)
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		logger.Info("character created successfully",
			zap.String("trace_id", traceID),
			zap.Int64("id", input.ID),
			zap.String("name", input.Name),
		)
		c.JSON(http.StatusCreated, input)
	})

	// PUT update character
	r.PUT("/update-character/:id", func(c *gin.Context) {
		span := trace.SpanFromContext(c.Request.Context())
		traceID := span.SpanContext().TraceID().String()

		// id retrieves the value of the "id" parameter from the URL path.
		id := c.Param("id")
		var input Character

		if err := c.ShouldBindJSON(&input); err != nil {
			logger.Warn("invalid character update input",
				zap.String("trace_id", traceID),
				zap.String("id", id),
				zap.Error(err),
			)
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		query := `
			UPDATE characters 
			SET name = $1, faction = $2, alternate_mode = $3, hp = $4
			WHERE id = $5
		`

		result, err := db.Exec(
			query,
			input.Name,
			input.Faction,
			input.AlternateMode,
			input.HP,
			id,
		)
		if err != nil {
			logger.Error("failed to update character",
				zap.String("trace_id", traceID),
				zap.String("id", id),
				zap.Error(err),
			)
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		rowsAffected, err := result.RowsAffected()
		if err != nil {
			logger.Error("failed to get rows affected",
				zap.String("trace_id", traceID),
				zap.String("id", id),
				zap.Error(err),
			)
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		if rowsAffected == 0 {
			logger.Warn("character not found for update",
				zap.String("trace_id", traceID),
				zap.String("id", id),
			)
			c.JSON(http.StatusNotFound, gin.H{"error": "character not found"})
			return
		}

		logger.Info("character updated successfully",
			zap.String("trace_id", traceID),
			zap.String("id", id),
			zap.String("name", input.Name),
		)

		input.ID = int64(0) // Parse id if needed, or fetch from DB
		c.JSON(http.StatusOK, input)
	})

	// Server start lines
	logger.Info("server starting", zap.String("port", "8080"))
	if err := r.Run(":8080"); err != nil {
		logger.Fatal("server error", zap.Error(err))
	}

}

func initDB() *sqlx.DB {
	// This is the OTeL SQL Wrapper.
	// Registers a custom driver that wraps the PostgreSQL driver.
	// Every SQL query now automatically:
	// Creates a span with query information
	// Sends it to Jaeger
	driverName, err := otelsql.Register(
		"pgx",
		otelsql.WithAttributes(),
	)
	if err != nil {
		log.Fatal(err)
	}

	// Establishes connection between Go app and Postgres DB
	// Uses the OTeL-instrumented driver
	dsn := os.Getenv("DB_DSN")
	if dsn == "" {
		dsn = "postgres://transformers:transformers@localhost:5432/transformers?sslmode=disable"
	}
	db := sqlx.MustConnect(driverName, dsn)

	schema := `
	CREATE TABLE IF NOT EXISTS characters (
		id SERIAL PRIMARY KEY,
		name TEXT NOT NULL,
		faction TEXT NOT NULL,
		alternate_mode TEXT,
		hp INT NOT NULL
	);`
	db.MustExec(schema)

	return db
}

// When you call say GET /get-characters
// The following happens:
// Gin middleware (otelgin) intercepts → creates OpenTelemetry span
// Route handler extracts trace_id from span
// Database query is wrapped by otelsql → creates child span for SQL
// Structured logs include trace_id → correlates with traces
// Response is sent
// Prometheus middleware increments counter with labels (path, method, status)
// All events (traces, metrics, logs) have the same trace_id, allowing you to correlate them in Jaeger/Prometheus/Loki!
