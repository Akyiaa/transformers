package main

import (
	"context"
	"log"
	"net/http"
	"os"

	metrics "github.com/akyiaa/telemetry-playground/internal/observabilitiy"
	telemetry "github.com/akyiaa/telemetry-playground/internal/observabilitiy"
	"github.com/gin-gonic/gin"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	otelsql "github.com/XSAM/otelsql"
	"go.uber.org/zap"
	"go.opentelemetry.io/otel/trace"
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
	db *sqlx.DB
	logger *zap.Logger
)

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

	// Otel setup
	r := gin.New()
	r.Use(gin.Recovery())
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

	// Prometheus metrics endpoint
	r.GET("/metrics", gin.WrapH(promhttp.Handler()))

	// GET all characters
	r.GET("/characters", func(c *gin.Context) {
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
	r.POST("/characters", func(c *gin.Context) {
		span := trace.SpanFromContext(c.Request.Context())
        traceID := span.SpanContext().TraceID().String()

		var input Character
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
	r.PUT("/characters/:id", func(c *gin.Context) {
		span := trace.SpanFromContext(c.Request.Context())
		traceID := span.SpanContext().TraceID().String()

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

	logger.Info("server starting", zap.String("port", "8080"))
    if err := r.Run(":8080"); err != nil {
        logger.Fatal("server error", zap.Error(err))
    }

}

func initDB() *sqlx.DB {
	driverName, err := otelsql.Register("pgx",
		otelsql.WithAttributes(),
	)
	if err != nil {
		log.Fatal(err)
	}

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
