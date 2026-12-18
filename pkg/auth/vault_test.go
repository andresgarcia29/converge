package auth

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type memBlobStore struct {
	mu    sync.Mutex
	items map[string]TokenBlobRecord
}

func newMemBlobStore() *memBlobStore {
	return &memBlobStore{items: make(map[string]TokenBlobRecord)}
}

func (m *memBlobStore) key(p, r, c string) string {
	return p + "\x00" + r + "\x00" + c
}

func (m *memBlobStore) GetTokenBlob(_ context.Context, principalID, dataRegion, connector string) (TokenBlobRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.items[m.key(principalID, dataRegion, connector)]
	if !ok {
		return TokenBlobRecord{}, ErrTokenNotFound
	}
	return rec, nil
}

func (m *memBlobStore) PutTokenBlob(_ context.Context, rec TokenBlobRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.items[m.key(rec.PrincipalID, rec.DataRegion, rec.Connector)] = rec
	return nil
}

func (m *memBlobStore) DeleteTokenBlob(_ context.Context, principalID, dataRegion, connector string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := m.key(principalID, dataRegion, connector)
	if _, ok := m.items[k]; !ok {
		return ErrTokenNotFound
	}
	delete(m.items, k)
	return nil
}

func (m *memBlobStore) ListTokenBlobs(_ context.Context, principalID, dataRegion string) ([]TokenBlobRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []TokenBlobRecord
	for _, rec := range m.items {
		if rec.PrincipalID == principalID && rec.DataRegion == dataRegion {
			out = append(out, rec)
		}
	}
	return out, nil
}

func TestEncryptedTokenVaultIsolationAndExpiry(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	store := newMemBlobStore()
	key := DeriveVaultKey("phase5-test-vault-secret")
	vault, err := NewEncryptedTokenVault(key, store)
	if err != nil {
		t.Fatalf("NewEncryptedTokenVault: %v", err)
	}
	vault.WithClock(func() time.Time { return now })

	tok := OAuthToken{
		AccessToken:  "secret-oauth-token-123",
		RefreshToken: "refresh-456",
		TokenType:    "Bearer",
		Scopes:       []string{"read:wiki_doc", "read:issue_tracker"},
		ExpiresAt:    now.Add(2 * time.Hour),
	}
	if err := vault.PutConnectorToken(ctx, "alice@example.com", "eu", "wiki_doc", tok); err != nil {
		t.Fatalf("PutConnectorToken: %v", err)
	}

	got, err := vault.GetConnectorToken(ctx, "alice@example.com", "eu", "wiki_doc")
	if err != nil {
		t.Fatalf("GetConnectorToken: %v", err)
	}
	if got.AccessToken != tok.AccessToken || got.RefreshToken != tok.RefreshToken {
		t.Fatalf("unexpected decrypted token: %+v", got)
	}

	// Wrong key must fail closed.
	wrongVault, err := NewEncryptedTokenVault(DeriveVaultKey("wrong-secret"), store)
	if err != nil {
		t.Fatalf("NewEncryptedTokenVault wrong key: %v", err)
	}
	if _, err := wrongVault.GetConnectorToken(ctx, "alice@example.com", "eu", "wiki_doc"); err == nil {
		t.Fatal("expected decryption failure with wrong key")
	}

	// Replaying US blob under EU AAD (or copying ciphertext across regions/principals) must fail closed.
	rec, err := store.GetTokenBlob(ctx, "alice@example.com", "eu", "wiki_doc")
	if err != nil {
		t.Fatalf("GetTokenBlob: %v", err)
	}
	crossRegion := rec
	crossRegion.DataRegion = "us"
	if err := store.PutTokenBlob(ctx, crossRegion); err != nil {
		t.Fatalf("PutTokenBlob crossRegion: %v", err)
	}
	if _, err := vault.GetConnectorToken(ctx, "alice@example.com", "us", "wiki_doc"); err == nil {
		t.Fatal("expected AAD authentication failure when replaying eu blob in us region")
	}
	crossPrincipal := rec
	crossPrincipal.PrincipalID = "bob@example.com"
	if err := store.PutTokenBlob(ctx, crossPrincipal); err != nil {
		t.Fatalf("PutTokenBlob crossPrincipal: %v", err)
	}
	if _, err := vault.GetConnectorToken(ctx, "bob@example.com", "eu", "wiki_doc"); err == nil {
		t.Fatal("expected AAD authentication failure when replaying alice blob as bob")
	}

	// Metadata and active list before expiry.
	list, err := vault.ListConnected(ctx, "alice@example.com", "eu")
	if err != nil {
		t.Fatalf("ListConnected: %v", err)
	}
	if len(list) != 1 || list[0] != "wiki_doc" {
		t.Fatalf("expected [wiki_doc], got %v", list)
	}

	// Advance past expiration: GetConnectorToken returns ErrTokenExpired, ListConnected omits it.
	now = now.Add(3 * time.Hour)
	if _, err := vault.GetConnectorToken(ctx, "alice@example.com", "eu", "wiki_doc"); !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("expected ErrTokenExpired, got %v", err)
	}
	listAfterExpiry, err := vault.ListConnected(ctx, "alice@example.com", "eu")
	if err != nil {
		t.Fatalf("ListConnected after expiry: %v", err)
	}
	if len(listAfterExpiry) != 0 {
		t.Fatalf("expected expired connector omitted from ListConnected, got %v", listAfterExpiry)
	}

	// Metadata still surfaces expired connector so user can revoke it explicitly.
	meta, err := vault.ListConnectedMetadata(ctx, "alice@example.com", "eu")
	if err != nil {
		t.Fatalf("ListConnectedMetadata: %v", err)
	}
	if len(meta) != 1 || meta[0].Connector != "wiki_doc" || !meta[0].ExpiresAt.Equal(tok.ExpiresAt) {
		t.Fatalf("unexpected metadata: %+v", meta)
	}

	if err := vault.DeleteConnectorToken(ctx, "alice@example.com", "eu", "wiki_doc"); err != nil {
		t.Fatalf("DeleteConnectorToken: %v", err)
	}
	if _, err := vault.GetConnectorToken(ctx, "alice@example.com", "eu", "wiki_doc"); !errors.Is(err, TokenVaultErrNotFound) {
		t.Fatalf("expected TokenVaultErrNotFound after delete, got %v", err)
	}
}

