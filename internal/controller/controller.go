// Package controller manages the application lifecycle and coordinates all components.
package controller

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/markis/ha-mqtt/bridge"
	"github.com/markis/ha-mqtt/healthcheck"
	"github.com/markis/ha-mqtt/runner"

	"rtlsdr2mqtt/internal/config"
	"rtlsdr2mqtt/internal/decoder"
	"rtlsdr2mqtt/internal/discovery"
	"rtlsdr2mqtt/internal/parser"
	"rtlsdr2mqtt/internal/usb"
	"rtlsdr2mqtt/pkg/version"
)

// Static errors.
var (
	ErrMeterNotFound = errors.New("meter not found in configuration")
	ErrRunner        = errors.New("failed to create runner")
)

// Controller manages the application lifecycle and coordinates all components.
type Controller struct {
	config      *config.Config
	bridge      *bridge.Bridge
	decoder     *decoder.Decoder
	healthCheck *healthcheck.File

	// Tracking
	readCounter map[string]bool // Track which meters have been read in current cycle
	mu          sync.RWMutex

	logger *slog.Logger
}

// New creates a new controller instance.
func New(cfg *config.Config, logger *slog.Logger) (*Controller, error) {
	if logger == nil {
		logger = slog.Default()
	}

	controller := &Controller{
		config:      cfg,
		readCounter: make(map[string]bool),
		healthCheck: healthcheck.New(os.Getenv("HEALTHCHECK_FILE"), logger),
		logger:      logger,
	}

	// Setup the MQTT bridge (last will, availability, discovery publishing).
	var err error
	controller.bridge, err = bridge.New(bridge.Options{
		MQTT:             cfg.MQTT,
		ClientID:         fmt.Sprintf("rtlsdr2mqtt-%d", time.Now().Unix()),
		HealthCheck:      controller.healthCheck,
		Logger:           logger,
		RefreshDiscovery: controller.publishDiscovery,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create MQTT bridge: %w", err)
	}

	// Setup decoder (direct rtlamr integration with SDR)
	controller.decoder = decoder.NewDecoder(cfg, logger)

	return controller, nil
}

// Run starts the application and blocks until a signal arrives.
func (c *Controller) Run() error {
	app, err := runner.New(runner.Options[*decoder.Message]{
		Name:          "rtlsdr2mqtt",
		Version:       version.Version,
		Logger:        c.logger,
		Source:        c.decoder,
		HandleMessage: c.handleMessage,
		OnStart:       c.start,
		OnShutdown:    c.shutdown,
		// Sleep mode only applies when configured and every meter was read.
		ShouldSleep: c.allMetersRead,
		SleepFor:    time.Duration(c.config.General.SleepFor) * time.Second,
		OnSleep:     c.resetReadCounter,
		HealthCheck: c.healthCheck,
	})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRunner, err)
	}

	if err := app.RunWithSignals(); err != nil {
		return fmt.Errorf("failed to run application: %w", err)
	}

	return nil
}

// start connects the broker and resets the SDR dongle when needed. The reset
// is skipped in containers, where USB enumeration is unreliable.
func (c *Controller) start() error {
	if err := c.bridge.Start(); err != nil {
		return fmt.Errorf("failed to start MQTT bridge: %w", err)
	}

	if isRunningInContainer() {
		c.logger.Debug("Skipping USB device reset (running in container)")
		return nil
	}

	if err := c.resetUSBDevice(); err != nil {
		c.logger.Warn("USB device reset failed", "error", err)
	}

	return nil
}

// shutdown stops publishing and closes the broker connection.
func (c *Controller) shutdown() {
	c.logger.Info("Shutting down rtlsdr2mqtt...")
	c.bridge.Stop()
	c.logger.Info("Shutdown complete")
}

