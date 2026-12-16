// Package connect provides the Connect HTTP transport for this service.
package connect

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	connectrpc "connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/otelconnect"

	internaljwt "github.com/pj-hoakari/internal-jwt-handling"
	"github.com/pj-hoakari/internal-jwt-handling/interceptor"
	"github.com/pj-hoakari/internal-jwt-handling/jwks"
	"github.com/pj-hoakari/internal-jwt-handling/verifier"
	"github.com/pj-hoakari/protoc-gen-authz-go/authz"

	"github.com/pj-hoakari/tolo-observation/gen/tolo/observation/v1/observationv1connect"
	"github.com/pj-hoakari/tolo-observation/internal/application"
)

// Defaults for verifying internal JWTs. The issuer is the Service Gateway's
// issuer identifier and must match the value the gateway signs with; the
// audience is this service's logical identifier.
const (
	DefaultInternalJWKSURL     = "http://gateway:8080/.well-known/jwks.json"
	DefaultInternalJWTIssuer   = "service-gateway"
	DefaultInternalJWTAudience = "tolo-observation"
)

// JWTSettings locates the Service Gateway's JWKS and names the issuer and
// audience every internal JWT must carry.
type JWTSettings struct {
	JWKSURL  string
	Issuer   string
	Audience string
}

// DefaultJWTSettings returns the settings for the Docker Compose setup;
// cmd/server overrides them from the environment.
func DefaultJWTSettings() JWTSettings {
	return JWTSettings{
		JWKSURL:  DefaultInternalJWKSURL,
		Issuer:   DefaultInternalJWTIssuer,
		Audience: DefaultInternalJWTAudience,
	}
}

// RoutesWithJWTSettings builds the service routes that verify internal
// JWTs against the JWKS the settings locate.
func RoutesWithJWTSettings(
	settings JWTSettings,
	edgeDevices application.EdgeDeviceUseCases,
	measurements application.MeasurementIngestUseCases,
	statusQueries application.StatusQueryUseCases,
	observationSettings application.ObservationSettingsUseCases,
	routeDirections application.RouteDirectionUseCases,
	dangerFlags application.DangerFlagUseCases,
	routeRestrictions application.RouteRestrictionUseCases,
) (func(mux *http.ServeMux), error) {
	cache, err := jwks.New(jwks.Config{
		URL:             settings.JWKSURL,
		HTTPClient:      nil,
		CacheTTL:        0,
		RefreshCooldown: 0,
		FailureCooldown: 0,
		FetchTimeout:    0,
		RetryBackoff:    nil,
		MaxDocumentSize: 0,
	})
	if err != nil {
		return nil, fmt.Errorf("create JWKS cache: %w", err)
	}

	tokenVerifier, err := verifier.New(settings.Issuer, settings.Audience, cache)
	if err != nil {
		return nil, fmt.Errorf("create internal JWT verifier: %w", err)
	}

	return RoutesWithVerifier(tokenVerifier, edgeDevices, measurements, statusQueries, observationSettings, routeDirections, dangerFlags, routeRestrictions)
}

// RoutesWithVerifier builds the service routes around a verifier of the
// internal JWT. The services are guarded by one interceptor built from their
// merged policy tables, so the credential rules stay declared in the proto.
func RoutesWithVerifier(
	tokenVerifier interceptor.TokenVerifier,
	edgeDevices application.EdgeDeviceUseCases,
	measurements application.MeasurementIngestUseCases,
	statusQueries application.StatusQueryUseCases,
	observationSettings application.ObservationSettingsUseCases,
	routeDirections application.RouteDirectionUseCases,
	dangerFlags application.DangerFlagUseCases,
	routeRestrictions application.RouteRestrictionUseCases,
) (func(mux *http.ServeMux), error) {
	// The caller sits behind the Service Gateway, so an incoming trace context is
	// trusted and continued instead of being demoted to a span link.
	tracing, err := otelconnect.NewServerInterceptor(otelconnect.WithTrustRemote())
	if err != nil {
		return nil, fmt.Errorf("create tracing interceptor: %w", err)
	}

	policies, err := authz.Merge(
		observationv1connect.MeasurementIngestServicePolicies,
		observationv1connect.EdgeDeviceServicePolicies,
		observationv1connect.ManualInterventionServicePolicies,
		observationv1connect.StatusQueryServicePolicies,
		observationv1connect.ObservationSettingsServicePolicies,
	)
	if err != nil {
		return nil, fmt.Errorf("merge observation policies: %w", err)
	}

	auth, err := interceptor.New(
		tokenVerifier,
		policies,
		interceptor.WithAuthenticatedTokenUses(internaljwt.TokenUseEventAccess),
		interceptor.WithErrorReporter(reportAuthRejection),
	)
	if err != nil {
		return nil, fmt.Errorf("create observation authentication interceptor: %w", err)
	}

	// Tracing runs before authentication, so a rejected call is still recorded
	// on the trace it belongs to.
	server := connectrpc.NewServer(tracing, auth)
	observationv1connect.RegisterMeasurementIngestServiceHandler(server, NewMeasurementIngestService(measurements))
	observationv1connect.RegisterEdgeDeviceServiceHandler(server, NewEdgeDeviceService(edgeDevices))
	observationv1connect.RegisterManualInterventionServiceHandler(server, NewManualInterventionService(routeDirections, dangerFlags, routeRestrictions))
	observationv1connect.RegisterStatusQueryServiceHandler(server, NewStatusQueryService(statusQueries))
	observationv1connect.RegisterObservationSettingsServiceHandler(server, NewObservationSettingsService(observationSettings))

	return func(mux *http.ServeMux) {
		connecthttp.Mount(mux, server)
	}, nil
}

// reportAuthRejection logs why a call was refused. The client only ever learns
// the Connect code, so the cause is kept server-side, on the trace of the
// request context.
func reportAuthRejection(ctx context.Context, procedure string, err error) {
	slog.WarnContext(ctx, "internal JWT rejected", "procedure", procedure, "error", err)
}
