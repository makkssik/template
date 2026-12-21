package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"google.golang.org/grpc"

	"github.com/makkssik/template/internal/config"
	"github.com/makkssik/template/internal/container"
)

func main() {
	ctx := context.Background()
	if err := run(ctx); err != nil {
		container.LogError(ctx, err)
		os.Exit(1)
	}
}

func run(parent context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()

	application, err := container.New(ctx, cfg)
	if err != nil {
		return fmt.Errorf("build application: %w", err)
	}
	pool, server := application.Pool, application.Server
	application.Positions.Start(context.WithoutCancel(parent))
	serverErrors := make(chan error, 2)

	workCtx, cancelWork := context.WithCancel(context.WithoutCancel(parent))
	defer cancelWork()
	cacheDone := make(chan struct{})
	go func() {
		defer close(cacheDone)
		application.Logger.InfoContext(ctx, "trip cache cleanup started")
		defer application.Logger.InfoContext(context.WithoutCancel(ctx), "trip cache cleanup stopped")
		application.Trips.Run(ctx)
	}()
	consumerDone := make(chan struct{})
	go func() {
		defer close(consumerDone)
		application.Logger.InfoContext(ctx, "Kafka consumer started")
		defer application.Logger.InfoContext(context.WithoutCancel(ctx), "Kafka consumer stopped")
		application.Consumer.Run(ctx, workCtx)
	}()
	go func() {
		serverErrors <- application.GRPC.Serve(application.GRPCListener)
	}()

	go func() {
		serverErrors <- server.ListenAndServe()
	}()
	application.Logger.InfoContext(ctx, "service started", "http_addr", cfg.HTTPAddr, "grpc_addr", cfg.GRPCAddr)

	var serverErr error
	select {
	case <-ctx.Done():
		application.Logger.InfoContext(ctx, "service stopping")
	case serverErr = <-serverErrors:
	}
	stop()

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(parent), cfg.ShutdownTimeout)
	defer cancel()

	application.Streams.Close()
	httpDone := make(chan struct{})
	drained := make(chan struct{})
	go func() {
		application.GRPC.GracefulStop()
		<-consumerDone
		application.Consumer.Close()
		<-httpDone
		<-cacheDone
		application.Producer.Wait()
		close(drained)
	}()

	shutdownErr := server.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		shutdownErr = errors.Join(shutdownErr, server.Close())
	}

	close(httpDone)
	select {
	case <-drained:
	case <-shutdownCtx.Done():
		cancelWork()
		application.GRPC.Stop()
		return fmt.Errorf("shutdown timeout, forcing exit: %w", errors.Join(shutdownCtx.Err(), shutdownErr))
	}

	shutdownErr = errors.Join(shutdownErr, application.Positions.Shutdown(shutdownCtx))
	application.Push.Close()
	if err := application.Kafka.Flush(shutdownCtx); err != nil {
		application.Logger.WarnContext(shutdownCtx, "flush Kafka", "error", err)
	}
	if err := application.Telemetry.Shutdown(shutdownCtx); err != nil {
		application.Logger.WarnContext(shutdownCtx, "shutdown telemetry", "error", err)
	}
	poolClosed := make(chan struct{})
	go func() {
		application.Kafka.Close()
		pool.Close()
		close(poolClosed)
	}()

	select {
	case <-poolClosed:
	case <-shutdownCtx.Done():
		return fmt.Errorf("shutdown timeout, forcing exit: %w", errors.Join(shutdownCtx.Err(), shutdownErr))
	}
	if shutdownErr != nil {
		return fmt.Errorf("shutdown service: %w", shutdownErr)
	}

	if serverErr != nil && !errors.Is(serverErr, http.ErrServerClosed) && !errors.Is(serverErr, grpc.ErrServerStopped) {
		return fmt.Errorf("serve: %w", serverErr)
	}
	application.Logger.InfoContext(shutdownCtx, "service stopped")
	return nil
}
