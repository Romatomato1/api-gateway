// Command api-gateway starts the gateway HTTP server: it loads the route
// configuration, wires up the reverse proxy, and starts the health-check
// and metrics background loops until it receives a shutdown signal.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Romatomato1/api-gateway/internal/config"
	"github.com/Romatomato1/api-gateway/internal/gateway"
	"github.com/Romatomato1/api-gateway/internal/metrics"
	"github.com/prometheus/client_golang/prometheus"
)

const shutdownTimeout = 10 * time.Second

func main() {
	configPath := flag.String("config", "config.yaml", "path to the gateway's YAML config file")
	metricsAddr := flag.String("metrics-addr", ":9090", "address the Prometheus metrics endpoint listens on")
	flag.Parse()

	if err := run(*configPath, *metricsAddr); err != nil {
		log.Fatal(err)
	}
}

func run(configPath, metricsAddr string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}

	m := metrics.New(prometheus.DefaultRegisterer)
	gw, err := gateway.New(cfg, m)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	gw.Start(ctx)

	metricsServer := &http.Server{Addr: metricsAddr, Handler: metrics.Handler()}
	go func() {
		log.Printf("metrics listening on %s", metricsAddr)
		if err := metricsServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("metrics server error: %v", err)
		}
	}()

	gatewayServer := &http.Server{Addr: cfg.ListenAddr, Handler: gw}
	go func() {
		log.Printf("gateway listening on %s", cfg.ListenAddr)
		if err := gatewayServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("gateway server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := gatewayServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("gateway shutdown error: %v", err)
	}
	if err := metricsServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("metrics shutdown error: %v", err)
	}

	return nil
}
