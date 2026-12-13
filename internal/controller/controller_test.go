package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"

	"github.com/markis/ha-mqtt/bridge"
	haconfig "github.com/markis/ha-mqtt/config"
	"github.com/markis/ha-mqtt/mqtt"

	"rtlsdr2mqtt/internal/config"
	"rtlsdr2mqtt/internal/decoder"
)

const (
	testBaseTopic       = "meters"
	testMeterID         = "12345678"
	testMeterNumber     = uint32(12345678)
	testDiscoveryPrefix = "homeassistant"
	testHAStatusTopic   = "homeassistant/status"
	testStatusTopic     = testBaseTopic + "/status"
	testStateTopic      = testBaseTopic + "/" + testMeterID + "/state"
	testAttrTopic       = testBaseTopic + "/" + testMeterID + "/attributes"
	testDiscoveryTopic  = testDiscoveryPrefix + "/device/" + testMeterID + "/config"
	testProtocol        = "scm+"
)

// publishedMessage records one Publish call made by the controller.
type publishedMessage struct {
	topic   string
	payload string
	qos     byte
	retain  bool
}

// fakeMQTTClient is an in-memory mqtt.Client that records published messages.
type fakeMQTTClient struct {
	mu        sync.Mutex
	published []publishedMessage
	connected bool
}

func newFakeMQTTClient() *fakeMQTTClient {
	return &fakeMQTTClient{connected: true}
}

func (f *fakeMQTTClient) Connect() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connected = true
	return nil
}

func (f *fakeMQTTClient) Disconnect() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connected = false
}

func (f *fakeMQTTClient) IsConnected() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.connected
}

func (f *fakeMQTTClient) Publish(topic string, payload any, qos byte, retain bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.published = append(f.published, publishedMessage{
		topic:   topic,
		payload: encodePayload(payload),
		qos:     qos,
		retain:  retain,
	})

	return nil
}

func (f *fakeMQTTClient) Subscribe(_ string, _ byte, _ mqtt.MessageHandler) error { return nil }

func (f *fakeMQTTClient) Unsubscribe(_ string) error { return nil }

func (f *fakeMQTTClient) SetOnConnectHandler(_ mqtt.ConnectHandler) {}

func (f *fakeMQTTClient) SetOnConnectionLostHandler(_ mqtt.ConnectionLostHandler) {}

// messagesOn returns a snapshot of the messages published to topic.
func (f *fakeMQTTClient) messagesOn(topic string) []publishedMessage {
	f.mu.Lock()
	defer f.mu.Unlock()

	var matches []publishedMessage
	for _, message := range f.published {
		if message.topic == topic {
			matches = append(matches, message)
		}
	}

	return matches
}

// encodePayload mirrors how the real client turns a payload into bytes.
func encodePayload(payload any) string {
	switch value := payload.(type) {
	case string:
		return value
	case []byte:
		return string(value)
	default:
		data, err := json.Marshal(payload)
		if err != nil {
			return fmt.Sprint(payload)
		}
		return string(data)
	}
}

// newTestController builds a controller wired to a fake MQTT client.
func newTestController(t *testing.T) (*Controller, *fakeMQTTClient) {
	t.Helper()

	cfg := &config.Config{
		MQTT: haconfig.MQTTConfig{
			BaseTopic: testBaseTopic,
			HomeAssistant: haconfig.HomeAssistantConfig{
				Enabled:         haconfig.Bool(true),
				DiscoveryPrefix: testDiscoveryPrefix,
				StatusTopic:     testHAStatusTopic,
			},
		},
		Meters: []config.MeterConfig{
			{ID: testMeterID, Name: "Test Meter"},
		},
	}

	client := newFakeMQTTClient()

	controller := &Controller{
		config:      cfg,
		readCounter: make(map[string]bool),
		logger:      slog.New(slog.DiscardHandler),
	}

	controller.bridge, _ = bridge.NewWithClient(client, bridge.Options{
		MQTT:             cfg.MQTT,
		Logger:           controller.logger,
		RefreshDiscovery: controller.publishDiscovery,
	})
	if controller.bridge == nil {
		t.Fatal("failed to build test bridge")
	}

	return controller, client
}

func TestHandleMessagePublishesReading(t *testing.T) {
	controller, client := newTestController(t)

	if err := controller.handleMessage(&decoder.Message{
		MeterID:     testMeterNumber,
		Consumption: 42,
		Protocol:    testProtocol,
	}); err != nil {
		t.Fatalf("handleMessage() failed: %v", err)
	}

	state := client.messagesOn(testStateTopic)
	if len(state) != 1 {
		t.Fatalf("published %d state messages, want 1", len(state))
	}
	if !state[0].retain {
		t.Error("state message must be retained")
	}
	if state[0].qos != 1 {
		t.Errorf("state QoS = %d, want 1", state[0].qos)
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(state[0].payload), &payload); err != nil {
		t.Fatalf("state payload is not JSON: %v", err)
	}
	if payload["reading"] != float64(42) {
		t.Errorf("reading = %v, want 42", payload["reading"])
	}
	if _, ok := payload["lastseen"]; !ok {
		t.Error("state payload must carry lastseen")
	}

	if got := len(client.messagesOn(testAttrTopic)); got != 1 {
		t.Errorf("published %d attribute messages, want 1", got)
	}
}

