package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"github.com/mihari-proxy/mihari/internal/logging"
	"github.com/mihari-proxy/mihari/internal/observation"
)

const (
	maxControlResponseSize = 4 << 20
	maxControlStreamSize   = 1 << 20
)

// SubscriptionMutationTimeout lets a subscription download, fallback and daemon
// compensation finish before the local control request expires.
const SubscriptionMutationTimeout = 180 * time.Second

type runtimeRequestOptions struct {
	timeout        time.Duration
	responseLimit  int64
	decodeResponse func(*http.Response) error
	noTimeout      bool
	quietCleanup   bool
}

type runtimeOutcome struct {
	err            error
	remoteEnvelope bool
	dispatched     bool
	httpStatus     int
}

func (c *Client) Core(ctx context.Context) (protocol.CoreStatus, error) {
	var result protocol.CoreStatus
	err := c.doRuntime(ctx, http.MethodGet, "/v1/core", nil, &result)
	return result, err
}

func (c *Client) InstallCore(ctx context.Context, request protocol.MutationRequest) (protocol.CoreInstallResult, error) {
	var result protocol.CoreInstallResult
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "core.install"}, http.MethodPost, "/v1/core/install", request, &result, runtimeRequestOptions{noTimeout: true})
	return result, err
}

// ReinstallCore requests a new official core in the last accepted channel.
func (c *Client) ReinstallCore(ctx context.Context, request protocol.MutationRequest) (protocol.CoreInstallResult, error) {
	var result protocol.CoreInstallResult
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "core.reinstall"}, http.MethodPost, "/v1/core/reinstall", request, &result, runtimeRequestOptions{noTimeout: true})
	return result, err
}

func (c *Client) RestartCore(ctx context.Context, request protocol.MutationRequest) (protocol.MutationResult, error) {
	var result protocol.MutationResult
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "core.restart"}, http.MethodPost, "/v1/core/restart", request, &result)
	return result, err
}

func (c *Client) ProxyGroups(ctx context.Context) (protocol.ProxyGroups, error) {
	var result protocol.ProxyGroups
	err := c.doRuntime(ctx, http.MethodGet, "/v1/proxies", nil, &result)
	return result, err
}

func (c *Client) SelectProxy(ctx context.Context, group string, request protocol.ProxySelectionRequest) (protocol.MutationResult, error) {
	var result protocol.MutationResult
	err := c.doRuntime(ctx, http.MethodPut, "/v1/proxy-groups/"+url.PathEscape(group), request, &result)
	return result, err
}

func (c *Client) DelayTest(ctx context.Context, group string, request protocol.DelayTestRequest) (protocol.DelayResult, error) {
	var result protocol.DelayResult
	err := c.doRuntime(ctx, http.MethodPost, "/v1/proxy-groups/"+url.PathEscape(group)+"/delay-test", request, &result)
	return result, err
}

func (c *Client) DelayProxy(ctx context.Context, name string, request protocol.DelayTestRequest) (protocol.DelayResult, error) {
	var result protocol.DelayResult
	err := c.doRuntime(ctx, http.MethodPost, "/v1/proxies/"+url.PathEscape(name)+"/delay-test", request, &result)
	return result, err
}

func (c *Client) Connections(ctx context.Context) (protocol.ConnectionList, error) {
	var result protocol.ConnectionList
	err := c.doRuntime(ctx, http.MethodGet, "/v1/connections", nil, &result)
	return result, err
}

func (c *Client) CloseConnection(ctx context.Context, id string, request protocol.MutationRequest) (protocol.MutationResult, error) {
	var result protocol.MutationResult
	err := c.doRuntime(ctx, http.MethodDelete, "/v1/connections/"+url.PathEscape(id), request, &result)
	return result, err
}

func (c *Client) CloseAllConnections(ctx context.Context, request protocol.MutationRequest) (protocol.MutationResult, error) {
	var result protocol.MutationResult
	err := c.doRuntime(ctx, http.MethodDelete, "/v1/connections", request, &result)
	return result, err
}

func (c *Client) Rules(ctx context.Context) (protocol.RuleList, error) {
	var result protocol.RuleList
	err := c.doRuntime(ctx, http.MethodGet, "/v1/rules", nil, &result)
	return result, err
}

