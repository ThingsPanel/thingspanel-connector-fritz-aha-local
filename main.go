package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func main() {
	info := sdk.FromEnv()
	if info.ServiceIdentifier == "" || info.InstanceID == "" {
		slog.Error("CONNECTOR_SERVICE_IDENTIFIER and CONNECTOR_INSTANCE_ID are required")
		os.Exit(1)
	}
	allowed, err := parseAllowCIDRs(os.Getenv("FRITZ_ALLOWED_CIDRS"))
	if err != nil || (info.BackendURL != "" && len(allowed) == 0) {
		slog.Error("FRITZ_ALLOWED_CIDRS is required for managed mode and must contain explicit valid device/API network CIDRs")
		os.Exit(1)
	}
	if len(allowed) == 0 {
		allowed, _ = parseAllowCIDRs("127.0.0.0/8,::1/128")
	}
	h := newHandler(info)
	h.allowedCIDRs = allowed
	assets, err := parseControlAssets(os.Getenv("FRITZ_CONTROL_ASSETS"))
	if err != nil {
		slog.Error("invalid FRITZ_CONTROL_ASSETS")
		os.Exit(1)
	}
	h.controlAssets = assets
	server := sdk.NewServer(info, h)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go h.runTelemetry(ctx)
	go startReconciliation(ctx, server.Platform(), h)
	if err := server.Run(ctx); err != nil {
		slog.Error("connector stopped", "error", err)
		os.Exit(1)
	}
}
