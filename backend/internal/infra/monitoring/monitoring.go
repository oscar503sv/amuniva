// Package monitoring reports failures without accepting errors, panic values or requests.
package monitoring

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx/sentrytunnel"
)

type clientKey struct{}

var (
	label = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)
	// Only public project DSNs. Plain HTTP is reserved for loopback collectors.
	publicDSN = regexp.MustCompile(`^(https://[a-zA-Z0-9_]+@[a-zA-Z0-9.-]+|http://[a-zA-Z0-9_]+@127\.0\.0\.1)(:[0-9]{1,5})?/[0-9]+$`)
)

// Start binds a private client to this process's context. Never initialize the
// global SDK or install integrations which read request data or source files.
func Start(ctx context.Context) (context.Context, func(), error) {
	dsn := os.Getenv("SENTRY_DSN")
	if dsn == "" {
		return ctx, func() {}, nil
	}
	parsed, err := sentry.NewDsn(dsn)
	if err != nil || !publicDSN.MatchString(dsn) || parsed.GetPort() < 1 || parsed.GetPort() > 65535 {
		return ctx, nil, errors.New("invalid SENTRY_DSN")
	}
	environment, release := os.Getenv("SENTRY_ENVIRONMENT"), os.Getenv("SENTRY_RELEASE")
	if environment == "" {
		environment = "development"
	}
	if release == "" {
		release = "local"
	}
	if !label.MatchString(environment) || !label.MatchString(release) {
		return ctx, nil, errors.New("invalid SENTRY_ENVIRONMENT or SENTRY_RELEASE")
	}
	off := &sentry.KeyValueCollectionBehavior{Mode: sentry.CollectionOff}
	opts := sentry.ClientOptions{
		Dsn: dsn, Environment: environment, Release: release,
		EnableTracing: false, DisableClientReports: true,
		DataCollection: &sentry.DataCollection{
			UserInfo: sentry.Set(false), Cookies: off, QueryParams: off, HTTPBodies: []sentry.BodyType{},
			HTTPHeaders: &sentry.HeaderCollectionConfig{Request: off, Response: off},
		},
		Integrations: func([]sentry.Integration) []sentry.Integration { return nil },
		BeforeSend:   beforeSend(environment, release),
	}
	if os.Getenv("SENTRY_API_TUNNEL") == "1" {
		opts.HTTPClient = sentrytunnel.NewClient()
	}
	client, err := sentry.NewClient(opts)
	if err != nil {
		return ctx, nil, errors.New("invalid SENTRY_DSN")
	}
	return context.WithValue(ctx, clientKey{}, client), func() {
		client.Flush(2 * time.Second)
		client.Close()
	}, nil
}

type incident struct {
	route  string
	status int
	worker bool
}

// HTTP takes only the ServeMux pattern. Zero status denotes a panic, including
// a panic after the response was already committed.
func HTTP(ctx context.Context, pattern string, status int) {
	capture(ctx, incident{route: pattern, status: status})
}

func WorkerPanic(ctx context.Context) {
	capture(ctx, incident{worker: true})
}

func capture(ctx context.Context, failure incident) {
	if client, ok := ctx.Value(clientKey{}).(*sentry.Client); ok {
		client.CaptureEvent(sentry.NewEvent(), &sentry.EventHint{Data: failure}, nil)
	}
}

// Rebuild from the private hint, ignoring all SDK-supplied fields except the
// generated event ID and timestamp. No denylist can recognize every secret.
func beforeSend(environment, release string) func(*sentry.Event, *sentry.EventHint) *sentry.Event {
	return func(event *sentry.Event, hint *sentry.EventHint) *sentry.Event {
		if hint == nil {
			return nil
		}
		failure, ok := hint.Data.(incident)
		if !ok {
			return nil
		}
		component, kind := "api", "Panic"
		if failure.worker {
			component = "worker"
		}
		if failure.status != 0 {
			if failure.status < 500 || failure.status > 599 {
				return nil
			}
			kind = "HTTP " + strconv.Itoa(failure.status)
		}
		exception := sentry.Exception{Type: kind, Value: component + " " + kind}
		if failure.status == 0 {
			// Generate frames here from the running code, never from user errors.
			if stack := sentry.NewStacktrace(); stack != nil {
				for i, frame := range stack.Frames {
					stack.Frames[i] = sentry.Frame{
						Function: frame.Function, Filename: filepath.Base(frame.Filename),
						Lineno: frame.Lineno, InApp: frame.InApp,
					}
				}
				exception.Stacktrace = stack
			}
		}
		clean := &sentry.Event{
			EventID: event.EventID, Timestamp: event.Timestamp, Platform: "go", Level: sentry.LevelError,
			Release: release, Environment: environment, Transaction: failure.route,
			Tags:      map[string]string{"component": component, "go": runtime.Version()},
			Exception: []sentry.Exception{exception},
		}
		clean.Fingerprint = []string{component, kind, failure.route}
		if failure.status == 0 {
			clean.Fingerprint = append(clean.Fingerprint, "{{ default }}")
		}
		return clean
	}
}