func (c *Client) RuleProviders(ctx context.Context) (protocol.RuleProviderList, error) {
	var result protocol.RuleProviderList
	err := c.doRuntime(ctx, http.MethodGet, "/v1/rule-providers", nil, &result)
	return result, err
}

func (c *Client) UpdateRuleProvider(ctx context.Context, name string, request protocol.MutationRequest) (protocol.MutationResult, error) {
	var result protocol.MutationResult
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "rule_provider.refresh"}, http.MethodPost, "/v1/rule-providers/"+url.PathEscape(name)+"/update", request, &result)
	return result, err
}

// GeoIPStatus returns daemon-owned local database health.
func (c *Client) GeoIPStatus(ctx context.Context) (protocol.GeoIPStatus, error) {
	var result protocol.GeoIPStatus
	err := c.doRuntime(ctx, http.MethodGet, "/v1/geoip/status", nil, &result)
	return result, err
}

// ServiceStatus returns the advisory OS service registration state for onboarding review.
func (c *Client) ServiceStatus(ctx context.Context) (protocol.ServiceStatus, error) {
	var result protocol.ServiceStatus
	err := c.doRuntime(ctx, http.MethodGet, "/v1/service/status", nil, &result)
	return result, err
}

// LookupGeoIP resolves a bounded batch through the daemon.
func (c *Client) LookupGeoIP(ctx context.Context, request protocol.GeoIPLookupRequest) (protocol.GeoIPLookupResult, error) {
	var result protocol.GeoIPLookupResult
	err := c.doRuntime(ctx, http.MethodPost, "/v1/geoip/lookup", request, &result)
	return result, err
}

// UpdateGeoIP requests a coordinated Country/ASN database refresh.
func (c *Client) UpdateGeoIP(ctx context.Context, request protocol.MutationRequest) (protocol.GeoIPUpdateResult, error) {
	var result protocol.GeoIPUpdateResult
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "geoip.update"}, http.MethodPost, "/v1/geoip/update", request, &result)
	return result, err
}

// Logging returns the daemon-owned effective file logging configuration.
func (c *Client) Logging(ctx context.Context) (protocol.LoggingStatus, error) {
	var result protocol.LoggingStatus
	err := c.doRuntime(ctx, http.MethodGet, "/v1/logging", nil, &result)
	return result, err
}

// UpdateLogging applies a partial daemon-owned file logging configuration update.
func (c *Client) UpdateLogging(ctx context.Context, request protocol.LoggingUpdateRequest) (protocol.LoggingStatus, error) {
	ctx = logging.WithOperation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "logging.update"})
	var result protocol.LoggingStatus
	reporter := c.diagnosticReporter()
	if reporter != nil {
		reporter(ctx, diagnostics.Record{Component: "control.client", Event: "logging_update_started", Level: slog.LevelDebug})
	}
	outcome := c.doRuntimeOutcome(ctx, http.MethodPatch, "/v1/logging", request, &result, maxControlResponseSize)
	if reporter != nil {
		switch {
		case outcome.err == nil:
			reporter(ctx, diagnostics.Record{Component: "control.client", Event: "logging_update_succeeded", Level: slog.LevelDebug})
		case outcome.remoteEnvelope:
			reporter(ctx, diagnostics.Record{Component: "control.client", Event: "logging_update_response", Level: slog.LevelDebug, Err: outcome.err})
		default:
			if level, report := diagnostics.FailureLevel(ctx, outcome.err); report {
				outcome.err = diagnostics.ReportError(ctx, reporter, diagnostics.Record{Component: "control.client", Event: "logging_update_failed", Level: level, Err: outcome.err})
				outcome.err = diagnostics.MarkReported(outcome.err)
			}
		}
	}
	return result, outcome.err
}

// SystemProxy returns desired intent and live OS system-proxy observation.
func (c *Client) SystemProxy(ctx context.Context) (protocol.SystemProxyStatus, error) {
	var result protocol.SystemProxyStatus
	err := c.doRuntime(ctx, http.MethodGet, observationPath(ctx, "/v1/system-proxy"), nil, &result)
	return result, err
}

// EnableSystemProxy enables the OS system proxy via the daemon mutation path.
func (c *Client) EnableSystemProxy(ctx context.Context, request protocol.SystemProxyMutationRequest) (protocol.SystemProxyStatus, error) {
	var result protocol.SystemProxyStatus
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "system_proxy.enable"}, http.MethodPost, "/v1/system-proxy/enable", request, &result)
	return result, err
}

