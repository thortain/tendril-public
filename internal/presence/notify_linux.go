//go:build linux && !android

package presence

import (
	"context"
	"github.com/thortain/tendril-public/internal/notify"
	"log"
	"time"
)

func startNotification(ctx context.Context, state string) {
	go func() {
		for ctx.Err() == nil {
			if e := notify.Serve(ctx, state); e != nil {
				log.Printf("desktop notification companion unavailable: %v", e)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
			}
		}
	}()
}
