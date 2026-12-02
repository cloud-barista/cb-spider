package spiderlib

import (
	"context"

	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// KeyPairClient manages CSP-native key pairs. Get one with [Client.KeyPair].
//
// The private key is returned only by Create and is never stored by SpiderLib; keep it
// yourself. Providers without a native key pair resource (GCP, Oracle) return
// ErrNotSupportedInLibrary.
type KeyPairClient struct{ c *Client }

// KeyPair returns the key pair client.
func (c *Client) KeyPair() *KeyPairClient { return &KeyPairClient{c} }

func (k *KeyPairClient) mk() (cres.KeyPairHandler, error) { return k.c.conn.CreateKeyPairHandler() }

// Create creates a key pair. The returned PrivateKey is available only here.
func (k *KeyPairClient) Create(ctx context.Context, req KeyPairReqInfo) (KeyPairInfo, error) {
	return withHandler(ctx, k.mk, func(h cres.KeyPairHandler) (KeyPairInfo, error) { return h.CreateKey(req) })
}

// List lists every key pair visible in the region.
func (k *KeyPairClient) List(ctx context.Context) ([]*KeyPairInfo, error) {
	return withHandler(ctx, k.mk, func(h cres.KeyPairHandler) ([]*KeyPairInfo, error) { return h.ListKey() })
}

// ListIID lists the IIDs of every key pair visible in the region.
func (k *KeyPairClient) ListIID(ctx context.Context) ([]*IID, error) {
	return withHandler(ctx, k.mk, func(h cres.KeyPairHandler) ([]*IID, error) { return h.ListIID() })
}

// Get returns one key pair (without its private key).
func (k *KeyPairClient) Get(ctx context.Context, iid IID) (KeyPairInfo, error) {
	return withHandler(ctx, k.mk, func(h cres.KeyPairHandler) (KeyPairInfo, error) { return h.GetKey(iid) })
}

// Delete deletes a key pair.
func (k *KeyPairClient) Delete(ctx context.Context, iid IID) (bool, error) {
	return withHandler(ctx, k.mk, func(h cres.KeyPairHandler) (bool, error) { return h.DeleteKey(iid) })
}
