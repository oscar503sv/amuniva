package main

import (
	"errors"
	"os"
	"time"
)

func checkHealth(lookup lookupEnv, now time.Time) error {
	path, poll, err := heartbeatConfig(lookup)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("worker heartbeat unavailable")
	}
	if now.Sub(info.ModTime()) >= max(3*poll, 30*time.Second) {
		return errors.New("worker heartbeat stale")
	}
	return nil
}
