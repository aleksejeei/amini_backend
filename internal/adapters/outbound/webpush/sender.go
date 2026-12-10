package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"amini/internal/domain"

	"golang.org/x/crypto/hkdf"
)

type Sender struct {
	vapidPublicKey  string
	vapidPrivateKey *ecdsa.PrivateKey
	subject         string
	client          *http.Client
}

func NewSender(vapidPublicKey, vapidPrivateKey, subject string) (*Sender, error) {
	privateKey, err := parseVAPIDPrivateKey(vapidPrivateKey)
	if err != nil {
		return nil, err
	}
	configuredPublicKey, err := parseP256PublicKey(vapidPublicKey)
	if err != nil {
		return nil, fmt.Errorf("parse VAPID public key: %w", err)
	}
	derivedPublicKey, err := privateKey.PublicKey.Bytes()
	if err != nil {
		return nil, fmt.Errorf("encode derived VAPID public key: %w", err)
	}
	if !bytes.Equal(configuredPublicKey, derivedPublicKey) {
		return nil, errors.New("VAPID public key does not match the private key")
	}
	return &Sender{
		vapidPublicKey:  strings.TrimSpace(vapidPublicKey),
		vapidPrivateKey: privateKey,
		subject:         strings.TrimSpace(subject),
		client:          &http.Client{Timeout: 10 * time.Second},
	}, nil
}

func (s *Sender) Send(ctx context.Context, subscription domain.PushSubscription, payload []byte) error {
	body, err := encryptPushPayload(payload, subscription.P256DH, subscription.Auth)
	if err != nil {
		return fmt.Errorf("encrypt web push payload: %w", err)
	}
	jwt, err := s.vapidJWT(subscription.Endpoint, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("create VAPID assertion: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, subscription.Endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create web push request: %w", err)
	}
	request.Header.Set("Content-Type", "application/octet-stream")
	request.Header.Set("Content-Encoding", "aes128gcm")
	request.Header.Set("TTL", "2419200")
	request.Header.Set("Urgency", "normal")
	request.Header.Set("Authorization", "vapid t="+jwt+", k="+s.vapidPublicKey)
	request.Header.Set("Crypto-Key", "vapidkey="+s.vapidPublicKey)

	response, err := s.client.Do(request)
	if err != nil {
		return fmt.Errorf("send web push request: %w", err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1024))
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone {
		return domain.ErrPushSubscriptionGone
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("web push service returned status %d", response.StatusCode)
	}
	return nil
}

func encryptPushPayload(payload []byte, p256dhValue, authValue string) ([]byte, error) {
	userPublicKeyBytes, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(p256dhValue))
	if err != nil {
		return nil, errors.New("subscription p256dh is not valid base64url")
	}
	userPublicKey, err := ecdh.P256().NewPublicKey(userPublicKeyBytes)
	if err != nil {
		return nil, errors.New("subscription p256dh is not a valid P-256 point")
	}
	authSecret, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(authValue))
	if err != nil || len(authSecret) != 16 {
		return nil, errors.New("subscription auth secret is invalid")
	}

	ephemeral, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	sharedSecret, err := ephemeral.ECDH(userPublicKey)
	if err != nil {
		return nil, errors.New("failed to derive ECDH shared secret")
	}
	ephemeralPublic := ephemeral.PublicKey().Bytes()

	prkKey := hkdfExtract(authSecret, sharedSecret)
	keyInfo := append([]byte("WebPush: info\x00"), userPublicKeyBytes...)
	keyInfo = append(keyInfo, ephemeralPublic...)
	ikm := hkdfExpand(prkKey, keyInfo, 32)

	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	prk := hkdfExtract(salt, ikm)
	contentKey := hkdfExpand(prk, []byte("Content-Encoding: aes128gcm\x00"), 16)
	nonce := hkdfExpand(prk, []byte("Content-Encoding: nonce\x00"), 12)

	block, err := aes.NewCipher(contentKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	const recordSize = uint32(4096)
	maxPayloadBytes := int(recordSize) - gcm.Overhead() - 1
	if len(payload) > maxPayloadBytes {
		return nil, fmt.Errorf("web push payload exceeds %d bytes", maxPayloadBytes)
	}
	plaintext := make([]byte, 0, len(payload)+1)
	plaintext = append(plaintext, payload...)
	plaintext = append(plaintext, 2)
	ciphertext := gcm.Seal(nil, nonce, plaintext, nil)

	body := make([]byte, 0, len(salt)+4+1+len(ephemeralPublic)+len(ciphertext))
	body = append(body, salt...)
	var sizeBuffer [4]byte
	binary.BigEndian.PutUint32(sizeBuffer[:], recordSize)
	body = append(body, sizeBuffer[:]...)
	body = append(body, byte(len(ephemeralPublic)))
	body = append(body, ephemeralPublic...)
	body = append(body, ciphertext...)
	return body, nil
}

func (s *Sender) vapidJWT(endpoint string, now time.Time) (string, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("push endpoint is not an absolute URL")
	}
	audience := parsed.Scheme + "://" + parsed.Host
	header, _ := json.Marshal(map[string]string{"typ": "JWT", "alg": "ES256"})
	claims, _ := json.Marshal(map[string]any{
		"aud": audience,
		"exp": now.Add(12 * time.Hour).Unix(),
		"sub": s.subject,
	})
	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(unsigned))
	r, sValue, err := ecdsa.Sign(rand.Reader, s.vapidPrivateKey, digest[:])
	if err != nil {
		return "", err
	}
	signature := append(padScalar(r), padScalar(sValue)...)
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func parseVAPIDPrivateKey(value string) (*ecdsa.PrivateKey, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil || len(decoded) != 32 {
		return nil, errors.New("VAPID private key must be a base64url-encoded 32-byte P-256 scalar")
	}
	privateKey, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), decoded)
	if err != nil {
		return nil, errors.New("VAPID private key scalar is outside the P-256 range")
	}
	return privateKey, nil
}

func parseP256PublicKey(value string) ([]byte, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil || len(decoded) != 65 {
		return nil, errors.New("public key must be a base64url-encoded uncompressed P-256 point")
	}
	if _, err := ecdh.P256().NewPublicKey(decoded); err != nil {
		return nil, errors.New("public key is not on the P-256 curve")
	}
	return decoded, nil
}

func hkdfExtract(salt, input []byte) []byte {
	mac := hmac.New(sha256.New, salt)
	_, _ = mac.Write(input)
	return mac.Sum(nil)
}

func hkdfExpand(prk, info []byte, length int) []byte {
	reader := hkdf.Expand(sha256.New, prk, info)
	output := make([]byte, length)
	if _, err := io.ReadFull(reader, output); err != nil {
		panic(err)
	}
	return output
}

func padScalar(value *big.Int) []byte {
	output := make([]byte, 32)
	bytesValue := value.Bytes()
	copy(output[32-len(bytesValue):], bytesValue)
	return output
}

var _ domain.PushSender = (*Sender)(nil)