// DisableSystemProxy clears Mihari-owned system proxy via the daemon mutation path.
func (c *Client) DisableSystemProxy(ctx context.Context, request protocol.SystemProxyMutationRequest) (protocol.SystemProxyStatus, error) {
	var result protocol.SystemProxyStatus
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "system_proxy.disable"}, http.MethodPost, "/v1/system-proxy/disable", request, &result)
	return result, err
}

// Tun returns desired managed TUN intent and live mihomo observation when available.
func (c *Client) Tun(ctx context.Context) (protocol.TunStatus, error) {
	var result protocol.TunStatus
	err := c.doRuntime(ctx, http.MethodGet, observationPath(ctx, "/v1/tun"), nil, &result)
	return result, err
}

// EnableTun enables managed TUN via the daemon mutation path.
func (c *Client) EnableTun(ctx context.Context, request protocol.TunMutationRequest) (protocol.TunStatus, error) {
	var result protocol.TunStatus
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "tun.enable"}, http.MethodPost, "/v1/tun/enable", request, &result)
	return result, err
}

// DisableTun disables managed TUN via the daemon mutation path.
func (c *Client) DisableTun(ctx context.Context, request protocol.TunMutationRequest) (protocol.TunStatus, error) {
	var result protocol.TunStatus
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "tun.disable"}, http.MethodPost, "/v1/tun/disable", request, &result)
	return result, err
}

func (c *Client) Onboarding(ctx context.Context) (protocol.OnboardingStatus, error) {
	var result protocol.OnboardingStatus
	err := c.doRuntime(ctx, http.MethodGet, "/v1/onboarding", nil, &result)
	return result, err
}

func (c *Client) UpdateOnboarding(ctx context.Context, request protocol.OnboardingUpdateRequest) (protocol.OnboardingStatus, error) {
	var result protocol.OnboardingStatus
	err := c.doRuntime(ctx, http.MethodPatch, "/v1/onboarding", request, &result)
	return result, err
}

func (c *Client) TUIPreferences(ctx context.Context) (protocol.TUIPreferences, error) {
	var result protocol.TUIPreferences
	err := c.doRuntime(ctx, http.MethodGet, "/v1/preferences/tui", nil, &result)
	return result, err
}

func (c *Client) UpdateTUIPreferences(ctx context.Context, request protocol.UpdateTUIPreferencesRequest) (protocol.TUIPreferences, error) {
	var result protocol.TUIPreferences
	err := c.doRuntime(ctx, http.MethodPatch, "/v1/preferences/tui", request, &result)
	return result, err
}

func (c *Client) Subscriptions(ctx context.Context) (protocol.SubscriptionList, error) {
	var result protocol.SubscriptionList
	err := c.doRuntime(ctx, http.MethodGet, "/v1/subscriptions", nil, &result)
	return result, err
}

func (c *Client) Subscription(ctx context.Context, id string) (protocol.SubscriptionResult, error) {
	var result protocol.SubscriptionResult
	err := c.doRuntime(ctx, http.MethodGet, "/v1/subscriptions/"+url.PathEscape(id), nil, &result)
	return result, err
}

// SubscriptionURL explicitly reveals the current subscription source.
func (c *Client) SubscriptionURL(ctx context.Context, id string) (protocol.SubscriptionURL, error) {
	var result protocol.SubscriptionURL
	err := c.doRuntime(ctx, http.MethodGet, "/v1/subscriptions/"+url.PathEscape(id)+"/url", nil, &result)
	return result, err
}

func (c *Client) AddSubscription(ctx context.Context, request protocol.SubscriptionAddRequest) (protocol.SubscriptionResult, error) {
	var result protocol.SubscriptionResult
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "subscription.add"}, http.MethodPost, "/v1/subscriptions", request, &result, runtimeRequestOptions{timeout: SubscriptionMutationTimeout})
	return result, err
}

func (c *Client) RefreshSubscription(ctx context.Context, id string, request protocol.MutationRequest) (protocol.SubscriptionResult, error) {
	var result protocol.SubscriptionResult
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "subscription.refresh"}, http.MethodPost, "/v1/subscriptions/"+url.PathEscape(id)+"/refresh", request, &result, runtimeRequestOptions{timeout: SubscriptionMutationTimeout})
	return result, err
}

