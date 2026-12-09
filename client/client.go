package client

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	retryablehttp "github.com/hashicorp/go-retryablehttp"

	"github.com/uptrace/terraform/api"
)

const (
	defaultRequestTimeout = 30 * time.Second
	maxRetries            = 2
	retryWaitMax          = 5 * time.Second
)

type retryMethodContextKey struct{}

// readOnlyCallContextKey marks a context whose calls change no state.
type readOnlyCallContextKey struct{}

// ReadOnlyCall marks the calls made with ctx as calls that change no state,
// whatever their method, so the client retries them as it retries a GET: a
// POST that only validates a body is one.
func ReadOnlyCall(ctx context.Context) context.Context {
	return context.WithValue(ctx, readOnlyCallContextKey{}, true)
}

// Client wraps the generated API client with retry and auth configuration.
type Client struct {
	// API is the client cmd/apigen of the app generates from its contract.
	API *api.Client
	// ValidateOnPlan is the provider's validate_on_plan: a plan asks the server
	// whether it would save each resource the plan creates or changes.
	ValidateOnPlan bool
}

// New creates a client with retryable HTTP transport and bearer token auth.
func New(endpoint, token, providerVersion string) (*Client, error) {
	rc := newRetryableHTTPClient()

	setHeaders := func(_ context.Context, req *http.Request) error {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("User-Agent", "terraform-provider-uptrace/"+providerVersion)
		return nil
	}

	apiClient, err := api.NewClient(
		endpoint,
		api.WithHTTPClient(&httpDoerAdapter{client: rc.StandardClient()}),
		api.WithRequestEditor(setHeaders),
	)
	if err != nil {
		return nil, err
	}
	return &Client{API: apiClient}, nil
}

func newRetryableHTTPClient() *retryablehttp.Client {
	rc := retryablehttp.NewClient()
	rc.HTTPClient = &http.Client{Timeout: defaultRequestTimeout}
	rc.RetryMax = maxRetries
	rc.RetryWaitMax = retryWaitMax
	rc.CheckRetry = retryPolicyForSafeMethods
	rc.Logger = nil
	return rc
}

func retryPolicyForSafeMethods(ctx context.Context, resp *http.Response, err error) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	readOnly, _ := ctx.Value(readOnlyCallContextKey{}).(bool)
	if !readOnly && !isSafeHTTPMethod(retryRequestMethod(ctx, resp)) {
		return false, nil
	}
	return retryablehttp.DefaultRetryPolicy(ctx, resp, err)
}

func retryRequestMethod(ctx context.Context, resp *http.Response) string {
	if method, ok := ctx.Value(retryMethodContextKey{}).(string); ok {
		return method
	}
	if resp != nil && resp.Request != nil {
		return resp.Request.Method
	}
	return ""
}

func isSafeHTTPMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return false
	}
}

// IsNotFound reports whether err is an API 404 error.
func IsNotFound(err error) bool {
	return hasStatusCode(err, http.StatusNotFound)
}

// IsBadRequest reports whether err is an API 400 error, the answer to a body
// the server refuses.
func IsBadRequest(err error) bool {
	return hasStatusCode(err, http.StatusBadRequest)
}

// IsConflict reports whether err is an API 409 error, the answer to a write
// the server's present state refuses, such as a limit reached.
func IsConflict(err error) bool {
	return hasStatusCode(err, http.StatusConflict)
}

// IsLicenseRequired reports whether err is the answer to a write this
// server's license does not allow: a 403 with the code license_required. It
// refuses the write whoever asks, where any other 403 is about the caller.
func IsLicenseRequired(err error) bool {
	apiErr, ok := errors.AsType[*api.Error](err)
	return ok && apiErr.StatusCode == http.StatusForbidden && apiErr.Problem.Code == api.ErrorCodeLicenseRequired
}

// IsRouteNotServed reports whether err says the server does not serve the
// route asked, rather than refusing the request: a 404, a 405, or a 400 with
// the code route_param. A server that predates a route can answer the last:
// when a path such as /orgs/validate matches a route of its own, such as
// /orgs/:org_id, that has no handler for the method, the route's middleware
// still runs and refuses "validate" as an id. The provider sends only numeric
// ids, so a route it does serve never answers route_param.
func IsRouteNotServed(err error) bool {
	apiErr, ok := errors.AsType[*api.Error](err)
	if !ok {
		return false
	}
	switch apiErr.StatusCode {
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return true
	case http.StatusBadRequest:
		return apiErr.Problem.Code == api.ErrorCodeRouteParam
	}
	return false
}

// IsForbidden reports whether err is an API 403 error.
func IsForbidden(err error) bool {
	return hasStatusCode(err, http.StatusForbidden)
}

// APIErrorMessage returns the server-side message from an API error, or
// err.Error() otherwise.
//
// The server answers every error with an RFC 9457 problem: detail holds the
// whole message, and errors names each invalid input of a validation problem.
func APIErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	apiErr, ok := errors.AsType[*api.Error](err)
	if !ok {
		return err.Error()
	}
	problem := apiErr.Problem
	msg := problem.Detail
	if msg == "" {
		msg = problem.Title
	}
	if msg == "" {
		return err.Error()
	}
	for _, fe := range problem.Errors {
		if fe.Field == "" || strings.Contains(msg, fe.Field) {
			continue
		}
		msg += "; " + fe.Field + ": " + fe.Detail
	}
	return msg
}

func hasStatusCode(err error, code int) bool {
	apiErr, ok := errors.AsType[*api.Error](err)
	return ok && apiErr.StatusCode == code
}

// httpDoerAdapter puts the method of each request in its context, where
// retryPolicyForSafeMethods reads it: the retry policy sees no response, and so
// no request, when the transport fails.
type httpDoerAdapter struct {
	client *http.Client
}

func (a *httpDoerAdapter) Do(req *http.Request) (*http.Response, error) {
	ctx := context.WithValue(req.Context(), retryMethodContextKey{}, req.Method)
	return a.client.Do(req.WithContext(ctx))
}