func TestHandleMessageReassertsAvailability(t *testing.T) {
	controller, client := newTestController(t)

	if err := controller.handleMessage(&decoder.Message{
		MeterID:     testMeterNumber,
		Consumption: 42,
		Protocol:    testProtocol,
	}); err != nil {
		t.Fatalf("handleMessage() failed: %v", err)
	}

	statuses := client.messagesOn(testStatusTopic)
	if len(statuses) != 1 {
		t.Fatalf("published %d availability messages, want 1", len(statuses))
	}
	if statuses[0].payload != bridge.AvailabilityOnline {
		t.Errorf("availability payload = %q, want %q", statuses[0].payload, bridge.AvailabilityOnline)
	}
	if !statuses[0].retain {
		t.Error("availability message must be retained")
	}
}

func TestHandleMessageUnknownMeter(t *testing.T) {
	controller, client := newTestController(t)

	err := controller.handleMessage(&decoder.Message{
		MeterID:     99999999,
		Consumption: 1,
		Protocol:    testProtocol,
	})
	if !errors.Is(err, ErrMeterNotFound) {
		t.Fatalf("handleMessage() error = %v, want %v", err, ErrMeterNotFound)
	}

	// Availability is re-asserted even for an unknown meter, because the
	// last-will race is independent of the reading.
	if got := len(client.messagesOn(testStatusTopic)); got != 1 {
		t.Errorf("published %d availability messages, want 1", got)
	}
}

func TestHandleMessageNilIsNoOp(t *testing.T) {
	controller, client := newTestController(t)

	if err := controller.handleMessage(nil); err != nil {
		t.Fatalf("handleMessage(nil) failed: %v", err)
	}
	if len(client.messagesOn(testStatusTopic)) != 0 {
		t.Error("handleMessage(nil) must not publish")
	}
}

func TestPublishDiscovery(t *testing.T) {
	controller, client := newTestController(t)

	controller.publishDiscovery()

	discoveryMessages := client.messagesOn(testDiscoveryTopic)
	if len(discoveryMessages) != 1 {
		t.Fatalf("published %d discovery messages, want 1", len(discoveryMessages))
	}
	if !discoveryMessages[0].retain {
		t.Error("discovery message must be retained")
	}
}

func TestShutdownPublishesRetainedOffline(t *testing.T) {
	controller, client := newTestController(t)

	controller.shutdown()

	statuses := client.messagesOn(testStatusTopic)
	if len(statuses) != 1 {
		t.Fatalf("published %d availability messages, want 1", len(statuses))
	}
	if statuses[0].payload != bridge.AvailabilityOffline {
		t.Errorf("availability payload = %q, want %q", statuses[0].payload, bridge.AvailabilityOffline)
	}
	if !statuses[0].retain {
		t.Error("availability message must be retained")
	}
	if client.IsConnected() {
		t.Error("client must be disconnected after shutdown")
	}
}

func TestAllMetersReadAndReset(t *testing.T) {
	controller, _ := newTestController(t)

	if controller.allMetersRead() {
		t.Error("allMetersRead() = true before any reading")
	}

	if err := controller.handleMessage(&decoder.Message{
		MeterID:     testMeterNumber,
		Consumption: 42,
		Protocol:    testProtocol,
	}); err != nil {
		t.Fatalf("handleMessage() failed: %v", err)
	}

	if !controller.allMetersRead() {
		t.Error("allMetersRead() = false after the only meter reported")
	}

	controller.resetReadCounter()

	if controller.allMetersRead() {
		t.Error("allMetersRead() = true after reset")
	}
}

func TestFormattedReading(t *testing.T) {
	controller, client := newTestController(t)
	controller.config.Meters[0].Format = "##.##"

	if err := controller.handleMessage(&decoder.Message{
		MeterID:     testMeterNumber,
		Consumption: 1234,
		Protocol:    testProtocol,
	}); err != nil {
		t.Fatalf("handleMessage() failed: %v", err)
	}

	state := client.messagesOn(testStateTopic)
	if len(state) != 1 {
		t.Fatalf("published %d state messages, want 1", len(state))
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(state[0].payload), &payload); err != nil {
		t.Fatalf("state payload is not JSON: %v", err)
	}
	if payload["reading"] != 12.34 {
		t.Errorf("reading = %v, want 12.34", payload["reading"])
	}
}

// Ensure the test helper does not drift from the interface.
var _ mqtt.Client = (*fakeMQTTClient)(nil)