func (c *Client) UseSubscription(ctx context.Context, id string, request protocol.MutationRequest) (protocol.SubscriptionResult, error) {
	var result protocol.SubscriptionResult
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "subscription.use"}, http.MethodPut, "/v1/subscriptions/"+url.PathEscape(id)+"/active", request, &result)
	return result, err
}

func (c *Client) SetSubscriptionEnabled(ctx context.Context, id string, request protocol.SubscriptionEnabledRequest) (protocol.SubscriptionResult, error) {
	var result protocol.SubscriptionResult
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "subscription.enabled"}, http.MethodPut, "/v1/subscriptions/"+url.PathEscape(id)+"/enabled", request, &result)
	return result, err
}

func (c *Client) UpdateSubscription(ctx context.Context, id string, request protocol.SubscriptionUpdateRequest) (protocol.SubscriptionResult, error) {
	var result protocol.SubscriptionResult
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "subscription.set"}, http.MethodPatch, "/v1/subscriptions/"+url.PathEscape(id), request, &result)
	return result, err
}

func (c *Client) RemoveSubscription(ctx context.Context, id string, request protocol.MutationRequest) (protocol.MutationResult, error) {
	var result protocol.MutationResult
	err := c.doMutation(ctx, logging.OperationMetadata{ID: request.OperationID, Name: "subscription.remove"}, http.MethodDelete, "/v1/subscriptions/"+url.PathEscape(id), request, &result)
	return result, err
}

func (c *Client) doMutation(ctx context.Context, operation logging.OperationMetadata, method, path string, input, output any, options ...runtimeRequestOptions) error {
	if len(options) > 0 && options[0].timeout > 0 && !options[0].noTimeout {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, options[0].timeout)
		defer cancel()
	}
	ctx = logging.WithOperation(ctx, operation)
	reporter := c.diagnosticReporter()
	if reporter != nil {
		reporter(ctx, diagnostics.Record{Component: "control.client", Event: "mutation_started", Level: slog.LevelDebug})
	}
	responseLimit := int64(maxControlResponseSize)
	if len(options) > 0 && options[0].responseLimit > 0 {
		responseLimit = options[0].responseLimit
	}
	outcome := c.doRuntimeOutcome(ctx, method, path, input, output, responseLimit, options...)
	if outcome.err != nil && !outcome.remoteEnvelope && (operation.Name == "subscription.add" || operation.Name == "subscription.set") {
		if outcome.dispatched {
			outcome.err = unknownSubscriptionOutcome{outcome.err}
		} else {
			outcome.err = unsentSubscriptionOutcome{outcome.err}
		}
	}
	if reporter == nil {
		return outcome.err
	}
	switch {
	case outcome.err == nil:
		reporter(ctx, diagnostics.Record{Component: "control.client", Event: "mutation_succeeded", Level: slog.LevelDebug})
	case outcome.remoteEnvelope:
		reporter(ctx, diagnostics.Record{Component: "control.client", Event: "mutation_response", Level: slog.LevelDebug, Err: outcome.err})
	default:
		if level, report := diagnostics.FailureLevel(ctx, outcome.err); report {
			outcome.err = diagnostics.ReportError(ctx, reporter, diagnostics.Record{Component: "control.client", Event: "mutation_failed", Level: level, Err: outcome.err})
			outcome.err = diagnostics.MarkReported(outcome.err)
		}
	}
	return outcome.err
}

// unknownSubscriptionOutcome preserves error classification while distinguishing
// a lost response from an explicit daemon rejection. It never implies rollback.
type unknownSubscriptionOutcome struct{ error }

// unsentSubscriptionOutcome marks failures before HTTP dispatch as safe to retry.
type unsentSubscriptionOutcome struct{ error }

func (e unsentSubscriptionOutcome) Unwrap() error        { return e.error }
func (e unsentSubscriptionOutcome) OutcomeUnknown() bool { return false }

func (e unknownSubscriptionOutcome) Unwrap() error        { return e.error }
func (e unknownSubscriptionOutcome) OutcomeUnknown() bool { return true }

