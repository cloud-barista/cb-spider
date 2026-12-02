package spiderlib

import (
	"context"
	"fmt"
	"strings"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	icon "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/connect"
)

// Client is a connection to one CSP account and region.
// It holds no resource state: every call goes to the CSP.
type Client struct {
	provider string
	driver   idrv.CloudDriver
	opts     options
	conn     icon.CloudConnection
}

type options struct {
	credential Credential
	region     Region
}

// Option configures [New].
type Option func(*options)

// WithCredential sets the CSP credential. Which fields are needed depends on the provider
// (e.g. AWS: ClientId/ClientSecret; Azure: ClientId/ClientSecret/TenantId/SubscriptionId).
func WithCredential(c Credential) Option {
	return func(o *options) { o.credential = c }
}

// WithRegion sets the CSP region and the default zone.
func WithRegion(region, zone string) Option {
	return func(o *options) { o.region.Region, o.region.Zone = region, zone }
}

// New connects to provider (e.g. "AWS", "AZURE", "GCP", "MOCK") with the given options.
// The provider's package spiderlib/provider/<csp> must be imported.
func New(ctx context.Context, provider string, opts ...Option) (*Client, error) {
	factory, ok := lookupProvider(provider)
	if !ok {
		return nil, fmt.Errorf("%w: %q (import spiderlib/provider/%s)", ErrProviderNotRegistered, provider, lowerProvider(provider))
	}
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	o.credential.PrivateKey = unescapePEM(o.credential.PrivateKey)

	drv := factory()
	conn, err := call(ctx, func() (icon.CloudConnection, error) {
		return drv.ConnectCloud(idrv.ConnectionInfo{CredentialInfo: o.credential, RegionInfo: o.region})
	})
	if err != nil {
		return nil, wrapErr(err)
	}
	return &Client{provider: normalizeProvider(provider), driver: drv, opts: o, conn: conn}, nil
}

// Provider returns the provider name of this client (upper case).
func (c *Client) Provider() string { return c.provider }

// DriverVersion returns the version of the provider's driver.
func (c *Client) DriverVersion() string { return c.driver.GetDriverVersion() }

// Capability returns which handlers and features the provider's driver supports.
// It describes the driver, not library-mode limits; those surface as ErrNotSupportedInLibrary.
func (c *Client) Capability() Capability { return c.driver.GetDriverCapability() }

// Native returns the underlying driver connection, an escape hatch for features that
// SpiderLib does not wrap yet. Calls made through it bypass SpiderLib's checks.
func (c *Client) Native() icon.CloudConnection { return c.conn }

// Close releases the connection.
func (c *Client) Close() error { return c.conn.Close() }

// ValidateCredential checks a credential against the provider without connecting to a region.
func ValidateCredential(ctx context.Context, provider string, cred Credential) error {
	factory, ok := lookupProvider(provider)
	if !ok {
		return fmt.Errorf("%w: %q", ErrProviderNotRegistered, provider)
	}
	_, err := call(ctx, func() (struct{}, error) {
		return struct{}{}, factory().ValidateCredential(cred)
	})
	return wrapErr(err)
}

// connectZone opens a zone-level connection (used by zone-level resources such as disks).
func (c *Client) connectZone(ctx context.Context, zone string) (icon.CloudConnection, error) {
	region := c.opts.region
	region.TargetZone = zone
	return call(ctx, func() (icon.CloudConnection, error) {
		return c.driver.ConnectCloud(idrv.ConnectionInfo{CredentialInfo: c.opts.credential, RegionInfo: region})
	})
}

// withHandler creates a driver handler and runs f on it, both honoring ctx.
func withHandler[H any, T any](ctx context.Context, mk func() (H, error), f func(H) (T, error)) (T, error) {
	h, err := call(ctx, mk)
	if err != nil {
		var zero T
		return zero, err
	}
	return call(ctx, func() (T, error) { return f(h) })
}

// call runs f and returns early with ctx.Err() if ctx is done first.
// The driver call itself cannot be cancelled yet; it finishes in the background.
func call[T any](ctx context.Context, f func() (T, error)) (T, error) {
	if err := ctx.Err(); err != nil {
		var zero T
		return zero, err
	}
	type result struct {
		v   T
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := f()
		ch <- result{v, err}
	}()
	select {
	case r := <-ch:
		return r.v, wrapErr(r.err)
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

// unescapePEM turns a PEM key written with literal "\n" (as in JSON or env files) into real
// newlines, as the REST path gets from JSON decoding. Keys with real newlines are unchanged.
func unescapePEM(k string) string {
	if k != "" && !strings.Contains(k, "\n") && strings.Contains(k, `\n`) {
		return strings.ReplaceAll(k, `\n`, "\n")
	}
	return k
}

func lowerProvider(p string) string {
	b := []byte(normalizeProvider(p))
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
