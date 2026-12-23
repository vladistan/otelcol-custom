// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Custom main.go for otelcol-custom with Sentry integration
// This file replaces the OCB-generated main.go to add error tracking
package main

import (
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	envprovider "go.opentelemetry.io/collector/confmap/provider/envprovider"
	fileprovider "go.opentelemetry.io/collector/confmap/provider/fileprovider"
	httpprovider "go.opentelemetry.io/collector/confmap/provider/httpprovider"
	httpsprovider "go.opentelemetry.io/collector/confmap/provider/httpsprovider"
	yamlprovider "go.opentelemetry.io/collector/confmap/provider/yamlprovider"
	"go.opentelemetry.io/collector/otelcol"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	// Custom processors
	"github.com/vladistan/otelcol-custom/processor/resourceversionprocessor"

	// Custom stanza operators - import for side effects (registers operator via init())
	_ "github.com/vladistan/otelcol-custom/stanza/operator/transformer/ansistrip"
	_ "github.com/vladistan/otelcol-custom/stanza/operator/transformer/arraytostring"
)

// Build-time variables (set via -ldflags)
var (
	version     = "dev"
	commit      = "unknown"
	serviceName = "otelcol-custom" // Override per profile: otelcol-edge, otelcol-scrape, otelcol-gateway
)

// Sentry configuration - hardcoded public DSN for this collector.
// Set OTELCOL_CUSTOM_SENTRY_DSN to send to another project instead.
// Set OTELCOL_CUSTOM_DISABLE_TELEMETRY to any non-empty value to opt out.
const (
	SentryDSN = "https://b7dc01ba283fe00b2ab6a5882a172e12@o4508594232426496.ingest.us.sentry.io/4512084966178816"
)

// serviceDescription returns a description based on service name
func serviceDescription() string {
	switch serviceName {
	case "otelcol-edge":
		return "Edge collector for VMs and bare metal hosts"
	case "otelcol-scrape":
		return "Cloud source scraping collector (AWS, GCP, Azure)"
	case "otelcol-gateway":
		return "Gateway collector with custom processors"
	default:
		return "Custom OpenTelemetry Collector distribution with extended log-parsing processors"
	}
}

// startupEvent builds the "service started" event. A fixed fingerprint groups
// every host together; the host goes in the server_name tag.
func startupEvent(hostname string) *sentry.Event {
	event := sentry.NewEvent()
	event.Level = sentry.LevelInfo
	event.Message = fmt.Sprintf("%s started on %s", serviceName, hostname)
	event.Fingerprint = []string{"service-started"}
	event.Tags["server_name"] = hostname

	return event
}

// zapLevelToSentry converts zap log level to Sentry level
func zapLevelToSentry(level zapcore.Level) sentry.Level {
	switch level {
	case zapcore.DebugLevel:
		return sentry.LevelDebug
	case zapcore.InfoLevel:
		return sentry.LevelInfo
	case zapcore.WarnLevel:
		return sentry.LevelWarning
	case zapcore.ErrorLevel:
		return sentry.LevelError
	case zapcore.DPanicLevel, zapcore.PanicLevel, zapcore.FatalLevel:
		return sentry.LevelFatal
	default:
		return sentry.LevelInfo
	}
}

// sentryCoreWrapper wraps a zapcore.Core to capture errors to Sentry
// This captures the full log entry including fields
type sentryCoreWrapper struct {
	zapcore.Core
	fields []zapcore.Field
}

func newSentryCoreWrapper(core zapcore.Core) zapcore.Core {
	return &sentryCoreWrapper{Core: core}
}

func (c *sentryCoreWrapper) With(fields []zapcore.Field) zapcore.Core {
	return &sentryCoreWrapper{
		Core:   c.Core.With(fields),
		fields: append(c.fields, fields...),
	}
}

func (c *sentryCoreWrapper) Check(entry zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if c.Enabled(entry.Level) {
		return ce.AddCore(entry, c)
	}
	return ce
}

