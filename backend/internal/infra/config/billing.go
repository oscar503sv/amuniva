package config

import (
	"errors"
	"strings"
)

type Billing struct {
	Enabled, Live, Simulator bool
	ClientID, Secret         string
}

func LoadBilling(lookup func(string) (string, bool), origin string) (Billing, error) {
	var b Billing
	enabled, ok := lookup("BILLING_ENABLED")
	if !ok || enabled == "false" {
		return b, nil
	}
	if enabled != "true" {
		return b, errors.New("BILLING_ENABLED must be true or false")
	}
	limits, _ := lookup("PLAN_LIMITS_ENFORCED")
	if limits != "true" {
		return b, errors.New("billing requires PLAN_LIMITS_ENFORCED=true")
	}
	if internal, ok := lookup("WOMPI_NETWORK_INTERNAL"); ok && internal != "false" {
		return b, errors.New("billing requires WOMPI_NETWORK_INTERNAL=false on Coolify")
	}
	mode, _ := lookup("WOMPI_MODE")
	if mode != "test" && mode != "production" {
		return b, errors.New("WOMPI_MODE must be test or production")
	}
	b.Live = mode == "production"
	sim, _ := lookup("WOMPI_SIMULATOR")
	env, _ := lookup("APP_ENV")
	b.Simulator = sim == "true"
	if (sim != "" && sim != "true" && sim != "false") || (b.Simulator && (env != "development" || b.Live || !strings.HasPrefix(origin, "http://localhost:"))) {
		return b, errors.New("WOMPI_SIMULATOR requires local development and test mode")
	}
	local := env == "development" && !b.Live && (origin == "http://localhost" || strings.HasPrefix(origin, "http://localhost:"))
	if !local && !strings.HasPrefix(origin, "https://") {
		return b, errors.New("billing requires an HTTPS web origin")
	}
	for key, target := range map[string]*string{"WOMPI_CLIENT_ID_FILE": &b.ClientID, "WOMPI_SECRET_FILE": &b.Secret} {
		path, _ := lookup(key)
		value, err := readSecretFile(path, key, strings.TrimSpace)
		if err != nil {
			return Billing{}, err
		}
		if !isASCII(value) || hasHeaderControl(value) || strings.Contains(value, " ") {
			return Billing{}, errors.New("invalid " + key)
		}
		*target = value
	}
	b.Enabled = true
	return b, nil
}
