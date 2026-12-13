package config

import (
	"time"

	haconfig "github.com/markis/ha-mqtt/config"
)

// Config represents the complete application configuration.
type Config struct {
	General GeneralConfig       `json:"general" yaml:"general"`
	SDR     SDRConfig           `json:"sdr"     yaml:"sdr"`
	MQTT    haconfig.MQTTConfig `json:"mqtt"    yaml:"mqtt"`
	Meters  []MeterConfig       `json:"meters"  yaml:"meters"`
}

// GeneralConfig holds general application settings.
type GeneralConfig struct {
	SleepFor           int    `json:"sleep_for"            yaml:"sleep_for"            default:"0"`
	Verbosity          string `json:"verbosity"            yaml:"verbosity"            default:"info"`
	HealthCheckEnabled bool   `json:"health_check_enabled" yaml:"health_check_enabled" default:"true"`
}

// SDRConfig holds SDR device configuration.
// USBDevice is a USB device ID in BUS:DEV format, or empty string for auto-detect.
type SDRConfig struct {
	USBDevice          string `json:"usb_device"           yaml:"usb_device"           default:""`
	FreqCorrection     int    `json:"freq_correction"      yaml:"freq_correction"      default:"0"`    // PPM correction
	GainMode           string `json:"gain_mode"            yaml:"gain_mode"            default:"auto"` // auto or manual
	Gain               int    `json:"gain"                 yaml:"gain"                 default:"0"`    // tenths of dB (e.g., 496 = 49.6 dB)
	AGCEnabled         bool   `json:"agc_enabled"          yaml:"agc_enabled"          default:"true"` // RTL2832 AGC
	DeviceRetrySeconds int    `json:"device_retry_seconds" yaml:"device_retry_seconds" default:"5"`    // Recovery poll cap, seconds
}

// DeviceRetryInterval returns the recovery poll cap for RTL-SDR
// re-enumeration as a duration. LoadConfig rejects values below 1 second;
// hand-constructed configs fall back to DefaultDeviceRetrySeconds here.
func (s SDRConfig) DeviceRetryInterval() time.Duration {
	return haconfig.DeviceRetryInterval(s.DeviceRetrySeconds)
}

// MeterConfig represents a single meter configuration.
type MeterConfig struct {
	ID                string `json:"id"                            yaml:"id"                            default:""`
	Protocol          string `json:"protocol"                      yaml:"protocol"                      default:"scm+"`
	Name              string `json:"name"                          yaml:"name"                          default:"Smart Meter"`
	Format            string `json:"format,omitempty"              yaml:"format,omitempty"              default:""`
	UnitOfMeasurement string `json:"unit_of_measurement,omitempty" yaml:"unit_of_measurement,omitempty" default:"kWh"`
	Icon              string `json:"icon,omitempty"                yaml:"icon,omitempty"                default:"mdi:flash"`
	DeviceClass       string `json:"device_class,omitempty"        yaml:"device_class,omitempty"        default:"energy"`
	StateClass        string `json:"state_class,omitempty"         yaml:"state_class,omitempty"         default:"total_increasing"`
	ExpireAfter       int    `json:"expire_after,omitempty"        yaml:"expire_after,omitempty"        default:"0"`
	ForceUpdate       bool   `json:"force_update,omitempty"        yaml:"force_update,omitempty"        default:"false"`
}

// FindMeterByID finds a meter configuration by its ID.
func (c *Config) FindMeterByID(id string) (*MeterConfig, bool) {
	for i := range c.Meters {
		if c.Meters[i].ID == id {
			return &c.Meters[i], true
		}
	}
	return nil, false
}