func (c *Client) Stream(ctx context.Context, kind string, receive func(protocol.StreamEvent) error) error {
	if receive == nil {
		return protocol.APIError{Code: protocol.CodeInvalidArgument, Message: "stream receiver is required"}
	}
	streamURL, err := url.Parse(c.baseURL)
	if err != nil {
		return c.reportStreamOutcome(ctx, runtimeOutcome{err: diagnostics.Wrap(protocol.APIError{Code: protocol.CodeInternal, Message: "invalid local control address"}, err)})
	}
	switch streamURL.Scheme {
	case "http":
		streamURL.Scheme = "ws"
	case "https":
		streamURL.Scheme = "wss"
	default:
		return c.reportStreamOutcome(ctx, runtimeOutcome{err: protocol.APIError{Code: protocol.CodeInternal, Message: "invalid local control address"}})
	}
	streamURL.Path = strings.TrimRight(streamURL.Path, "/") + "/v1/streams/" + url.PathEscape(kind)
	header := http.Header{}
	token, err := c.requestToken(ctx)
	if err != nil {
		if ctx.Err() != nil {
			// Cancellation keeps the historical nil stream result; reporting owns the error here.
			_ = c.reportStreamOutcome(ctx, runtimeOutcome{err: err})
			return nil
		}
		return c.reportStreamOutcome(ctx, runtimeOutcome{err: err})
	}
	header.Set("Authorization", "Bearer "+token)
	header.Set(protocol.DiagnosticCapabilityHeader, protocol.CapabilityDiagnostics)
	connection, response, err := websocket.Dial(ctx, streamURL.String(), &websocket.DialOptions{HTTPClient: c.requestHTTP(), HTTPHeader: header})
	if err != nil {
		if ctx.Err() != nil {
			// Cancellation keeps the historical nil stream result; reporting owns the error here.
			_ = c.reportStreamOutcome(ctx, runtimeOutcome{err: err})
			return nil
		}
		if response != nil {
			return c.reportStreamOutcome(ctx, c.responseOutcome(ctx, response))
		}
		return c.reportStreamOutcome(ctx, c.localRuntimeOutcome(err))
	}
	defer connection.CloseNow()
	connection.SetReadLimit(maxControlStreamSize)
	for {
		_, raw, err := connection.Read(ctx)
		if err != nil {
			readErr, quiet := controlStreamReadTermination(ctx, err)
			if quiet {
				return nil
			}
			if ctx.Err() != nil {
				// Cancellation keeps the historical nil stream result; reporting owns the error here.
				_ = c.reportStreamOutcome(ctx, runtimeOutcome{err: readErr})
				return nil
			}
			if errors.Is(err, websocket.ErrMessageTooBig) {
				return c.reportStreamOutcome(ctx, runtimeOutcome{err: diagnostics.Wrap(protocol.APIError{Code: protocol.CodeDataFailure, Message: "control stream message is too large"}, err)})
			}
			failure := diagnostics.Wrap(protocol.APIError{Code: protocol.CodeDaemonUnavailable, Message: "control stream closed unexpectedly"}, err)
			snapshot := diagnostics.Describe(ctx, diagnostics.Record{Component: "control.client", Event: "stream_failed", Level: slog.LevelError, Err: failure})
			snapshot.RetrievalError = "Remote diagnostic details were not received; this record contains the local stream transport failure."
			return c.reportStreamOutcome(ctx, runtimeOutcome{err: diagnostics.WithSnapshot(failure, snapshot)})
		}
		var event protocol.StreamEvent
		if err := json.Unmarshal(raw, &event); err != nil || event.Schema != "mihari/v1" || event.Stream != kind {
			return c.reportStreamOutcome(ctx, runtimeOutcome{err: diagnostics.Wrap(protocol.APIError{Code: protocol.CodeDataFailure, Message: "invalid control stream event"}, err)})
		}
		if event.Terminal {
			if event.Diagnostic == nil || event.Diagnostic.ID == "" || event.Diagnostic.State != protocol.DiagnosticReference || event.Diagnostic.Detail != "" {
				return c.reportStreamOutcome(ctx, runtimeOutcome{err: protocol.APIError{Code: protocol.CodeDataFailure, Message: "invalid control stream terminal diagnostic"}})
			}
			// Release the stream before the independent HTTP detail request. The
			// terminal event has already supplied the remote failure classification.
			_ = connection.CloseNow()
			if ctx.Err() != nil {
				return nil
			}
			snapshot := c.ResolveDiagnostic(ctx, *event.Diagnostic)
			return c.reportStreamOutcome(ctx, runtimeOutcome{remoteEnvelope: true, err: protocol.APIError{
				Code: protocol.CodeDaemonUnavailable, Message: "control stream closed unexpectedly", Diagnostic: &snapshot,
			}})
		}
		if err := receive(event); err != nil {
			return err
		}
	}
}

