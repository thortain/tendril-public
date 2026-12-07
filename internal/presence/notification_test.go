package presence

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestNotificationRecoversFromStartupAndLaterProviderFailures(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	attempts := 0
	var changes []bool
	maintainNotification(ctx, 5*time.Millisecond, time.Millisecond, func(context.Context) error {
		attempts++
		if attempts == 1 || attempts == 2 || attempts == 4 {
			return errors.New("provider temporarily unavailable")
		}
		return nil
	}, func(available bool) {
		changes = append(changes, available)
		if len(changes) == 4 {
			cancel()
		}
	})
	if attempts != 5 || !reflect.DeepEqual(changes, []bool{false, true, false, true}) {
		t.Fatalf("provider recovery lost: attempts=%d transitions=%v", attempts, changes)
	}
}

func TestNotificationCancellationInterruptsBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	failed := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		maintainNotification(ctx, time.Minute, time.Minute, func(context.Context) error { return errors.New("unavailable") }, func(bool) { close(failed) })
	}()
	<-failed
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("shutdown waited for notification backoff")
	}
}
