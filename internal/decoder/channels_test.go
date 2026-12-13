package decoder

import (
	"log/slog"
	"sync"
	"testing"
	"time"

	"rtlsdr2mqtt/internal/config"
)

// TestStopSwapsChannelSet guards the lifecycle of the channel set: Stop closes
// the done channel of the finished run and hands out a fresh trio, while the
// previous channels stay valid and receive nothing from the new run.
func TestStopSwapsChannelSet(t *testing.T) {
	d := NewDecoder(&config.Config{}, slog.New(slog.DiscardHandler))

	msgChan, errChan, doneChan := d.Channels()
	if msgChan == nil || errChan == nil || doneChan == nil {
		t.Fatal("Channels() returned a nil channel")
	}

	d.isRunning.Store(true)
	if err := d.Stop(); err != nil {
		t.Fatalf("Stop() failed: %v", err)
	}

	select {
	case <-doneChan:
	case <-time.After(time.Second):
		t.Fatal("Stop() did not close the finished run's done channel")
	}

	nextMsg, nextErr, nextDone := d.Channels()
	if nextMsg == msgChan || nextErr == errChan || nextDone == doneChan {
		t.Fatal("Stop() did not swap in a fresh channel set")
	}

	// A message belonging to the new run must not land on the old channel. The
	// views returned by Channels are receive-only, so send through the current
	// set directly.
	current := d.chans.Load()
	current.msg <- &Message{MeterID: 1}

	select {
	case got := <-msgChan:
		t.Fatalf("new run's message %d landed on the old channel", got.MeterID)
	default:
	}

	select {
	case got := <-nextMsg:
		if got.MeterID != 1 {
			t.Errorf("message on the new channel has meter ID %d, want 1", got.MeterID)
		}
	default:
		t.Fatal("new run's message is missing from the new channel")
	}
}

// TestChannelsConcurrentWithStop is the regression test for the data race
// between Channels/ReadMessage and Stop. It is meaningful under -race (CI runs
// go test -race): before the channel set was swapped atomically, these readers
// raced with Stop's field assignments.
func TestChannelsConcurrentWithStop(t *testing.T) {
	d := NewDecoder(&config.Config{}, slog.New(slog.DiscardHandler))

	const iterations = 200

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()

		for range iterations {
			msgChan, errChan, doneChan := d.Channels()
			if msgChan == nil || errChan == nil || doneChan == nil {
				t.Error("Channels() returned a nil channel during a restart")
				return
			}
		}
	}()

	go func() {
		defer wg.Done()

		for range iterations {
			// Any of timeout, stopped or not-started is fine here; the point is
			// that reading the channels must not race with Stop.
			if _, err := d.ReadMessage(time.Millisecond); err != nil {
				continue
			}
		}
	}()

	for range iterations {
		d.isRunning.Store(true)
		if err := d.Stop(); err != nil {
			t.Errorf("Stop() failed: %v", err)
		}
	}

	wg.Wait()
}