// controlStreamReadTermination resolves cancellation races without hiding an
// independent transport failure. Only a single expected termination chain can
// be replaced by the active context cause; joined siblings remain actual.
func controlStreamReadTermination(ctx context.Context, err error) (error, bool) {
	ctxErr := ctx.Err()
	if ctxErr != nil {
		if expectedControlStreamTermination(err) {
			return ctxErr, false
		}
		return err, false
	}
	if normalControlStreamClose(err) {
		return nil, true
	}
	return err, false
}

func expectedControlStreamTermination(err error) bool {
	return singleControlStreamTermination(err, true)
}

func normalControlStreamClose(err error) bool {
	return singleControlStreamTermination(err, false)
}

func singleControlStreamTermination(err error, allowInduced bool) bool {
	const maxDepth = 32
	for depth := 0; err != nil && depth < maxDepth; depth++ {
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			children := joined.Unwrap()
			if len(children) != 1 {
				return false
			}
			err = children[0]
			continue
		}
		if normalControlStreamCloseValue(err) {
			return true
		}
		if allowInduced {
			switch err {
			case net.ErrClosed, io.EOF, context.Canceled, context.DeadlineExceeded:
				return true
			}
		}
		unwrapper, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = unwrapper.Unwrap()
	}
	return false
}

func normalControlStreamCloseValue(err error) bool {
	switch closeErr := err.(type) {
	case websocket.CloseError:
		return closeErr.Code == websocket.StatusNormalClosure
	case *websocket.CloseError:
		return closeErr != nil && closeErr.Code == websocket.StatusNormalClosure
	default:
		return false
	}
}

// reportStreamOutcome owns local transport/decode failures and remote response
// outcomes. Callback errors belong to the caller and never enter this path.
func (c *Client) reportStreamOutcome(ctx context.Context, outcome runtimeOutcome) error {
	return c.reportRuntimeOutcome(ctx, outcome, "stream_failed", "stream_response")
}

func (c *Client) reportRuntimeOutcome(ctx context.Context, outcome runtimeOutcome, failureEvent, responseEvent string) error {
	reporter := c.diagnosticReporter()
	if reporter == nil || diagnostics.AlreadyReported(outcome.err) {
		return outcome.err
	}
	event := failureEvent
	level, report := diagnostics.FailureLevel(ctx, outcome.err)
	if outcome.remoteEnvelope {
		event, level, report = responseEvent, slog.LevelDebug, true
	}
	if report {
		if outcome.remoteEnvelope {
			reporter(ctx, diagnostics.Record{Component: "control.client", Event: event, Level: level, Err: outcome.err})
		} else {
			outcome.err = diagnostics.ReportError(ctx, reporter, diagnostics.Record{Component: "control.client", Event: event, Level: level, Err: outcome.err})
		}
		return diagnostics.MarkReported(outcome.err)
	}
	return outcome.err
}

func (c *Client) doRuntime(ctx context.Context, method, path string, input, output any) error {
	return c.doRuntimeLimit(ctx, method, path, input, output, maxControlResponseSize)
}

func (c *Client) doRuntimeLimit(ctx context.Context, method, path string, input, output any, responseLimit int64) error {
	outcome := c.doRuntimeOutcome(ctx, method, path, input, output, responseLimit)
	return c.reportRuntimeOutcome(ctx, outcome, "request_failed", "request_response")
}

