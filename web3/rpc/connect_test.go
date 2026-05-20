package rpc

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/ethclient"
	qt "github.com/frankban/quicktest"
)

// sleepRecorder captures sleep durations for assertion.
type sleepRecorder struct {
	calls []time.Duration
}

func (r *sleepRecorder) sleep(d time.Duration) {
	r.calls = append(r.calls, d)
}

func TestConnectNodeSuccessFirstAttempt(t *testing.T) {
	c := qt.New(t)

	recorder := &sleepRecorder{}
	origSleep := connectSleepFn
	connectSleepFn = recorder.sleep
	defer func() { connectSleepFn = origSleep }()

	dialCount := 0
	origDial := connectDialFn
	connectDialFn = func(_ context.Context, _ string, _ *http.Client) (*ethclient.Client, error) {
		dialCount++
		return ethclient.NewClient(nil), nil
	}
	defer func() { connectDialFn = origDial }()

	_, err := connectNodeEthereumAPI(context.Background(), "http://example.com")

	c.Assert(err, qt.IsNil)
	c.Assert(dialCount, qt.Equals, 1)
	c.Assert(len(recorder.calls), qt.Equals, 0) // success on first try: no sleeps
}

func TestConnectNodeSuccessAfterRetry(t *testing.T) {
	c := qt.New(t)

	recorder := &sleepRecorder{}
	origSleep := connectSleepFn
	connectSleepFn = recorder.sleep
	defer func() { connectSleepFn = origSleep }()

	dialCount := 0
	origDial := connectDialFn
	connectDialFn = func(_ context.Context, _ string, _ *http.Client) (*ethclient.Client, error) {
		dialCount++
		if dialCount < 2 {
			return nil, errors.New("connection refused")
		}
		return ethclient.NewClient(nil), nil
	}
	defer func() { connectDialFn = origDial }()

	_, err := connectNodeEthereumAPI(context.Background(), "http://example.com")

	c.Assert(err, qt.IsNil)
	c.Assert(dialCount, qt.Equals, 2)
	c.Assert(len(recorder.calls), qt.Equals, 1)
	c.Assert(recorder.calls[0], qt.Equals, connectRetryBaseDelay) // 1s initial delay
}

func TestConnectNodeFailsAfterAllRetries(t *testing.T) {
	c := qt.New(t)

	recorder := &sleepRecorder{}
	origSleep := connectSleepFn
	connectSleepFn = recorder.sleep
	defer func() { connectSleepFn = origSleep }()

	dialErr := errors.New("connection refused")
	dialCount := 0
	origDial := connectDialFn
	connectDialFn = func(_ context.Context, _ string, _ *http.Client) (*ethclient.Client, error) {
		dialCount++
		return nil, dialErr
	}
	defer func() { connectDialFn = origDial }()

	_, err := connectNodeEthereumAPI(context.Background(), "http://example.com")

	c.Assert(err, qt.Not(qt.IsNil))
	c.Assert(dialCount, qt.Equals, connectMaxRetries+1)             // 1 initial + 3 retries = 4 total
	c.Assert(len(recorder.calls), qt.Equals, connectMaxRetries)     // one sleep per retry
	c.Assert(recorder.calls[0], qt.Equals, connectRetryBaseDelay)   // 1s
	c.Assert(recorder.calls[1], qt.Equals, connectRetryBaseDelay*2) // 2s
	c.Assert(recorder.calls[2], qt.Equals, connectRetryBaseDelay*4) // 4s
}
