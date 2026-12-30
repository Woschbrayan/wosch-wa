// Package auth cuida de senhas, chaves de API e tokens de sessão do painel.
// Chaves e tokens nunca são salvos em texto: guardamos só o SHA-256.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"math/big"

	"golang.org/x/crypto/bcrypt"
)

const alphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func randomString(n int) string {
	out := make([]byte, n)
	max := big.NewInt(int64(len(alphabet)))
	for i := range out {
		v, _ := rand.Int(rand.Reader, max)
		out[i] = alphabet[v.Int64()]
	}
	return string(out)
}

func Hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// NewAPIKey gera uma chave no formato wsk_<40 caracteres>. Retorna a chave e o prefixo exibível.
func NewAPIKey() (key, prefix string) {
	key = "wsk_" + randomString(40)
	return key, key[:12]
}

func NewSessionToken() string { return "wss_" + randomString(48) }

func NewSecret() string { return randomString(32) }

func HashPassword(p string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(p), 12)
	return string(b), err
}

func CheckPassword(hash, p string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(p)) == nil
}

func RandomPassword() string { return randomString(16) }
