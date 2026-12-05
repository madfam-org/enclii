package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/XSAM/otelsql"
	_ "github.com/lib/pq"
	semconv "go.opentelemetry.io/otel/semconv/v1.24.0"
	"go.uber.org/zap"

	"github.com/madfam-org/enclii/apps/waybill/internal/api"
	"github.com/madfam-org/enclii/apps/waybill/internal/budgets"
	"github.com/madfam-org/enclii/apps/waybill/internal/config"
	"github.com/madfam-org/enclii/apps/waybill/internal/events"
	"github.com/madfam-org/enclii/apps/waybill/internal/metering"
	"github.com/madfam-org/enclii/apps/waybill/internal/resourceusage"
	"github.com/madfam-org/enclii/apps/waybill/internal/telemetry"
)

func main() {
	// Initialize logger
	logger, err := zap.NewProduction()
	if err != nil {
		log.Fatalf("failed to initialize logger: %v", err)
	}
	defer func() { _ = logger.Sync() }()

	// Load configuration
	cfg, err := config.Load()
	if err != nil {
		logger.Fatal("failed to load config", zap.Error(err))
	}

	// Validate required config
	if cfg.DatabaseURL == "" {
		logger.Fatal("DATABASE_URL is required")
	}
	// Fail closed: /internal and /api/v1 have no anonymous mode, so a
	// missing key stops the pod here rather than at the first request.
	if cfg.InternalAPIKey == "" {
		logger.Fatal("INTERNAL_API_KEY is required")
	}

	// P2.5: OpenTelemetry — service.name=waybill-api so waybill's two
	// processes (api + aggregator) show up distinctly on the service
	// graph. Both write to the same DB — cross-process traces via DB
	// spans are meaningless, so no need for a shared service.name.
	env := os.Getenv("APP_ENV")
	otelShutdown := telemetry.SetupWithName(context.Background(), "waybill-api", env, logger)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := otelShutdown(ctx); err != nil {
			logger.Warn("OpenTelemetry shutdown returned error", zap.Error(err))
		}
	}()

	// Connect to database with otelsql so every query gets a child span.
	db, err := otelsql.Open("postgres", cfg.DatabaseURL,
		otelsql.WithAttributes(semconv.DBSystemPostgreSQL),
		otelsql.WithSpanOptions(otelsql.SpanOptions{
			OmitConnPrepare: true,
			OmitRows:        true,
		}),
	)
	if err != nil {
		logger.Fatal("failed to connect to database", zap.Error(err))
	}
	defer func() { _ = db.Close() }()

	if err := db.Ping(); err != nil {
		logger.Fatal("failed to ping database", zap.Error(err))
	}
	logger.Info("connected to database")

	// Initialize services
	collector := events.NewCollector(db, logger)

	pricing := &metering.Pricing{
		ComputePerGBHour:  cfg.PriceComputePerGBHour,
		BuildPerMinute:    cfg.PriceBuildPerMinute,
		StoragePerGBMonth: cfg.PriceStoragePerGBMonth,
		BandwidthPerGB:    cfg.PriceBandwidthPerGB,
	}
	calculator := metering.NewCalculator(db, pricing, logger)

	// Create handlers
	handlers := api.NewHandlers(collector, calculator, logger)

	// P2.2: budgets + cost query handlers (spend visibility + threshold alerts).
	store := budgets.NewStore(db)
	costReader := budgets.NewCostReader(db, budgets.PricingDollars{
		ComputePerGBHour:  cfg.PriceComputePerGBHour,
		BuildPerMinute:    cfg.PriceBuildPerMinute,
		StoragePerGBMonth: cfg.PriceStoragePerGBMonth,
		BandwidthPerGB:    cfg.PriceBandwidthPerGB,
	})
	// The aggregator heartbeat window behind the cost response's metering
	// status. Must stay above the aggregator's WAYBILL_ALERT_INTERVAL.
	if v := os.Getenv("WAYBILL_METERING_STALE_AFTER"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			costReader.SetMeteringStaleAfter(d)
		} else {
			logger.Warn("ignoring invalid WAYBILL_METERING_STALE_AFTER", zap.String("value", v))
		}
	}
	costHandlers := api.NewCostHandlers(store, costReader, logger)

	// Daily resource ledger reads (RFC 0049 Phase 2). Only the time zone is
	// read from the WAYBILL_RESOURCE_* settings: the API never calls
	// Prometheus, it serves what the aggregator captured.
	resourceCfg, err := resourceusage.LoadConfig()
	if err != nil {
		logger.Fatal("invalid resource usage configuration", zap.Error(err))
	}
	resourceHandlers := api.NewResourceUsageHandlers(resourceusage.NewStore(db), resourceCfg.Location, logger)

	// Create API server
	server := api.NewServer(handlers, costHandlers, &api.ServerConfig{
		InternalAPIKey: cfg.InternalAPIKey,
	}, logger, resourceHandlers)

	// Start server - prefer PORT (set by Enclii platform) over API_PORT
	port := os.Getenv("PORT")
	if port == "" {
		port = cfg.APIPort
	}
	addr := ":" + port
	logger.Info("starting Waybill API",
		zap.String("port", port),
	)

	if err := server.Run(addr); err != nil {
		logger.Fatal("server failed", zap.Error(err))
		os.Exit(1)
	}
}
