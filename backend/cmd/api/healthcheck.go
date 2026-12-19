package main

import (
	"errors"
	"fmt"
	"net/http"
	"time"
)

func runHealthcheck() error {
	client := &http.Client{Timeout: 2 * time.Second}
	return checkReadiness(client, "http://127.0.0.1:8080/health/ready")
}

func checkReadiness(client *http.Client, endpoint string) error {
	if client == nil {
		return errors.New("healthcheck HTTP client is nil")
	}
	response, err := client.Get(endpoint)
	if err != nil {
		return fmt.Errorf("request readiness endpoint: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("readiness endpoint returned %s", response.Status)
	}
	return nil
}
