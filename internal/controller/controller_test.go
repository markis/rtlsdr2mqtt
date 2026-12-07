package controller

import (
	"fmt"
	"log/slog"
	"sync"
	"testing"

	"rtlsdr2mqtt/internal/config"
	"rtlsdr2mqtt/internal/decoder"
	"rtlsdr2mqtt/internal/discovery"
	"rtlsdr2mqtt/internal/mqtt"
)

const (
	testBaseTopic       = "meters"
	testMeterID         = "12345678"
	testMeterNumber     = uint32(12345678)
	testDiscoveryPrefix = "homeassistant"
	testHAStatusTopic   = "homeassistant/status"
	testStatusTopic     = testBaseTopic + "/status"
)

// publishedMessage records one Publish call made by the controller.
type publishedMessage struct {
	topic   string
	payload string
	qos     byte
	retain  bool
}

// fakeMQTTClient is an in-memory mqtt.Client that records published messages
// and exposes the registered handlers so tests can invoke them directly.
type fakeMQTTClient struct {
	mu        sync.Mutex
	published []publishedMessage
	onConnect mqtt.ConnectHandler
}

func (f *fakeMQTTClient) Connect() error { return nil }

func (f *fakeMQTTClient) Disconnect() {}

func (f *fakeMQTTClient) IsConnected() bool { return true }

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

func (f *fakeMQTTClient) SetOnConnectHandler(handler mqtt.ConnectHandler) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.onConnect = handler
}

func (f *fakeMQTTClient) SetOnConnectionLostHandler(_ mqtt.ConnectionLostHandler) {}

// fireConnect simulates the MQTT client (re)connecting.
func (f *fakeMQTTClient) fireConnect() {
	f.mu.Lock()
	handler := f.onConnect
	f.mu.Unlock()

	if handler == nil {
		panic("connect handler not registered")
	}

	handler()
}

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
		return fmt.Sprint(value)
	}
}

// newTestController builds a controller wired to a fake MQTT client.
func newTestController(t *testing.T) (*Controller, *fakeMQTTClient) {
	t.Helper()

	cfg := &config.Config{
		MQTT: config.MQTTConfig{
			BaseTopic: testBaseTopic,
			HomeAssistant: config.HomeAssistantConfig{
				DiscoveryPrefix: testDiscoveryPrefix,
				StatusTopic:     testHAStatusTopic,
			},
		},
		Meters: []config.MeterConfig{
			{ID: testMeterID, Name: "Test Meter"},
		},
	}

	client := &fakeMQTTClient{}

	controller := &Controller{
		config:      cfg,
		mqttClient:  client,
		readCounter: make(map[string]bool),
		logger:      slog.New(slog.DiscardHandler),
	}

	return controller, client
}

func TestSetupMQTTHandlersRepublishesAvailabilityOnConnect(t *testing.T) {
	controller, client := newTestController(t)
	controller.setupMQTTHandlers()

	client.fireConnect()

	statuses := client.messagesOn(testStatusTopic)
	if len(statuses) != 1 {
		t.Fatalf("published %d messages to %s, want 1", len(statuses), testStatusTopic)
	}

	if statuses[0].payload != availabilityOnline {
		t.Errorf("availability payload = %q, want %q", statuses[0].payload, availabilityOnline)
	}
	if !statuses[0].retain {
		t.Error("availability message must be retained")
	}
	if statuses[0].qos != 1 {
		t.Errorf("availability QoS = %d, want 1", statuses[0].qos)
	}

	discoveryTopic := discovery.GenerateDiscoveryTopic(testDiscoveryPrefix, testMeterID)
	if got := len(client.messagesOn(discoveryTopic)); got != 1 {
		t.Errorf("published %d discovery messages, want 1", got)
	}
}

func TestHandleHAStatusOnlyActsOnOnline(t *testing.T) {
	discoveryTopic := discovery.GenerateDiscoveryTopic(testDiscoveryPrefix, testMeterID)

	tests := []struct {
		name          string
		payload       string
		wantDiscovery bool
	}{
		{name: "birth message", payload: availabilityOnline, wantDiscovery: true},
		{name: "birth message with whitespace", payload: " online\n", wantDiscovery: true},
		{name: "will message", payload: availabilityOffline, wantDiscovery: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			controller, client := newTestController(t)

			controller.handleHAStatus(testHAStatusTopic, []byte(test.payload))

			gotDiscovery := len(client.messagesOn(discoveryTopic)) > 0
			if gotDiscovery != test.wantDiscovery {
				t.Errorf("discovery republished = %t, want %t", gotDiscovery, test.wantDiscovery)
			}
		})
	}
}

func TestHandleMessageReassertsAvailability(t *testing.T) {
	controller, client := newTestController(t)

	controller.handleMessage(&decoder.Message{
		MeterID:     testMeterNumber,
		Consumption: 42,
		Protocol:    "scm+",
	})

	stateTopic := discovery.GenerateStateTopic(testBaseTopic, testMeterID)
	if got := len(client.messagesOn(stateTopic)); got != 1 {
		t.Errorf("published %d state messages, want 1", got)
	}

	statuses := client.messagesOn(testStatusTopic)
	if len(statuses) != 1 {
		t.Fatalf("published %d availability messages, want 1", len(statuses))
	}
	if statuses[0].payload != availabilityOnline {
		t.Errorf("availability payload = %q, want %q", statuses[0].payload, availabilityOnline)
	}
	if !statuses[0].retain {
		t.Error("availability message must be retained")
	}
}

func TestShutdownPublishesRetainedOffline(t *testing.T) {
	controller, client := newTestController(t)
	controller.cancel = func() {}

	controller.Shutdown()

	statuses := client.messagesOn(testStatusTopic)
	if len(statuses) != 1 {
		t.Fatalf("published %d availability messages, want 1", len(statuses))
	}
	if statuses[0].payload != availabilityOffline {
		t.Errorf("availability payload = %q, want %q", statuses[0].payload, availabilityOffline)
	}
	if !statuses[0].retain {
		t.Error("availability message must be retained")
	}
}
