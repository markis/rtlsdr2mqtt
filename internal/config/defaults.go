package config

import (
	"github.com/creasty/defaults"
	haconfig "github.com/markis/ha-mqtt/config"
)

// DefaultGainMode is the default SDR gain mode.
const DefaultGainMode = "auto"

// DefaultDeviceRetrySeconds is the default cap for RTL-SDR re-enumeration
// poll delays during device recovery. Values below 1 second are rejected at
// load time; hand-constructed configs fall back to this default.
const DefaultDeviceRetrySeconds = haconfig.DefaultDeviceRetrySeconds

// deviceClassEnergy is the energy device class value.
const deviceClassEnergy = "energy"

// DefaultConfig returns a configuration with default values.
func DefaultConfig() *Config {
	config := &Config{
		Meters: make([]MeterConfig, 0),
	}

	// Set default values using the defaults library
	if err := defaults.Set(config); err != nil {
		// If defaults fail, fall back to manual defaults
		config.General.SleepFor = 0
		config.General.Verbosity = "info"
		config.General.HealthCheckEnabled = true
		config.SDR.USBDevice = ""
		config.SDR.FreqCorrection = 0
		config.SDR.GainMode = DefaultGainMode
		config.SDR.Gain = 0
		config.SDR.AGCEnabled = true
		config.SDR.DeviceRetrySeconds = DefaultDeviceRetrySeconds
		config.MQTT.Port = haconfig.DefaultMQTTPort
		config.MQTT.HomeAssistant.Enabled = haconfig.Bool(true)
		config.MQTT.HomeAssistant.DiscoveryPrefix = haconfig.DefaultDiscoveryPrefix
		config.MQTT.HomeAssistant.StatusTopic = haconfig.DefaultHomeAssistantStatusTopic
	}

	config.MQTT.BaseTopic = "meters"

	return config
}

// ValidProtocols returns the list of supported meter protocols.
func ValidProtocols() []string {
	return []string{"scm", "scm+", "idm", "netidm", "r900", "r900bcd"}
}

// ValidDeviceClasses returns the list of valid device classes.
func ValidDeviceClasses() []string {
	return []string{"none", "current", deviceClassEnergy, "gas", "power", "water"}
}

// ValidStateClasses returns the list of valid state classes.
func ValidStateClasses() []string {
	return []string{"measurement", "total", defaultStateClass}
}

// ValidVerbosityLevels returns the list of valid verbosity levels.
func ValidVerbosityLevels() []string {
	return haconfig.ValidVerbosityLevels()
}

// NewMeterConfig returns a new MeterConfig with default values applied.
func NewMeterConfig() *MeterConfig {
	meter := &MeterConfig{}
	if err := defaults.Set(meter); err != nil {
		// Fallback to manual defaults
		meter.Protocol = "scm+"
		meter.Name = "Smart Meter"
		meter.UnitOfMeasurement = "kWh"
		meter.Icon = "mdi:flash"
		meter.DeviceClass = deviceClassEnergy
		meter.StateClass = defaultStateClass
		meter.ExpireAfter = 0
		meter.ForceUpdate = false
	}
	return meter
}
