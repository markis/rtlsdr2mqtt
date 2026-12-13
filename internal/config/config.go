// Package config handles loading and validating the application configuration.
package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	haconfig "github.com/markis/ha-mqtt/config"
)

// Default values constants.
const (
	defaultStateClass      = "total_increasing"
	defaultUnitMeasurement = "kWh"
)

// Static errors for better error handling.
var (
	// ErrConfigNotFound reports a configuration file that does not exist; the
	// loader returns the library's sentinel so callers can match either name.
	ErrConfigNotFound     = haconfig.ErrConfigNotFound
	ErrNoMetersConfigured = errors.New("at least one meter must be configured")
	ErrMQTTHostRequired   = errors.New("MQTT host must be specified")
	ErrMeterIDEmpty       = errors.New("meter ID cannot be empty")
	ErrMeterNameEmpty     = errors.New("meter name cannot be empty")
	ErrMeterProtocolEmpty = errors.New("meter protocol cannot be empty")
	ErrInvalidDeviceRetry = errors.New("sdr.device_retry_seconds must be at least 1")
	ErrInvalidProtocol    = errors.New("invalid meter protocol")
	ErrInvalidDeviceClass = errors.New("invalid device class")
	ErrInvalidStateClass  = errors.New("invalid state class")
)

// SearchPaths defines the order in which configuration files are searched.
var SearchPaths = []string{
	"/data/options.json",
	"/data/options.yaml",
	"/data/options.yml",
	"/etc/rtlsdr2mqtt.yaml",
}

// LoadConfig loads configuration from the first found config file or from the specified path.
func LoadConfig(configPath string) (*Config, error) {
	path, err := haconfig.Locate(configPath, SearchPaths)
	if err != nil {
		return nil, err //nolint:wrapcheck // Locate already names the file or search paths
	}

	config := &Config{}
	if loadErr := haconfig.Load(path, config); loadErr != nil {
		return nil, fmt.Errorf("failed to load configuration file %s: %w", path, loadErr)
	}

	// Apply defaults
	config = applyDefaults(config)

	// Get MQTT config from Supervisor if available and MQTT host is not set
	if config.MQTT.Host == "" {
		config, err = configureMQTTFromSupervisor(config)
		if err != nil {
			return nil, err
		}
	}

	// Fill MQTT and Home Assistant settings the file left out. BaseTopic has
	// no struct-tag default because it is application-specific.
	config.MQTT.SetDefaults("meters")

	// Validate the configuration
	if err := validateConfig(config); err != nil {
		return nil, fmt.Errorf("configuration validation failed: %w", err)
	}

	// Convert meters slice to map if needed and normalize meter IDs
	config = normalizeMeters(config)

	return config, nil
}

// configureMQTTFromSupervisor retrieves MQTT configuration from the Home Assistant Supervisor.
func configureMQTTFromSupervisor(config *Config) (*Config, error) {
	supervisorMQTT, err := haconfig.GetMQTTFromSupervisor()
	if err != nil && !errors.Is(err, haconfig.ErrSupervisorNoToken) {
		return nil, fmt.Errorf("failed to get MQTT config from supervisor: %w", err)
	}
	if supervisorMQTT != nil {
		config.MQTT = *supervisorMQTT
		config.MQTT.SetDefaults("meters")
	}
	return config, nil
}

// applyDefaults applies any additional default values not handled by struct tags.
func applyDefaults(config *Config) *Config {
	// Apply defaults to any newly added meters that might not have defaults set
	for i := range config.Meters {
		if config.Meters[i].StateClass == "" {
			config.Meters[i].StateClass = defaultStateClass
		}
		if config.Meters[i].UnitOfMeasurement == "" {
			// Set default based on device class
			switch config.Meters[i].DeviceClass {
			case deviceClassEnergy:
				config.Meters[i].UnitOfMeasurement = defaultUnitMeasurement
			case "gas":
				config.Meters[i].UnitOfMeasurement = "m³"
			case "water":
				config.Meters[i].UnitOfMeasurement = "L"
			case "power":
				config.Meters[i].UnitOfMeasurement = "W"
			default:
				config.Meters[i].UnitOfMeasurement = defaultUnitMeasurement // default fallback
			}
		}
	}

	return config
}

// validateConfig validates the configuration.
func validateConfig(config *Config) error {
	// Check required fields
	if len(config.Meters) == 0 {
		return ErrNoMetersConfigured
	}

	if config.MQTT.Host == "" {
		return ErrMQTTHostRequired
	}

	// Validate verbosity level
	if err := haconfig.ValidateVerbosity(config.General.Verbosity); err != nil {
		return fmt.Errorf("general.verbosity: %w", err)
	}

	// Validate the device re-enumeration poll interval for recovery mode
	if config.SDR.DeviceRetrySeconds < 1 {
		return fmt.Errorf("%w, got %d", ErrInvalidDeviceRetry, config.SDR.DeviceRetrySeconds)
	}

	// Validate each meter
	for i := range config.Meters {
		if err := validateMeter(config.Meters[i].ID, &config.Meters[i]); err != nil {
			return fmt.Errorf("meter %s: %w", config.Meters[i].ID, err)
		}
	}

	return nil
}

// validateMeter validates a single meter configuration.
func validateMeter(_ string, meter *MeterConfig) error {
	if meter.ID == "" {
		return ErrMeterIDEmpty
	}

	if meter.Name == "" {
		return ErrMeterNameEmpty
	}

	if meter.Protocol == "" {
		return ErrMeterProtocolEmpty
	}

	if !slices.Contains(ValidProtocols(), meter.Protocol) {
		return fmt.Errorf("%w '%s', must be one of: %v",
			ErrInvalidProtocol, meter.Protocol, ValidProtocols())
	}

	if meter.DeviceClass != "" && !slices.Contains(ValidDeviceClasses(), meter.DeviceClass) {
		return fmt.Errorf("%w '%s', must be one of: %v",
			ErrInvalidDeviceClass, meter.DeviceClass, ValidDeviceClasses())
	}

	if meter.StateClass != "" && !slices.Contains(ValidStateClasses(), meter.StateClass) {
		return fmt.Errorf("%w '%s', must be one of: %v",
			ErrInvalidStateClass, meter.StateClass, ValidStateClasses())
	}

	return nil
}

// normalizeMeters ensures all meter IDs are set properly.
func normalizeMeters(config *Config) *Config {
	// Normalize each meter in the array
	for i := range config.Meters {
		// Normalize ID to string (trim whitespace)
		config.Meters[i].ID = strings.TrimSpace(config.Meters[i].ID)

		// Set default state class if not provided
		if config.Meters[i].StateClass == "" {
			config.Meters[i].StateClass = defaultStateClass
		}
	}

	return config
}
