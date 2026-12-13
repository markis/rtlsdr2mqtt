// Package discovery provides functions to generate Home Assistant auto-discovery payloads for smart meters.
package discovery

import (
	hads "github.com/markis/ha-mqtt/discovery"

	"rtlsdr2mqtt/internal/config"
	"rtlsdr2mqtt/pkg/version"
)

// GenerateDiscoveryPayload generates a Home Assistant auto-discovery payload for a meter.
func GenerateDiscoveryPayload(baseTopic string, meter *config.MeterConfig) hads.Payload {
	deviceID := hads.NormalizeID(meter.ID)

	// Reading sensor component
	readingComponent := hads.Component{
		Platform:            hads.PlatformSensor,
		Name:                "Reading",
		ValueTemplate:       "{{ value_json.reading|float }}",
		JSONAttributesTopic: hads.AttributesTopic(baseTopic, deviceID),
		UniqueID:            hads.ComponentKey(deviceID, "reading"),
	}

	// Apply meter-specific configuration
	if meter.UnitOfMeasurement != "" {
		readingComponent.UnitOfMeasurement = meter.UnitOfMeasurement
	}
	if meter.Icon != "" {
		readingComponent.Icon = meter.Icon
	}
	if meter.DeviceClass != "" && meter.DeviceClass != "none" {
		readingComponent.DeviceClass = meter.DeviceClass
	}
	if meter.StateClass != "" {
		readingComponent.StateClass = meter.StateClass
	}
	if meter.ExpireAfter > 0 {
		readingComponent.ExpireAfter = meter.ExpireAfter
	}
	if meter.ForceUpdate {
		readingComponent.ForceUpdate = true
	}

	return hads.NewBuilder(meter.ID).
		WithDevice(hads.DeviceInfo{
			Identifiers:  "meter_" + deviceID,
			Name:         meter.Name,
			Manufacturer: "RTLAMR2MQTT",
			Model:        "Smart Meter",
			SWVersion:    "1.0",
			SerialNumber: meter.ID,
			HWVersion:    "1.0",
		}).
		WithOrigin(hads.OriginInfo{
			Name:       "rtlsdr2mqtt",
			SWVersion:  version.Version,
			SupportURL: "https://github.com/markis/rtlsdr2mqtt",
		}).
		WithTopics(baseTopic).
		AddComponent("reading", readingComponent).
		AddLastSeen().
		Build()
}