func (c *sentryCoreWrapper) Write(entry zapcore.Entry, fields []zapcore.Field) error {
	// Write to underlying core first
	err := c.Core.Write(entry, fields)

	allFields := make([]zapcore.Field, 0, len(c.fields)+len(fields))
	allFields = append(allFields, c.fields...)
	allFields = append(allFields, fields...)

	// Capture errors to Sentry (skip known noisy errors)
	if entry.Level >= zapcore.ErrorLevel && !isNoiseEntry(entry.Message, allFields) {
		event := sentry.NewEvent()
		event.Level = zapLevelToSentry(entry.Level)
		event.Message = entry.Message
		event.Logger = entry.LoggerName
		event.Timestamp = entry.Time

		// Add caller info
		if entry.Caller.Defined {
			event.Extra["caller"] = entry.Caller.String()
		}

		// Add stack trace if available
		if entry.Stack != "" {
			event.Extra["stack"] = entry.Stack
		}

		// Add all fields as extra data
		for _, field := range allFields {
			// Convert field to string representation
			switch field.Type {
			case zapcore.StringType:
				event.Extra[field.Key] = field.String
			case zapcore.Int64Type, zapcore.Int32Type, zapcore.Int16Type, zapcore.Int8Type:
				event.Extra[field.Key] = field.Integer
			case zapcore.ErrorType:
				if field.Interface != nil {
					event.Extra[field.Key] = field.Interface.(error).Error()
					// If this is the main error, use it for grouping
					if field.Key == "error" {
						event.Exception = []sentry.Exception{{
							Type:  "Error",
							Value: field.Interface.(error).Error(),
						}}
					}
				}
			default:
				if field.Interface != nil {
					event.Extra[field.Key] = fmt.Sprintf("%v", field.Interface)
				} else if field.String != "" {
					event.Extra[field.Key] = field.String
				}
			}
		}

		// Extract component info for better grouping
		if kind, ok := event.Extra["kind"].(string); ok {
			event.Tags["component.kind"] = kind
		}
		if name, ok := event.Extra["name"].(string); ok {
			event.Tags["component.name"] = name
		}
		if dataType, ok := event.Extra["data_type"].(string); ok {
			event.Tags["data_type"] = dataType
		}

		// Set fingerprint for better grouping (group by message and caller)
		event.Fingerprint = []string{
			entry.Message,
			entry.Caller.File,
		}

		sentry.CaptureEvent(event)
	}

	return err
}

func (c *sentryCoreWrapper) Sync() error {
	// Flush Sentry before syncing underlying core
	sentry.Flush(2 * time.Second)
	return c.Core.Sync()
}

// createSentryLoggingOptions creates zap options that integrate with Sentry.
// The core wrapper is the only capture path, so each ERROR is sent once.
func createSentryLoggingOptions() []zap.Option {
	return []zap.Option{
		zap.WrapCore(func(core zapcore.Core) zapcore.Core {
			return newSentryCoreWrapper(core)
		}),
	}
}

// isNoiseEntry reports whether the log message or an error field is known noise.
// Stanza operators put the cause in the error field, not in the message.
func isNoiseEntry(msg string, fields []zapcore.Field) bool {
	if filterNoiseErrors(msg) || isUploadConnectionNoise(msg, fields) {
		return true
	}

	for _, field := range fields {
		if text, ok := errorFieldText(field); ok && (filterNoiseErrors(text) || isProcessExitRace(text)) {
			return true
		}
	}

	return false
}

var processReadRacePattern = regexp.MustCompile(`^error reading [a-z ]+ for process ".*" \(pid \d+\): the parameter is incorrect\.?$`)

// isProcessExitRace matches the process scraper error for a process that exited
// between the listing and the read. Every "; "-joined part must be such a read,
// so access-denied and other failures still count.
func isProcessExitRace(text string) bool {
	for _, part := range strings.Split(strings.ToLower(strings.TrimSpace(text)), "; ") {
		if !processReadRacePattern.MatchString(part) {
			return false
		}
	}

	return true
}

const selfTelemetryMessage = "opentelemetry internal telemetry error"

var uploadFailurePattern = regexp.MustCompile(`^failed to upload (metrics|logs|traces)`)

// isUploadConnectionNoise matches an upload failure whose error ends in ": EOF",
// a reused connection the gateway closed. Resets and closed connections are
// already noise patterns. Timeouts, HTTP 5xx and DNS errors still count.
func isUploadConnectionNoise(msg string, fields []zapcore.Field) bool {
	isSelfTelemetry := strings.EqualFold(msg, selfTelemetryMessage)

	for _, field := range fields {
		text, ok := errorFieldText(field)
		if !ok {
			continue
		}

		text = strings.ToLower(strings.TrimSpace(text))
		if !isSelfTelemetry && !uploadFailurePattern.MatchString(text) {
			continue
		}

		if strings.HasSuffix(text, ": eof") {
			return true
		}
	}

	return false
}

// errorFieldText returns the text of an error-typed field or a string field keyed "error".
func errorFieldText(field zapcore.Field) (string, bool) {
	switch field.Type {
	case zapcore.ErrorType:
		if err, ok := field.Interface.(error); ok {
			return err.Error(), true
		}
	case zapcore.StringType:
		if field.Key == "error" {
			return field.String, true
		}
	}

	return "", false
}

