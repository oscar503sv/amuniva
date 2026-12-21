package platform

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestOperationsCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cache operationsCache
		var reads atomic.Int64
		load := func() (Operations, error) {
			n := reads.Add(1)
			return Operations{Weeks: []Week{{Signups: n}}}, nil
		}
		var callers sync.WaitGroup
		for range 10 {
			callers.Go(func() {
				result, err := cache.get(t.Context(), load)
				if err != nil || result.Weeks[0].Signups != 1 {
					t.Error("concurrent cache miss", err)
					return
				}
				result.Weeks[0].Signups = 999
			})
		}
		callers.Wait()
		// synctest advances virtual time only.
		time.Sleep(29 * time.Second)
		hit, err := cache.get(t.Context(), load)
		if err != nil || hit.Weeks[0].Signups != 1 || reads.Load() != 1 {
			t.Fatal("cache mutated or expired early")
		}
		time.Sleep(time.Second)
		unavailable := errors.New("unavailable")
		_, err = cache.get(t.Context(), func() (Operations, error) { return Operations{}, unavailable })
		if !errors.Is(err, unavailable) {
			t.Fatal("expired entry served after refresh error")
		}
		refreshed, err := cache.get(t.Context(), load)
		if err != nil || refreshed.Weeks[0].Signups != 2 {
			t.Fatal("refresh failure was cached")
		}
	})
}