func TestEncryptedTokenVault_KeyDerivationNULRejectionAndRegionNormalization(t *testing.T) {
	// Reject short passphrases (<16 chars), accept valid strict base64, and reject non-canonical base64 padding as raw key.
	if _, err := ParseOrDeriveVaultKey("short-key"); err == nil {
		t.Fatal("expected short passphrase (<16 chars) to be rejected")
	}
	b64Zero, err := ParseOrDeriveVaultKey("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	if err != nil || len(b64Zero) != 32 || b64Zero[0] != 0 || b64Zero[31] != 0 {
		t.Fatalf("expected valid strict base64 32-byte zero key, got %x err=%v", b64Zero, err)
	}
	nonCanon, err := ParseOrDeriveVaultKey("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAB=")
	if err != nil || (nonCanon[0] == 0 && nonCanon[31] == 0) {
		t.Fatalf("expected non-canonical base64 padding NOT to decode via base64 branch, got %x err=%v", nonCanon, err)
	}
	key, err := ParseOrDeriveVaultKey("  0123456789abcdef0123456789abcdef  ")
	if err != nil || len(key) != 32 {
		t.Fatalf("expected trimmed 32-byte key to parse cleanly, got len=%d err=%v", len(key), err)
	}

	store := newMemBlobStore()
	vault, err := NewEncryptedTokenVault(key, store)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Embedded NUL bytes in principalID, dataRegion, or connector MUST be rejected.
	if err := vault.PutConnectorToken(ctx, "alice\x00evil", "eu", "wiki_doc", OAuthToken{AccessToken: "tok"}); err == nil {
		t.Fatal("expected NUL byte in principalID to be rejected")
	}
	if err := vault.PutConnectorToken(ctx, "alice@example.com", "eu\x00us", "wiki_doc", OAuthToken{AccessToken: "tok"}); err == nil {
		t.Fatal("expected NUL byte in dataRegion to be rejected")
	}
	if err := vault.PutConnectorToken(ctx, "alice@example.com", "eu", "wiki\x00doc", OAuthToken{AccessToken: "tok"}); err == nil {
		t.Fatal("expected NUL byte in connector to be rejected")
	}

	// Lowercase dataRegion normalization: storing under "EU" must open cleanly under "eu".
	if err := vault.PutConnectorToken(ctx, "alice@example.com", "EU", "wiki_doc", OAuthToken{
		AccessToken: "eu-tok-norm",
		ExpiresAt:   time.Now().UTC().Add(time.Hour),
	}); err != nil {
		t.Fatalf("PutConnectorToken uppercase EU: %v", err)
	}
	got, err := vault.GetConnectorToken(ctx, "alice@example.com", "eu", "wiki_doc")
	if err != nil || got.AccessToken != "eu-tok-norm" {
		t.Fatalf("expected normalized lowercase region lookup to succeed, got %+v err=%v", got, err)
	}
	meta, err := vault.ListConnectedMetadata(ctx, "alice@example.com", "EU")
	if err != nil || len(meta) != 1 || meta[0].DataRegion != "eu" {
		t.Fatalf("expected normalized metadata region eu, got %+v err=%v", meta, err)
	}
}
