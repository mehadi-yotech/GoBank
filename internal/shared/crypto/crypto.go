// Package crypto provides field-level encryption compatible with CryptoJS.AES
// passphrase mode: EVP_BytesToKey key derivation and the base64 "Salted__"
// envelope. It must match exactly, or rows migrated from MongoDB are
// unreadable.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"strings"
)

// saltedPrefix is OpenSSL's magic header, also emitted by CryptoJS.
var saltedPrefix = []byte("Salted__")

var (
	// ErrNotCiphertext means the input is not in "Salted__" base64 form.
	ErrNotCiphertext = errors.New("crypto: value is not AES-Salted ciphertext")
	ErrBadPadding    = errors.New("crypto: invalid PKCS7 padding")
)

// Encryptor is the contract the domain depends on. Declared here so domain
// code never imports a concrete crypto implementation.
type Encryptor interface {
	Encrypt(plaintext string) (string, error)
	Decrypt(ciphertext string) (string, error)
}

// AES implements CryptoJS-compatible AES-256-CBC with EVP_BytesToKey derivation.
type AES struct {
	passphrase string
}

// NewAES returns an Encryptor backed by the given passphrase.
func NewAES(passphrase string) *AES {
	return &AES{passphrase: passphrase}
}

// Encrypt produces a base64 "Salted__" string that CryptoJS.AES.decrypt reads.
func (a *AES) Encrypt(plaintext string) (string, error) {
	if a.passphrase == "" {
		return "", errors.New("crypto: empty passphrase")
	}

	salt := make([]byte, 8)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", err
	}

	key, iv := evpBytesToKey([]byte(a.passphrase), salt, 32, aes.BlockSize)

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}

	padded := pkcs7Pad([]byte(plaintext), aes.BlockSize)
	ciphertext := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ciphertext, padded)

	out := make([]byte, 0, len(saltedPrefix)+len(salt)+len(ciphertext))
	out = append(out, saltedPrefix...)
	out = append(out, salt...)
	out = append(out, ciphertext...)

	return base64.StdEncoding.EncodeToString(out), nil
}

// Decrypt reverses Encrypt.
func (a *AES) Decrypt(encoded string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", ErrNotCiphertext
	}
	if len(data) < len(saltedPrefix)+8+aes.BlockSize || string(data[:len(saltedPrefix)]) != string(saltedPrefix) {
		return "", ErrNotCiphertext
	}

	salt := data[len(saltedPrefix) : len(saltedPrefix)+8]
	ciphertext := data[len(saltedPrefix)+8:]
	if len(ciphertext)%aes.BlockSize != 0 {
		return "", ErrNotCiphertext
	}

	key, iv := evpBytesToKey([]byte(a.passphrase), salt, 32, aes.BlockSize)

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}

	plaintext := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plaintext, ciphertext)

	unpadded, err := pkcs7Unpad(plaintext, aes.BlockSize)
	if err != nil {
		return "", err
	}
	return string(unpadded), nil
}

// DecryptIfCiphertext decrypts only when the value is recognisably AES
// ciphertext, otherwise returns it unchanged. Legacy rows contain plaintext
// `dob` values, so non-ciphertext is not an error.
func (a *AES) DecryptIfCiphertext(value string) string {
	if value == "" || !IsCiphertext(value) {
		return value
	}
	plaintext, err := a.Decrypt(value)
	if err != nil {
		// Wrong secret or corrupt value: return as-is rather than losing data.
		return value
	}
	return plaintext
}

// IsCiphertext reports whether a string looks like base64-encoded "Salted__"
// ciphertext, without attempting decryption.
func IsCiphertext(value string) bool {
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(data) < len(saltedPrefix)+8 {
		return false
	}
	return string(data[:len(saltedPrefix)]) == string(saltedPrefix)
}

// EncryptIfPlaintext encrypts a value only when it is not already ciphertext,
// making writes idempotent.
func (a *AES) EncryptIfPlaintext(value string) (string, error) {
	if value == "" || IsCiphertext(value) {
		return value, nil
	}
	return a.Encrypt(value)
}

// evpBytesToKey implements OpenSSL's EVP_BytesToKey, the KDF CryptoJS uses
// when given a passphrase rather than a raw key.
func evpBytesToKey(password, salt []byte, keyLen, ivLen int) (key, iv []byte) {
	total := keyLen + ivLen
	out := make([]byte, 0, total)

	var prev []byte
	for len(out) < total {
		h := md5.New()
		h.Write(prev)
		h.Write(password)
		h.Write(salt)
		prev = h.Sum(nil)
		out = append(out, prev...)
	}

	return out[:keyLen], out[keyLen:total]
}

func pkcs7Pad(data []byte, blockSize int) []byte {
	padding := blockSize - len(data)%blockSize
	pad := make([]byte, padding)
	for i := range pad {
		pad[i] = byte(padding)
	}
	return append(data, pad...)
}

func pkcs7Unpad(data []byte, blockSize int) ([]byte, error) {
	if len(data) == 0 {
		return nil, ErrBadPadding
	}
	padding := int(data[len(data)-1])
	if padding < 1 || padding > blockSize || padding > len(data) {
		return nil, ErrBadPadding
	}
	for _, b := range data[len(data)-padding:] {
		if int(b) != padding {
			return nil, ErrBadPadding
		}
	}
	return data[:len(data)-padding], nil
}

// MaskAccountNumber returns the last 4 characters of a bank account number.
// Used for logging without exposing the full value.
func MaskAccountNumber(accountNumber string) string {
	trimmed := strings.TrimSpace(accountNumber)
	if len(trimmed) <= 4 {
		return "****"
	}
	return "****" + trimmed[len(trimmed)-4:]
}
