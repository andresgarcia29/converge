package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"
)

const vaultEnvelopeVersion byte = 1

var (
	// ErrTokenNotFound is returned when no delegated OAuth token exists for the principal, connector, and data region.
	ErrTokenNotFound = errors.New("token not found")
	// TokenVaultErrNotFound aliases ErrTokenNotFound for callers matching the TokenVault error name.
	TokenVaultErrNotFound = ErrTokenNotFound
	// ErrTokenExpired is returned when a stored delegated OAuth token has reached its expiration timestamp.
	ErrTokenExpired = errors.New("token expired")
	// ErrInvalidVaultKey is returned when the token vault encryption key is missing or not 32 bytes.
	ErrInvalidVaultKey = errors.New("auth: token vault key must be 32 bytes")
)

// TokenBlobRecord stores an encrypted delegated OAuth token envelope bound to (principal, connector, data_region).
type TokenBlobRecord struct {
	PrincipalID   string    `json:"principalId"`
	Connector     string    `json:"connector"`
	DataRegion    string    `json:"dataRegion"`
	EncryptedBlob []byte    `json:"encryptedBlob"`
	Scopes        []string  `json:"scopes,omitempty"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// TokenBlobStore persists encrypted OAuth token blobs scoped to a cell data region.
type TokenBlobStore interface {
	GetTokenBlob(ctx context.Context, principalID, dataRegion, connector string) (TokenBlobRecord, error)
	PutTokenBlob(ctx context.Context, rec TokenBlobRecord) error
	DeleteTokenBlob(ctx context.Context, principalID, dataRegion, connector string) error
	ListTokenBlobs(ctx context.Context, principalID, dataRegion string) ([]TokenBlobRecord, error)
}

// ConnectedTokenMetadata describes non-secret metadata for a principal's connected delegated OAuth account.
type ConnectedTokenMetadata struct {
	Connector  string    `json:"connector"`
	DataRegion string    `json:"dataRegion"`
	Scopes     []string  `json:"scopes,omitempty"`
	UpdatedAt  time.Time `json:"updatedAt"`
	ExpiresAt  time.Time `json:"expiresAt,omitempty"`
}

// MetadataTokenVault optionally extends TokenVault with non-secret account metadata listing.
type MetadataTokenVault interface {
	TokenVault
	ListConnectedMetadata(ctx context.Context, principalID, dataRegion string) ([]ConnectedTokenMetadata, error)
}

// DeriveVaultKey deterministically derives a 32-byte AES-256 key from a non-empty secret string.
func DeriveVaultKey(secret string) []byte {
	if secret == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(secret))
	out := make([]byte, len(sum))
	copy(out, sum[:])
	return out
}

// ParseOrDeriveVaultKey parses a 64-hex, strict base64-encoded 32-byte key, trimmed 32-byte key, or derives a 32-byte key from a >=16-char secret.
func ParseOrDeriveVaultKey(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, ErrInvalidVaultKey
	}
	if len(trimmed) == 64 {
		if b, err := hex.DecodeString(trimmed); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding.Strict(),
		base64.RawStdEncoding.Strict(),
		base64.URLEncoding.Strict(),
		base64.RawURLEncoding.Strict(),
	} {
		if b, err := enc.DecodeString(trimmed); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	if len(trimmed) == 32 {
		return []byte(trimmed), nil
	}
	if len(trimmed) < 16 {
		return nil, fmt.Errorf("%w: secret passphrase must be at least 16 characters", ErrInvalidVaultKey)
	}
	return DeriveVaultKey(trimmed), nil
}

// EncryptedTokenVault implements TokenVault and MetadataTokenVault using AES-256-GCM bound to principal, connector, and data region AAD.
type EncryptedTokenVault struct {
	aead  cipher.AEAD
	store TokenBlobStore
	now   func() time.Time
}

// NewEncryptedTokenVault constructs an AES-256-GCM encrypted token vault backed by store.
func NewEncryptedTokenVault(key []byte, store TokenBlobStore) (*EncryptedTokenVault, error) {
	if len(key) != 32 {
		return nil, ErrInvalidVaultKey
	}
	if store == nil {
		return nil, errors.New("auth: token blob store is required")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("auth: new cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("auth: new gcm: %w", err)
	}
	return &EncryptedTokenVault{
		aead:  aead,
		store: store,
		now:   func() time.Time { return time.Now().UTC() },
	}, nil
}

// WithClock overrides the clock used for timestamping and expiration checks.
func (v *EncryptedTokenVault) WithClock(now func() time.Time) *EncryptedTokenVault {
	if now != nil {
		v.now = now
	}
	return v
}

// GetConnectorToken retrieves and decrypts the caller's delegated OAuth token for connector in dataRegion.
func (v *EncryptedTokenVault) GetConnectorToken(ctx context.Context, principalID, dataRegion, connector string) (OAuthToken, error) {
	principalID, dataRegion, connector, err := normalizeVaultKeys(principalID, dataRegion, connector)
	if err != nil {
		return OAuthToken{}, err
	}
	rec, err := v.store.GetTokenBlob(ctx, principalID, dataRegion, connector)
	if err != nil {
		return OAuthToken{}, err
	}
	tok, err := v.openToken(principalID, dataRegion, connector, rec.EncryptedBlob)
	if err != nil {
		return OAuthToken{}, err
	}
	if !tok.ExpiresAt.IsZero() && !v.now().Before(tok.ExpiresAt) {
		return OAuthToken{}, ErrTokenExpired
	}
	return tok, nil
}

// PutConnectorToken encrypts and stores a delegated OAuth token bound to (principalID, connector, dataRegion).
func (v *EncryptedTokenVault) PutConnectorToken(ctx context.Context, principalID, dataRegion, connector string, tok OAuthToken) error {
	principalID, dataRegion, connector, err := normalizeVaultKeys(principalID, dataRegion, connector)
	if err != nil {
		return err
	}
	if strings.TrimSpace(tok.AccessToken) == "" {
		return errors.New("auth: access token is required")
	}
	if !tok.ExpiresAt.IsZero() {
		tok.ExpiresAt = tok.ExpiresAt.UTC()
	}
	sealed, err := v.sealToken(principalID, dataRegion, connector, tok)
	if err != nil {
		return err
	}
	now := v.now().UTC()
	return v.store.PutTokenBlob(ctx, TokenBlobRecord{
		PrincipalID:   principalID,
		Connector:     connector,
		DataRegion:    dataRegion,
		EncryptedBlob: sealed,
		Scopes:        slices.Clone(tok.Scopes),
		UpdatedAt:     now,
	})
}

// DeleteConnectorToken removes the stored delegated OAuth token for (principalID, connector, dataRegion).
func (v *EncryptedTokenVault) DeleteConnectorToken(ctx context.Context, principalID, dataRegion, connector string) error {
	principalID, dataRegion, connector, err := normalizeVaultKeys(principalID, dataRegion, connector)
	if err != nil {
		return err
	}
	return v.store.DeleteTokenBlob(ctx, principalID, dataRegion, connector)
}

// ListConnected returns sorted active (non-expired) connector IDs for principalID in dataRegion.
func (v *EncryptedTokenVault) ListConnected(ctx context.Context, principalID, dataRegion string) ([]string, error) {
	items, err := v.ListConnectedMetadata(ctx, principalID, dataRegion)
	if err != nil {
		return nil, err
	}
	now := v.now().UTC()
	out := make([]string, 0, len(items))
	for _, item := range items {
		if !item.ExpiresAt.IsZero() && !now.Before(item.ExpiresAt) {
			continue
		}
		out = append(out, item.Connector)
	}
	sort.Strings(out)
	return out, nil
}

// ListConnectedMetadata returns decrypted non-secret metadata for all stored connectors in dataRegion.
func (v *EncryptedTokenVault) ListConnectedMetadata(ctx context.Context, principalID, dataRegion string) ([]ConnectedTokenMetadata, error) {
	principalID = strings.TrimSpace(principalID)
	dataRegion = strings.ToLower(strings.TrimSpace(dataRegion))
	if principalID == "" || dataRegion == "" {
		return nil, errors.New("auth: principalID and dataRegion are required")
	}
	if strings.ContainsRune(principalID, '\x00') || strings.ContainsRune(dataRegion, '\x00') {
		return nil, errors.New("auth: NUL bytes are forbidden in vault keys")
	}
	recs, err := v.store.ListTokenBlobs(ctx, principalID, dataRegion)
	if err != nil {
		return nil, err
	}
	out := make([]ConnectedTokenMetadata, 0, len(recs))
	for _, rec := range recs {
		tok, err := v.openToken(principalID, dataRegion, rec.Connector, rec.EncryptedBlob)
		if err != nil {
			return nil, err
		}
		scopes := slices.Clone(rec.Scopes)
		if len(scopes) == 0 && len(tok.Scopes) > 0 {
			scopes = slices.Clone(tok.Scopes)
		}
		out = append(out, ConnectedTokenMetadata{
			Connector:  rec.Connector,
			DataRegion: rec.DataRegion,
			Scopes:     scopes,
			UpdatedAt:  rec.UpdatedAt.UTC(),
			ExpiresAt:  tok.ExpiresAt.UTC(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Connector < out[j].Connector
	})
	return out, nil
}

func (v *EncryptedTokenVault) sealToken(principalID, dataRegion, connector string, tok OAuthToken) ([]byte, error) {
	plaintext, err := json.Marshal(tok)
	if err != nil {
		return nil, fmt.Errorf("auth: marshal token: %w", err)
	}
	defer zeroBytes(plaintext)

	nonceSize := v.aead.NonceSize()
	nonce := make([]byte, nonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("auth: generate nonce: %w", err)
	}
	aad := tokenVaultAAD(principalID, connector, dataRegion)
	sealed := v.aead.Seal(nil, nonce, plaintext, aad)

	out := make([]byte, 0, 1+len(nonce)+len(sealed))
	out = append(out, vaultEnvelopeVersion)
	out = append(out, nonce...)
	out = append(out, sealed...)
	return out, nil
}

func (v *EncryptedTokenVault) openToken(principalID, dataRegion, connector string, blob []byte) (OAuthToken, error) {
	nonceSize := v.aead.NonceSize()
	if len(blob) < 1+nonceSize+v.aead.Overhead() || blob[0] != vaultEnvelopeVersion {
		return OAuthToken{}, errors.New("auth: invalid encrypted token envelope")
	}
	nonce := blob[1 : 1+nonceSize]
	ciphertext := blob[1+nonceSize:]
	aad := tokenVaultAAD(principalID, connector, dataRegion)
	plaintext, err := v.aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return OAuthToken{}, fmt.Errorf("auth: decrypt token failed: %w", err)
	}
	defer zeroBytes(plaintext)

	var tok OAuthToken
	if err := json.Unmarshal(plaintext, &tok); err != nil {
		return OAuthToken{}, fmt.Errorf("auth: decode decrypted token: %w", err)
	}
	return tok, nil
}

func normalizeVaultKeys(principalID, dataRegion, connector string) (string, string, string, error) {
	principalID = strings.TrimSpace(principalID)
	dataRegion = strings.ToLower(strings.TrimSpace(dataRegion))
	connector = strings.TrimSpace(connector)
	if principalID == "" || dataRegion == "" || connector == "" {
		return "", "", "", errors.New("auth: principalID, dataRegion, and connector are required")
	}
	if strings.ContainsRune(principalID, '\x00') || strings.ContainsRune(dataRegion, '\x00') || strings.ContainsRune(connector, '\x00') {
		return "", "", "", errors.New("auth: NUL bytes are forbidden in vault keys")
	}
	return principalID, dataRegion, connector, nil
}

func tokenVaultAAD(principalID, connector, dataRegion string) []byte {
	return []byte(fmt.Sprintf("%d:%s\x00%d:%s\x00%d:%s",
		len(principalID), principalID,
		len(connector), connector,
		len(dataRegion), dataRegion,
	))
}

func zeroBytes(b []byte) {
	clear(b)
}
