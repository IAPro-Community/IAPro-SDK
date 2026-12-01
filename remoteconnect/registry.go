package remoteconnect

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const registryBodyLimit = 2048

var ErrRegistryCredential = errors.New("invalid registry credential")

// RegistryClient talks only to a host-configured trusted HTTPS registry origin.
// Its credentials authorize discovery only; they are not Nexus API credentials.
type RegistryClient struct {
	origin string
	client *http.Client
}

// NewRegistryClient never follows redirects. A supplied transport is a trusted
// host dependency (e.g. tests or an approved proxy); nil uses the standard TLS transport.
func NewRegistryClient(origin string, transport http.RoundTripper) (*RegistryClient, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.Opaque != "" || u.Path != "" || u.RawPath != "" || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || origin != "https://"+u.Host {
		return nil, errors.New("registry requires an exact HTTPS origin")
	}
	return &RegistryClient{origin: origin, client: &http.Client{
		Transport: transport,
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}, nil
}

func validRegistryToken(token string) bool {
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	return err == nil && len(raw) == 32
}

func (c *RegistryClient) request(ctx context.Context, method, path, token string, body io.Reader) (*http.Response, error) {
	if c == nil || c.client == nil {
		return nil, errors.New("registry not configured")
	}
	if !validRegistryToken(token) {
		return nil, ErrRegistryCredential
	}
	req, err := http.NewRequestWithContext(ctx, method, c.origin+path, body)
	if err != nil {
		return nil, errors.New("invalid registry request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		// Never return URLs, headers or server-provided diagnostic strings.
		return nil, errors.New("registry unavailable")
	}
	return resp, nil
}

// Publish sends a fresh record signed by the enrolled key. The caller owns
// durable monotonic sequence allocation and retry/reconciliation policy.
func (c *RegistryClient) Publish(ctx context.Context, record Endpoint, key ed25519.PublicKey, token string) error {
	if err := VerifyEndpoint(record, key, time.Now()); err != nil {
		return err
	}
	body, err := json.Marshal(record)
	if err != nil {
		return err
	}
	resp, err := c.request(ctx, http.MethodPut, "/v1/endpoint", token, bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("registry publish status %d", resp.StatusCode)
	}
	return nil
}

// Withdraw clears the advertised URL with a signed, higher-sequence record.
// It must use the same durable sequence allocator as Publish.
func (c *RegistryClient) Withdraw(ctx context.Context, record Withdrawal, key ed25519.PublicKey, token string) error {
	if err := VerifyWithdrawal(record, key, time.Now()); err != nil {
		return err
	}
	body, err := json.Marshal(record)
	if err != nil {
		return err
	}
	resp, err := c.request(ctx, http.MethodPost, "/v1/withdraw", token, bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("registry withdraw status %d", resp.StatusCode)
	}
	return nil
}

// ChangeGrant applies a signed discovery authorization or permanent revocation.
// The caller must enforce local owner consent and product-side session policy.
func (c *RegistryClient) ChangeGrant(ctx context.Context, grant RegistryGrant, key ed25519.PublicKey, publisherToken string) error {
	if err := VerifyRegistryGrant(grant, key, time.Now()); err != nil {
		return err
	}
	body, err := json.Marshal(grant)
	if err != nil {
		return err
	}
	resp, err := c.request(ctx, http.MethodPost, "/v1/grants", publisherToken, bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("registry grant status %d", resp.StatusCode)
	}
	return nil
}

// Resolve validates an endpoint against the locally pinned public key and a
// host-persisted lower bound on sequence. It does not authenticate the live
// host or authorize session creation; clients must enforce those separately.
func (c *RegistryClient) Resolve(ctx context.Context, key ed25519.PublicKey, token string, minSequence uint64) (Endpoint, error) {
	id, err := HostID(key)
	if err != nil {
		return Endpoint{}, err
	}
	resp, err := c.request(ctx, http.MethodGet, "/v1/endpoint/"+id, token, nil)
	if err != nil {
		return Endpoint{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Endpoint{}, fmt.Errorf("registry resolve status %d", resp.StatusCode)
	}
	if strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0] != "application/json" {
		return Endpoint{}, errors.New("invalid registry content type")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, registryBodyLimit+1))
	if err != nil || len(data) > registryBodyLimit {
		return Endpoint{}, errors.New("invalid registry response size")
	}
	var record Endpoint
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&record); err != nil {
		return Endpoint{}, errors.New("invalid registry response")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return Endpoint{}, errors.New("invalid registry response")
	}
	if err := VerifyEndpoint(record, key, time.Now()); err != nil {
		return Endpoint{}, err
	}
	if record.Sequence < minSequence {
		return Endpoint{}, ErrSequence
	}
	return record, nil
}