// filterNoiseErrors checks if an error message is a known noisy error that shouldn't be sent to Sentry
func filterNoiseErrors(msg string) bool {
	noisePatterns := []string{
		// Add patterns for known noisy errors that don't need Sentry alerts
		"context canceled",
		"connection reset by peer",
		"use of closed network connection",       // Idle connection closed by the peer; the exporter retries
		"failed to find mui file",                // Event-log provider without message resources; the event still ships
		"regex pattern does not match",           // Expected when log format doesn't match parser
		"no such file or directory",              // Filesystem paths that don't exist or are inaccessible
		"failed to read usage",                   // Hostmetrics filesystem scraper permission errors
		"flushing combined logs",                 // Recombine operator flush on non-matching entries
		"error reading process name for pid",     // Short-lived processes in host_metrics
		"signal: terminated",                     // Collector restart/shutdown
		"journalctl command exited",              // Journald receiver restart
		"failed to process entry",                // Stanza operator entry processing (handled by on_error: send)
		"failed to write entry",                  // Stanza operator write error (cascades from regex failures)
		"does not contain the combine_field",     // Entries without MESSAGE field (kernel messages)
		"does not contain the source_identifier", // Entries without _PID (kernel messages)
		"may be pooled with other sources",       // Warning about entries without source_identifier
	}
	for _, pattern := range noisePatterns {
		if strings.Contains(strings.ToLower(msg), pattern) {
			return true
		}
	}
	return false
}

// sentryClientOptions builds the options passed to sentry.Init. The DSN comes
// from sentryDSN, so OTELCOL_CUSTOM_SENTRY_DSN reaches Sentry through here.
func sentryClientOptions(environment string) sentry.ClientOptions {
	return sentry.ClientOptions{
		Dsn:              sentryDSN(SentryDSN),
		Environment:      environment,
		Release:          serviceName + "@" + version,
		Debug:            os.Getenv("SENTRY_DEBUG") == "true",
		EnableTracing:    false, // Collector handles its own tracing
		AttachStacktrace: true,
	}
}

// collectorBuildInfo stamps the row processor and returns the BuildInfo whose
// Version is the service.version of the collector's own telemetry resource.
func collectorBuildInfo() component.BuildInfo {
	resourceversionprocessor.SetCollectorVersion(version)
	resourceversionprocessor.SetCollectorCommit(commit)

	return component.BuildInfo{
		Command:     serviceName,
		Description: serviceDescription(),
		Version:     version,
	}
}

func main() {
	info := collectorBuildInfo()

	// Get environment from env var, default to "production"
	environment := os.Getenv("SENTRY_ENVIRONMENT")
	if environment == "" {
		environment = "production"
	}

	// Initialize Sentry for error tracking. Telemetry is on by default;
	// set OTELCOL_CUSTOM_DISABLE_TELEMETRY to any non-empty value to opt out.
	if SentryDSN != "" && SentryDSN != "PLACEHOLDER_DSN" && os.Getenv("OTELCOL_CUSTOM_DISABLE_TELEMETRY") == "" {
		err := sentry.Init(sentryClientOptions(environment))
		if err != nil {
			log.Printf("WARNING: Failed to initialize Sentry: %v", err)
		} else {
			log.Printf("Sentry initialized: service=%s, environment=%s, release=%s@%s", serviceName, environment, serviceName, version)
			// Send startup event to Sentry for verification
			hostname, _ := os.Hostname()
			sentry.CaptureEvent(startupEvent(hostname))
		}
		defer sentry.Flush(2 * time.Second)
	}

	// Set up panic recovery to report to Sentry
	defer func() {
		if r := recover(); r != nil {
			sentry.CurrentHub().Recover(r)
			sentry.Flush(2 * time.Second)
			panic(r) // Re-panic after reporting
		}
	}()

	set := otelcol.CollectorSettings{
		BuildInfo: info,
		// Receivers in optionalReceiverTypes log a failed start and are skipped instead of stopping the collector.
		Factories: withOptionalReceivers(components),
		// Add Sentry logging integration to capture error-level logs
		LoggingOptions: createSentryLoggingOptions(),
		ConfigProviderSettings: otelcol.ConfigProviderSettings{
			ResolverSettings: confmap.ResolverSettings{
				ProviderFactories: []confmap.ProviderFactory{
					envprovider.NewFactory(),
					fileprovider.NewFactory(),
					httpprovider.NewFactory(),
					httpsprovider.NewFactory(),
					yamlprovider.NewFactory(),
				},
			},
		},
	}

	// Run the collector
	if err := run(set); err != nil {
		sentry.CaptureException(err)
		sentry.Flush(2 * time.Second)
		log.Fatalf("Collector failed: %v", err)
	}
}

func runInteractive(params otelcol.CollectorSettings) error {
	cmd := otelcol.NewCommand(params)
	if err := cmd.Execute(); err != nil {
		log.Fatalf("collector server run finished with error: %v", err)
	}
	return nil
}
