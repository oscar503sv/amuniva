package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
)

func checkHealth(lookup func(string) (string, bool)) error {
	addr, err := config.APIListenAddr(lookup)
	if err != nil {
		return err
	}
	// APIListenAddr has already validated host:port syntax.
	host, port, _ := net.SplitHostPort(addr)
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	client := http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	response, err := client.Get("http://" + net.JoinHostPort(host, port) + "/api/v1/ping")
	if err != nil {
		return errors.New("request failed")
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("unexpected status %d", response.StatusCode)
	}
	return nil
}