// handleMessage processes an incoming meter reading message.
func (c *Controller) handleMessage(msg *decoder.Message) error {
	if msg == nil {
		return nil
	}

	c.logger.Info("Received meter reading", "meter_id", msg.MeterID, "consumption", msg.Consumption)

	err := c.processReadingFromDecoder(msg)

	// Re-assert availability with each reading. A broker publishes a dead
	// session's retained Last Will independently of us: when a previous
	// instance is killed, that "offline" can land *after* this process
	// connected and published "online", leaving Home Assistant permanently
	// unavailable until the next reconnect. Re-asserting here heals that race
	// within one meter transmission instead of waiting for a reconnect that
	// may never come.
	if availErr := c.bridge.PublishAvailability(bridge.AvailabilityOnline); availErr != nil {
		c.logger.Warn("Failed to refresh online status", "error", availErr)
	}

	return err
}

// processReadingFromDecoder processes a single meter reading from the decoder.
func (c *Controller) processReadingFromDecoder(msg *decoder.Message) error {
	meterID := msg.MeterIDString()

	meterConfig, exists := c.config.FindMeterByID(meterID)
	if !exists {
		return fmt.Errorf("%w: %s", ErrMeterNotFound, meterID)
	}

	// Format the reading
	var formattedReading any
	consumption := msg.ConsumptionInt64()
	if meterConfig.Format != "" {
		formattedReading = parser.FormatNumber(consumption, meterConfig.Format)
	} else {
		formattedReading = consumption
	}

	// State and attributes are published retained, so Home Assistant sees the
	// last known values after a restart.
	stateValues := map[string]any{"reading": formattedReading}
	if err := c.bridge.PublishStateValues(meterID, stateValues, time.Now()); err != nil {
		return fmt.Errorf("failed to publish state: %w", err)
	}

	if err := c.bridge.PublishAttributes(meterID, msg.Attributes); err != nil {
		return fmt.Errorf("failed to publish attributes: %w", err)
	}

	// Update read counter
	c.mu.Lock()
	c.readCounter[meterID] = true
	c.mu.Unlock()

	return nil
}

// allMetersRead reports whether every configured meter reported since the
// last sleep cycle.
func (c *Controller) allMetersRead() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	for i := range c.config.Meters {
		if !c.readCounter[c.config.Meters[i].ID] {
			return false
		}
	}

	return true
}

// resetReadCounter re-arms sleep mode for the next cycle.
func (c *Controller) resetReadCounter() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.readCounter = make(map[string]bool)
}

// publishDiscovery publishes Home Assistant discovery messages for all meters.
func (c *Controller) publishDiscovery() {
	c.logger.Info("Publishing Home Assistant discovery messages")

	for i := range c.config.Meters {
		meter := &c.config.Meters[i]
		payload := discovery.GenerateDiscoveryPayload(c.config.MQTT.BaseTopic, meter)

		if err := c.bridge.PublishDiscovery(meter.ID, payload); err != nil {
			c.logger.Warn("Failed to publish discovery for meter", "meter_id", meter.ID, "error", err)
		}
	}
}

// resetUSBDevice resets the USB device if configured.
func (c *Controller) resetUSBDevice() error {
	if c.config.SDR.USBDevice == "" {
		// Auto-detect and reset first device
		if err := usb.ResetFirstDevice(c.logger); err != nil {
			return fmt.Errorf("failed to reset first USB device: %w", err)
		}
	} else {
		// Reset specific device
		if err := usb.ResetDeviceByID(c.config.SDR.USBDevice, c.logger); err != nil {
			return fmt.Errorf("failed to reset USB device %s: %w", c.config.SDR.USBDevice, err)
		}
	}

	return nil
}

// isRunningInContainer detects if the application is running inside a container.
// It checks for Docker (/.dockerenv), Podman (/run/.containerenv), and Kubernetes.
func isRunningInContainer() bool {
	// Check for Docker
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}

	// Check for Podman
	if _, err := os.Stat("/run/.containerenv"); err == nil {
		return true
	}

	// Check for Kubernetes (env var is set automatically in all pods)
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return true
	}

	return false
}