func (c *Client) doRuntimeOutcome(ctx context.Context, method, path string, input, output any, responseLimit int64, options ...runtimeRequestOptions) (outcome runtimeOutcome) {
	var body io.Reader
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return runtimeOutcome{err: diagnostics.Wrap(protocol.APIError{Code: protocol.CodeInternal, Message: "encode control request"}, err)}
		}
		body = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return runtimeOutcome{err: diagnostics.Wrap(protocol.APIError{Code: protocol.CodeInternal, Message: "create control request"}, err)}
	}
	token, err := c.requestToken(ctx)
	if err != nil {
		return runtimeOutcome{err: err}
	}
	request.Header.Set("Authorization", "Bearer "+token)
	if input != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.provider != nil && method != http.MethodGet && method != http.MethodHead {
		// Go's transport may replay a zero-byte failed write on a reused
		// connection when GetBody is available, even for POST. An empty body
		// also needs a non-replayable reader to prevent that retry branch.
		request.GetBody = nil
		if request.Body == nil || request.Body == http.NoBody {
			request.Body = io.NopCloser(strings.NewReader(""))
			request.ContentLength = -1
		}
	}
	// Every return after Do may describe a request that reached the daemon.
	defer func() { outcome.dispatched = true }()
	httpClient := c.requestHTTP()
	if len(options) > 0 && (options[0].noTimeout || options[0].timeout > 0) {
		copy := *httpClient
		if options[0].noTimeout {
			copy.Timeout = 0
		} else {
			copy.Timeout = options[0].timeout
		}
		httpClient = &copy
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return c.localRuntimeOutcome(err)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return c.responseOutcome(ctx, response, options...)
	}
	defer c.closeRuntimeResponse(ctx, response, &outcome, options...)
	if len(options) > 0 && options[0].decodeResponse != nil {
		return runtimeOutcome{err: options[0].decodeResponse(response)}
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, responseLimit+1))
	if err != nil {
		return c.localRuntimeOutcome(err)
	}
	if int64(len(raw)) > responseLimit {
		return runtimeOutcome{err: protocol.APIError{Code: protocol.CodeDataFailure, Message: "control response is too large"}}
	}
	if err := json.Unmarshal(raw, output); err != nil {
		public := protocol.APIError{Code: protocol.CodeDataFailure, Message: "invalid control response"}
		return c.localRuntimeOutcome(diagnostics.Wrap(public, err))
	}
	if result, ok := output.(interface {
		DiagnosticWarnings() *protocol.WarningOutcome
	}); ok {
		readDiagnosticReferences(response.Header, nil, result.DiagnosticWarnings())
		c.resolveWarnings(ctx, result.DiagnosticWarnings())
	}
	return runtimeOutcome{}
}

func decodeRuntimeHTTPErrorOutcome(response *http.Response) (error, bool) {
	var envelope protocol.ErrorEnvelope
	if err := json.NewDecoder(io.LimitReader(response.Body, maxControlResponseSize)).Decode(&envelope); err != nil {
		return diagnostics.Wrap(protocol.APIError{Code: protocol.CodeDataFailure, Message: "invalid control error response"}, err), false
	}
	if envelope.Error.Code == "" {
		return protocol.APIError{Code: protocol.CodeDataFailure, Message: "invalid control error response"}, false
	}
	readDiagnosticReferences(response.Header, &envelope.Error.Diagnostic, &envelope.WarningOutcome)
	envelope.Error.Append(envelope.WarningOutcome)
	return envelope.Error, true
}

// closeRuntimeResponse keeps local cleanup causes with the local failure owner.
// A valid response remains valid when cleanup alone fails.
func (c *Client) closeRuntimeResponse(ctx context.Context, response *http.Response, outcome *runtimeOutcome, options ...runtimeRequestOptions) {
	if err := response.Body.Close(); err != nil {
		if outcome.err != nil && !outcome.remoteEnvelope {
			var api protocol.APIError
			if errors.As(outcome.err, &api) {
				outcome.err = diagnostics.Wrap(api, errors.Join(outcome.err, err))
			} else {
				outcome.err = errors.Join(outcome.err, err)
			}
			return
		}
		if len(options) > 0 && options[0].quietCleanup {
			return
		}
		if reporter := c.diagnosticReporter(); reporter != nil {
			level, _ := diagnostics.FailureLevel(ctx, err)
			reporter(ctx, diagnostics.Record{Component: "control.client", Event: "response.close_failed", Level: min(level, slog.LevelWarn), Err: err})
		}
	}
}

func (c *Client) localRuntimeOutcome(cause error) runtimeOutcome {
	public := c.localError(cause)
	var api protocol.APIError
	if !errors.As(cause, &api) && errors.As(public, &api) {
		return runtimeOutcome{err: diagnostics.Wrap(api, cause)}
	}
	return runtimeOutcome{err: public}
}

func observationPath(ctx context.Context, path string) string {
	if observation.Fresh(ctx) {
		return path + "?fresh=1"
	}
	return path
}
