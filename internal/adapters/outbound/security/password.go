package security

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"amini/internal/domain"

	"golang.org/x/crypto/argon2"
)

var _ domain.PasswordHasher = (*Argon2idPasswordHasher)(nil)

type Argon2idPasswordHasher struct {
	memoryKIB   uint32
	iterations  uint32
	parallelism uint8
	saltLength  int
	keyLength   uint32
}

func NewArgon2idPasswordHasher(memoryKIB, iterations uint32, parallelism uint8) *Argon2idPasswordHasher {
	return &Argon2idPasswordHasher{
		memoryKIB:   memoryKIB,
		iterations:  iterations,
		parallelism: parallelism,
		saltLength:  16,
		keyLength:   32,
	}
}

func (h *Argon2idPasswordHasher) Hash(password string) (string, error) {
	salt := make([]byte, h.saltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate argon2id salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, h.iterations, h.memoryKIB, h.parallelism, h.keyLength)
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		h.memoryKIB,
		h.iterations,
		h.parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

func (h *Argon2idPasswordHasher) Compare(encodedHash, password string) bool {
	memoryKIB, iterations, parallelism, salt, expectedKey, err := parseArgon2idHash(encodedHash)
	if err != nil {
		return false
	}
	actualKey := argon2.IDKey([]byte(password), salt, iterations, memoryKIB, parallelism, uint32(len(expectedKey)))
	return subtle.ConstantTimeCompare(actualKey, expectedKey) == 1
}

func parseArgon2idHash(encodedHash string) (memoryKIB, iterations uint32, parallelism uint8, salt, key []byte, err error) {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return 0, 0, 0, nil, nil, errors.New("invalid argon2id hash format")
	}
	if parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return 0, 0, 0, nil, nil, errors.New("unsupported argon2 version")
	}

	params := strings.Split(parts[3], ",")
	if len(params) != 3 {
		return 0, 0, 0, nil, nil, errors.New("invalid argon2 parameters")
	}
	values := make(map[string]uint64, 3)
	for _, param := range params {
		kv := strings.SplitN(param, "=", 2)
		if len(kv) != 2 {
			return 0, 0, 0, nil, nil, errors.New("invalid argon2 parameter")
		}
		value, parseErr := strconv.ParseUint(kv[1], 10, 32)
		if parseErr != nil {
			return 0, 0, 0, nil, nil, errors.New("invalid argon2 parameter value")
		}
		values[kv[0]] = value
	}
	memory := values["m"]
	iterationsValue := values["t"]
	parallelismValue := values["p"]
	if memory == 0 || iterationsValue == 0 || parallelismValue == 0 || parallelismValue > 255 || memory > 1024*1024 {
		return 0, 0, 0, nil, nil, errors.New("argon2 parameters are outside supported bounds")
	}

	salt, err = base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return 0, 0, 0, nil, nil, errors.New("invalid argon2 salt")
	}
	key, err = base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) < 16 {
		return 0, 0, 0, nil, nil, errors.New("invalid argon2 key")
	}
	return uint32(memory), uint32(iterationsValue), uint8(parallelismValue), salt, key, nil
}
