package handler

import (
	"bytes"
	"crypto/rsa"
	"io"
	"net/http"
	"strconv"

	"metrics-alerting/internal/encryption"
)

// DecryptMiddleware decrypts request bodies marked with encryption.Header.
// Unmarked requests pass through unchanged, including when a key is configured.
// Unknown algorithms, absent private keys, and invalid encrypted bodies produce
// a generic 400 response without invoking the next handler. The decrypted body
// retains its original content type and encoding, so gzip must run afterwards.
// Responses are not encrypted.
func DecryptMiddleware(key *rsa.PrivateKey) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, marked := r.Header[http.CanonicalHeaderKey(encryption.Header)]
			algorithm := r.Header.Get(encryption.Header)
			if !marked {
				next.ServeHTTP(w, r)
				return
			}
			if algorithm != encryption.Algorithm || key == nil || r.Body == nil {
				if r.Body != nil {
					_ = r.Body.Close()
				}
				http.Error(w, "invalid encrypted request", http.StatusBadRequest)
				return
			}
			ciphertext, err := io.ReadAll(r.Body)
			_ = r.Body.Close()
			if err != nil {
				http.Error(w, "invalid encrypted request", http.StatusBadRequest)
				return
			}
			plaintext, err := encryption.Decrypt(key, ciphertext)
			if err != nil {
				http.Error(w, "invalid encrypted request", http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(plaintext))
			r.ContentLength = int64(len(plaintext))
			r.Header.Set("Content-Length", strconv.Itoa(len(plaintext)))
			r.Header.Del(encryption.Header)
			r.Header.Del("Transfer-Encoding")
			r.TransferEncoding = nil
			r.GetBody = nil
			next.ServeHTTP(w, r)
		})
	}
}
